package acceptance

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

type modelGate struct {
	seen, release     chan struct{}
	started, released sync.Once
}

func (g *modelGate) open() { g.released.Do(func() { close(g.release) }) }

// The fixture controls when each model call returns. Gnosh and its
// background processes, registry and logs are the real binaries.
func gatedModel(t *testing.T, gates map[string]*modelGate) string {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/small")
		switch path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"object":"list","data":[{"id":"test-model","object":"model"}]}`)
		case "/props":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"default_generation_settings":{"n_ctx":65536}}`)
		case "/v1/chat/completions":
			reply := "Fixture title"
			if r.URL.Path == path {
				var request struct {
					Messages []struct {
						Role    string
						Content json.RawMessage
					}
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					http.Error(w, "bad fixture request", http.StatusBadRequest)
					return
				}
				var g *modelGate
				for _, m := range request.Messages {
					if m.Role != "user" {
						continue
					}
					for id, candidate := range gates {
						if strings.Contains(string(m.Content), "completed branches/"+id) {
							g, reply = candidate, "completed branches/"+id
						}
					}
				}
				if g == nil {
					http.Error(w, "unknown fixture request", http.StatusUnprocessableEntity)
					return
				}
				g.started.Do(func() { close(g.seen) })
				select {
				case <-g.release:
				case <-r.Context().Done():
					return
				}
			}
			send := func(delta map[string]string, finish any) {
				chunk, _ := json.Marshal(map[string]any{
					"id": "fixture", "object": "chat.completion.chunk", "created": 1,
					"model": "test-model", "choices": []any{map[string]any{
						"index": 0, "delta": delta, "finish_reason": finish,
					}},
				})
				fmt.Fprintf(w, "data: %s\n\n", chunk)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			send(map[string]string{"role": "assistant", "content": reply}, nil)
			send(map[string]string{}, "stop")
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	})
	server := httptest.NewServer(h)
	t.Cleanup(func() {
		for _, g := range gates {
			g.open()
		}
		server.Close()
	})
	return server.URL
}

func gnoshLab(t *testing.T, gates map[string]*modelGate) (*lab, string, string) {
	t.Helper()
	if os.Getenv("SWARM_TEST_REAL") != "1" {
		t.Skip("opt in with make demo-real")
	}
	ctl, gnosh := os.Getenv("SWARM_GNOSHCTL"), os.Getenv("GNOSHCTL_BIN")
	for _, p := range []string{ctl, gnosh} {
		if info, err := os.Stat(p); !filepath.IsAbs(p) || err != nil || info.Mode()&0111 == 0 {
			t.Fatalf("expected absolute executable path, got %q", p)
		}
	}
	l := newLab(t, "swarm-gnosh", 2)
	url := gatedModel(t, gates)
	home := filepath.Join(l.root, "home", ".config", "gnosh")
	cfg := fmt.Sprintf(`{"providers":{"local":{"type":"llamacpp","baseUrl":%q},"small":{"type":"llamacpp","baseUrl":%q}},"model":"local/test-model","smallModel":"small/test-model"}`, url, url+"/small")
	must(t, os.MkdirAll(home, 0700))
	must(t, os.WriteFile(filepath.Join(home, "gnosh.json"), []byte(cfg), 0600))
	l.env = append(l.env, "SWARM_GNOSHCTL="+ctl, "GNOSHCTL_BIN="+gnosh, "GNOSHCTL_DIR="+filepath.Join(l.root, "ipc"))

	return l, ctl, gnosh
}

func TestGnoshRestart(t *testing.T) {
	gates := map[string]*modelGate{}
	for _, id := range []string{"left", "right"} {
		gates[id] = &modelGate{seen: make(chan struct{}), release: make(chan struct{})}
	}
	l, ctl, gnosh := gnoshLab(t, gates)
	restartScenario(t, l, func() {
		for _, id := range []string{"left", "right"} {
			select {
			case <-gates[id].seen:
			case <-time.After(15 * time.Second):
				t.Fatalf("Gnosh did not call the gated model for %s", id)
			}
		}
	}, func(a swarm.Action) { gates[a.ID].open() }, func(actions []swarm.Action) {
		project := filepath.Join(l.store(), "projects", "branches")
		out, err := l.command(project, gnosh, "agents", "--json", "--all", "--cwd", project).Output()
		must(t, err)
		var rows []struct{ SessionID, State string }
		must(t, json.Unmarshal(out, &rows))
		if len(rows) != 2 {
			t.Fatalf("expected two Gnosh sessions: %s", out)
		}
		for _, a := range actions {
			out, err := l.command(project, ctl, "find", "swarm-"+a.RunKey).Output()
			must(t, err)
			if strings.TrimSpace(string(out)) != a.SessionID {
				t.Fatalf("gnoshctl found another session for %s", a.ID)
			}
			found := false
			for _, row := range rows {
				if row.SessionID == a.SessionID && row.State == "done" {
					found = true
				}
			}
			if !found {
				t.Fatalf("Gnosh did not record %s as done", a.SessionID)
			}
		}
	})
}

// The real detached session stays blocked in a fixture model until its live
// conversation is visible. The final snapshot is served from the same run URL.
func TestGnoshRunCapture(t *testing.T) {
	g := &modelGate{seen: make(chan struct{}), release: make(chan struct{})}
	l, _, _ := gnoshLab(t, map[string]*modelGate{"capture": g})
	l.start()
	l.mission("PUT", "/v1/missions/work", swarm.Definition{Actions: []swarm.ActionSpec{{ID: "capture", Kind: "gnosh", Prompt: "Reply with completed branches/capture"}}}, 201)
	m := l.until("work", "session started", func(m swarm.Mission) bool { return m.Actions[0].Status == swarm.Running })
	read := func() swarm.RunDetail {
		code, b, err := l.request("GET", "/v1/runs/"+m.Actions[0].RunKey, nil)
		must(t, err)
		if code != 200 {
			t.Fatalf("run returned %d", code)
		}
		var d swarm.RunDetail
		must(t, json.Unmarshal(b, &d))
		return d
	}
	wait(t, "live task prompt", func() (bool, string) {
		if d := read(); d.Trace != nil {
			for _, e := range d.Trace.Events {
				if e.Kind == "prompt" && e.Text == m.Actions[0].Prompt {
					return true, ""
				}
			}
		}
		return false, "awaiting prompt"
	})
	g.open()
	l.until("work", "session ended", func(m swarm.Mission) bool { return m.Status == swarm.Succeeded })
	d := read()
	if d.Trace == nil || d.Trace.Source != "gnosh" || d.Trace.Final == nil || d.Trace.Final.Text != "completed branches/capture" || d.Trace.Memory == nil {
		t.Fatal("missing terminal capture")
	}
	var system, assistant bool
	for _, e := range d.Trace.Events {
		system = system || e.Kind == "system" && e.Text != "" && !e.At.IsZero()
		assistant = assistant || e.Kind == "assistant" && e.Tokens != nil && !e.At.IsZero()
	}
	if !system || !assistant {
		t.Fatal("missing system prompt or assistant usage")
	}
}
