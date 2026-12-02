package swarm

import (
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
)

// GlobalAutopilot serializes daemon-wide commands with project admissions.
// While running, independent project stores can commit claims concurrently.
type GlobalAutopilot struct {
	mu      sync.RWMutex
	path    string
	head    uint64
	control autopilot.Control
	stepKey string
	changed chan struct{}
	fault   error
}

func OpenGlobalAutopilot(root string) (*GlobalAutopilot, error) {
	g := &GlobalAutopilot{path: filepath.Join(root, "autopilot.jsonl"), changed: make(chan struct{}), control: runningControl()}
	entries, _, err := loadJournal(g.path)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Control == nil || e.Control.Key() != "global" || (e.Control.Mode == "step" && e.RunKey == "") {
			return nil, fmt.Errorf("invalid global control at revision %d", e.Rev)
		}
		g.head, g.control, g.stepKey = e.Rev, *e.Control, e.RunKey
	}
	return g, nil
}

func runningControl() autopilot.Control {
	return autopilot.Control{Mode: "running", Reason: "Autopilot is enabled."}
}

// Attach runs after pending project commits recover and before schedulers
// start. The step key is also the durable run key of its one allowed claim.
func (g *GlobalAutopilot) Attach(s *Store) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.head == 0 && s.projectID == DefaultProject {
		// The pre-tenant global switch governed the entire legacy daemon.
		// Carry its effective mode, including any unspent step, above all tenants.
		var last *autopilot.Control
		for _, e := range s.journal {
			if e.DaemonControl {
				if e.Control == nil {
					return fmt.Errorf("missing migrated control at revision %d", e.Rev)
				}
				c := *e.Control
				last = &c
			}
			if last != nil && last.Mode == "step" && e.Kind == JournalStatus && e.To == Starting {
				last = &autopilot.Control{Mode: "paused", Reason: "Single step dispatched."}
			}
		}
		if last != nil {
			if err := g.write(*last, "autopilot.imported"); err != nil {
				return err
			}
		}
	}
	s.global = g
	if g.control.Mode == "step" {
		if _, ok := s.pilot.Nodes[autopilot.Attempt(g.stepKey)]; ok {
			g.consume()
		}
	}
	return nil
}

func (g *GlobalAutopilot) Status() autopilot.Control {
	if g == nil {
		return runningControl()
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.control
}

func (g *GlobalAutopilot) Changes() <-chan struct{} {
	if g == nil {
		return nil
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.changed
}

func (g *GlobalAutopilot) Command(verb string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.fault != nil {
		return g.fault
	}
	mode := autopilot.CommandMode(verb)
	if mode == "" {
		return invalidf("unknown autopilot command")
	}
	if mode == "step" && g.control.Mode == "step" {
		return fmt.Errorf("%w: a global step is already queued", ErrConflict)
	}
	c := autopilot.Control{Mode: mode, Reason: "Operator requested " + verb + "."}
	return g.write(c, "autopilot."+verb)
}

func (g *GlobalAutopilot) write(c autopilot.Control, kind string) error {
	e := JournalEntry{Schema: SchemaVersion, Rev: g.head + 1, At: time.Now().UTC(), Build: Build(), Kind: kind, Control: &c, Origin: autopilot.Because("operator", g.head+1, c.Reason)}
	if c.Mode == "step" {
		e.RunKey = newRunKey()
	}
	if err := appendEntries(g.path, []JournalEntry{e}, g.head == 0); err != nil {
		g.fault = err
		return err
	}
	g.head, g.control, g.stepKey = e.Rev, c, e.RunKey
	close(g.changed)
	g.changed = make(chan struct{})
	return nil
}

func (g *GlobalAutopilot) consume() {
	g.control = autopilot.Control{Mode: "paused", Reason: "Single step dispatched."}
}

func (g *GlobalAutopilot) admit(claim func(string) (bool, error)) (bool, error) {
	if g == nil {
		return claim("")
	}
	g.mu.RLock()
	if g.control.Mode != "step" {
		defer g.mu.RUnlock()
		if g.control.Mode != "running" || g.fault != nil {
			return false, g.fault
		}
		return claim("")
	}
	g.mu.RUnlock()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.fault != nil {
		return false, g.fault
	}
	switch g.control.Mode {
	case "running":
		return claim("")
	case "step":
		ok, err := claim(g.stepKey)
		// An uncertain commit is resolved by replay before another claim.
		if ok || err != nil {
			g.consume()
		}
		return ok, err
	}
	return false, nil
}
