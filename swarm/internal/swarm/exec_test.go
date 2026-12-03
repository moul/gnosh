package swarm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/logring"
)

// scripted answers ensure with a running session and inspect with the
// next scripted terminal report of that action, or running when none.
type scripted struct {
	mu      sync.Mutex
	reports map[string][]Report // action -> terminal report per attempt
	used    map[string]int
}

func (e *scripted) Call(_ context.Context, verb string, j Job) (Report, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := Report{Key: j.Key, ID: "sess-" + j.Key[:8], Status: Running}
	if verb == "ensure" {
		return r, nil
	}
	script := e.reports[j.Action]
	if e.used[j.Action] < len(script) {
		next := script[e.used[j.Action]]
		e.used[j.Action]++
		if next.Status == "" { // hang: this attempt never finishes
			return r, nil
		}
		next.Key, next.ID = r.Key, r.ID
		return next, nil
	}
	return r, nil
}

func TestWaitingAttemptSurvivesRestartAndKeepsWorker(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	s := openTest(t, dir)
	defer func() { s.Close() }()
	eng := &scripted{used: map[string]int{}, reports: map[string][]Report{
		"a": {{Status: Waiting}, {Status: Running}, {Status: Waiting}, {Status: Failed, Outcome: OutcomeTimedOut, Error: "no progress"}},
	}}
	sched := &Scheduler{Store: s, Engine: eng, Workers: 1, CallTimeout: time.Second}
	if _, _, err := s.Create("m", Definition{Actions: []ActionSpec{
		{ID: "a", Kind: "gnosh", Prompt: "first"}, {ID: "b", Kind: "gnosh", Prompt: "second"},
	}}); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{Running, Waiting, Running, Waiting, Failed} {
		if err := sched.step(t.Context()); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			s.Close()
			s = openTest(t, dir)
			sched.Store = s
		}
		m, err := s.Get("m")
		if err != nil || m.Actions[0].Status != want || m.Actions[1].Status != Pending {
			t.Fatalf("step %d: %+v, err %v", i, m, err)
		}
		attempts, _ := s.Attempts(AttemptFilter{})
		if len(attempts) != 1 || attempts[0].N != 1 || attempts[0].Session != m.Actions[0].SessionID {
			t.Fatalf("step %d: %+v", i, attempts)
		}
		a := attempts[0]
		if want == Failed {
			if a.EndedAt == nil || a.Outcome != OutcomeTimedOut || a.Error != "no progress" {
				t.Fatalf("missing timeout receipt: %+v", a)
			}
		} else if a.EndedAt != nil || a.Outcome != want || !s.Busy() {
			t.Fatalf("open attempt: %+v", a)
		}
	}
}

