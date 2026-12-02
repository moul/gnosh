package swarm

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
)

// Drive individual scheduler passes with an injected UTC clock. Scripted
// engine calls use the same ensure/inspect path as the subprocess driver.
type pilotRig struct {
	*Store
	scheduler Scheduler
	dir       string
	now       time.Time
}

func newPilotRig(t *testing.T, workers int, reports map[string][]Report) *pilotRig {
	t.Helper()
	r := &pilotRig{dir: filepath.Join(t.TempDir(), "state"), now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	r.scheduler = Scheduler{Engine: &scripted{reports: reports, used: map[string]int{}}, Workers: workers, CallTimeout: time.Second}
	r.open(t)
	t.Cleanup(func() { r.Store.Close() })
	return r
}
func (r *pilotRig) open(t *testing.T) {
	t.Helper()
	if r.Store != nil {
		if err := r.Store.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := EnsureProject(r.dir, "garden", "Garden"); err != nil {
		t.Fatal(err)
	}
	r.Store = openTest(t, ProjectDir(r.dir, "garden"))
	global, err := OpenGlobalAutopilot(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := global.Attach(r.Store); err != nil {
		t.Fatal(err)
	}
	r.Store.now = func() time.Time { return r.now }
	r.scheduler.Store = r.Store
}
func (r *pilotRig) tick(t *testing.T) {
	t.Helper()
	r.now = r.now.Add(time.Second)
	if err := r.scheduler.step(context.Background()); err != nil {
		t.Fatal(err)
	}
}
func (r *pilotRig) ctl(t *testing.T, s autopilot.Scope, verb string) {
	t.Helper()
	var err error
	if s.Key() == "global" {
		err = r.global.Command(verb)
	} else {
		err = r.command(s, verb)
	}
	if err != nil {
		t.Fatal(err)
	}
}
func (r *pilotRig) status(t *testing.T, s autopilot.Scope) PilotStatus {
	t.Helper()
	v, err := r.AutopilotStatus(r.scheduler.Workers, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func (r *pilotRig) create(t *testing.T, id string, d Definition) {
	t.Helper()
	if _, _, err := r.Create(id, d); err != nil {
		t.Fatal(err)
	}
}

func TestAutopilotScopeStepRestartAndDrain(t *testing.T) {
	r := newPilotRig(t, 3, map[string][]Report{"a": {{Status: Succeeded, Text: "built"}}})
	var global autopilot.Scope
	project := autopilot.Scope{Project: "garden"}
	mission := autopilot.Scope{Mission: "beds"}
	r.ctl(t, global, "pause")
	d := Definition{Project: project.Project, Actions: []ActionSpec{{ID: "a", Kind: "gnosh", Prompt: "Plant a bed."}, {ID: "b", Kind: "gnosh", Prompt: "Plant another bed."}}}
	r.create(t, mission.Mission, d)
	r.create(t, "paths", d)
	r.open(t)
	r.tick(t)
	if v := r.status(t, mission); v.Mode != "paused" || v.Active != 0 {
		t.Fatal(v)
	}
	r.ctl(t, project, "pause")
	r.ctl(t, global, "step")
	r.tick(t)
	if attempts, _ := r.Attempts(AttemptFilter{}); len(attempts) != 0 {
		t.Fatal("step bypassed project pause", attempts)
	}
	r.ctl(t, project, "resume")
	r.tick(t)
	if v := r.status(t, global); v.Mode != "paused" || v.Active != 1 {
		t.Fatal(v)
	}
	r.open(t)
	r.ctl(t, global, "drain")
	r.tick(t)
	r.tick(t)
	if attempts, _ := r.Attempts(AttemptFilter{}); len(attempts) != 1 || attempts[0].Outcome != OutcomeSucceeded {
		t.Fatal(attempts)
	}
	r.ctl(t, mission, "pause")
	r.ctl(t, global, "resume")
	r.tick(t)
	if v := r.status(t, mission); v.Mode != "paused" || v.Active != 0 {
		t.Fatal(v)
	}
	if v := r.status(t, global); v.Active != 2 {
		t.Fatal(v)
	}
}

func TestHumanReviewRepairAndReplay(t *testing.T) {
	reports := map[string][]Report{"draft": {{Status: Succeeded, Text: "Draft one."}}, "publish": {{Status: Succeeded, Text: "Published."}}}
	r := newPilotRig(t, 2, reports)
	d := Definition{Actions: []ActionSpec{
		{ID: "draft", Kind: "gnosh", Prompt: "Write a guide."},
		{ID: "editor/review", Kind: "gate", Prompt: "Review the guide.", DependsOn: []string{"draft"}},
		{ID: "manual", Kind: "human", Prompt: "Select a publication date.", DependsOn: []string{"editor/review"}},
		{ID: "publish", Kind: "gnosh", Prompt: "Publish the guide.", DependsOn: []string{"manual"}},
	}}
	r.create(t, "guide", d)
	if _, err := r.resolve("guide", "editor/review", "approve", "Too early"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	r.tick(t)
	r.tick(t)
	v := r.status(t, autopilot.Scope{})
	if len(v.Waiting) != 1 || v.Waiting[0].ID != "editor/review" || !v.Waiting[0].Since.Equal(r.now) {
		t.Fatal(v.Waiting)
	}
	firstWait := v.Waiting[0].Since
	r.open(t)
	comment := "Add the missing index."
	m, err := r.resolve("guide", "editor/review", "reject", comment)
	if err != nil {
		t.Fatal(err)
	}
	repair := m.Actions[len(m.Actions)-1]
	if !repair.Repair || !strings.Contains(repair.Prompt, comment) || !strings.Contains(repair.Prompt, "Draft one.") {
		t.Fatal(repair)
	}
	history, _ := r.StateAt(repair.CausedBy.Event)
	gate := history["guide"].Actions["editor/review"]
	if !slices.Contains(gate.DependsOn, repair.ID) || gate.WaitingSince != nil || history["guide"].Actions[repair.ID].Prompt != repair.Prompt {
		t.Fatal("replayed rejection", history)
	}
	if _, err := r.resolve("guide", "editor/review", "approve", "Too early"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, created, err := r.Create("guide", d); err != nil || created {
		t.Fatal("original definition redelivery", err)
	}
	reports[repair.ID] = []Report{{Status: Succeeded, Text: "Index added."}}
	r.tick(t)
	r.tick(t)
	r.tick(t)
	v = r.status(t, autopilot.Scope{})
	if len(v.Waiting) != 1 || v.Waiting[0].ID != "editor/review" || !v.Waiting[0].Since.After(firstWait) {
		t.Fatal(v.Waiting)
	}
	if _, err = r.resolve("guide", "editor/review", "approve", "Index verified."); err != nil {
		t.Fatal(err)
	}
	r.tick(t)
	if v := r.status(t, autopilot.Scope{}); len(v.Waiting) != 1 || v.Waiting[0].ID != "manual" {
		t.Fatal(v.Waiting)
	}
	if _, err = r.resolve("guide", "manual", "done", ""); err != nil {
		t.Fatal(err)
	}
	r.tick(t)
	r.tick(t)
	r.open(t)
	m, err = r.Get("guide")
	if err != nil || m.Status != Succeeded || len(r.problems) != 0 {
		t.Fatal(m, err, r.problems)
	}
	chain, err := r.chain(autopilot.Todo("guide", repair.ID))
	if err != nil || len(chain) != 4 || chain[1].ID != "todo/guide/editor/review" {
		t.Fatal(chain, err)
	}
	entries, _ := r.Journal(0, "guide", 0)
	if e := entries[chain[0].CausedBy.Event-1]; e.Kind != "gate.rejected" || e.Result != comment {
		t.Fatal(e)
	}
}

func TestGuardPausesAfterReceipt(t *testing.T) {
	for _, tc := range []struct {
		name, scope, reason string
		configure           func(*autopilot.Limits)
		report              Report
	}{
		{"tokens", "mission/demo", "token budget", func(l *autopilot.Limits) { l.PerMission.Tokens = 15 }, Report{Status: Succeeded, Text: "Done", Usage: &autopilot.Usage{Tokens: 15}}},
		{"daily-cost", "project/garden", "cost budget", func(l *autopilot.Limits) { l.PerDay.CostMicros = 20 }, Report{Status: Succeeded, Text: "Done", Usage: &autopilot.Usage{CostMicros: 20}}},
		{"attempts", "mission/demo", "1 attempts", func(l *autopilot.Limits) { l.MaxAttempts = 1 }, Report{Status: Failed, Error: "No receipt"}},
		{"failure-spike", "project/garden", "attempts failed", func(l *autopilot.Limits) { l.FailureWindow = 1 }, Report{Status: Failed, Error: "No receipt"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.report.Model = "worker-model"
			tc.report.EngineVersion = "v1"
			r := newPilotRig(t, 1, map[string][]Report{"a": {tc.report}})
			r.SetStamp("sim")
			l := autopilot.Defaults()
			tc.configure(&l)
			if err := r.setLimits(l); err != nil {
				t.Fatal(err)
			}
			r.create(t, "demo", Definition{Actions: []ActionSpec{{ID: "a", Kind: "gnosh", Prompt: "Build.", Retry: &RetryPolicy{MaxAttempts: 3}}, {ID: "b", Kind: "gnosh", Prompt: "Continue."}}})
			r.tick(t)
			r.tick(t)
			r.open(t)
			r.tick(t)
			v := r.status(t, autopilot.Scope{})
			c := v.Controls[tc.scope]
			if c.Mode != "paused" || !strings.Contains(c.Reason, tc.reason) {
				t.Fatal(c)
			}
			attempts, _ := r.Attempts(AttemptFilter{})
			if len(attempts) != 1 {
				t.Fatal(attempts)
			}
			a := attempts[0]
			if a.Driver != "sim" || a.Build == "" || a.Model != tc.report.Model || a.EngineVersion != tc.report.EngineVersion || a.CausedBy == nil || a.CausedBy.Event == 0 || a.Why == "" || !reflect.DeepEqual(a.Usage, tc.report.Usage) {
				t.Fatalf("incomplete terminal receipt: %+v", a)
			}
			if tc.name == "daily-cost" {
				r.ctl(t, autopilot.Scope{Project: "garden"}, "step")
				r.tick(t)
				if r.status(t, autopilot.Scope{}).Mode != "paused" {
					t.Fatal("step bypassed budget")
				}
				r.now = r.now.AddDate(0, 0, 1)
				r.ctl(t, autopilot.Scope{Project: "garden"}, "resume")
				r.tick(t)
				if v := r.status(t, autopilot.Scope{}); v.Today.CostMicros != 0 || v.Active != 1 {
					t.Fatal(v)
				}
			}
		})
	}
}

func TestRecoverPartialGateCommit(t *testing.T) {
	r := newPilotRig(t, 1, nil)
	r.create(t, "m", Definition{Actions: []ActionSpec{{ID: "check", Kind: "gate"}}})
	m, _ := r.Get("m")
	m.Actions = slices.Clone(m.Actions)
	m.Revision++
	a := &m.Actions[0]
	a.Status = Succeeded
	a.Proof = proof("Approved")
	a.Ended = m.Revision
	m.Status = m.status()
	old := r.missions[m.ID]
	entries := r.prepareEvents(&old, &m, []JournalEntry{{Kind: "gate.approved", Mission: m.ID, Action: a.ID, Result: "Approved"}}, r.now)
	r.stampEvents(entries, r.now)
	tx := missionCommit{After: uint64(len(r.journal)), Events: entries, Mission: m}
	if err := saveJSON(filepath.Join(r.Dir(), pendingCommit), tx); err != nil {
		t.Fatal(err)
	}
	if err := r.appendStamped(entries[:1]); err != nil {
		t.Fatal(err)
	}
	r.open(t)
	m, err := r.Get("m")
	if err != nil || m.Status != Succeeded || len(r.problems) != 0 || len(r.journal) != int(tx.After)+len(entries) {
		t.Fatal(m, err, r.problems)
	}
	if _, err = os.Stat(filepath.Join(r.Dir(), pendingCommit)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

type immediateEngine struct{}

func (immediateEngine) Call(_ context.Context, _ string, j Job) (Report, error) {
	return Report{Key: j.Key, ID: "session-" + j.Key, Status: Succeeded, Text: "Completed " + j.Action}, nil
}

func TestIdleSchedulerWakesOnStoreChanges(t *testing.T) {
	s := openTest(t, filepath.Join(t.TempDir(), "state"))
	defer s.Close()
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	sched := Scheduler{Store: s, Engine: immediateEngine{}, Workers: 2, Poll: time.Hour, CallTimeout: time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	done := make(chan struct{}, 1)
	s.Observe(func(e JournalEntry) {
		if e.Action == "finish" && e.To == Succeeded {
			done <- struct{}{}
		}
	})
	go func() { stopped <- sched.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	}()
	if _, _, err := s.Create("garden", Definition{Actions: []ActionSpec{{ID: "review", Kind: "gate"}, {ID: "build", Kind: "gnosh", Prompt: "Build.", DependsOn: []string{"review"}}, {ID: "finish", Kind: "gnosh", Prompt: "Check.", DependsOn: []string{"build"}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.resolve("garden", "review", "approve", "Ready."); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("scheduler waited for the hourly poll")
	}
}

func TestPlannerDriverProposal(t *testing.T) {
	r := newPilotRig(t, 1, nil)
	// Model an independent planner executable using the public stdin/stdout
	// contract, including an action kind the built-in planner never produces.
	driver := filepath.Join(t.TempDir(), "planner")
	script := `#!/bin/sh
test "$1" = plan || exit 1
key=$(sed -n 's/^{"run_key":"\([^"]*\)".*/\1/p')
printf '{"run_key":"%s","why":"Review the planting date.","todos":[{"id":"calendar","kind":"human","prompt":"Select a date.","why":"The date needs a gardener."}],"usage":{"tokens":7}}' "$key"
`
	if err := os.WriteFile(driver, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	r.scheduler.Planner = Driver{Path: driver}.Plan
	goal := autopilot.Goal{ID: "calendar", Title: "Set a date", Project: "garden", Requires: []autopilot.Requirement{{Mission: "schedule", Objective: "Choose a date."}}}
	if _, err := r.submitGoal(goal); err != nil {
		t.Fatal(err)
	}
	r.tick(t)
	v := r.status(t, autopilot.Scope{})
	if v.Today.Tokens != 7 || len(v.Waiting) != 1 || v.Waiting[0].ID != "calendar" {
		t.Fatal(v)
	}
	m, err := r.Get("schedule")
	if err != nil || m.Why != "Review the planting date." || m.Actions[0].Why != "The date needs a gardener." {
		t.Fatal(m, err)
	}
	r.open(t)
	if _, err := r.resolve("schedule", "calendar", "done", "Spring."); err != nil {
		t.Fatal(err)
	}
	r.tick(t)
	if v := r.status(t, autopilot.Scope{}); v.Today.Tokens != 7 || v.Goals[0].State != NodeDone {
		t.Fatal(v)
	}
}

func TestInvalidProposalAddsNoPartialWork(t *testing.T) {
	r := newPilotRig(t, 2, nil)
	r.scheduler.Planner = func(_ context.Context, req autopilot.PlanRequest) (autopilot.Proposal, error) {
		return autopilot.Proposal{Key: req.Key, Why: "Prepare the guide.", Todos: []autopilot.PlannedTodo{
			{ID: "one", Why: "Start.", Kind: "gnosh", Prompt: "Write."}, {ID: "two", Kind: "gnosh", Prompt: "Review."},
		}}, nil
	}
	g := autopilot.Goal{ID: "guide-goal", Title: "Prepare guide", Project: "garden", Requires: []autopilot.Requirement{{Mission: "guide", Objective: "Draft a plan."}}}
	if _, err := r.submitGoal(g); err != nil {
		t.Fatal(err)
	}
	r.tick(t)
	r.tick(t)
	if _, err := r.Get("guide"); !errors.Is(err, ErrMissing) {
		t.Fatal(err)
	}
	attempts, _ := r.Attempts(AttemptFilter{})
	if len(attempts) != 1 || attempts[0].Outcome != OutcomeFailed || !strings.Contains(attempts[0].Error, "rationale") {
		t.Fatal(attempts)
	}
}

func TestRecoverPlannerReceiptBeforeAdmittingChild(t *testing.T) {
	r := newPilotRig(t, 2, nil)
	limits := autopilot.Defaults()
	limits.PerDay.Tokens = 7
	if err := r.setLimits(limits); err != nil {
		t.Fatal(err)
	}
	g := autopilot.Goal{ID: "guide-goal", Title: "Write a guide", Project: "garden", Requires: []autopilot.Requirement{{Mission: "guide", Objective: "Draft a plan."}}}
	if _, err := r.submitGoal(g); err != nil {
		t.Fatal(err)
	}
	if err := r.replan(); err != nil {
		t.Fatal(err)
	}
	missions, _ := r.List()
	m := missions[0]
	item := scheduled{m.ID, m.workspace(), m.Actions[0]}
	if ok, err := r.claim(&item, "w1", r.now); err != nil || !ok {
		t.Fatal(ok, err)
	}
	calls := 0
	r.scheduler.Planner = func(ctx context.Context, req autopilot.PlanRequest) (autopilot.Proposal, error) {
		calls++
		p, err := autopilot.Plan(ctx, req)
		p.Usage = &autopilot.Usage{Tokens: 7}
		return p, err
	}
	// Lose the planner response after the child became durable.
	if receipt, err := r.scheduler.drivePlanner(context.Background(), item); err != nil || receipt.Status != Succeeded {
		t.Fatal(receipt, err)
	}
	r.open(t)
	r.tick(t)
	r.tick(t)
	v := r.status(t, autopilot.Scope{})
	attempts, _ := r.Attempts(AttemptFilter{})
	if calls != 1 || v.Today.Tokens != 7 || v.Mode != "paused" || len(attempts) != 1 || attempts[0].Outcome != OutcomeSucceeded {
		t.Fatal(calls, v, attempts)
	}
}
