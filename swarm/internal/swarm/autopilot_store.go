package swarm

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
)

func (m Mission) workspace() string {
	if m.Workspace != "" {
		return m.Workspace
	}
	return m.ID
}

func (m Mission) submittedDefinition() Definition {
	d := m.definition()
	d.Actions = d.Actions[:0]
	for _, a := range m.Actions {
		if a.Repair {
			continue
		}
		spec := a.ActionSpec
		if a.ReviewWork != "" {
			spec.DependsOn = spec.DependsOn[:len(spec.DependsOn)-1]
		}
		d.Actions = append(d.Actions, spec)
	}
	return d
}

func attemptOrigin(e JournalEntry) autopilot.Origin {
	if e.CausedBy != nil {
		return e.Origin
	}
	return autopilot.Because(autopilot.Todo(e.Mission, e.Action), e.Rev, "The todo was ready for dispatch.")
}

func (s *Store) foldEvent(e JournalEntry) {
	s.hasPlans = s.hasPlans || len(e.Requires) > 0
	foldPilot(&s.pilot, e, s.projectID)
}

func foldPilot(p *autopilot.Ledger, e JournalEntry, project string) {
	if e.Control != nil && !e.DaemonControl {
		p.Policy.Set(*e.Control)
	}
	if e.Limits != nil {
		p.Policy.Limits = *e.Limits
	}
	if e.Kind == JournalNodeAdded {
		id := e.NodeKind + "/" + project + "/" + e.Node
		origin := e.Origin
		if origin.CausedBy == nil {
			origin = autopilot.Because("operator", e.Rev, "Operator added "+e.Title+".")
		}
		p.Nodes[id] = autopilot.Node{ID: id, Origin: origin}
	}
	mid := autopilot.Mission(e.Mission)
	if e.Kind == JournalCreated || e.Kind == JournalImported {
		p.RecordMission(e.Mission, e.Rev, e.Actions)
	}
	for _, n := range e.Nodes {
		p.Nodes[n.ID] = n
		p.Last[n.ID] = e.Rev
	}
	if e.Mission != "" {
		p.Last[mid] = e.Rev
	}
	if e.Kind == "human.waiting" {
		p.Last[autopilot.Todo(e.Mission, e.Action)] = e.Rev
	}
	if e.Kind != JournalStatus {
		return
	}
	todo := autopilot.Todo(e.Mission, e.Action)
	p.Last[todo] = e.Rev
	if id := autopilot.Attempt(e.RunKey); e.To == Starting || (e.To == Running && p.Nodes[id].ID == "") {
		p.Policy.Started(e.Mission)
		p.Nodes[id] = autopilot.Node{ID: id, Origin: attemptOrigin(e)}
	}
	if e.Outcome != "" || ((e.From == Starting || e.From == Running) && (e.To == Succeeded || e.To == Failed)) {
		u := autopilot.Usage{}
		if e.Usage != nil {
			u = *e.Usage
		}
		p.Policy.Finished(e.Mission, e.At, e.To != Succeeded, u)
	}
}

// Older snapshots get the same origins the replay assigns their creation events.
func (s *Store) restoreOrigins() {
	for id, m := range s.missions {
		if m.CausedBy == nil {
			m.Origin = s.pilot.Nodes[autopilot.Mission(id)].Origin
		}
		for i, a := range m.Actions {
			if a.CausedBy == nil {
				m.Actions[i].Origin = s.pilot.Nodes[autopilot.Todo(id, a.ID)].Origin
			}
		}
		s.missions[id] = m
	}
}

