package demo

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

func TestSeedIsIdempotent(t *testing.T) {
	dir, err := os.MkdirTemp("", "sd-") // short path: Unix socket length limit
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	store, err := swarm.Open(filepath.Join(dir, "state"), "sim-v1")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sock := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: swarm.API(store, func() {}, nil)}
	go srv.Serve(ln)
	defer srv.Close()

	ctx := context.Background()
	if n, err := Seed(ctx, sock); err != nil || n != len(Missions) {
		t.Fatalf("first seed: %d %v", n, err)
	}
	missions, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"docs-site": 5, "issue-triage": 4, "realm-leases": 6, "release-pipeline": 5}
	if len(missions) != len(want) {
		t.Fatalf("got %d missions", len(missions))
	}
	for _, m := range missions {
		if len(m.Actions) != want[m.ID] {
			t.Fatalf("%s: %d actions, want %d", m.ID, len(m.Actions), want[m.ID])
		}
	}
	if n, err := Seed(ctx, sock); err != nil || n != 0 {
		t.Fatalf("second seed: %d %v", n, err)
	}
	if again, _ := store.List(); len(again) != len(want) || again[0].Revision != missions[0].Revision {
		t.Fatal("second seed changed the store")
	}
}

func TestRoadmapCoversMissions(t *testing.T) {
	var meta struct {
		Title      string
		Objectives []Objective
		Missions   []struct{ ID, Title string }
	}
	if err := json.Unmarshal(Roadmap(), &meta); err != nil || meta.Title != "Q1 launch" || len(meta.Missions) != len(Missions) {
		t.Fatalf("roadmap: %v %+v", err, meta)
	}
	linked := map[string]bool{}
	for _, o := range meta.Objectives {
		for _, id := range o.Missions {
			linked[id] = true
		}
	}
	for _, m := range Missions {
		if !linked[m.ID] {
			t.Fatalf("mission %s has no objective", m.ID)
		}
		if _, _, _, ok := Pace(m.ID + "/" + m.Steps[0].ID); !ok {
			t.Fatalf("no pace for %s", m.ID)
		}
	}
}
