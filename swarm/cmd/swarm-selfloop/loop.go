package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// loop runs rounds against one backend and one integration worktree.
type loop struct {
	cfg config
	ctx context.Context // the run's context, for the backend calls
	be  backend
	wt  string
	llm *client
	// integrated counts the missions the current round integrated.
	integrated int
}

func (l *loop) logf(format string, args ...any) {
	fmt.Fprintf(l.cfg.Log, "selfloop: "+format+"\n", args...)
}

// hint is one signal the proposer may cite as the cause of a mission.
type hint struct {
	Key   string
	Text  string
	Cause autopilot.Cause
}

// brief is what the proposer reads.
type brief struct {
	Charter *swarm.Directive
	Prompts []swarm.Directive // the last 3, newest last
	// Steer is the newest prompt when no round has run since it was
	// added: the round must act on it.
	Steer   *swarm.Directive
	Signals []hint
	Open    []swarm.LoopMission
	Done    []swarm.LoopMission // integrated, the last 20
	Files   []string
}

// gather reads the proposer's inputs from the backend.
func gather(ctx context.Context, be backend) (brief, error) {
	ev, err := be.Evolution(ctx)
	if err != nil {
		return brief{}, err
	}
	d := ev.Directives
	b := brief{Charter: d.Charter, Prompts: d.Prompts[max(0, len(d.Prompts)-3):]}
	if d.Charter != nil {
		b.Signals = append(b.Signals, hint{Key: "charter", Text: "the charter", Cause: autopilot.Cause{Node: "directive/charter", Event: d.Charter.Rev}})
	}
	for _, p := range b.Prompts {
		b.Signals = append(b.Signals, hint{Key: fmt.Sprintf("prompt-%d", p.Rev), Text: "owner prompt: " + clip(p.Text, 600), Cause: autopilot.Cause{Node: "directive/prompt", Event: p.Rev}})
	}
	last := map[string]uint64{} // mission -> its last event
	var gate *swarm.LoopStep
	var lastRound uint64
	for i, st := range ev.Timeline {
		if st.Mission != "" {
			last[st.Mission] = st.Rev
		}
		if st.Type == swarm.LoopRound {
			lastRound = st.Rev
		}
		if st.Type == swarm.LoopGate {
			gate = &ev.Timeline[i]
		}
	}
	var rejected []swarm.LoopMission
	for _, m := range ev.Missions {
		switch {
		case m.Stage == "rejected":
			rejected = append(rejected, m)
		case m.Stage == "integrated":
			b.Done = append(b.Done, m)
		case m.Open():
			b.Open = append(b.Open, m)
		}
	}
	b.Done = b.Done[max(0, len(b.Done)-20):]
	if n := len(b.Prompts); n > 0 && b.Prompts[n-1].Rev > lastRound {
		b.Steer = &b.Prompts[n-1]
	}
	for _, m := range rejected[max(0, len(rejected)-5):] {
		b.Signals = append(b.Signals, hint{Key: "rejected-" + m.ID, Text: fmt.Sprintf("mission %q was rejected: %s", m.Title, clip(m.Reason, 600)), Cause: autopilot.Cause{Node: "loop/" + m.ID, Event: last[m.ID]}})
	}
	if gate != nil {
		verdict := "failed"
		if gate.Pass != nil && *gate.Pass {
			verdict = "passed"
		}
		b.Signals = append(b.Signals, hint{Key: fmt.Sprintf("gate-%d", gate.Rev), Text: fmt.Sprintf("the last gate (mission %s) %s: %s", gate.Mission, verdict, clip(gate.Reason, 800)), Cause: autopilot.Cause{Node: "loop/" + gate.Mission, Event: gate.Rev}})
	}
	b.Signals = append(b.Signals, be.Hints(ctx)...)
	return b, nil
}

// maxAttemptHints is how many failed or blocked attempts the proposer reads.
const maxAttemptHints = 8

// doctorHints are the red checks of the store's doctor, run in-process.
// The loop holds the store without a scheduler or a socket, so the checks
// that need them stay silent rather than red.
func doctorHints(s *swarm.Store) []hint {
	_, head := s.Journal(^uint64(0), "", 0)
	return redChecks(s.Doctor(&swarm.Insight{}), head)
}

