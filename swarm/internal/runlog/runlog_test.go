package runlog

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestEndState(t *testing.T) {
	dir := t.TempDir()
	trace := Trace{Source: "simulator"}
	for i := range 18 {
		trace.Add(Event{Kind: "call", Name: "mem"})
		trace.Add(Event{Kind: "memory", Text: fmt.Sprint(i)})
	}
	if err := trace.Save(dir); err != nil {
		t.Fatal(err)
	}
	if err := SealTimeout(dir); err != nil {
		t.Fatal(err)
	}
	trace.Add(Event{Kind: "result"})
	trace.Add(Event{Kind: "memory", Text: "late"})
	if err := trace.Save(dir); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, latest, first string
		load                func(string) (*Trace, error)
	}{
		{"timed out", "17", "1", LoadTimeout}, {"running", "late", "2", Load},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.load(dir)
			if err != nil {
				t.Fatal(err)
			}
			if got.Memory.Text != tc.latest || len(got.History) != 16 || got.History[0].Snapshot.Text != tc.first || got.History[0].After >= got.MemoryAfter {
				t.Fatal("incorrect memory history")
			}
		})
	}
}

func TestLargeMemoryRetainsStack(t *testing.T) {
	for _, size := range []int{60000, 600000} {
		raw := `{"stack":[{"frame":"work"}],"state":{"note":"` + strings.Repeat("x", size) + `"}}`
		var trace Trace
		trace.Add(Event{Kind: "memory", Text: raw})
		if !json.Valid([]byte(trace.Memory.Text)) || !strings.Contains(trace.Memory.Text, `"frame":"work"`) || trace.Truncated != (size > 512<<10) {
			t.Fatal("invalid memory record", size)
		}
	}
}
