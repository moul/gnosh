package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/driver"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

func (r agentRow) active() bool { return r.State == "working" || r.State == "blocked" }

// Each inspect runs in a fresh process. Remember registry changes even on
// older sessions without logs. Persist a timeout before asking gnosh to stop
// so another inspect can recover the same outcome after a lost reply.
type progress struct {
	Activity string    `json:"activity"`
	Changed  time.Time `json:"changed"`
	Failure  string    `json:"failure,omitempty"`
}

// The caller holds the run lock across reading the registry and stopping the session.
func stallReason(j swarm.Job, row agentRow, logInfo os.FileInfo, now time.Time, timeout time.Duration) (string, error) {
	path := filepath.Join(j.Control, j.Key+".progress.json")
	var prior progress
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &prior)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if prior.Failure != "" || !row.active() {
		return prior.Failure, nil
	}
	next := prior
	size := int64(-1)
	if logInfo != nil {
		size = logInfo.Size()
	}
	signature := fmt.Sprintf("%s\x00%s\x00%d", row.State, row.Status, size)
	next.Activity = fmt.Sprintf("%x", sha256.Sum256([]byte(signature)))
	if next.Activity != prior.Activity {
		next.Changed = now.UTC()
		// On the first inspection the log can establish the last activity.
		// Older rows without a log need a full observation window.
		if prior.Activity == "" && logInfo != nil {
			last := row.StartedAt
			if logInfo.ModTime().After(last) {
				last = logInfo.ModTime()
			}
			if !last.IsZero() && last.Before(now) {
				next.Changed = last.UTC()
			}
		}
	}
	if now.Sub(next.Changed) >= timeout {
		next.Failure = fmt.Sprintf("Gnosh session stalled: no progress for %s (state %s)", timeout, row.State)
	}
	if next != prior {
		if err := driver.Write(path, next); err != nil {
			return "", err
		}
	}
	return next.Failure, nil
}
