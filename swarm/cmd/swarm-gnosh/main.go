// Command swarm-gnosh adapts gnoshctl's background sessions to Swarm.
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
	"github.com/gnosh-ai/gnosh/swarm/internal/driver"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

var uuid = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func main() { driver.Main(call) }

func cli(dir, env, defaultBin string, args ...string) *exec.Cmd {
	bin := os.Getenv(env)
	if bin == "" {
		bin = defaultBin
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Stderr = os.Stderr
	return cmd
}

// engineVersion is the Gnosh version stamped on terminal attempts:
// SWARM_GNOSH_VERSION when set, else the first line of `gnosh --version`.
func engineVersion() string {
	if v := os.Getenv("SWARM_GNOSH_VERSION"); v != "" {
		return v
	}
	out, err := cli("", "GNOSHCTL_BIN", "gnosh", "--version").Output()
	if err != nil {
		return "gnosh"
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	line = strings.TrimSpace(line)
	if len(line) > 80 {
		// Cut at the last rune boundary at or before 80 bytes, so a
		// multi-byte character is never split in half.
		end := 80
		for end > 0 && !utf8.RuneStart(line[end]) {
			end--
		}
		line = line[:end]
	}
	return line
}

func ctl(j swarm.Job, args ...string) *exec.Cmd {
	return cli(j.Project, "SWARM_GNOSHCTL", "gnoshctl", args...)
}

type intent struct {
	Mission    string `json:"mission_id"`
	Action     string `json:"action_id"`
	PromptHash string `json:"prompt_sha256"`
}

func launch(j swarm.Job, name string) (string, error) {
	// gnoshctl start chooses its own session UUID. Once the intent exists
	// only find is safe, even if the caller died before reading stdout.
	path := filepath.Join(j.Control, j.Key+".json")
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return "", err
	}
	want := intent{j.Mission, j.Action, fmt.Sprintf("%x", sha256.Sum256([]byte(j.Prompt)))}
	data, err := os.ReadFile(path)
	var cmd *exec.Cmd
	switch {
	case err == nil:
		var old intent
		if json.Unmarshal(data, &old) != nil || old != want {
			return "", errors.New("mismatched durable launch intent")
		}
		cmd = ctl(j, "find", name)
	case errors.Is(err, os.ErrNotExist):
		if err := driver.Write(path, want); err != nil {
			return "", err
		}
		cmd = ctl(j, "start", name, j.Prompt)
	default:
		return "", err
	}
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("launch intent recorded; reconciling name %s: %w", name, err)
	}
	id := strings.TrimSpace(string(out))
	if !uuid.MatchString(id) {
		return "", errors.New("gnoshctl returned an invalid session id")
	}
	return id, nil
}

type agentRow struct {
	ID    string `json:"sessionId"`
	Name  string `json:"name"`
	Cwd   string `json:"cwd"`
	State string `json:"state"`
}

func call(verb string, j swarm.Job) (swarm.Report, error) {
	name := "swarm-" + j.Key
	r := swarm.Report{Key: j.Key, ID: j.SessionID}
	if verb == "ensure" {
		if err := checkout(j.Project, j.Mission); err != nil {
			return r, fmt.Errorf("mission checkout: %w", err)
		}
		id, err := launch(j, name)
		if err != nil {
			return r, err
		}
		r.ID = id
		r.Status = swarm.Running
		return r, nil
	}
	if !uuid.MatchString(r.ID) {
		return r, errors.New("missing or invalid Gnosh session id")
	}
	project, err := filepath.EvalSymlinks(j.Project)
	if err != nil {
		return r, err
	}
	out, err := cli(project, "GNOSHCTL_BIN", "gnosh", "agents", "--json", "--all", "--cwd", project).Output()
	if err != nil {
		return r, fmt.Errorf("list Gnosh sessions: %w", err)
	}
	var rows []agentRow
	if err := json.Unmarshal(out, &rows); err != nil {
		return r, err
	}
	var matches []agentRow
	for _, row := range rows {
		if row.Name == name && row.Cwd == project {
			matches = append(matches, row)
		}
	}
	if len(matches) != 1 || matches[0].ID != r.ID {
		return r, fmt.Errorf("cannot uniquely match session %s in project %s", r.ID, j.Mission)
	}
	switch state := matches[0].State; state {
	case "working", "blocked":
		r.Status = swarm.Running
	case "failed", "stopped":
		code := 1
		r.Status, r.Outcome, r.ExitCode, r.EngineVersion = swarm.Failed, swarm.OutcomeFailed, &code, engineVersion()
		if state == "stopped" {
			r.Outcome = swarm.OutcomeCancelled
		}
		r.Error = "Gnosh session " + state
		r.Output = &swarm.Output{Stderr: r.Error}
	case "done":
		return result(j, r)
	default:
		return r, fmt.Errorf("unexpected Gnosh session state %q", state)
	}
	return r, nil
}

