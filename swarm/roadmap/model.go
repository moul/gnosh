// Package roadmap describes a Swarm plan and projects it against read-only Gnosh memory.
package roadmap

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

const (
	RoadmapVersion = "swarm.roadmap/v1alpha1"
	MemVersion     = "swarm.mem-read/v1alpha1"
	ViewsVersion   = "swarm.roadmap-views/v1alpha1"
)

// Roadmap is the durable intent and decision record. Execution lives in MemRead.
type Roadmap struct {
	Schema         string         `json:"schema"`
	ID             string         `json:"id"`
	Goals          []Goal         `json:"goals"`
	Missions       []Mission      `json:"missions"`
	Actions        []Action       `json:"actions"`
	Blocks         []Block        `json:"blocks"`
	Hypotheses     []Hypothesis   `json:"hypotheses"`
	OnInvalidation []RelaunchRule `json:"on_invalidation"`
	Observations   []Observation  `json:"observations"`
	Evidence       []Evidence     `json:"evidence"`
	Accepted       []RelaunchKey  `json:"accepted_relaunches"`
}

type Goal struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Criterion string `json:"criterion"`
}

// Mission names the Gnosh project and root todo of one mission subgraph.
type Mission struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Project  string `json:"project"`
	RootTodo string `json:"root_todo"`
}

type Action struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	MissionID string   `json:"mission_id"`
	GoalIDs   []string `json:"goal_ids"`
	Todo      string   `json:"todo,omitempty"`
}

// Block is a hard prerequisite from one mission to another.
type Block struct {
	PrerequisiteID string `json:"prerequisite_id"`
	DependentID    string `json:"dependent_id"`
}

type Hypothesis struct {
	ID        string `json:"id"`
	MissionID string `json:"mission_id"`
	Statement string `json:"statement"`
}

// RelaunchRule reacts to an invalidation, including one from a downstream mission.
type RelaunchRule struct {
	HypothesisID string `json:"hypothesis_id"`
	MissionID    string `json:"mission_id"`
}

type Observation struct {
	ID          string    `json:"id"`
	ActionID    string    `json:"action_id"`
	RecordedAt  time.Time `json:"recorded_at"`
	Summary     string    `json:"summary"`
	Invalidates []string  `json:"invalidates,omitempty"`
	MemCursor   string    `json:"mem_cursor,omitempty"`
}

type Evidence struct {
	ID            string `json:"id"`
	ObservationID string `json:"observation_id"`
	URI           string `json:"uri"`
	SHA256        string `json:"sha256"`
}

// RelaunchKey identifies one planning decision within a roadmap across retries.
type RelaunchKey struct {
	ObservationID string `json:"observation_id"`
	MissionID     string `json:"mission_id"`
}

// MemRead is the provisional adapter boundary. Each project is read at its own cursor.
type MemRead struct {
	Schema   string          `json:"schema"`
	Projects []ProjectMemory `json:"projects"`
}

type ProjectMemory struct {
	Stale   bool   `json:"stale,omitempty"`
	Project string `json:"project"`
	Cursor  string `json:"cursor"`
	Todos   []Todo `json:"todos"`
}

type TodoState string

const (
	Open    TodoState = "open"
	Held    TodoState = "held"
	Waiting TodoState = "waiting"
	Done    TodoState = "done"
	Dropped TodoState = "dropped"
	Unknown TodoState = "unknown"
)

type Todo struct {
	ID     string    `json:"id"`
	State  TodoState `json:"state"`
	Holder string    `json:"holder,omitempty"`
	Result string    `json:"result,omitempty"`
}

// DecodeRoadmap checks the wire version, references and blocking DAG.
func DecodeRoadmap(r io.Reader) (Roadmap, error) {
	var plan Roadmap
	if err := decode(r, &plan); err != nil {
		return Roadmap{}, err
	}
	if err := plan.Validate(); err != nil {
		return Roadmap{}, err
	}
	return plan, nil
}

func DecodeMem(r io.Reader) (MemRead, error) {
	var mem MemRead
	if err := decode(r, &mem); err != nil {
		return MemRead{}, err
	}
	if _, err := mem.index(); err != nil {
		return MemRead{}, err
	}
	return mem, nil
}

func decode(r io.Reader, dst any) error {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return err
	}
	if err := d.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("expected one JSON document")
		}
		return fmt.Errorf("trailing data: %w", err)
	}
	return nil
}
