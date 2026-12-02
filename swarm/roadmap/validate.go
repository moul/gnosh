package roadmap

import (
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"unicode"
)

type planIndex struct {
	missions            map[string]Mission
	actions             map[string]Action
	actionsByGoal       map[string][]string
	actionsByMission    map[string][]string
	prerequisites       map[string][]string
	hypothesesByMission map[string][]Hypothesis
	invalidatedBy       map[string][]string
	evidenceByObs       map[string][]string
	relaunches          []RelaunchKey
	accepted            map[RelaunchKey]bool
}

func (r Roadmap) Validate() error {
	_, err := r.index()
	return err
}

func identifier(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

func todoPath(s string) bool {
	if !identifier(s) {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

type catalog map[string]string

func (c catalog) add(id, kind, title string) error {
	if !identifier(id) || strings.TrimSpace(title) == "" {
		return fmt.Errorf("%s %q requires an ID and description", kind, id)
	}
	if previous, found := c[id]; found {
		return fmt.Errorf("%s %q reuses a %s ID", kind, id, previous)
	}
	c[id] = kind
	return nil
}

func (c catalog) refs(owner, kind string, ids ...string) error {
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if c[id] != kind {
			return fmt.Errorf("%s refers to unknown %s %q", owner, kind, id)
		}
		if seen[id] {
			return fmt.Errorf("%s repeats %s %q", owner, kind, id)
		}
		seen[id] = true
	}
	return nil
}

func (r Roadmap) index() (*planIndex, error) {
	if r.Schema != RoadmapVersion {
		return nil, fmt.Errorf("unsupported roadmap schema %q", r.Schema)
	}
	c := catalog{}
	if err := c.add(r.ID, "roadmap", r.ID); err != nil {
		return nil, err
	}
	p := &planIndex{
		missions: map[string]Mission{}, actions: map[string]Action{},
		actionsByGoal: map[string][]string{}, actionsByMission: map[string][]string{},
		prerequisites: map[string][]string{}, hypothesesByMission: map[string][]Hypothesis{},
		invalidatedBy: map[string][]string{}, evidenceByObs: map[string][]string{},
		accepted: map[RelaunchKey]bool{},
	}
	for _, g := range r.Goals {
		if err := c.add(g.ID, "goal", g.Title); err != nil {
			return nil, err
		}
		if strings.TrimSpace(g.Criterion) == "" {
			return nil, fmt.Errorf("goal %q needs a success criterion", g.ID)
		}
	}
	projects := map[string]bool{}
	for _, m := range r.Missions {
		if err := c.add(m.ID, "mission", m.Title); err != nil {
			return nil, err
		}
		if !identifier(m.Project) || !todoPath(m.RootTodo) || projects[m.Project] {
			return nil, fmt.Errorf("mission %q needs a distinct project and a valid root todo", m.ID)
		}
		projects[m.Project] = true
		p.missions[m.ID] = m
	}
	type binding struct{ mission, todo string }
	bound := map[binding]bool{}
	for _, a := range r.Actions {
		if err := c.add(a.ID, "action", a.Title); err != nil {
			return nil, err
		}
		if err := c.refs(a.ID, "mission", a.MissionID); err != nil {
			return nil, err
		}
		if len(a.GoalIDs) == 0 {
			return nil, fmt.Errorf("action %q needs a goal", a.ID)
		}
		if err := c.refs(a.ID, "goal", a.GoalIDs...); err != nil {
			return nil, err
		}
		if a.Todo != "" {
			b := binding{a.MissionID, a.Todo}
			if !todoPath(a.Todo) || !strings.HasPrefix(a.Todo, p.missions[a.MissionID].RootTodo+"/") || bound[b] {
				return nil, fmt.Errorf("action %q needs a distinct todo inside mission %q", a.ID, a.MissionID)
			}
			bound[b] = true
		}
		p.actions[a.ID] = a
		p.actionsByMission[a.MissionID] = append(p.actionsByMission[a.MissionID], a.ID)
		for _, g := range a.GoalIDs {
			p.actionsByGoal[g] = append(p.actionsByGoal[g], a.ID)
		}
	}
	if err := p.indexBlocks(r.Blocks, c); err != nil {
		return nil, err
	}
	for _, h := range r.Hypotheses {
		if err := c.add(h.ID, "hypothesis", h.Statement); err != nil {
			return nil, err
		}
		if err := c.refs(h.ID, "mission", h.MissionID); err != nil {
			return nil, err
		}
		p.hypothesesByMission[h.MissionID] = append(p.hypothesesByMission[h.MissionID], h)
	}
	if err := p.indexFeedback(r, c); err != nil {
		return nil, err
	}
	for _, e := range r.Evidence {
		if err := c.add(e.ID, "evidence", e.URI); err != nil {
			return nil, err
		}
		if err := c.refs(e.ID, "observation", e.ObservationID); err != nil {
			return nil, err
		}
		digest, err := hex.DecodeString(e.SHA256)
		if err != nil || len(digest) != 32 || strings.ToLower(e.SHA256) != e.SHA256 {
			return nil, fmt.Errorf("evidence %q needs a lowercase SHA-256 digest", e.ID)
		}
		if _, err := url.Parse(e.URI); err != nil || !identifier(e.URI) {
			return nil, fmt.Errorf("evidence %q has an invalid URI reference", e.ID)
		}
		p.evidenceByObs[e.ObservationID] = append(p.evidenceByObs[e.ObservationID], e.ID)
	}
	return p, nil
}

// Only hard edges enter Kahn's algorithm. An unresolved vertex implies a cycle.
func (p *planIndex) indexBlocks(edges []Block, c catalog) error {
	seen := map[Block]bool{}
	next := map[string][]string{}
	degree := map[string]int{}
	for _, edge := range edges {
		if err := c.refs("blocking edge", "mission", edge.PrerequisiteID); err != nil {
			return err
		}
		if err := c.refs("blocking edge", "mission", edge.DependentID); err != nil {
			return err
		}
		if seen[edge] {
			return fmt.Errorf("duplicate blocking edge %+v", edge)
		}
		seen[edge] = true
		next[edge.PrerequisiteID] = append(next[edge.PrerequisiteID], edge.DependentID)
		p.prerequisites[edge.DependentID] = append(p.prerequisites[edge.DependentID], edge.PrerequisiteID)
		degree[edge.DependentID]++
	}
	var ready []string
	for id := range p.missions {
		if degree[id] == 0 {
			ready = append(ready, id)
		}
	}
	visited := 0
	for len(ready) > 0 {
		id := ready[0]
		ready = ready[1:]
		visited++
		for _, dependent := range next[id] {
			degree[dependent]--
			if degree[dependent] == 0 {
				ready = append(ready, dependent)
			}
		}
	}
	if visited != len(p.missions) {
		return fmt.Errorf("blocking mission dependencies contain a cycle")
	}
	return nil
}

func (p *planIndex) indexFeedback(r Roadmap, c catalog) error {
	targets := map[string][]string{}
	rules := map[RelaunchRule]bool{}
	for _, rule := range r.OnInvalidation {
		if err := c.refs("relaunch rule", "hypothesis", rule.HypothesisID); err != nil {
			return err
		}
		if err := c.refs("relaunch rule", "mission", rule.MissionID); err != nil {
			return err
		}
		if rules[rule] {
			return fmt.Errorf("duplicate relaunch rule %+v", rule)
		}
		rules[rule] = true
		targets[rule.HypothesisID] = append(targets[rule.HypothesisID], rule.MissionID)
	}
	candidates := map[RelaunchKey]bool{}
	for _, o := range r.Observations {
		if err := c.add(o.ID, "observation", o.Summary); err != nil {
			return err
		}
		if err := c.refs(o.ID, "action", o.ActionID); err != nil {
			return err
		}
		if o.RecordedAt.IsZero() || (o.MemCursor != "" && (!identifier(o.MemCursor) || p.actions[o.ActionID].Todo == "")) {
			return fmt.Errorf("observation %q has an invalid timestamp or mem reference", o.ID)
		}
		if err := c.refs(o.ID, "hypothesis", o.Invalidates...); err != nil {
			return err
		}
		for _, h := range o.Invalidates {
			p.invalidatedBy[h] = append(p.invalidatedBy[h], o.ID)
			for _, mission := range targets[h] {
				k := RelaunchKey{ObservationID: o.ID, MissionID: mission}
				if !candidates[k] {
					candidates[k] = true
					p.relaunches = append(p.relaunches, k)
				}
			}
		}
	}
	for _, k := range r.Accepted {
		if !candidates[k] || p.accepted[k] {
			return fmt.Errorf("unknown or duplicate accepted relaunch %+v", k)
		}
		p.accepted[k] = true
	}
	return nil
}

type projectRead struct {
	cursor string
	todos  map[string]Todo
}

func (m MemRead) index() (map[string]projectRead, error) {
	if m.Schema != MemVersion {
		return nil, fmt.Errorf("unsupported mem read schema %q", m.Schema)
	}
	projects := make(map[string]projectRead, len(m.Projects))
	for _, p := range m.Projects {
		if _, exists := projects[p.Project]; exists || !identifier(p.Project) || !identifier(p.Cursor) {
			return nil, fmt.Errorf("mem read requires a distinct project and cursor for %q", p.Project)
		}
		todos := make(map[string]Todo, len(p.Todos))
		for _, t := range p.Todos {
			if _, exists := todos[t.ID]; exists || !todoPath(t.ID) {
				return nil, fmt.Errorf("project %q has a duplicate or invalid todo %q", p.Project, t.ID)
			}
			switch t.State {
			case Open, Held, Waiting, Done, Dropped, Unknown:
			default:
				return nil, fmt.Errorf("todo %q/%q has unknown state %q", p.Project, t.ID, t.State)
			}
			todos[t.ID] = t
		}
		if p.Stale {
			projects[p.Project] = projectRead{}
			continue
		}
		projects[p.Project] = projectRead{cursor: p.Cursor, todos: todos}
	}
	return projects, nil
}
