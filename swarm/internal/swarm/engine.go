package swarm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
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
	Worker    string `json:"worker,omitempty"`  // the worker the attempt is pinned to
}

type Report struct {
	Usage  *autopilot.Usage `json:"usage,omitempty"` // final attempt totals on terminal reports
	Key    string           `json:"run_key"`
	ID     string           `json:"session_id"`
	Status string           `json:"status"`
	Text   string           `json:"text,omitempty"`
	Error  string           `json:"error,omitempty"`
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

// RemoteDriver is the project driver value that runs sessions on remote
// workers instead of a local executable.
const RemoteDriver = "remote"

// Pool is an Engine whose workers are named processes rather than local
// seats. The scheduler asks it for an idle worker instead of numbering one,
// and every later call of the attempt carries that name in Job.Worker.
type Pool interface {
	Engine
	// Idle names a connected worker holding no attempt in busy, or "".
	Idle(busy map[string]bool) string
	Workers() []WorkerStatus
}

// WorkerStatus is what a Pool knows of one of its workers.
type WorkerStatus struct {
	Name      string    `json:"name"`
	Connected bool      `json:"connected"`
	LastSeen  time.Time `json:"last_seen,omitempty"`
	Version   string    `json:"version,omitempty"`
	Calls     int       `json:"calls"`
	Errors    int       `json:"errors"`
	Last      string    `json:"last_run_key,omitempty"`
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
	var r Report
	err := d.invoke(ctx, verb, job, &r)
	return r, err
}

func (d Driver) Plan(ctx context.Context, req autopilot.PlanRequest) (autopilot.Proposal, error) {
	var p autopilot.Proposal
	err := d.invoke(ctx, "plan", req, &p)
	return p, err
}

func (d Driver) invoke(ctx context.Context, verb string, request, response any) error {
	data, err := json.Marshal(request)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, d.Path, verb)
	cmd.Stdin = bytes.NewReader(data)
	out, diagnostic := &capped{limit: 1 << 20}, &capped{limit: 4096}
	cmd.Stdout = out
	cmd.Stderr = diagnostic
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("driver %s: %w %s", verb, err, strings.TrimSpace(diagnostic.String()))
	}
	if err := json.Unmarshal(out.Bytes(), response); err != nil {
		return fmt.Errorf("driver %s: %w", verb, err)
	}
	return nil
}

func (r Report) validate(job Job) error {
	if r.Usage != nil && !r.Usage.Valid() {
		return errors.New("invalid negative driver usage")
	}
	if r.Key != job.Key || r.ID == "" || (job.SessionID != "" && job.SessionID != r.ID) {
		return errors.New("driver returned another run or session")
	}
	switch r.Status {
	case Running, Waiting:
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