func TestRetryTimeoutAttemptsAndStack(t *testing.T) {
	s := openTest(t, filepath.Join(t.TempDir(), "state"))
	defer s.Close()
	clock := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	d := Definition{Actions: []ActionSpec{
		{ID: "root", Kind: "gnosh", Prompt: "r", Retry: &RetryPolicy{MaxAttempts: 3, BackoffSeconds: 10}},
		{ID: "root/child", Kind: "gnosh", Prompt: "c", DependsOn: []string{"root"}, Retry: &RetryPolicy{MaxAttempts: 2, TimeoutSeconds: 5}},
	}}
	if _, _, err := s.Create("m", d); err != nil {
		t.Fatal(err)
	}
	two := 2
	eng := &scripted{used: map[string]int{}, reports: map[string][]Report{
		"root": {
			{Status: Failed, Error: "exit status 2", ExitCode: &two, Output: &Output{Stderr: "boom\n", Stdout: strings.Repeat("x", outputStreamLimit+10), ToolCalls: []ToolCall{{Name: "shell", Input: "make", Error: "exit 2", DurationMS: 40}}}},
			{Status: Succeeded, Text: "built", Output: &Output{Stdout: "ok\n"}},
		},
		// Attempt 1 times out before any inspect; attempt 2 succeeds.
		"root/child": {{Status: Succeeded, Text: "child done"}},
	}}
	sched := &Scheduler{Store: s, Engine: eng, Workers: 2, CallTimeout: time.Second, Insight: &Insight{Log: logring.New(50)}}
	step := func() {
		t.Helper()
		if err := sched.step(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	action := func(id string) Action {
		m, _ := s.Get("m")
		for _, a := range m.Actions {
			if a.ID == id {
				return a
			}
		}
		t.Fatalf("no %s", id)
		return Action{}
	}

	step() // launch root attempt 1, running
	if a := action("root"); a.Status != Running || a.Attempt != 1 || a.Worker != "w1" {
		t.Fatalf("attempt 1: %+v", a)
	}
	step() // it fails: back to pending with a 10 s backoff
	a := action("root")
	if a.Status != Pending || a.Outcome != OutcomeFailed || a.NextAt == nil || !a.NextAt.Equal(clock.Add(10*time.Second)) {
		t.Fatalf("after failure: %+v", a)
	}
	ex, err := s.Exec("m", "root")
	if err != nil || ex.AttemptsLeft != 2 || ex.NextAt == nil || ex.Policy.BackoffFactor != 2 || len(ex.Dependents) != 1 {
		t.Fatalf("exec while backing off: %+v %v", ex, err)
	}
	if d := s.Doctor(&Insight{Workers: 2}); !strings.Contains(detail(d, "retries"), "waiting out a backoff") || detail(d, "idle") == "" {
		t.Fatalf("doctor during backoff: %+v", d.Checks)
	}
	step() // still backing off
	if action("root").Status != Pending {
		t.Fatal("launched during its backoff")
	}
	clock = clock.Add(11 * time.Second)
	step() // attempt 2
	step() // succeeds
	if a := action("root"); a.Status != Succeeded || a.Attempt != 2 || a.Outcome != OutcomeSucceeded || a.Output.Stdout != "ok\n" || a.Output.Text != "built" {
		t.Fatalf("attempt 2: %+v", a)
	}
	step() // child attempt 1 runs, then hangs
	clock = clock.Add(6 * time.Second)
	step() // timed out: retried at once (no backoff)
	if a := action("root/child"); a.Status != Pending || a.Outcome != OutcomeTimedOut || a.Attempt != 1 {
		t.Fatalf("timeout: %+v", a)
	}
	step() // child attempt 2
	if a := action("root/child"); a.Status != Running || a.Attempt != 2 {
		t.Fatalf("child attempt 2: %+v", a)
	}
	runningRev := uint64(len(s.journal))
	step() // succeeds

	all, head := s.Attempts(AttemptFilter{Mission: "m"})
	if head == 0 || len(all) != 4 {
		t.Fatalf("attempts: %d %+v", len(all), all)
	}
	first := all[0]
	if first.Action != "root" || first.N != 1 || first.Outcome != OutcomeFailed || !first.Retried || first.NextAt == nil || first.ExitCode == nil || *first.ExitCode != 2 ||
		first.Output == nil || !first.Output.Truncated || len(first.Output.Stdout) != outputStreamLimit || first.Output.ToolCalls[0].Name != "shell" || first.Worker != "w1" || first.Session == "" {
		t.Fatalf("first attempt: %+v", first)
	}
	if all[1].Outcome != OutcomeSucceeded || all[1].N != 2 || all[1].Duration != 0 || all[2].Outcome != OutcomeTimedOut || all[2].Duration != 6 || all[3].Outcome != OutcomeSucceeded {
		t.Fatalf("attempt outcomes: %+v", all[1:])
	}
	if got, _ := s.Attempts(AttemptFilter{Worker: "w1", Limit: 1}); len(got) != 1 || got[0].Action != "root/child" {
		t.Fatalf("filtered: %+v", got)
	}

	// The stack of the child's second session: pushed at its start, three
	// frames deep, popped when it succeeded.
	session := all[3].Session
	st, err := s.MemStack("m", session, runningRev)
	if err != nil || len(st.Frames) != 3 || st.Frames[0].ID != "m" || st.Frames[1].ID != "root" || st.Frames[2].ID != "root/child" || !st.Frames[2].Held || st.Frames[2].Depth != 2 {
		t.Fatalf("stack at %d: %+v %v", runningRev, st, err)
	}
	if len(st.Events) != 6 || st.Events[0].Op != "push" || st.Events[5].Op != "pop" || st.Events[5].Outcome != OutcomeSucceeded || len(st.Sessions) != 4 {
		t.Fatalf("stack events: %+v sessions %+v", st.Events, st.Sessions)
	}
	if st, _ := s.MemStack("m", session, 0); len(st.Frames) != 0 || st.Rev != st.Head {
		t.Fatalf("stack at head: %+v", st.Frames)
	}

	// Routes.
	h := API(s, func() {}, &Insight{Log: logring.New(4), Workers: 2})
	for path, want := range map[string]int{
		"/v1/attempts?mission=m&limit=2":     200,
		"/v1/attempts?limit=x":               400,
		"/v1/exec/m/root/child":              200,
		"/v1/exec/m/nope":                    404,
		"/v1/mem/m/stack?session=" + session: 200,
		"/v1/mem/m/stack?rev=x":              400,
		"/v1/mem/nope/stack":                 404,
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != want {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/v1/exec/m/root/child", nil))
	var got Exec
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got.Attempts) != 2 || got.Policy.TimeoutSeconds != 5 || got.Action.Attempt != 2 {
		t.Fatalf("exec route: %+v %v", got, err)
	}
	if rec := httptest.NewRecorder(); true {
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/attempts", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("attempts accepts POST: %d", rec.Code)
		}
	}

	// A restart replays the same attempts from the journal.
	s.Close()
	again := openTest(t, s.dir)
	defer again.Close()
	if replayed, _ := again.Attempts(AttemptFilter{}); len(replayed) != 4 || replayed[0].Output.Stderr != "boom\n" {
		t.Fatalf("after restart: %+v", replayed)
	}
}

func TestRetryPolicyValidation(t *testing.T) {
	for _, p := range []RetryPolicy{{MaxAttempts: -1}, {MaxAttempts: 21}, {BackoffSeconds: 4000}, {TimeoutSeconds: -1}, {BackoffFactor: 11}} {
		d := Definition{Actions: []ActionSpec{{ID: "a", Kind: "gnosh", Prompt: "p", Retry: &p}}}
		if err := d.validate(); err == nil {
			t.Errorf("accepted %+v", p)
		}
	}
	p := (&RetryPolicy{MaxAttempts: 4, BackoffSeconds: 2, BackoffFactor: 3}).Effective()
	if p.Delay(1) != 2*time.Second || p.Delay(3) != 18*time.Second || (*RetryPolicy)(nil).Effective().MaxAttempts != 1 {
		t.Fatalf("delays: %v %v", p.Delay(1), p.Delay(3))
	}
	if bounded(nil, "") != nil || bounded(nil, "t").Text != "t" {
		t.Fatal("bounded")
	}
}

func detail(d Doctor, id string) string {
	for _, c := range d.Checks {
		if c.ID == id {
			return c.Detail
		}
	}
	return ""
}
