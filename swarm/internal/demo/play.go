package demo

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// What a simulated session leaves in its run directory, beside receipt.json:
//
//	mem.json      swarm.SessionNotes plus the live frame stack (Notes)
//	attempt.json  every attempt with output, tool calls, exit code (Execution)
//	transient     a driver-level error (backoff, lost worker) the inspect verb
//	              reports while it exists, so swarmd journals and retries it
const (
	MemFile       = "mem.json"
	AttemptFile   = "attempt.json"
	TransientFile = "transient"
)

// Frame is one frame of a session's mem stack.
type Frame struct {
	Frame    string          `json:"frame"`
	Thoughts []swarm.MemNote `json:"thoughts,omitempty"`
	Facts    []swarm.MemNote `json:"facts,omitempty"`
}

// Popped is a frame the session popped, with what came of it.
type Popped struct {
	Frame  string `json:"frame"`
	Result string `json:"result"`
}

// Notes is mem.json: what swarmd's mem view reads, plus the stack.
type Notes struct {
	swarm.SessionNotes
	Worker  string   `json:"worker"`
	Profile string   `json:"profile"`
	Stack   []Frame  `json:"stack"`
	Popped  []Popped `json:"popped,omitempty"`
}

// ToolCall is one tool call of an attempt.
type ToolCall struct {
	Tool       string `json:"tool"`
	Input      string `json:"input"`
	Output     string `json:"output"`
	DurationMS int64  `json:"duration_ms"`
	OK         bool   `json:"ok"`
}

// Attempt is one try of a todo.
type Attempt struct {
	N          int        `json:"n"`
	Worker     string     `json:"worker"`
	Started    time.Time  `json:"started"`
	Ended      time.Time  `json:"ended,omitzero"`
	DurationMS int64      `json:"duration_ms"`
	Outcome    string     `json:"outcome"` // running, succeeded, retry, lost, failed
	ExitCode   int        `json:"exit_code"`
	Output     string     `json:"output,omitempty"`
	Stderr     string     `json:"stderr,omitempty"`
	Tools      []ToolCall `json:"tools"`
}

// RetryPolicy is the policy that applied to the todo.
type RetryPolicy struct {
	Name        string   `json:"name"`
	MaxAttempts int      `json:"max_attempts"`
	Backoff     []string `json:"backoff"`
	RetryOn     []string `json:"retry_on"`
}

// Execution is attempt.json.
type Execution struct {
	Session    string      `json:"session"`
	Todo       string      `json:"todo"`
	Outcome    string      `json:"outcome"`
	ExitCode   int         `json:"exit_code"`
	DurationMS int64       `json:"duration_ms"`
	Retry      RetryPolicy `json:"retry_policy"`
	Attempts   []Attempt   `json:"attempts"`
}

// Policy is the retry policy every demo todo runs under.
var Policy = RetryPolicy{Name: "exponential", MaxAttempts: 4, Backoff: []string{"3s", "6s", "12s"}, RetryOn: []string{"HTTP 429", "HTTP 503", "lease expired"}}

// Clock paces a play: the simulator sleeps, the backfill only advances.
type Clock interface {
	Now() time.Time
	Sleep(seconds float64)
}

// RealClock sleeps seconds divided by Speed.
type RealClock struct{ Speed float64 }

func (RealClock) Now() time.Time { return time.Now().UTC() }
func (c RealClock) Sleep(sec float64) {
	time.Sleep(time.Duration(sec * Pace / c.Speed * float64(time.Second)))
}

// FakeClock advances without sleeping.
type FakeClock struct{ T time.Time }

func (c *FakeClock) Now() time.Time    { return c.T }
func (c *FakeClock) Sleep(sec float64) { c.T = c.T.Add(time.Duration(sec * float64(time.Second))) }

func hash(s string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(s))
	return h.Sum32()
}

// Worker picks the persona that takes a todo of profile under key, and the
// one that takes over when it dies.
func Worker(profile, key string) (Persona, Persona) {
	var pool []Persona
	for _, p := range Personas {
		if p.Profile == profile {
			pool = append(pool, p)
		}
	}
	if len(pool) == 0 {
		pool = Personas
	}
	i := int(hash(key) % uint32(len(pool)))
	first := pool[i]
	other := pool[(i+1)%len(pool)]
	if other == first {
		other = Personas[(int(hash(key))+1)%len(Personas)]
	}
	return first, other
}

// SessionID is the session id a demo run reports.
func SessionID(profile, key string) string {
	p, _ := Worker(profile, key)
	return p.Name + "-" + key[:min(8, len(key))]
}

// Transient returns the driver error a run currently reports, if any.
func Transient(dir string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(dir, TransientFile))
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(b)), true
}

func notes(list [][2]string, by string) []swarm.MemNote {
	out := make([]swarm.MemNote, 0, len(list))
	for _, kv := range list {
		out = append(out, swarm.MemNote{Name: kv[0], Text: kv[1], By: by})
	}
	return out
}

