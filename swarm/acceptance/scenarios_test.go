package acceptance

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

func branchSpec() swarm.Definition {
	d := swarm.Definition{Actions: []swarm.ActionSpec{{ID: "brief", Kind: "input"}}}
	for _, id := range []string{"left", "right"} {
		d.Actions = append(d.Actions, swarm.ActionSpec{ID: id, Kind: "gnosh", DependsOn: []string{"brief"}, Prompt: "Reply with exactly: completed branches/" + id})
	}
	return d
}

func TestRestart(t *testing.T) {
	l := newLab(t, "swarmsim", 2)
	l.env = append(l.env, "SWARM_SIM_MANUAL=1")
	restartScenario(t, l, func() {}, func(a swarm.Action) {
		must(t, os.WriteFile(filepath.Join(l.store(), "control", "branches", a.RunKey, "release"), nil, 0600))
	}, func([]swarm.Action) {})
}

func restartScenario(t *testing.T, l *lab, working func(), release func(swarm.Action), count func([]swarm.Action)) {
	t.Helper()
	l.start()
	path := "/v1/missions/branches"
	d := branchSpec()
	m := l.mission("PUT", path, d, 201)
	replay := l.mission("PUT", path, d, 200)
	if m.Revision != replay.Revision {
		t.Fatal("definition replay advanced the revision")
	}
	for _, a := range replay.Actions {
		if a.Status != swarm.Pending || a.RunKey != "" {
			t.Fatalf("action ran before shared input: %+v", a)
		}
	}
	input := l.mission("PUT", path+"/inputs/brief", map[string]string{"text": "approved synthetic brief"}, 200)
	if input.Actions[0].Proof == nil {
		t.Fatal("missing input receipt")
	}
	m = l.until("branches", "both branch sessions running", func(m swarm.Mission) bool {
		return m.Actions[1].Status == swarm.Running && m.Actions[2].Status == swarm.Running
	})
	left, right := m.Actions[1], m.Actions[2]
	if left.SessionID == right.SessionID || left.RunKey == right.RunKey || left.Started <= input.Actions[0].Ended || right.Started <= input.Actions[0].Ended {
		t.Fatalf("invalid branch bindings or prerequisite order: %+v", m)
	}
	working()
	for _, a := range []swarm.Action{left, right} {
		r, err := l.inspect(m.ID, a)
		must(t, err)
		if r.Status != swarm.Running || r.ID != a.SessionID {
			t.Fatalf("engine did not witness active session: %+v", r)
		}
	}
	oldPID := l.proc.Process.Pid
	l.stop(true)
	release(right)
	wait(t, "right result while daemon is down", func() (bool, string) {
		r, err := l.inspect(m.ID, right)
		return err == nil && r.Status == swarm.Succeeded && r.ID == right.SessionID && r.Text == "completed branches/right", fmt.Sprint(r, err)
	})
	r, err := l.inspect(m.ID, left)
	must(t, err)
	if r.Status != swarm.Running || r.ID != left.SessionID {
		t.Fatal("left session did not survive daemon death", r)
	}
	l.start()
	newPID := l.proc.Process.Pid
	m = l.until("branches", "right attached and left still running", func(m swarm.Mission) bool {
		return m.Actions[1].Status == swarm.Running && m.Actions[2].Status == swarm.Succeeded
	})
	release(left)
	m = l.until("branches", "both results attached", func(m swarm.Mission) bool { return m.Status == swarm.Succeeded })
	for i, a := range []swarm.Action{left, right} {
		final := m.Actions[i+1]
		want := "completed branches/" + a.ID
		if final.RunKey != a.RunKey || final.SessionID != a.SessionID || final.Proof == nil || final.Proof.Text != want || final.Proof.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(want))) {
			t.Fatalf("wrong receipt attached to %s: %+v", a.ID, final)
		}
	}
	if m.Actions[2].Ended >= m.Actions[1].Ended {
		t.Fatal("out-of-order completion was lost")
	}
	count(m.Actions[1:])
	t.Logf("%s: swarmd %d SIGKILL -> %d; right %s finished during downtime; left %s still working on restart; both original sessions supplied their own results", filepath.Base(l.driver), oldPID, newPID, right.SessionID, left.SessionID)
}

