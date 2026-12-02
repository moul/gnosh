package acceptance

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

func TestAutopilotPlansUntilGoalDrains(t *testing.T) {
	l := newLab(t, "swarmsim", 3)
	l.start()
	ctl := func(args ...string) {
		t.Helper()
		cmd := exec.Command(filepath.Join(bins, "swarmctl"), append([]string{"-socket", filepath.Join(l.state, "swarm.sock")}, args...)...)
		cmd.Env = l.env
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("swarmctl %v: %s (%v)", args, b, err)
		}
	}
	post := func(path string, data any) {
		t.Helper()
		status, b, err := l.request("POST", path, data)
		if err != nil || status != 200 {
			t.Fatalf("POST %s = %d, %s, %v", path, status, b, err)
		}
	}
	ctl("project", "create", "garden", "-title", "Garden")
	ctl("autopilot", "pause", "-project", "garden")
	l.mission("PUT", "/v1/p/garden/missions/brief", swarm.Definition{Project: "garden", Actions: []swarm.ActionSpec{
		{ID: "permission", Kind: "gate", Prompt: "Approve the site."}, {ID: "calendar", Kind: "human", DependsOn: []string{"permission"}},
	}}, 201)
	post("/v1/p/garden/autopilot/goals", autopilot.Goal{ID: "site", Project: "garden", Title: "Prepare a site", Requires: []autopilot.Requirement{{Mission: "brief", Objective: "Confirm readiness."}}})
	post("/v1/p/garden/autopilot/goals", autopilot.Goal{ID: "plant", Project: "garden", Title: "Plant a garden", DependsOn: []string{"site"}, Requires: []autopilot.Requirement{
		{Mission: "beds", Objective: "Prepare a bed.", Verify: "Inspect the bed."}, {Mission: "flowers", Objective: "Plant the flowers."},
	}})
	ctl("-project", "garden", "gate", "reject", "brief/permission", "-m", "Record the soil type.")
	ctl("autopilot", "step", "-project", "garden")
	wait(t, "repair finished and gate reopened", func() (bool, string) {
		m := l.mission("GET", "/v1/p/garden/missions/brief", nil, 200)
		return len(m.Actions) == 3 && m.Actions[2].Status == swarm.Succeeded && m.Actions[0].WaitingSince != nil, m.Status
	})
	l.stop(true)
	l.start()
	ctl("-project", "garden", "gate", "approve", "brief/permission", "-m", "Soil record verified.")
	ctl("-project", "garden", "human", "done", "brief/calendar", "-m", "Spring planting.")
	ctl("autopilot", "resume", "-project", "garden")
	var head uint64
	wait(t, "goals satisfied", func() (bool, string) {
		code, b, err := l.request("GET", "/v1/autopilot/status?project=garden", nil)
		var status struct {
			Head  uint64
			Goals []swarm.GraphNode
		}
		if err != nil || code != 200 || json.Unmarshal(b, &status) != nil {
			return false, string(b)
		}
		head = status.Head
		return len(status.Goals) == 2 && status.Goals[0].State == swarm.NodeDone && status.Goals[1].State == swarm.NodeDone, string(b)
	})
	beds := l.mission("GET", "/v1/p/garden/missions/beds", nil, 200)
	flowers := l.mission("GET", "/v1/p/garden/missions/flowers", nil, 200)
	if beds.Status != swarm.Succeeded || len(beds.Actions) != 2 || beds.Actions[1].DependsOn[0] != "work" || flowers.Status != swarm.Succeeded || !strings.Contains(flowers.Actions[0].Prompt, "completed beds/verify") {
		t.Fatal(beds, flowers)
	}
	key := flowers.Actions[0].RunKey
	code, b, err := l.request("GET", "/v1/p/garden/provenance/attempt/"+key, nil)
	var chain []autopilot.Node
	if err != nil || code != 200 || json.Unmarshal(b, &chain) != nil || len(chain) != 8 {
		t.Fatalf("incomplete chain: %s, %v", b, err)
	}
	for i, want := range []string{"attempt/" + key, "todo/flowers/work", "mission/flowers", "attempt/", "todo/plan-", "mission/plan-", "goal/garden/plant", "operator"} {
		n := chain[i]
		if !strings.HasPrefix(n.ID, want) || n.Why == "" || (i < 7 && (n.CausedBy == nil || n.CausedBy.Event == 0 || n.CausedBy.Event > head || n.CausedBy.Node != chain[i+1].ID)) {
			t.Fatal(chain)
		}
	}
	l.stop(false)
	l.start()
	code, b, err = l.request("GET", "/v1/p/garden/journal?after="+fmt.Sprint(head), nil)
	var tail struct{ Entries []swarm.JournalEntry }
	if err != nil || code != 200 || json.Unmarshal(b, &tail) != nil || len(tail.Entries) != 0 {
		t.Fatalf("drained graph grew on restart: %s, %v", b, err)
	}
}

