package swarm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// Job.Key is allocated and fsynced before any engine call. Ensure must be
// idempotent for this key, even when its previous response was lost.
type Job struct {
	Key       string `json:"run_key"`
	Mission   string `json:"mission_id"`
	Action    string `json:"action_id"`
	Project   string `json:"project_dir"`
	Control   string `json:"control_dir"`
	Prompt    string `json:"prompt"`
	SessionID string `json:"session_id,omitempty"`
	Attempt   int    `json:"attempt,omitempty"` // 1-based attempt of the action this run is
}

type Report struct {
	Key    string `json:"run_key"`
	ID     string `json:"session_id"`
	Status string `json:"status"`
	Text   string `json:"text,omitempty"`
	Error  string `json:"error,omitempty"`
	// Optional, on a terminal report: what the session produced, its exit
	// code, and "cancelled" when it was stopped rather than failed.
	Output   *Output `json:"output,omitempty"`
	ExitCode *int    `json:"exit_code,omitempty"`
	Outcome  string  `json:"outcome,omitempty"`
	// Optional: the engine's version and the model it ran, recorded on
	// the attempt so runs compare across versions.
	EngineVersion string `json:"engine_version,omitempty"`
	Model         string `json:"model,omitempty"`
}

type Engine interface {
	Call(context.Context, string, Job) (Report, error)
}

// Driver is a local executable, always invoked directly with one fixed verb.
// Exit errors and invalid output cannot acknowledge or relaunch a running job.
type Driver struct{ Path string }

type capped struct {
	bytes.Buffer
	limit int
}

func (b *capped) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, errors.New("driver output exceeds limit")
	}
	return b.Buffer.Write(p)
}

func (d Driver) Call(ctx context.Context, verb string, job Job) (Report, error) {
	data, err := json.Marshal(job)
	if err != nil {
		return Report{}, err
	}
	cmd := exec.CommandContext(ctx, d.Path, verb)
	cmd.Stdin = bytes.NewReader(data)
	out, diagnostic := &capped{limit: 1 << 20}, &capped{limit: 4096}
	cmd.Stdout = out
	cmd.Stderr = diagnostic
	if err := cmd.Run(); err != nil {
		return Report{}, fmt.Errorf("driver %s: %w %s", verb, err, strings.TrimSpace(diagnostic.String()))
	}
	var r Report
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		return Report{}, fmt.Errorf("driver %s: %w", verb, err)
	}
	return r, nil
}

func (r Report) validate(job Job) error {
	if r.Key != job.Key || r.ID == "" || (job.SessionID != "" && job.SessionID != r.ID) {
		return errors.New("driver returned another run or session")
	}
	switch r.Status {
	case Running:
		return nil
	case Succeeded:
		if strings.TrimSpace(r.Text) != "" {
			return nil
		}
	case Failed:
		if strings.TrimSpace(r.Error) != "" {
			return nil
		}
	}
	return errors.New("driver returned an invalid state or an empty terminal receipt")
}
