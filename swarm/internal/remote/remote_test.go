package remote

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/runlog"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

type fakeEngine struct {
	mu   sync.Mutex
	jobs []swarm.Job
}

func (f *fakeEngine) Call(_ context.Context, verb string, job swarm.Job) (swarm.Report, error) {
	f.mu.Lock()
	f.jobs = append(f.jobs, job)
	f.mu.Unlock()
	if dir := filepath.Join(job.Control, job.Key); filepath.IsAbs(dir) {
		t := &runlog.Trace{Source: "fake"}
		t.Add(runlog.Event{Kind: "memory", Text: verb})
		_ = os.MkdirAll(dir, 0o700)
		_ = t.Save(dir)
	}
	return swarm.Report{Key: job.Key, ID: "s-" + job.Key, Status: swarm.Running, Text: verb}, nil
}

func hub(t *testing.T) *Hub {
	t.Helper()
	h, err := ParseTokens(strings.NewReader("# workers\nw-a " + Digest("ta") + "\nw-b " + Digest("tb") + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	h.Wait = 200 * time.Millisecond
	return h
}

func TestParseTokens(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", "no worker"},
		{"Bad " + Digest("x"), "want"},
		{"a sha256:zz", "bad digest"},
		{"a " + Digest("x") + "\na " + Digest("y"), "twice"},
		{"a b c", "want"},
	} {
		if _, err := ParseTokens(strings.NewReader(tc.in)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: got %v, want %q", tc.in, err, tc.want)
		}
	}
}

func TestAuth(t *testing.T) {
	h := hub(t)
	srv := httptest.NewServer(h.Handler())
	defer srv.Close()
	for _, tc := range []struct {
		name, token string
		code        int
	}{
		{"w-a", "ta", http.StatusNoContent},
		{"w-a", "tb", http.StatusUnauthorized},
		{"w-c", "ta", http.StatusUnauthorized},
		{"w-a", "", http.StatusUnauthorized},
	} {
		req, _ := http.NewRequest("POST", srv.URL+"/poll", strings.NewReader("{}"))
		req.Header.Set("X-Swarm-Worker", tc.name)
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.code {
			t.Errorf("%s/%s: %d, want %d", tc.name, tc.token, resp.StatusCode, tc.code)
		}
	}
	if got := h.Idle(nil); got != "w-a" {
		t.Errorf("after one poll Idle = %q, want w-a", got)
	}
	if got := h.Idle(map[string]bool{"w-a": true}); got != "" {
		t.Errorf("busy w-a and silent w-b: Idle = %q, want none", got)
	}
}

func TestRoundTrip(t *testing.T) {
	h := hub(t)
	srv := httptest.NewServer(h.Handler())
	defer srv.Close()
	root := t.TempDir()
	eng := &fakeEngine{}
	c := &Client{URL: srv.URL, Name: "w-b", Token: "tb", Engine: eng, Root: root, Version: "test"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for h.Idle(nil) != "w-b" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	hubControl := filepath.Join(t.TempDir(), "control", "m1")
	job := swarm.Job{Key: "k1", Mission: "m1", Action: "a1", Project: "/elsewhere/projects/ws1", Control: hubControl, Worker: "w-b"}
	call, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	rep, err := h.Call(call, "ensure", job)
	if err != nil {
		t.Fatal(err)
	}
	if rep.ID != "s-k1" || rep.Text != "ensure" {
		t.Fatalf("report %+v", rep)
	}
	if tr, err := runlog.Load(filepath.Join(hubControl, "k1")); err != nil || tr == nil || tr.Source != "fake" {
		t.Fatalf("trace not stored on the hub side: %+v %v", tr, err)
	}
	got := eng.jobs[0]
	if got.Project != filepath.Join(root, "projects", "ws1") || got.Control != filepath.Join(root, "control", "m1") {
		t.Fatalf("job not localized: %+v", got)
	}
	st := h.Workers()
	if len(st) != 2 || st[1].Name != "w-b" || st[1].Calls != 1 || !st[1].Connected || st[1].Version != "test" || st[0].Connected {
		t.Fatalf("status %+v", st)
	}
	if _, err := h.Call(call, "inspect", swarm.Job{Key: "k2", Worker: "w-a"}); err == nil || !strings.Contains(err.Error(), "not connected") {
		t.Fatalf("call to a silent worker: %v", err)
	}
	if _, err := h.Call(call, "inspect", swarm.Job{Key: "k2", Worker: "w1"}); err == nil {
		t.Fatal("call to an unknown worker succeeded")
	}
}

func TestLocalizeRefusesPaths(t *testing.T) {
	c := &Client{Root: t.TempDir()}
	for _, p := range []string{"/x/..", "/", "/x/.", "/x/a b"} {
		if _, err := c.Localize(swarm.Job{Project: p, Control: "/c/m"}); err == nil {
			t.Errorf("%q accepted", p)
		}
	}
}

func TestCallGivesUp(t *testing.T) {
	h := hub(t)
	h.mu.Lock()
	h.workers["w-a"].LastSeen = time.Now()
	h.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := h.Call(ctx, "ensure", swarm.Job{Key: "k", Worker: "w-a"}); err == nil {
		t.Fatal("call without a polling worker returned")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if n := len(h.workers["w-a"].queue); n != 0 {
		t.Fatalf("abandoned call left %d queued", n)
	}
}
