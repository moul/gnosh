package swarm

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
)

// Directive journal entry kinds. The charter is replaced by each new one;
// prompts accumulate, newest last.
const (
	JournalCharter = "directive.charter"
	JournalPrompt  = "directive.prompt"
)

// Loop journal entry kinds: the steps of the self-improvement loop.
const (
	LoopRound       = "loop.round"
	LoopProposed    = "loop.proposed"
	LoopRun         = "loop.run"
	LoopGate        = "loop.gate"
	LoopReview      = "loop.review"
	LoopIntegrated  = "loop.integrated"
	LoopRejected    = "loop.rejected"
	LoopPromoted    = "loop.promoted"
	LoopScreenshots = "loop.screenshots"
)

var loopKinds = map[string]bool{LoopRound: true, LoopProposed: true, LoopRun: true, LoopGate: true, LoopReview: true, LoopIntegrated: true, LoopRejected: true, LoopPromoted: true, LoopScreenshots: true}

// missionStep lists the loop kinds that move one mission.
var missionStep = map[string]bool{LoopProposed: true, LoopRun: true, LoopGate: true, LoopReview: true, LoopIntegrated: true, LoopRejected: true}

// Unpromoted names, in the scoreboard, the work done before any promotion.
const Unpromoted = "unpromoted"

// LoopEvent is the payload of a loop.* journal entry. Its cause and reason
// are the entry's caused_by and why.
type LoopEvent struct {
	Round    int    `json:"round,omitempty"`
	Mission  string `json:"mission,omitempty"`
	Title    string `json:"title,omitempty"`
	Stage    string `json:"stage,omitempty"`
	Tokens   int    `json:"tokens,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Version  string `json:"version,omitempty"`
	Pass     *bool  `json:"pass,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Before   string `json:"before,omitempty"` // screenshot names in the screens dir
	After    string `json:"after,omitempty"`
	Diffstat string `json:"diffstat,omitempty"`
}

// LoopEventIn is the body of POST /v1/evolution/events.
type LoopEventIn struct {
	autopilot.Origin
	Type string `json:"type"`
	LoopEvent
	At *time.Time `json:"at,omitempty"`
}

// LoopStep is one loop entry of the timeline.
type LoopStep struct {
	autopilot.Origin
	LoopEvent
	Rev  uint64    `json:"rev"`
	At   time.Time `json:"at"`
	Type string    `json:"type"`
}

// Directive is one charter or prompt.
type Directive struct {
	Rev    uint64    `json:"rev"`
	Kind   string    `json:"kind"` // charter or prompt
	Text   string    `json:"text"`
	Author string    `json:"author,omitempty"`
	At     time.Time `json:"at"`
}

// Directives is the current charter and every prompt, newest last.
type Directives struct {
	Charter *Directive  `json:"charter"`
	Prompts []Directive `json:"prompts"`
}

// LoopMission is one mission of the loop, as its events left it.
type LoopMission struct {
	autopilot.Origin        // the cause and reason of its proposal
	ID               string `json:"id"`
	Title            string `json:"title"`
	Stage            string `json:"stage"` // proposed, run, gate, review, integrated or rejected
	Round            int    `json:"round"`
	Commit           string `json:"commit,omitempty"`
	Reason           string `json:"reason,omitempty"`
	Tokens           int    `json:"tokens"`
	Diffstat         string `json:"diffstat,omitempty"`
	Version          string `json:"version,omitempty"`
	Note             string `json:"note"` // its roadmap note
	ProposedRev      uint64 `json:"proposed_rev"`
}

// Open reports whether the mission is neither integrated nor rejected.
func (m LoopMission) Open() bool { return m.Stage != "integrated" && m.Stage != "rejected" }

// LoopCounters are the loop's figures.
type LoopCounters struct {
	Rounds            int     `json:"rounds"`
	Proposed          int     `json:"proposed"`
	Accepted          int     `json:"accepted"`
	Rejected          int     `json:"rejected"`
	GatePasses        int     `json:"gate_passes"`
	GateRuns          int     `json:"gate_runs"`
	Tokens            int     `json:"tokens"`
	TokensPerAccepted float64 `json:"tokens_per_accepted"`
}

// VersionScore is the loop's outcome under one promoted version.
type VersionScore struct {
	Version  string `json:"version"`
	Accepted int    `json:"accepted"`
	Rejected int    `json:"rejected"`
	Tokens   int    `json:"tokens"`
}

