package demo

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

func TestProgrammeShape(t *testing.T) {
	if len(Roadmaps) != 3 || len(Missions) != 12 {
		t.Fatalf("%d roadmaps, %d missions", len(Roadmaps), len(Missions))
	}
	todos := 0
	for _, mi := range Missions {
		todos += len(mi.Steps)
		if err := mi.Definition(); len(err.Actions) == 0 {
			t.Fatalf("%s has no action", mi.ID)
		}
	}
	if todos < 80 {
		t.Fatalf("%d todos, want 80+", todos)
	}
	var meta struct {
		Title      string
		Objectives []Objective
		Missions   []struct{ ID, Title string }
	}
	if err := json.Unmarshal(Roadmap(), &meta); err != nil || meta.Title != "v2.0 launch" {
		t.Fatalf("roadmap: %v %q", err, meta.Title)
	}
	objectives := map[string]Objective{}
	linked := map[string]bool{}
	for _, o := range meta.Objectives {
		objectives[o.ID] = o
		for _, id := range o.Missions {
			linked[id] = true
		}
	}
	for _, set := range [][]Mission{Missions, Spawned, Backfilled} {
		for _, mi := range set {
			if !linked[mi.ID] {
				t.Fatalf("mission %s has no objective", mi.ID)
			}
		}
	}
	if len(objectives["V2"].Requires) != 3 {
		t.Fatal("the programme should require its three roadmaps")
	}
	for r, objs := range Roadmaps {
		if _, ok := objectives[r]; !ok || len(objs) != 4 {
			t.Fatalf("roadmap %s", r)
		}
	}
	events := map[string]bool{}
	for _, mi := range Missions {
		for _, st := range mi.Steps {
			events[st.Event] = true
		}
	}
	for _, e := range []string{RateLimit, Die, GiveUp, Finding} {
		if !events[e] {
			t.Fatalf("no step plays %s", e)
		}
	}
}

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
	todos := 0
	for _, m := range missions {
		todos += len(m.Actions)
	}
	if len(missions) != 12 || todos < 80 {
		t.Fatalf("got %d missions, %d todos", len(missions), todos)
	}
	_, head := store.Journal(0, "", 1)
	if n, err := Seed(ctx, sock); err != nil || n != 0 {
		t.Fatalf("second seed: %d %v", n, err)
	}
	if _, again := store.Journal(0, "", 1); again != head {
		t.Fatal("second seed changed the store")
	}
}

func TestBackfillReplaysAndIsDeterministic(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	var journals [][]byte
	for range 2 {
		dir := filepath.Join(t.TempDir(), "state")
		n, err := Backfill(dir, "sim-v1", 7, now)
		if err != nil || n != len(pastMissions) {
			t.Fatalf("backfill: %d %v", n, err)
		}
		if n, err := Backfill(dir, "sim-v1", 7, now); err != nil || n != 0 {
			t.Fatalf("second backfill: %d %v", n, err)
		}
		b, err := os.ReadFile(filepath.Join(dir, "journal.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		journals = append(journals, b)
		store, err := swarm.Open(dir, "sim-v1")
		if err != nil {
			t.Fatal(err)
		}
		d := store.Doctor(&swarm.Insight{})
		for _, c := range d.Checks {
			if c.Status != swarm.Green && c.ID != "lag" {
				t.Fatalf("doctor %s: %s %s", c.ID, c.Status, c.Detail)
			}
		}
		m := store.Metrics(8)
		if m.Totals.Failed < 2 || m.Totals.Retries < 6 || m.Totals.Done < 40 || len(m.Samples) < 150 {
			t.Fatalf("metrics: %+v, %d samples", m.Totals, len(m.Samples))
		}
		if first := m.Samples[0].At; now.Sub(first) < 6*24*time.Hour {
			t.Fatalf("history starts %s", first)
		}
		mem, err := store.Mem("nightly-fuzz")
		if err != nil || len(mem.Facts) == 0 || len(mem.Sessions) == 0 {
			t.Fatalf("mem: %v %+v", err, mem)
		}
		store.Close()
	}
	if !bytes.Equal(journals[0], journals[1]) {
		t.Fatal("same seed, different history")
	}
}

func play(t *testing.T, label string) (swarm.Report, Execution, Notes) {
	t.Helper()
	mi, st, ok := Lookup(label)
	if !ok {
		t.Fatalf("no step %s", label)
	}
	dir := t.TempDir()
	r, err := Play(dir, "0123abcd-0000-4000-8000-000000000000", mi, st, &FakeClock{T: time.Unix(0, 0)})
	if err != nil {
		t.Fatal(err)
	}
	var ex Execution
	var n Notes
	for name, v := range map[string]any{AttemptFile: &ex, MemFile: &n} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || json.Unmarshal(b, v) != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, ok := Transient(dir); ok {
		t.Fatal("transient error left behind")
	}
	return r, ex, n
}

func TestPlayScripts(t *testing.T) {
	r, ex, n := play(t, "storage-migration/schema/backfill")
	if r.Status != swarm.Succeeded || len(ex.Attempts) != 2 || ex.Attempts[0].Outcome != "lost" || ex.Attempts[0].ExitCode != 137 || ex.Attempts[0].Worker == ex.Attempts[1].Worker {
		t.Fatalf("takeover: %+v", ex)
	}
	if len(n.Stack) != 0 || len(n.Popped) < 4 {
		t.Fatalf("stack not popped: %+v", n)
	}
	r, ex, _ = play(t, "gas-benchmarks/harness/acquire-renew")
	if r.Status != swarm.Succeeded || len(ex.Attempts) != 3 || ex.Attempts[0].Stderr == "" || ex.Retry.MaxAttempts != 4 {
		t.Fatalf("rate limit: %+v", ex)
	}
	r, ex, _ = play(t, "release-pipeline/sign/upload-mirror")
	if r.Status != swarm.Failed || len(ex.Attempts) != 4 || ex.Outcome != "failed" || r.Error == "" {
		t.Fatalf("give up: %+v %+v", r, ex)
	}
	r, ex, n = play(t, "validator-research/synthesis")
	if r.Status != swarm.Succeeded || len(ex.Attempts[0].Tools) == 0 || ex.Attempts[0].Output == "" {
		t.Fatalf("research: %+v", ex)
	}
	if len(n.Facts) < 2 || n.Worker != "dov" {
		t.Fatalf("research mem: %+v", n)
	}
}
