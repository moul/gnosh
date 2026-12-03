package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestSeedDemoFastClock runs the -seed-demo programme at 25x speed and
// waits for its scripted events: the week of history, a worker that dies and
// whose lease another worker takes over, the fix mission the audit finding
// spawns and the escalation a give-up spawns. A restart seeds nothing.
func TestSeedDemoFastClock(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the binary")
	}
	root, err := os.MkdirTemp("", "swd-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	bin := filepath.Join(root, "swarm-console")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	data := filepath.Join(root, "d")
	start := func() (*exec.Cmd, *lockedBuffer) {
		cmd := exec.Command(bin, "-listen", "127.0.0.1:0", "-data", data, "-seed-demo", "-demo-speed", "25")
		var stderr lockedBuffer
		cmd.Stderr = &stderr
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if _, err := bufio.NewReader(stdout).ReadString('\n'); err != nil {
			t.Fatalf("no URL: %v\n%s", err, stderr.String())
		}
		return cmd, &stderr
	}
	stop := func(cmd *exec.Cmd) {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
	}
	cmd, stderr := start()
	defer func() { stop(cmd) }()

	sock := filepath.Join(data, "swarm.sock")
	unix := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
	get := func(path string, out any) {
		res, err := unix.Get("http://swarm" + path)
		if err != nil {
			t.Fatalf("GET %s: %v\n%s", path, err, stderr.String())
		}
		defer res.Body.Close()
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
	}
	type entry struct{ Kind, Mission, Action, To, Error string }
	var missions []struct{ ID, Status string }
	get("/v1/missions", &missions)
	if len(missions) != 22 {
		t.Fatalf("%d missions at start, want 10 past and 12 live", len(missions))
	}
	var took, lost, spawned, escalated, approved, continued bool
	deadline := time.Now().Add(150 * time.Second)
	for !(took && lost && spawned && escalated && approved && continued) {
		if time.Now().After(deadline) {
			t.Fatalf("lost %v took over %v spawned %v escalated %v approved %v continued %v\n%s", lost, took, spawned, escalated, approved, continued, stderr.String())
		}
		time.Sleep(250 * time.Millisecond)
		var j struct{ Entries []entry }
		get("/v1/journal", &j)
		for _, e := range j.Entries {
			key := e.Mission + "/" + e.Action
			switch {
			case e.Kind == "mission.created" && e.Mission == "release-check-2":
				continued = true
			// The lost worker's attempt fails and swarmd retries it under
			// the todo's policy: a store attempt, not a driver error.
			case key == "storage-migration/schema/backfill" && e.Kind == "action.status" && e.To == "pending" && strings.Contains(e.Error, "lost"):
				lost = true
			case key == "storage-migration/schema/backfill" && e.To == "succeeded" && lost:
				took = true
			case e.Kind == "mission.created" && e.Mission == "fix-token-replay":
				spawned = true
			case e.Kind == "mission.created" && e.Mission == "escalation-mirror":
				escalated = true
			case key == "launch-comms/approve-announcement" && e.To == "succeeded":
				approved = true
			}
		}
	}
	var mem struct {
		Facts    []struct{ Name string }
		Sessions []struct{ ID string }
	}
	get("/v1/mem/validator-research", &mem)
	if len(mem.Facts) < 3 || len(mem.Sessions) == 0 {
		t.Fatalf("research mem: %+v", mem)
	}

	stop(cmd)
	cmd, stderr = start()
	// The seed line is logged after the health check answers, so wait for it.
	for i := 0; i < 200 && !strings.Contains(stderr.String(), "missions submitted"); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(stderr.String(), "0 missions submitted") || strings.Contains(stderr.String(), "finished missions") {
		t.Fatalf("restart seeded again:\n%s", stderr.String())
	}
}

// lockedBuffer is a bytes.Buffer safe to read while the child writes it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
