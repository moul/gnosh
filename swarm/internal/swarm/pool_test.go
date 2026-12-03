package swarm

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/logring"
)

// namedPool offers its connected workers by name and records which worker
// each call was routed to.
type namedPool struct {
	scripted
	mu        sync.Mutex
	connected []string
	routed    map[string]string // action -> worker of its calls
}

func (p *namedPool) Call(ctx context.Context, verb string, j Job) (Report, error) {
	p.mu.Lock()
	if prev, ok := p.routed[j.Action]; ok && prev != j.Worker {
		p.mu.Unlock()
		return Report{}, &routeError{"moved from " + prev + " to " + j.Worker}
	}
	p.routed[j.Action] = j.Worker
	p.mu.Unlock()
	return p.scripted.Call(ctx, verb, j)
}

type routeError struct{ s string }

func (e *routeError) Error() string { return e.s }

func (p *namedPool) Idle(busy map[string]bool) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, n := range p.connected {
		if !busy[n] {
			return n
		}
	}
	return ""
}

func (p *namedPool) Workers() []WorkerStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []WorkerStatus{{Name: "gone"}}
	for _, n := range p.connected {
		out = append(out, WorkerStatus{Name: n, Connected: true, LastSeen: time.Now()})
	}
	return out
}

func TestPoolNamesAndPinsWorkers(t *testing.T) {
	s := openTest(t, filepath.Join(t.TempDir(), "state"))
	defer s.Close()
	d := Definition{Actions: []ActionSpec{{ID: "a", Kind: "gnosh", Prompt: "a"}, {ID: "b", Kind: "gnosh", Prompt: "b"}, {ID: "c", Kind: "gnosh", Prompt: "c"}}}
	if _, _, err := s.Create("m", d); err != nil {
		t.Fatal(err)
	}
	pool := &namedPool{scripted: scripted{used: map[string]int{}, reports: map[string][]Report{
		"a": {{Status: Running}, {Status: Succeeded, Text: "a done"}},
		"b": {{Status: Running}, {Status: Succeeded, Text: "b done"}},
		"c": {{Status: Succeeded, Text: "c done"}},
	}}, connected: []string{"x-1", "y-1"}, routed: map[string]string{}}
	sched := &Scheduler{Store: s, Engine: pool, Workers: 8, CallTimeout: time.Second, Insight: &Insight{Log: logring.New(50)}}
	workers := func() map[string]string {
		m, _ := s.Get("m")
		out := map[string]string{}
		for _, a := range m.Actions {
			out[a.ID] = a.Status + "@" + a.Worker
		}
		return out
	}
	for i := 0; i < 6; i++ {
		if err := sched.step(context.Background()); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			// Two connected workers: two attempts, named by the pool, the third waits.
			if got := workers(); got["a"] != Running+"@x-1" || got["b"] != Running+"@y-1" || got["c"] != Pending+"@" {
				t.Fatalf("first step: %v", got)
			}
		}
	}
	got := workers()
	for _, id := range []string{"a", "b", "c"} {
		if !strings.HasPrefix(got[id], Succeeded+"@") {
			t.Fatalf("after six steps: %v", got)
		}
		if m, _ := s.Get("m"); strings.Contains(strings.Join(func() []string {
			var e []string
			for _, a := range m.Actions {
				e = append(e, a.Error)
			}
			return e
		}(), " "), "moved") {
			t.Fatalf("an attempt moved between workers: %+v", m.Actions)
		}
	}
	doc := s.Doctor(&Insight{Workers: 8, Pool: pool})
	if !strings.Contains(detail(doc, "workers"), "2 of 3") {
		t.Fatalf("doctor workers: %q", detail(doc, "workers"))
	}
}