func (s *Store) prepareEvents(old *Mission, m *Mission, prefix []JournalEntry, now time.Time) []JournalEntry {
	rev := uint64(len(s.journal) + len(prefix) + 1)
	var nodes []autopilot.Node
	var graph []ActionSpec
	if old == nil {
		if m.CausedBy == nil {
			m.Origin = autopilot.MissionOrigin(rev)
		}
		nodes = append(nodes, autopilot.Node{ID: autopilot.Mission(m.ID), Origin: m.Origin})
	}
	states := actionStates(*m)
	var waiting []JournalEntry
	// put may be called for a planning ledger change with shared action storage.
	m.Actions = slices.Clone(m.Actions)
	for i := range m.Actions {
		a := &m.Actions[i]
		if old == nil || i >= len(old.Actions) || a.ReviewWork != old.Actions[i].ReviewWork {
			graph = append(graph, a.ActionSpec)
		}
		if old == nil || i >= len(old.Actions) {
			if a.CausedBy == nil {
				a.Origin = autopilot.TodoOrigin(m.ID, rev)
			}
			nodes = append(nodes, autopilot.Node{ID: autopilot.Todo(m.ID, a.ID), Origin: a.Origin})
		}
		if a.Kind != "gate" && a.Kind != "human" {
			continue
		}
		ready, _ := prerequisites(*a, states)
		if a.Status != Pending || !ready {
			a.WaitingSince = nil
			continue
		}
		if a.WaitingSince == nil {
			a.WaitingSince = &now
			waiting = append(waiting, JournalEntry{Kind: "human.waiting", Mission: m.ID, Action: a.ID, MissionRev: m.Revision, Result: a.Prompt})
		}
	}
	changes := diff(old, *m)
	if len(prefix) > 0 {
		prefix[0].Nodes = nodes
		prefix[0].Graph = graph
	} else if len(changes) > 0 {
		changes[0].Nodes = nodes
		changes[0].Graph = graph
		if old == nil {
			changes[0].Origin = m.Origin
		}
	}
	for i := range changes {
		e := &changes[i]
		e.Project = s.projectID
		if e.Kind != JournalStatus {
			continue
		}
		idx := slices.IndexFunc(m.Actions, func(a Action) bool { return a.ID == e.Action })
		a := m.Actions[idx]
		if e.To == Starting {
			at := s.pilot.Last[autopilot.Todo(m.ID, a.ID)]
			for _, dep := range a.DependsOn {
				at = max(at, s.pilot.Last[autopilot.Todo(m.ID, dep)])
			}
			e.Origin = autopilot.Because(autopilot.Todo(m.ID, a.ID), at, "The prerequisites are satisfied and the scheduler reserved "+a.Worker+".")
		}
		if e.Outcome != "" {
			e.Usage = a.Usage
		}
	}
	return append(append(prefix, changes...), waiting...)
}

// A recovered planning run must publish its receipt (and any budget stop)
// before workers start the child it materialized before the crash.
func (s *Store) plannerFinished(m Mission) bool {
	if m.CausedBy == nil || !strings.HasPrefix(m.CausedBy.Node, "attempt/") {
		return true
	}
	rev := m.CausedBy.Event
	if rev == 0 || rev > uint64(len(s.journal)) {
		return false
	}
	start := s.journal[rev-1]
	parent := s.missions[start.Mission]
	return slices.ContainsFunc(parent.Actions, func(a Action) bool {
		return a.ID == start.Action && a.Status == Succeeded && autopilot.Attempt(a.RunKey) == m.CausedBy.Node
	})
}

func (s *Store) claim(item *scheduled, worker string, now time.Time) (bool, error) {
	return s.global.admit(func(stepKey string) (bool, error) { return s.claimLocal(item, worker, now, stepKey) })
}

func (s *Store) claimLocal(item *scheduled, worker string, now time.Time, stepKey string) (bool, error) {
	claimed := false
	_, err := s.change(item.mission, item.action.ID, func(a *Action, m Mission) (bool, error) {
		// Recheck under the same lock as control commands and graph edits.
		canRun, _ := prerequisites(*a, actionStates(m))
		if a.Status != Pending || !canRun || !s.plannerFinished(m) || !s.pilot.Policy.Allows(m.ID) {
			return false, nil
		}
		if task := m.PlanTask; task != nil {
			g := FoldGraph(s.journal, uint64(len(s.journal)))
			n, ok := g.Node(strings.TrimPrefix(task.Goal, "goal/"+s.projectID+"/"))
			if !ok || task.Index < 0 || task.Index >= len(n.Requires) {
				return false, fmt.Errorf("invalid goal reference in %s", m.ID)
			}
			if _, exists := s.missions[n.Requires[task.Index].Mission]; !exists && nextRequirement(g, n) != task.Index {
				return false, nil
			}
		}
		if tripped, err := s.tripGuard(m.ID, a.Attempt); tripped || err != nil {
			return false, err
		}
		claimed = true
		a.EngineVersion, a.Model = "", ""
		a.Usage = nil
		a.RunKey = stepKey
		if a.RunKey == "" {
			a.RunKey = newRunKey()
		}
		a.Started = m.Revision
		a.Status = Starting
		a.Attempt++
		a.Worker = worker
		a.StartedAt = &now
		a.SessionID, a.Error, a.Outcome, a.NextAt, a.ExitCode, a.Output, a.Proof = "", "", "", nil, nil, nil, nil
		item.action = *a
		return true, nil
	})
	return claimed, err
}

