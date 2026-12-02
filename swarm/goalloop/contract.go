// Package goalloop proposes mission actions and revises a goal from execution receipts.
// The daemon supplies a single writer per goal and an executor keyed by action ID.
package goalloop

import (
	"context"
	"fmt"
	"net/url"
	"time"
)

const Schema = "swarm.goal-loop.v1alpha1"

type Scope struct {
	RoadmapID string `json:"roadmap_id"`
	GoalID    string `json:"goal_id"`
	MissionID string `json:"mission_id"`
	MemFrame  string `json:"mem_frame"`
}

type Strategy struct {
	ID   string `json:"id"`
	Plan string `json:"plan"`
}

// Resources count discrete work. Estimates and receipts use the same units.
type Resources struct {
	WorkerRuns int `json:"worker_runs"`
	Checks     int `json:"checks"`
	ModelCalls int `json:"model_calls"`
}

func (r Resources) Plus(other Resources) Resources {
	return Resources{r.WorkerRuns + other.WorkerRuns, r.Checks + other.Checks, r.ModelCalls + other.ModelCalls}
}

type Goal struct {
	Scope      Scope      `json:"scope"`
	Objective  string     `json:"objective"`
	Metric     string     `json:"metric"`
	Target     int        `json:"target"`
	InputRef   string     `json:"input_ref"`
	WakeOn     string     `json:"wake_on"`
	Estimate   Resources  `json:"estimate_per_action"`
	Strategies []Strategy `json:"strategies"`
}

// Cursor is a strictly increasing position in one mission's input stream.
// Evidence is an immutable reference resolved by the graph adapter.
type Observation struct {
	ID         string    `json:"id"`
	Metric     string    `json:"metric"`
	Value      int       `json:"value"`
	Cursor     uint64    `json:"cursor"`
	Evidence   string    `json:"evidence"`
	RecordedAt time.Time `json:"recorded_at"`
	MemCursor  string    `json:"mem_cursor,omitempty"`
}

type HumanPrompt struct {
	MessageID string
	Text      string
}

type Origin struct {
	Kind      string `json:"kind"` // human or goal
	SourceID  string `json:"source_id"`
	Generator string `json:"generator,omitempty"`
}

type Trigger struct {
	ID     string `json:"id"`
	Detail string `json:"detail"`
	Cursor uint64 `json:"cursor"`
}

type PromptContext struct {
	Scope     Scope       `json:"scope"`
	Objective string      `json:"objective"`
	InputRef  string      `json:"input_ref"`
	Baseline  Observation `json:"baseline"`
	Trigger   Trigger     `json:"trigger"`
	Strategy  Strategy    `json:"strategy"`
}

type Expectation struct {
	Metric  string `json:"metric"`
	AtLeast int    `json:"turn_at_least"`
	Target  int    `json:"goal_at_least"`
}

type Prompt struct {
	ID       string        `json:"id"`
	Origin   Origin        `json:"origin"`
	Text     string        `json:"text"`
	Context  PromptContext `json:"context"`
	Expected Expectation   `json:"expected"`
}

type Action struct {
	ID       string    `json:"id"`
	Number   int       `json:"turn"`
	Prompt   Prompt    `json:"prompt"`
	Estimate Resources `json:"estimated_resources"`
}

type Receipt struct {
	ActionID    string      `json:"action_id"`
	RunID       string      `json:"run_id"`
	Observation Observation `json:"observation"`
	Used        Resources   `json:"used_resources"`
	Detail      string      `json:"detail"`
}

// A transport retry must reconcile the same action ID before starting work.
type Executor interface {
	Run(context.Context, Action) (Receipt, error)
}

type Revision struct {
	ID           string `json:"id"`
	Decision     string `json:"decision"`
	Reason       string `json:"reason"`
	Delta        int    `json:"delta"`
	NextStrategy string `json:"next_strategy,omitempty"`
	WakeOn       string `json:"wake_on,omitempty"`
}

type Turn struct {
	Action   Action   `json:"action"`
	Receipt  Receipt  `json:"receipt"`
	Revision Revision `json:"revision"`
}

type Signal struct {
	ID        string `json:"id"`
	RoadmapID string `json:"roadmap_id"`
	GoalID    string `json:"goal_id"`
	MissionID string `json:"mission_id"`
	Kind      string `json:"kind"`
	Cursor    uint64 `json:"cursor"`
	Detail    string `json:"detail"`
}

type Edge struct {
	From string `json:"from"`
	Kind string `json:"kind"`
	To   string `json:"to"`
}

// Edges projects immutable facts. None of these edges is a scheduling dependency.
func (t Turn) Edges() []Edge {
	p, r := t.Action.Prompt, t.Receipt
	c, s := p.Context, p.Context.Scope
	return []Edge{
		{s.RoadmapID, "contains", s.GoalID},
		{s.RoadmapID, "links_mission", s.MissionID},
		{s.MissionID, "contains", t.Action.ID},
		{t.Action.ID, "advances", s.GoalID},
		{t.Action.ID, "uses_prompt", p.ID},
		{p.ID, "originated_from", p.Origin.SourceID},
		{p.ID, "uses_input", c.InputRef},
		{p.ID, "uses_observation", c.Baseline.ID},
		{p.ID, "triggered_by", c.Trigger.ID},
		{c.Baseline.ID, "supported_by", c.Baseline.Evidence},
		{t.Action.ID, "executed_by", r.RunID},
		{r.RunID, "produced", r.Observation.ID},
		{r.Observation.ID, "supported_by", r.Observation.Evidence},
		{t.Revision.ID, "evaluates", r.Observation.ID},
		{t.Revision.ID, "compared_with", c.Baseline.ID},
		{t.Revision.ID, "revises", s.GoalID},
	}
}

func actionID(s Scope, number int) string {
	return fmt.Sprintf("action:%s/%s/%s/%d", url.PathEscape(s.RoadmapID),
		url.PathEscape(s.GoalID), url.PathEscape(s.MissionID), number)
}
