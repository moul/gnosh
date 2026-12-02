package swarm

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
)

// Graph journal entry kinds. The project graph grows only by these and by
// mission entries: nothing in it is a static seed.
const (
	JournalNodeAdded   = "node.added"
	JournalNodeUpdated = "node.updated"
	JournalNodeState   = "node.state"
	JournalEdgeAdded   = "edge.added"
	JournalEdgeRemoved = "edge.removed"
	JournalScore       = "goal.score"
)

// Node kinds. Notes and goals are never executed: the scheduler only ever
// reads mission actions.
const (
	KindNote    = "note"
	KindGoal    = "goal"
	KindMission = "mission"
)

// Node states, shared by every kind in the graph.
const (
	NodeTodo   = "todo"
	NodeActive = "active"
	NodeDone   = "done"
	NodeFailed = "failed"
)

// NodeSpec creates or edits a note or a goal. At, when set, records the
// event at that time instead of now (for facts that happened earlier).
type NodeSpec struct {
	DependsOn []string                `json:"depends_on,omitempty"` // add these edges with the node
	Requires  []autopilot.Requirement `json:"requires,omitempty"`
	Kind      string                  `json:"kind"`
	Title     string                  `json:"title"`
	Body      string                  `json:"body,omitempty"`
	State     string                  `json:"state,omitempty"` // notes only: todo or done
	Author    string                  `json:"author,omitempty"`
	Links     []string                `json:"links,omitempty"`
	At        *time.Time              `json:"at,omitempty"`
}

// StateChange is one state of a node from a revision on.
type StateChange struct {
	Rev   uint64    `json:"rev"`
	At    time.Time `json:"at"`
	State string    `json:"state"`
}

// ScorePoint is one recorded score of a goal and what produced it.
type ScorePoint struct {
	Rev     uint64    `json:"rev"`
	At      time.Time `json:"at"`
	Value   float64   `json:"value"`
	Metric  string    `json:"metric,omitempty"`
	Version string    `json:"version"` // the version that produced the score
	Build   string    `json:"build,omitempty"`
}

// GraphNode is a note, goal or mission of the project graph.
type GraphNode struct {
	autopilot.Origin
	Requires []autopilot.Requirement `json:"requires,omitempty"`
	ID       string                  `json:"id"`
	Kind     string                  `json:"kind"`
	Title    string                  `json:"title"`
	Body     string                  `json:"body,omitempty"`
	State    string                  `json:"state"`
	Author   string                  `json:"author,omitempty"`
	Links    []string                `json:"links,omitempty"`
	DoneAt   *time.Time              `json:"done_at,omitempty"`
	AddedRev uint64                  `json:"added_rev"`
	AddedAt  time.Time               `json:"added_at"`
	States   []StateChange           `json:"states"`
	Scores   []ScorePoint            `json:"scores,omitempty"`
}

// GraphEdge is "From depends on To".
type GraphEdge struct {
	Required   bool      `json:"required,omitempty"`
	From       string    `json:"from"`
	To         string    `json:"to"`
	AddedRev   uint64    `json:"added_rev"`
	AddedAt    time.Time `json:"added_at"`
	RemovedRev uint64    `json:"removed_rev,omitempty"`
}

// GraphEvent is one step of the graph's growth, for the timeline.
type GraphEvent struct {
	autopilot.Origin
	Stamp
	Rev     uint64    `json:"rev"`
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Node    string    `json:"node,omitempty"`
	Target  string    `json:"target,omitempty"`
	Title   string    `json:"title,omitempty"`
	State   string    `json:"state,omitempty"`
	Value   *float64  `json:"value,omitempty"`
	Version string    `json:"version,omitempty"`
}

// Graph is the project graph replayed up to Rev.
type Graph struct {
	Rev    uint64       `json:"rev"`
	Head   uint64       `json:"head"`
	Nodes  []GraphNode  `json:"nodes"`
	Edges  []GraphEdge  `json:"edges"`
	Events []GraphEvent `json:"events"`
}

// Node returns the node id, if present.
func (g Graph) Node(id string) (GraphNode, bool) {
	for _, n := range g.Nodes {
		if n.ID == id {
			return n, true
		}
	}
	return GraphNode{}, false
}

var missionNodeState = map[string]string{Pending: NodeTodo, Running: NodeActive, Succeeded: NodeDone, Failed: NodeFailed}

