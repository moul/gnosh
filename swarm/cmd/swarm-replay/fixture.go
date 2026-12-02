// Package main exercises cross-machine ownership of one externally executed Swarm action.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const missionID = "release-demo"
const actionID = "verify-sum"
const missionPath = "/replay/v1/missions/" + missionID + "/"
const actionPath = "actions/" + actionID + "/"

// Proof is calculated in the guest. The two workers can produce identical
// totals. The grant, rather than the content of that total, determines authority.
type Proof struct {
	ID      string `json:"id"`
	Through int    `json:"through"`
	Total   int    `json:"total"`
}

type Event struct {
	Revision  int        `json:"revision"`
	At        time.Time  `json:"at"`
	Kind      string     `json:"kind"`
	Mission   string     `json:"mission_id"`
	Action    string     `json:"action_id,omitempty"`
	Worker    string     `json:"worker_id,omitempty"`
	Boot      string     `json:"boot_id,omitempty"`
	Attempt   int        `json:"attempt,omitempty"`
	Until     *time.Time `json:"lease_until,omitempty"`
	Proof     *Proof     `json:"proof,omitempty"`
	Reason    string     `json:"reason,omitempty"`
	Canonical string     `json:"canonical_result_id,omitempty"`
}

type Command struct {
	Worker  string `json:"worker_id"`
	Boot    string `json:"boot_id"`
	Attempt int    `json:"attempt,omitempty"`
	Proof   *Proof `json:"proof,omitempty"`
}

// This one-action fixture defines only the provisional multi-host operations.
// Every mutation and its expiration check run under the same lock.
type fixture struct {
	mu      sync.Mutex
	ttl     time.Duration
	events  []Event
	members map[string]Event
	grants  []Event
	active  int
	winner  string
	results map[string]Event
	record  func(Event) error
	native  native
	fault   error
}

func newFixture(ttl time.Duration, now time.Time, record func(Event) error) *fixture {
	f := &fixture{ttl: ttl, members: map[string]Event{}, results: map[string]Event{}, record: record}
	f.add(now, Event{Kind: "mission.opened", Action: actionID})
	return f
}

func (f *fixture) add(now time.Time, e Event) Event {
	e.Revision = len(f.events) + 1
	e.At = now.UTC()
	e.Mission = missionID
	if f.fault == nil {
		f.fault = f.record(e)
	}
	f.events = append(f.events, e)
	return e
}

func (f *fixture) expire(now time.Time) {
	if f.active == 0 {
		return
	}
	g := f.grants[f.active-1]
	if now.Before(*g.Until) {
		return
	}
	f.add(now, Event{Kind: "lease.expired", Action: actionID, Worker: g.Worker, Attempt: g.Attempt, Until: g.Until, Reason: "daemon_deadline_reached"})
	f.active = 0
}

type refusal struct {
	code   int
	reason string
}

func (r refusal) Error() string { return r.reason }

func (f *fixture) execute(op string, c Command, clock func() time.Time) (Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := clock().UTC() // arbitration uses the daemon clock inside the critical section
	if f.fault != nil {
		return Event{}, f.fault
	}
	f.expire(now)
	e, err := f.apply(now, op, c)
	if f.fault != nil {
		return Event{}, f.fault
	}
	return e, err
}

