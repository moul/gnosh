package swarm

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
	"github.com/gnosh-ai/gnosh/swarm/internal/runlog"
)

type Scheduler struct {
	pollWork    bool // active sessions or outstanding retry timers; owned by Run
	Store       *Store
	Engine      Engine
	Planner     autopilot.Planner
	Workers     int
	Poll        time.Duration
	CallTimeout time.Duration
	Wake        chan struct{}
	Insight     *Insight // optional: heartbeat and log lines
}

func (s *Scheduler) logf(level, mission, action, session, format string, args ...any) {
	if s.Insight != nil {
		s.Insight.Log.Logf(level, "driver", mission, action, session, format, args...)
	}
}

func (s *Scheduler) Notify() {
	select {
	case s.Wake <- struct{}{}:
	default:
	}
}

func (s *Scheduler) Run(ctx context.Context) error {
	ticker := time.NewTicker(s.Poll)
	defer ticker.Stop()
	run := true
	for ctx.Err() == nil {
		changed := s.Store.global.Changes()
		if run {
			if err := s.step(ctx); err != nil {
				return err
			}
		}
		if s.Insight != nil {
			s.Insight.Beat(time.Now())
		}
		run = true
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			run = s.pollWork
		case <-changed:
		case <-s.Store.changed:
		case <-s.Wake:
		}
	}
	return nil
}

type scheduled struct {
	mission string
	project string
	action  Action
}

func (s *Scheduler) step(ctx context.Context) error {
	if err := s.Store.replan(); err != nil {
		return err
	}
	s.pollWork = false
	missions, err := s.Store.List()
	if err != nil {
		return err
	}
	var active, ready []scheduled
	now := s.Store.now().UTC()
	for _, m := range missions {
		states := actionStates(m)
		for _, a := range m.Actions {
			item := scheduled{m.ID, m.workspace(), a}
			switch a.Status {
			case Starting, Running:
				active = append(active, item)
			case Pending:
				canRun, bad := prerequisites(a, states)
				if bad != "" {
					_, err := s.Store.change(m.ID, a.ID, func(next *Action, v Mission) (bool, error) {
						if next.Status != Pending {
							return false, nil
						}
						next.Status = Blocked
						next.Error = "prerequisite " + bad + " did not succeed"
						next.Ended = v.Revision
						return true, nil
					})
					if err != nil {
						return err
					}
				} else if canRun && (a.Kind == "gnosh" || a.Kind == "planner") {
					if a.NextAt != nil && now.Before(*a.NextAt) {
						s.pollWork = true
					} else {
						ready = append(ready, item)
					}
				}
			}
		}
	}
	// An attempt past its policy's timeout ends here; its engine session is
	// abandoned, and a late receipt cannot land because the run key moves on.
	live := active[:0]
	for _, item := range active {
		p := item.action.Retry.Effective()
		if p.TimeoutSeconds > 0 && item.action.StartedAt != nil && now.Sub(*item.action.StartedAt).Seconds() > p.TimeoutSeconds {
			s.logf("warn", item.mission, item.action.ID, item.action.SessionID, "attempt %d timed out after %gs", item.action.Attempt, p.TimeoutSeconds)
			if _, err := s.Store.change(item.mission, item.action.ID, func(next *Action, m Mission) (bool, error) {
				if next.RunKey != item.action.RunKey || (next.Status != Starting && next.Status != Running) {
					return false, nil
				}
				if err := runlog.SealTimeout(filepath.Join(s.Store.Control(m.ID), next.RunKey)); err != nil {
					return false, err
				}
				endAttempt(next, m, now, OutcomeTimedOut, fmt.Sprintf("attempt %d timed out after %gs", next.Attempt, p.TimeoutSeconds), nil, nil)
				return true, nil
			}); err != nil {
				return err
			}
			continue
		}
		live = append(live, item)
	}
	active = live
	sort.SliceStable(ready, func(i, j int) bool { return ready[i].action.Priority > ready[j].action.Priority })
	busy := map[string]bool{}
	for _, item := range active {
		busy[item.action.Worker] = true
	}
	for _, item := range ready {
		if len(active) >= s.Workers {
			break
		}
		worker := ""
		if pool, ok := s.Engine.(Pool); ok {
			if worker = pool.Idle(busy); worker == "" {
				break
			}
		}
		for n := 1; worker == ""; n++ {
			if w := fmt.Sprintf("w%d", n); !busy[w] {
				worker = w
			}
		}
		claimed, err := s.Store.claim(&item, worker, now)
		if err != nil {
			return err
		}
		if claimed {
			busy[worker] = true
			active = append(active, item)
		}
	}
	s.pollWork = s.pollWork || len(active) > 0
	// The engine may need time to accept a session. Independent branches
	// can launch together, and no store lock spans an external process.
	var wg sync.WaitGroup
	errs := make(chan error, len(active))
	seats := make(chan struct{}, s.Workers)
	for _, item := range active {
		seats <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-seats }()
			if err := s.reconcile(ctx, item); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		return err
	}
	return nil
}