// ScreenPair is a before and after screenshot.
type ScreenPair struct {
	Rev     uint64    `json:"rev"`
	At      time.Time `json:"at"`
	Round   int       `json:"round,omitempty"`
	Mission string    `json:"mission,omitempty"`
	Before  string    `json:"before"`
	After   string    `json:"after"`
}

// Evolution is the loop's state materialized from the journal.
type Evolution struct {
	On             bool           `json:"on"` // a loop event exists or a charter is set
	Head           uint64         `json:"head"`
	Missions       []LoopMission  `json:"missions"`
	Counters       LoopCounters   `json:"counters"`
	Tip            string         `json:"tip,omitempty"` // the integration tip: commit of the last integrated mission
	TipVersion     string         `json:"tip_version,omitempty"`
	TipRev         uint64         `json:"tip_rev,omitempty"`  // the integration event of the tip
	Promoted       string         `json:"promoted,omitempty"` // the promoted version
	PromotedCommit string         `json:"promoted_commit,omitempty"`
	Scoreboard     []VersionScore `json:"scoreboard"`
	Screens        []ScreenPair   `json:"screens"`
	Timeline       []LoopStep     `json:"timeline"`
	Directives     Directives     `json:"directives"`
	index          map[string]int
}

// Mission returns the loop mission id, if proposed.
func (ev *Evolution) Mission(id string) (LoopMission, bool) {
	if i, ok := ev.index[id]; ok {
		return ev.Missions[i], true
	}
	if ev.index == nil { // decoded from JSON
		for _, m := range ev.Missions {
			if m.ID == id {
				return m, true
			}
		}
	}
	return LoopMission{}, false
}

func normTitle(t string) string { return strings.ToLower(strings.TrimSpace(t)) }

// duplicateOf reports why a proposal of id and title repeats an earlier
// one: its id was used before, or an open or integrated mission has the
// same title. A rejected mission's title may be proposed again.
func (ev *Evolution) duplicateOf(id, title string) (string, bool) {
	if m, ok := ev.Mission(id); ok {
		return fmt.Sprintf("mission id %s was already proposed (round %d, %s)", id, m.Round, m.Stage), true
	}
	want := normTitle(title)
	for _, m := range ev.Missions {
		if normTitle(m.Title) != want {
			continue
		}
		switch {
		case m.Open():
			return fmt.Sprintf("open mission %s already has the title %q", m.ID, m.Title), true
		case m.Stage == "integrated":
			return fmt.Sprintf("mission %s with the title %q was already integrated as %s", m.ID, m.Title, m.Commit), true
		}
	}
	return "", false
}

// loopNote is the roadmap note a proposal adds.
func loopNote(mission string) string { return "loop-" + mission }

// FoldDirectives replays the charter and prompts.
func FoldDirectives(entries []JournalEntry) Directives {
	d := Directives{Prompts: []Directive{}}
	for _, e := range entries {
		switch e.Kind {
		case JournalCharter:
			d.Charter = &Directive{Rev: e.Rev, Kind: "charter", Text: e.Text, Author: e.Author, At: e.At}
		case JournalPrompt:
			d.Prompts = append(d.Prompts, Directive{Rev: e.Rev, Kind: "prompt", Text: e.Text, Author: e.Author, At: e.At})
		}
	}
	return d
}

