package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestConcurrentReservationsSurviveDaemonReopen(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.json")
	actors := map[string]string{"token-a": "a", "token-b": "b"}
	d := startDaemon(file, actors)
	q := request{Op: "reserve", ID: actionID(1)}
	type result struct {
		token  string
		status string
		err    error
	}
	ch := make(chan result, 2)
	start := make(chan struct{})
	for token := range actors {
		go func() {
			<-start
			r, err := daemonRequest(context.Background(), workerConfig{Token: token, Endpoint: d.URL}, q)
			ch <- result{token, r.Status, err}
		}()
	}
	close(start)
	winner := ""
	outcomes := map[string]int{}
	for range actors {
		r := <-ch
		if r.err != nil {
			d.Close()
			t.Fatal(r.err)
		}
		outcomes[r.status]++
		if r.status == "granted" {
			winner = r.token
		}
	}
	d.Close()
	if outcomes["granted"] != 1 || outcomes["busy"] != 1 {
		t.Fatal(outcomes)
	}
	d = startDaemon(file, actors)
	defer d.Close()
	c := workerConfig{Token: winner, Endpoint: d.URL}
	q.Op = "view"
	v, err := daemonRequest(context.Background(), c, q)
	if err != nil || !strings.HasPrefix(v.Status, "0|"+actors[winner]+",") {
		t.Fatal(v, err)
	}
	q.Op, q.Epoch, q.Digest = "submit", 1, digest([]byte("fixture"))
	r, err := daemonRequest(context.Background(), c, q)
	if err != nil || r.Status != "accepted" {
		t.Fatal(r, err)
	}
	if _, err := daemonRequest(context.Background(), workerConfig{Endpoint: d.URL}, q); err == nil {
		t.Fatal("missing worker credential accepted")
	}
}
