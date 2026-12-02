// Package sdk provides an HTTP client for the Swarm agent tools.
package sdk

import "github.com/gnosh-ai/gnosh/swarm/roadmap"

// GoalSpec adds a measurable success criterion to the roadmap goal.
// The v0 evaluator compares a nonnegative integer measurement with Target.
type GoalSpec struct {
	roadmap.Goal
	Metric string `json:"metric"`
	Target int    `json:"target"`
}

// Objective projects the mission's planning records for one goal. Revision
// covers the planning ledger across all goals in this mission.
type Objective struct {
	GoalSpec
	MissionID    string        `json:"mission_id"`
	Revision     uint64        `json:"revision"`
	Plan         string        `json:"plan"`
	Actions      []Action      `json:"actions"`
	Observations []Observation `json:"observations"`
	Evidence     []Evidence    `json:"evidence"`
}

type ReadObjectiveInput struct {
	ObjectiveID string `json:"objective_id" jsonschema:"Goal ID in this mission."`
}

// WriteOptions belongs to the logical operation. Keep it unchanged when retrying,
// even if a response was lost and the mission has advanced in the meantime.
type WriteOptions struct {
	RequestID  string  `json:"request_id" jsonschema:"Stable delivery key. Reuse for the same operation on retry."`
	IfRevision *uint64 `json:"if_revision,omitempty" jsonschema:"Optional planning revision from read_objective."`
}
type ProposeActionInput struct {
	WriteOptions
	ObjectiveID string `json:"objective_id"`
	Title       string `json:"title"`
}
type RecordObservationInput struct {
	WriteOptions
	ActionID  string      `json:"action_id"`
	Result    Measurement `json:"result"`
	MemCursor string      `json:"mem_cursor,omitempty" jsonschema:"Opaque cursor of the sampled Gnosh memory, when available."`
}
type Measurement struct {
	Metric string `json:"metric"`
	Value  int    `json:"value"`
}
type AttachEvidenceInput struct {
	WriteOptions
	ObservationID string      `json:"observation_id"`
	URI           string      `json:"uri" jsonschema:"Reference to the artifact independently checked by the verifier."`
	SHA256        string      `json:"sha256" jsonschema:"Hex SHA-256 digest of the bytes checked by the verifier."`
	Result        Measurement `json:"result" jsonschema:"Independent measurement from the verified artifact."`
}
type RequestEvaluationInput struct {
	WriteOptions
	ObservationID string `json:"observation_id"`
	EvidenceID    string `json:"evidence_id"`
}

type Action struct {
	roadmap.Action
	Actor string `json:"actor"`
}
type Observation struct {
	roadmap.Observation
	Actor  string      `json:"actor"`
	Result Measurement `json:"result"`
}
type Evidence struct {
	roadmap.Evidence
	Actor  string      `json:"actor"`
	Result Measurement `json:"result"`
}
type Evaluation struct {
	ObservationID string `json:"observation_id"`
	EvidenceID    string `json:"evidence_id"`
	Decision      string `json:"decision"`
	Reason        string `json:"reason"`
	NextActionID  string `json:"next_action_id,omitempty"`
}

// Receipt is immutable. A successful redelivery returns the original receipt.
type Receipt struct {
	ID         string      `json:"id"`
	Revision   uint64      `json:"revision"`
	Evaluation *Evaluation `json:"evaluation,omitempty"`
}
