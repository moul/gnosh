package swarm

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
)

// A claim consumes a step, and a review updates both the gate and its repair
// todo. Recover their snapshot and journal batch together, even after a torn
// append. Only one mutation can be in flight under the store lock.
type missionCommit struct {
	After   uint64         `json:"after"`
	Mission Mission        `json:"mission"`
	Events  []JournalEntry `json:"events"`
}

const pendingCommit = "pending-mission.json"

func (s *Store) commitMission(m Mission, entries []JournalEntry, now time.Time) error {
	// Journal a guard in the same recoverable batch as the receipt that
	// tripped it. A crash before publishing the snapshot cannot lose a stop.
	for i, e := range entries {
		if e.Outcome == "" {
			continue
		}
		attempts := 0
		if e.Outcome != OutcomeSucceeded {
			attempts = e.Attempt
		}
		u := autopilot.Usage{}
		if e.Usage != nil {
			u = *e.Usage
		}
		g := s.pilot.Policy.GuardAfter(m.ID, now, attempts, e.Outcome != OutcomeSucceeded, u)
		if g != nil && s.pilot.Policy.Controls[g.Key()] != *g {
			entries = append(entries, JournalEntry{Kind: "autopilot.guard", Mission: g.Mission, Control: g, Origin: autopilot.Because(autopilot.Attempt(e.RunKey), uint64(len(s.journal)+i+1), g.Reason)})
		}
	}
	s.stampEvents(entries, now)
	tx := missionCommit{After: uint64(len(s.journal)), Mission: m, Events: entries}
	if err := saveJSON(filepath.Join(s.dir, pendingCommit), tx); err != nil {
		return err
	}
	return s.finishCommit(tx)
}

func (s *Store) finishCommit(tx missionCommit) error {
	head := uint64(len(s.journal))
	if !segment.MatchString(tx.Mission.ID) || tx.After > head || head-tx.After > uint64(len(tx.Events)) {
		return errors.New("pending mission has inconsistent journal position")
	}
	n := head - tx.After
	for i, e := range tx.Events {
		if e.Rev != tx.After+uint64(i)+1 || (e.Mission != tx.Mission.ID && e.Kind != "autopilot.guard") {
			return fmt.Errorf("invalid pending event %d", e.Rev)
		}
		if uint64(i) < n && !reflect.DeepEqual(s.journal[e.Rev-1], e) {
			return fmt.Errorf("pending event differs at revision %d", e.Rev)
		}
	}
	if err := s.appendStamped(tx.Events[n:]); err != nil {
		return err
	}
	m := tx.Mission
	if err := saveJSON(filepath.Join(s.dir, "missions", m.ID+".json"), m); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(s.dir, pendingCommit)); err != nil {
		return err
	}
	s.missions[m.ID] = m
	return syncDir(s.dir)
}

func (s *Store) recoverCommit() error {
	b, err := os.ReadFile(filepath.Join(s.dir, pendingCommit))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var tx missionCommit
	if err := json.Unmarshal(b, &tx); err != nil {
		return err
	}
	return s.finishCommit(tx)
}
