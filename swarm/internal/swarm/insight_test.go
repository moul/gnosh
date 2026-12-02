package swarm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/logring"
)

func openTest(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func advance(t *testing.T, s *Store, mission, action, status, session string) {
	t.Helper()
	if _, err := s.change(mission, action, func(a *Action, m Mission) (bool, error) {
		if status == Starting {
			a.RunKey = newRunKey()
			a.Started = m.Revision
		}
		a.Status, a.SessionID = status, session
		if status == Succeeded {
			a.Proof = proof("done " + action)
			a.Ended = m.Revision
		}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
}

func seeded(t *testing.T) (*Store, string) {
	dir := filepath.Join(t.TempDir(), "state")
	s := openTest(t, dir)
	d := Definition{Actions: []ActionSpec{
		{ID: "plan", Kind: "gnosh", Prompt: "plan"},
		{ID: "plan/a", Kind: "gnosh", Prompt: "a", DependsOn: []string{"plan"}},
		{ID: "plan/b", Kind: "gnosh", Prompt: "b", DependsOn: []string{"plan"}},
	}}
	if _, _, err := s.Create("m1", d); err != nil {
		t.Fatal(err)
	}
	advance(t, s, "m1", "plan", Starting, "")
	advance(t, s, "m1", "plan", Running, "sess-1")
	advance(t, s, "m1", "plan", Succeeded, "sess-1")
	advance(t, s, "m1", "plan/a", Starting, "")
	advance(t, s, "m1", "plan/a", Running, "sess-2")
	return s, dir
}

func TestJournalReplaysAtRevision(t *testing.T) {
	s, dir := seeded(t)
	entries, head := s.Journal(0, "", 0)
	if head != 6 || len(entries) != 6 || entries[0].Kind != JournalCreated {
		t.Fatalf("head %d entries %+v", head, entries)
	}
	at3, rev := s.StateAt(3)
	if rev != 3 || at3["m1"].Actions["plan"].Status != Running || at3["m1"].Actions["plan/a"].Status != Pending {
		t.Fatalf("state at 3: %+v", at3["m1"])
	}
	now, _ := s.StateAt(0)
	if now["m1"].Actions["plan"].Result != "done plan" || now["m1"].Actions["plan/a"].Status != Running {
		t.Fatalf("head state: %+v", now["m1"])
	}
	// Reopen: the journal and the snapshots agree, and the series is rebuilt.
	s.Close()
	again := openTest(t, dir)
	defer again.Close()
	if len(again.problems) != 0 || again.torn {
		t.Fatalf("problems %v torn %v", again.problems, again.torn)
	}
	if m := again.Metrics(2); m.Totals.Done != 1 || m.Totals.Active != 1 || m.Latency.Count != 1 || m.Utilisation != .5 {
		t.Fatalf("metrics %+v", m)
	}
}

func TestJournalTornTailAndImport(t *testing.T) {
	s, dir := seeded(t)
	s.Close()
	f, err := os.OpenFile(filepath.Join(dir, journalName), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"rev":7,"kind":"action.st`)
	f.Close()
	s = openTest(t, dir)
	if !s.torn || len(s.journal) != 6 {
		t.Fatalf("torn %v, %d entries", s.torn, len(s.journal))
	}
	s.Close()
	// A store from before the journal: its missions are imported.
	os.Remove(filepath.Join(dir, journalName))
	s = openTest(t, dir)
	defer s.Close()
	if len(s.problems) != 0 || s.journal[0].Kind != JournalImported {
		t.Fatalf("import: %v %+v", s.problems, s.journal)
	}
}

func checkByID(d Doctor, id string) Check {
	for _, c := range d.Checks {
		if c.ID == id {
			return c
		}
	}
	return Check{}
}

func TestDoctorChecks(t *testing.T) {
	s, dir := seeded(t)
	defer s.Close()
	driver := filepath.Join(t.TempDir(), "driver")
	os.WriteFile(driver, []byte("#!/bin/sh\n"), 0700)
	in := &Insight{Driver: driver, Workers: 2, Poll: time.Second, StuckAfter: time.Minute, Started: time.Now()}
	in.Beat(time.Now())
	d := s.Doctor(in)
	for _, id := range []string{"daemon", "data-dir", "store", "replay", "driver", "leases", "orphans", "lag", "clock"} {
		if c := checkByID(d, id); c.Status != Green {
			t.Errorf("%s: %+v", id, c)
		}
	}
	// One ready todo (plan/b) and one busy worker of two: amber idle.
	if c := checkByID(d, "idle"); c.Status != Amber || c.Fix == "" {
		t.Errorf("idle: %+v", c)
	}
	// Age the lease, add an orphan run directory, open the data dir, stop the beat.
	s.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	os.MkdirAll(filepath.Join(s.Control("m1"), "stray-run"), 0700)
	os.Chmod(dir, 0750)
	defer os.Chmod(dir, 0700)
	in.Beat(time.Now().Add(-time.Hour))
	os.Chmod(driver, 0600)
	d = s.Doctor(in)
	want := map[string]string{"leases": Amber, "orphans": Amber, "data-dir": Red, "lag": Red, "driver": Red}
	for id, status := range want {
		if c := checkByID(d, id); c.Status != status || c.Fix == "" {
			t.Errorf("%s: %+v, want %s with a fix", id, c, status)
		}
	}
	if d.Status != Red {
		t.Errorf("overall %s", d.Status)
	}
}

func TestMemView(t *testing.T) {
	s, _ := seeded(t)
	defer s.Close()
	m, _ := s.Get("m1")
	key := m.Actions[1].RunKey
	os.MkdirAll(filepath.Join(s.Control("m1"), key), 0700)
	notes := SessionNotes{Session: "sess-2", Frame: "plan/a", Thoughts: []MemNote{{Name: "approach", Text: "try x"}}, Facts: []MemNote{{Name: "cmd/test", Text: "go test"}}, Rules: []MemNote{{Name: "fmt", Text: "gofmt"}}}
	b, _ := json.Marshal(notes)
	os.WriteFile(filepath.Join(s.Control("m1"), key, "mem.json"), b, 0600)
	v, err := s.Mem("m1")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Todos) != 1 || !v.Todos[0].Parallel || len(v.Todos[0].Todos) != 2 || v.Done != 1 || v.Open != 2 {
		t.Fatalf("tree %+v", v)
	}
	a := v.Todos[0].Todos[0]
	if a.State != "doing" || a.HeldBy != "sess-2" || len(a.Thoughts) != 1 || len(v.Facts) != 1 || v.Facts[0].By != "sess-2" || len(v.Rules) != 1 {
		t.Fatalf("todo %+v view %+v", a, v)
	}
	if len(v.Sessions) != 2 || v.Sessions[0].ID != "sess-2" || v.Sessions[0].Holds[0] != "plan/a" {
		t.Fatalf("sessions %+v", v.Sessions)
	}
}

func TestDiagnosticRoutes(t *testing.T) {
	s, _ := seeded(t)
	defer s.Close()
	ring := logring.New(10)
	ring.Logf(logring.Warn, "driver", "m1", "plan/a", "sess-2", "slow")
	h := API(s, func() {}, &Insight{Log: ring, Workers: 2})
	for path, keys := range map[string][]string{
		"/v1/journal?after=2&limit=2": {"head", "entries"},
		"/v1/journal/state?rev=3":     {"rev", "head", "missions"},
		"/v1/logs?level=warn":         {"last", "capacity", "entries"},
		"/v1/doctor":                  {"status", "now", "checks"},
		"/v1/metrics":                 {"now", "workers", "samples", "latency", "totals", "utilisation"},
		"/v1/mem/m1":                  {"mission", "todos", "sessions", "facts", "rules"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		var got map[string]json.RawMessage
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
		for _, k := range keys {
			if _, ok := got[k]; !ok {
				t.Errorf("%s: no %q in %s", path, k, rec.Body)
			}
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/v1/journal?after=x", nil))
	if rec.Code != 400 {
		t.Errorf("bad cursor: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/doctor", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST doctor: %d", rec.Code)
	}
}
