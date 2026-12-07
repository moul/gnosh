package main

import (
	"testing"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// counters opens the store, reads the loop's counters and closes it.
func (h *harness) counters(t *testing.T) swarm.LoopCounters {
	t.Helper()
	s, err := openStore(h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	return s.Evolution().Counters
}

// Unlimited rounds stop after -stop-after rounds that integrate nothing.
func TestContinuousStopsAfterEmptyRounds(t *testing.T) {
	h := newHarness(t, `{"missions":[{"id":"broken","title":"Rename nothing","cause":"charter","why":"bad","file":"swarm/hello/hello.go","goal":"x"}]}`, `[]`)
	h.cfg.Rounds, h.cfg.Every, h.cfg.StopAfter = 0, time.Millisecond, 3
	if err := run(t.Context(), h.cfg); err != nil {
		t.Fatal(err)
	}
	if c := h.counters(t); c.Rounds != 3 || c.Rejected != 1 {
		t.Fatalf("counters %+v, want 3 rounds", c)
	}
}

// The day's budget is read from the journal: a second run the same day
// sees what the first spent, and the next day starts afresh.
func TestDailyBudgetIsReadFromTheJournal(t *testing.T) {
	h := newHarness(t, `[]`)
	day := time.Now().UTC()
	h.cfg.Rounds, h.cfg.BudgetDay = 5, 150
	h.cfg.Now = func() time.Time { return day }
	if err := run(t.Context(), h.cfg); err != nil {
		t.Fatal(err)
	}
	if c := h.counters(t); c.Rounds != 2 || c.Tokens != 200 {
		t.Fatalf("counters %+v, want 2 rounds of 100 tokens", c)
	}
	if err := run(t.Context(), h.cfg); err != nil {
		t.Fatal(err)
	}
	if c := h.counters(t); c.Rounds != 2 {
		t.Fatalf("a spent budget ran %d rounds", c.Rounds)
	}
	h.cfg.Now = func() time.Time { return day.Add(24 * time.Hour) }
	h.cfg.Rounds = 1
	if err := run(t.Context(), h.cfg); err != nil {
		t.Fatal(err)
	}
	if c := h.counters(t); c.Rounds != 3 {
		t.Fatalf("the next day ran %d rounds in all, want 3", c.Rounds)
	}
	if got := nextDay(time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC)); !got.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatal(got)
	}
}