func (s *Scheduler) reconcile(ctx context.Context, item scheduled) error {
	a := item.action
	job := Job{Key: a.RunKey, Mission: item.mission, Action: a.ID, Project: s.Store.Project(item.project), Control: s.Store.Control(item.mission), Prompt: a.Prompt, SessionID: a.SessionID, Attempt: a.Attempt, Worker: a.Worker}
	verb := "inspect"
	if a.Status == Starting {
		verb = "ensure"
	}
	call, cancel := context.WithTimeout(ctx, s.CallTimeout)
	defer cancel()
	var report Report
	var callErr error
	if a.Kind == "planner" {
		report, callErr = s.drivePlanner(call, item)
	} else {
		report, callErr = s.Engine.Call(call, verb, job)
	}
	if ctx.Err() != nil {
		return nil
	}
	if callErr == nil {
		callErr = report.validate(job)
	}
	if callErr != nil {
		s.logf("warn", item.mission, a.ID, a.SessionID, "%s %s: %v", verb, a.RunKey, callErr)
	} else if verb == "ensure" {
		s.logf("info", item.mission, a.ID, report.ID, "ensure %s: session %s is %s", a.RunKey, report.ID, report.Status)
	}
	_, err := s.Store.change(item.mission, a.ID, func(next *Action, m Mission) (bool, error) {
		if next.RunKey != job.Key || next.Status != a.Status {
			return false, nil
		}
		if callErr == nil && slices.ContainsFunc(m.Actions, func(other Action) bool {
			return other.ID != a.ID && other.SessionID == report.ID && other.SessionID != ""
		}) {
			callErr = fmt.Errorf("session %q is already attached to another action in this mission", report.ID)
		}
		if callErr != nil {
			message := callErr.Error()
			if next.Error == message {
				return false, nil
			}
			next.Error = message
			return true, nil
		}
		if next.Status == report.Status && next.SessionID == report.ID && next.Error == "" {
			return false, nil
		}
		next.SessionID = report.ID
		if report.EngineVersion != "" {
			next.EngineVersion = report.EngineVersion
		}
		if report.Model != "" {
			next.Model = report.Model
		}
		if report.Status == Succeeded || report.Status == Failed {
			next.Usage = report.Usage
		}
		switch report.Status {
		case Succeeded:
			next.Status, next.Error = Succeeded, ""
			next.Proof = proof(report.Text)
			next.Ended = m.Revision
			next.Outcome, next.ExitCode, next.Output = OutcomeSucceeded, report.ExitCode, bounded(report.Output, report.Text)
		case Failed:
			outcome := OutcomeFailed
			if report.Outcome == OutcomeCancelled || report.Outcome == OutcomeTimedOut {
				outcome = report.Outcome
			}
			if outcome == OutcomeTimedOut {
				if err := runlog.SealTimeout(filepath.Join(job.Control, next.RunKey)); err != nil {
					return false, err
				}
			}
			endAttempt(next, m, s.Store.now().UTC(), outcome, report.Error, report.ExitCode, report.Output)
		default:
			next.Status, next.Error = report.Status, report.Error
		}
		return true, nil
	})
	return err
}

// endAttempt closes a failed, cancelled or timed-out attempt: back to
// pending with a backoff while the policy allows another attempt (a
// cancelled one is never retried), failed otherwise.
func endAttempt(a *Action, m Mission, now time.Time, outcome, message string, exit *int, out *Output) {
	p := a.Retry.Effective()
	a.Outcome, a.Error, a.ExitCode, a.Output, a.Ended = outcome, message, exit, bounded(out, ""), m.Revision
	if outcome != OutcomeCancelled && a.Attempt < p.MaxAttempts {
		next := now.Add(p.Delay(a.Attempt))
		a.Status, a.NextAt = Pending, &next
		return
	}
	a.Status, a.NextAt = Failed, nil
}
