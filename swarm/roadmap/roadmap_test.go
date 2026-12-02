package roadmap_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gnosh-ai/gnosh/swarm/roadmap"
)

func exampleBytes(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("examples", "release", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func example(t *testing.T) (roadmap.Roadmap, roadmap.MemRead) {
	t.Helper()
	plan, err := roadmap.DecodeRoadmap(bytes.NewReader(exampleBytes(t, "roadmap.json")))
	if err != nil {
		t.Fatal(err)
	}
	mem, err := roadmap.DecodeMem(bytes.NewReader(exampleBytes(t, "mem.json")))
	if err != nil {
		t.Fatal(err)
	}
	return plan, mem
}

func project(t *testing.T, plan roadmap.Roadmap, mem roadmap.MemRead) roadmap.Views {
	t.Helper()
	v, err := roadmap.Project(plan, mem)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestOneActionContributesToTwoGoals(t *testing.T) {
	plan, mem := example(t)
	v := project(t, plan, mem)
	const shared = "action-verify-fixture"
	for _, g := range v.Product {
		if !slices.Contains(g.ActionIDs, shared) || !slices.Contains(g.MissionIDs, "mission-engineering") {
			t.Fatalf("shared action missing from goal %s: %+v", g.GoalID, g)
		}
	}
	if len(v.Product) != 2 || v.Product[0].DoneActions != 2 || v.Product[1].DoneActions != 1 {
		t.Fatalf("wrong progress per goal: %+v", v.Product)
	}
	design := v.Technical.Missions[0]
	run := v.Operations.Missions[0]
	if !slices.Equal(design.ActionIDs, []string{shared}) || len(run.Actions) != 1 || run.Actions[0].ActionID != shared {
		t.Fatalf("wrong technical or operations identity: %+v %+v", design, run)
	}
	if run.Actions[0].Todo.ID != "engineering/nested/verify" || run.Actions[0].Todo.State != roadmap.Done {
		t.Fatalf("wrong mem join: %+v", run.Actions[0])
	}
	// The same change in mem is visible to both goals without writing either goal.
	mem.Projects[0].Todos[1].State = roadmap.Held
	mem.Projects[0].Todos[1].Holder = "worker-2"
	v = project(t, plan, mem)
	if v.Product[0].DoneActions != 1 || v.Product[1].DoneActions != 0 || v.Operations.Missions[0].Actions[0].Todo.Holder != "worker-2" {
		t.Fatalf("mem change lost in the projections: %+v", v)
	}
}

func TestMissionBlockUsesThePrerequisiteRoot(t *testing.T) {
	plan, mem := example(t)
	for _, state := range []roadmap.TodoState{roadmap.Open, roadmap.Held, roadmap.Waiting, roadmap.Dropped, roadmap.Unknown, roadmap.Done} {
		t.Run(string(state), func(t *testing.T) {
			mem.Projects[0].Todos[0].State = state
			v := project(t, plan, mem)
			want := []string{"mission-engineering"}
			if !slices.Equal(v.Technical.Missions[1].PrerequisiteIDs, want) {
				t.Fatal("declared engineering -> launch edge was lost")
			}
			if state == roadmap.Done {
				want = nil
			}
			if got := v.Operations.Missions[1].BlockedBy; !slices.Equal(got, want) {
				t.Fatalf("got blockers %v, want %v", got, want)
			}
		})
	}
	// Bind the second project to the same local path names as the first.
	// Removing engineering's read must not pick up launch's root by accident.
	plan.Missions[1].RootTodo = "engineering"
	plan.Actions[1].Todo = "engineering/rehearse"
	plan.Actions[2].Todo = "engineering/announce"
	mem.Projects = mem.Projects[1:]
	mem.Projects[0].Todos[0] = roadmap.Todo{ID: "engineering", State: roadmap.Done}
	v := project(t, plan, mem)
	if v.Operations.Missions[0].Root.State != roadmap.Unknown || !slices.Equal(v.Operations.Missions[1].BlockedBy, []string{"mission-engineering"}) {
		t.Fatalf("missing project allowed dependent mission: %+v", v.Operations.Missions)
	}
}

func TestOnlyBlockingEdgesMustBeAcyclic(t *testing.T) {
	plan, _ := example(t)
	plan.Missions = append(plan.Missions, roadmap.Mission{ID: "mission-docs", Title: "Document release", Project: "docs", RootTodo: "docs"})
	plan.Blocks = append(plan.Blocks, roadmap.Block{PrerequisiteID: "mission-launch", DependentID: "mission-docs"})
	if err := plan.Validate(); err != nil {
		t.Fatalf("valid DAG with a backward execution rule: %v", err)
	}
	for _, edge := range []roadmap.Block{
		{PrerequisiteID: "mission-docs", DependentID: "mission-engineering"},
		{PrerequisiteID: "mission-docs", DependentID: "mission-docs"},
	} {
		cyclic := plan
		cyclic.Blocks = append(slices.Clone(plan.Blocks), edge)
		if err := cyclic.Validate(); err == nil || !strings.Contains(err.Error(), "cycle") {
			t.Fatalf("blocking cycle accepted or misdiagnosed: %v", err)
		}
	}
}

func TestObservationInvalidatesAndRelaunchesOnce(t *testing.T) {
	plan, mem := example(t)
	before := plan
	before.Observations, before.Evidence = nil, nil
	v := project(t, before, mem)
	if v.Technical.Missions[0].Hypotheses[0].State != "untested" || len(v.Operations.Relaunches) != 0 {
		t.Fatalf("invalidation happened before observation: %+v", v)
	}
	// Two invalidated assumptions can point at the same target for one observation.
	h := roadmap.Hypothesis{ID: "hyp-coverage", MissionID: "mission-launch", Statement: "Rehearsal covers v1."}
	plan.Hypotheses = append(plan.Hypotheses, h)
	plan.OnInvalidation = append(plan.OnInvalidation, roadmap.RelaunchRule{HypothesisID: h.ID, MissionID: "mission-engineering"})
	plan.Observations[0].Invalidates = append(plan.Observations[0].Invalidates, h.ID)
	v = project(t, plan, mem)
	key := roadmap.RelaunchKey{ObservationID: "obs-v1-loss", MissionID: "mission-engineering"}
	if !slices.Equal(v.Operations.Relaunches, []roadmap.Relaunch{{RelaunchKey: key, State: roadmap.RelaunchReady}}) {
		t.Fatalf("wrong relaunches: %+v", v.Operations.Relaunches)
	}
	assessment := v.Technical.Missions[0].Hypotheses[0]
	trace := v.Operations.Observations[0]
	if assessment.State != "invalidated" || !slices.Equal(assessment.InvalidatedBy, []string{trace.ID}) ||
		!slices.Equal(trace.EvidenceIDs, []string{"proof-v1-rehearsal"}) || trace.ActionID != "action-rehearse" {
		t.Fatalf("lost observation or proof: %+v %+v", assessment, trace)
	}
	// Persist and reload the planning receipt before retrying against changed mem.
	accepted, err := plan.AcceptRelaunch(mem, key)
	if err != nil || len(plan.Accepted) != 0 || !slices.Equal(accepted.Accepted, []roadmap.RelaunchKey{key}) {
		t.Fatalf("accept: %+v %v", accepted.Accepted, err)
	}
	data, err := json.Marshal(accepted)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := roadmap.DecodeRoadmap(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	v = project(t, restored, mem)
	if v.Operations.Missions[0].Root.State != roadmap.Done || v.Operations.Relaunches[0].State != roadmap.RelaunchAccepted {
		t.Fatal("the planning receipt fabricated a mem write")
	}
	mem.Projects[0].Cursor = "18"
	mem.Projects[0].Todos[0] = roadmap.Todo{ID: "engineering", State: roadmap.Held, Holder: "worker-2"}
	retried, err := restored.AcceptRelaunch(mem, key)
	if err != nil || !reflect.DeepEqual(retried, restored) {
		t.Fatalf("accept after redelivery changed the decision: %v", err)
	}
	v = project(t, retried, mem)
	if v.Operations.Missions[0].Root.Holder != "worker-2" || len(v.Operations.Missions[1].BlockedBy) != 1 {
		t.Fatal("the reopened mem root did not block the dependent mission")
	}
	obs := plan.Observations[0]
	obs.ID = "obs-second-rehearsal"
	restored.Observations = append(restored.Observations, obs)
	v = project(t, restored, mem)
	if len(v.Operations.Relaunches) != 2 || v.Operations.Relaunches[1].State != roadmap.RelaunchAwaitingTarget {
		t.Fatalf("a distinct event lost its own intent: %+v", v.Operations.Relaunches)
	}
}

func TestUnavailableOrBlockedTargetCannotAccept(t *testing.T) {
	plan, mem := example(t)
	empty := roadmap.MemRead{Schema: roadmap.MemVersion}
	key := roadmap.RelaunchKey{ObservationID: "obs-v1-loss", MissionID: "mission-engineering"}
	v := project(t, plan, empty)
	if v.Operations.Relaunches[0].State != roadmap.RelaunchAwaitingTarget || v.Product[0].DoneActions != 0 {
		t.Fatal("missing mem guessed an execution result")
	}
	if _, err := plan.AcceptRelaunch(empty, key); err == nil {
		t.Fatal("accepted a relaunch with no target read")
	}
	// A forward feedback rule may point to a completed target with an unfinished prerequisite.
	plan.OnInvalidation[0].MissionID = "mission-launch"
	key.MissionID = "mission-launch"
	mem.Projects[0].Todos[0].State = roadmap.Dropped
	mem.Projects[1].Todos[0].State = roadmap.Done
	v = project(t, plan, mem)
	if v.Operations.Relaunches[0].State != roadmap.RelaunchBlocked {
		t.Fatal("feedback bypassed a hard dependency")
	}
	if got, err := plan.AcceptRelaunch(mem, key); err == nil || len(got.Accepted) != 0 {
		t.Fatal("a blocked acceptance changed the plan")
	}
}

func TestPublishedExampleMatchesProjectionsAndEvidence(t *testing.T) {
	plan, mem := example(t)
	v := project(t, plan, mem)
	got, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(append(got, '\n'), exampleBytes(t, "views.json")) {
		t.Fatal("published views diverge from Project")
	}
	for _, e := range plan.Evidence {
		sum := sha256.Sum256(exampleBytes(t, e.URI))
		if hex.EncodeToString(sum[:]) != e.SHA256 {
			t.Fatalf("artifact changed for %s", e.ID)
		}
	}
}

func TestInvalidReferencesAndBindings(t *testing.T) {
	cases := map[string]func(*roadmap.Roadmap){
		"wrong edge kind":     func(p *roadmap.Roadmap) { p.Blocks[0].DependentID = p.Goals[0].ID },
		"duplicate block":     func(p *roadmap.Roadmap) { p.Blocks = append(p.Blocks, p.Blocks[0]) },
		"repeated goal":       func(p *roadmap.Roadmap) { p.Actions[0].GoalIDs[1] = p.Goals[0].ID },
		"duplicate global ID": func(p *roadmap.Roadmap) { p.Evidence[0].ID = p.Goals[0].ID },
		"unknown hypothesis":  func(p *roadmap.Roadmap) { p.Observations[0].Invalidates[0] = "absent" },
		"missing observation": func(p *roadmap.Roadmap) { p.Evidence[0].ObservationID = "absent" },
		"invalid digest":      func(p *roadmap.Roadmap) { p.Evidence[0].SHA256 = "truncated" },
		"duplicate project":   func(p *roadmap.Roadmap) { p.Missions[1].Project = p.Missions[0].Project },
		"outside root":        func(p *roadmap.Roadmap) { p.Actions[0].Todo = "elsewhere/verify" },
		"duplicate binding":   func(p *roadmap.Roadmap) { p.Actions[1].Todo = p.Actions[2].Todo },
		"unknown receipt": func(p *roadmap.Roadmap) {
			p.Accepted = []roadmap.RelaunchKey{{ObservationID: "absent", MissionID: "mission-launch"}}
		},
	}
	for name, modify := range cases {
		t.Run(name, func(t *testing.T) {
			p, _ := example(t)
			modify(&p)
			if err := p.Validate(); err == nil {
				t.Fatal("accepted invalid graph")
			}
		})
	}
}

func TestWireBoundaries(t *testing.T) {
	plan := string(exampleBytes(t, "roadmap.json"))
	for _, bad := range []string{
		plan + "{}",
		strings.Replace(plan, roadmap.RoadmapVersion, "future", 1),
		strings.Replace(plan, `"root_todo":`, `"state":"done","root_todo":`, 1),
	} {
		if _, err := roadmap.DecodeRoadmap(strings.NewReader(bad)); err == nil {
			t.Fatal("accepted malformed, unversioned or mixed-authority roadmap")
		}
	}
	p, m := example(t)
	m.Projects[0].Todos = append(m.Projects[0].Todos, m.Projects[0].Todos[0])
	if _, err := roadmap.Project(p, m); err == nil {
		t.Fatal("accepted two values for the same project-local todo")
	}
}
