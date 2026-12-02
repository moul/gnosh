package logring

import (
	"fmt"
	"testing"
)

func TestRingIsBounded(t *testing.T) {
	r := New(5)
	for i := 1; i <= 12; i++ {
		r.Logf(Info, "swarmd", "m", "", "", "line %d", i)
	}
	if r.Len() != 5 || r.Cap() != 5 {
		t.Fatalf("len %d cap %d", r.Len(), r.Cap())
	}
	got, last := r.Query(Filter{})
	if last != 12 || len(got) != 5 || got[0].Message != "line 8" || got[4].Message != "line 12" || got[0].Seq != 8 {
		t.Fatalf("last %d, got %+v", last, got)
	}
	if follow, _ := r.Query(Filter{After: 10}); len(follow) != 2 || follow[0].Seq != 11 {
		t.Fatalf("follow %+v", follow)
	}
}

func TestRingFilters(t *testing.T) {
	r := New(100)
	r.Logf(Debug, "driver", "a", "x", "s1", "noise")
	r.Logf(Warn, "swarmd", "a", "y", "s2", "Lease is slow")
	r.Logf(Error, "swarmd", "b", "z", "s3", "driver failed")
	for _, c := range []struct {
		f    Filter
		want int
	}{
		{Filter{Level: Warn}, 2}, {Filter{Mission: "a"}, 2}, {Filter{Session: "s3"}, 1},
		{Filter{Text: "lease"}, 1}, {Filter{Source: "driver"}, 1}, {Filter{Limit: 1}, 1},
	} {
		if got, _ := r.Query(c.f); len(got) != c.want {
			t.Errorf("%+v: got %d, want %d", c.f, len(got), c.want)
		}
	}
	var nilRing *Ring
	nilRing.Add(Entry{Message: "dropped"})
	if got, _ := nilRing.Query(Filter{}); len(got) != 0 {
		t.Fatal("nil ring kept a line")
	}
}

func TestLineWriter(t *testing.T) {
	r := New(10)
	w := r.Writer(Warn, "driver")
	fmt.Fprint(w, "first\nsec")
	fmt.Fprint(w, "ond\n\n")
	got, _ := r.Query(Filter{})
	if len(got) != 2 || got[1].Message != "second" || got[1].Level != Warn {
		t.Fatalf("%+v", got)
	}
}
