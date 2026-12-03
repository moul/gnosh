package swarm

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
	"github.com/gnosh-ai/gnosh/swarm/sdk"
	"github.com/gnosh-ai/gnosh/swarm/sdk/agentapi"
)

var (
	ErrInvalid  = errors.New("invalid request")
	ErrConflict = errors.New("conflict")
	ErrMissing  = errors.New("not found")
	segment     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,95}$`)
)

const (
	Pending   = "pending"
	Starting  = "starting"
	Running   = "running"
	Waiting   = "waiting" // open engine session awaiting input
	Succeeded = "succeeded"
	Failed    = "failed"
	Blocked   = "blocked"
)

func activeAttempt(status string) bool {
	return status == Starting || status == Running || status == Waiting
}

type Definition struct {
	Project string         `json:"project,omitempty"`
	Goals   []sdk.GoalSpec `json:"goals,omitempty"`
	Actions []ActionSpec   `json:"actions"`
}

type ActionSpec struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"` // input, gnosh, planner, gate or human
	DependsOn []string `json:"depends_on,omitempty"`
	Prompt    string   `json:"prompt,omitempty"`
	Priority  int      `json:"priority,omitempty"`
	// Retry is optional; nil is one attempt with no timeout.
	Retry *RetryPolicy `json:"retry,omitempty"`
}

type Action struct {
	autopilot.Origin
	WaitingSince *time.Time       `json:"waiting_since,omitempty"`
	Repair       bool             `json:"repair,omitempty"`
	ReviewWork   string           `json:"review_work,omitempty"`
	Usage        *autopilot.Usage `json:"usage,omitempty"`
	ActionSpec
	Status    string `json:"status"`
	RunKey    string `json:"run_key,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	Started   uint64 `json:"start_revision,omitempty"`
	Ended     uint64 `json:"end_revision,omitempty"`
	Proof     *Proof `json:"proof,omitempty"`
	Error     string `json:"error,omitempty"`
	// Execution of the current or last attempt; all zero before the first.
	Attempt   int        `json:"attempt,omitempty"`         // 1-based number of the current or last attempt
	Worker    string     `json:"worker,omitempty"`          // the scheduler slot, w1..wN
	StartedAt *time.Time `json:"started_at,omitempty"`      // when the current or last attempt started
	NextAt    *time.Time `json:"next_attempt_at,omitempty"` // pending a retry: not before this time
	Outcome   string     `json:"outcome,omitempty"`         // of the last finished attempt
	ExitCode  *int       `json:"exit_code,omitempty"`
	Output    *Output    `json:"output,omitempty"` // bounded
	// What the engine reported running the current or last attempt.
	EngineVersion string `json:"engine_version,omitempty"`
	Model         string `json:"model,omitempty"`
}

type Proof struct {
	Text   string `json:"text"`
	SHA256 string `json:"sha256"`
}

type Mission struct {
	autopilot.Origin
	Project      string           `json:"project,omitempty"`
	Workspace    string           `json:"workspace,omitempty"`     // driver directory of a pre-project mission
	PlannerUsage *autopilot.Usage `json:"planner_usage,omitempty"` // receipt of the planning run that created this mission
	PlanTask     *autopilot.Task  `json:"plan_task,omitempty"`
	Planning     *agentapi.State  `json:"planning,omitempty"`
	ID           string           `json:"id"`
	Revision     uint64           `json:"revision"`
	Status       string           `json:"status"`
	Actions      []Action         `json:"actions"`
}

func actionID(id string) bool {
	if len(id) > 384 {
		return false
	}
	for _, part := range strings.Split(id, "/") {
		if !segment.MatchString(part) {
			return false
		}
	}
	return true
}

func (d Definition) validate() error {
	invalid := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
	}
	if d.Project != "" && !segment.MatchString(d.Project) {
		return invalid("invalid project ID")
	}
	if len(d.Actions) == 0 || len(d.Actions) > 1000 {
		return invalid("expected 1 to 1000 actions")
	}
	known := make(map[string]bool, len(d.Actions))
	for _, a := range d.Actions {
		if !actionID(a.ID) || known[a.ID] {
			return invalid("invalid or duplicate action id %q", a.ID)
		}
		known[a.ID] = true
		if err := a.Retry.validate(); err != nil {
			return err
		}
		switch a.Kind {
		case "gate", "human":
		case "input":
			if a.Prompt != "" {
				return invalid("input %q cannot have a prompt", a.ID)
			}
		case "gnosh", "planner":
			if strings.TrimSpace(a.Prompt) == "" {
				return invalid("action %q needs a prompt", a.ID)
			}
		default:
			return invalid("unknown kind %q", a.Kind)
		}
	}
	indegree := map[string]int{}
	children := map[string][]string{}
	var ready []string
	for _, a := range d.Actions {
		seen := map[string]bool{}
		for _, dep := range a.DependsOn {
			if !known[dep] || seen[dep] {
				return invalid("unknown or repeated prerequisite %q of %q", dep, a.ID)
			}
			seen[dep] = true
			children[dep] = append(children[dep], a.ID)
		}
		indegree[a.ID] = len(a.DependsOn)
		if len(a.DependsOn) == 0 {
			ready = append(ready, a.ID)
		}
	}
	visited := 0
	for len(ready) > 0 {
		id := ready[0]
		ready = ready[1:]
		visited++
		for _, child := range children[id] {
			indegree[child]--
			if indegree[child] == 0 {
				ready = append(ready, child)
			}
		}
	}
	if visited != len(d.Actions) {
		return invalid("prerequisites contain a cycle")
	}
	return nil
}

func (m Mission) definition() Definition {
	d := Definition{Project: m.Project, Actions: make([]ActionSpec, len(m.Actions))}
	for i, a := range m.Actions {
		d.Actions[i] = a.ActionSpec
	}
	if m.Planning != nil {
		for _, goal := range m.Planning.Goals {
			d.Goals = append(d.Goals, goal.GoalSpec)
		}
	}
	return d
}

func (m Mission) status() string {
	active, pending, bad := false, false, false
	for _, a := range m.Actions {
		switch a.Status {
		case Failed, Blocked:
			bad = true
		case Starting, Running, Waiting:
			active = true
		case Pending:
			pending = true
		}
	}
	switch {
	case active:
		return Running
	case bad:
		return Failed
	case pending:
		return Pending
	default:
		return Succeeded
	}
}

func actionStates(m Mission) map[string]string {
	states := make(map[string]string, len(m.Actions))
	for _, a := range m.Actions {
		states[a.ID] = a.Status
	}
	return states
}

func prerequisites(a Action, states map[string]string) (ready bool, failed string) {
	ready = true
	for _, id := range a.DependsOn {
		switch states[id] {
		case Failed, Blocked:
			return false, id
		case Succeeded:
		default:
			ready = false
		}
	}
	return ready, ""
}

func newRunKey() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func proof(text string) *Proof {
	sum := sha256.Sum256([]byte(text))
	return &Proof{Text: text, SHA256: hex.EncodeToString(sum[:])}
}
