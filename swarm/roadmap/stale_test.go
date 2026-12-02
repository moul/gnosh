package roadmap_test

import (
	"slices"
	"testing"

	"github.com/gnosh-ai/gnosh/swarm/roadmap"
)

func TestStaleMemCannotUnblockOrRelaunch(t *testing.T) {
	plan, mem := example(t)
	mem.Projects[0].Stale = true
	v := project(t, plan, mem)
	engineering, launch := v.Operations.Missions[0], v.Operations.Missions[1]
	if engineering.Root.State != roadmap.Unknown || engineering.Cursor != "" ||
		!slices.Equal(launch.BlockedBy, []string{"mission-engineering"}) ||
		v.Product[1].DoneActions != 0 || v.Operations.Relaunches[0].State != roadmap.RelaunchAwaitingTarget {
		t.Fatalf("stale engineering data influenced decisions: %+v", v)
	}
	key := v.Operations.Relaunches[0].RelaunchKey
	if _, err := plan.AcceptRelaunch(mem, key); err == nil {
		t.Fatal("accepted a relaunch using a stale done root")
	}
	mem.Projects[0].Stale = false
	mem.Projects[0].Cursor = "18"
	if _, err := plan.AcceptRelaunch(mem, key); err != nil {
		t.Fatalf("fresh completed target did not recover: %v", err)
	}
}
