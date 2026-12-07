package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnosh-ai/gnosh/swarm/console"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

func gatherT(t *testing.T, s *swarm.Store) brief {
	t.Helper()
	b, err := gather(t.Context(), storeBackend{s})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// serveHub serves one project's store on a daemon-like unix socket: the
// /v1/projects/<id> lookup and the /v1/p/<id>/ prefix.
func serveHub(t *testing.T, s *swarm.Store, project, sock string) {
	t.Helper()
	api := swarm.API(s, func() {}, nil)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	prefix := "/v1/p/" + project + "/"
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/projects/"+project {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"id":"` + project + `"}`))
			return
		}
		rest, ok := strings.CutPrefix(r.URL.Path, prefix)
		if !ok {
			http.NotFound(w, r)
			return
		}
		r.URL.Path, r.URL.RawPath = "/v1/"+rest, ""
		api.ServeHTTP(w, r)
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
}

// The loop runs while the hub holds the store: one round through the
// daemon socket, one through the console as a trusted admin identity.
// Every event lands in the hub's store and a viewer is refused.
func TestHubModeWritesThroughTheAPIWithoutTheLock(t *testing.T) {
	h := newHarness(t,
		`{"missions":[{"id":"greet","title":"Greet louder","cause":"charter","why":"hi is too short","file":"swarm/hello/hello.go","goal":"say hello"}]}`,
		`{"missions":[{"id":"again","title":"Greet louder","cause":"charter","why":"dup","file":"swarm/hello/hello.go","goal":"x"},{"id":"broken","title":"Rename nothing","cause":"prompt-2","why":"bad edit","file":"swarm/hello/hello.go","goal":"break"}]}`)
	dir, err := os.MkdirTemp("", "slh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	store, err := swarm.Open(filepath.Join(dir, "s"), "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	sock := filepath.Join(dir, "d.sock")
	serveHub(t, store, "dogfood", sock)

	cfg := h.cfg
	cfg.Data, cfg.Hub = "", "unix:"+sock
	if err := run(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if ev := store.Evolution(); ev.Counters.Rounds != 1 || ev.Counters.Accepted != 1 || ev.Directives.Charter == nil {
		t.Fatalf("after the socket round: %+v", ev.Counters)
	}

	ch, err := console.Handler(console.Config{LoopbackOnly: true, DaemonSocket: sock, IdentityHeader: "X-Test-Identity", Admins: "loop"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(ch)
	t.Cleanup(srv.Close)
	cfg.Hub, cfg.HubHeader, cfg.Prompt = srv.URL, "X-Test-Identity: nobody", "Rename things."
	if err := run(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("a viewer could write: %v", err)
	}
	cfg.HubHeader = "X-Test-Identity: loop"
	if err := run(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	ev := store.Evolution()
	if ev.Counters.Rounds != 2 || ev.Counters.Proposed != 2 || ev.Counters.Rejected != 1 || len(ev.Directives.Prompts) != 1 || ev.Directives.Prompts[0].Author != "loop" {
		t.Fatalf("after the console round: %+v %+v", ev.Counters, ev.Directives)
	}
	if p := h.llm.proposer[1]; !strings.Contains(p, "## New owner prompt: act on it in this round\n[prompt-") || !strings.Contains(p, "Rename things.") || !strings.Contains(p, "Greet louder") {
		t.Fatalf("the second proposer prompt lacks the prompt or the integrated mission:\n%s", p)
	}
}
