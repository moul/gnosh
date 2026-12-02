package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

type Observation struct {
	After int   `json:"requested_after"`
	Event Event `json:"event"`
}

type Checkpoint struct {
	Worker string `json:"worker_id"`
	Cursor int    `json:"cursor"`
}

type worker struct {
	base     string
	identity Command
	client   http.Client
	seen     []Event
}

func (w *worker) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, w.base+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := w.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var m struct {
			Error string `json:"error"`
		}
		if err := json.NewDecoder(res.Body).Decode(&m); err != nil {
			return fmt.Errorf("%s: %s", path, res.Status)
		}
		return refusal{res.StatusCode, m.Error}
	}
	if out == nil {
		_, err = io.Copy(io.Discard, res.Body)
		return err
	}
	return json.NewDecoder(res.Body).Decode(out)
}

func (w *worker) post(ctx context.Context, path string, c Command) (Event, error) {
	var e Event
	err := w.call(ctx, "POST", missionPath+path, c, &e)
	return e, err
}

func (w *worker) read(ctx context.Context) error {
	after := len(w.seen)
	var batch []Event
	if err := w.call(ctx, "GET", fmt.Sprintf("%sevents?after=%d", missionPath, after), nil, &batch); err != nil {
		return err
	}
	for _, e := range batch {
		if e.Mission != missionID || e.Revision != len(w.seen)+1 {
			return fmt.Errorf("gap or foreign mission at revision %d", e.Revision)
		}
		b, err := json.Marshal(Observation{After: after, Event: e})
		if err != nil {
			return err
		}
		// The hypervisor captures this serial port. These are the guest's HTTP reads.
		if _, err := fmt.Printf("OBS %s\n", b); err != nil {
			return err
		}
		w.seen = append(w.seen, e)
	}
	return nil
}

func (w *worker) waitFor(ctx context.Context, kind, who string) error {
	for {
		for _, e := range w.seen {
			if e.Kind == kind && e.Worker == who {
				return nil
			}
		}
		if err := w.read(ctx); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(60 * time.Millisecond):
		}
	}
}

func (w *worker) mark(ctx context.Context, label string) error {
	return w.call(ctx, "POST", "/lab/"+label, Checkpoint{w.identity.Worker, len(w.seen)}, nil)
}

func (w *worker) claim(ctx context.Context) (Event, error) {
	reportedBusy := false
	for {
		e, err := w.post(ctx, actionPath+"claim", w.identity)
		if err == nil {
			return e, nil
		}
		if err != (refusal{409, "lease_active"}) {
			return Event{}, err
		}
		if !reportedBusy {
			if err := w.mark(ctx, "busy"); err != nil {
				return Event{}, err
			}
			reportedBusy = true
		}
		select {
		case <-ctx.Done():
			return Event{}, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func runWorker(ctx context.Context, base string) error {
	name, err := os.Hostname()
	if err != nil {
		return err
	}
	if name != "alpha" && name != "bravo" {
		return fmt.Errorf("unexpected guest hostname %q", name)
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return err
	}
	w := worker{base: base, identity: Command{Worker: name, Boot: strings.TrimSpace(string(boot))}}
	if err := w.nativeView(ctx, "pending"); err != nil {
		return err
	}
	if _, err := w.post(ctx, "members", w.identity); err != nil {
		return err
	}
	for _, id := range []string{"alpha", "bravo"} {
		if err := w.waitFor(ctx, "worker.joined", id); err != nil {
			return err
		}
	}
	if name == "bravo" {
		if err := w.waitFor(ctx, "action.progress", "alpha"); err != nil {
			return err
		}
	}
	g, err := w.claim(ctx)
	if err != nil {
		return err
	}
	c := w.identity
	c.Attempt = g.Attempt
	total := 0
	for i := 1; i <= 50; i++ {
		total += i
	}
	c.Proof = &Proof{Through: 50, Total: total}
	if _, err := w.post(ctx, actionPath+"progress", c); err != nil {
		return err
	}
	if name == "alpha" {
		if err := w.waitFor(ctx, "action.progress", "alpha"); err != nil {
			return err
		}
		// A barrier keeps the worker at partial work while the host freezes its VM.
		if err := w.mark(ctx, "halfway"); err != nil {
			return err
		}
		if err := w.waitFor(ctx, "result.accepted", "bravo"); err != nil {
			return err
		}
	}
	for i := 51; i <= 100; i++ {
		total += i
	}
	c.Proof = &Proof{ID: fmt.Sprintf("%s-%d", name, g.Attempt), Through: 100, Total: total}
	result, err := w.post(ctx, actionPath+"results", c)
	if err != nil {
		return err
	}
	again, err := w.post(ctx, actionPath+"results", c)
	if err != nil {
		return err
	}
	if result.Revision != again.Revision {
		return fmt.Errorf("result redelivery created a revision")
	}
	if name == "bravo" {
		if err := w.waitFor(ctx, "result.accepted", "bravo"); err != nil {
			return err
		}
		if err := w.mark(ctx, "winner"); err != nil {
			return err
		}
	}
	if err := w.waitFor(ctx, "result.late", "alpha"); err != nil {
		return err
	}
	if err := w.nativeView(ctx, "succeeded"); err != nil {
		return err
	}
	return w.mark(ctx, "done/"+name)
}