// attemptHints are the scheduler's last n failed attempts and blocked
// todos, oldest first, each with its reason.
func attemptHints(s *swarm.Store, n int) []hint {
	type found struct {
		rev uint64
		h   hint
	}
	var all []found
	attempts, _ := s.Attempts(swarm.AttemptFilter{})
	for _, a := range attempts {
		if h, ok := attemptHint(a); ok {
			all = append(all, found{a.EndRev, h})
		}
	}
	// A blocked todo never started an attempt: its reason is on the
	// journal entry that blocked it.
	blockedAt := map[string]uint64{}
	entries, _ := s.Journal(0, "", 0)
	for _, e := range entries {
		if e.Kind == swarm.JournalStatus && e.To == swarm.Blocked {
			blockedAt[e.Mission+"/"+e.Action] = e.Rev
		}
	}
	missions, _ := s.List()
	for _, m := range missions {
		for _, a := range m.Actions {
			if a.Status != swarm.Blocked {
				continue
			}
			reason := a.Error
			if reason == "" {
				reason = "no reason recorded"
			}
			rev := blockedAt[m.ID+"/"+a.ID]
			all = append(all, found{rev, hint{Key: "blocked-" + m.ID + "/" + a.ID, Text: fmt.Sprintf("scheduler todo %s/%s is blocked: %s", m.ID, a.ID, clip(reason, 500)), Cause: autopilot.Cause{Node: "attempt/" + m.ID + "/" + a.ID, Event: rev}}})
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].rev < all[j].rev })
	all = all[max(0, len(all)-n):]
	out := make([]hint, len(all))
	for i, f := range all {
		out[i] = f.h
	}
	return out
}

// proposerSystem is the proposer's role.
func proposerSystem(cfg config) string {
	return fmt.Sprintf(`You are the proposer of a self-improvement loop for %s.
Propose at most %d missions. Each mission must be ONE small, safe edit to ONE file under %s (an existing file, or a new one when the goal needs it), that keeps the gate (%s) green.
Never repeat an open or an already integrated mission: the store refuses a known title, so propose something new.
Answer with JSON only, no prose:
{"missions":[{"id":"short-kebab-case-id","title":"imperative title","cause":"the key of the signal that motivates it","why":"why it matters","file":"%spath/to/file","goal":"what exactly to change"}]}`, cfg.Subject, cfg.PerRound, scopeLabel(cfg.Scope), cfg.gateLabel(), scopePrefix(cfg.Scope))
}

// scopePrefix is the path prefix of the files the loop may edit.
func scopePrefix(scope string) string {
	if scope == "." || scope == "" {
		return ""
	}
	return strings.TrimSuffix(scope, "/") + "/"
}

func scopeLabel(scope string) string {
	if p := scopePrefix(scope); p != "" {
		return p
	}
	return "the repository"
}

// goal is one goal of the repository's .swarm/roadmap.json.
type goal struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	DependsOn []string `json:"depends_on"`
	Requires  []struct {
		Objective string `json:"objective"`
		Verify    string `json:"verify"`
	} `json:"requires"`
	Check string `json:"check"`
}

// maxGoalHints is how many roadmap goals the proposer reads.
const maxGoalHints = 12

// goalHints are the goals of .swarm/roadmap.json in the worktree that are
// not done and whose dependencies are done or integrated, in roadmap
// order, as candidate missions.
func goalHints(wt string, done []swarm.LoopMission) []hint {
	b, err := os.ReadFile(filepath.Join(wt, ".swarm", "roadmap.json"))
	if err != nil {
		return nil
	}
	var rm struct {
		Done  []goal `json:"done"`
		Goals []goal `json:"goals"`
	}
	if json.Unmarshal(b, &rm) != nil {
		return nil
	}
	finished := map[string]bool{}
	for _, g := range rm.Done {
		finished[g.ID] = true
	}
	// A goal whose id a loop mission's id or title carries is done.
	for _, m := range done {
		for _, g := range rm.Goals {
			if strings.Contains(m.ID, g.ID) || strings.Contains(strings.ToLower(m.Title), strings.ToLower(g.ID)) {
				finished[g.ID] = true
			}
		}
	}
	var out []hint
	for _, g := range rm.Goals {
		if finished[g.ID] || g.ID == "" {
			continue
		}
		ready := true
		for _, d := range g.DependsOn {
			ready = ready && finished[d]
		}
		if !ready {
			continue
		}
		text := "roadmap goal: " + g.Title
		for _, r := range g.Requires {
			text += ". " + clip(r.Objective, 400) + " Verify: " + clip(r.Verify, 200)
		}
		if g.Check != "" {
			text += " (check: " + clip(g.Check, 200) + ")"
		}
		out = append(out, hint{Key: "goal-" + g.ID, Text: text, Cause: autopilot.Cause{Node: "roadmap/" + g.ID}})
		if len(out) == maxGoalHints {
			break
		}
	}
	return out
}