func (f *fixture) apply(now time.Time, op string, c Command) (Event, error) {
	deny := func(code int, reason string) (Event, error) { return Event{}, refusal{code, reason} }
	if (c.Worker != "alpha" && c.Worker != "bravo") || c.Boot == "" {
		return deny(400, "invalid_member")
	}
	member, joined := f.members[c.Worker]
	if op == "join" {
		if joined {
			if member.Boot != c.Boot {
				return deny(409, "worker_identity_in_use")
			}
			return member, nil
		}
		e := f.add(now, Event{Kind: "worker.joined", Worker: c.Worker, Boot: c.Boot})
		f.members[c.Worker] = e
		return e, nil
	}
	if !joined || member.Boot != c.Boot {
		return deny(403, "unknown_member")
	}
	if op == "claim" {
		if f.winner != "" {
			return deny(409, "action_decided")
		}
		if f.active != 0 {
			g := f.grants[f.active-1]
			if g.Worker == c.Worker {
				return g, nil
			}
			return deny(409, "lease_active")
		}
		end := now.Add(f.ttl)
		g := f.add(now, Event{Kind: "lease.granted", Action: actionID, Worker: c.Worker, Attempt: len(f.grants) + 1, Until: &end})
		f.grants = append(f.grants, g)
		f.active = g.Attempt
		return g, nil
	}
	if c.Attempt < 1 || c.Attempt > len(f.grants) || f.grants[c.Attempt-1].Worker != c.Worker {
		return deny(409, "unknown_grant")
	}
	if c.Proof == nil {
		return deny(400, "missing_proof")
	}
	e := Event{Action: actionID, Worker: c.Worker, Attempt: c.Attempt, Proof: c.Proof}
	switch op {
	case "progress":
		if c.Attempt != f.active {
			return deny(409, "inactive_grant")
		}
		e.Kind = "action.progress"
	case "result":
		if c.Proof.ID == "" {
			return deny(400, "missing_result_id")
		}
		if prev, ok := f.results[c.Proof.ID]; ok {
			if prev.Worker != c.Worker || prev.Attempt != c.Attempt || *prev.Proof != *c.Proof {
				return deny(409, "result_id_conflict")
			}
			return prev, nil
		}
		e.Canonical = f.winner
		if c.Attempt == f.active {
			e.Kind = "result.accepted"
			e.Reason = "current_unexpired_grant"
			if err := f.native.accept(e); err != nil {
				f.fault = err // an ambiguous native commit stops all further grants
				return Event{}, err
			}
			f.winner = c.Proof.ID
			e.Canonical = f.winner
			f.active = 0
		} else {
			e.Kind = "result.late"
			switch {
			case c.Attempt < len(f.grants):
				e.Reason = "grant_superseded"
			case f.winner != "":
				e.Reason = "action_already_decided"
			default:
				e.Reason = "grant_expired"
			}
		}
		e = f.add(now, e)
		f.results[c.Proof.ID] = e
		return e, nil
	default:
		return deny(404, "unknown_operation")
	}
	return f.add(now, e), nil
}

func respond(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fixture) handlers(mux *http.ServeMux) {
	mux.HandleFunc("GET "+missionPath+"native", func(w http.ResponseWriter, r *http.Request) {
		v, err := f.native.view()
		if err != nil {
			http.Error(w, "swarmd read failed", 503)
			return
		}
		respond(w, 200, v)
	})
	for path, op := range map[string]string{"members": "join", actionPath + "claim": "claim", actionPath + "progress": "progress", actionPath + "results": "result"} {
		mux.HandleFunc("POST "+missionPath+path, func(w http.ResponseWriter, r *http.Request) {
			var c Command
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&c); err != nil {
				respond(w, 400, map[string]string{"error": "invalid_command"})
				return
			}
			e, err := f.execute(op, c, time.Now)
			if err != nil {
				var refused refusal
				if errors.As(err, &refused) {
					respond(w, refused.code, map[string]string{"error": refused.reason})
					return
				}
				http.Error(w, "journal unavailable", 500)
				return
			}
			respond(w, 200, e)
		})
	}
	mux.HandleFunc("GET "+missionPath+"events", func(w http.ResponseWriter, r *http.Request) {
		after, err := strconv.Atoi(r.URL.Query().Get("after"))
		f.mu.Lock()
		defer f.mu.Unlock()
		f.expire(time.Now().UTC())
		if f.fault != nil {
			http.Error(w, "journal unavailable", 500)
			return
		}
		if err != nil || after < 0 || after > len(f.events) {
			http.Error(w, "invalid cursor", 400)
			return
		}
		respond(w, 200, f.events[after:])
	})
}

func (f *fixture) latest() (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fault != nil {
		return 0, fmt.Errorf("journal: %w", f.fault)
	}
	return len(f.events), nil
}
