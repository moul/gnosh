package rules

import (
	"strings"
	"testing"
)

func TestLeaseBoundaryAndFencing(t *testing.T) {
	var a Action
	first, second := strings.Repeat("a", 64), strings.Repeat("b", 64)
	want := func(got, expected string) {
		t.Helper()
		if got != expected {
			t.Fatalf("got %q, want %q (%s)", got, expected, a.View())
		}
	}
	want(a.Reserve("a", 100, 10), "granted")
	want(a.Reserve("a", 108, 10), "held")
	want(a.Reserve("b", 109, 10), "busy")
	want(a.Submit("b", 1, first, 109), "denied")
	want(a.Submit("a", 1, "incomplete", 109), "invalid")
	want(a.Submit("a", 1, first, 110), "late")
	want(a.Reserve("b", 110, 10), "granted")
	want(a.Submit("a", 1, first, 111), "late")
	want(a.Submit("a", 1, second, 111), "conflict")
	want(a.Submit("b", 2, second, 119), "accepted")
	want(a.Submit("b", 2, second, 200), "accepted")
	want(a.Reserve("a", 200, 10), "done")
	if a.Accepted != 2 || len(a.Attempts) != 2 || a.Attempts[0].Digest != first || a.Attempts[1].Digest != second {
		t.Fatal(a.View())
	}
}

func TestSameOwnerReacquiresWithNewEpoch(t *testing.T) {
	var a Action
	a.Reserve("a", 10, 2)
	a.Reserve("a", 12, 2)
	if got := a.Submit("a", 1, strings.Repeat("a", 64), 12); got != "late" {
		t.Fatal(got)
	}
	if got := a.Submit("a", 2, strings.Repeat("b", 64), 12); got != "accepted" {
		t.Fatal(got)
	}
}