// FoldEvolution replays the loop entries into its state.
func FoldEvolution(entries []JournalEntry) Evolution {
	ev := Evolution{Head: uint64(len(entries)), Missions: []LoopMission{}, Scoreboard: []VersionScore{}, Screens: []ScreenPair{}, Timeline: []LoopStep{}, index: map[string]int{}}
	ev.Directives = FoldDirectives(entries)
	scores := map[string]int{}
	score := func(v string) *VersionScore {
		if v == "" {
			v = ev.Promoted
		}
		if v == "" {
			v = Unpromoted
		}
		i, ok := scores[v]
		if !ok {
			i = len(ev.Scoreboard)
			scores[v] = i
			ev.Scoreboard = append(ev.Scoreboard, VersionScore{Version: v})
		}
		return &ev.Scoreboard[i]
	}
	rounds := 0
	for _, e := range entries {
		if !loopKinds[e.Kind] || e.Loop == nil {
			continue
		}
		l := *e.Loop
		ev.Timeline = append(ev.Timeline, LoopStep{Origin: e.Origin, LoopEvent: l, Rev: e.Rev, At: e.At, Type: e.Kind})
		c := &ev.Counters
		c.Tokens += l.Tokens
		rounds = max(rounds, l.Round)
		var m *LoopMission
		if i, ok := ev.index[l.Mission]; ok && missionStep[e.Kind] {
			m = &ev.Missions[i]
		}
		if e.Kind == LoopProposed && m == nil {
			ev.index[l.Mission] = len(ev.Missions)
			ev.Missions = append(ev.Missions, LoopMission{Origin: e.Origin, ID: l.Mission, Title: l.Title, Round: l.Round, Note: loopNote(l.Mission), ProposedRev: e.Rev})
			m = &ev.Missions[len(ev.Missions)-1]
			c.Proposed++
		}
		if m != nil {
			m.Stage = strings.TrimPrefix(e.Kind, "loop.")
			m.Tokens += l.Tokens
			if l.Diffstat != "" {
				m.Diffstat = l.Diffstat
			}
			if l.Commit != "" {
				m.Commit = l.Commit
			}
			if l.Reason != "" {
				m.Reason = l.Reason
			}
		}
		switch e.Kind {
		case LoopRound:
			c.Rounds++
		case LoopGate:
			c.GateRuns++
			if l.Pass != nil && *l.Pass {
				c.GatePasses++
			}
		case LoopIntegrated:
			c.Accepted++
			ev.Tip, ev.TipVersion, ev.TipRev = l.Commit, l.Version, e.Rev
			s := score(l.Version)
			s.Accepted++
			if m != nil {
				m.Version = s.Version
			}
		case LoopRejected:
			c.Rejected++
			s := score(l.Version)
			s.Rejected++
			if m != nil {
				m.Version = s.Version
			}
		case LoopPromoted:
			ev.Promoted, ev.PromotedCommit = l.Version, l.Commit
		case LoopScreenshots:
			ev.Screens = append(ev.Screens, ScreenPair{Rev: e.Rev, At: e.At, Round: l.Round, Mission: l.Mission, Before: l.Before, After: l.After})
		}
		if l.Tokens != 0 {
			score(l.Version).Tokens += l.Tokens
		}
	}
	ev.Counters.Rounds = max(ev.Counters.Rounds, rounds)
	if ev.Counters.Accepted > 0 {
		ev.Counters.TokensPerAccepted = float64(ev.Counters.Tokens) / float64(ev.Counters.Accepted)
	}
	ev.On = len(ev.Timeline) > 0 || ev.Directives.Charter != nil
	return ev
}

// Directives returns the current charter and the prompts, newest last.
func (s *Store) Directives() Directives {
	s.mu.Lock()
	entries := s.journal
	s.mu.Unlock()
	return FoldDirectives(entries)
}

// Evolution returns the loop's state.
func (s *Store) Evolution() Evolution {
	s.mu.Lock()
	entries := s.journal
	s.mu.Unlock()
	return FoldEvolution(entries)
}