// prompt renders the proposer's user message.
func (b brief) prompt() string {
	var w strings.Builder
	if b.Charter != nil {
		fmt.Fprintf(&w, "## Charter\n%s\n\n", b.Charter.Text)
	}
	if len(b.Prompts) > 0 {
		w.WriteString("## Owner prompts (newest last)\n")
		for _, p := range b.Prompts {
			fmt.Fprintf(&w, "- %s\n", p.Text)
		}
		w.WriteString("\n")
	}
	if b.Steer != nil {
		fmt.Fprintf(&w, "## New owner prompt: act on it in this round\n[prompt-%d] %s\nThe owner added this since the last round. Your FIRST mission MUST do what it asks, as one small edit, and cite \"prompt-%d\" as its cause.\n\n", b.Steer.Rev, b.Steer.Text, b.Steer.Rev)
	}
	w.WriteString("## Signals: cite one key as the cause of each mission\n")
	w.WriteString("Red doctor checks (doctor-*) and failed or blocked scheduler attempts (attempt-*, blocked-*) are reliability problems: a mission that fixes their cause in the swarm code may cite them.\n")
	for _, s := range b.Signals {
		fmt.Fprintf(&w, "- [%s] %s\n", s.Key, s.Text)
	}
	if len(b.Open) > 0 {
		w.WriteString("\n## Open missions: do not propose them again\n")
		for _, m := range b.Open {
			fmt.Fprintf(&w, "- %s: %s\n", m.ID, m.Title)
		}
	}
	if len(b.Done) > 0 {
		w.WriteString("\n## Already integrated: do NOT propose any of these again, nor the same change under another title or id\n")
		for _, m := range b.Done {
			fmt.Fprintf(&w, "- %s: %s\n", m.ID, m.Title)
			if m.Diffstat != "" {
				for _, line := range strings.Split(clip(m.Diffstat, 400), "\n") {
					fmt.Fprintf(&w, "    %s\n", strings.TrimSpace(line))
				}
			}
		}
	}
	if len(b.Files) > 0 {
		w.WriteString("\n## Files\n")
		w.WriteString(strings.Join(b.Files, "\n"))
		w.WriteString("\n")
	}
	return w.String()
}

// cause maps the key the proposer cited to its cause, defaulting to the
// newest prompt, else the charter.
func (b brief) cause(key string) autopilot.Cause {
	key = strings.Trim(strings.TrimSpace(key), "[]")
	for _, s := range b.Signals {
		if s.Key == key {
			return s.Cause
		}
	}
	if n := len(b.Prompts); n > 0 {
		return autopilot.Cause{Node: "directive/prompt", Event: b.Prompts[n-1].Rev}
	}
	if b.Charter != nil {
		return autopilot.Cause{Node: "directive/charter", Event: b.Charter.Rev}
	}
	return autopilot.Cause{Node: "operator"}
}

// proposal is one mission as the proposer wrote it.
type proposal struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Cause string `json:"cause"`
	Why   string `json:"why"`
	File  string `json:"file"`
	Goal  string `json:"goal"`
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// missionID makes a mission id from the proposer's, prefixed by the round.
func missionID(round int, raw, title string) string {
	slug := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(raw), "-"), "-")
	if slug == "" {
		slug = strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(title), "-"), "-")
	}
	if len(slug) > 60 {
		slug = strings.Trim(slug[:60], "-")
	}
	if slug == "" {
		slug = "mission"
	}
	return fmt.Sprintf("m%d-%s", round, slug)
}

// emit appends a loop event; a conflict is returned as is.
func (l *loop) emit(typ string, ev swarm.LoopEvent, origin autopilot.Origin) error {
	ev.Title = clip(ev.Title, 190)
	ev.Reason = clip(ev.Reason, 7000)
	ev.Diffstat = clip(ev.Diffstat, 7000)
	origin.Why = clip(origin.Why, 7000)
	return l.be.AppendLoop(l.ctx, swarm.LoopEventIn{Type: typ, Origin: origin, LoopEvent: ev})
}

