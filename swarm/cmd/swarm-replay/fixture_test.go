package main

import (
	"testing"
	"time"
)

func TestExpiredProofCannotWinBeforeReplacement(t *testing.T) {
	now := time.Unix(100, 0)
	f := newFixture(time.Second, now, func(Event) error { return nil })
	call := func(op string, c Command) Event {
		t.Helper()
		e, err := f.execute(op, c, func() time.Time { return now })
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	alpha := Command{Worker: "alpha", Boot: "a"}
	bravo := Command{Worker: "bravo", Boot: "b"}
	call("join", alpha)
	call("join", bravo)
	alpha.Attempt = call("claim", alpha).Attempt
	alpha.Proof = &Proof{ID: "alpha-1", Through: 100, Total: 5050}
	now = now.Add(time.Second)
	late := call("result", alpha)
	if late.Kind != "result.late" || late.Reason != "grant_expired" || late.Canonical != "" {
		t.Fatalf("unexpected late receipt: %+v", late)
	}

	bravo.Attempt = call("claim", bravo).Attempt
	bravo.Proof = &Proof{ID: "bravo-2", Through: 100, Total: 5050}
	win := call("result", bravo)
	if win.Canonical != "bravo-2" || win.Kind != "result.accepted" {
		t.Fatalf("unexpected winner: %+v", win)
	}
	if redelivery := call("result", alpha); redelivery.Revision != late.Revision || f.winner != "bravo-2" {
		t.Fatalf("redelivery changed the decision: %+v", redelivery)
	}
}
