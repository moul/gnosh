// Package demo holds the English demonstration that swarm-console seeds
// with -seed-demo: the "v2.0 launch" programme of three roadmaps and twelve
// live missions (scenario.go), a week of finished missions written before
// swarmd starts (backfill.go), the script each simulated session plays
// (play.go) and the director that approves gates and spawns missions while
// the demo runs (director.go).
package demo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// Env, set to "1" in the simulator's environment, paces demo actions.
// SpeedEnv divides every scripted duration (default 1).
const (
	Env      = "SWARM_SIM_DEMO"
	SpeedEnv = "SWARM_SIM_DEMO_SPEED"
)

// Workers is the demo's default number of concurrent sessions.
const Workers = 8

// StuckAfter is the lease age the doctor flags in the demo: longer than any
// healthy todo, shorter than the dead worker's lease.
func StuckAfter(speed float64) time.Duration {
	return time.Duration(float64(stuckSeconds) * Pace / speed * float64(time.Second))
}

// Pace stretches every scripted second in real time, so that the live
// programme settles after about ten minutes at speed 1.
const Pace = 1.6

const (
	stuckSeconds = 60 // doctor amber after this lease age
	leaseSeconds = 85 // a dead worker's lease expires after this
)

// Step is one todo with its simulated behaviour.
type Step struct {
	ID        string
	Prompt    string // empty for an operator input
	DependsOn []string
	Priority  int
	Role      string // the worker profile that takes it
	Seconds   int
	Result    string      // proof text on success
	Tools     []string    // the tool calls of an attempt
	Event     string      // RateLimit, Die, GiveUp, Finding or empty
	Flaky     int         // attempts that fail with a 503 before one succeeds (the backfill's bad night)
	Thought   string      // what the session keeps in mem while it works
	Learns    [][2]string // facts the todo adds to mem
}

// Mission is one demo mission.
type Mission struct {
	ID, Title, Brief string
	Steps            []Step
	Facts, Rules     [][2]string // name, text: what the mission's mem keeps for every session
}

// Objective is one node of the roadmap graph; each links missions.
type Objective struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Requires []string `json:"requires"`
	Missions []string `json:"missions"`
}

// Lookup finds the mission and step of the label mission/action among the
// live, spawned and backfilled missions.
func Lookup(label string) (Mission, Step, bool) {
	for _, set := range [][]Mission{Missions, Spawned, Backfilled} {
		for _, mi := range set {
			for _, st := range mi.Steps {
				if mi.ID+"/"+st.ID == label {
					return mi, st, true
				}
			}
		}
	}
	id, action, _ := strings.Cut(label, "/")
	if _, ok := checkNumber(id); ok {
		mi := checkMission(id)
		for _, st := range mi.Steps {
			if st.ID == action {
				return mi, st, true
			}
		}
	}
	return Mission{}, Step{}, false
}

// Definition is the swarmd definition of mi.
func (mi Mission) Definition() swarm.Definition {
	var d swarm.Definition
	for _, st := range mi.Steps {
		spec := swarm.ActionSpec{ID: st.ID, Kind: "gnosh", DependsOn: st.DependsOn, Prompt: st.Prompt, Priority: st.Priority}
		if st.Prompt == "" {
			spec.Kind = "input"
		} else {
			p := Policy
			spec.Retry = &p
		}
		d.Actions = append(d.Actions, spec)
	}
	return d
}

// Roadmap returns the console roadmap metadata of the programme.
func Roadmap() []byte {
	type label struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Brief string `json:"brief"`
	}
	var labels []label
	for _, set := range [][]Mission{Missions, Spawned, Backfilled} {
		for _, mi := range set {
			labels = append(labels, label{mi.ID, mi.Title, mi.Brief})
		}
	}
	b, err := json.Marshal(map[string]any{
		"title":       "v2.0 launch",
		"description": "A programme of three roadmaps (Platform, Gno chain, Go-to-market): twelve live missions, the missions they spawn, and last week's foundations.",
		"objectives":  Objectives, "missions": labels,
	})
	if err != nil {
		panic(err)
	}
	return b
}

// Client is an HTTP client for the swarmd API on a Unix socket.
type Client struct{ h *http.Client }

// NewClient dials socket.
func NewClient(socket string) Client {
	return Client{&http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}}}
}

// Call sends one JSON request and decodes the reply into out.
func (c Client) Call(ctx context.Context, method, path string, body, out any) error {
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://swarm"+path, payload)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.h.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s %s: %d %s", method, path, resp.StatusCode, bytes.TrimSpace(data))
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// Seed submits the live missions to the swarmd API on socket unless one of
// them is already there. It returns the number of missions created.
func Seed(ctx context.Context, socket string) (int, error) {
	c := NewClient(socket)
	var existing []struct{ ID string }
	if err := c.Call(ctx, "GET", "/v1/missions", nil, &existing); err != nil {
		return 0, err
	}
	for _, e := range existing {
		for _, mi := range append(Missions[:len(Missions):len(Missions)], Spawned...) {
			if e.ID == mi.ID {
				return 0, nil
			}
		}
	}
	for i, mi := range Missions {
		if err := c.Call(ctx, "PUT", "/v1/missions/"+mi.ID, mi.Definition(), nil); err != nil {
			return i, err
		}
	}
	return len(Missions), nil
}

// Enabled reports whether the simulator runs in demo pacing mode.
func Enabled() bool { return os.Getenv(Env) == "1" }

// Speed is the demo clock factor from the environment (default 1).
func Speed() float64 {
	if f, err := strconv.ParseFloat(os.Getenv(SpeedEnv), 64); err == nil && f > 0 {
		return f
	}
	return 1
}
