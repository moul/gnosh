package goalloop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

type Phase string

const (
	Ready    Phase = "ready"
	Proposed Phase = "proposed"
	Waiting  Phase = "waiting"
	Complete Phase = "complete"
)

var (
	ErrWaiting  = errors.New("goal is waiting for its subscribed signal")
	ErrComplete = errors.New("goal already reached its target")
	ErrConflict = errors.New("conflicting delivery")
)

// Loop owns planning state for a single scope. Its caller serializes access.
type Loop struct {
	goal                              Goal
	phase                             Phase
	previous                          Observation
	trigger                           Trigger
	strategy, bestStrategy, bestValue int
	pending                           *Action
	applied                           map[string]Turn
	observed                          map[string]bool
	wakes                             map[string]bool
}

func New(goal Goal, baseline Observation) (*Loop, error) {
	s := goal.Scope
	if blank(s.RoadmapID, s.GoalID, s.MissionID, s.MemFrame, goal.Objective, goal.InputRef,
		goal.Metric, goal.WakeOn, baseline.ID, baseline.Evidence) ||
		len(goal.Strategies) == 0 || !validResources(goal.Estimate) ||
		baseline.Metric != goal.Metric || baseline.RecordedAt.IsZero() || baseline.Value < 0 || goal.Target < 1 {
		return nil, errors.New("invalid goal, baseline or resource estimate")
	}
	strategies := make(map[string]bool)
	for _, strategy := range goal.Strategies {
		if blank(strategy.ID, strategy.Plan) || strategies[strategy.ID] {
			return nil, errors.New("strategies require a unique ID and an executable plan")
		}
		strategies[strategy.ID] = true
	}
	goal.Strategies = slices.Clone(goal.Strategies)
	baseline.RecordedAt = baseline.RecordedAt.UTC()
	l := &Loop{goal: goal, phase: Ready, previous: baseline, bestValue: baseline.Value,
		trigger: Trigger{baseline.ID, "Initial measurement", baseline.Cursor},
		applied: make(map[string]Turn), observed: map[string]bool{baseline.ID: true}, wakes: make(map[string]bool)}
	if baseline.Value >= goal.Target {
		l.phase = Complete
	}
	return l, nil
}

func blank(values ...string) bool {
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return true
		}
	}
	return false
}

func validResources(r Resources) bool {
	return r.WorkerRuns >= 0 && r.Checks >= 0 && r.ModelCalls >= 0
}

func (l *Loop) Phase() Phase { return l.phase }

// Propose snapshots all prompt inputs. The nil input generates a prompt from the goal.
// A repeated call while an action is pending returns the same action.
func (l *Loop) Propose(h *HumanPrompt) (Action, error) {
	switch l.phase {
	case Waiting:
		return Action{}, ErrWaiting
	case Complete:
		return Action{}, ErrComplete
	case Proposed:
		p := l.pending.Prompt
		if h != nil && (p.Origin.Kind != "human" || p.Origin.SourceID != h.MessageID || p.Text != h.Text) {
			return Action{}, fmt.Errorf("%w: a different prompt is pending", ErrConflict)
		}
		return *l.pending, nil
	}
	g := l.goal
	number := len(l.applied) + 1
	id := actionID(g.Scope, number)
	strategy := g.Strategies[l.strategy]
	p := Prompt{
		ID:       id + "/prompt",
		Context:  PromptContext{g.Scope, g.Objective, g.InputRef, l.previous, l.trigger, strategy},
		Expected: Expectation{g.Metric, l.previous.Value + 1, g.Target},
	}
	if h != nil {
		if blank(h.MessageID, h.Text) {
			return Action{}, errors.New("human prompt requires its original message ID and text")
		}
		for _, t := range l.applied {
			if t.Action.Prompt.Origin.Kind == "human" && t.Action.Prompt.Origin.SourceID == h.MessageID {
				return Action{}, fmt.Errorf("%w: message %q was already used", ErrConflict, h.MessageID)
			}
		}
		p.Origin = Origin{Kind: "human", SourceID: h.MessageID}
		p.Text = h.Text
	} else {
		p.Origin = Origin{Kind: "goal", SourceID: g.Scope.GoalID, Generator: Schema}
		p.Text = fmt.Sprintf("%s %s Use %s in %s at cursor %d. %s Raise %s from %d to at least %d (goal %d). Return the measurement and its evidence.",
			g.Objective, strategy.Plan, g.InputRef, g.Scope.MemFrame, l.trigger.Cursor, l.trigger.Detail,
			g.Metric, l.previous.Value, p.Expected.AtLeast, g.Target)
	}
	a := Action{ID: id, Number: number, Prompt: p, Estimate: g.Estimate}
	l.pending = &a
	l.phase = Proposed
	return a, nil
}