// files lists the tracked files of the scope in the worktree.
func (l *loop) files(ctx context.Context) []string {
	scope := l.cfg.Scope
	if scope == "" {
		scope = "."
	}
	out, err := git(ctx, l.wt, "ls-files", "--", scope)
	if err != nil || out == "" {
		return nil
	}
	var keep []string
	for _, f := range strings.Split(out, "\n") {
		if strings.Contains(f, "/testdata/") {
			continue
		}
		keep = append(keep, f)
	}
	return keep[:min(len(keep), 400)]
}

// round runs one round of the loop.
func (l *loop) round(ctx context.Context) error {
	l.integrated = 0
	b, err := gather(ctx, l.be)
	if err != nil {
		return err
	}
	ev, err := l.be.Evolution(ctx)
	if err != nil {
		return err
	}
	n := ev.Counters.Rounds + 1
	b.Files = l.files(ctx)
	b.Signals = append(b.Signals, goalHints(l.wt, b.Done)...)
	before := l.capture(ctx, fmt.Sprintf("r%d-before.png", n))
	text, tokens, err := l.llm.chat(ctx, proposerSystem(l.cfg), b.prompt())
	var out struct {
		Missions []proposal `json:"missions"`
	}
	if err == nil {
		if derr := decodeJSON(text, &out); derr != nil {
			var list []proposal
			if decodeJSON(text, &list) == nil {
				out.Missions = list
			} else {
				err = fmt.Errorf("proposer answer: %w", derr)
			}
		}
	}
	reason := fmt.Sprintf("proposer returned %d missions", len(out.Missions))
	if err != nil {
		reason = "proposer failed: " + err.Error()
	}
	if aerr := l.emit(swarm.LoopRound, swarm.LoopEvent{Round: n, Tokens: tokens, Reason: reason}, autopilot.Origin{Why: fmt.Sprintf("Round %d of the self-improvement loop.", n)}); aerr != nil {
		return aerr
	}
	l.logf("round %d: %s (%d tokens)", n, reason, tokens)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return nil
	}
	for _, p := range out.Missions[:min(len(out.Missions), l.cfg.PerRound)] {
		if strings.TrimSpace(p.Title) == "" {
			l.logf("round %d: skipped a proposal with no title", n)
			continue
		}
		id := missionID(n, p.ID, p.Title)
		why := strings.TrimSpace(p.Why)
		if why == "" {
			why = p.Goal
		}
		if why == "" {
			why = "Proposed by the loop."
		}
		c := b.cause(p.Cause)
		err := l.emit(swarm.LoopProposed, swarm.LoopEvent{Round: n, Mission: id, Title: p.Title}, autopilot.Origin{CausedBy: &c, Why: why})
		if errors.Is(err, swarm.ErrConflict) {
			l.logf("round %d: %s skipped as a duplicate: %v", n, id, err)
			continue
		}
		if err != nil {
			return err
		}
		l.logf("round %d: proposed %s: %s", n, id, p.Title)
		ok, err := l.mission(ctx, n, id, p)
		if err != nil {
			return err
		}
		if ok {
			l.integrated++
		}
	}
	if l.integrated > 0 && before != "" {
		if after := l.capture(ctx, fmt.Sprintf("r%d-after.png", n)); after != "" {
			if err := l.emit(swarm.LoopScreenshots, swarm.LoopEvent{Round: n, Before: before, After: after}, autopilot.Origin{Why: "Console before and after the round."}); err != nil {
				l.logf("round %d: screenshots not recorded: %v", n, err)
			}
		}
	}
	return nil
}

// edit is one search and replace edit.
type edit struct {
	File    string `json:"file"`
	Search  string `json:"search"`
	Replace string `json:"replace"`
}

func editorSystem(cfg config) string {
	return fmt.Sprintf(`You are the editor of a self-improvement loop for %s. Turn the mission into ONE search and replace edit of the given file.
The search text must be copied exactly from the file, including whitespace, and must occur exactly once. Keep the edit small, and keep the gate (%s) green.
When the file does not exist yet, leave search empty and put the whole new file in replace.
Answer with JSON only: {"file":"%spath","search":"exact text","replace":"new text"}`, cfg.Subject, cfg.gateLabel(), scopePrefix(cfg.Scope))
}

