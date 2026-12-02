// Package agentapi mounts the mission-scoped planning endpoints in swarmd.
// Store implementations serialize Transact with mission mutation and persist
// a changed state and its delivery receipt together before returning success.
package agentapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/gnosh-ai/gnosh/swarm/roadmap"
	"github.com/gnosh-ai/gnosh/swarm/sdk"
)

type Backend interface {
	ReadGoal(mission, goal string) (sdk.Objective, *sdk.APIError)
	Transact(mission string, op Mutation) (sdk.Receipt, *sdk.APIError)
}
type Mutation func(*State) (sdk.Receipt, bool, *sdk.APIError)

// State is the planning part of one persisted daemon mission. Once published
// it is immutable. Planning and execution share the daemon's persistence lock.
type State struct {
	Revision    uint64                 `json:"revision"`
	Goals       []sdk.Objective        `json:"goals"`
	Deliveries  map[string]Delivery    `json:"deliveries"`
	Evaluations map[string]sdk.Receipt `json:"evaluations"`
}
type Delivery struct {
	Actor     string      `json:"actor"`
	Operation string      `json:"operation"`
	Digest    string      `json:"digest"`
	Receipt   sdk.Receipt `json:"receipt"`
}

func NewState(mission string, specs []sdk.GoalSpec) (*State, error) {
	s := &State{Deliveries: map[string]Delivery{}, Evaluations: map[string]sdk.Receipt{}}
	// Reuse the roadmap validator for ID uniqueness and required goal fields.
	plan := roadmap.Roadmap{Schema: roadmap.RoadmapVersion, ID: "roadmap:" + mission, Missions: []roadmap.Mission{{ID: mission, Title: mission, Project: mission, RootTodo: "root"}}}
	for _, spec := range specs {
		if strings.TrimSpace(spec.Metric) == "" || spec.Target < 0 {
			return nil, fmt.Errorf("goal %q needs a metric and a nonnegative target", spec.ID)
		}
		plan.Goals = append(plan.Goals, spec.Goal)
		s.Goals = append(s.Goals, sdk.Objective{GoalSpec: spec, MissionID: mission, Plan: "measure", Actions: []sdk.Action{}, Observations: []sdk.Observation{}, Evidence: []sdk.Evidence{}})
	}
	if err := plan.Validate(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *State) Clone() *State {
	clone := *s
	clone.Goals = slices.Clone(s.Goals)
	for i := range clone.Goals {
		g := &clone.Goals[i]
		g.Actions = slices.Clone(g.Actions)
		g.Observations = slices.Clone(g.Observations)
		g.Evidence = slices.Clone(g.Evidence)
	}
	clone.Deliveries = maps.Clone(s.Deliveries)
	clone.Evaluations = maps.Clone(s.Evaluations)
	return &clone
}

func (s *State) Read(id string) (sdk.Objective, *sdk.APIError) {
	for _, g := range s.Goals {
		if g.ID == id {
			g.Revision = s.Revision
			return g, nil
		}
	}
	return sdk.Objective{}, Missing("objective")
}
func Missing(what string) *sdk.APIError {
	return &sdk.APIError{Status: 404, Code: "not_found", Message: what + " not found in this mission"}
}
func invalid(message string) *sdk.APIError {
	return &sdk.APIError{Status: 422, Code: "invalid_input", Message: message}
}

func command[I any](op, actor string, opts sdk.WriteOptions, in I, apply func(*State, I, string) (sdk.Receipt, *sdk.APIError)) Mutation {
	data, err := json.Marshal(in)
	if err != nil {
		return func(*State) (sdk.Receipt, bool, *sdk.APIError) { return sdk.Receipt{}, false, invalid(err.Error()) }
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	return func(s *State) (sdk.Receipt, bool, *sdk.APIError) {
		if prior, found := s.Deliveries[opts.RequestID]; found {
			if prior.Actor != actor || prior.Operation != op || prior.Digest != digest {
				return sdk.Receipt{}, false, &sdk.APIError{Status: 409, Code: "idempotency_conflict", Message: "request_id already names another command"}
			}
			return prior.Receipt, false, nil
		}
		if opts.IfRevision != nil && *opts.IfRevision != s.Revision {
			return sdk.Receipt{}, false, &sdk.APIError{Status: 412, Code: "revision_conflict", Message: "read the objective again"}
		}
		r, failure := apply(s, in, actor)
		if failure != nil {
			return sdk.Receipt{}, false, failure
		}
		s.Deliveries[opts.RequestID] = Delivery{Actor: actor, Operation: op, Digest: digest, Receipt: r}
		return r, true, nil
	}
}