// journalChange appends what build returns, under the store lock.
func (s *Store) journalChange(build func() ([]JournalEntry, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fault != nil {
		return s.fault
	}
	entries, err := build()
	if err != nil || len(entries) == 0 {
		return err
	}
	if err := s.appendJournal(entries); err != nil {
		s.fault = fmt.Errorf("append journal: %w", err)
		return s.fault
	}
	return nil
}

// AddDirective records a charter (replacing the previous one) or a prompt.
func (s *Store) AddDirective(kind, text, author string) (Directive, error) {
	text = strings.TrimSpace(text)
	switch {
	case kind != "charter" && kind != "prompt":
		return Directive{}, invalidf("kind must be charter or prompt")
	case text == "" || len(text) > 16<<10:
		return Directive{}, invalidf("a text of 1 to 16384 bytes is required")
	case len(author) > 100:
		return Directive{}, invalidf("author too long")
	}
	if author == "" {
		author = "operator"
	}
	e := JournalEntry{Kind: "directive." + kind, Text: text, Author: author}
	var rev uint64
	if err := s.journalChange(func() ([]JournalEntry, error) {
		rev = uint64(len(s.journal)) + 1
		return []JournalEntry{e}, nil
	}); err != nil {
		return Directive{}, err
	}
	s.mu.Lock()
	last := s.journal[rev-1]
	s.mu.Unlock()
	return Directive{Rev: last.Rev, Kind: kind, Text: last.Text, Author: last.Author, At: last.At}, nil
}

var commitPattern = regexp.MustCompile(`^[0-9a-f]{4,64}$`)

// ValidScreen reports whether name is a screenshot file name: one path
// segment ending in .png.
func ValidScreen(name string) bool {
	return segment.MatchString(name) && strings.HasSuffix(name, ".png") && !strings.Contains(name, "..")
}

func (in LoopEventIn) validate() error {
	l := in.LoopEvent
	switch {
	case !loopKinds[in.Type]:
		return invalidf("unknown loop event type %q", in.Type)
	case l.Round < 0 || l.Tokens < 0:
		return invalidf("round and tokens cannot be negative")
	case len(l.Title) > 200 || len(l.Stage) > 40 || len(l.Version) > 100 || len(l.Reason) > 8<<10 || len(l.Diffstat) > 8<<10 || len(in.Why) > 8<<10:
		return invalidf("title, stage, version, reason, diffstat or why too large")
	case l.Commit != "" && !commitPattern.MatchString(l.Commit):
		return invalidf("commit must be a hex sha")
	case in.CausedBy != nil && (in.CausedBy.Node == "" || len(in.CausedBy.Node) > 200):
		return invalidf("caused_by needs a node")
	}
	if err := validAt(in.At); err != nil {
		return err
	}
	if missionStep[in.Type] || l.Mission != "" {
		if !segment.MatchString(l.Mission) || len(l.Mission) > 90 {
			return invalidf("a valid mission id of at most 90 bytes is required")
		}
	}
	switch in.Type {
	case LoopProposed:
		if strings.TrimSpace(l.Title) == "" || in.CausedBy == nil || strings.TrimSpace(in.Why) == "" {
			return invalidf("a proposal needs a title, caused_by and why")
		}
	case LoopGate:
		if l.Pass == nil {
			return invalidf("a gate needs pass")
		}
	case LoopIntegrated:
		if l.Commit == "" {
			return invalidf("an integration needs its commit")
		}
	case LoopRejected:
		if strings.TrimSpace(l.Reason) == "" {
			return invalidf("a rejection needs its reason")
		}
	case LoopPromoted:
		if l.Commit == "" || strings.TrimSpace(l.Version) == "" {
			return invalidf("a promotion needs a commit and a version")
		}
	case LoopScreenshots:
		if !ValidScreen(l.Before) || !ValidScreen(l.After) {
			return invalidf("before and after must be .png names in the screens dir")
		}
	}
	return nil
}

// AppendLoop records one loop event. A proposal that repeats an earlier
// one, a step of a closed or unknown mission, or a promotion of anything
// but the integration tip is a conflict. A proposal adds a roadmap note
// citing its cause; the integration marks that note done.
func (s *Store) AppendLoop(in LoopEventIn) (LoopStep, error) {
	if err := in.validate(); err != nil {
		return LoopStep{}, err
	}
	l := in.LoopEvent
	var rev uint64
	err := s.journalChange(func() ([]JournalEntry, error) {
		ev := FoldEvolution(s.journal)
		e := JournalEntry{Kind: in.Type, Origin: in.Origin, Loop: &l}
		out := []JournalEntry{e}
		m, known := ev.Mission(l.Mission)
		switch {
		case in.Type == LoopProposed:
			if why, dup := ev.duplicateOf(l.Mission, l.Title); dup {
				return nil, fmt.Errorf("%w: %s", ErrConflict, why)
			}
			g := FoldGraph(s.journal, uint64(len(s.journal)))
			note := loopNote(l.Mission)
			if _, exists := g.Node(note); exists {
				return nil, fmt.Errorf("%w: node %s exists", ErrConflict, note)
			}
			cause := in.CausedBy.Node + " (event " + strconv.FormatUint(in.CausedBy.Event, 10) + ")"
			body := fmt.Sprintf("Proposed by the loop in round %d.\nCause: %s.\nWhy: %s", l.Round, cause, in.Why)
			out = append(out, JournalEntry{Kind: JournalNodeAdded, Node: note, NodeKind: KindNote, Title: l.Title, Body: body, Author: "loop", To: NodeTodo, Origin: in.Origin})
		case missionStep[in.Type] && !known:
			return nil, fmt.Errorf("%w: mission %s was never proposed", ErrMissing, l.Mission)
		case missionStep[in.Type] && !m.Open():
			return nil, fmt.Errorf("%w: mission %s is already %s", ErrConflict, l.Mission, m.Stage)
		case in.Type == LoopPromoted && (ev.Tip == "" || l.Commit != ev.Tip):
			return nil, fmt.Errorf("%w: only the integration tip %q can be promoted", ErrConflict, ev.Tip)
		}
		rev = uint64(len(s.journal)) + 1
		if missionStep[in.Type] && in.Type != LoopProposed && l.Round == 0 {
			l.Round = m.Round
		}
		if out[0].CausedBy == nil {
			why := in.Why
			if strings.TrimSpace(why) == "" {
				why = "Loop " + strings.TrimPrefix(in.Type, "loop.") + "."
			}
			switch {
			case missionStep[in.Type]:
				out[0].Origin = autopilot.Because("loop/"+l.Mission, m.ProposedRev, why)
			case in.Type == LoopPromoted:
				out[0].Origin = autopilot.Because("integration", ev.TipRev, why)
			default:
				out[0].Origin = autopilot.Because("operator", rev, why)
			}
		}
		if in.Type == LoopIntegrated {
			g := FoldGraph(s.journal, uint64(len(s.journal)))
			if n, ok := g.Node(m.Note); ok && n.Kind == KindNote && n.State != NodeDone {
				out = append(out, JournalEntry{Kind: JournalNodeState, Node: n.ID, NodeKind: KindNote, From: n.State, To: NodeDone, Origin: autopilot.Because("loop/"+l.Mission, rev, "Integrated as "+l.Commit+".")})
			}
		}
		for i := range out {
			if in.At != nil {
				out[i].At = in.At.UTC()
			}
		}
		return out, nil
	})
	if err != nil {
		return LoopStep{}, err
	}
	s.mu.Lock()
	e := s.journal[rev-1]
	s.mu.Unlock()
	return LoopStep{Origin: e.Origin, LoopEvent: *e.Loop, Rev: e.Rev, At: e.At, Type: e.Kind}, nil
}

// Promote records the promotion of the integration tip as version.
func (s *Store) Promote(commit, version, why string) (LoopStep, error) {
	if why == "" {
		why = "Owner promoted the integration tip."
	}
	return s.AppendLoop(LoopEventIn{Type: LoopPromoted, Origin: autopilot.Origin{Why: why}, LoopEvent: LoopEvent{Commit: commit, Version: version}})
}

// ScreenPath returns the path of a screenshot in the project's screens dir.
func (s *Store) ScreenPath(name string) (string, error) {
	if !ValidScreen(name) {
		return "", invalidf("invalid screenshot name")
	}
	return filepath.Join(s.dir, "screens", name), nil
}

// evolutionRoutes registers the directives and the loop routes.
func evolutionRoutes(mux *http.ServeMux, s *Store) {
	mux.HandleFunc("GET /v1/directives", func(w http.ResponseWriter, r *http.Request) {
		write(w, 200, s.Directives())
	})
	mux.HandleFunc("POST /v1/directives", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Kind   string `json:"kind"`
			Text   string `json:"text"`
			Author string `json:"author,omitempty"`
		}
		if !decode(w, r, &in) {
			return
		}
		d, err := s.AddDirective(in.Kind, in.Text, in.Author)
		reply(w, 201, d, err)
	})
	mux.HandleFunc("GET /v1/evolution", func(w http.ResponseWriter, r *http.Request) {
		write(w, 200, s.Evolution())
	})
	mux.HandleFunc("POST /v1/evolution/events", func(w http.ResponseWriter, r *http.Request) {
		var in LoopEventIn
		if !decode(w, r, &in) {
			return
		}
		step, err := s.AppendLoop(in)
		reply(w, 201, step, err)
	})
	mux.HandleFunc("POST /v1/evolution/promote", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Commit  string `json:"commit"`
			Version string `json:"version"`
			Why     string `json:"why,omitempty"`
		}
		if !decode(w, r, &in) {
			return
		}
		step, err := s.Promote(in.Commit, in.Version, in.Why)
		reply(w, 200, step, err)
	})
	mux.HandleFunc("GET /v1/evolution/screens/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if !ValidScreen(name) {
			reply(w, 0, nil, invalidf("invalid screenshot name"))
			return
		}
		// The root keeps a symlink in the screens dir from escaping it.
		root, err := os.OpenRoot(filepath.Join(s.dir, "screens"))
		if err != nil {
			reply(w, 0, nil, ErrMissing)
			return
		}
		defer root.Close()
		f, err := root.Open(name)
		if err != nil {
			reply(w, 0, nil, ErrMissing)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			reply(w, 0, nil, ErrMissing)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, "", info.ModTime(), f)
	})
}
