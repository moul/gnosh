package swarm

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
)

// A pre-tenant store can have a goal named after its mission, an outstanding
// planner, and half of a human checkpoint transaction in the journal.
func TestMigrateAutopilotIntoDemo(t *testing.T) {
	root := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, sub := range []string{"missions", "projects/garden", "control"} {
		must(os.MkdirAll(filepath.Join(root, sub), 0700))
	}
	must(saveJSON(filepath.Join(root, "settings.json"), settings{Version: 1, Engine: "sim"}))
	at := time.Now().UTC()
	brief := autopilot.Goal{ID: "brief", Project: "garden", Title: "Review brief", Requires: []autopilot.Requirement{{Mission: "brief", Objective: "Review"}}}
	ship := autopilot.Goal{ID: "ship", Project: "garden", Title: "Ship", DependsOn: []string{"brief"}, Requires: []autopilot.Requirement{{Mission: "publish", Objective: "Publish"}}}
	task := autopilot.Task{Goal: autopilot.GoalNode("garden", "ship")}
	plan := Mission{ID: task.MissionID(), Project: "garden", Status: Pending, Revision: 1, PlanTask: &task, Origin: autopilot.Because(task.Goal, 2, "Ship requires publication."), Actions: []Action{{ActionSpec: ActionSpec{ID: "plan", Kind: "planner", Prompt: "Plan publication"}, Status: Pending}}}
	must(saveJSON(filepath.Join(root, "missions", plan.ID+".json"), plan))
	gate := Mission{ID: "brief", Project: "garden", Revision: 1, Status: Pending, Actions: []Action{{ActionSpec: ActionSpec{ID: "review", Kind: "gate"}, Status: Pending, WaitingSince: &at}}}
	entries := []JournalEntry{
		{Kind: "goal.created", Goal: &brief, Project: "garden"},
		{Kind: "goal.created", Goal: &ship, Project: "garden"},
		{Kind: "autopilot.pause", Control: &autopilot.Control{Mode: "paused", Reason: "Hold all work."}},
		{Kind: "autopilot.pause", Control: &autopilot.Control{Scope: autopilot.Scope{Project: "garden"}, Mode: "paused", Reason: "Hold garden."}},
		{Kind: "autopilot.resume", Control: &autopilot.Control{Scope: autopilot.Scope{Project: "orchard"}, Mode: "running", Reason: "Resume orchard."}},
		{Kind: JournalCreated, Mission: plan.ID, MissionRev: 1, Actions: []string{"plan"}, Project: "garden", Nodes: []autopilot.Node{{ID: autopilot.Mission(plan.ID), Origin: plan.Origin}}},
		{Kind: JournalCreated, Mission: "brief", MissionRev: 1, Actions: []string{"review"}, Project: "garden"},
		{Kind: "human.waiting", Mission: "brief", Action: "review", MissionRev: 1},
	}
	for i := range entries {
		entries[i].Rev = uint64(i + 1)
		entries[i].At = at
	}
	must(appendEntries(filepath.Join(root, journalName), entries[:7], true))
	must(saveJSON(filepath.Join(root, pendingCommit), missionCommit{After: 6, Mission: gate, Events: entries[6:]}))
	before, err := os.ReadFile(filepath.Join(root, journalName))
	must(err)
	moved, err := MigrateLegacy(root)
	must(err)
	if !moved {
		t.Fatal("missing legacy store")
	}
	dir := ProjectDir(root, DefaultProject)
	open := func() (*Store, *GlobalAutopilot) {
		t.Helper()
		s, err := Open(dir, "sim")
		must(err)
		g, err := OpenGlobalAutopilot(root)
		must(err)
		must(g.Attach(s))
		return s, g
	}
	s, global := open()
	backup, err := os.ReadFile(filepath.Join(dir, "journal.v1.bak"))
	must(err)
	if !bytes.Equal(backup, before) || !exists(filepath.Join(dir, "journal.v2.bak")) || exists(filepath.Join(dir, pendingCommit)) {
		t.Fatal("incomplete transaction recovery or backup")
	}
	status, err := s.AutopilotStatus(1, autopilot.Scope{})
	must(err)
	if global.Status().Mode != "paused" || status.Controls["project/demo"].Mode != "paused" || len(status.Waiting) != 1 || status.Waiting[0].Project != "demo" || len(status.Goals) != 2 {
		t.Fatal(status)
	}
	n := status.Goals[0]
	if n.Kind != KindGoal || n.Title != "Review brief" || n.ID == "brief" || n.Requires[0].Mission != "brief" {
		t.Fatal(n)
	}
	m, err := s.Get("brief")
	must(err)
	if m.workspace() != "garden" || m.Project != "demo" {
		t.Fatalf("lost legacy workspace: %+v", m)
	}
	chain, err := s.chain(autopilot.Mission(plan.ID))
	must(err)
	if len(chain) != 3 || chain[1].ID != "goal/demo/ship" {
		t.Fatal(chain)
	}
	must(global.Command("resume"))
	must(s.command(autopilot.Scope{}, "resume"))
	_, err = s.resolve("brief", "review", "approve", "Ready")
	must(err)
	scheduler := Scheduler{Store: s, Workers: 1, Engine: immediateEngine{}, CallTimeout: time.Second}
	for range 4 {
		must(scheduler.step(context.Background()))
	}
	status, err = s.AutopilotStatus(1, autopilot.Scope{})
	must(err)
	attempts, _ := s.Attempts(AttemptFilter{})
	if status.Goals[1].State != NodeDone || len(attempts) != 2 {
		t.Fatalf("lost or repeated plan: %+v %+v", status.Goals, attempts)
	}
	head := status.Head
	must(s.Close())
	s, global = open()
	defer s.Close()
	status, err = s.AutopilotStatus(1, autopilot.Scope{})
	must(err)
	if global.Status().Mode != "running" || head != status.Head || len(s.problems) != 0 {
		t.Fatal(status, s.problems)
	}
}
