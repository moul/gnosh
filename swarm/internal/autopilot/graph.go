package autopilot

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
)

// Event is a revision in swarmd's append-only journal.
type Cause struct {
	Node  string `json:"node"`
	Event uint64 `json:"event"`
}
type Origin struct {
	CausedBy *Cause `json:"caused_by,omitempty"`
	Why      string `json:"why,omitempty"`
}

func Because(node string, event uint64, why string) Origin {
	return Origin{&Cause{node, event}, strings.Join(strings.Fields(why), " ")}
}

type Node struct {
	ID string `json:"id"`
	Origin
}

func Todo(mission, action string) string { return "todo/" + mission + "/" + action }
func Attempt(key string) string          { return "attempt/" + key }
func Mission(id string) string           { return "mission/" + id }
func GoalNode(project, id string) string { return "goal/" + project + "/" + id }

// Goal is the planner and socket request format for a project graph node. It joins its prerequisite goals and an ordered sequence of mission
// outcomes. Existing missions can satisfy requirements. Missing missions
// are planned one at a time, using the previous mission's receipts as input.
type Goal struct {
	ID        string        `json:"id"`
	Project   string        `json:"project"`
	Title     string        `json:"title"`
	DependsOn []string      `json:"depends_on,omitempty"`
	Requires  []Requirement `json:"requires"`
}
type Requirement struct {
	Mission   string `json:"mission"`
	Objective string `json:"objective"`
	Verify    string `json:"verify,omitempty"`
}
type Task struct {
	Goal  string `json:"goal"`
	Index int    `json:"index"`
}

func (t Task) MissionID() string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s/%d", t.Goal, t.Index)))
	return fmt.Sprintf("plan-%x", sum[:12])
}

type PlanRequest struct {
	Key         string      `json:"run_key"`
	Goal        Goal        `json:"goal"`
	Requirement Requirement `json:"requirement"`
	Previous    string      `json:"previous_result,omitempty"`
}
type PlannedTodo struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	Prompt    string   `json:"prompt"`
	Why       string   `json:"why"`
	DependsOn []string `json:"depends_on,omitempty"`
}
type Proposal struct {
	Key   string        `json:"run_key"`
	Why   string        `json:"why"`
	Todos []PlannedTodo `json:"todos"`
	Usage *Usage        `json:"usage,omitempty"`
}

type Planner func(context.Context, PlanRequest) (Proposal, error)

// Plan is the built-in deterministic planner driver. A verification criterion
// becomes a separate dependent run so it gets its own receipt.
func Plan(_ context.Context, req PlanRequest) (Proposal, error) {
	r := req.Requirement
	prompt := r.Objective
	if req.Previous != "" {
		prompt += "\n\nPrevious mission result:\n" + req.Previous
	}
	why := fmt.Sprintf("Goal %s requires %s.", req.Goal.ID, r.Objective)
	todos := []PlannedTodo{{ID: "work", Kind: "gnosh", Prompt: prompt, Why: why}}
	if r.Verify != "" {
		todos = append(todos, PlannedTodo{ID: "verify", Kind: "gnosh", Prompt: r.Verify, Why: "Verify the outcome required by goal " + req.Goal.ID + ".", DependsOn: []string{"work"}})
	}
	return Proposal{Key: req.Key, Why: why, Todos: todos}, nil
}
