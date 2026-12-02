// Package sim provides an in-memory implementation of the daemon's agent backend.
package sim

import (
	"net/http"
	"sync"

	"github.com/gnosh-ai/gnosh/swarm/roadmap"
	"github.com/gnosh-ai/gnosh/swarm/sdk"
	"github.com/gnosh-ai/gnosh/swarm/sdk/agentapi"
)

type memory struct {
	sync.Mutex
	id    string
	state *agentapi.State
}

func ReferenceGoal(id string) sdk.GoalSpec {
	return sdk.GoalSpec{Goal: roadmap.Goal{ID: id, Title: "Close all todos in the reference roadmap", Criterion: "All 50 todos are complete"}, Metric: "completed_todos", Target: 50}
}
func New(mission, objective string) http.Handler {
	state, err := agentapi.NewState(mission, []sdk.GoalSpec{ReferenceGoal(objective)})
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	agentapi.Register(mux, &memory{id: mission, state: state})
	return mux
}
func (m *memory) ReadGoal(mission, goal string) (sdk.Objective, *sdk.APIError) {
	m.Lock()
	defer m.Unlock()
	if mission != m.id {
		return sdk.Objective{}, agentapi.Missing("mission")
	}
	return m.state.Read(goal)
}
func (m *memory) Transact(mission string, op agentapi.Mutation) (sdk.Receipt, *sdk.APIError) {
	m.Lock()
	defer m.Unlock()
	if mission != m.id {
		return sdk.Receipt{}, agentapi.Missing("mission")
	}
	next := m.state.Clone()
	out, changed, problem := op(next)
	if changed && problem == nil {
		m.state = next
	}
	return out, problem
}
