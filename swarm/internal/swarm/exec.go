package swarm

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
)

// ---------------------------------------------------------------- retry policy

// RetryPolicy is how a todo is retried. Every field is optional: the zero
// value is one attempt, no backoff and no timeout, the behaviour before
// policies existed.
type RetryPolicy struct {
	MaxAttempts    int     `json:"max_attempts,omitempty"`    // 0 or 1: no retry
	BackoffSeconds float64 `json:"backoff_seconds,omitempty"` // delay before the 2nd attempt
	BackoffFactor  float64 `json:"backoff_factor,omitempty"`  // multiplier per later attempt; 0 means 2
	TimeoutSeconds float64 `json:"timeout_seconds,omitempty"` // an attempt running longer times out; 0: never
}

func (p *RetryPolicy) validate() error {
	if p == nil {
		return nil
	}
	if p.MaxAttempts < 0 || p.MaxAttempts > 20 || p.BackoffSeconds < 0 || p.BackoffSeconds > 3600 || p.BackoffFactor < 0 || p.BackoffFactor > 10 || p.TimeoutSeconds < 0 || p.TimeoutSeconds > 86400 ||
		math.IsNaN(p.BackoffSeconds) || math.IsNaN(p.BackoffFactor) || math.IsNaN(p.TimeoutSeconds) {
		return fmt.Errorf("%w: retry policy out of range (max_attempts 0..20, backoff 0..3600 s, factor 0..10, timeout 0..86400 s)", ErrInvalid)
	}
	return nil
}

// Effective returns the policy that applies to an action, defaults filled.
func (p *RetryPolicy) Effective() RetryPolicy {
	out := RetryPolicy{MaxAttempts: 1, BackoffFactor: 2}
	if p == nil {
		return out
	}
	out.BackoffSeconds, out.TimeoutSeconds = p.BackoffSeconds, p.TimeoutSeconds
	if p.MaxAttempts > 1 {
		out.MaxAttempts = p.MaxAttempts
	}
	if p.BackoffFactor > 0 {
		out.BackoffFactor = p.BackoffFactor
	}
	return out
}

// Delay is the wait after attempt n (1-based) fails, capped at one hour.
func (p RetryPolicy) Delay(n int) time.Duration {
	s := p.BackoffSeconds * math.Pow(p.BackoffFactor, float64(max(0, n-1)))
	return time.Duration(min(s, 3600) * float64(time.Second))
}

func samePolicy(a, b *RetryPolicy) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

// ---------------------------------------------------------------- output

// Attempt outcomes.
const (
	OutcomeRunning   = "running"
	OutcomeSucceeded = "succeeded"
	OutcomeFailed    = "failed"
	OutcomeCancelled = "cancelled"
	OutcomeTimedOut  = "timed_out"
)

