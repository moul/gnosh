package integration_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/gnosh-ai/gnosh/swarm/sdk"
	"github.com/gnosh-ai/gnosh/swarm/sdk/internal/sim"
)

const missionID = "reference"
const objectiveID = "release-readiness"

func client(t *testing.T, server, actor string, h *http.Client) *sdk.Client {
	t.Helper()
	c, err := sdk.NewClient(server, missionID, actor, h)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
func apiCode(err error) string {
	var api *sdk.APIError
	if errors.As(err, &api) {
		return api.Code
	}
	return ""
}
func read(t *testing.T, c *sdk.Client) sdk.Objective {
	t.Helper()
	goal, err := c.ReadObjective(t.Context(), sdk.ReadObjectiveInput{ObjectiveID: objectiveID})
	if err != nil {
		t.Fatal(err)
	}
	return goal
}
func propose(t *testing.T, c *sdk.Client) sdk.Receipt {
	t.Helper()
	r, err := c.ProposeAction(t.Context(), sdk.ProposeActionInput{WriteOptions: sdk.WriteOptions{RequestID: "measure"}, ObjectiveID: objectiveID, Title: "Measure completed todos"})
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func measurement(value int) sdk.Measurement {
	return sdk.Measurement{Metric: "completed_todos", Value: value}
}

func parallel(n int, fn func(int)) {
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Go(func() { <-start; fn(i) })
	}
	close(start)
	wg.Wait()
}

func TestMissionConcurrency(t *testing.T) {
	var newClient func(string) *sdk.Client
	if d := localDaemon(t); d != nil {
		newClient = d.client
	} else {
		s := httptest.NewServer(sim.New(missionID, objectiveID))
		defer s.Close()
		newClient = func(actor string) *sdk.Client { return client(t, s.URL, actor, nil) }
	}
	const n = 16
	clients := make([]*sdk.Client, n)
	for i := range n {
		clients[i] = newClient(fmt.Sprintf("agent-%d", i))
	}
	ctx := t.Context()
	run := func(i int, round string, revision *uint64) error {
		_, err := clients[i].ProposeAction(ctx, sdk.ProposeActionInput{WriteOptions: sdk.WriteOptions{RequestID: fmt.Sprintf("%s-%d", round, i), IfRevision: revision}, ObjectiveID: objectiveID, Title: fmt.Sprintf("Check todo %d", i)})
		return err
	}
	errs := make([]error, n)
	parallel(n, func(i int) { errs[i] = run(i, "append", nil) })
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	start := read(t, clients[0])
	if start.Revision != n || len(start.Actions) != n {
		t.Fatalf("after concurrent proposals: %+v", start)
	}
	seen := map[string]bool{}
	for _, a := range start.Actions {
		if seen[a.ID] {
			t.Fatalf("duplicate action %s", a.ID)
		}
		seen[a.ID] = true
	}
	parallel(n, func(i int) { errs[i] = run(i, "cas", &start.Revision) })
	winners := 0
	for _, err := range errs {
		if err == nil {
			winners++
		} else if apiCode(err) != "revision_conflict" {
			t.Fatal(err)
		}
	}
	final := read(t, clients[0])
	if winners != 1 || final.Revision != n+1 || len(final.Actions) != n+1 {
		t.Fatalf("%d winners, %d actions, revision %d", winners, len(final.Actions), final.Revision)
	}
	t.Logf("%d simultaneous writes retained, %d/%d conditional writes committed at revision %d", n, winners, n, final.Revision)
}

type lostResponse struct{ transport http.RoundTripper }

func (l lostResponse) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := l.transport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("expected a committed request, got %d", res.StatusCode)
	}
	return nil, errors.New("connection dropped after commit")
}

