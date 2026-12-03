package swarm

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
	"github.com/gnosh-ai/gnosh/swarm/internal/runlog"
)

func (s *Store) submitGoal(g autopilot.Goal) (GraphNode, error) {
	if g.Project != "" && g.Project != s.projectID {
		return GraphNode{}, invalidf("goal belongs to another project")
	}
	spec := NodeSpec{Kind: KindGoal, Title: g.Title, Requires: g.Requires, DependsOn: g.DependsOn}
	if err := spec.validate(); err != nil {
		return GraphNode{}, err
	}
	if !segment.MatchString(g.ID) || len(g.Requires)+len(g.DependsOn) == 0 {
		return GraphNode{}, invalidf("goal needs an ID and prerequisites")
	}
	n, _, err := s.putNode(g.ID, spec, true)
	return n, err
}

func nodeDependencies(graph Graph, id string, deps []string) ([]string, error) {
	if len(deps) == 0 {
		return nil, nil
	}
	live := map[string][]string{}
	for _, e := range graph.Edges {
		if e.RemovedRev == 0 {
			live[e.From] = append(live[e.From], e.To)
		}
	}
	var additions []string
	for _, dep := range deps {
		if _, ok := graph.Node(dep); !ok {
			return nil, invalidf("unknown prerequisite node %q", dep)
		}
		if slices.Contains(live[id], dep) {
			continue
		}
		if err := checkEdge(live, id, dep); err != nil {
			return nil, err
		}
		live[id] = append(live[id], dep)
		additions = append(additions, dep)
	}
	return additions, nil
}

func (s *Store) validateRequirements(g Graph, id string, reqs []autopilot.Requirement) error {
	// Goal, note, mission, and generated planner IDs share the graph namespace.
	if len(reqs) > 1000 {
		return invalidf("too many required missions")
	}
	required := map[string]bool{}
	reserved := map[string]bool{}
	for _, n := range g.Nodes {
		for i, r := range n.Requires {
			task := autopilot.Task{Goal: autopilot.GoalNode(s.projectID, n.ID), Index: i}
			reserved[task.MissionID()] = true
			required[r.Mission] = true
		}
	}
	if required[id] || reserved[id] {
		return fmt.Errorf("%w: %q is reserved for a mission", ErrConflict, id)
	}
	for i := range reqs {
		plan := (autopilot.Task{Goal: autopilot.GoalNode(s.projectID, id), Index: i}).MissionID()
		if _, ok := g.Node(plan); ok && s.missions[plan].PlanTask == nil || required[plan] {
			return fmt.Errorf("%w: planning mission ID is occupied", ErrConflict)
		}
		reserved[plan] = true
	}
	for _, r := range reqs {
		if !segment.MatchString(r.Mission) || r.Mission == id || strings.TrimSpace(r.Objective) == "" || reserved[r.Mission] {
			return invalidf("invalid or repeated required mission %q", r.Mission)
		}
		if n, ok := g.Node(r.Mission); ok && n.Kind != KindMission {
			return fmt.Errorf("%w: %q is a %s", ErrConflict, n.ID, n.Kind)
		}
		reserved[r.Mission] = true
	}
	return nil
}

// nextRequirement reads the same live edges and node states used for scores
// and timeline replay. Ordered outcomes become eligible one at a time.
func nextRequirement(g Graph, n GraphNode) int {
	for _, e := range g.Edges {
		if e.From == n.ID && e.RemovedRev == 0 && !e.Required {
			dep, ok := g.Node(e.To)
			if !ok || dep.State != NodeDone {
				return -1
			}
		}
	}
	for i, r := range n.Requires {
		dep, ok := g.Node(r.Mission)
		if !ok {
			return i
		}
		if dep.State != NodeDone {
			return -1
		}
	}
	return -1
}

func (s *Store) replan() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fault != nil || !s.hasPlans {
		return s.fault
	}
	g := FoldGraph(s.journal, uint64(len(s.journal)))
	for _, n := range g.Nodes {
		if len(n.Requires) == 0 {
			continue
		}
		i := nextRequirement(g, n)
		if i < 0 {
			continue
		}
		id := autopilot.GoalNode(s.projectID, n.ID)
		task := autopilot.Task{Goal: id, Index: i}
		if s.hasPlan(task) {
			continue
		}
		r := n.Requires[i]
		rev := n.AddedRev
		for _, e := range g.Edges {
			if e.From == n.ID && e.RemovedRev == 0 {
				dep, _ := g.Node(e.To)
				rev = max(rev, e.AddedRev, dep.States[len(dep.States)-1].Rev)
			}
		}
		origin := autopilot.Because(id, rev, fmt.Sprintf("Goal %s still needs mission %s.", n.ID, r.Mission))
		m := Mission{ID: task.MissionID(), Project: s.projectID, PlanTask: &task, Revision: 1, Origin: origin, Actions: []Action{{ActionSpec: ActionSpec{ID: "plan", Kind: "planner", Prompt: "Plan the work for " + r.Objective}, Status: Pending}}}
		if _, err := s.createLocked(m); err != nil {
			return err
		}
	}
	return nil
}

// The mission ID of a migrated planner may predate the project's name.
func (s *Store) hasPlan(task autopilot.Task) bool {
	for _, m := range s.missions {
		if m.PlanTask != nil && *m.PlanTask == task {
			return true
		}
	}
	return false
}

