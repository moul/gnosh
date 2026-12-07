package console

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// serveProject serves a store's API on a socket, with the /v1/p/<id>
// prefix the daemon strips before a project's routes.
func serveProject(t *testing.T, store *swarm.Store, sock string) func() {
	t.Helper()
	api := swarm.API(store, func() {}, nil)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	prefix := "/v1/p/" + swarm.DefaultProject + "/"
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rest, ok := strings.CutPrefix(r.URL.Path, prefix); ok {
			r.URL.Path, r.URL.RawPath = "/v1/"+rest, ""
		}
		api.ServeHTTP(w, r)
	})}
	go srv.Serve(ln)
	return func() { srv.Close() }
}

func TestDirectivesAndLoopReplay(t *testing.T) {
	dir, err := os.MkdirTemp("", "swl")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	data, sock := filepath.Join(dir, "s"), filepath.Join(dir, "d.sock")
	store, err := swarm.Open(data, "test")
	if err != nil {
		t.Fatal(err)
	}
	stop := serveProject(t, store, sock)
	h, err := Handler(Config{LoopbackOnly: true, DaemonSocket: sock, IdentityHeader: identityHeader, Admins: "ops"})
	if err != nil {
		t.Fatal(err)
	}
	base := "/console/v1/p/" + swarm.DefaultProject
	post := func(path, body string, want int, ids ...string) []byte {
		t.Helper()
		rec := roleRequest(h, "POST", base+path, body, ids...)
		if rec.Code != want {
			t.Fatalf("POST %s %s: %d %s, want %d", path, body, rec.Code, rec.Body, want)
		}
		return rec.Body.Bytes()
	}
	get := func(path string, ids ...string) []byte {
		t.Helper()
		rec := roleRequest(h, "GET", base+path, "", ids...)
		if rec.Code != 200 {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body)
		}
		return rec.Body.Bytes()
	}

	// Directives: admin only, the author is the proxy identity.
	post("/directives", `{"kind":"charter","text":"Make the console explain itself."}`, 403)
	post("/directives", `{"kind":"charter","text":"Make the console explain itself."}`, 403, "eve")
	post("/directives", `{"kind":"prompt","text":"x","author":"mallory"}`, 400, "ops")
	post("/directives", `{"kind":"charter","text":"Make the console explain itself."}`, 201, "ops")
	post("/directives", `{"kind":"prompt","text":"Start with empty states."}`, 201, "ops")
	post("/directives", `{"kind":"prompt","text":"Then the history."}`, 201, "ops")
	post("/directives", `{"kind":"memo","text":"x"}`, 400, "ops")
	var d swarm.Directives
	if json.Unmarshal(get("/directives", "ops"), &d); d.Charter == nil || d.Charter.Author != "ops" || len(d.Prompts) != 2 || d.Prompts[1].Text != "Then the history." {
		t.Fatalf("directives: %+v", d)
	}
	d = swarm.Directives{}
	if json.Unmarshal(get("/directives", "eve"), &d); d.Charter == nil || d.Charter.Author != "" {
		t.Fatalf("a viewer sees the author: %+v", d.Charter)
	}

	// Loop events through the console.
	event := func(body string, want int, ids ...string) {
		t.Helper()
		if len(ids) == 0 {
			ids = []string{"ops"}
		}
		post("/evolution/events", body, want, ids...)
	}
	cause := `"caused_by":{"node":"directive/prompt","event":2},"why":"The prompt asks for it."`
	event(`{"type":"loop.round","round":1,"tokens":100}`, 201)
	event(`{"type":"loop.proposed","round":1,"mission":"m1","title":"Explain the empty Evolution page",`+cause+`}`, 403, "eve")
	event(`{"type":"loop.bogus","round":1}`, 400)
	event(`{"type":"loop.proposed","round":1,"mission":"m1","title":"Explain the empty Evolution page"}`, 400)
	event(`{"type":"loop.proposed","round":1,"mission":"m1","title":"Explain the empty Evolution page","tokens":50,`+cause+`}`, 201)
	event(`{"type":"loop.proposed","round":1,"mission":"m2","title":"  explain the EMPTY evolution page ",`+cause+`}`, 409)
	event(`{"type":"loop.proposed","round":1,"mission":"m2","title":"Explain the history",`+cause+`}`, 201)
	event(`{"type":"loop.run","mission":"m1","tokens":1000,"diffstat":"1 file changed"}`, 201)
	event(`{"type":"loop.run","mission":"nope","tokens":1}`, 404)
	event(`{"type":"loop.gate","mission":"m1","pass":true}`, 201)
	event(`{"type":"loop.review","mission":"m1","tokens":200}`, 201)
	event(`{"type":"loop.integrated","mission":"m1","commit":"abc123","version":"v1"}`, 201)
	event(`{"type":"loop.run","mission":"m1"}`, 409)
	event(`{"type":"loop.gate","mission":"m2","pass":false}`, 201)
	event(`{"type":"loop.rejected","mission":"m2","reason":"the gate failed","tokens":300}`, 201)
	event(`{"type":"loop.screenshots","round":1,"mission":"m1","before":"m1-before.png","after":"m1-after.png"}`, 201)
	event(`{"type":"loop.screenshots","before":"../x.png","after":"m1-after.png"}`, 400)
	// The id was used before, even once the mission is closed.
	event(`{"type":"loop.proposed","round":2,"mission":"m1","title":"Something else",`+cause+`}`, 409)

	// Promote only the tip, admin only.
	post("/evolution/promote", `{"commit":"abc123","version":"v2"}`, 403, "eve")
	post("/evolution/promote", `{"commit":"def456","version":"v2"}`, 409, "ops")
	post("/evolution/promote", `{"commit":"abc123","version":"v2"}`, 200, "ops")

	check := func(ev swarm.Evolution) {
		t.Helper()
		c := ev.Counters
		if !ev.On || c.Rounds != 1 || c.Proposed != 2 || c.Accepted != 1 || c.Rejected != 1 || c.GateRuns != 2 || c.GatePasses != 1 || c.Tokens != 1650 || c.TokensPerAccepted != 1650 {
			t.Fatalf("counters: %+v", c)
		}
		if ev.Tip != "abc123" || ev.Promoted != "v2" || ev.PromotedCommit != "abc123" {
			t.Fatalf("tip %q promoted %q at %q", ev.Tip, ev.Promoted, ev.PromotedCommit)
		}
		m1, ok := ev.Mission("m1")
		if !ok || m1.Stage != "integrated" || m1.Commit != "abc123" || m1.Tokens != 1250 || m1.Diffstat != "1 file changed" || m1.CausedBy == nil || m1.CausedBy.Node != "directive/prompt" || m1.Why == "" {
			t.Fatalf("m1: %+v", m1)
		}
		if m2, _ := ev.Mission("m2"); m2.Stage != "rejected" || m2.Reason != "the gate failed" || m2.Round != 1 {
			t.Fatalf("m2: %+v", m2)
		}
		board := map[string]swarm.VersionScore{}
		for _, s := range ev.Scoreboard {
			board[s.Version] = s
		}
		if board["v1"].Accepted != 1 || board[swarm.Unpromoted].Rejected != 1 || board[swarm.Unpromoted].Tokens != 1650 || board["v1"].Tokens != 0 {
			t.Fatalf("scoreboard: %+v", ev.Scoreboard)
		}
		if len(ev.Screens) != 1 || ev.Screens[0].Before != "m1-before.png" || len(ev.Timeline) != 11 {
			t.Fatalf("screens %+v, timeline %d", ev.Screens, len(ev.Timeline))
		}
		if ev.Directives.Charter == nil || len(ev.Directives.Prompts) != 2 {
			t.Fatalf("directives: %+v", ev.Directives)
		}
		for _, step := range ev.Timeline {
			if step.CausedBy == nil || step.Why == "" {
				t.Fatalf("a step without cause: %+v", step)
			}
		}
	}
	var ev swarm.Evolution
	if err := json.Unmarshal(get("/evolution", "eve"), &ev); err != nil {
		t.Fatal(err)
	}
	check(ev)
	if ev.Directives.Charter.Author != "" {
		t.Fatal("a viewer sees the charter author")
	}

	// The proposals left roadmap notes citing their cause; m1's is done.
	notes := func(g swarm.Graph) {
		t.Helper()
		n1, ok1 := g.Node("loop-m1")
		n2, ok2 := g.Node("loop-m2")
		if !ok1 || !ok2 || n1.Kind != swarm.KindNote || n1.State != swarm.NodeDone || n2.State != swarm.NodeTodo || !strings.Contains(n1.Body, "directive/prompt") || n1.CausedBy == nil {
			t.Fatalf("notes: %+v %+v", n1, n2)
		}
	}
	var g swarm.Graph
	if err := json.Unmarshal(get("/graph", "ops"), &g); err != nil {
		t.Fatal(err)
	}
	notes(g)

	// Screenshots: served as PNG, traversal refused.
	png := []byte("\x89PNG\r\n\x1a\nfake")
	if err := os.MkdirAll(filepath.Join(data, "screens"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "screens", "m1-before.png"), png, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secret.png"), png, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "secret.png"), filepath.Join(data, "screens", "link.png")); err != nil {
		t.Fatal(err)
	}
	rec := roleRequest(h, "GET", base+"/evolution/screens/m1-before.png", "", "eve")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" || rec.Body.String() != string(png) {
		t.Fatalf("screen: %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
	for _, bad := range []string{"..%2Fsecret.png", "secret.txt", "link.png", "missing.png"} {
		if rec := roleRequest(h, "GET", base+"/evolution/screens/"+bad, ""); rec.Code == 200 {
			t.Fatalf("screen %s served", bad)
		}
	}

	// Replay after a restart: the same state, and the same refusals.
	stop()
	store.Close()
	store, err = swarm.Open(data, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	check(store.Evolution())
	notes(store.Graph(0))
	if d := store.Directives(); d.Charter == nil || d.Charter.Text != "Make the console explain itself." || d.Prompts[0].Author != "ops" {
		t.Fatalf("directives after restart: %+v", d)
	}
	_, err = store.AppendLoop(swarm.LoopEventIn{Type: swarm.LoopProposed, Origin: autopilot.Because("signal", 1, "again"), LoopEvent: swarm.LoopEvent{Mission: "m3", Title: "EXPLAIN THE HISTORY"}})
	if err != nil {
		t.Fatalf("a title of a closed mission is free: %v", err)
	}
	_, err = store.AppendLoop(swarm.LoopEventIn{Type: swarm.LoopProposed, Origin: autopilot.Because("signal", 1, "again"), LoopEvent: swarm.LoopEvent{Mission: "m4", Title: "explain the history"}})
	if !errors.Is(err, swarm.ErrConflict) {
		t.Fatalf("an open title repeated: %v", err)
	}
	if _, err := store.Promote("abc123", "v3", ""); err != nil {
		t.Fatalf("promote the tip again: %v", err)
	}
	if _, err := store.Promote("0000", "v3", ""); !errors.Is(err, swarm.ErrConflict) {
		t.Fatalf("promote a non-tip: %v", err)
	}
}
