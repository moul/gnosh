package swarm

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
)

func TestDuplicateRefusesIntegratedTitlesButNotRejectedOnes(t *testing.T) {
	s := openTest(t, filepath.Join(t.TempDir(), "state"))
	defer s.Close()
	propose := func(id, title string) error {
		_, err := s.AppendLoop(LoopEventIn{Type: LoopProposed, Origin: autopilot.Because("operator", 0, "test"), LoopEvent: LoopEvent{Round: 1, Mission: id, Title: title}})
		return err
	}
	step := func(typ, id string, ev LoopEvent) {
		t.Helper()
		ev.Mission = id
		if _, err := s.AppendLoop(LoopEventIn{Type: typ, LoopEvent: ev}); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range [][2]string{{"m1-done", "Explain the empty state"}, {"m1-bad", "Rename the gate"}} {
		if err := propose(p[0], p[1]); err != nil {
			t.Fatal(err)
		}
	}
	step(LoopIntegrated, "m1-done", LoopEvent{Commit: "abc123", Diffstat: " a.go | 2 +-"})
	step(LoopRejected, "m1-bad", LoopEvent{Reason: "gate failed"})

	err := propose("m2-again", "  explain the EMPTY state ")
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "already integrated as abc123") {
		t.Fatalf("an integrated title was proposed again: %v", err)
	}
	if err := propose("m2-retry", "Rename the gate"); err != nil {
		t.Fatalf("a rejected title must be allowed again: %v", err)
	}
	if err := propose("m2-retry-twice", "rename the gate"); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "open mission m2-retry") {
		t.Fatalf("an open title was proposed again: %v", err)
	}
	if err := propose("m1-done", "Something new"); !errors.Is(err, ErrConflict) {
		t.Fatalf("a used id was proposed again: %v", err)
	}
}
