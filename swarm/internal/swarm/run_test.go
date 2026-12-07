package swarm

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/runlog"
)

func TestRunAPI(t *testing.T) {
	s := openTest(t, filepath.Join(t.TempDir(), "store"))
	defer s.Close()
	for _, m := range []string{"work", "other"} {
		_, _, err := s.Create(m, Definition{Actions: []ActionSpec{{ID: "build", Kind: "gnosh", Prompt: "Build"}, {ID: "review", Kind: "gate", DependsOn: []string{"build"}}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	run := func(m, status string) string {
		advance(t, s, m, "build", Starting, "")
		advance(t, s, m, "build", Running, "session")
		advance(t, s, m, "build", status, "session")
		snap, _ := s.Get(m)
		return snap.Actions[0].RunKey
	}
	first := run("work", Failed)
	middle := run("other", Succeeded)
	api := UnixAPI(s, nil, &Insight{})
	request := func(method, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, httptest.NewRequest(method, "/v1/runs/"+path, nil))
		return rec
	}
	for i, code := range []int{200, 404} {
		if rec := request("POST", first+"/retry"); rec.Code != code {
			t.Fatalf("retry %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	last := run("work", Succeeded)
	trace := runlog.Trace{Source: "gnosh"}
	trace.Add(runlog.Event{Kind: "memory", Text: "historical stack"})
	if err := trace.Save(filepath.Join(s.Control("work"), first)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, key, prev, next, todoPrev, todoNext string
		waiting, hasTrace                         bool
	}{
		{"first", first, "", middle, "", last, false, true},
		{"middle", middle, first, last, "", "", true, false},
		{"last", last, middle, "", first, "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := request("GET", tc.key)
			var d RunDetail
			if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &d) != nil {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			if d.Attempt.RunKey != tc.key || d.Prompt != "Build" || d.Timeline != (RunNeighbors{tc.prev, tc.next}) || d.Todo != (RunNeighbors{tc.todoPrev, tc.todoNext}) || d.Mission != d.Todo || (len(d.Waiting) > 0) != tc.waiting || (d.Trace != nil) != tc.hasTrace {
				t.Fatalf("%+v", d)
			}
			if d.Trace != nil && d.Trace.Memory.Text != "historical stack" {
				t.Fatal(d.Trace)
			}
		})
	}
	if rec := request("GET", "unknown"); rec.Code != 404 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := request("POST", last+"/retry"); rec.Code != 409 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

// A session blocked on a question or an approval reads as waiting (needs
// input) on the run and live endpoints the console draws, never as running.
func TestRunAPIShowsWaitingSession(t *testing.T) {
	s := openTest(t, filepath.Join(t.TempDir(), "store"))
	defer s.Close()
	if _, _, err := s.Create("work", Definition{Actions: []ActionSpec{{ID: "build", Kind: "gnosh", Prompt: "Build"}}}); err != nil {
		t.Fatal(err)
	}
	advance(t, s, "work", "build", Starting, "")
	advance(t, s, "work", "build", Running, "session")
	advance(t, s, "work", "build", Waiting, "session")
	m, _ := s.Get("work")
	key := m.Actions[0].RunKey
	api := UnixAPI(s, nil, &Insight{})
	get := func(path string, v any) {
		t.Helper()
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), v) != nil {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	var d RunDetail
	get("/v1/runs/"+key, &d)
	if d.Attempt.Outcome != Waiting || d.Attempt.EndedAt != nil || d.Attempt.Session != "session" {
		t.Fatalf("run detail: %+v", d.Attempt)
	}
	var window LiveWindow
	get("/v1/live", &window)
	if len(window.Runs) != 1 || window.Runs[0].Outcome != Waiting || window.Runs[0].EndedAt != nil {
		t.Fatalf("live window: %+v", window)
	}
	if m.Status != Running && m.Status != Waiting {
		t.Fatalf("mission with a waiting todo is not active: %q", m.Status)
	}
	advance(t, s, "work", "build", Running, "session")
	get("/v1/runs/"+key, &d)
	if d.Attempt.Outcome != OutcomeRunning {
		t.Fatalf("answered session: %+v", d.Attempt)
	}
}

func TestLiveWindowAPI(t *testing.T) {
	s := openTest(t, filepath.Join(t.TempDir(), "store"))
	defer s.Close()
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	for _, id := range []string{"old", "long", "recent"} {
		_, _, err := s.Create(id, Definition{Actions: []ActionSpec{{ID: "build", Kind: "gnosh", Prompt: "Build"}}})
		if err != nil {
			t.Fatal(err)
		}
		advance(t, s, id, "build", Starting, "")
		advance(t, s, id, "build", Running, "session")
		if id == "old" {
			advance(t, s, id, "build", Succeeded, "session")
		}
		if id == "long" {
			m, _ := s.Get(id)
			var trace runlog.Trace
			for _, e := range []runlog.Event{
				{Kind: "prompt", Text: "Build"},
				{Kind: "call", Name: "build", ID: "outer"},
				{Kind: "call", Name: "read", ID: "nested"},
				{Kind: "result", ID: "nested", Text: "Ready"},
				{Kind: "memory", Text: "internal snapshot"},
			} {
				trace.Add(e)
			}
			if err := trace.Save(filepath.Join(s.Control(id), m.Actions[0].RunKey)); err != nil {
				t.Fatal(err)
			}
			now = now.Add(16 * time.Minute)
		}
		if id == "recent" {
			advance(t, s, id, "build", Failed, "session")
		}
	}
	rec := httptest.NewRecorder()
	UnixAPI(s, nil, &Insight{}).ServeHTTP(rec, httptest.NewRequest("GET", "/v1/live", nil))
	var window LiveWindow
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &window) != nil || len(window.Runs) != 2 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	active, finished := window.Runs[0], window.Runs[1]
	if active.Mission != "long" || active.EndedAt != nil || active.CurrentTool != "build" || len(active.Turns) != 3 || active.Turns[1] != (LiveTurn{"call", "read"}) || finished.Mission != "recent" || finished.Outcome != OutcomeFailed || finished.EndedAt == nil {
		t.Fatal(window)
	}
}
