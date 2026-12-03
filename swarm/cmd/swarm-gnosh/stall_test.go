package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

func TestInspectWaitingAndStall(t *testing.T) {
	dir := t.TempDir()
	j := swarm.Job{Project: dir, Control: dir, Key: "attempt", SessionID: "00000000-0000-4000-8000-000000000001"}
	row := agentRow{Name: "swarm-" + j.Key, ID: j.SessionID, Cwd: dir, State: "blocked", StartedAt: time.Now().Add(-6 * time.Minute)}
	write := func(name, data string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	inspect := func() swarm.Report {
		t.Helper()
		raw, err := json.Marshal([]agentRow{row})
		if err != nil {
			t.Fatal(err)
		}
		write("registry", string(raw))
		r, err := call("inspect", j)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	t.Setenv("GNOSHCTL_BIN", write("gnosh", "#!/bin/sh\ncat registry\n"))
	t.Setenv("SWARM_GNOSHCTL", write("ctl", "#!/bin/sh\nprintf '%s %s' \"$1\" \"$2\" > stopped\n"))
	t.Setenv("SWARM_GNOSH_VERSION", "test")
	t.Setenv("SWARM_GNOSH_STALL_TIMEOUT", "10m")
	row.Log = write("session.log", "session started\n")
	if err := os.Chtimes(row.Log, row.StartedAt, row.StartedAt); err != nil {
		t.Fatal(err)
	}
	if r := inspect(); r.Status != swarm.Waiting || r.ExitCode != nil {
		t.Fatalf("blocked session: %+v", r)
	}
	t.Setenv("SWARM_GNOSH_STALL_TIMEOUT", "")
	r := inspect()
	if r.Status != swarm.Failed || r.Outcome != swarm.OutcomeTimedOut || r.ExitCode == nil || *r.ExitCode == 0 ||
		!strings.Contains(r.Error, "no progress for 5m") || !strings.Contains(r.Error, "blocked") {
		t.Fatalf("stalled session: %+v", r)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "stopped")); err != nil || string(data) != "stop "+j.SessionID {
		t.Fatalf("stop command = %q, err = %v", data, err)
	}
	row.State = "stopped"
	if again := inspect(); again.Error != r.Error || again.Outcome != r.Outcome {
		t.Fatalf("lost timeout receipt: %+v", again)
	}
	row.State = "working"
	t.Setenv("SWARM_GNOSHCTL", write("ctl", "#!/bin/sh\nexit 1\n"))
	if again := inspect(); again.Status != swarm.Failed || !strings.Contains(again.Error, "Could not stop session") {
		t.Fatalf("a stop error hid the timeout: %+v", again)
	}
}

func TestStallClockTracksSessionProgress(t *testing.T) {
	j := swarm.Job{Control: t.TempDir(), Key: "attempt"}
	start := time.Now().UTC()
	row := agentRow{State: "working", StartedAt: start}
	path := filepath.Join(j.Control, "session.log")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	check := func(minutes int, stalled bool) {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		reason, err := stallReason(j, row, info, start.Add(time.Duration(minutes)*time.Minute), 5*time.Minute)
		if err != nil || (reason != "") != stalled {
			t.Fatalf("at minute %d: reason %q, err %v", minutes, reason, err)
		}
	}
	check(0, false)
	if err := os.WriteFile(path, []byte("tool result\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check(4, false)
	check(6, false)
	row.State = "blocked"
	check(8, false)
	row.State = "working"
	check(10, false)
	check(14, false)
	check(15, true)
}

func TestStallClockWithoutLog(t *testing.T) {
	j := swarm.Job{Control: t.TempDir(), Key: "attempt"}
	now := time.Now().UTC()
	row := agentRow{State: "working", StartedAt: now.Add(-time.Hour)}
	check := func(minutes int, status string, stalled bool) {
		t.Helper()
		row.Status = status
		reason, err := stallReason(j, row, nil, now.Add(time.Duration(minutes)*time.Minute), 5*time.Minute)
		if err != nil || (reason != "") != stalled {
			t.Fatalf("at minute %d: reason %q, err %v", minutes, reason, err)
		}
	}
	check(0, "starting", false)
	check(4, "reading", false)
	check(6, "reading", false)
	check(9, "reading", true)
}

func TestInvalidStallTimeout(t *testing.T) {
	for _, value := range []string{"minutes", "0", "-1m"} {
		t.Setenv("SWARM_GNOSH_STALL_TIMEOUT", value)
		if _, err := call("ensure", swarm.Job{}); err == nil || !strings.Contains(err.Error(), "SWARM_GNOSH_STALL_TIMEOUT") {
			t.Errorf("timeout %q: %v", value, err)
		}
	}
}