// Both projects use the same graph and mission IDs. Only the routed project
// may consume its local permissions, even when both schedulers wake together.
func TestAutopilotProjectIsolation(t *testing.T) {
	l := newLab(t, "swarmsim", 2)
	l.start()
	request := func(method, path string, body any, code int) []byte {
		t.Helper()
		got, data, err := l.request(method, path, body)
		if err != nil || got != code {
			t.Fatalf("%s %s: %d %s, %v", method, path, got, data, err)
		}
		return data
	}
	status := func(project string) (string, []swarm.GraphNode) {
		t.Helper()
		path := "/v1"
		if project != "" {
			path += "/p/" + project
		}
		var v struct {
			Mode  string
			Goals []swarm.GraphNode
		}
		must(t, json.Unmarshal(request("GET", path+"/autopilot/status", nil, 200), &v))
		return v.Mode, v.Goals
	}
	attempts := func(project string) []swarm.Attempt {
		t.Helper()
		var v struct{ Attempts []swarm.Attempt }
		must(t, json.Unmarshal(request("GET", "/v1/p/"+project+"/attempts", nil, 200), &v))
		return v.Attempts
	}
	request("POST", "/v1/autopilot/pause", nil, 200)
	for _, p := range []string{"north", "south"} {
		request("PUT", "/v1/projects/"+p, map[string]string{"title": p}, 201)
		base := "/v1/p/" + p
		request("PUT", base+"/nodes/ship", swarm.NodeSpec{Kind: swarm.KindGoal, Title: "Ship", Requires: []autopilot.Requirement{{Mission: "build", Objective: "Build the package."}}}, 200)
		request("POST", base+"/goals/ship/scores", map[string]any{"value": 0.5, "version": "baseline"}, 201)
		if mode, _ := status(p); mode != "paused" {
			t.Fatalf("new project %s missed global pause: %s", p, mode)
		}
	}
	// A global step races both ready planners. Exactly one claim survives restart.
	request("POST", "/v1/autopilot/step", nil, 200)
	wait(t, "global step consumed", func() (bool, string) { mode, _ := status(""); return mode == "paused", mode })
	l.stop(true)
	l.start()
	if mode, _ := status(""); mode != "paused" {
		t.Fatalf("consumed global step reopened: %s", mode)
	}
	initial := len(attempts("north"))
	if n := initial + len(attempts("south")); n != 1 {
		t.Fatalf("one global step produced %d claims", n)
	}
	request("POST", "/v1/p/north/autopilot/pause", nil, 200)
	request("POST", "/v1/autopilot/resume", nil, 200)
	wait(t, "south goal completed while north paused", func() (bool, string) {
		mode, g := status("south")
		return mode == "running" && len(g) == 1 && g[0].State == swarm.NodeDone, fmt.Sprint(g)
	})
	if mode, g := status("north"); mode != "paused" || len(g) != 1 || g[0].State == swarm.NodeDone || len(attempts("north")) != initial {
		t.Fatalf("north advanced while paused: %s %+v", mode, g)
	}
	request("POST", "/v1/p/north/autopilot/resume", nil, 200)
	wait(t, "north goal resumed", func() (bool, string) {
		_, g := status("north")
		return len(g) == 1 && g[0].State == swarm.NodeDone && len(g[0].Scores) == 1, fmt.Sprint(g)
	})
	for _, p := range []string{"north", "south"} {
		runs := attempts(p)
		if len(runs) != 2 {
			t.Fatalf("%s expected planner and worker, got %+v", p, runs)
		}
		for _, a := range runs {
			if a.Build == "" || a.Driver != "swarmsim" || a.Engine != "swarmsim" || a.CausedBy == nil || a.CausedBy.Event == 0 || a.Why == "" {
				t.Fatalf("incomplete %s attempt: %+v", p, a)
			}
		}
		var journal struct{ Entries []swarm.JournalEntry }
		must(t, json.Unmarshal(request("GET", "/v1/p/"+p+"/journal", nil, 200), &journal))
		for _, e := range journal.Entries {
			if e.Project != p || e.Build == "" || e.CausedBy == nil || e.CausedBy.Event == 0 || e.Why == "" {
				t.Fatalf("incomplete %s event: %+v", p, e)
			}
		}
	}
}
