package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

type sock struct {
	t *testing.T
	h *http.Client
}

func (c sock) do(method, path string, body any) (int, []byte) {
	c.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, "http://swarm"+path, r)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.h.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, data
}

func start(t *testing.T, state string) (sock, func()) {
	t.Helper()
	driver, err := os.Executable() // never called: these projects hold no gnosh action
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ready, done := make(chan string, 1), make(chan error, 1)
	go func() {
		done <- Run(ctx, Config{State: state, Driver: driver, EngineID: "test", Workers: 1, Poll: 20 * time.Millisecond, CallTimeout: time.Second}, func(s string) { ready <- s })
	}()
	var path string
	select {
	case path = <-ready:
	case err := <-done:
		t.Fatal(err)
	}
	c := sock{t, &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}}}
	return c, func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}

// Projects are isolated stories: missions, notes and journals of one are
// invisible to another, and each lives in its own store directory.
func TestProjectIsolation(t *testing.T) {
	state, err := os.MkdirTemp("", "swd")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(state)
	c, stop := start(t, state)
	if code, body := c.do("PUT", "/v1/projects/dogfood", map[string]string{"title": "Dogfood"}); code != 201 {
		t.Fatalf("create: %d %s", code, body)
	}
	if code, _ := c.do("PUT", "/v1/projects/dogfood", map[string]string{"title": "Other"}); code != 409 {
		t.Fatalf("conflicting create: %d", code)
	}
	if code, body := c.do("PUT", "/v1/p/dogfood/nodes/dns", swarm.NodeSpec{Kind: swarm.KindNote, Title: "Configure DNS"}); code != 200 {
		t.Fatalf("note: %d %s", code, body)
	}
	if code, body := c.do("PUT", "/v1/missions/brief", swarm.Definition{Actions: []swarm.ActionSpec{{ID: "in", Kind: "input"}}}); code != 201 {
		t.Fatalf("default mission: %d %s", code, body)
	}
	var notes struct{ Notes []swarm.GraphNode }
	_, body := c.do("GET", "/v1/notes", nil)
	json.Unmarshal(body, &notes)
	if len(notes.Notes) != 0 {
		t.Fatalf("the demo project sees dogfood notes: %s", body)
	}
	_, body = c.do("GET", "/v1/p/dogfood/notes", nil)
	json.Unmarshal(body, &notes)
	if len(notes.Notes) != 1 || notes.Notes[0].ID != "dns" {
		t.Fatalf("dogfood notes: %s", body)
	}
	var missions []swarm.Mission
	_, body = c.do("GET", "/v1/p/dogfood/missions", nil)
	json.Unmarshal(body, &missions)
	if len(missions) != 0 {
		t.Fatalf("dogfood sees demo missions: %s", body)
	}
	_, body = c.do("GET", "/v1/p/demo/missions", nil)
	json.Unmarshal(body, &missions)
	if len(missions) != 1 {
		t.Fatalf("demo missions: %s", body)
	}
	if code, _ := c.do("GET", "/v1/p/nope/missions", nil); code != 404 {
		t.Fatalf("unknown project: %d", code)
	}
	var list []struct {
		ID, Title, Engine string
		Missions          int
	}
	_, body = c.do("GET", "/v1/projects", nil)
	json.Unmarshal(body, &list)
	if len(list) != 2 || list[0].ID != "demo" || list[1].ID != "dogfood" || list[0].Missions != 1 || list[1].Missions != 0 {
		t.Fatalf("projects: %s", body)
	}
	// Driver selection is per project and survives a restart.
	if code, body := c.do("PUT", "/v1/projects/dogfood/driver", map[string]string{"driver": "/bin/sh", "engine_id": "other"}); code != 200 {
		t.Fatalf("set-driver: %d %s", code, body)
	}
	stop()
	for _, p := range []string{"demo", "dogfood"} {
		if _, err := os.Stat(filepath.Join(state, "projects", p, "journal.jsonl")); err != nil {
			t.Fatalf("project %s has no journal of its own: %v", p, err)
		}
	}
	c, stop = start(t, state)
	defer stop()
	_, body = c.do("GET", "/v1/projects/dogfood", nil)
	var info struct {
		Driver, Engine string
	}
	json.Unmarshal(body, &info)
	if info.Driver != "/bin/sh" || info.Engine != "other" {
		t.Fatalf("driver after restart: %s", body)
	}
	_, body = c.do("GET", "/v1/projects/demo", nil)
	info.Driver, info.Engine = "", ""
	json.Unmarshal(body, &info)
	if info.Driver != "" || info.Engine != "test" {
		t.Fatalf("the demo project changed driver: %s", body)
	}
}