func toolCall(spec string, ms int64, ok bool) ToolCall {
	verb, rest, _ := strings.Cut(spec, " ")
	tc := ToolCall{Tool: "bash", Input: spec, DurationMS: ms, OK: ok}
	switch verb {
	case "read", "write", "edit", "search", "grep":
		tc.Tool, tc.Input = verb, rest
	}
	switch {
	case !ok:
		tc.Output = "error: see stderr"
	case tc.Tool == "read":
		tc.Output = fmt.Sprintf("%d lines", 40+hash(spec)%400)
	case tc.Tool == "write", tc.Tool == "edit":
		tc.Output = fmt.Sprintf("%s: +%d -%d", rest, 8+hash(spec)%180, hash(spec)%40)
	case tc.Tool == "search", tc.Tool == "grep":
		tc.Output = fmt.Sprintf("%d matches", 2+hash(spec)%30)
	case strings.Contains(spec, " test"), strings.HasPrefix(spec, "go vet"):
		tc.Output = fmt.Sprintf("ok  \t%s\t%.2fs", strings.Fields(spec)[len(strings.Fields(spec))-1], float64(ms)/1000)
	default:
		tc.Output = "exit 0"
	}
	return tc
}

// Play runs the script of todo st of mission mi as the session of run key,
// writing mem.json and attempt.json into dir as it goes, and returns the
// terminal report.
func Play(dir, key string, mi Mission, st Step, clock Clock) (swarm.Report, error) {
	first, rescuer := Worker(st.Role, key)
	worker := first
	session := SessionID(st.Role, key)
	r := swarm.Report{Key: key, ID: session, Status: swarm.Running}
	start := clock.Now()
	ex := Execution{Session: session, Todo: mi.ID + "/" + st.ID, Outcome: "running", Retry: Policy}
	n := Notes{SessionNotes: swarm.SessionNotes{Session: session}, Worker: worker.Name, Profile: worker.Profile}
	learned := [][2]string{}
	var werr error
	save := func() {
		frame := ""
		n.Thoughts = nil
		for _, f := range n.Stack {
			frame = f.Frame
			n.Thoughts = append(n.Thoughts, f.Thoughts...)
		}
		for _, p := range n.Popped {
			n.Thoughts = append(n.Thoughts, swarm.MemNote{Name: "popped " + p.Frame, Text: p.Result, By: session})
		}
		if frame == "" {
			frame = st.ID
		}
		n.Frame = frame
		n.Facts = append(notes(mi.Facts, session), notes(learned, session)...)
		n.Rules = notes(mi.Rules, session)
		n.Worker, n.Profile = worker.Name, worker.Profile
		ex.DurationMS = clock.Now().Sub(start).Milliseconds()
		werr = errors.Join(werr, write(filepath.Join(dir, MemFile), n), write(filepath.Join(dir, AttemptFile), ex))
	}
	think := func(name, text string) swarm.MemNote { return swarm.MemNote{Name: name, Text: text, By: session} }
	push := func(f string, thoughts ...swarm.MemNote) {
		n.Stack = append(n.Stack, Frame{Frame: f, Thoughts: thoughts})
		save()
	}
	pop := func(result string) {
		top := n.Stack[len(n.Stack)-1]
		n.Stack = n.Stack[:len(n.Stack)-1]
		n.Popped = append(n.Popped, Popped{Frame: top.Frame, Result: result})
		save()
	}
	attempt := func() *Attempt {
		ex.Attempts = append(ex.Attempts, Attempt{N: len(ex.Attempts) + 1, Worker: worker.Name, Started: clock.Now(), Outcome: "running", Tools: []ToolCall{}})
		save()
		return &ex.Attempts[len(ex.Attempts)-1]
	}
	end := func(a *Attempt, outcome string, code int, output, stderr string) {
		a.Ended, a.Outcome, a.ExitCode, a.Output, a.Stderr = clock.Now(), outcome, code, output, stderr
		a.DurationMS = a.Ended.Sub(a.Started).Milliseconds()
		save()
	}
	transient := func(msg string) {
		p := filepath.Join(dir, TransientFile)
		if msg == "" {
			werr = errors.Join(werr, ignoreMissing(os.Remove(p)))
		} else {
			werr = errors.Join(werr, os.WriteFile(p, []byte(msg+"\n"), 0o600))
		}
	}

	tools := st.Tools
	if len(tools) == 0 {
		tools = []string{"read " + strings.ReplaceAll(st.ID, "/", "-") + ".md"}
	}
	share := float64(max(st.Seconds, 1)) / float64(len(tools)+1)
	approach := st.Thought
	if approach == "" {
		approach = "Plan: " + strings.TrimSuffix(st.Prompt, ".") + ", then pop with what came of it."
	}
	push(mi.ID, think("mission", mi.Brief))
	push(st.ID, think("approach", approach))
	// runTools plays tools[from:to] inside attempt a, one frame per call,
	// with a nested check frame for profiles that verify as they go.
	runTools := func(a *Attempt, from, to int) {
		for i := from; i < to; i++ {
			t := tools[i]
			push("tool: "+t, think("why", fmt.Sprintf("Step %d of %d: %s.", i+1, len(tools), t)))
			if i == from && (st.Role == "researcher" || st.Role == "builder" || st.Role == "chain") {
				push("check: "+t, think("verify", "Check the output before relying on it."))
				clock.Sleep(share / 2)
				pop("output checked")
				clock.Sleep(share / 2)
			} else {
				clock.Sleep(share)
			}
			a.Tools = append(a.Tools, toolCall(t, int64(share*1000), true))
			pop("ok")
		}
	}

	a := attempt()
	switch st.Event {
	case RateLimit, GiveUp:
		code, status, service := 75, "HTTP 429 Too Many Requests", "the API"
		failures := 2
		if st.Event == GiveUp {
			code, status, failures = 69, "HTTP 503 Service Unavailable", Policy.MaxAttempts
		}
		if f := strings.Fields(tools[len(tools)-1]); len(f) > 2 && strings.Contains(f[2], ".") {
			service = f[2]
		}
		runTools(a, 0, len(tools)-1)
		last := tools[len(tools)-1]
		for i := 0; i < failures; i++ {
			push("tool: "+last, think("why", "Call "+last+"."))
			clock.Sleep(share / 2)
			a.Tools = append(a.Tools, toolCall(last, int64(share*500), false))
			stderr := fmt.Sprintf("%s: %s %s", last, service, status)
			if st.Event == RateLimit {
				stderr += "; Retry-After: " + strings.TrimSuffix(Policy.Backoff[min(i, 2)], "s")
			}
			pop("failed: " + status)
			end(a, "retry", code, "", stderr)
			if i == Policy.MaxAttempts-1 {
				break
			}
			backoff := []float64{3, 6, 12}[min(i, 2)]
			transient(fmt.Sprintf("attempt %d/%d of %s: %s; backing off %s before attempt %d", i+1, Policy.MaxAttempts, last, status, Policy.Backoff[min(i, 2)], i+2))
			n.Stack[len(n.Stack)-1].Thoughts = append(n.Stack[len(n.Stack)-1].Thoughts, think(fmt.Sprintf("backoff-%d", i+1), fmt.Sprintf("%s answered %s; wait %.0fs (exponential backoff) and retry.", service, status, backoff)))
			save()
			clock.Sleep(backoff)
			transient("")
			a = attempt()
		}
		if st.Event == GiveUp {
			ex.Attempts[len(ex.Attempts)-1].Outcome = "failed"
			ex.Outcome, ex.ExitCode = "failed", code
			r.Status = swarm.Failed
			r.Error = fmt.Sprintf("gave up after %d attempts (exponential backoff 3s, 6s, 12s): %s answered %s; escalated to the operator on duty", Policy.MaxAttempts, service, status)
			pop("escalated: " + r.Error)
			pop("mission frame kept for the escalation")
			save()
			return r, werr
		}
		push("tool: "+last, think("why", "Retry "+last+" after the backoff."))
		clock.Sleep(share)
		a.Tools = append(a.Tools, toolCall(last, int64(share*1000), true))
		pop("ok after retry")
	case Die:
		cut := max(1, len(tools)/2)
		runTools(a, 0, cut)
		lost := clock.Now()
		end(a, "lost", 137, "", fmt.Sprintf("signal: killed; worker %s stopped heartbeating at %s", worker.Name, lost.Format(time.TimeOnly)))
		transient(fmt.Sprintf("worker %s lost: no heartbeat since %s; its lease on this todo expires unless it renews", worker.Name, lost.Format(time.TimeOnly)))
		clock.Sleep(float64(leaseSeconds) - lost.Sub(start).Seconds())
		transient("")
		dead := worker
		worker = rescuer
		n.Stack[len(n.Stack)-1].Thoughts = append(n.Stack[len(n.Stack)-1].Thoughts, think("takeover", fmt.Sprintf("%s took over the expired lease from %s and resumes after the last committed step.", worker.Name, dead.Name)))
		a = attempt()
		runTools(a, cut, len(tools))
	default:
		runTools(a, 0, len(tools))
	}
	clock.Sleep(share)
	learned = append(learned, st.Learns...)
	result := st.Result
	if result == "" {
		result = "completed " + mi.ID + "/" + st.ID
	}
	end(a, "succeeded", 0, result, "")
	ex.Outcome, ex.ExitCode = "succeeded", 0
	pop(result)
	pop("todo " + st.ID + " done")
	r.Status, r.Text = swarm.Succeeded, result
	return r, werr
}

func ignoreMissing(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func write(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