// Step is the normal single-turn entry point. An executor error leaves the action
// pending for reconciliation. A received result can also be ingested with Record.
func (l *Loop) Step(ctx context.Context, e Executor, h *HumanPrompt) (Turn, error) {
	if err := ctx.Err(); err != nil {
		return Turn{}, err
	}
	if e == nil {
		return Turn{}, errors.New("missing executor")
	}
	a, err := l.Propose(h)
	if err != nil {
		return Turn{}, err
	}
	r, err := e.Run(ctx, a)
	if err != nil {
		return Turn{}, err
	}
	if r.ActionID != a.ID {
		return Turn{}, fmt.Errorf("%w: executor returned another action", ErrConflict)
	}
	return l.Record(r)
}

// Record commits the sample and policy revision together. Identical redelivery is
// idempotent, including after later turns. Changed or misbound receipts fail.
func (l *Loop) Record(r Receipt) (Turn, error) {
	r.Observation.RecordedAt = r.Observation.RecordedAt.UTC()
	if t, ok := l.applied[r.ActionID]; ok {
		if t.Receipt != r {
			return Turn{}, fmt.Errorf("%w: receipt changed for %s", ErrConflict, r.ActionID)
		}
		return t, nil
	}
	o := r.Observation
	if l.pending == nil || r.ActionID != l.pending.ID {
		return Turn{}, fmt.Errorf("%w: action %q is not pending", ErrConflict, r.ActionID)
	}
	if blank(r.RunID, o.ID, o.Evidence, r.Detail) || o.Metric != l.goal.Metric || o.Value < 0 ||
		o.Cursor <= l.trigger.Cursor || o.RecordedAt.IsZero() || l.observed[o.ID] || !validResources(r.Used) {
		return Turn{}, errors.New("invalid, stale or previously consumed observation")
	}
	t := Turn{Action: *l.pending, Receipt: r, Revision: l.revise(*l.pending, o)}
	l.previous = o
	l.trigger = Trigger{t.Revision.ID, t.Revision.Reason, o.Cursor}
	l.applied[r.ActionID] = t
	l.observed[o.ID] = true
	l.pending = nil
	return t, nil
}

func (l *Loop) revise(a Action, obs Observation) Revision {
	g := l.goal
	delta := obs.Value - l.previous.Value
	rev := Revision{ID: a.ID + "/revision", Delta: delta}
	if obs.Value > l.bestValue {
		l.bestStrategy, l.bestValue = l.strategy, obs.Value
	}
	l.phase = Ready
	switch {
	case obs.Value >= g.Target:
		rev.Decision = "complete"
		rev.Reason = fmt.Sprintf("%s reached %d (target %d).", g.Metric, obs.Value, g.Target)
		l.phase = Complete
		return rev
	case delta > 0:
		rev.Decision = "continue"
		rev.Reason = fmt.Sprintf("%s gained %d and remains below %d. Repeat %s.", g.Metric, delta, g.Target, g.Strategies[l.strategy].ID)
	case delta == 0 && l.strategy+1 < len(g.Strategies):
		l.strategy++
		rev.Decision = "switch_strategy"
		rev.Reason = fmt.Sprintf("%s stayed at %d. Switch to %s for the next run.", g.Metric, obs.Value, g.Strategies[l.strategy].ID)
	default:
		why := fmt.Sprintf("%s stayed at %d and the alternatives are exhausted", g.Metric, obs.Value)
		if delta < 0 {
			why = fmt.Sprintf("%s fell from %d to %d", g.Metric, l.previous.Value, obs.Value)
		}
		l.strategy = l.bestStrategy
		l.phase = Waiting
		rev.Decision = "wait"
		rev.WakeOn = g.WakeOn
		rev.Reason = fmt.Sprintf("%s. Park until %s, then reconsider %s.", why, g.WakeOn, g.Strategies[l.strategy].ID)
	}
	rev.NextStrategy = g.Strategies[l.strategy].ID
	return rev
}

// Wake accepts a fresh signal in the parked goal's scope. It only opens planning.
func (l *Loop) Wake(s Signal) bool {
	scope := l.goal.Scope
	if l.phase != Waiting || s.Kind != l.goal.WakeOn || s.RoadmapID != scope.RoadmapID ||
		s.MissionID != scope.MissionID || s.GoalID != scope.GoalID || s.Cursor <= l.trigger.Cursor ||
		blank(s.ID, s.Detail) || l.wakes[s.ID] {
		return false
	}
	l.wakes[s.ID] = true
	l.trigger = Trigger{s.ID, s.Detail, s.Cursor}
	l.phase = Ready
	return true
}
