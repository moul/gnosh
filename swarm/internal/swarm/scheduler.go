package swarm

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"
)

type Scheduler struct {
	Store       *Store
	Engine      Engine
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
	for ctx.Err() == nil {
		if err := s.step(ctx); err != nil {
			return err
		}
		if s.Insight != nil {
			s.Insight.Beat(time.Now())
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		case <-s.Wake:
		}
	}
	return nil
}

type scheduled struct {
	mission string
	action  Action
}

func (s *Scheduler) step(ctx context.Context) error {
	missions, err := s.Store.List()
	if err != nil {
		return err
	}
	var active, ready []scheduled
	for _, m := range missions {
		states := actionStates(m)
		for _, a := range m.Actions {
			item := scheduled{m.ID, a}
			switch a.Status {
			case Starting, Running:
				active = append(active, item)
			case Pending:
				canRun, bad := prerequisites(a, states)
				if bad != "" {
					_, err := s.Store.change(m.ID, a.ID, func(next *Action, v Mission) (bool, error) {
						next.Status = Blocked
						next.Error = "prerequisite " + bad + " did not succeed"
						next.Ended = v.Revision
						return true, nil
					})
					if err != nil {
						return err
					}
				} else if canRun && a.Kind == "gnosh" {
					ready = append(ready, item)
				}
			}
		}
	}
	sort.SliceStable(ready, func(i, j int) bool { return ready[i].action.Priority > ready[j].action.Priority })
	for _, item := range ready {
		if len(active) >= s.Workers {
			break
		}
		_, err := s.Store.change(item.mission, item.action.ID, func(a *Action, m Mission) (bool, error) {
			a.RunKey = newRunKey()
			a.Started = m.Revision
			a.Status = Starting
			item.action = *a
			return true, nil
		})
		if err != nil {
			return err
		}
		active = append(active, item)
	}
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
	job := Job{Key: a.RunKey, Mission: item.mission, Action: a.ID, Project: s.Store.Project(item.mission), Control: s.Store.Control(item.mission), Prompt: a.Prompt, SessionID: a.SessionID}
	verb := "inspect"
	if a.Status == Starting {
		verb = "ensure"
	}
	call, cancel := context.WithTimeout(ctx, s.CallTimeout)
	defer cancel()
	report, callErr := s.Engine.Call(call, verb, job)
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
		next.Status = report.Status
		next.Error = report.Error
		switch report.Status {
		case Succeeded:
			next.Proof = proof(report.Text)
			next.Ended = m.Revision
		case Failed:
			next.Ended = m.Revision
		}
		return true, nil
	})
	return err
}
