package roadmap

import (
	"fmt"
	"slices"
)

type Views struct {
	Schema     string         `json:"schema"`
	RoadmapID  string         `json:"roadmap_id"`
	Product    []GoalView     `json:"product"`
	Technical  TechnicalView  `json:"technical"`
	Operations OperationsView `json:"operations"`
}

type GoalView struct {
	GoalID      string   `json:"goal_id"`
	Title       string   `json:"title"`
	Criterion   string   `json:"criterion"`
	MissionIDs  []string `json:"mission_ids"`
	ActionIDs   []string `json:"action_ids"`
	DoneActions int      `json:"done_actions"`
}

type TechnicalView struct {
	Missions       []MissionPlan  `json:"missions"`
	OnInvalidation []RelaunchRule `json:"on_invalidation"`
}

type MissionPlan struct {
	MissionID       string       `json:"mission_id"`
	PrerequisiteIDs []string     `json:"prerequisite_ids"`
	ActionIDs       []string     `json:"action_ids"`
	Hypotheses      []Assessment `json:"hypotheses"`
}

type Assessment struct {
	HypothesisID  string   `json:"hypothesis_id"`
	State         string   `json:"state"`
	InvalidatedBy []string `json:"invalidated_by"`
}

type OperationsView struct {
	Missions     []MissionRun       `json:"missions"`
	Observations []ObservationTrace `json:"observations"`
	Relaunches   []Relaunch         `json:"relaunches"`
}

type MissionRun struct {
	MissionID string      `json:"mission_id"`
	Project   string      `json:"project"`
	Cursor    string      `json:"cursor,omitempty"`
	Root      Todo        `json:"root"`
	BlockedBy []string    `json:"blocked_by"`
	Actions   []ActionRun `json:"actions"`
}

type ActionRun struct {
	ActionID string `json:"action_id"`
	Todo     Todo   `json:"todo"`
}

type ObservationTrace struct {
	Observation
	EvidenceIDs []string `json:"evidence_ids"`
}

type RelaunchState string

const (
	RelaunchReady          RelaunchState = "ready"
	RelaunchBlocked        RelaunchState = "blocked"
	RelaunchAwaitingTarget RelaunchState = "awaiting_target"
	RelaunchAccepted       RelaunchState = "accepted"
)

type Relaunch struct {
	RelaunchKey
	State RelaunchState `json:"state"`
}

// list copies a list for a projection. Empty lists serialize as JSON arrays.
func list[T any](items []T) []T {
	return append([]T{}, items...)
}

func (p projectRead) todo(id string) Todo {
	if item, ok := p.todos[id]; ok {
		return item
	}
	return Todo{ID: id, State: Unknown}
}

// Project joins one plan with independent, cursor-pinned project reads.
// It has no side effects. Lists follow declaration order, including on replay.
func Project(r Roadmap, mem MemRead) (Views, error) {
	p, err := r.index()
	if err != nil {
		return Views{}, err
	}
	reads, err := mem.index()
	if err != nil {
		return Views{}, err
	}
	v := Views{
		Schema: ViewsVersion, RoadmapID: r.ID, Product: []GoalView{},
		Technical:  TechnicalView{Missions: []MissionPlan{}, OnInvalidation: list(r.OnInvalidation)},
		Operations: OperationsView{Missions: []MissionRun{}, Observations: []ObservationTrace{}, Relaunches: []Relaunch{}},
	}

	states := make(map[string]TodoState, len(r.Actions))
	runs := make(map[string]MissionRun, len(r.Missions))
	for _, m := range r.Missions {
		read := reads[m.Project]
		design := MissionPlan{
			MissionID: m.ID, PrerequisiteIDs: list(p.prerequisites[m.ID]),
			ActionIDs: list(p.actionsByMission[m.ID]), Hypotheses: []Assessment{},
		}
		for _, h := range p.hypothesesByMission[m.ID] {
			causes := p.invalidatedBy[h.ID]
			state := "untested"
			if len(causes) > 0 {
				state = "invalidated"
			}
			design.Hypotheses = append(design.Hypotheses, Assessment{h.ID, state, list(causes)})
		}
		v.Technical.Missions = append(v.Technical.Missions, design)
		run := MissionRun{
			MissionID: m.ID, Project: m.Project, Cursor: read.cursor, Root: read.todo(m.RootTodo),
			BlockedBy: []string{}, Actions: []ActionRun{},
		}
		for _, id := range design.PrerequisiteIDs {
			required := p.missions[id]
			if reads[required.Project].todo(required.RootTodo).State != Done {
				run.BlockedBy = append(run.BlockedBy, id)
			}
		}
		for _, id := range design.ActionIDs {
			item := read.todo(p.actions[id].Todo)
			run.Actions = append(run.Actions, ActionRun{id, item})
			states[id] = item.State
		}
		v.Operations.Missions = append(v.Operations.Missions, run)
		runs[m.ID] = run
	}

	for _, goal := range r.Goals {
		g := GoalView{
			GoalID: goal.ID, Title: goal.Title, Criterion: goal.Criterion,
			MissionIDs: []string{}, ActionIDs: list(p.actionsByGoal[goal.ID]),
		}
		seen := map[string]bool{}
		for _, id := range g.ActionIDs {
			mission := p.actions[id].MissionID
			if !seen[mission] {
				g.MissionIDs = append(g.MissionIDs, mission)
				seen[mission] = true
			}
			if states[id] == Done {
				g.DoneActions++
			}
		}
		v.Product = append(v.Product, g)
	}
	for _, obs := range r.Observations {
		obs.Invalidates = slices.Clone(obs.Invalidates)
		v.Operations.Observations = append(v.Operations.Observations, ObservationTrace{obs, list(p.evidenceByObs[obs.ID])})
	}
	for _, k := range p.relaunches {
		run := runs[k.MissionID]
		state := RelaunchReady
		switch {
		case p.accepted[k]:
			state = RelaunchAccepted
		case len(run.BlockedBy) > 0:
			state = RelaunchBlocked
		case run.Root.State != Done:
			state = RelaunchAwaitingTarget
		}
		v.Operations.Relaunches = append(v.Operations.Relaunches, Relaunch{k, state})
	}
	return v, nil
}

// AcceptRelaunch records an intent once, leaving the original plan and mem untouched.
// The daemon must persist this result and enqueue the keyed command atomically.
func (r Roadmap) AcceptRelaunch(mem MemRead, key RelaunchKey) (Roadmap, error) {
	views, err := Project(r, mem)
	if err != nil {
		return r, err
	}
	for _, intent := range views.Operations.Relaunches {
		if intent.RelaunchKey != key {
			continue
		}
		switch intent.State {
		case RelaunchAccepted:
			return r, nil
		case RelaunchReady:
			r.Accepted = append(slices.Clone(r.Accepted), key)
			return r, nil
		default:
			return r, fmt.Errorf("relaunch %+v is %s", key, intent.State)
		}
	}
	return r, fmt.Errorf("no relaunch requested for %+v", key)
}