func (s *Store) record(e JournalEntry) error {
	if s.fault != nil {
		return s.fault
	}
	if err := s.appendJournal([]JournalEntry{e}); err != nil {
		s.fault = fmt.Errorf("append autopilot event: %w", err)
	}
	return s.fault
}
func (s *Store) tripGuard(mission string, attempts int) (bool, error) {
	g := s.pilot.Policy.Guard(mission, s.now(), attempts)
	if g == nil {
		return false, nil
	}
	if s.pilot.Policy.Controls[g.Key()] != *g {
		e := JournalEntry{Kind: "autopilot.guard", Mission: g.Mission, Control: g}
		for i := len(s.journal) - 1; i >= 0; i-- {
			cause := s.journal[i]
			if cause.Limits != nil {
				e.Origin = autopilot.Because("operator", cause.Rev, g.Reason)
				break
			}
			if cause.Outcome != "" && (g.Mission == "" || g.Mission == cause.Mission) {
				e.Origin = autopilot.Because(autopilot.Attempt(cause.RunKey), cause.Rev, g.Reason)
				break
			}
		}
		return true, s.record(e)
	}
	return true, nil
}

func (s *Store) localScope(scope autopilot.Scope) (autopilot.Scope, error) {
	if scope.Project != "" && scope.Project != s.projectID {
		return scope, invalidf("invalid scope for this project")
	}
	if scope.Mission == "" {
		scope.Project = s.projectID
	} else if !segment.MatchString(scope.Mission) {
		return scope, invalidf("invalid mission")
	}
	if scope.Mission != "" {
		scope.Project = ""
	}
	return scope, nil
}
func (s *Store) command(scope autopilot.Scope, verb string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	scope, err := s.localScope(scope)
	if err != nil {
		return err
	}
	mode := autopilot.CommandMode(verb)
	if mode == "step" && s.pilot.Policy.Controls[scope.Key()].Mode == "step" {
		return fmt.Errorf("%w: a step is already queued for this scope", ErrConflict)
	}
	if mode == "" {
		return fmt.Errorf("%w: unknown autopilot command", ErrInvalid)
	}
	control := autopilot.Control{Scope: scope, Mode: mode, Reason: "Operator requested " + verb + "."}
	return s.record(JournalEntry{Kind: "autopilot." + verb, Mission: scope.Mission, Project: scope.Project, Control: &control})
}
func (s *Store) setLimits(l autopilot.Limits) error {
	if !l.Valid() {
		return fmt.Errorf("%w: invalid autopilot limits", ErrInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.record(JournalEntry{Kind: "autopilot.limits", Limits: &l})
}

// HumanItem is a gate or manual action currently waiting in its project.
type HumanItem struct {
	Mission string    `json:"mission"`
	Project string    `json:"project"`
	ID      string    `json:"id"`
	Kind    string    `json:"kind"`
	Prompt  string    `json:"prompt"`
	Since   time.Time `json:"since"`
}

// PilotStatus contains the controls, queue, usage and goals for one project.
type PilotStatus struct {
	Scope    autopilot.Scope              `json:"scope"`
	Mode     string                       `json:"mode"`
	Reason   string                       `json:"reason"`
	Head     uint64                       `json:"head"`
	Workers  int                          `json:"max_workers"`
	Active   int                          `json:"active"`
	Controls map[string]autopilot.Control `json:"controls"`
	Limits   autopilot.Limits             `json:"limits"`
	Today    autopilot.Usage              `json:"usage_today"`
	Usage    map[string]autopilot.Usage   `json:"mission_usage"`
	Waiting  []HumanItem                  `json:"waiting_on_human"`
	Goals    []GraphNode                  `json:"goals"`
}

func (s *Store) AutopilotStatus(workers int, scope autopilot.Scope) (PilotStatus, error) {
	global := s.global.Status()
	scope, err := s.localScope(scope)
	if err != nil {
		return PilotStatus{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pilot.Policy
	status := PilotStatus{Head: uint64(len(s.journal)), Workers: workers, Controls: maps.Clone(p.Controls), Limits: p.Limits, Today: p.DayUsage[s.now().UTC().Format(time.DateOnly)], Usage: maps.Clone(p.MissionUsage), Waiting: []HumanItem{}, Goals: []GraphNode{}}
	status.Controls["global"] = global
	status.Scope = scope
	effective := p.Effective(scope.Mission)
	if global.Mode == "paused" || global.Mode == "draining" || effective.Mode == "running" {
		effective = global
	}
	status.Mode, status.Reason = effective.Mode, effective.Reason
	for _, id := range slices.Sorted(maps.Keys(s.missions)) {
		m := s.missions[id]
		if scope.Mission != "" && m.ID != scope.Mission {
			delete(status.Usage, m.ID)
			continue
		}
		for _, a := range m.Actions {
			if a.Status == Starting || a.Status == Running {
				status.Active++
			}
			if a.WaitingSince != nil {
				status.Waiting = append(status.Waiting, HumanItem{m.ID, s.projectID, a.ID, a.Kind, a.Prompt, *a.WaitingSince})
			}
		}
	}
	slices.SortStableFunc(status.Waiting, func(a, b HumanItem) int { return a.Since.Compare(b.Since) })
	status.Goals = graphGoals(FoldGraph(s.journal, uint64(len(s.journal))))
	return status, s.fault
}

func graphGoals(graph Graph) []GraphNode {
	goals := []GraphNode{}
	for _, n := range graph.Nodes {
		if n.Kind == KindGoal {
			goals = append(goals, n)
		}
	}
	return goals
}

func (s *Store) chain(id string) ([]autopilot.Node, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	chain, ok := s.pilot.Chain(id)
	if !ok {
		return nil, ErrMissing
	}
	return chain, nil
}

func (s *Store) resolve(mission, id, verb, message string) (Mission, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fault != nil {
		return Mission{}, s.fault
	}
	m, ok := s.missions[mission]
	idx := slices.IndexFunc(m.Actions, func(a Action) bool { return a.ID == id })
	if !ok || idx < 0 {
		return Mission{}, ErrMissing
	}
	m.Actions = slices.Clone(m.Actions)
	a := &m.Actions[idx]
	if (verb == "done" && a.Kind != "human") || ((verb == "approve" || verb == "reject") && a.Kind != "gate") {
		return Mission{}, fmt.Errorf("%w: incompatible human decision", ErrConflict)
	}
	if verb != "done" && (verb != "approve" && verb != "reject" || strings.TrimSpace(message) == "") {
		return Mission{}, fmt.Errorf("%w: approve or reject with a comment", ErrInvalid)
	}
	if verb != "reject" && a.Status == Succeeded && a.Proof != nil && a.Proof.Text == message {
		return m, nil
	}
	if a.WaitingSince == nil {
		return Mission{}, fmt.Errorf("%w: this node is not waiting for a human", ErrConflict)
	}
	m.Revision++
	kind := map[string]string{"approve": "gate.approved", "reject": "gate.rejected", "done": "human.done"}[verb]
	e := JournalEntry{Kind: kind, Mission: m.ID, MissionRev: m.Revision, Action: id, Result: message, Origin: autopilot.Because(autopilot.Todo(m.ID, id), s.pilot.Last[autopilot.Todo(m.ID, id)], "Operator decision.")}
	if verb == "reject" {
		if len(m.Actions) >= 1000 {
			return Mission{}, fmt.Errorf("%w: mission action limit reached", ErrConflict)
		}
		rev := uint64(len(s.journal) + 1)
		repairID := fmt.Sprintf("repair-%d", rev)
		for n := 1; slices.ContainsFunc(m.Actions, func(a Action) bool { return a.ID == repairID }); n++ {
			repairID = fmt.Sprintf("repair-%d-%d", rev, n)
		}
		deps := slices.Clone(a.DependsOn)
		var prompt strings.Builder
		fmt.Fprintf(&prompt, "Revise the work reviewed by %s.\nReview: %s\nReviewer feedback: %s", id, a.Prompt, message)
		for _, prior := range m.Actions {
			if slices.Contains(deps, prior.ID) && prior.Proof != nil {
				fmt.Fprintf(&prompt, "\n%s: %s", prior.ID, prior.Proof.Text)
			}
		}
		repair := Action{ActionSpec: ActionSpec{ID: repairID, Kind: "gnosh", Prompt: prompt.String(), DependsOn: deps}, Status: Pending, Repair: true, Origin: autopilot.Because(autopilot.Todo(m.ID, id), rev, "Reviewer requested changes: "+message)}
		if a.ReviewWork != "" {
			deps = deps[:len(deps)-1]
		}
		a.DependsOn = append(slices.Clone(deps), repairID)
		a.ReviewWork = repairID
		m.Actions = append(m.Actions, repair)
		e.Actions = []string{repairID}
	} else {
		a.Status = Succeeded
		a.Proof = proof(message)
		a.Ended = m.Revision
	}
	return s.putEvents(m, []JournalEntry{e})
}

// pilotAt uses the same fold as live admission so the history view can show
// the pause, budget and goal state at the selected global revision.
func (s *Store) pilotAt(at uint64) map[string]any {
	s.mu.Lock()
	entries := s.journal[:min(at, uint64(len(s.journal)))]
	s.mu.Unlock()
	p := autopilot.NewLedger(s.projectID)
	for _, e := range entries {
		foldPilot(&p, e, s.projectID)
	}

	return map[string]any{"controls": p.Policy.Controls, "limits": p.Policy.Limits, "goals": graphGoals(FoldGraph(entries, at)), "mission_usage": p.Policy.MissionUsage, "day_usage": p.Policy.DayUsage}
}
