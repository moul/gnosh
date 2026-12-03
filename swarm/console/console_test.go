package console

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func get(t *testing.T, h http.Handler, host, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Host = host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestSimulatorFeedAndPage(t *testing.T) {
	h, err := Handler(Config{LoopbackOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	page := get(t, h, "127.0.0.1:7341", "/")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "<html") || strings.Contains(page.Body.String(), "SWARM_SCRIPT") {
		t.Fatalf("page: %d %.200s", page.Code, page.Body.String())
	}
	feed := get(t, h, "localhost", "/console/v1/feed")
	var b batch
	if err := json.Unmarshal(feed.Body.Bytes(), &b); err != nil || b.Source != "simulator" || b.Protocol != protocol || len(b.Events) == 0 || !b.Reset {
		t.Fatalf("feed: %v %+v", err, b)
	}
	again := get(t, h, "localhost", "/console/v1/feed?stream="+b.Stream+"&after="+itoa(b.Cursor))
	var next batch
	if err := json.Unmarshal(again.Body.Bytes(), &next); err != nil || next.Reset || len(next.Events) != 0 {
		t.Fatalf("incremental feed: %v %+v", err, next)
	}
	if bad := get(t, h, "localhost", "/console/v1/feed?after=-1"); bad.Code != http.StatusBadRequest {
		t.Fatalf("negative cursor: %d", bad.Code)
	}
}

func TestHostCheckFollowsListener(t *testing.T) {
	loop, err := Handler(Config{LoopbackOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if rec := get(t, loop, "console.example.org", "/"); rec.Code != http.StatusForbidden {
		t.Fatalf("rebinding host accepted on loopback listener: %d", rec.Code)
	}
	open, err := Handler(Config{})
	if err != nil {
		t.Fatal(err)
	}
	if rec := get(t, open, "console.example.org", "/healthz"); rec.Code != http.StatusOK {
		t.Fatalf("public listener rejected its host: %d", rec.Code)
	}
}

func TestConfigErrors(t *testing.T) {
	if _, err := Handler(Config{Roadmap: "r.json"}); err == nil {
		t.Fatal("roadmap without daemon accepted")
	}
	if _, err := Handler(Config{Step: -1}); err == nil {
		t.Fatal("negative step accepted")
	}
}

func TestExportIsSelfContained(t *testing.T) {
	out := filepath.Join(t.TempDir(), "demo.html")
	if err := Export(out); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Contains(s, "/* SWARM_FIXTURE */") || !strings.Contains(s, "data:font/woff2;base64,") || !strings.Contains(s, protocol) {
		t.Fatal("export is missing inlined assets or the fixture")
	}
}

func TestProjectDaemon(t *testing.T) {
	missions := []daemonMission{{ID: "m", Title: "Project brief", Revision: 3, Actions: []daemonAction{
		{ID: "brief", Title: "Gather requirements", Kind: "input", Status: "pending"},
		{ID: "brief/check", Kind: "gnosh", Status: "succeeded", Depends: []string{"brief"}, RunKey: "k", Session: "s", Started: 1, Ended: 2, Proof: &struct{ Text, SHA256 string }{"done", "ab"}},
	}}}
	events := projectDaemon(missions, roadmapMetadata{})
	kinds := map[string]int{}
	for i, e := range events {
		if e.Seq != i+1 {
			t.Fatalf("sequence %d at %d", e.Seq, i)
		}
		kinds[e.Kind]++
		if (e.Kind == "mission" && e.Title != "Project brief") || (e.Kind == "frame" && e.ID == "brief" && e.Title != "Gather requirements") {
			t.Errorf("missing title: %+v", e)
		}
		if e.Kind == "frame" && e.ID == "brief/check" && e.Parent != "brief" {
			t.Fatalf("parent not derived from path: %+v", e)
		}
	}
	for kind, n := range map[string]int{"roadmap": 1, "objective": 1, "mission": 1, "frame": 2, "decision": 1, "run.started": 1, "run.ended": 1, "result": 1} {
		if kinds[kind] != n {
			t.Fatalf("%s: got %d want %d (%v)", kind, kinds[kind], n, kinds)
		}
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestOnlyReadyInputsBecomeHumanCheckpoints(t *testing.T) {
	m := daemonMission{ID: "m", Status: "running", Actions: []daemonAction{
		{ID: "build", Kind: "gnosh", Status: "waiting", RunKey: "run", Worker: "w1", Attempt: 2, Since: "2026-01-02T03:04:05Z"},
		{ID: "build/review", Kind: "input", Status: "pending", Depends: []string{"build"}},
		{ID: "approval", Kind: "input", Status: "pending"},
	}}
	var gates []string
	var run event
	for _, e := range projectDaemon([]daemonMission{m}, roadmapMetadata{}) {
		switch e.Kind {
		case "mission":
			if e.State != "active" {
				t.Fatalf("mission state %q", e.State)
			}
		case "decision":
			gates = append(gates, e.Frame)
		case "run.started":
			run = e
		}
	}
	if len(gates) != 1 || gates[0] != "approval" {
		t.Fatalf("checkpoints %v", gates)
	}
	if run.State != "waiting" || run.Worker != "w1" || run.Attempt != 2 || run.At != m.Actions[0].Since {
		t.Fatalf("incomplete run %+v", run)
	}
}

func TestDemoFeedRepeats(t *testing.T) {
	f, err := loadScenario()
	if err != nil {
		t.Fatal(err)
	}
	cycle := time.Duration(len(f.Events)-f.Initial+2) * time.Second
	stream, events, _ := f.playhead(cycle-time.Second, time.Second)
	if stream != f.Stream || len(events) != len(f.Events) {
		t.Fatal(stream, len(events))
	}
	next, events, _ := f.playhead(cycle, time.Second)
	if stream == next || len(events) != f.Initial {
		t.Fatal(next, len(events))
	}
}