// FoldGraph replays entries with Rev <= rev into the project graph. A
// goal's state derives from its dependencies after every event, so the
// replay at any index shows the graph as it was then.
func FoldGraph(entries []JournalEntry, rev uint64) Graph {
	g := Graph{Head: uint64(len(entries)), Nodes: []GraphNode{}, Edges: []GraphEdge{}, Events: []GraphEvent{}}
	index := map[string]int{}
	actions := map[string]map[string]string{}
	setState := func(n *GraphNode, state string, e JournalEntry) bool {
		if n.State == state {
			return false
		}
		n.State = state
		n.States = append(n.States, StateChange{Rev: e.Rev, At: e.At, State: state})
		if state == NodeDone {
			at := e.At
			n.DoneAt = &at
		} else {
			n.DoneAt = nil
		}
		return true
	}
	for _, e := range entries {
		if e.Rev > rev {
			break
		}
		g.Rev = e.Rev
		base := GraphEvent{Rev: e.Rev, At: e.At, Origin: e.Origin, Stamp: Stamp{Build: e.Build, Driver: e.Driver, Engine: e.Engine}}
		ev := base
		ev.Kind, ev.Node, ev.Target, ev.Title, ev.State = e.Kind, e.Node, e.Target, e.Title, e.To
		record := true
		switch {
		case e.Mission != "" && e.MissionRev != 0:
			if actions[e.Mission] == nil {
				actions[e.Mission] = map[string]string{}
			}
			for _, id := range e.Actions {
				if _, ok := actions[e.Mission][id]; !ok {
					actions[e.Mission][id] = Pending
				}
			}
			if e.Action != "" && e.Kind == JournalStatus {
				actions[e.Mission][e.Action] = e.To
			}
			m := Mission{}
			for _, st := range actions[e.Mission] {
				m.Actions = append(m.Actions, Action{Status: st})
			}
			state := missionNodeState[m.status()]
			i, ok := index[e.Mission]
			if !ok {
				index[e.Mission] = len(g.Nodes)
				g.Nodes = append(g.Nodes, GraphNode{Origin: e.Origin, ID: e.Mission, Kind: KindMission, Title: e.Mission, AddedRev: e.Rev, AddedAt: e.At, States: []StateChange{}})
				i = len(g.Nodes) - 1
				ev.Kind, ev.Node, ev.Title = JournalNodeAdded, e.Mission, e.Mission
				setState(&g.Nodes[i], state, e)
				ev.State = state
			} else if setState(&g.Nodes[i], state, e) {
				ev.Kind, ev.Node, ev.State = JournalNodeState, e.Mission, state
			} else {
				record = false
			}
		case e.Kind == JournalNodeAdded:
			index[e.Node] = len(g.Nodes)
			n := GraphNode{Origin: e.Origin, Requires: e.Requires, ID: e.Node, Kind: e.NodeKind, Title: e.Title, Body: e.Body, Author: e.Author, Links: e.Links, AddedRev: e.Rev, AddedAt: e.At, States: []StateChange{}}
			if n.Kind == KindNote {
				setState(&n, e.To, e)
			} else {
				setState(&n, NodeTodo, e)
			}
			ev.State = n.State
			g.Nodes = append(g.Nodes, n)
		case e.Kind == JournalNodeUpdated:
			if i, ok := index[e.Node]; ok {
				n := &g.Nodes[i]
				if e.Requires != nil {
					n.Requires = e.Requires
				}
				n.Title, n.Body, n.Author, n.Links = e.Title, e.Body, e.Author, e.Links
			}
		case e.Kind == JournalNodeState:
			if i, ok := index[e.Node]; ok {
				setState(&g.Nodes[i], e.To, e)
			}
		case e.Kind == JournalEdgeAdded:
			g.Edges = append(g.Edges, GraphEdge{From: e.Node, To: e.Target, AddedRev: e.Rev, AddedAt: e.At})
		case e.Kind == JournalEdgeRemoved:
			for i := range g.Edges {
				if g.Edges[i].From == e.Node && g.Edges[i].To == e.Target && g.Edges[i].RemovedRev == 0 {
					g.Edges[i].RemovedRev = e.Rev
				}
			}
		case e.Kind == JournalScore:
			if i, ok := index[e.Node]; ok && e.Value != nil {
				g.Nodes[i].Scores = append(g.Nodes[i].Scores, ScorePoint{Rev: e.Rev, At: e.At, Value: *e.Value, Metric: e.Metric, Version: e.Version, Build: e.Build})
			}
			ev.Value, ev.Version = e.Value, e.Version
		default:
			record = false
		}
		if record {
			g.Events = append(g.Events, ev)
		}
		addEdge := func(from, to string, required bool) {
			g.Edges = append(g.Edges, GraphEdge{From: from, To: to, Required: required, AddedRev: e.Rev, AddedAt: e.At})
			edge := base
			edge.Kind, edge.Node, edge.Target = JournalEdgeAdded, from, to
			g.Events = append(g.Events, edge)
		}
		for _, dep := range e.Dependencies {
			addEdge(e.Node, dep, false)
		}
		// Materialize required edges once their mission appears in the graph.
		if len(e.Requires) > 0 || ev.Kind == JournalNodeAdded && e.Mission != "" {
			for _, n := range g.Nodes {
				for _, r := range n.Requires {
					if n.ID != e.Node && r.Mission != e.Mission {
						continue
					}
					if _, ok := index[r.Mission]; !ok {
						continue
					}
					i := slices.IndexFunc(g.Edges, func(edge GraphEdge) bool { return edge.From == n.ID && edge.To == r.Mission && edge.RemovedRev == 0 })
					if i < 0 {
						addEdge(n.ID, r.Mission, true)
					} else {
						g.Edges[i].Required = true
					}
				}
			}
		}
		// Goals derive their state from their dependencies.
		for _, d := range deriveGoals(g.Nodes, g.Edges, index) {
			if setState(&g.Nodes[d.i], d.state, e) {
				change := base
				change.Kind, change.Node, change.State = JournalNodeState, g.Nodes[d.i].ID, d.state
				g.Events = append(g.Events, change)
			}
		}
	}
	return g
}

