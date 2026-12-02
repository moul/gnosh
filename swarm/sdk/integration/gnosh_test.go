package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/sdk"
	"github.com/gnosh-ai/gnosh/swarm/sdk/internal/sim"
)

const toolPrefix = "mcp__swarm__"

var toolNames = []string{"read_objective", "propose_action", "record_observation", "attach_evidence", "request_evaluation"}

type toolMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

func lastTool(messages []toolMessage, dst any) error {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != "tool" {
			continue
		}
		var content string
		if err := json.Unmarshal(messages[i].Content, &content); err != nil {
			var parts []struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(messages[i].Content, &parts); err != nil {
				return err
			}
			for _, p := range parts {
				content += p.Text
			}
		}
		if err := json.Unmarshal([]byte(content), dst); err != nil {
			return fmt.Errorf("tool result %q: %w", content, err)
		}
		return nil
	}
	return fmt.Errorf("missing tool result")
}

type actorScript struct {
	sync.Mutex
	role, artifact string
	step           int
	observationID  string
	done           bool
	failure        error
}

func (s *actorScript) next(messages []toolMessage) (name string, in any, err error) {
	if s.step == 0 {
		return "read_objective", sdk.ReadObjectiveInput{ObjectiveID: objectiveID}, nil
	}
	var goal sdk.Objective
	var receipt sdk.Receipt
	key := func(id string) sdk.WriteOptions { return sdk.WriteOptions{RequestID: s.role + "-" + id} }
	if s.step == 1 {
		if err := lastTool(messages, &goal); err != nil {
			return "", nil, err
		}
		if goal.ID != objectiveID || goal.Target != 50 {
			return "", nil, fmt.Errorf("unexpected objective %+v", goal)
		}
		if s.role == "observer" {
			return "propose_action", sdk.ProposeActionInput{WriteOptions: key("action"), ObjectiveID: goal.ID, Title: "Check the reference roadmap completion count"}, nil
		}
		if len(goal.Observations) != 1 || goal.Observations[0].Actor != "observer" {
			return "", nil, fmt.Errorf("verifier did not see the observer's result: %+v", goal)
		}
		s.observationID = goal.Observations[0].ID
		data, err := os.ReadFile(s.artifact)
		if err != nil {
			return "", nil, err
		}
		count, err := verifiedCount(data)
		if err != nil {
			return "", nil, err
		}
		sum := sha256.Sum256(data)
		return "attach_evidence", sdk.AttachEvidenceInput{WriteOptions: key("evidence"), ObservationID: s.observationID, Result: measurement(count), URI: "urn:swarm:fixture:reference-count", SHA256: hex.EncodeToString(sum[:])}, nil
	}
	if err := lastTool(messages, &receipt); err != nil {
		return "", nil, err
	}
	if receipt.ID == "" {
		return "", nil, fmt.Errorf("missing receipt ID at step %d", s.step)
	}
	if s.step == 2 {
		if s.role == "observer" {
			// The observer receives the synthetic instrument's original sample.
			return "record_observation", sdk.RecordObservationInput{WriteOptions: key("sample"), ActionID: receipt.ID, Result: measurement(49)}, nil
		}
		return "request_evaluation", sdk.RequestEvaluationInput{WriteOptions: key("evaluate"), ObservationID: s.observationID, EvidenceID: receipt.ID}, nil
	}
	if s.step != 3 {
		return "", nil, fmt.Errorf("unexpected turn %d", s.step)
	}
	if s.role == "verifier" && (receipt.Evaluation == nil || receipt.Evaluation.Decision != "repair" || receipt.Evaluation.NextActionID == "") {
		return "", nil, fmt.Errorf("no revised plan in %+v", receipt)
	}
	s.done = true
	return "", nil, nil
}

