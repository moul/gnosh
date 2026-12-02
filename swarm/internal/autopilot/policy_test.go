package autopilot

import (
	"testing"
	"time"
)

func TestForecastMatchesReplay(t *testing.T) {
	p := NewPolicy("garden")
	p.Limits.FailureWindow = 4
	p.Limits.FailurePercent = 75
	now := time.Date(2026, 1, 1, 23, 59, 59, 0, time.UTC)
	for i, failed := range []bool{false, true, true, true, false, false} {
		u := Usage{CostMicros: 10}
		forecast := p.GuardAfter("catalog", now, 0, failed, u)
		p.Finished("catalog", now, failed, u)
		got := p.Guard("catalog", now, 0)
		if (forecast == nil) != (got == nil) || (got != nil && *got != *forecast) {
			t.Fatalf("receipt %d: forecast %v, replay %v", i, forecast, got)
		}
		if (got != nil) != (i == 3 || i == 4) {
			t.Fatalf("receipt %d: %v", i, got)
		}
	}
	p.Limits.PerDay.CostMicros = 60
	if g := p.Guard("catalog", now, 0); g == nil || g.Key() != "project/garden" {
		t.Fatal(g)
	}
	now = now.Add(time.Second)
	if g := p.Guard("catalog", now, 0); g != nil {
		t.Fatal(g)
	}
	p.Limits.PerMission.CostMicros = 60
	if g := p.Guard("catalog", now, 0); g == nil || g.Key() != "mission/catalog" {
		t.Fatal(g)
	}
}
