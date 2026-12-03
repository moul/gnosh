package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnosh-ai/gnosh/swarm/internal/runlog"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

func TestCaptureLine(t *testing.T) {
	for _, tc := range []struct{ name, line, kind, text string }{
		{"system", `{"session_id":"s","type":"system","subtype":"prompt","text":"instructions"}`, "system", "instructions"},
		{"task", `{"session_id":"s","type":"prompt","text":"inspect"}`, "prompt", "inspect"},
		{"assistant", `{"session_id":"s","type":"assistant","message":{"content":[{"type":"text","text":"working"}]}}`, "assistant", "working"},
		{"background command", `{"session_id":"s","type":"shell_end","tool_use_id":"c","name":"Bash","text":"done","tool_use_result":{"exitCode":0,"stdout":"done","stderr":""}}`, "shell_end", "done"},
		{"permission event", `{"session_id":"s","type":"system","subtype":"permission_denied","message":"refused"}`, "event", ""},
		{"foreign", `{"session_id":"other","type":"result","result":"private"}`, "", ""},
		{"diagnostic", "starting process", "", ""},
		{"report", `{"session_id":"s","type":"result","result":"done"}`, "report", "done"},
		{"stack", `{"session_id":"s","type":"memory","memory":{"stack":[]}}`, "memory", `{"stack":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var trace runlog.Trace
			captureLine(&trace, []byte(tc.line), "s")
			var e runlog.Event
			switch {
			case trace.Final != nil:
				e = *trace.Final
			case trace.Memory != nil:
				e = *trace.Memory
			case len(trace.Events) == 1:
				e = trace.Events[0]
			}
			if e.Kind != tc.kind || e.Text != tc.text {
				t.Fatalf("captured %+v", e)
			}
		})
	}
}

func TestCaptureResumesAtCompleteLine(t *testing.T) {
	j := swarm.Job{Control: t.TempDir(), Key: "run", SessionID: "s"}
	path := filepath.Join(t.TempDir(), "background.log")
	call := `{"type":"assistant","session_id":"s","timestamp":"2026-01-02T03:04:05Z","message":{"usage":{"input_tokens":8,"output_tokens":2},"content":[{"type":"tool_use","id":"c","name":"Bash","input":{"command":"check"}}]}}`
	result := `{"type":"user","session_id":"s","message":{"content":[{"type":"tool_result","tool_use_id":"c","is_error":true,"content":"failed"}]},"tool_use_result":{"exitCode":3,"stderr":"details"},"diff":"-before\n+after"}`
	for i, data := range []string{call + "\n" + result[:30], call + "\n" + result + "\n", call + "\n" + result + "\n"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := captureLog(j, path); err != nil {
			t.Fatal(err)
		}
		s, err := runlog.Load(filepath.Join(j.Control, j.Key))
		if err != nil {
			t.Fatal(err)
		}
		if len(s.Events) != min(1+i, 2) {
			t.Fatalf("read %d events after poll %d", len(s.Events), i)
		}
		e := s.Events[0]
		if e.Name != "Bash" || e.Args != `{"command":"check"}` || e.Tokens.Input != 8 || e.At.IsZero() {
			t.Fatal(e)
		}
		if i > 0 {
			r := s.Events[1]
			if r.ID != e.ID || !r.Error || r.ExitCode == nil || *r.ExitCode != 3 || r.Stderr != "details" || r.Diff != "-before\n+after" {
				t.Fatal(r)
			}
		}
	}
}

func TestCaptureLimits(t *testing.T) {
	var trace runlog.Trace
	for range 2500 {
		trace.Add(runlog.Event{Kind: "assistant", Text: strings.Repeat("x", 1300)})
	}
	trace.Add(runlog.Event{Kind: "report", Text: "finished"})
	trace.Add(runlog.Event{Kind: "memory", Text: "last snapshot"})
	dir := t.TempDir()
	if err := trace.Save(dir); err != nil {
		t.Fatal(err)
	}
	got, err := runlog.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Truncated || len(got.Events) >= 2500 || got.Final.Text != "finished" || got.Memory.Text != "last snapshot" {
		t.Fatal("capture did not retain bounded history, final report and memory")
	}
}