func reviewerSystem(cfg config) string {
	return fmt.Sprintf(`You are the reviewer of a self-improvement loop for %s. Read the mission and its diff. Accept only a correct, safe change that does what the mission says.
Answer with JSON only: {"verdict":"accept or reject","reason":"one or two sentences"}`, cfg.Subject)
}

// scopedPath validates a file the model named: relative, inside the repo,
// under the scope.
func scopedPath(scope, file string) (string, bool) {
	f := filepath.ToSlash(filepath.Clean(strings.TrimSpace(file)))
	if f == "" || f == "." || filepath.IsAbs(f) || strings.Contains(f, "..") || strings.HasPrefix(f, ".git/") || !strings.HasPrefix(f, scopePrefix(scope)) {
		return "", false
	}
	return f, true
}

// revert drops every uncommitted change of the worktree, new files
// included, even when the run's context is done. Ignored files stay.
func (l *loop) revert() error {
	ctx := context.Background()
	for _, args := range [][]string{{"reset", "-q"}, {"checkout", "--", "."}, {"clean", "-fdq"}} {
		if _, err := git(ctx, l.wt, args...); err != nil {
			return err
		}
	}
	return nil
}

// mission runs, gates, reviews and integrates or rejects one proposed
// mission. It reports whether the mission was integrated.
func (l *loop) mission(ctx context.Context, round int, id string, p proposal) (bool, error) {
	step := func(typ string, ev swarm.LoopEvent) error {
		ev.Round, ev.Mission = round, id
		return l.emit(typ, ev, autopilot.Origin{})
	}
	reject := func(reason string) (bool, error) {
		if err := l.revert(); err != nil {
			return false, err
		}
		l.logf("round %d: %s rejected: %s", round, id, reason)
		return false, step(swarm.LoopRejected, swarm.LoopEvent{Reason: reason})
	}
	where := scopeLabel(l.cfg.Scope)
	file, ok := scopedPath(l.cfg.Scope, p.File)
	var content []byte
	exists := false
	if ok {
		info, err := os.Stat(filepath.Join(l.wt, file))
		switch {
		case err == nil && info.Mode().IsRegular():
			if content, err = os.ReadFile(filepath.Join(l.wt, file)); err != nil {
				ok = false
			}
			exists = true
		case errors.Is(err, os.ErrNotExist):
		default:
			ok = false
		}
	}
	if !ok {
		return reject(fmt.Sprintf("the proposed file %q is not a file under %s", p.File, where))
	}

	// Run: one search and replace edit, or a new file.
	shown := "```\n" + clip(string(content), 48<<10) + "\n```"
	if !exists {
		shown = "The file does not exist yet: create it."
	}
	user := fmt.Sprintf("## Mission\nTitle: %s\nWhy: %s\nGoal: %s\n\n## File %s\n%s\n", p.Title, p.Why, p.Goal, file, shown)
	text, tokens, err := l.llm.chat(ctx, editorSystem(l.cfg), user)
	var e edit
	if err == nil {
		err = decodeJSON(text, &e)
	}
	if serr := step(swarm.LoopRun, swarm.LoopEvent{Tokens: tokens, Reason: "edit of " + file}); serr != nil {
		return false, serr
	}
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return reject("the run produced no edit: " + err.Error())
	}
	target, ok := scopedPath(l.cfg.Scope, e.File)
	if !ok {
		return reject(fmt.Sprintf("the edit names %q, not a file under %s", e.File, where))
	}
	path := filepath.Join(l.wt, target)
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist) && e.Search == "" && strings.TrimSpace(e.Replace) != "":
		// A new file.
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return false, err
		}
		if err := os.WriteFile(path, []byte(e.Replace), 0o644); err != nil {
			return false, err
		}
	case err != nil || !info.Mode().IsRegular():
		return reject(fmt.Sprintf("the edit names %s, which does not exist", target))
	default:
		orig, err := os.ReadFile(path)
		if err != nil {
			return false, err
		}
		if e.Search == "" || e.Search == e.Replace {
			return reject("the edit is empty or changes nothing")
		}
		if c := strings.Count(string(orig), e.Search); c != 1 {
			return reject(fmt.Sprintf("the search text matches %d times in %s, not exactly once", c, target))
		}
		if err := os.WriteFile(path, []byte(strings.Replace(string(orig), e.Search, e.Replace, 1)), info.Mode().Perm()); err != nil {
			return false, err
		}
	}
	if _, err := git(ctx, l.wt, "add", "-N", "--", target); err != nil {
		return false, err
	}

	// Gate.
	pass, detail := l.cfg.Gate(ctx, l.wt)
	if ctx.Err() != nil {
		l.revert()
		return false, ctx.Err()
	}
	if err := step(swarm.LoopGate, swarm.LoopEvent{Pass: &pass, Reason: detail}); err != nil {
		return false, err
	}

	// Review.
	diff, err := git(ctx, l.wt, "diff")
	if err != nil {
		return false, err
	}
	gateLine := "passed"
	if !pass {
		gateLine = "failed: " + clip(detail, 2000)
	}
	user = fmt.Sprintf("## Mission\nTitle: %s\nWhy: %s\nGoal: %s\n\n## Gate\n%s\n\n## Diff\n```diff\n%s\n```\n", p.Title, p.Why, p.Goal, gateLine, clip(diff, 24<<10))
	text, tokens, err = l.llm.chat(ctx, reviewerSystem(l.cfg), user)
	var verdict struct {
		Verdict string `json:"verdict"`
		Reason  string `json:"reason"`
	}
	if err == nil {
		err = decodeJSON(text, &verdict)
	}
	accept := err == nil && strings.EqualFold(strings.TrimSpace(verdict.Verdict), "accept")
	review := strings.ToLower(strings.TrimSpace(verdict.Verdict)) + ": " + verdict.Reason
	if err != nil {
		review = "review failed: " + err.Error()
	}
	if serr := step(swarm.LoopReview, swarm.LoopEvent{Tokens: tokens, Reason: review}); serr != nil {
		return false, serr
	}
	switch {
	case ctx.Err() != nil:
		l.revert()
		return false, ctx.Err()
	case !pass:
		return reject("the gate failed: " + clip(detail, 3000))
	case !accept:
		return reject("the review rejected it: " + review)
	}

	// Integrate.
	if _, err := git(ctx, l.wt, "add", "--", target); err != nil {
		return false, err
	}
	if _, err := git(ctx, l.wt, "commit", "-q", "-m", "selfloop: "+strings.TrimSpace(p.Title)); err != nil {
		return false, err
	}
	commit, err := git(ctx, l.wt, "rev-parse", "HEAD")
	if err != nil {
		return false, err
	}
	stat, err := git(ctx, l.wt, "diff", "--stat", "HEAD~1", "HEAD")
	if err != nil {
		return false, err
	}
	l.logf("round %d: %s integrated as %s", round, id, commit[:12])
	return true, step(swarm.LoopIntegrated, swarm.LoopEvent{Commit: commit, Diffstat: stat})
}

