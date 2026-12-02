// Package autopilot projects scheduling policy and planning decisions from the
// daemon's journal. The store serializes these decisions with worker claims.
package autopilot

import (
	"fmt"
	"math"
	"slices"
	"time"
)

type Scope struct {
	Project string `json:"project,omitempty"`
	Mission string `json:"mission,omitempty"`
}

func (s Scope) Key() string {
	if s.Mission != "" {
		return "mission/" + s.Mission
	}
	if s.Project != "" {
		return "project/" + s.Project
	}
	return "global"
}

type Control struct {
	Scope
	Mode   string `json:"mode"`
	Reason string `json:"reason"`
}

type Usage struct {
	Tokens     int64 `json:"tokens,omitempty"`
	CostMicros int64 `json:"cost_micros,omitempty"` // millionths of USD
}

func (u Usage) Valid() bool { return u.Tokens >= 0 && u.CostMicros >= 0 }

func add(a, b int64) int64 {
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

func (u Usage) plus(v Usage) Usage {
	return Usage{add(u.Tokens, v.Tokens), add(u.CostMicros, v.CostMicros)}
}

func (u Usage) exceeded(limit Usage) string {
	switch {
	case limit.Tokens > 0 && u.Tokens >= limit.Tokens:
		return fmt.Sprintf("token budget reached (%d of %d)", u.Tokens, limit.Tokens)
	case limit.CostMicros > 0 && u.CostMicros >= limit.CostMicros:
		return fmt.Sprintf("cost budget reached (%d of %d USD micros)", u.CostMicros, limit.CostMicros)
	}
	return ""
}

type Limits struct {
	MaxAttempts    int   `json:"max_attempts"` // per todo, across restarts
	PerMission     Usage `json:"per_mission"`
	PerDay         Usage `json:"per_day"` // UTC
	FailureWindow  int   `json:"failure_window"`
	FailurePercent int   `json:"failure_percent"`
}

func Defaults() Limits { return Limits{MaxAttempts: 20, FailureWindow: 8, FailurePercent: 75} }

func (l Limits) Valid() bool {
	return l.MaxAttempts >= 1 && l.MaxAttempts <= 20 && l.PerMission.Valid() && l.PerDay.Valid() &&
		l.FailureWindow >= 1 && l.FailureWindow <= 1000 && l.FailurePercent >= 1 && l.FailurePercent <= 100
}

type Policy struct {
	project      string
	Limits       Limits
	Controls     map[string]Control
	MissionUsage map[string]Usage
	DayUsage     map[string]Usage
	failures     []bool
}

func NewPolicy(project string) Policy {
	return Policy{project: project, Limits: Defaults(), Controls: map[string]Control{}, MissionUsage: map[string]Usage{}, DayUsage: map[string]Usage{}}
}

func (p *Policy) Set(c Control) {
	p.Controls[c.Key()] = c
	if c.Mission == "" && (c.Mode == "running" || c.Mode == "step") {
		p.failures = nil
	}
}

func (p *Policy) scopes(mission string) []Scope {
	scopes := []Scope{{Project: p.project}}
	if mission != "" {
		scopes = append(scopes, Scope{Mission: mission})
	}
	return scopes
}

func (p *Policy) Allows(mission string) bool {
	for _, s := range p.scopes(mission) {
		switch p.Controls[s.Key()].Mode {
		case "paused", "draining":
			return false
		}
	}
	return true
}

// Started consumes all applicable one-shot permissions as part of the durable
// claim itself. Replaying a claim after a restart consumes the same permissions.
func (p *Policy) Started(mission string) {
	for _, s := range p.scopes(mission) {
		if p.Controls[s.Key()].Mode == "step" {
			p.Set(Control{s, "paused", "Single step dispatched."})
		}
	}
}

func (p *Policy) Finished(mission string, at time.Time, failed bool, u Usage) {
	p.MissionUsage[mission] = p.MissionUsage[mission].plus(u)
	day := at.UTC().Format(time.DateOnly)
	p.DayUsage[day] = p.DayUsage[day].plus(u)
	p.failures = append(p.failures, failed)
	if len(p.failures) > 1000 {
		p.failures = p.failures[len(p.failures)-1000:]
	}
}

func (p *Policy) Guard(mission string, now time.Time, attempts int) *Control {
	day := now.UTC().Format(time.DateOnly)
	return p.check(mission, day, attempts, p.DayUsage[day], p.MissionUsage[mission], p.failures)
}

// GuardAfter evaluates an uncommitted terminal receipt. The caller can append
// the decision and the receipt in one transaction without mutating the ledger.
func (p *Policy) GuardAfter(mission string, now time.Time, attempts int, failed bool, u Usage) *Control {
	day := now.UTC().Format(time.DateOnly)
	window := p.failures
	if n := p.Limits.FailureWindow - 1; len(window) > n {
		window = window[len(window)-n:]
	}
	return p.check(mission, day, attempts, p.DayUsage[day].plus(u), p.MissionUsage[mission].plus(u), append(slices.Clip(window), failed))
}
func (p *Policy) check(mission, day string, attempts int, daily, total Usage, failures []bool) *Control {
	if r := daily.exceeded(p.Limits.PerDay); r != "" {
		return &Control{Scope{Project: p.project}, "paused", "UTC day " + day + ": " + r}
	}
	w := p.Limits.FailureWindow
	if len(failures) >= w {
		bad := 0
		for _, failed := range failures[len(failures)-w:] {
			if failed {
				bad++
			}
		}
		if bad*100 >= w*p.Limits.FailurePercent {
			return &Control{Scope{Project: p.project}, "paused", fmt.Sprintf("%d of the last %d attempts failed.", bad, w)}
		}
	}
	scope := Scope{Mission: mission}
	if r := total.exceeded(p.Limits.PerMission); r != "" {
		return &Control{scope, "paused", r}
	}
	if attempts >= p.Limits.MaxAttempts {
		return &Control{scope, "paused", fmt.Sprintf("Todo reached the limit of %d attempts.", p.Limits.MaxAttempts)}
	}
	return nil
}

// Effective is the state that applies to this target after considering all
// ancestors. An outstanding step cannot override a paused ancestor.
func (p *Policy) Effective(mission string) Control {
	current := Control{Mode: "running", Reason: "Autopilot is enabled."}
	for _, s := range p.scopes(mission) {
		c := p.Controls[s.Key()]
		switch c.Mode {
		case "step":
			if current.Mode == "running" {
				current = c
			}
		case "paused", "draining":
			current = c
		}
	}
	return current
}

func CommandMode(verb string) string {
	switch verb {
	case "pause":
		return "paused"
	case "resume":
		return "running"
	case "step":
		return "step"
	case "drain":
		return "draining"
	}
	return ""
}
