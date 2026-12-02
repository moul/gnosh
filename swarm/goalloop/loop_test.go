package goalloop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func testGoal() (Goal, Observation) {
	return Goal{Scope: Scope{"roadmap", "goal", "mission", "engineering"}, Objective: "Read six fixtures.",
			Metric: "passing", Target: 6, InputRef: "fixture:v1", WakeOn: "reader.updated",
			Strategies: []Strategy{{"a", "Apply A."}, {"b", "Apply B."}}, Estimate: Resources{1, 6, 0}},
		Observation{ID: "first", Metric: "passing", Value: 2, Cursor: 10, Evidence: "proof:0", RecordedAt: time.Unix(1, 0)}
}

func newLoop(t *testing.T) *Loop {
	t.Helper()
	g, b := testGoal()
	l, err := New(g, b)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func receipt(a Action, value int) Receipt {
	return Receipt{ActionID: a.ID, RunID: a.ID + "/run", Used: Resources{1, 6, 0}, Detail: "Checked six cases.",
		Observation: Observation{ID: a.ID + "/sample", Metric: a.Prompt.Expected.Metric, Value: value,
			Cursor: a.Prompt.Context.Trigger.Cursor + 1, Evidence: "proof:" + a.ID, RecordedAt: time.Unix(int64(a.Number+1), 0)}}
}

func propose(t *testing.T, l *Loop, h *HumanPrompt) Action {
	t.Helper()
	a, err := l.Propose(h)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func record(t *testing.T, l *Loop, a Action, value int) Turn {
	t.Helper()
	r, err := l.Record(receipt(a, value))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestPolicyUsesObservedMetric(t *testing.T) {
	for _, test := range []struct {
		name   string
		values []int
		want   []string
		phase  Phase
	}{
		{"gain then achieve", []int{4, 6}, []string{"continue", "complete"}, Complete},
		{"fall on first action", []int{1}, []string{"wait"}, Waiting},
		{"equal on both strategies", []int{2, 2}, []string{"switch_strategy", "wait"}, Waiting},
		{"alternative improves", []int{2, 4, 7}, []string{"switch_strategy", "continue", "complete"}, Complete},
	} {
		t.Run(test.name, func(t *testing.T) {
			l := newLoop(t)
			for i, v := range test.values {
				turn := record(t, l, propose(t, l, nil), v)
				if turn.Revision.Decision != test.want[i] {
					t.Fatalf("turn %d: %+v", i+1, turn.Revision)
				}
			}
			if l.Phase() != test.phase {
				t.Fatalf("phase %s", l.Phase())
			}
		})
	}
	g, b := testGoal()
	b.Value = g.Target
	l, err := New(g, b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Propose(nil); !errors.Is(err, ErrComplete) {
		t.Fatalf("baseline already meets target: %v", err)
	}
}

func TestPromptProvenanceAndRedelivery(t *testing.T) {
	l := newLoop(t)
	h := HumanPrompt{"human:42", "  Keep the original text.\n"}
	a := propose(t, l, &h)
	if a.Prompt.Text != h.Text || a.Prompt.Origin != (Origin{Kind: "human", SourceID: h.MessageID}) ||
		a.Prompt.Context.Baseline.Evidence != "proof:0" || a.Prompt.Expected != (Expectation{"passing", 3, 6}) ||
		a.Prompt.Context.InputRef != "fixture:v1" || a.Prompt.Context.Scope.MemFrame != "engineering" {
		t.Fatalf("incomplete prompt %+v", a.Prompt)
	}
	if retry := propose(t, l, nil); retry != a {
		t.Fatal("pending action changed")
	}
	if _, err := l.Propose(&HumanPrompt{"human:43", "new work"}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	first := record(t, l, a, 3)
	if _, err := l.Propose(&h); !errors.Is(err, ErrConflict) {
		t.Fatal("human message was used twice")
	}
	next := propose(t, l, nil)
	p := next.Prompt
	if p.Origin != (Origin{"goal", "goal", Schema}) || p.Context.Baseline != first.Receipt.Observation ||
		p.Context.Trigger.ID != first.Revision.ID || p.Expected.AtLeast != 4 || !strings.Contains(p.Text, "Apply A.") {
		t.Fatalf("generated prompt lost its lineage: %+v", p)
	}
	record(t, l, next, 3)
	data, err := json.Marshal(first.Receipt)
	if err != nil {
		t.Fatal(err)
	}
	var duplicate Receipt
	if err := json.Unmarshal(data, &duplicate); err != nil {
		t.Fatal(err)
	}
	if got, err := l.Record(duplicate); err != nil || got != first {
		t.Fatalf("redelivery %+v, %v", got, err)
	}
	duplicate.Used.Checks++
	if _, err := l.Record(duplicate); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed duplicate: %v", err)
	}
}

type runFunc func(context.Context, Action) (Receipt, error)

func (f runFunc) Run(ctx context.Context, a Action) (Receipt, error) { return f(ctx, a) }

func TestExecutionRetryAndRejectedReceipts(t *testing.T) {
	l := newLoop(t)
	ctx := context.Background()
	var pending Action
	down := errors.New("lost response")
	_, err := l.Step(ctx, runFunc(func(_ context.Context, a Action) (Receipt, error) { pending = a; return Receipt{}, down }), nil)
	if !errors.Is(err, down) || l.Phase() != Proposed {
		t.Fatalf("lost response: %s %v", l.Phase(), err)
	}
	for _, change := range []func(*Receipt){
		func(r *Receipt) { r.ActionID = "other" }, func(r *Receipt) { r.Observation.Cursor = pending.Prompt.Context.Trigger.Cursor },
		func(r *Receipt) { r.Observation.ID = pending.Prompt.Context.Baseline.ID }, func(r *Receipt) { r.Observation.Evidence = "" },
		func(r *Receipt) { r.Observation.Metric = "another_metric" }, func(r *Receipt) { r.Used.Checks = -1 },
		func(r *Receipt) { r.Observation.RecordedAt = time.Time{} },
	} {
		r := receipt(pending, 3)
		change(&r)
		if _, err := l.Record(r); err == nil || l.Phase() != Proposed {
			t.Fatalf("accepted invalid receipt %+v", r)
		}
	}
	first, err := l.Step(ctx, runFunc(func(_ context.Context, a Action) (Receipt, error) {
		if a != pending {
			t.Fatal("retry changed the execution key")
		}
		return receipt(a, 3), nil
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = l.Step(ctx, runFunc(func(context.Context, Action) (Receipt, error) { return first.Receipt, nil }), nil)
	if !errors.Is(err, ErrConflict) || l.Phase() != Proposed {
		t.Fatalf("old receipt applied to new action: %v", err)
	}
}

func TestScopedFreshSignalOnlyReopensPlanning(t *testing.T) {
	l := newLoop(t)
	record(t, l, propose(t, l, nil), 4)
	record(t, l, propose(t, l, nil), 4)
	final := record(t, l, propose(t, l, nil), 3)
	if final.Revision.NextStrategy != "a" || final.Revision.WakeOn != "reader.updated" {
		t.Fatal(final.Revision)
	}
	s := Signal{ID: "signal:1", RoadmapID: "roadmap", GoalID: "goal", MissionID: "mission", Kind: "reader.updated",
		Cursor: final.Receipt.Observation.Cursor + 1, Detail: "A reader is ready."}
	for _, mutate := range []func(*Signal){
		func(s *Signal) { s.RoadmapID = "other" }, func(s *Signal) { s.GoalID = "other" }, func(s *Signal) { s.MissionID = "other" },
		func(s *Signal) { s.Kind = "tick" }, func(s *Signal) { s.Cursor-- }, func(s *Signal) { s.ID = "" },
	} {
		wrong := s
		mutate(&wrong)
		if l.Wake(wrong) {
			t.Fatalf("woke on %+v", wrong)
		}
		_, err := l.Step(context.Background(), runFunc(func(context.Context, Action) (Receipt, error) {
			t.Fatal("work started while parked")
			return Receipt{}, nil
		}), nil)
		if !errors.Is(err, ErrWaiting) {
			t.Fatal(err)
		}
	}
	if !l.Wake(s) || l.Wake(s) || l.Phase() != Ready {
		t.Fatal("wake was not consumed once")
	}
	next := propose(t, l, nil)
	if next.Prompt.Context.Trigger != (Trigger{s.ID, s.Detail, s.Cursor}) ||
		next.Prompt.Context.Strategy.ID != "a" || next.Number != 4 {
		t.Fatal(next)
	}
	stale := receipt(next, 5)
	stale.Observation.Cursor = s.Cursor
	if _, err := l.Record(stale); err == nil {
		t.Fatal("pre-signal sample advanced the loop")
	}
	record(t, l, next, 2)
	s.Cursor += 10
	if l.Wake(s) {
		t.Fatal("old signal ID woke a later wait")
	}
}
