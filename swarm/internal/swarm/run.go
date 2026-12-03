package swarm

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/runlog"
)

type RunNeighbors struct {
	Prev string `json:"prev,omitempty"`
	Next string `json:"next,omitempty"`
}

type RunDetail struct {
	Project  string        `json:"project"`
	Attempt  Attempt       `json:"attempt"`
	Prompt   string        `json:"prompt"`
	Trace    *runlog.Trace `json:"trace,omitempty"`
	Todo     RunNeighbors  `json:"todo"`
	Mission  RunNeighbors  `json:"mission"`
	Timeline RunNeighbors  `json:"timeline"`
	Retry    bool          `json:"retry,omitempty"`
	Waiting  []HumanItem   `json:"waiting,omitempty"`
}

func runID(a Attempt) string {
	if a.RunKey != "" {
		return a.RunKey
	}
	return fmt.Sprintf("rev-%d", a.StartRev)
}

// Resolve the key in this project's journal before accessing its driver files.
func (s *Store) Run(id string) (RunDetail, error) {
	all, _ := s.Attempts(AttemptFilter{})
	sort.SliceStable(all, func(i, j int) bool { return all[i].StartedAt.Before(all[j].StartedAt) })
	index := slices.IndexFunc(all, func(a Attempt) bool { return runID(a) == id })
	if index < 0 {
		return RunDetail{}, ErrMissing
	}
	a := all[index]
	d := RunDetail{Project: s.projectID, Attempt: a}
	neighbor := func(step int) (global, mission, todo string) {
		for i := index + step; i >= 0 && i < len(all); i += step {
			n := all[i]
			key := runID(n)
			if global == "" {
				global = key
			}
			if n.Mission != a.Mission {
				continue
			}
			if mission == "" {
				mission = key
			}
			if n.Action == a.Action {
				return global, mission, key
			}
		}
		return
	}
	d.Timeline.Prev, d.Mission.Prev, d.Todo.Prev = neighbor(-1)
	d.Timeline.Next, d.Mission.Next, d.Todo.Next = neighbor(1)
	m, err := s.Get(a.Mission)
	if err != nil {
		return d, err
	}
	for _, action := range m.Actions {
		if action.ID != a.Action {
			continue
		}
		d.Prompt = action.Prompt
		if action.RunKey != a.RunKey || a.RunKey == "" {
			break
		}
		d.Retry = action.Status == Failed && (action.Kind == "gnosh" || action.Kind == "planner")
		if action.Status == Succeeded {
			for _, h := range m.Actions {
				if h.WaitingSince != nil && slices.Contains(h.DependsOn, a.Action) {
					d.Waiting = append(d.Waiting, HumanItem{Mission: m.ID, Project: s.projectID, ID: h.ID, Kind: h.Kind, Prompt: h.Prompt, Since: *h.WaitingSince})
				}
			}
		}
		break
	}
	if ValidProject(a.RunKey) {
		dir := filepath.Join(s.Control(a.Mission), a.RunKey)
		if a.Outcome == OutcomeTimedOut {
			d.Trace, err = runlog.LoadTimeout(dir)
		} else {
			d.Trace, err = runlog.Load(dir)
		}
		if d.Trace == nil && err == nil && a.Outcome != OutcomeTimedOut {
			// Older simulator runs already own a memory snapshot under this key.
			d.Trace = legacyRunMemory(dir, a.Session)
		}
	}
	return d, err
}

func legacyRunMemory(dir, session string) *runlog.Trace {
	file, err := os.Open(filepath.Join(dir, "mem.json"))
	if err != nil {
		return nil
	}
	defer file.Close()
	const limit = 1 << 20
	b, err := io.ReadAll(io.LimitReader(file, limit+1))
	var header struct{ Session string }
	if err != nil || len(b) > limit || session == "" || json.Unmarshal(b, &header) != nil || header.Session != session {
		return nil
	}
	trace := &runlog.Trace{Source: "receipt"}
	trace.Add(runlog.Event{Kind: "memory", Text: string(b)})
	return trace
}

