package main

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/chain/rules"
)

type step struct {
	Name   string
	Actor  int
	Req    request
	Expect string
}

func actionID(round int) string {
	return digest([]byte(fmt.Sprintf("m-001/a-%03d", round)))
}
func steps(id string, hash [2]string) []step {
	reserve := request{Op: "reserve", ID: id}
	submit := func(epoch int, fp string) request { return request{Op: "submit", ID: id, Epoch: epoch, Digest: fp} }
	return []step{
		{"reserve", 0, reserve, "granted"}, {"busy", 1, reserve, "busy"},
		{"reclaim", 1, reserve, "granted"}, {"publish", 1, submit(2, hash[1]), "accepted"},
		{"late", 0, submit(1, hash[0]), "late"}, {"retry", 1, submit(2, hash[1]), "accepted"},
		{"conflict", 1, submit(2, digest([]byte("alternate fixture"))), "conflict"},
		{"wrong-owner", 0, submit(2, hash[1]), "denied"}, {"closed", 0, reserve, "done"},
	}
}

type sample struct {
	Stage   string
	Reply   reply
	Elapsed time.Duration
}
type trial struct {
	Backend string
	Round   int
	Samples []sample
}

func (t *trial) measure(p *process, s step) (reply, error) {
	start := time.Now()
	r, err := p.call(s.Req)
	elapsed := time.Since(start)
	if err != nil {
		return r, fmt.Errorf("%s: %w", s.Name, err)
	}
	if r.Status != s.Expect {
		return r, fmt.Errorf("%s: got %q, want %q", s.Name, r.Status, s.Expect)
	}
	t.Samples = append(t.Samples, sample{s.Name, r, elapsed})
	return r, nil
}

func runTrial(ctx context.Context, round int, configs [2]workerConfig) (trial, error) {
	t := trial{Backend: configs[0].Backend, Round: round}
	var workers [2]*process
	for i, cfg := range configs {
		p, err := startWorker(ctx, cfg)
		if err != nil {
			return t, err
		}
		workers[i] = p
		defer p.close()
	}
	id := actionID(round)
	view := request{Op: "view", ID: id}
	hash := [2]string{}
	s := steps(id, hash)
	grant, err := t.measure(workers[0], s[0])
	if err != nil {
		return t, err
	}
	a, err := workers[0].call(request{Op: "prepare", ID: id, Epoch: 1})
	if err != nil {
		return t, err
	}
	hash[0] = a.Status
	cut := time.Now()
	if err := workers[0].cut(); err != nil {
		return t, err
	}
	if _, err := t.measure(workers[1], s[1]); err != nil {
		return t, err
	}

	// Poll the authority's own clock. Each backend is timed from the same
	// physical event, before signalling the old holder.
	for {
		v, err := workers[1].call(view)
		if err != nil {
			return t, err
		}
		parts := strings.Split(v.Status, "|")
		if len(parts) != 2 || parts[0] != "0" {
			return t, fmt.Errorf("expected a single active reservation: %q", v.Status)
		}
		fields := strings.Split(parts[1], ",")
		if len(fields) != 3 {
			return t, fmt.Errorf("invalid reservation %q", parts[1])
		}
		until, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			return t, err
		}
		if until <= grant.Height {
			return t, errors.New("invalid lease end")
		}
		if v.Height >= until {
			break
		}
		select {
		case <-ctx.Done():
			return t, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
	if _, err := t.measure(workers[1], s[2]); err != nil {
		return t, err
	}
	t.Samples = append(t.Samples, sample{Stage: "cut-to-reclaim", Elapsed: time.Since(cut)})
	b, err := workers[1].call(request{Op: "prepare", ID: id, Epoch: 2})
	if err != nil {
		return t, err
	}
	hash[1] = b.Status
	if !rules.Fingerprint(hash[0]) || !rules.Fingerprint(hash[1]) || hash[0] == hash[1] {
		return t, errors.New("expected distinct evidence fingerprints")
	}
	s = steps(id, hash)
	if _, err := t.measure(workers[1], s[3]); err != nil {
		return t, err
	}
	t.Samples = append(t.Samples, sample{Stage: "cut-to-canonical", Elapsed: time.Since(cut)})

	reconnect := time.Now()
	back, err := startWorker(ctx, configs[0])
	if err != nil {
		return t, err
	}
	defer back.close()
	workers[0] = back
	pending, err := back.call(request{Op: "recover", ID: id, Epoch: 1})
	if err != nil {
		return t, err
	}
	if pending.Status != hash[0] {
		return t, errors.New("pending artifact changed across worker restart")
	}
	for i := 4; i < len(s); i++ {
		if _, err := t.measure(workers[s[i].Actor], s[i]); err != nil {
			return t, err
		}
		if i == 4 {
			t.Samples = append(t.Samples, sample{Stage: "reconnect-to-late", Elapsed: time.Since(reconnect)})
		}
	}
	v0, err := workers[0].call(view)
	if err != nil {
		return t, err
	}
	v1, err := workers[1].call(view)
	if err != nil {
		return t, err
	}
	fields := strings.Split(v0.Status, "|")
	if v0.Status != v1.Status || len(fields) != 3 || fields[0] != "2" {
		return t, errors.New("workers disagree on accepted epoch or attempt history")
	}
	for i, h := range hash {
		f := strings.Split(fields[i+1], ",")
		if len(f) != 3 || f[0] != configs[i].Name || f[2] != h {
			return t, errors.New("missing or misattributed attempt evidence")
		}
	}
	return t, nil
}

func writeCSV(dir string, trials []trial) error {
	file, err := os.Create(filepath.Join(dir, "timings.csv"))
	if err != nil {
		return err
	}
	w := csv.NewWriter(file)
	w.Write([]string{"backend", "round", "operation", "milliseconds", "status", "clock", "tx"})
	for _, t := range trials {
		for _, s := range t.Samples {
			w.Write([]string{t.Backend, strconv.Itoa(t.Round), s.Stage, fmt.Sprintf("%.3f", float64(s.Elapsed)/float64(time.Millisecond)), s.Reply.Status, strconv.FormatInt(s.Reply.Height, 10), s.Reply.Tx})
		}
	}
	w.Flush()
	closeErr := file.Close()
	if w.Error() != nil {
		return w.Error()
	}
	return closeErr
}