func prototype() swarm.Definition {
	var d swarm.Definition
	var engineering, product []string
	for i := 0; i < 16; i++ {
		build := fmt.Sprintf("engineering/build-%02d", i)
		verify := fmt.Sprintf("engineering/verify-%02d", i)
		release := fmt.Sprintf("product/release-%02d", i)
		d.Actions = append(d.Actions, swarm.ActionSpec{ID: build, Kind: "gnosh", Prompt: "Build fixture"}, swarm.ActionSpec{ID: verify, Kind: "gnosh", DependsOn: []string{build}, Prompt: "Verify fixture"}, swarm.ActionSpec{ID: release, Kind: "gnosh", DependsOn: []string{verify}, Priority: 80, Prompt: "Release fixture"})
		engineering = append(engineering, build, verify)
		product = append(product, release)
	}
	d.Actions = append(d.Actions, swarm.ActionSpec{ID: "engineering", Kind: "gnosh", DependsOn: engineering, Prompt: "Close engineering frame"}, swarm.ActionSpec{ID: "product", Kind: "gnosh", DependsOn: product, Priority: 80, Prompt: "Close product frame"})
	return d
}

func TestPrototype50(t *testing.T) {
	l := newLab(t, "swarmsim", 8)
	l.start()
	l.mission("PUT", "/v1/missions/overnight", prototype(), 201)
	m := l.until("overnight", "all 50 todos", func(m swarm.Mission) bool { return m.Status == swarm.Succeeded })
	type transition struct {
		revision uint64
		delta    int
	}
	var events []transition
	actions := map[string]swarm.Action{}
	sessions, keys := map[string]bool{}, map[string]bool{}
	for _, a := range m.Actions {
		if a.Status != swarm.Succeeded || a.Started == 0 || a.Ended <= a.Started || a.Proof == nil || a.Proof.Text != "completed overnight/"+a.ID || sessions[a.SessionID] || keys[a.RunKey] {
			t.Fatalf("missing or duplicate receipt: %+v", a)
		}
		actions[a.ID], sessions[a.SessionID], keys[a.RunKey] = a, true, true
		events = append(events, transition{a.Started, 1}, transition{a.Ended, -1})
	}
	if len(actions) != 50 {
		t.Fatalf("expected 50 todos, got %d", len(actions))
	}
	for _, a := range m.Actions {
		for _, id := range a.DependsOn {
			if actions[id].Ended >= a.Started {
				t.Fatalf("%s started before %s completed", a.ID, id)
			}
		}
	}
	// Check the source scenario independently of the dependency generator.
	for i := 0; i < 16; i++ {
		b := actions[fmt.Sprintf("engineering/build-%02d", i)]
		v := actions[fmt.Sprintf("engineering/verify-%02d", i)]
		r := actions[fmt.Sprintf("product/release-%02d", i)]
		if b.Ended >= v.Started || v.Ended >= r.Started || v.Ended >= actions["engineering"].Started || r.Ended >= actions["product"].Started {
			t.Fatalf("broken cross-frame chain %02d", i)
		}
	}
	sort.Slice(events, func(i, j int) bool { return events[i].revision < events[j].revision })
	active, peak := 0, 0
	for _, e := range events {
		active += e.delta
		peak = max(peak, active)
	}
	if peak != 8 || active != 0 {
		t.Fatalf("invalid occupancy: peak %d, final %d", peak, active)
	}
	t.Logf("%d unique receipts, 16 build/verify/release paths, 2 frame closures, peak %d active sessions", len(actions), peak)
}