type derived struct {
	i     int
	state string
}

// GoalState derives a goal's state from the states of its dependencies:
// done when all are done, failed when one failed, active when one is
// active or done, todo otherwise (and with no dependency).
func GoalState(deps []string) string {
	if len(deps) == 0 {
		return NodeTodo
	}
	done, failed, moving := 0, false, false
	for _, s := range deps {
		switch s {
		case NodeDone:
			done++
			moving = true
		case NodeFailed:
			failed = true
		case NodeActive:
			moving = true
		}
	}
	switch {
	case done == len(deps):
		return NodeDone
	case failed:
		return NodeFailed
	case moving:
		return NodeActive
	}
	return NodeTodo
}

func deriveGoals(nodes []GraphNode, edges []GraphEdge, index map[string]int) []derived {
	deps := map[string][]string{}
	for _, e := range edges {
		if e.RemovedRev == 0 {
			deps[e.From] = append(deps[e.From], e.To)
		}
	}
	memo := map[string]string{}
	var state func(id string, depth int) string
	state = func(id string, depth int) string {
		i, ok := index[id]
		if !ok {
			return NodeTodo
		}
		if nodes[i].Kind != KindGoal || depth > 64 {
			return nodes[i].State
		}
		if s, ok := memo[id]; ok {
			return s
		}
		var states []string
		for _, req := range nodes[i].Requires {
			if _, exists := index[req.Mission]; !exists {
				states = append(states, NodeTodo)
			}
		}
		for _, d := range deps[id] {
			states = append(states, state(d, depth+1))
		}
		memo[id] = GoalState(states)
		return memo[id]
	}
	var out []derived
	for i, n := range nodes {
		if n.Kind == KindGoal {
			out = append(out, derived{i, state(n.ID, 0)})
		}
	}
	return out
}

// Graph replays the project graph up to rev (0 or past the head: head).
func (s *Store) Graph(rev uint64) Graph {
	s.mu.Lock()
	entries := s.journal
	s.mu.Unlock()
	if rev == 0 || rev > uint64(len(entries)) {
		rev = uint64(len(entries))
	}
	return FoldGraph(entries, rev)
}

func invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func validAt(at *time.Time) error {
	if at != nil && (at.IsZero() || at.Year() < 2000 || at.After(time.Now().Add(24*time.Hour))) {
		return invalidf("the event time must be after 2000 and not in the future")
	}
	return nil
}

