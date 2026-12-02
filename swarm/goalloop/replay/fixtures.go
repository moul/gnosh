// Package replay exercises the policy on a small, deterministic upgrade fixture.
package replay

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/goalloop"
)

type Check struct {
	Frame string `json:"mem_frame"`
	Input string `json:"input"`
	Want  string `json:"expected"`
	Got   string `json:"actual"`
	Pass  bool   `json:"passed"`
}

type execution struct {
	action  goalloop.Action
	receipt goalloop.Receipt
}

type simulator struct {
	evidence map[string][]Check
	runs     map[string]execution
	used     goalloop.Resources
}

// Both readers support plain inputs. Each reader also supports one versioned
// encoding. The expected outputs are independent of the selected reader.
func measure(reader string) ([]Check, int) {
	var checks []Check
	passed := 0
	for n := 1; n <= 16; n++ {
		want := fmt.Sprintf("entry-%02d", n)
		encoded := want
		switch {
		case n > 14:
			encoded = "packed|" + want
		case n > 12:
			encoded = "v2|" + want
		case n > 8:
			encoded = "v1|" + want
		}
		got := encoded
		if format, value, tagged := strings.Cut(encoded, "|"); tagged {
			got = ""
			if reader == "reader-"+format {
				got = value
			}
		}
		ok := got == want
		if ok {
			passed++
		}
		checks = append(checks, Check{fmt.Sprintf("engineering/verify-%02d", n), encoded, want, got, ok})
	}
	return checks, passed
}

func (s *simulator) observe(reader, id, metric string, cursor uint64) (goalloop.Observation, []Check) {
	checks, passed := measure(reader)
	data, err := json.Marshal(checks)
	if err != nil {
		panic(err)
	} // Check contains only strings and a boolean.
	digest := sha256.Sum256(data)
	ref := "sha256:" + hex.EncodeToString(digest[:])
	s.evidence[ref] = checks
	// Fixture time makes repeated graph exports byte-identical.
	at := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(cursor) * time.Second)
	return goalloop.Observation{ID: id, Metric: metric, Value: passed, Cursor: cursor, Evidence: ref, RecordedAt: at}, checks
}

func changes(before, after []Check) string {
	var gained, lost []string
	for i, c := range after {
		if c.Pass && !before[i].Pass {
			gained = append(gained, c.Frame)
		}
		if !c.Pass && before[i].Pass {
			lost = append(lost, c.Frame)
		}
	}
	if len(gained) == 0 && len(lost) == 0 {
		return "The same verification frames passed and failed."
	}
	parts := []string{}
	if len(gained) > 0 {
		parts = append(parts, "Gained "+strings.Join(gained, ", ")+".")
	}
	if len(lost) > 0 {
		parts = append(parts, "Lost "+strings.Join(lost, ", ")+".")
	}
	return strings.Join(parts, " ")
}

func (s *simulator) Run(ctx context.Context, a goalloop.Action) (goalloop.Receipt, error) {
	if err := ctx.Err(); err != nil {
		return goalloop.Receipt{}, err
	}
	if old, ok := s.runs[a.ID]; ok {
		if old.action != a {
			return goalloop.Receipt{}, fmt.Errorf("conflicting action %s", a.ID)
		}
		return old.receipt, nil
	}
	c := a.Prompt.Context
	before, ok := s.evidence[c.Baseline.Evidence]
	if !ok {
		return goalloop.Receipt{}, fmt.Errorf("missing baseline evidence %s", c.Baseline.Evidence)
	}
	if c.Strategy.ID != "reader-v1" && c.Strategy.ID != "reader-v2" {
		return goalloop.Receipt{}, fmt.Errorf("unsupported reader %q", c.Strategy.ID)
	}
	o, checks := s.observe(c.Strategy.ID, a.ID+"/observation", a.Prompt.Expected.Metric, c.Trigger.Cursor+1)
	r := goalloop.Receipt{ActionID: a.ID, RunID: fmt.Sprintf("sim:run-%02d", a.Number), Observation: o,
		Used: goalloop.Resources{WorkerRuns: 1, Checks: len(checks)}, Detail: changes(before, checks)}
	s.runs[a.ID] = execution{a, r}
	s.used = s.used.Plus(r.Used)
	return r, nil
}