// model speaks the local streaming provider protocol. The verifier reads the
// observation ID from the tool response and re-counts the artifact itself.
func (s *actorScript) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v1/chat/completions" {
		http.NotFound(w, r)
		return
	}
	var req struct {
		Model    string        `json:"model"`
		Messages []toolMessage `json:"messages"`
		Tools    []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	s.Lock()
	defer s.Unlock()
	name := ""
	var in any
	if req.Model != "small" {
		offered := map[string]bool{}
		for _, tool := range req.Tools {
			offered[tool.Function.Name] = true
		}
		for _, want := range toolNames {
			if !offered[toolPrefix+want] {
				s.failure = fmt.Errorf("Gnosh did not advertise %s", want)
				break
			}
		}
		if s.failure == nil {
			name, in, s.failure = s.next(req.Messages)
			s.step++
		}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(delta any, finish any) {
		event := map[string]any{"id": "swarm-fixture", "object": "chat.completion.chunk", "created": 1, "model": req.Model, "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}}
		data, _ := json.Marshal(event)
		fmt.Fprintf(w, "data: %s\n\n", data)
	}
	send(map[string]string{"role": "assistant"}, nil)
	if name != "" {
		args, _ := json.Marshal(in)
		send(map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": fmt.Sprintf("call-%s-%d", s.role, s.step), "type": "function", "function": map[string]string{"name": toolPrefix + name, "arguments": string(args)}}}}, nil)
		send(map[string]any{}, "tool_calls")
	} else {
		send(map[string]string{"content": "Fixture turn complete."}, nil)
		send(map[string]any{}, "stop")
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}

func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestGnoshWorkflow(t *testing.T) {
	engine := os.Getenv("GNOSH_BIN")
	if engine == "" {
		t.Skip("set GNOSH_BIN to run two real Gnosh sessions")
	}
	engine, err := filepath.Abs(engine)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	project := filepath.Join(root, "project")
	home := filepath.Join(root, "home")
	config := filepath.Join(home, ".config", "gnosh")
	for _, dir := range []string{project, config} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	cli := filepath.Join(root, "swarmctl")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", cli, "../cmd/swarmctl")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build swarmctl: %v\n%s", err, out)
	}
	var transport []string
	var auditor *sdk.Client
	if d := localDaemon(t); d != nil {
		transport = []string{"-socket", d.socket}
		auditor = d.client("auditor")
	} else {
		server := httptest.NewServer(sim.New(missionID, objectiveID))
		defer server.Close()
		transport = []string{"-url", server.URL}
		auditor = client(t, server.URL, "auditor", nil)
	}
	artifact := filepath.Join(project, "count.json")
	data, wantDigest := countArtifact(49)
	if err := os.WriteFile(artifact, data, 0600); err != nil {
		t.Fatal(err)
	}
	var sessions []string
	for _, actor := range []string{"observer", "verifier"} {
		script := &actorScript{role: actor, artifact: artifact}
		model := httptest.NewServer(script)
		writeJSON(t, filepath.Join(config, "gnosh.json"), map[string]any{
			"providers": map[string]any{"fixture": map[string]any{"type": "llamacpp", "baseUrl": model.URL, "listModels": false}},
			"models":    map[string]any{"fixture/main": map[string]int{"contextWindow": 262144}, "fixture/small": map[string]int{"contextWindow": 262144}},
			"model":     map[string]string{"id": "fixture/main"}, "smallModel": "fixture/small",
		})
		mcpFile := filepath.Join(root, actor+"-mcp.json")
		writeJSON(t, mcpFile, map[string]any{"mcpServers": map[string]any{"swarm": map[string]any{"command": cli, "args": append(append([]string{}, transport...), "-mission", missionID, "-actor", actor, "mcp")}}})
		var allow []string
		for _, name := range toolNames {
			if name == "read_objective" || (actor == "observer" && (name == "propose_action" || name == "record_observation")) || (actor == "verifier" && (name == "attach_evidence" || name == "request_evaluation")) {
				allow = append(allow, toolPrefix+name)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
		args := []string{"--strict-mcp-config", "--mcp-config=" + mcpFile, "--allowedTools=" + strings.Join(allow, ","), "--small-model=fixture/small"}
		cmd := exec.CommandContext(ctx, engine, append(args, "-p", "--input-format=stream-json", "--output-format=stream-json", "--replay-user-messages")...)
		cmd.Dir = project
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "LANG=C.UTF-8"}
		if ctl := os.Getenv("GNOSHCTL"); ctl != "" {
			// gnoshctl stream supplies the streaming flags. Pin run-specific
			// MCP configuration in its documented GNOSHCTL_BIN entry point.
			wrapper := filepath.Join(root, "gnosh-with-swarm")
			const launch = "#!/bin/sh\nexec \"$ENGINE\" --strict-mcp-config --mcp-config=\"$TOOLS_FILE\" --allowedTools=\"$TOOLS_ALLOW\" --small-model=fixture/small \"$@\"\n"
			if err := os.WriteFile(wrapper, []byte(launch), 0700); err != nil {
				t.Fatal(err)
			}
			abs, err := filepath.Abs(ctl)
			if err != nil {
				t.Fatal(err)
			}
			env := append(cmd.Env, "GNOSHCTL_BIN="+wrapper, "ENGINE="+engine, "TOOLS_FILE="+mcpFile, "TOOLS_ALLOW="+strings.Join(allow, ","))
			cmd = exec.CommandContext(ctx, abs, "stream")
			cmd.Dir = project
			cmd.Env = env
		}
		msg, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]string{"role": "user", "content": "Act as the " + actor + " on the reference roadmap."}})
		cmd.Stdin = bytes.NewReader(append(msg, '\n'))
		var out, diag bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &diag
		err = cmd.Run()
		cancel()
		model.Close()
		script.Lock()
		done, failure, steps := script.done, script.failure, script.step
		script.Unlock()
		if err != nil || !done || failure != nil {
			t.Fatalf("%s turn %d: %v, %v, finished=%v\n%s\n%.3500s", actor, steps, err, failure, done, diag.String(), out.String())
		}
		var sessionID string
		for _, line := range bytes.Split(out.Bytes(), []byte{'\n'}) {
			var event struct {
				Type      string `json:"type"`
				SessionID string `json:"session_id"`
				IsError   bool   `json:"is_error"`
			}
			if json.Unmarshal(line, &event) == nil && event.Type == "result" && !event.IsError {
				sessionID = event.SessionID
			}
		}
		if sessionID == "" {
			t.Fatalf("%s had no successful result event", actor)
		}
		sessions = append(sessions, sessionID)
		t.Logf("%s Gnosh session %s completed three MCP calls", actor, sessionID)
	}
	if sessions[0] == sessions[1] {
		t.Fatal("the two turns shared a Gnosh session")
	}
	g := read(t, auditor)
	if g.Plan != "repair" || len(g.Actions) != 2 || len(g.Observations) != 1 || len(g.Evidence) != 1 || g.Evidence[0].SHA256 != wantDigest || g.Evidence[0].Actor == g.Observations[0].Actor {
		t.Fatalf("unexpected final goal: %+v", g)
	}
	t.Logf("verified %d/%d todos, SHA-256 %s, next action: %s", g.Evidence[0].Result.Value, g.Target, wantDigest[:12], g.Actions[1].Title)
}
