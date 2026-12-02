package autopilot

// Ledger is a replayable projection. The daemon owns the lock and publishes
// events to it in project revision order, both live and at startup.
type Ledger struct {
	Policy Policy
	Nodes  map[string]Node
	Last   map[string]uint64 // latest transition of each mission or todo
}

func NewLedger(project string) Ledger {
	return Ledger{Policy: NewPolicy(project), Nodes: map[string]Node{}, Last: map[string]uint64{}}
}
func MissionOrigin(rev uint64) Origin {
	return Because("operator", rev, "The operator submitted this mission.")
}
func TodoOrigin(mission string, rev uint64) Origin {
	return Because(Mission(mission), rev, "The mission definition requires this todo.")
}
func (p *Ledger) RecordMission(mission string, rev uint64, actions []string) {
	id := Mission(mission)
	p.Nodes[id] = Node{ID: id, Origin: MissionOrigin(rev)}
	for _, a := range actions {
		key := Todo(mission, a)
		p.Nodes[key] = Node{ID: key, Origin: TodoOrigin(mission, rev)}
		p.Last[key] = rev
	}
}
func (p *Ledger) Chain(id string) ([]Node, bool) {
	var out []Node
	for id != "operator" {
		n, ok := p.Nodes[id]
		if !ok || n.CausedBy == nil || len(out) >= len(p.Nodes) {
			return nil, false
		}
		out = append(out, n)
		id = n.CausedBy.Node
	}
	return append(out, Node{ID: "operator", Origin: Origin{Why: "Operator input."}}), true
}