// ToolCall is one tool call an engine session made during an attempt.
type ToolCall struct {
	Name       string `json:"name"`
	Input      string `json:"input,omitempty"`
	Output     string `json:"output,omitempty"`
	Error      string `json:"error,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
}

// Output is what an attempt produced. A driver may report it in full; the
// store keeps it bounded.
type Output struct {
	ToolCallCount *int       `json:"tool_call_count,omitempty"` // total, including calls beyond the detail limit
	Text          string     `json:"text,omitempty"`
	ToolCalls     []ToolCall `json:"tool_calls,omitzero"`
	Stdout        string     `json:"stdout,omitempty"`
	Stderr        string     `json:"stderr,omitempty"`
	Truncated     bool       `json:"truncated,omitempty"`
}

const (
	outputStreamLimit = 16 << 10
	outputFieldLimit  = 4 << 10
	outputCallLimit   = 50
)

func clip(s string, n int, cut *bool) string {
	if len(s) <= n {
		return s
	}
	*cut = true
	return strings.ToValidUTF8(s[:n], "")
}

// toolCalls distinguishes an unreported count from an explicitly empty list.
func (o *Output) toolCalls() (int, bool) {
	if o == nil {
		return 0, false
	}
	if o.ToolCallCount != nil && *o.ToolCallCount >= 0 {
		return max(*o.ToolCallCount, len(o.ToolCalls)), true
	}
	return len(o.ToolCalls), o.ToolCalls != nil
}

// bounded returns a copy of o within the store's limits, text defaulting
// to the report's text.
func bounded(o *Output, text string) *Output {
	out := Output{}
	if o != nil {
		out = *o
		if count, ok := o.toolCalls(); ok {
			out.ToolCallCount = &count
		} else {
			out.ToolCallCount = nil
		}
		out.ToolCalls = nil
		for i, c := range o.ToolCalls {
			if i == outputCallLimit {
				out.Truncated = true
				break
			}
			c.Input = clip(c.Input, outputFieldLimit, &out.Truncated)
			c.Output = clip(c.Output, outputFieldLimit, &out.Truncated)
			c.Error = clip(c.Error, outputFieldLimit, &out.Truncated)
			out.ToolCalls = append(out.ToolCalls, c)
		}
	}
	if out.Text == "" {
		out.Text = text
	}
	out.Text = clip(out.Text, outputStreamLimit, &out.Truncated)
	out.Stdout = clip(out.Stdout, outputStreamLimit, &out.Truncated)
	out.Stderr = clip(out.Stderr, outputStreamLimit, &out.Truncated)
	if out.Text == "" && out.Stdout == "" && out.Stderr == "" && out.ToolCallCount == nil {
		return nil
	}
	return &out
}

// ---------------------------------------------------------------- attempts

// Attempt is one run of a todo, replayed from the journal.
type Attempt struct {
	autopilot.Origin
	Usage     *autopilot.Usage `json:"usage,omitempty"`
	Mission   string           `json:"mission"`
	Action    string           `json:"action"`
	N         int              `json:"n"`
	RunKey    string           `json:"run_key"`
	Session   string           `json:"session,omitempty"`
	Worker    string           `json:"worker,omitempty"`
	StartRev  uint64           `json:"start_rev"`
	EndRev    uint64           `json:"end_rev,omitempty"`
	StartedAt time.Time        `json:"started_at"`
	EndedAt   *time.Time       `json:"ended_at,omitempty"`
	Duration  float64          `json:"duration_seconds"`
	Outcome   string           `json:"outcome"`
	Error     string           `json:"error,omitempty"`
	ExitCode  *int             `json:"exit_code,omitempty"`
	Output    *Output          `json:"output,omitempty"`
	Retried   bool             `json:"retried,omitempty"`
	NextAt    *time.Time       `json:"next_attempt_at,omitempty"`
	Errors    int              `json:"driver_errors,omitempty"` // driver errors while it ran, each retried at the next poll
	// Version stamp: the swarm build, driver and engine that ran it, and
	// the engine version and model it reported.
	Build         string `json:"build,omitempty"`
	Driver        string `json:"driver,omitempty"`
	Engine        string `json:"engine,omitempty"`
	EngineVersion string `json:"engine_version,omitempty"`
	Model         string `json:"model,omitempty"`
}

// AttemptFilter selects attempts; empty fields match all.
type AttemptFilter struct {
	Mission, Action, Session, Worker string
	Build, Model                     string // Unstamped matches attempts recorded before stamps
	Limit                            int    // the most recent; 0: all
}

func terminalOutcome(e JournalEntry) string {
	if e.Outcome != "" {
		return e.Outcome
	}
	if e.To == Succeeded {
		return OutcomeSucceeded
	}
	return OutcomeFailed
}

// replayAttempts folds journal entries into attempts, oldest first.
func replayAttempts(entries []JournalEntry, now time.Time) []Attempt {
	var out []Attempt
	open := map[string]int{} // mission/action -> index of the running attempt
	counts := map[string]int{}
	for _, e := range entries {
		if e.Action == "" {
			continue
		}
		key := e.Mission + "/" + e.Action
		i, running := open[key]
		switch {
		case e.Kind == JournalError:
			if running {
				out[i].Errors++
				out[i].Error = e.Error
			}
		case e.Kind != JournalStatus:
		case e.To == Starting || (activeAttempt(e.To) && !running):
			counts[key]++
			n := e.Attempt
			if n == 0 {
				n = counts[key]
			}
			outcome := e.To
			if outcome == Starting {
				outcome = OutcomeRunning
			}
			out = append(out, Attempt{Origin: attemptOrigin(e), Mission: e.Mission, Action: e.Action, N: n, RunKey: e.RunKey, Session: e.Session, Worker: e.Worker, StartRev: e.Rev, StartedAt: e.At, Outcome: outcome, Build: e.Build, Driver: e.Driver, Engine: e.Engine, EngineVersion: e.EngineVersion, Model: e.Model})
			open[key] = len(out) - 1
		case e.To == Running || e.To == Waiting:
			out[i].Outcome = e.To
			out[i].Session = e.Session
			if e.EngineVersion != "" {
				out[i].EngineVersion = e.EngineVersion
			}
			if e.Model != "" {
				out[i].Model = e.Model
			}
			if e.Worker != "" {
				out[i].Worker = e.Worker
			}
		case running && (e.To == Succeeded || e.To == Failed || e.To == Pending || e.To == Blocked):
			a := &out[i]
			at := e.At
			a.EndedAt, a.EndRev, a.Outcome = &at, e.Rev, terminalOutcome(e)
			a.Error, a.ExitCode, a.Output, a.Usage = e.Error, e.ExitCode, e.Output, e.Usage
			if e.EngineVersion != "" {
				a.EngineVersion = e.EngineVersion
			}
			if e.Model != "" {
				a.Model = e.Model
			}
			if a.Output == nil && e.Result != "" {
				a.Output = &Output{Text: e.Result}
			}
			if e.Session != "" {
				a.Session = e.Session
			}
			if e.To == Pending {
				a.Retried, a.NextAt = true, e.NextAt
			}
			delete(open, key)
		}
	}
	for i := range out {
		end := now
		if out[i].EndedAt != nil {
			end = *out[i].EndedAt
		}
		out[i].Duration = math.Round(end.Sub(out[i].StartedAt).Seconds()*1000) / 1000
	}
	return out
}

// Attempts returns the attempts that match f, oldest first, and the head.
func (s *Store) Attempts(f AttemptFilter) ([]Attempt, uint64) {
	s.mu.Lock()
	entries, now := s.journal, s.now().UTC()
	s.mu.Unlock()
	all := replayAttempts(entries, now)
	out := []Attempt{}
	for _, a := range all {
		if (f.Mission == "" || a.Mission == f.Mission) && (f.Action == "" || a.Action == f.Action) && (f.Session == "" || a.Session == f.Session) && (f.Worker == "" || a.Worker == f.Worker) &&
			(f.Build == "" || a.Build == f.Build || (f.Build == Unstamped && a.Build == "")) && (f.Model == "" || a.Model == f.Model) {
			out = append(out, a)
		}
	}
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[len(out)-f.Limit:]
	}
	return out, uint64(len(entries))
}

// Exec is the execution detail of one todo: its policy and every attempt.
type Exec struct {
	Mission      string      `json:"mission"`
	Action       Action      `json:"action"`
	Dependents   []string    `json:"dependents"`
	Policy       RetryPolicy `json:"policy"`
	Attempts     []Attempt   `json:"attempts"`
	AttemptsLeft int         `json:"attempts_left"`
	NextAt       *time.Time  `json:"next_attempt_at,omitempty"`
	Now          time.Time   `json:"now"`
}

// Exec returns the execution detail of mission/action.
func (s *Store) Exec(mission, action string) (Exec, error) {
	m, err := s.Get(mission)
	if err != nil {
		return Exec{}, err
	}
	out := Exec{Mission: mission, Dependents: []string{}, Now: s.now().UTC()}
	found := false
	for _, a := range m.Actions {
		if a.ID == action {
			out.Action, found = a, true
		}
		for _, d := range a.DependsOn {
			if d == action {
				out.Dependents = append(out.Dependents, a.ID)
			}
		}
	}
	if !found {
		return Exec{}, ErrMissing
	}
	out.Policy = out.Action.Retry.Effective()
	out.Attempts, _ = s.Attempts(AttemptFilter{Mission: mission, Action: action})
	out.AttemptsLeft = max(0, out.Policy.MaxAttempts-out.Action.Attempt)
	if out.Action.Status == Succeeded || out.Action.Status == Failed || out.Action.Status == Blocked {
		out.AttemptsLeft = 0
	}
	if out.Action.Status == Pending {
		out.NextAt = out.Action.NextAt
	}
	return out, nil
}

// ---------------------------------------------------------------- mem stack

// StackFrame is one mem frame on a session's stack.
type StackFrame struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Depth     int       `json:"depth"`
	State     string    `json:"state"`
	Held      bool      `json:"held"`
	PushedRev uint64    `json:"pushed_rev"`
	PoppedRev uint64    `json:"popped_rev,omitempty"`
	Thoughts  []MemNote `json:"thoughts"`
	Facts     []MemNote `json:"facts"`
	Rules     []MemNote `json:"rules"`
	Holds     []string  `json:"holds"`
}

// StackEvent is a push or a pop on a session's stack.
type StackEvent struct {
	Rev     uint64    `json:"rev"`
	At      time.Time `json:"at"`
	Op      string    `json:"op"` // push or pop
	Frame   string    `json:"frame"`
	Session string    `json:"session"`
	Outcome string    `json:"outcome,omitempty"`
}

// StackSession is one session of a mission, for the stack's picker.
type StackSession struct {
	ID       string `json:"id"`
	Action   string `json:"action"`
	Worker   string `json:"worker,omitempty"`
	FirstRev uint64 `json:"first_rev"`
	LastRev  uint64 `json:"last_rev"`
	State    string `json:"state"` // working, waiting or ended
}

// MemStack is a session's stack of mem frames at a revision.
type MemStack struct {
	Mission  string         `json:"mission"`
	Session  string         `json:"session"`
	Rev      uint64         `json:"rev"`
	Head     uint64         `json:"head"`
	Sessions []StackSession `json:"sessions"`
	Frames   []StackFrame   `json:"frames"`
	Events   []StackEvent   `json:"events"`
}

// MemStack replays the stack of mem frames of session on mission at rev
// (0: the head). As gnosh nests them, a session taking a todo pushes the
// mission's root frame, each enclosing todo frame, then the todo's own
// frame; it pops them when the attempt ends. An empty session picks the
// latest working session, else the latest.
func (s *Store) MemStack(mission, session string, rev uint64) (MemStack, error) {
	m, err := s.Get(mission)
	if err != nil {
		return MemStack{}, err
	}
	s.mu.Lock()
	entries := s.journal
	s.mu.Unlock()
	head := uint64(len(entries))
	if rev == 0 || rev > head {
		rev = head
	}
	out := MemStack{Mission: mission, Rev: rev, Head: head, Sessions: []StackSession{}, Frames: []StackFrame{}, Events: []StackEvent{}}
	ids := map[string]bool{}
	for _, a := range m.Actions {
		ids[a.ID] = true
	}
	path := func(action string) []string { // root first
		chain := []string{action}
		for prefix := action; ; {
			i := strings.LastIndexByte(prefix, '/')
			if i < 0 {
				break
			}
			prefix = prefix[:i]
			if ids[prefix] {
				chain = append(chain, prefix)
			}
		}
		chain = append(chain, mission)
		for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
			chain[i], chain[j] = chain[j], chain[i]
		}
		return chain
	}
	attempts := replayAttempts(entries, s.now().UTC())
	bySession := map[string]*StackSession{}
	var order []string
	for _, a := range attempts {
		if a.Mission != mission || a.Session == "" {
			continue
		}
		ss := bySession[a.Session]
		if ss == nil {
			ss = &StackSession{ID: a.Session, Action: a.Action, Worker: a.Worker, FirstRev: a.StartRev}
			bySession[a.Session] = ss
			order = append(order, a.Session)
		}
		ss.LastRev, ss.State = a.EndRev, "ended"
		if a.EndedAt == nil {
			ss.LastRev, ss.State = head, "working"
			if a.Outcome == Waiting {
				ss.State = Waiting
			}
		}
	}
	for _, id := range order {
		out.Sessions = append(out.Sessions, *bySession[id])
	}
	if session == "" {
		for _, ss := range out.Sessions {
			session = ss.ID
		}
		for _, ss := range out.Sessions {
			if ss.State != "ended" {
				session = ss.ID
			}
		}
	}
	out.Session = session
	if session == "" {
		return out, nil
	}
	state := Replay(entries, rev)[mission]
	status := func(id string) string {
		if state == nil {
			return Pending
		}
		if a, ok := state.Actions[id]; ok && a.Status != "" {
			return a.Status
		}
		return Pending
	}
	runKeys := map[string]string{}
	for _, a := range m.Actions {
		runKeys[a.ID] = a.RunKey
	}
	for _, a := range attempts {
		if a.Mission != mission || a.Session != session {
			continue
		}
		chain := path(a.Action)
		for _, f := range chain {
			out.Events = append(out.Events, StackEvent{Rev: a.StartRev, At: a.StartedAt, Op: "push", Frame: f, Session: session})
		}
		if a.EndedAt != nil {
			for i := len(chain) - 1; i >= 0; i-- {
				out.Events = append(out.Events, StackEvent{Rev: a.EndRev, At: *a.EndedAt, Op: "pop", Frame: chain[i], Session: session, Outcome: a.Outcome})
			}
		}
		if a.StartRev > rev || (a.EndedAt != nil && a.EndRev <= rev) {
			continue
		}
		var notes SessionNotes
		if a.RunKey != "" {
			notes, _ = readNotes(filepath.Join(s.Control(mission), a.RunKey, "mem.json"))
		}
		for depth, f := range chain {
			frame := StackFrame{ID: f, Title: strings.ReplaceAll(f[strings.LastIndexByte(f, '/')+1:], "-", " "), Depth: depth, PushedRev: a.StartRev, State: memState[status(f)], Thoughts: []MemNote{}, Facts: []MemNote{}, Rules: []MemNote{}, Holds: []string{}}
			if a.EndedAt != nil {
				frame.PoppedRev = a.EndRev
			}
			switch {
			case depth == 0:
				frame.Title, frame.State = "mission "+mission, memState[Running]
				frame.Facts, frame.Rules = append(frame.Facts, notes.Facts...), append(frame.Rules, notes.Rules...)
				frame.Holds = append(frame.Holds, a.Action)
			case f == a.Action:
				frame.Held = true
				frame.Holds = append(frame.Holds, a.Action)
				frame.Thoughts = append(frame.Thoughts, notes.Thoughts...)
			default:
				if parent, ok := readNotes(filepath.Join(s.Control(mission), runKeys[f], "mem.json")); ok && runKeys[f] != "" {
					frame.Thoughts = append(frame.Thoughts, parent.Thoughts...)
				}
			}
			out.Frames = append(out.Frames, frame)
		}
	}
	sort.SliceStable(out.Events, func(i, j int) bool { return out.Events[i].Rev < out.Events[j].Rev })
	return out, nil
}
