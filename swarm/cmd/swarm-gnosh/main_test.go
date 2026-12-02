package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
)

func TestResultUsage(t *testing.T) {
	for _, tc := range []struct {
		line string
		want *autopilot.Usage
	}{
		{`{"type":"result","total_cost_usd":0,"usage":{"input_tokens":10055,"output_tokens":23}}`, &autopilot.Usage{Tokens: 10078}},
		{`{"type":"result","total_cost_usd":0.0125,"usage":{"input_tokens":100,"output_tokens":20,"cache_creation_input_tokens":3,"cache_read_input_tokens":7}}`, &autopilot.Usage{Tokens: 123, CostMicros: 12500}},
		{`{"type":"result","usage":{"input_tokens":5,"cache_read_input_tokens":-1}}`, nil},
		{`{"type":"result"}`, &autopilot.Usage{}},
		{`{"type":"result","usage":{"input_tokens":-1}}`, nil},
	} {
		var e resultEvent
		if err := json.Unmarshal([]byte(tc.line), &e); err != nil {
			t.Fatal(err)
		}
		got := e.usage()
		if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.line, got, tc.want)
		}
	}
}

func TestResultModel(t *testing.T) {
	for line, want := range map[string]string{
		`{"model":"a","modelUsage":{"b":{}}}`:         "a",
		`{"modelUsage":{"llms/q":{"inputTokens":3}}}`: "llms/q",
		`{"modelUsage":{"x":{},"y":{}}}`:              "",
	} {
		var e resultEvent
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		if got := e.model(); got != want {
			t.Errorf("%s: got %q, want %q", line, got, want)
		}
	}
}

func TestEngineVersion(t *testing.T) {
	long := strings.Repeat("g", 100)
	missing := filepath.Join(t.TempDir(), "no-such-gnosh")
	for _, tc := range []struct {
		name    string
		version string
		write   bool
		line    string
		want    string
	}{
		{"SWARM_GNOSH_VERSION wins", "v9.9.9", false, "", "v9.9.9"},
		{"first line cut to 80 bytes", "", true, long, long[:80]},
		{"cut at 80 bytes keeps whole runes", "", true, strings.Repeat("g", 79) + "é and more text", strings.Repeat("g", 79)},
		{"gnosh binary missing", "", false, "", "gnosh"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := missing
			if tc.write {
				bin = filepath.Join(t.TempDir(), "gnosh")
				script := "#!/bin/sh\necho '" + tc.line + "'\necho second line\n"
				if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("SWARM_GNOSH_VERSION", tc.version)
			t.Setenv("GNOSHCTL_BIN", bin)
			if got := engineVersion(); got != tc.want {
				t.Errorf("engineVersion() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAssistantToolCalls(t *testing.T) {
	for _, tc := range []struct {
		line  string
		count int
		known bool
	}{
		{`{"type":"assistant","session_id":"s","message":{"content":[{"type":"tool_use"},{"type":"text"},{"type":"tool_use"}]}}`, 2, true},
		{`{"type":"assistant","session_id":"s","message":{"content":[{"type":"text"}]}}`, 0, true},
		{`{"type":"assistant","session_id":"other","message":{"content":[{"type":"tool_use"}]}}`, 0, false},
		{`{"type":"assistant","session_id":"s"}`, 0, false},
		{`{"type":"result","session_id":"s"}`, 0, false},
	} {
		var event resultEvent
		if err := json.Unmarshal([]byte(tc.line), &event); err != nil {
			t.Fatal(err)
		}
		if count, known := event.toolCalls("s"); count != tc.count || known != tc.known {
			t.Errorf("%s: got (%d, %t), want (%d, %t)", tc.line, count, known, tc.count, tc.known)
		}
	}
}
