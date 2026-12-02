package replay

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/gnosh-ai/gnosh/swarm/goalloop"
)

type RecordedTurn struct {
	goalloop.Turn
	Edges []goalloop.Edge `json:"edges"`
	Phase goalloop.Phase  `json:"phase_after"`
}

type WakeAttempt struct {
	Signal   goalloop.Signal `json:"signal"`
	Accepted bool            `json:"accepted"`
	Phase    goalloop.Phase  `json:"phase_after"`
}

type Replay struct {
	Schema       string               `json:"schema"`
	Executor     string               `json:"executor"`
	Goal         goalloop.Goal        `json:"goal"`
	Baseline     goalloop.Observation `json:"baseline"`
	BaselineCost goalloop.Resources   `json:"baseline_resources"`
	Turns        []RecordedTurn       `json:"turns"`
	Evidence     map[string][]Check   `json:"evidence"`
	SleepProbe   string               `json:"sleep_probe"`
	Signals      []WakeAttempt        `json:"signals"`
	ActionCost   goalloop.Resources   `json:"action_resources"`
	IdleCost     goalloop.Resources   `json:"resources_after_parking"`
}

func Example(ctx context.Context) (Replay, error) {
	g := goalloop.Goal{
		Scope:     goalloop.Scope{RoadmapID: "roadmap-release", GoalID: "goal-upgrade", MissionID: "mission-engineering", MemFrame: "engineering"},
		Objective: "Preserve all sixteen package entries through the upgrade.",
		Metric:    "passing_verifications", Target: 16, InputRef: "fixture:upgrade-16/v1", WakeOn: "reader.updated",
		Estimate: goalloop.Resources{WorkerRuns: 1, Checks: 16},
		Strategies: []goalloop.Strategy{
			{ID: "reader-v1", Plan: "Enable the compatibility reader for v1 entries."},
			{ID: "reader-v2", Plan: "Try the v2 reader on the same packages."},
		},
	}
	s := &simulator{evidence: make(map[string][]Check), runs: make(map[string]execution)}
	baseline, checks := s.observe("plain", "obs:baseline", g.Metric, 1)
	l, err := goalloop.New(g, baseline)
	if err != nil {
		return Replay{}, err
	}
	result := Replay{Schema: goalloop.Schema, Executor: "local-fixture-simulator", Goal: g, Baseline: baseline,
		BaselineCost: goalloop.Resources{Checks: len(checks)}, Evidence: s.evidence}
	human := &goalloop.HumanPrompt{MessageID: "message:demo-01", Text: "Try the compatibility reader. Keep the fixture set fixed and report which entries survive the upgrade."}
	for i := 0; i < 3; i++ {
		turn, err := l.Step(ctx, s, human)
		if err != nil {
			return Replay{}, err
		}
		result.Turns = append(result.Turns, RecordedTurn{turn, turn.Edges(), l.Phase()})
		human = nil
	}
	result.ActionCost = s.used
	if _, err := l.Step(ctx, s, nil); !errors.Is(err, goalloop.ErrWaiting) {
		return Replay{}, fmt.Errorf("parked goal accepted an extra turn or failed differently: %v", err)
	}
	result.SleepProbe = "A scheduler tick while parked created no action."
	cursor := result.Turns[2].Receipt.Observation.Cursor
	scope := g.Scope
	fresh := goalloop.Signal{ID: "signal:reader-update", RoadmapID: scope.RoadmapID, GoalID: scope.GoalID, MissionID: scope.MissionID,
		Kind: g.WakeOn, Cursor: cursor + 1, Detail: "A new compatibility build is available for this fixture set."}
	other := fresh
	other.ID, other.MissionID = "signal:other-mission", "mission:another-project"
	stale := fresh
	stale.ID, stale.Cursor = "signal:already-seen", cursor
	for _, signal := range []goalloop.Signal{other, stale, fresh, fresh} {
		accepted := l.Wake(signal)
		result.Signals = append(result.Signals, WakeAttempt{signal, accepted, l.Phase()})
	}
	result.IdleCost = goalloop.Resources{
		WorkerRuns: s.used.WorkerRuns - result.ActionCost.WorkerRuns,
		Checks:     s.used.Checks - result.ActionCost.Checks,
		ModelCalls: s.used.ModelCalls - result.ActionCost.ModelCalls,
	}
	return result, nil
}

// WriteText renders an operator replay from the same records exported to the graph.
func (r Replay) WriteText(w io.Writer) error {
	var text string
	text += fmt.Sprintf("%s | %s\n%s\nScope %s / %s / %s, mem frame %s\n",
		r.Schema, r.Executor, r.Goal.Objective, r.Goal.Scope.RoadmapID, r.Goal.Scope.GoalID, r.Goal.Scope.MissionID, r.Goal.Scope.MemFrame)
	text += fmt.Sprintf("Baseline %d/%d on %s (%d fixture checks before the three actions).\n",
		r.Baseline.Value, r.Goal.Target, r.Goal.InputRef, r.BaselineCost.Checks)
	for _, t := range r.Turns {
		p, obs, rev := t.Action.Prompt, t.Receipt.Observation, t.Revision
		text += fmt.Sprintf("\nTurn %d | %s | %s from %s\n", t.Action.Number, p.Context.Strategy.ID, p.Origin.Kind, p.Origin.SourceID)
		text += fmt.Sprintf("Prompt  %s\nContext  %s at cursor %d, input %s, trigger %s\n",
			p.Text, p.Context.Baseline.ID, p.Context.Trigger.Cursor, p.Context.InputRef, p.Context.Trigger.ID)
		text += fmt.Sprintf("Expected at least %d. Observed %d -> %d (%+d), goal %d.\n",
			p.Expected.AtLeast, p.Context.Baseline.Value, obs.Value, rev.Delta, p.Expected.Target)
		text += fmt.Sprintf("Evidence  %s %s\n", t.Receipt.RunID, t.Receipt.Detail)
		text += fmt.Sprintf("Decision  %s. %s\n", rev.Decision, rev.Reason)
		text += fmt.Sprintf("Resources planned / used  workers %d/%d, checks %d/%d, model calls %d/%d.\n",
			t.Action.Estimate.WorkerRuns, t.Receipt.Used.WorkerRuns, t.Action.Estimate.Checks, t.Receipt.Used.Checks,
			t.Action.Estimate.ModelCalls, t.Receipt.Used.ModelCalls)
	}
	text += "\n" + r.SleepProbe + "\n"
	for _, wake := range r.Signals {
		text += fmt.Sprintf("Signal %s (%s, cursor %d) accepted=%t, goal %s.\n",
			wake.Signal.ID, wake.Signal.MissionID, wake.Signal.Cursor, wake.Accepted, wake.Phase)
	}
	text += fmt.Sprintf("Three actions used %d simulated worker runs, %d checks and %d model calls.\n",
		r.ActionCost.WorkerRuns, r.ActionCost.Checks, r.ActionCost.ModelCalls)
	text += fmt.Sprintf("After parking and signal delivery, %d additional runs, %d checks, %d model calls.\n",
		r.IdleCost.WorkerRuns, r.IdleCost.Checks, r.IdleCost.ModelCalls)
	_, err := io.WriteString(w, text)
	return err
}
