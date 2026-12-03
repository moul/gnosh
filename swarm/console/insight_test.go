package console

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnosh-ai/gnosh/swarm/internal/logring"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

func route(t *testing.T, h http.Handler, path string) (int, map[string]json.RawMessage) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	var body map[string]json.RawMessage
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec.Code, body
}

func TestPublicNoteText(t *testing.T) {
	authority := net.JoinHostPort(net.IPv6loopback.String(), "8080")
	link := "https://" + authority + "/report?item=2#result"
	host := strings.Join([]string{"service", "example", "invalid"}, ".")
	for _, tc := range []struct{ name, input, want string }{
		{"plain", "Plan #12 for the next run.", "Plan #12 for the next run."},
		{"url", "Read " + link + ".", "Read [link]."},
		{"relative scheme", "See //" + authority + "/proof", "See [link]"},
		{"bare address", "See " + net.IPv4(192, 0, 2, 1).String() + ":8080/proof", "See [link]"},
		{"bare host", "See (" + host + "), then " + host + ".", "See ([link]), then [link]."},
		{"bare host with path", "See [report](sub." + host + ":8080/report?q=1#item).", "See [report]([link])."},
		{"markdown", "See [report](" + link + ").", "See [report]([link])."},
		{"url with reference and handle", "See HTTPS://" + authority + "/@review-bot/group/repo#12", "See [link]"},
		{"reference", "(group/sub/repo.v2#123), then group/repo#4", "([ref]), then [ref]"},
		{"ownerless reference", "Follow tool-kit_2#123, then repo#4.", "Follow [ref], then [ref]."},
		{"repository", "(group/tool-kit), group_2/repo.", "([repo]), [repo]."},
		{"paths", "src/main.go docs/sub/page.md ./group/tool /group/tool ../group/tool", "src/main.go docs/sub/page.md ./group/tool /group/tool ../group/tool"},
		{"source in a path", "#/timeline/d-20000101-abc123", "#/timeline/[source]"},
		{"fractions", "1/2 or 10/20", "1/2 or 10/20"},
		{"handles", "Ask @review-bot or @build.bot.", "Ask [author] or [author]."},
		{"mixed", "@review-bot linked group/repo#3\n" + link, "[author] linked [ref]\n[link]"},
		{"dispatch", "See d-20000101-abc123 and dispatch:sample", "See [source] and [source]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := publicNoteText(tc.input); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestInsightRoutesThroughDaemon(t *testing.T) {
	dir, err := os.MkdirTemp("", "swc")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	store, err := swarm.Open(filepath.Join(dir, "s"), "test")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, _, err := store.Create("m1", swarm.Definition{Actions: []swarm.ActionSpec{{ID: "a", Kind: "gnosh", Prompt: "p"}, {ID: "a/b", Kind: "input", DependsOn: []string{"a"}}}}); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	ring := logring.New(8)
	srv := &http.Server{Handler: swarm.API(store, func() {}, &swarm.Insight{Log: ring, Workers: 1})}
	go srv.Serve(ln)
	defer srv.Close()
	for i := 0; i < 20; i++ {
		ring.Logf(logring.Info, "swarmd", "m1", "a", "", "line %d", i)
	}
	h, err := Handler(Config{DaemonSocket: sock})
	if err != nil {
		t.Fatal(err)
	}
	for path, keys := range map[string][]string{
		"/console/v1/history":             {"head", "entries"},
		"/console/v1/history?mission=m1":  {"head", "entries"},
		"/console/v1/history/state?rev=1": {"rev", "missions"},
		"/console/v1/logs?limit=3":        {"last", "capacity", "entries"},
		"/console/v1/doctor":              {"status", "checks"},
		"/console/v1/doctor/history":      {"limit", "runs"},
		"/console/v1/attempts?mission=m1": {"head", "now", "attempts"},
		"/console/v1/exec/m1/a/b":         {"mission", "action", "policy", "attempts", "attempts_left"},
		"/console/v1/mem/m1/stack?rev=1":  {"mission", "rev", "head", "sessions", "frames", "events"},
		"/console/v1/metrics":             {"samples", "latency", "workers"},
		"/console/v1/mem/m1":              {"mission", "todos", "sessions", "facts", "rules"},
	} {
		code, body := route(t, h, path)
		if code != 200 {
			t.Fatalf("%s: %d %v", path, code, body)
		}
		for _, k := range keys {
			if _, ok := body[k]; !ok {
				t.Errorf("%s: no %q", path, k)
			}
		}
	}
	// The log ring bound shows through the console: 8 of 20 lines kept.
	_, body := route(t, h, "/console/v1/logs")
	var entries []logring.Entry
	json.Unmarshal(body["entries"], &entries)
	if len(entries) != 8 || entries[0].Message != "line 12" || string(body["capacity"]) != "8" {
		t.Fatalf("ring: %d entries, capacity %s", len(entries), body["capacity"])
	}
	// The doctor merges the console's checks and the daemon's.
	_, body = route(t, h, "/console/v1/doctor")
	var checks []swarm.Check
	json.Unmarshal(body["checks"], &checks)
	ids := map[string]bool{}
	for _, c := range checks {
		ids[c.ID] = true
	}
	for _, id := range []string{"console", "daemon", "replay", "leases", "skew"} {
		if !ids[id] {
			t.Errorf("doctor lacks %s: %v", id, ids)
		}
	}
	// History replay at revision 1 knows the mission and its pending todos.
	_, body = route(t, h, "/console/v1/history/state?rev=1")
	var missions map[string]swarm.MissionState
	json.Unmarshal(body["missions"], &missions)
	if missions["m1"].Revision != 1 || len(missions["m1"].Actions) != 2 || missions["m1"].Actions["a/b"].Status != swarm.Pending {
		t.Fatalf("replay at 1: %+v", missions)
	}
	if code, _ := route(t, h, "/console/v1/mem/nope"); code != 404 {
		t.Errorf("missing mission: %d", code)
	}
	if code, _ := route(t, h, "/console/v1/exec/m1/nope"); code != 404 {
		t.Errorf("missing todo: %d", code)
	}
	// Every check names its area, and each doctor run lands in the history.
	for _, c := range checks {
		if c.Area == "" {
			t.Errorf("check %s has no area", c.ID)
		}
	}
	_, body = route(t, h, "/console/v1/doctor/history")
	var runs []struct {
		Status string
		Checks map[string]string
	}
	json.Unmarshal(body["runs"], &runs)
	if len(runs) == 0 || runs[len(runs)-1].Checks["console"] != swarm.Green {
		t.Fatalf("doctor history: %+v", runs)
	}
	// The policy of a todo with none is one attempt.
	_, body = route(t, h, "/console/v1/exec/m1/a")
	var policy swarm.RetryPolicy
	json.Unmarshal(body["policy"], &policy)
	if policy.MaxAttempts != 1 || string(body["attempts_left"]) != "1" {
		t.Fatalf("exec policy: %+v left %s", policy, body["attempts_left"])
	}
}

func TestInsightRoutesWithoutDaemon(t *testing.T) {
	h, err := Handler(Config{})
	if err != nil {
		t.Fatal(err)
	}
	if code, body := route(t, h, "/console/v1/metrics"); code != 503 || body["error"] == nil {
		t.Errorf("metrics: %d %v", code, body)
	}
	code, body := route(t, h, "/console/v1/doctor")
	if code != 200 || string(body["status"]) != `"amber"` {
		t.Errorf("doctor: %d %s", code, body["status"])
	}
	if code, body := route(t, h, "/console/v1/logs"); code != 200 || body["entries"] == nil {
		t.Errorf("logs: %d %v", code, body)
	}
	if code, _ := route(t, h, "/console/v1/logs?after=x"); code != 400 {
		t.Errorf("bad cursor: %d", code)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/console/v1/doctor", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", rec.Code)
	}
}

func TestRunProxyRoles(t *testing.T) {
	dir, err := os.MkdirTemp("", "run")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	const ref = "group/repo#17"
	body := map[string]any{
		"project": "sample", "prompt": ref, "retry": true,
		"attempt": map[string]any{"action": "nested/work", "output": map[string]any{"stdout": ref}},
		"trace": map[string]any{"events": []any{map[string]any{"args": "  {\"author\":\"private-field\",\"value\":\"" + ref + "\"}", "diff": ref, "meta": `{"by":"private-field…`}},
			"memory": map[string]any{"text": `{"stack":[{"by":"private-field"}]}`}},
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/p/sample/live" {
			json.NewEncoder(w).Encode(map[string]any{"runs": []any{map[string]any{"run_key": "key", "action": "nested/work", "turns": []any{map[string]string{"kind": "assistant", "text": ref}, map[string]string{"kind": "result", "text": `{"by":"private-field"}`}}}}})
			return
		}
		if r.URL.Path != "/v1/p/sample/runs/key" {
			t.Errorf("wrong scope %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(body)
	})}
	go srv.Serve(ln)
	defer srv.Close()
	h, err := Handler(Config{LoopbackOnly: true, DaemonSocket: sock, IdentityHeader: identityHeader, Admins: "ops"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id    string
		admin bool
	}{{"", false}, {"reader", false}, {"ops", true}} {
		live := roleRequest(h, "GET", "/console/v1/p/sample/live", "", tc.id)
		preview := live.Body.String()
		if live.Code != 200 || !strings.Contains(preview, "nested/work") || strings.Contains(preview, ref) != tc.admin || strings.Contains(preview, "private-field") != tc.admin {
			t.Errorf("role %q live preview %d %s", tc.id, live.Code, preview)
		}
		rec := roleRequest(h, "GET", "/console/v1/p/sample/runs/key", "", tc.id)
		got := rec.Body.String()
		if rec.Code != 200 || !strings.Contains(got, "nested/work") {
			t.Fatalf("route or identity lost: %s", got)
		}
		for _, raw := range []string{ref, "private-field", `"retry"`} {
			if strings.Contains(got, raw) != tc.admin {
				t.Errorf("role %q leak or missing admin data %q", tc.id, raw)
			}
		}
		if !tc.admin && strings.Count(got, "[ref]") != 4 {
			t.Error(got)
		}
	}
}