// The subprocess runs outside the store lock. Its run key survives restart.
func (s *Scheduler) drivePlanner(ctx context.Context, item scheduled) (Report, error) {
	req, existing, err := s.Store.planRequest(item)
	if err != nil {
		return Report{}, err
	}
	report := Report{Key: req.Key, ID: "planner-" + req.Key, Status: Succeeded, Text: "Planned mission " + req.Requirement.Mission + "."}
	dir := filepath.Join(s.Store.Control(item.mission), req.Key)
	trace, err := runlog.Load(dir)
	if err != nil {
		return Report{}, err
	}
	if trace == nil {
		trace = &runlog.Trace{Source: "planner"}
		payload, err := json.Marshal(req)
		if err != nil {
			return Report{}, err
		}
		trace.Add(runlog.Event{At: s.Store.now().UTC(), Kind: "prompt", Text: item.action.Prompt, Meta: string(payload)})
		if err := trace.Save(dir); err != nil {
			return Report{}, err
		}
	}
	finish := func() (Report, error) {
		text := report.Text
		if report.Error != "" {
			text = report.Error
		}
		trace.Add(runlog.Event{At: s.Store.now().UTC(), Kind: "report", Text: text, Error: report.Status == Failed})
		return report, trace.Save(dir)
	}
	if existing.ID != "" {
		if existing.CausedBy != nil && existing.CausedBy.Node == autopilot.Attempt(req.Key) {
			report.Usage = existing.PlannerUsage
		}
		return finish()
	}
	driver := s.Planner
	if driver == nil {
		driver = autopilot.Plan
	}
	proposal, err := driver(ctx, req)
	if err == nil {
		payload, marshalErr := json.Marshal(proposal)
		if marshalErr != nil {
			return Report{}, marshalErr
		}
		trace.Add(runlog.Event{At: s.Store.now().UTC(), Kind: "proposal", Text: string(payload)})
		if err := trace.Save(dir); err != nil {
			return Report{}, err
		}
		if proposal.Usage != nil && proposal.Usage.Valid() && proposal.Key == req.Key {
			report.Usage = proposal.Usage
		}
		err = s.Store.applyProposal(req, item, proposal)
	}
	if err != nil {
		report.Status, report.Error, report.Text = Failed, err.Error(), ""
	}
	return finish()
}

func (s *Store) planRequest(item scheduled) (autopilot.PlanRequest, Mission, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var req autopilot.PlanRequest
	m := s.missions[item.mission]
	task := m.PlanTask
	if task == nil {
		return req, Mission{}, fmt.Errorf("planning task missing from %s", m.ID)
	}
	graph := FoldGraph(s.journal, uint64(len(s.journal)))
	g, ok := graph.Node(strings.TrimPrefix(task.Goal, "goal/"+s.projectID+"/"))
	if !ok || task.Index < 0 || task.Index >= len(g.Requires) {
		return req, Mission{}, fmt.Errorf("invalid goal reference in %s", m.ID)
	}
	req = autopilot.PlanRequest{Key: item.action.RunKey, Goal: autopilot.Goal{ID: g.ID, Project: s.projectID, Title: g.Title, Requires: g.Requires}, Requirement: g.Requires[task.Index]}
	for _, e := range graph.Edges {
		if e.From == g.ID && e.RemovedRev == 0 && !e.Required {
			req.Goal.DependsOn = append(req.Goal.DependsOn, e.To)
		}
	}
	if task.Index > 0 {
		var receipts strings.Builder
		for _, a := range s.missions[g.Requires[task.Index-1].Mission].Actions {
			if a.Proof == nil {
				continue
			}
			if receipts.Len() > 0 {
				receipts.WriteByte('\n')
			}
			var truncated bool
			receipts.WriteString(clip(a.Proof.Text, outputStreamLimit-receipts.Len(), &truncated))
			if truncated || receipts.Len() == outputStreamLimit {
				break
			}
		}
		req.Previous = receipts.String()
	}
	return req, s.missions[req.Requirement.Mission], s.fault
}

func (s *Store) applyProposal(req autopilot.PlanRequest, item scheduled, p autopilot.Proposal) error {
	if p.Key != req.Key || strings.TrimSpace(p.Why) == "" || (p.Usage != nil && !p.Usage.Valid()) {
		return fmt.Errorf("planner returned an invalid run key, rationale or usage")
	}
	child := Mission{ID: req.Requirement.Mission, Project: req.Goal.Project, Revision: 1, PlannerUsage: p.Usage}
	for _, t := range p.Todos {
		if strings.TrimSpace(t.Why) == "" || t.Kind == "planner" {
			return fmt.Errorf("planner todo %q needs a rationale and an executable or human kind", t.ID)
		}
		spec := ActionSpec{ID: t.ID, Kind: t.Kind, Prompt: t.Prompt, DependsOn: t.DependsOn}
		child.Actions = append(child.Actions, Action{ActionSpec: spec, Status: Pending})
	}
	if err := child.definition().validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fault != nil {
		return s.fault
	}
	if _, exists := s.missions[child.ID]; exists {
		return nil
	}
	rev := s.pilot.Last[autopilot.Todo(item.mission, item.action.ID)]
	child.Origin = autopilot.Because(autopilot.Attempt(req.Key), rev, p.Why)
	for i, t := range p.Todos {
		child.Actions[i].Origin = autopilot.Because(autopilot.Mission(child.ID), uint64(len(s.journal)+1), t.Why)
	}
	_, err := s.createLocked(child)
	return err
}
