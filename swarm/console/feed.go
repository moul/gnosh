package console

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
	"github.com/gnosh-ai/gnosh/swarm/internal/runlog"
)

const protocol = "swarm-console/1"

type event struct {
	autopilot.Origin
	RunEvents   []runlog.Event `json:"run_events,omitempty"`
	Synthetic   bool           `json:"synthetic,omitempty"`
	Seq         int            `json:"seq"`
	At          string         `json:"at,omitempty"`
	Kind        string         `json:"kind"`
	Mission     string         `json:"mission,omitempty"`
	ID          string         `json:"id"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description,omitempty"`
	Requires    []string       `json:"requires,omitempty"`
	Missions    []string       `json:"missions,omitempty"`
	Brief       string         `json:"brief,omitempty"`
	Root        string         `json:"root,omitempty"`
	Parent      string         `json:"parent,omitempty"`
	State       string         `json:"state,omitempty"`
	Path        string         `json:"path,omitempty"`
	Depends     []string       `json:"depends,omitempty"`
	Worker      string         `json:"worker,omitempty"`
	Attempt     int            `json:"attempt,omitempty"`
	ActionKind  string         `json:"action_kind,omitempty"`
	Session     string         `json:"session,omitempty"`
	Prompt      string         `json:"prompt,omitempty"`
	Frame       string         `json:"frame,omitempty"`
	Run         string         `json:"run,omitempty"`
	Reason      string         `json:"reason,omitempty"`
	Cause       string         `json:"cause,omitempty"`
	Text        string         `json:"text,omitempty"`
	Detail      string         `json:"detail,omitempty"`
	Artifact    string         `json:"artifact,omitempty"`
	Revision    uint64         `json:"revision,omitempty"`
}

type batch struct {
	Protocol string  `json:"protocol"`
	Source   string  `json:"source"`
	Stream   string  `json:"stream"`
	Cursor   int     `json:"cursor"`
	Reset    bool    `json:"reset"`
	Events   []event `json:"events"`
}

type scenario struct {
	Protocol string  `json:"protocol"`
	Stream   string  `json:"stream"`
	Initial  int     `json:"initial"`
	Events   []event `json:"events"`
}

type readFeed func(*http.Request) (string, []event, error)

func simulator(f scenario, step time.Duration) readFeed {
	start := time.Now()
	return func(_ *http.Request) (string, []event, error) {
		return f.playhead(time.Since(start), step)
	}
}

// A new stream signals the reset even if a disconnected browser misses a whole cycle.
func (f scenario) playhead(elapsed, step time.Duration) (string, []event, error) {
	if step == 0 {
		return f.Stream, f.Events[:f.Initial], nil
	}
	tick := int(elapsed / step)
	steps := len(f.Events) - f.Initial + 2
	stream := f.Stream
	if cycle := tick / steps; cycle > 0 {
		stream += "-" + strconv.Itoa(cycle)
	}
	return stream, f.Events[:min(f.Initial+tick%steps, len(f.Events))], nil
}

func feedHandler(source string, read readFeed, access accessPolicy) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		after := 0
		if q.Has("after") {
			n, err := strconv.Atoi(q.Get("after"))
			if err != nil || n < 0 {
				http.Error(w, "invalid cursor", http.StatusBadRequest)
				return
			}
			after = n
		}
		stream, events, err := read(r)
		if err != nil {
			http.Error(w, "source unavailable", http.StatusServiceUnavailable)
			return
		}
		reset := stream != q.Get("stream") || after > len(events)
		if reset {
			after = 0
		}
		result := batch{protocol, source, stream, len(events), reset, events[after:]}
		if access.resolve(r).Role == "viewer" {
			result.Events = slices.Clone(result.Events)
			for i := range result.Events {
				e := &result.Events[i]
				e.Prompt = publicNoteText(e.Prompt)
				if e.Kind == "run.log" || e.Kind == "run.ended" {
					e.Text = publicNoteText(e.Text)
				}
				if len(e.RunEvents) > 0 {
					e.RunEvents = slices.Clone(e.RunEvents)
					for j := range e.RunEvents {
						ev := &e.RunEvents[j]
						for _, field := range []*string{&ev.Text, &ev.Args, &ev.Name, &ev.Meta, &ev.Diff, &ev.Stdout, &ev.Stderr, &ev.Agent, &ev.ID, &ev.Turn} {
							*field = publicRunValue(*field).(string)
						}
					}
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	}
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func loadScenario() (scenario, error) {
	var f scenario
	content, err := assets.ReadFile("testdata/qualification.json")
	if err != nil {
		return f, err
	}
	if err = json.Unmarshal(content, &f); err != nil {
		return f, err
	}
	if f.Protocol != protocol || f.Initial < 1 || f.Initial > len(f.Events) {
		return f, errors.New("invalid demonstration journal")
	}
	for i, e := range f.Events {
		if e.Seq != i+1 {
			return f, fmt.Errorf("invalid sequence at event %d", i+1)
		}
	}
	return f, nil
}
