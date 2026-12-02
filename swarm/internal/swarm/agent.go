package swarm

import (
	"fmt"
	"github.com/gnosh-ai/gnosh/swarm/sdk"
	"github.com/gnosh-ai/gnosh/swarm/sdk/agentapi"
)

func checkPlanningIDs(d Definition, state *agentapi.State) error {
	known := make(map[string]bool, len(d.Actions))
	for _, a := range d.Actions {
		known[a.ID] = true
	}
	for _, g := range state.Goals {
		if known[g.ID] {
			return fmt.Errorf("%w: goal ID %q conflicts with an action ID", ErrInvalid, g.ID)
		}
	}
	return nil
}

func (s *Store) ReadGoal(mission, goal string) (sdk.Objective, *sdk.APIError) {
	m, err := s.Get(mission)
	if err == ErrMissing {
		return sdk.Objective{}, agentapi.Missing("mission")
	}
	if err != nil {
		return sdk.Objective{}, unavailable()
	}
	if m.Planning == nil {
		return sdk.Objective{}, agentapi.Missing("objective")
	}
	return m.Planning.Read(goal)
}

func (s *Store) Transact(mission string, op agentapi.Mutation) (sdk.Receipt, *sdk.APIError) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fault != nil {
		return sdk.Receipt{}, unavailable()
	}
	m, ok := s.missions[mission]
	if !ok {
		return sdk.Receipt{}, agentapi.Missing("mission")
	}
	if m.Planning == nil {
		return sdk.Receipt{}, agentapi.Missing("objective")
	}
	next := m.Planning.Clone()
	receipt, changed, problem := op(next)
	if problem != nil || !changed {
		return receipt, problem
	}
	m.Planning = next
	if _, err := s.put(m); err != nil {
		return sdk.Receipt{}, unavailable()
	}
	return receipt, nil
}

func unavailable() *sdk.APIError {
	return &sdk.APIError{Status: 503, Code: "unavailable", Message: "mission storage is unavailable"}
}