// Compare the failed run key under the store lock. A replayed click must never
// retry a later failure. Reopen downstream work blocked by this dependency.
func (s *Store) retryRun(id string) (Mission, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fault != nil {
		return Mission{}, s.fault
	}
	for _, m := range s.missions {
		for i, a := range m.Actions {
			if id == "" || a.RunKey != id {
				continue
			}
			if (a.Kind != "gnosh" && a.Kind != "planner") || a.Status != Failed {
				return Mission{}, ErrConflict
			}
			m.Actions = slices.Clone(m.Actions)
			m.Revision++
			m.Actions[i] = Action{ActionSpec: a.ActionSpec, Origin: a.Origin, Repair: a.Repair, Status: Pending, Attempt: a.Attempt}
			reopened := map[string]bool{a.ID: true}
			states := actionStates(m)
			for changed := true; changed; {
				changed = false
				for j := range m.Actions {
					d := &m.Actions[j]
					if d.Status != Blocked || !slices.ContainsFunc(d.DependsOn, func(id string) bool { return reopened[id] }) {
						continue
					}
					if _, bad := prerequisites(*d, states); bad != "" {
						continue
					}
					d.Status, d.Error, d.Ended = Pending, "", 0
					states[d.ID], reopened[d.ID], changed = Pending, true, true
				}
			}
			return s.put(m)
		}
	}
	return Mission{}, ErrMissing
}

// LiveRun holds the fields needed to draw one attempt on the worker timeline.
type LiveRun struct {
	Key         string     `json:"run_key"`
	Mission     string     `json:"mission"`
	Action      string     `json:"action"`
	Worker      string     `json:"worker,omitempty"`
	StartedAt   time.Time  `json:"started_at"`
	EndedAt     *time.Time `json:"ended_at,omitempty"`
	Outcome     string     `json:"outcome"`
	CurrentTool string     `json:"current_tool,omitempty"`
	Turns       []LiveTurn `json:"turns,omitempty"`
}
type LiveTurn struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}
type LiveWindow struct {
	Now  time.Time `json:"now"`
	Runs []LiveRun `json:"runs"`
}

// Only active runs need trace files. Read them after releasing the journal lock.
func (s *Store) liveWindow() LiveWindow {
	now := s.now().UTC()
	window := LiveWindow{Now: now, Runs: []LiveRun{}}
	attempts, _ := s.Attempts(AttemptFilter{})
	for _, a := range attempts {
		if a.EndedAt != nil && a.EndedAt.Before(now.Add(-15*time.Minute)) {
			continue
		}
		r := LiveRun{Key: runID(a), Mission: a.Mission, Action: a.Action, Worker: a.Worker, StartedAt: a.StartedAt, EndedAt: a.EndedAt, Outcome: a.Outcome}
		if a.EndedAt == nil && ValidProject(a.RunKey) {
			trace, _ := runlog.Load(filepath.Join(s.Control(a.Mission), a.RunKey))
			if trace != nil {
				r.preview(trace)
			}

		}
		window.Runs = append(window.Runs, r)
	}
	return window
}

// Pair results with calls within each agent. A nested call can finish while
// its parent tool is still running.
func (r *LiveRun) preview(trace *runlog.Trace) {
	ended := map[[2]string]bool{}
	for i := len(trace.Events) - 1; i >= 0; i-- {
		e := trace.Events[i]
		key := [2]string{e.Agent, e.ID}
		text := e.Text
		switch e.Kind {
		case "result":
			ended[key] = true
		case "call":
			text = e.Name
			if r.CurrentTool == "" && e.ID != "" && !ended[key] {
				r.CurrentTool = e.Name
			}
		case "prompt", "user", "assistant", "update":
		default:
			continue
		}
		if len(r.Turns) == 3 && r.CurrentTool != "" {
			break
		}
		if text == "" || len(r.Turns) >= 3 {
			continue
		}
		// Keep structured values intact until the console applies viewer redaction.
		if len(text) > 2048 {
			text = "Long message · open run to read"
		}
		r.Turns = append(r.Turns, LiveTurn{e.Kind, text})
	}
	slices.Reverse(r.Turns)
}