type resultEvent struct {
	Message json.RawMessage            `json:"message"`
	Type    string                     `json:"type"`
	Session string                     `json:"session_id"`
	Text    string                     `json:"result"`
	IsError *bool                      `json:"is_error"`
	Model   string                     `json:"model"`
	Models  map[string]json.RawMessage `json:"modelUsage"`
	CostUSD float64                    `json:"total_cost_usd"`
	Usage   struct {
		Input       int64 `json:"input_tokens"`
		Output      int64 `json:"output_tokens"`
		CacheCreate int64 `json:"cache_creation_input_tokens"`
		CacheRead   int64 `json:"cache_read_input_tokens"`
	} `json:"usage"`
}

// Assistant messages carry the tool requests. Result-only logs have no count.
func (e resultEvent) toolCalls(session string) (int, bool) {
	if e.Type != "assistant" || e.Session != session {
		return 0, false
	}
	var message struct {
		Content []struct{ Type string } `json:"content"`
	}
	if json.Unmarshal(e.Message, &message) != nil || message.Content == nil {
		return 0, false
	}
	count := 0
	for _, block := range message.Content {
		if block.Type == "tool_use" {
			count++
		}
	}
	return count, true
}

// tokenLine is the usage breakdown appended to a successful attempt's text.
func (e resultEvent) tokenLine() string {
	u := e.Usage
	return fmt.Sprintf("Tokens: %d fresh (input %d, output %d, cache writes %d), %d cache reads not counted.",
		u.Input+u.Output+u.CacheCreate, u.Input, u.Output, u.CacheCreate, u.CacheRead)
}

// model is the result's model, or the only model its modelUsage names.
func (e resultEvent) model() string {
	if e.Model != "" || len(e.Models) != 1 {
		return e.Model
	}
	for name := range e.Models {
		return name
	}
	return ""
}

// usage is the attempt receipt the autopilot budgets count: the tokens the
// model processed fresh (input, output and cache writes) and the reported cost
// in millionths of USD. Prompt-cache reads are left out: a tool-using session
// re-serves its whole prefix every turn, so counting them would bill one
// 15k-token context twenty times; tokenLine reports them beside the total.
func (e resultEvent) usage() *autopilot.Usage {
	u := e.Usage
	if u.CacheRead < 0 {
		return nil
	}
	tokens := u.Input + u.Output + u.CacheCreate
	cost := int64(e.CostUSD*1e6 + 0.5)
	if tokens < 0 || cost < 0 {
		return nil
	}
	return &autopilot.Usage{Tokens: tokens, CostMicros: cost}
}

// Read only terminal runs. The client follows a live log indefinitely.
// A single new session must have exactly one attributable terminal turn.
func result(j swarm.Job, r swarm.Report) (swarm.Report, error) {
	cmd := ctl(j, "events", r.ID)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return r, err
	}
	if err := cmd.Start(); err != nil {
		return r, err
	}
	s := bufio.NewScanner(out)
	s.Buffer(make([]byte, 16<<10), 1<<20)
	count := 0
	var invalid, hasCalls bool
	totalCalls := 0
	for s.Scan() {
		var event resultEvent
		if err := json.Unmarshal(s.Bytes(), &event); err != nil {
			invalid = true
			continue
		}
		if event.Type != "result" {
			if n, ok := event.toolCalls(r.ID); ok {
				totalCalls += n
				hasCalls = true
			}
			continue
		}
		if event.Session != r.ID || event.IsError == nil {
			invalid = true
			continue
		}
		count++
		// The same attempt record as the simulator's: output, exit code,
		// outcome, and the engine version and model that ran it.
		code := 0
		r.Model, r.EngineVersion = event.model(), engineVersion()
		r.Usage = event.usage()
		if *event.IsError {
			code = 1
			r.Status, r.Outcome = swarm.Failed, swarm.OutcomeFailed
			r.Error = "Gnosh reported a failed turn: " + event.Text
			r.Output = &swarm.Output{Stderr: event.Text}
		} else {
			r.Status, r.Outcome = swarm.Succeeded, swarm.OutcomeSucceeded
			r.Text = event.Text
			if err := commitWork(j.Project, j.Mission, j.Action); err != nil {
				return r, fmt.Errorf("commit mission work: %w", err)
			}
			if sum := checkoutSummary(j.Project); sum != "" {
				r.Text += "\n\n" + sum
			}
			r.Text += "\n" + event.tokenLine()
			r.Output = &swarm.Output{Text: r.Text}
		}
		r.ExitCode = &code
	}
	if err := s.Err(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return r, err
	}
	if err := cmd.Wait(); err != nil {
		return r, err
	}
	if invalid || count != 1 {
		return r, fmt.Errorf("expected one valid terminal event for session %s, got %d", r.ID, count)
	}
	if hasCalls {
		r.Output.ToolCallCount = &totalCalls
	}
	return r, nil
}
