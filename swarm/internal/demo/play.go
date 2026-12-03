package demo

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/runlog"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// A simulated session plays one attempt of a todo. What it produced (text,
// tool calls, stderr, exit code, outcome) goes to swarmd in its terminal
// report, so the store holds attempts, retries and outputs the same way for
// simulated and real runs; retries follow the todo's swarmd retry policy.
// The session's live mem stack is the one file it keeps beside its receipt:
//
//	mem.json  swarm.SessionNotes plus the frame stack (Notes), read by
//	          GET /v1/mem/{mission} and /v1/mem/{mission}/stack
const MemFile = "mem.json"

// EngineVersion and Model are what the simulator reports on every attempt.
const (
	EngineVersion = "sim-1"
	Model         = "scripted-demo"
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

// Policy is the swarmd retry policy of every demo todo: four attempts,
// exponential backoff 3 s, 6 s, 12 s.
var Policy = swarm.RetryPolicy{MaxAttempts: 4, BackoffSeconds: 3, BackoffFactor: 2}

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

// Worker picks the persona that takes a todo of profile under key.
func Worker(profile, key string) Persona {
	var pool []Persona
	for _, p := range Personas {
		if p.Profile == profile {
			pool = append(pool, p)
		}
	}
	if len(pool) == 0 {
		pool = Personas
	}
	return pool[int(hash(key)%uint32(len(pool)))]
}

// SessionID is the session id a demo run reports.
func SessionID(profile, key string) string {
	return Worker(profile, key).Name + "-" + key[:min(8, len(key))]
}

func notes(list [][2]string, by string) []swarm.MemNote {
	out := make([]swarm.MemNote, 0, len(list))
	for _, kv := range list {
		out = append(out, swarm.MemNote{Name: kv[0], Text: kv[1], By: by})
	}
	return out
}

func toolCall(spec string, ms int64, ok bool) swarm.ToolCall {
	verb, rest, _ := strings.Cut(spec, " ")
	tc := swarm.ToolCall{Name: "bash", Input: spec, DurationMS: ms}
	switch verb {
	case "read", "write", "edit", "search", "grep":
		tc.Name, tc.Input = verb, rest
	}
	switch {
	case !ok:
		tc.Error = "error: see stderr"
	case tc.Name == "read":
		tc.Output = fmt.Sprintf("%d lines", 40+hash(spec)%400)
	case tc.Name == "write", tc.Name == "edit":
		tc.Output = fmt.Sprintf("%s: +%d -%d", rest, 8+hash(spec)%180, hash(spec)%40)
	case tc.Name == "search", tc.Name == "grep":
		tc.Output = fmt.Sprintf("%d matches", 2+hash(spec)%30)
	case strings.Contains(spec, " test"), strings.HasPrefix(spec, "go vet"):
		tc.Output = fmt.Sprintf("ok  \t%s\t%.2fs", strings.Fields(spec)[len(strings.Fields(spec))-1], float64(ms)/1000)
	default:
		tc.Output = "exit 0"
	}
	return tc
}

// Failures is how many attempts of st fail before one succeeds (-1:
// every attempt fails).
func Failures(st Step) int {
	switch {
	case st.Flaky > 0:
		return st.Flaky
	case st.Event == RateLimit:
		return 2
	case st.Event == Die:
		return 1
	case st.Event == GiveUp:
		return -1
	}
	return 0
}

// Play runs attempt (1-based) of todo st of mission mi as the session of
// run key, keeping its mem stack in dir/mem.json as it goes, and returns
// the terminal report with the attempt's output.
func Play(dir, key string, attempt int, mi Mission, st Step, clock Clock) (swarm.Report, error) {
	attempt = max(attempt, 1)
	worker := Worker(st.Role, key)
	session := SessionID(st.Role, key)
	r := swarm.Report{Key: key, ID: session, Status: swarm.Running, EngineVersion: EngineVersion, Model: Model}
	n := Notes{SessionNotes: swarm.SessionNotes{Session: session}, Worker: worker.Name, Profile: worker.Profile}
	out := &swarm.Output{}
	trace := runlog.Trace{Source: "simulator"}
	record := func(e runlog.Event) { e.At = clock.Now(); trace.Add(e) }
	record(runlog.Event{Kind: "system", Text: "Complete the assigned todo. Record the outcome in memory."})
	record(runlog.Event{Kind: "prompt", Text: st.Prompt})
	var werr error
	var learned [][2]string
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
		if werr == nil {
			werr = write(filepath.Join(dir, MemFile), n)
			b, _ := json.Marshal(n)
			record(runlog.Event{Kind: "memory", Text: string(b)})
			if werr == nil {
				werr = trace.Save(dir)
			}
		}
	}
	think := func(name, text string) swarm.MemNote { return swarm.MemNote{Name: name, Text: text, By: session} }
	seq := 0
	call := func(name, args string) string {
		seq++
		id := fmt.Sprintf("call-%d", seq)
		record(runlog.Event{Kind: "call", Name: name, Args: args, ID: id, Tokens: &runlog.Tokens{Input: int64(80 + seq*7), Output: int64(4 + len(args)/4)}})
		return id
	}
	push := func(f string, thoughts ...swarm.MemNote) {
		args, _ := json.Marshal(map[string]any{"frame": f, "thoughts": thoughts})
		id := call("mem.push", string(args))
		n.Stack = append(n.Stack, Frame{Frame: f, Thoughts: thoughts})
		record(runlog.Event{Kind: "result", ID: id, Text: f})
		save()
	}
	pop := func(result string) {
		id := call("mem.pop", result)
		top := n.Stack[len(n.Stack)-1]
		record(runlog.Event{Kind: "result", ID: id, Text: top.Frame})
		n.Stack = n.Stack[:len(n.Stack)-1]
		n.Popped = append(n.Popped, Popped{Frame: top.Frame, Result: result})
		save()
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
	record(runlog.Event{Kind: "assistant", Text: approach, Tokens: &runlog.Tokens{Input: 84, Output: int64(1 + len(approach)/4)}})
	push(mi.ID, think("mission", mi.Brief))
	push(st.ID, think("approach", approach))
	if attempt > 1 {
		n.Stack[len(n.Stack)-1].Thoughts = append(n.Stack[len(n.Stack)-1].Thoughts, think("retry", fmt.Sprintf("Attempt %d of %d under the swarmd retry policy; attempt %d failed.", attempt, Policy.MaxAttempts, attempt-1)))
		save()
	}
	runTools := func(from, to int) {
		for i := from; i < to; i++ {
			t := tools[i]
			tc := toolCall(t, int64(share*1000), true)
			push("tool: "+t, think("why", fmt.Sprintf("Step %d of %d: %s.", i+1, len(tools), t)))
			id := call(tc.Name, tc.Input)
			if i == from && (st.Role == "researcher" || st.Role == "builder" || st.Role == "chain") {
				push("check: "+t, think("verify", "Check the output before relying on it."))
				clock.Sleep(share / 2)
				pop("output checked")
				clock.Sleep(share / 2)
			} else {
				if werr == nil {
					werr = trace.Save(dir)
				}
				clock.Sleep(share)
			}
			out.ToolCalls = append(out.ToolCalls, tc)
			result := runlog.Event{Kind: "result", ID: id, Text: tc.Output}
			switch tc.Name {
			case "bash":
				code := 0
				result.ExitCode = &code
				result.Split, result.Stdout = true, tc.Output
			case "edit", "write":
				result.Diff = "--- " + tc.Input + "\n+++ " + tc.Input + "\n@@ -1 +1 @@\n-status: pending\n+status: verified"
			case "read":
				result.Text = mi.Title + "\n" + mi.Brief
			}
			record(result)
			pop("ok")
		}
	}
	finish := func(code int, outcome string) (swarm.Report, error) {
		r.ExitCode, r.Outcome, r.Output = &code, outcome, out
		text := r.Text
		if text == "" {
			text = r.Error
		}
		record(runlog.Event{Kind: "report", Text: text, Error: code != 0, ExitCode: &code})
		if werr == nil {
			werr = trace.Save(dir)
		}
		return r, werr
	}
	failures := Failures(st)
	failing := failures < 0 || attempt <= failures
	switch {
	case failing && st.Event == Die:
		cut := max(1, len(tools)/2)
		runTools(0, cut)
		lost := clock.Now()
		clock.Sleep(max(5, float64(leaseSeconds)-float64(st.Seconds)/2))
		out.Stderr = fmt.Sprintf("signal: killed; worker %s stopped heartbeating at %s and its lease expired", worker.Name, lost.Format(time.TimeOnly))
		r.Status, r.Error = swarm.Failed, fmt.Sprintf("worker %s lost: lease expired after %ds without a heartbeat", worker.Name, leaseSeconds)
		pop("lost: " + r.Error)
		pop("mission frame released for the next attempt")
		return finish(137, swarm.OutcomeFailed)
	case failing:
		code, status, service := 75, "HTTP 429 Too Many Requests", "the API"
		if st.Event == GiveUp || st.Flaky > 0 {
			code, status = 69, "HTTP 503 Service Unavailable"
		}
		last := tools[len(tools)-1]
		if f := strings.Fields(last); len(f) > 2 && strings.Contains(f[2], ".") {
			service = f[2]
		}
		runTools(0, len(tools)-1)
		push("tool: "+last, think("why", "Call "+last+"."))
		clock.Sleep(share / 2)
		tc := toolCall(last, int64(share*500), false)
		out.ToolCalls = append(out.ToolCalls, tc)
		out.Stderr = fmt.Sprintf("%s: %s %s", last, service, status)
		r.Status = swarm.Failed
		id := call(tc.Name, tc.Input)
		event := runlog.Event{Kind: "result", ID: id, Text: out.Stderr, Error: true}
		if tc.Name == "bash" {
			event.Split, event.Stderr = true, out.Stderr
			event.ExitCode = &code
		}
		record(event)
		r.Error = fmt.Sprintf("%s answered %s", service, status)
		if failures < 0 && attempt >= Policy.MaxAttempts {
			r.Error = fmt.Sprintf("gave up after %d attempts (exponential backoff 3s, 6s, 12s): %s answered %s; escalated to the operator on duty", Policy.MaxAttempts, service, status)
		}
		pop("failed: " + status)
		pop("attempt failed: " + r.Error)
		pop("mission frame kept for the next attempt")
		return finish(code, swarm.OutcomeFailed)
	}
	from := 0
	if st.Event == Die {
		from = max(1, len(tools)/2)
		n.Stack[len(n.Stack)-1].Thoughts = append(n.Stack[len(n.Stack)-1].Thoughts, think("takeover", fmt.Sprintf("%s took over after the previous worker's lease expired, and resumes after its last committed step.", worker.Name)))
		save()
	}
	runTools(from, len(tools))
	clock.Sleep(share)
	learned = st.Learns
	result := st.Result
	if result == "" {
		result = "completed " + mi.ID + "/" + st.ID
	}
	out.Text = result
	out.Stdout = fmt.Sprintf("%d tool calls, %d ok", len(out.ToolCalls), len(out.ToolCalls))
	pop(result)
	pop("todo " + st.ID + " done")
	r.Status, r.Text = swarm.Succeeded, result
	return finish(0, swarm.OutcomeSucceeded)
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