func TestObservationRedelivery(t *testing.T) {
	s := httptest.NewServer(sim.New(missionID, objectiveID))
	defer s.Close()
	c := client(t, s.URL, "observer", nil)
	a := propose(t, c)
	in := sdk.RecordObservationInput{WriteOptions: sdk.WriteOptions{RequestID: "sample", IfRevision: &a.Revision}, ActionID: a.ID, Result: measurement(49)}
	lost := client(t, s.URL, "observer", &http.Client{Transport: lostResponse{s.Client().Transport}})
	if _, err := lost.RecordObservation(t.Context(), in); err == nil || !strings.Contains(err.Error(), "connection dropped after commit") {
		t.Fatal("the first response should be lost")
	}
	other := client(t, s.URL, "verifier", nil)
	if _, err := other.RecordObservation(t.Context(), in); apiCode(err) != "idempotency_conflict" {
		t.Fatalf("another actor replayed the key: %v", err)
	}
	const n = 32
	receipts := make([]sdk.Receipt, n)
	errs := make([]error, n)
	parallel(n, func(i int) { receipts[i], errs[i] = c.RecordObservation(t.Context(), in) })
	for i, r := range receipts {
		if errs[i] != nil || !reflect.DeepEqual(r, receipts[0]) {
			t.Fatalf("redelivery %d: %+v, %v", i, r, errs[i])
		}
	}
	conflict := in
	conflict.Result.Value = 48
	if _, err := c.RecordObservation(t.Context(), conflict); apiCode(err) != "idempotency_conflict" {
		t.Fatalf("changed payload: %v", err)
	}
	g := read(t, c)
	if g.Revision != a.Revision+1 || len(g.Observations) != 1 || g.Observations[0].ID != receipts[0].ID || g.Observations[0].Result.Value != 49 {
		t.Fatalf("after redelivery: %+v", g)
	}
	t.Logf("first response lost after commit, %d redeliveries returned %s at revision %d; one stored observation", n, receipts[0].ID, receipts[0].Revision)
}

func TestWorkflow(t *testing.T) {
	for _, tc := range []struct {
		name               string
		observed, verified int
		want               string
	}{{"missing todo", 49, 49, "repair"}, {"different measurements", 50, 49, "reconcile"}, {"goal reached", 50, 50, "satisfied"}} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(sim.New(missionID, objectiveID))
			defer s.Close()
			observer, verifier := client(t, s.URL, "observer", nil), client(t, s.URL, "verifier", nil)
			a := propose(t, observer)
			o, err := observer.RecordObservation(t.Context(), sdk.RecordObservationInput{WriteOptions: sdk.WriteOptions{RequestID: "sample"}, ActionID: a.ID, Result: measurement(tc.observed)})
			if err != nil {
				t.Fatal(err)
			}
			artifact, digest := countArtifact(tc.verified)
			count, err := verifiedCount(artifact)
			if err != nil {
				t.Fatal(err)
			}
			evidence := sdk.AttachEvidenceInput{WriteOptions: sdk.WriteOptions{RequestID: "verify"}, ObservationID: o.ID, URI: "urn:swarm:fixture:reference-count", SHA256: digest, Result: measurement(count)}
			if _, err := observer.AttachEvidence(t.Context(), evidence); apiCode(err) != "self_verification" {
				t.Fatalf("observer verified itself: %v", err)
			}
			e, err := verifier.AttachEvidence(t.Context(), evidence)
			if err != nil {
				t.Fatal(err)
			}
			eval := sdk.RequestEvaluationInput{WriteOptions: sdk.WriteOptions{RequestID: "evaluate"}, ObservationID: o.ID, EvidenceID: e.ID}
			r, err := verifier.RequestEvaluation(t.Context(), eval)
			if err != nil {
				t.Fatal(err)
			}
			again, err := verifier.RequestEvaluation(t.Context(), eval)
			if err != nil || !reflect.DeepEqual(r, again) {
				t.Fatalf("evaluation replay: %+v %v", again, err)
			}
			g := read(t, observer)
			if r.Evaluation == nil || r.Evaluation.Decision != tc.want || g.Plan != tc.want || g.Revision != 4 {
				t.Fatalf("revision or decision: %+v %+v", g, r)
			}
			if tc.want == "satisfied" {
				if len(g.Actions) != 1 {
					t.Fatal(g.Actions)
				}
			} else if len(g.Actions) != 2 || g.Actions[1].ID != r.Evaluation.NextActionID || g.Actions[1].Actor != "swarm" {
				t.Fatal(g.Actions)
			}
			t.Logf("%s -> %s -> %s: %s (%s)", o.ID, e.ID, r.ID, g.Plan, r.Evaluation.Reason)
		})
	}
}

func TestClientIsolation(t *testing.T) {
	s := httptest.NewServer(sim.New("mission/part", "goal/part"))
	defer s.Close()
	c, err := sdk.NewClient(s.URL, "mission/part", "agent", nil)
	if err != nil {
		t.Fatal(err)
	}
	g, err := c.ReadObjective(t.Context(), sdk.ReadObjectiveInput{ObjectiveID: "goal/part"})
	if err != nil || g.ID != "goal/part" {
		t.Fatalf("%+v %v", g, err)
	}
	if _, err := client(t, s.URL, "agent", nil).ReadObjective(t.Context(), sdk.ReadObjectiveInput{ObjectiveID: "goal/part"}); apiCode(err) != "not_found" {
		t.Fatal("cross-mission read", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.ReadObjective(ctx, sdk.ReadObjectiveInput{ObjectiveID: "goal/part"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
