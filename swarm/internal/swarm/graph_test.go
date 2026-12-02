package swarm

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
	"github.com/gnosh-ai/gnosh/swarm/internal/logring"
)

func openTemp(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "p"), "test-engine")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

type countingEngine struct{ calls atomic.Int32 }

func (e *countingEngine) Call(_ context.Context, _ string, j Job) (Report, error) {
	e.calls.Add(1)
	return Report{Key: j.Key, ID: "s-" + j.Key, Status: Succeeded, Text: "ok"}, nil
}

// Notes and goals are never handed to an engine: the scheduler only reads
// mission actions.
func TestNotesNeverScheduled(t *testing.T) {
	s := openTemp(t)
	if _, _, err := s.PutNode("dns", NodeSpec{Kind: KindNote, Title: "Configure DNS"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.PutNode("launch", NodeSpec{Kind: KindGoal, Title: "Launch"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Edge("launch", "dns", false, nil); err != nil {
		t.Fatal(err)
	}
	eng := &countingEngine{}
	sched := &Scheduler{Store: s, Engine: eng, Workers: 4, CallTimeout: time.Second, Insight: &Insight{Log: logring.New(10)}}
	for range 3 {
		if err := sched.step(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if eng.calls.Load() != 0 {
		t.Fatalf("the engine was called %d times for notes", eng.calls.Load())
	}
	if missions, _ := s.List(); len(missions) != 0 {
		t.Fatalf("notes became missions: %+v", missions)
	}
	n, _ := s.Graph(0).Node("dns")
	if n.State != NodeTodo {
		t.Fatalf("note state %s", n.State)
	}
	// A mission beside them runs, and only it.
	if _, _, err := s.Create("m", Definition{Actions: []ActionSpec{{ID: "a", Kind: "gnosh", Prompt: "do"}}}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := sched.step(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if eng.calls.Load() == 0 {
		t.Fatal("the mission did not run")
	}
}

func TestGoalStateDerivation(t *testing.T) {
	for _, c := range []struct {
		deps []string
		want string
	}{
		{nil, NodeTodo},
		{[]string{NodeTodo, NodeTodo}, NodeTodo},
		{[]string{NodeDone, NodeTodo}, NodeActive},
		{[]string{NodeActive}, NodeActive},
		{[]string{NodeDone, NodeFailed}, NodeFailed},
		{[]string{NodeDone, NodeDone}, NodeDone},
	} {
		if got := GoalState(c.deps); got != c.want {
			t.Fatalf("GoalState(%v) = %s, want %s", c.deps, got, c.want)
		}
	}
	s := openTemp(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	put := func(id, kind, title string) {
		_, _, err := s.PutNode(id, NodeSpec{Kind: kind, Title: title})
		must(err)
	}
	put("dns", KindNote, "Configure DNS")
	put("ux", KindGoal, "UX is good")
	put("target", KindGoal, "Ship")
	_, err := s.Edge("target", "ux", false, nil)
	must(err)
	_, err = s.Edge("ux", "dns", false, nil)
	must(err)
	_, _, err = s.Create("build", Definition{Actions: []ActionSpec{{ID: "brief", Kind: "input"}}})
	must(err)
	_, err = s.Edge("ux", "build", false, nil)
	must(err)
	if _, err := s.Edge("dns", "target", false, nil); err == nil {
		t.Fatal("a cycle was accepted")
	}
	state := func(id string) string { n, _ := s.Graph(0).Node(id); return n.State }
	if state("ux") != NodeTodo || state("target") != NodeTodo {
		t.Fatalf("before: ux %s target %s", state("ux"), state("target"))
	}
	_, err = s.SetNodeState("dns", NodeDone, nil)
	must(err)
	if state("ux") != NodeActive || state("target") != NodeActive {
		t.Fatalf("one done: ux %s target %s", state("ux"), state("target"))
	}
	_, err = s.Input("build", "brief", "done")
	must(err)
	if state("build") != NodeDone || state("ux") != NodeDone || state("target") != NodeDone {
		t.Fatalf("all done: build %s ux %s target %s", state("build"), state("ux"), state("target"))
	}
	if _, err := s.SetNodeState("ux", NodeDone, nil); err == nil {
		t.Fatal("a goal's state was set by hand")
	}
	if _, err := s.Score("dns", 1, "", "", nil); err == nil {
		t.Fatal("a note was scored")
	}
}

// The graph replays at any event index: each step adds exactly what its
// event added.
func TestGraphReplayAtIndex(t *testing.T) {
	s := openTemp(t)
	steps := []func() error{
		func() error {
			_, _, err := s.PutNode("a", NodeSpec{Kind: KindNote, Title: "A", State: NodeDone})
			return err
		},
		func() error { _, _, err := s.PutNode("b", NodeSpec{Kind: KindGoal, Title: "B"}); return err },
		func() error { _, err := s.Edge("b", "a", false, nil); return err },
		func() error { _, err := s.Score("b", 0.5, "ratio", "v1", nil); return err },
		func() error { _, err := s.Score("b", 0.7, "ratio", "v2", nil); return err },
	}
	for _, f := range steps {
		if err := f(); err != nil {
			t.Fatal(err)
		}
	}
	g := s.Graph(0)
	if len(g.Nodes) != 2 || len(g.Edges) != 1 || g.Head != 5 {
		t.Fatalf("head graph: %+v", g)
	}
	at := func(rev uint64) Graph { return s.Graph(rev) }
	if n := at(1); len(n.Nodes) != 1 || len(n.Edges) != 0 {
		t.Fatalf("rev 1: %+v", n)
	}
	if n := at(2); len(n.Nodes) != 2 || n.Nodes[1].State != NodeTodo {
		t.Fatalf("rev 2: %+v", n)
	}
	// The edge makes b depend on a done note: b is done from rev 3 on.
	if n, _ := at(3).Node("b"); n.State != NodeDone || len(n.Scores) != 0 {
		t.Fatalf("rev 3: %+v", n)
	}
	if n, _ := at(4).Node("b"); len(n.Scores) != 1 || n.Scores[0].Version != "v1" {
		t.Fatalf("rev 4: %+v", n)
	}
	b, _ := g.Node("b")
	if len(b.Scores) != 2 || b.Scores[1].Value != 0.7 || b.Scores[1].Version != "v2" || b.States[len(b.States)-1].Rev != 3 {
		t.Fatalf("scores: %+v", b)
	}
	// Events: two node additions, the edge, the derived state change, two scores.
	kinds := []string{}
	for _, e := range g.Events {
		kinds = append(kinds, e.Kind)
	}
	if strings.Join(kinds, " ") != "node.added node.added edge.added node.state goal.score goal.score" {
		t.Fatalf("events: %v", kinds)
	}
}

// -at records past events at their real time; the journal stays ordered
// by revision, and every entry carries the build stamp.
func TestExplicitEventTime(t *testing.T) {
	s := openTemp(t)
	api := API(s, func() {}, nil)
	past := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	body := `{"kind":"note","title":"Bootstrap","state":"done","author":"someone","at":"` + past.Format(time.RFC3339) + `"}`
	req := httptest.NewRequest("PUT", "/v1/nodes/boot", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("PUT: %d %s", w.Code, w.Body)
	}
	req = httptest.NewRequest("POST", "/v1/goals/boot/scores", strings.NewReader(`{"value":1}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	api.ServeHTTP(w, req)
	if w.Code != 409 {
		t.Fatalf("scoring a note: %d", w.Code)
	}
	entries, _ := s.Journal(0, "", 0)
	if len(entries) != 1 || !entries[0].At.Equal(past) || entries[0].Build != Build() || entries[0].Engine != "test-engine" {
		t.Fatalf("entry: %+v", entries)
	}
	n, _ := s.Graph(0).Node("boot")
	if n.DoneAt == nil || !n.DoneAt.Equal(past) || !n.AddedAt.Equal(past) {
		t.Fatalf("node: %+v", n)
	}
	if _, _, err := s.PutNode("later", NodeSpec{Kind: KindNote, Title: "Later"}); err != nil {
		t.Fatal(err)
	}
	if entries, _ = s.Journal(0, "", 0); entries[1].Rev != 2 || !entries[1].At.After(past) {
		t.Fatalf("now entry: %+v", entries[1])
	}
	future := time.Now().Add(48 * time.Hour)
	if _, _, err := s.PutNode("x", NodeSpec{Kind: KindNote, Title: "X", At: &future}); err == nil {
		t.Fatal("a future time was accepted")
	}
	// The store reopens with the backdated entry and the same graph.
	dir := s.Dir()
	s.Close()
	s2, err := Open(dir, "test-engine")
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if n2, _ := s2.Graph(0).Node("boot"); !n2.DoneAt.Equal(past) {
		t.Fatalf("after reopen: %+v", n2)
	}
}

// A store written before schema files (v1) migrates forward: the journal
// is backed up, attempt.json outputs land in the store fields, nothing is
// dropped; a store newer than this build is refused.
func TestSchemaMigrationAndRefusal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "legacy")
	writeLegacyStore(t, dir)
	before, _ := os.ReadFile(filepath.Join(dir, journalName))
	s, err := Open(dir, "sim-v1")
	if err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := ReadSchema(dir); !ok || v != SchemaVersion {
		t.Fatalf("schema %d %v", v, ok)
	}
	bak, err := os.ReadFile(filepath.Join(dir, "journal.v1.bak"))
	if err != nil || !bytes.Equal(bak, before) {
		t.Fatalf("backup: %v", err)
	}
	att, _ := s.Attempts(AttemptFilter{})
	if len(att) != 1 || att[0].Output == nil || len(att[0].Output.ToolCalls) != 2 || att[0].Output.Text != "all done" || att[0].ExitCode == nil {
		t.Fatalf("attempt after migration: %+v", att)
	}
	m, _ := s.Get("m")
	if m.Actions[0].Output == nil || m.Actions[0].Outcome != OutcomeSucceeded || m.Actions[0].Proof.Text != "done" {
		t.Fatalf("snapshot after migration: %+v", m.Actions[0])
	}
	if len(s.problems) != 0 {
		t.Fatalf("doctor problems: %v", s.problems)
	}
	if att, _ := s.Attempts(AttemptFilter{Build: Unstamped}); len(att) != 1 {
		t.Fatal("the unstamped filter misses old attempts")
	}
	s.Close()
	// A second open is a no-op.
	if s, err = Open(dir, "sim-v1"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if err := WriteSchema(dir, SchemaVersion+1); err != nil {
		t.Fatal(err)
	}
	journal, _ := os.ReadFile(filepath.Join(dir, journalName))
	if _, err := Open(dir, "sim-v1"); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("a newer store opened: %v", err)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, journalName)); !bytes.Equal(after, journal) {
		t.Fatal("the refused store was rewritten")
	}
}

// The migrations list starts at v1 and is contiguous up to SchemaVersion.
func TestMigrationsAreContiguous(t *testing.T) {
	for i, m := range Migrations {
		if m.From != i+1 || m.Run == nil || m.Name == "" {
			t.Fatalf("migration %d: %+v", i, m)
		}
	}
	if len(Migrations) != SchemaVersion-1 {
		t.Fatalf("%d migrations for schema v%d", len(Migrations), SchemaVersion)
	}
}

// A store written before projects moves into projects/demo, untouched.
func TestLegacyStoreBecomesDemoProject(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	writeLegacyStore(t, root)
	migrated, err := MigrateLegacy(root)
	if err != nil || !migrated {
		t.Fatalf("migrate: %v %v", migrated, err)
	}
	if exists(filepath.Join(root, "settings.json")) || exists(filepath.Join(root, "missions")) {
		t.Fatal("legacy files left at the root")
	}
	p, err := ReadProject(root, DefaultProject)
	if err != nil || p.Title != LegacyTitle {
		t.Fatalf("project: %+v %v", p, err)
	}
	dir := ProjectDir(root, DefaultProject)
	s, err := Open(dir, "sim-v1")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if m, err := s.Get("m"); err != nil || m.Actions[0].Status != Succeeded {
		t.Fatalf("mission lost: %+v %v", m, err)
	}
	if !exists(filepath.Join(dir, "control", "m", "k1", "attempt.json")) || !exists(filepath.Join(dir, "projects", "m")) {
		t.Fatal("run directories lost")
	}
	if again, err := MigrateLegacy(root); err != nil || again {
		t.Fatalf("second migration: %v %v", again, err)
	}
	list, _ := ListProjects(root)
	if len(list) != 1 || list[0].ID != DefaultProject {
		t.Fatalf("projects: %+v", list)
	}
}

func writeLegacyStore(t *testing.T, dir string) {
	t.Helper()
	for _, sub := range []string{"missions", "control/m/k1", "projects/m"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name string, v any) {
		b, _ := json.Marshal(v)
		if err := os.WriteFile(filepath.Join(dir, name), append(b, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("settings.json", settings{Version: 1, Engine: "sim-v1"})
	m := Mission{ID: "m", Revision: 4, Status: Succeeded, Actions: []Action{{ActionSpec: ActionSpec{ID: "a", Kind: "gnosh", Prompt: "do it"}, Status: Succeeded, RunKey: "k1", SessionID: "s1", Started: 2, Ended: 4, Proof: proof("done")}}}
	write("missions/m.json", m)
	at := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	var buf bytes.Buffer
	for i, e := range []JournalEntry{
		{Kind: JournalCreated, Mission: "m", MissionRev: 1, To: Pending, Actions: []string{"a"}},
		{Kind: JournalStatus, Mission: "m", MissionRev: 2, Action: "a", From: Pending, To: Starting, RunKey: "k1"},
		{Kind: JournalStatus, Mission: "m", MissionRev: 3, Action: "a", From: Starting, To: Running, RunKey: "k1", Session: "s1"},
		{Kind: JournalStatus, Mission: "m", MissionRev: 4, Action: "a", From: Running, To: Succeeded, RunKey: "k1", Session: "s1", Result: "done"},
	} {
		e.Rev, e.At = uint64(i+1), at.Add(time.Duration(i)*time.Minute)
		b, _ := json.Marshal(e)
		buf.Write(append(b, '\n'))
	}
	if err := os.WriteFile(filepath.Join(dir, journalName), buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	write("control/m/k1/attempt.json", map[string]any{"outcome": "succeeded", "exit_code": 0, "attempts": []map[string]any{
		{"n": 1, "outcome": "succeeded", "exit_code": 0, "output": "all done", "tools": []map[string]any{
			{"tool": "read", "input": "a.md", "output": "40 lines", "duration_ms": 10, "ok": true},
			{"tool": "bash", "input": "go test", "output": "ok", "duration_ms": 20, "ok": true}}}}})
}

func TestPlannerFollowsCurrentGraphDependencies(t *testing.T) {
	r := newPilotRig(t, 1, nil)
	if _, _, err := r.PutNode("brief", NodeSpec{Kind: KindNote, Title: "Review brief"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.PutNode("ready", NodeSpec{Kind: KindGoal, Title: "Ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Edge("ready", "brief", false, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.PutNode("ship", NodeSpec{Kind: KindGoal, Title: "Ship", Body: "Release notes"}); err != nil {
		t.Fatal(err)
	}
	goal := autopilot.Goal{ID: "ship", Title: "Ship", DependsOn: []string{"ready"}, Requires: []autopilot.Requirement{{Mission: "build", Objective: "Build"}, {Mission: "verify", Objective: "Verify"}}}
	if _, err := r.submitGoal(goal); err != nil {
		t.Fatal(err)
	}
	r.tick(t)
	if missions, _ := r.List(); len(missions) != 0 {
		t.Fatal("planner bypassed note prerequisite", missions)
	}
	if _, err := r.SetNodeState("brief", NodeDone, nil); err != nil {
		t.Fatal(err)
	}
	// Queue a planning mission, then change the graph before its worker claim.
	if err := r.replan(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SetNodeState("brief", NodeTodo, nil); err != nil {
		t.Fatal(err)
	}
	r.tick(t)
	if runs, _ := r.Attempts(AttemptFilter{}); len(runs) != 0 {
		t.Fatal("queued plan bypassed reopened note", runs)
	}
	if _, err := r.SetNodeState("brief", NodeDone, nil); err != nil {
		t.Fatal(err)
	}
	r.scheduler.Engine = immediateEngine{}
	for range 5 {
		r.tick(t)
	}
	graph := r.Graph(0)
	n, ok := graph.Node("ship")
	if !ok || n.State != NodeDone || n.Body != "Release notes" || len(n.Requires) != 2 {
		t.Fatal(n)
	}
}

func TestVersionToolCallCoverage(t *testing.T) {
	s := openTemp(t)
	for _, tc := range []struct {
		build  string
		output *Output
	}{
		{"missing", &Output{Text: "Completed edits"}},
		{"zero", bounded(&Output{ToolCalls: []ToolCall{}}, "")},
		{"mixed", nil},
		{"mixed", &Output{ToolCalls: []ToolCall{{Name: "edit"}}}}, // old journal
		{"mixed", bounded(&Output{ToolCalls: make([]ToolCall, outputCallLimit+1)}, "")},
	} {
		start := JournalEntry{Mission: "work", Action: "check", Kind: JournalStatus, To: Starting, Build: tc.build}
		end := start
		end.To, end.Output = Succeeded, tc.output
		s.journal = append(s.journal, start, end)
	}
	stats := s.Versions()
	if len(stats) != 3 {
		t.Fatalf("got %d versions", len(stats))
	}
	for i, want := range [][3]int{{1, 0, 0}, {1, 1, 0}, {3, 2, outputCallLimit + 2}} {
		v := stats[i]
		if got := [3]int{v.Attempts, v.ToolCallAttempts, v.ToolCalls}; got != want {
			t.Errorf("%s: got %v, want %v", v.Build, got, want)
		}
	}
}