// capture screenshots the console exported from the worktree, best effort:
// it returns the screenshot's name, or "" when it could not take one.
func (l *loop) capture(ctx context.Context, name string) string {
	if l.cfg.Chromium == "" {
		return ""
	}
	path := l.be.ScreenPath(name)
	if path == "" {
		return ""
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		l.logf("screenshot %s: %v", name, err)
		return ""
	}
	page := strings.TrimSuffix(path, ".png") + ".html"
	defer os.Remove(page)
	export := exec.CommandContext(ctx, "go", "run", "./cmd/swarm-console", "-export", page)
	export.Dir = filepath.Join(l.wt, "swarm")
	if out, err := export.CombinedOutput(); err != nil {
		l.logf("screenshot %s: export: %v: %s", name, err, clip(string(out), 500))
		return ""
	}
	shot := exec.CommandContext(ctx, l.cfg.Chromium, "--headless", "--disable-gpu", "--hide-scrollbars", "--window-size=1280,900", "--screenshot="+path, "file://"+page)
	if out, err := shot.CombinedOutput(); err != nil {
		l.logf("screenshot %s: chromium: %v: %s", name, err, clip(string(out), 500))
		return ""
	}
	if _, err := os.Stat(path); err != nil {
		l.logf("screenshot %s: chromium wrote nothing", name)
		return ""
	}
	return name
}