// graphChange computes entries against the current graph and appends them.
func (s *Store) graphChange(at *time.Time, build func(Graph) ([]JournalEntry, error)) (Graph, error) {
	if err := validAt(at); err != nil {
		return Graph{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fault != nil {
		return Graph{}, s.fault
	}
	g := FoldGraph(s.journal, uint64(len(s.journal)))
	entries, err := build(g)
	if err != nil || len(entries) == 0 {
		return g, err
	}
	for i := range entries {
		if at != nil {
			entries[i].At = at.UTC()
		}
	}
	if err := s.appendJournal(entries); err != nil {
		s.fault = fmt.Errorf("append journal: %w", err)
		return Graph{}, s.fault
	}
	return FoldGraph(s.journal, uint64(len(s.journal))), nil
}

func (spec NodeSpec) validate() error {
	switch {
	case len(spec.Requires)+len(spec.DependsOn) > 1000:
		return invalidf("too many prerequisites")
	case spec.Kind != KindNote && spec.Kind != KindGoal:
		return invalidf("kind must be note or goal")
	case strings.TrimSpace(spec.Title) == "" || len(spec.Title) > 200:
		return invalidf("a title of 1 to 200 bytes is required")
	case len(spec.Body) > 64<<10 || len(spec.Author) > 100 || len(spec.Links) > 32:
		return invalidf("body, author or links too large")
	case spec.Kind == KindNote && spec.State != "" && spec.State != NodeTodo && spec.State != NodeDone:
		return invalidf("a note is todo or done")
	case spec.Kind != KindGoal && len(spec.Requires) != 0:
		return invalidf("only goals can require mission outcomes")
	case spec.Kind == KindGoal && spec.State != "":
		return invalidf("a goal's state derives from its dependencies")
	}
	for _, l := range spec.Links {
		if l == "" || len(l) > 512 {
			return invalidf("invalid link")
		}
	}
	return nil
}

// PutNode adds the note or goal id, or edits it. It reports whether the
// graph changed.
func (s *Store) PutNode(id string, spec NodeSpec) (GraphNode, bool, error) {
	if !segment.MatchString(id) {
		return GraphNode{}, false, invalidf("invalid node id")
	}
	if err := spec.validate(); err != nil {
		return GraphNode{}, false, err
	}
	return s.putNode(id, spec, false)
}

// putNode commits a goal and its initial prerequisite edges together. The
// planner compatibility endpoint can attach requirements to an existing goal.
func (s *Store) putNode(id string, spec NodeSpec, planner bool) (GraphNode, bool, error) {
	changed := false
	g, err := s.graphChange(spec.At, func(g Graph) ([]JournalEntry, error) {
		base := JournalEntry{Requires: spec.Requires, Node: id, NodeKind: spec.Kind, Title: spec.Title, Body: spec.Body, Author: spec.Author, Links: spec.Links}
		n, ok := g.Node(id)
		if err := s.validateRequirements(g, id, spec.Requires); err != nil {
			return nil, err
		}
		extra, err := nodeDependencies(g, id, spec.DependsOn)
		if err != nil {
			return nil, err
		}
		base.Dependencies = extra
		if ok && planner {
			if n.Title != spec.Title {
				return nil, fmt.Errorf("%w: goal title differs", ErrConflict)
			}
			base.Body, base.Author, base.Links = n.Body, n.Author, n.Links
		}
		if !ok {
			if _, mission := s.missions[id]; mission {
				return nil, fmt.Errorf("%w: %q is a mission", ErrConflict, id)
			}
			base.Kind = JournalNodeAdded
			if spec.Kind == KindNote {
				base.To = spec.State
				if base.To == "" {
					base.To = NodeTodo
				}
			}
			changed = true
			return []JournalEntry{base}, nil
		}
		if n.Kind != spec.Kind {
			return nil, fmt.Errorf("%w: %q is a %s", ErrConflict, id, n.Kind)
		}
		var out []JournalEntry
		if spec.Requires != nil && len(n.Requires) > 0 && !slices.Equal(n.Requires, spec.Requires) {
			return nil, fmt.Errorf("%w: required missions already defined", ErrConflict)
		}
		if len(extra) > 0 || n.Title != base.Title || n.Body != base.Body || n.Author != base.Author || !slices.Equal(n.Links, base.Links) || (spec.Requires != nil && !slices.Equal(n.Requires, spec.Requires)) {
			base.Kind = JournalNodeUpdated
			out = append(out, base)
		}
		if spec.Kind == KindNote && spec.State != "" && spec.State != n.State {
			out = append(out, JournalEntry{Kind: JournalNodeState, Node: id, NodeKind: KindNote, From: n.State, To: spec.State})
		}
		changed = len(out) != 0
		return out, nil
	})
	if err != nil {
		return GraphNode{}, false, err
	}
	n, _ := g.Node(id)
	return n, changed, nil
}

// SetNodeState marks a note todo or done.
func (s *Store) SetNodeState(id, state string, at *time.Time) (GraphNode, error) {
	if state != NodeTodo && state != NodeDone {
		return GraphNode{}, invalidf("a note is todo or done")
	}
	g, err := s.graphChange(at, func(g Graph) ([]JournalEntry, error) {
		n, ok := g.Node(id)
		switch {
		case !ok:
			return nil, ErrMissing
		case n.Kind != KindNote:
			return nil, fmt.Errorf("%w: only a note has a state of its own; a %s derives it", ErrConflict, n.Kind)
		case n.State == state:
			return nil, nil
		}
		return []JournalEntry{{Kind: JournalNodeState, Node: id, NodeKind: KindNote, From: n.State, To: state}}, nil
	})
	if err != nil {
		return GraphNode{}, err
	}
	n, _ := g.Node(id)
	return n, nil
}

// Edge adds (or, with remove, removes) the dependency "from depends on to".
// From is a goal or a note; to is any node; cycles are refused.
func (s *Store) Edge(from, to string, remove bool, at *time.Time) (bool, error) {
	changed := false
	_, err := s.graphChange(at, func(g Graph) ([]JournalEntry, error) {
		f, ok1 := g.Node(from)
		_, ok2 := g.Node(to)
		if !ok1 || !ok2 {
			return nil, fmt.Errorf("%w: both ends of an edge must exist", ErrMissing)
		}
		if f.Kind == KindMission {
			return nil, fmt.Errorf("%w: a mission's prerequisites live in its definition", ErrInvalid)
		}
		if from == to {
			return nil, invalidf("a node cannot depend on itself")
		}
		live := map[string][]string{}
		exists := false
		for _, e := range g.Edges {
			if e.RemovedRev == 0 {
				live[e.From] = append(live[e.From], e.To)
				if e.From == from && e.To == to {
					if remove && e.Required {
						return nil, fmt.Errorf("%w: required mission outcome", ErrConflict)
					}
					exists = true
				}
			}
		}
		if remove {
			if !exists {
				return nil, nil
			}
			changed = true
			return []JournalEntry{{Kind: JournalEdgeRemoved, Node: from, Target: to}}, nil
		}
		if exists {
			return nil, nil
		}
		if err := checkEdge(live, from, to); err != nil {
			return nil, err
		}
		changed = true
		return []JournalEntry{{Kind: JournalEdgeAdded, Node: from, Target: to}}, nil
	})
	return changed, err
}

// Score appends a score of goal id, produced by version (default: this
// build).
func (s *Store) Score(id string, value float64, metric, version string, at *time.Time) (ScorePoint, error) {
	if math.IsNaN(value) || math.IsInf(value, 0) || len(metric) > 100 || len(version) > 100 {
		return ScorePoint{}, invalidf("invalid score, metric or version")
	}
	if version == "" {
		version = Build()
	}
	g, err := s.graphChange(at, func(g Graph) ([]JournalEntry, error) {
		n, ok := g.Node(id)
		if !ok {
			return nil, ErrMissing
		}
		if n.Kind != KindGoal {
			return nil, fmt.Errorf("%w: only a goal has a score", ErrConflict)
		}
		v := value
		return []JournalEntry{{Kind: JournalScore, Node: id, NodeKind: KindGoal, Value: &v, Metric: metric, Version: version}}, nil
	})
	if err != nil {
		return ScorePoint{}, err
	}
	n, _ := g.Node(id)
	return n.Scores[len(n.Scores)-1], nil
}

func checkEdge(live map[string][]string, from, to string) error {
	// Refuse a cycle: to must not reach from.
	seen := map[string]bool{}
	stack := []string{to}
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if id == from {
			return invalidf("%s already depends on %s: the edge would close a cycle", to, from)
		}
		if !seen[id] {
			seen[id] = true
			stack = append(stack, live[id]...)
		}
	}
	return nil
}
