package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// backend is where the loop reads its inputs and writes its events: the
// project store opened directly (-data), or a running hub through its API
// (-hub).
type backend interface {
	Evolution(ctx context.Context) (swarm.Evolution, error)
	AddDirective(ctx context.Context, kind, text string) error
	// AppendLoop records one loop event. A refused duplicate or a step of
	// a closed mission wraps swarm.ErrConflict.
	AppendLoop(ctx context.Context, in swarm.LoopEventIn) error
	// Hints are the red doctor checks and the failed or blocked attempts.
	Hints(ctx context.Context) []hint
	// ScreenPath is where a screenshot is written; "" when the backend
	// cannot hold screenshots.
	ScreenPath(name string) string
	Close() error
}

// storeBackend is the project store, opened with its lock.
type storeBackend struct{ s *swarm.Store }

func (b storeBackend) Evolution(context.Context) (swarm.Evolution, error) {
	return b.s.Evolution(), nil
}

func (b storeBackend) AddDirective(_ context.Context, kind, text string) error {
	_, err := b.s.AddDirective(kind, text, "selfloop")
	return err
}

func (b storeBackend) AppendLoop(_ context.Context, in swarm.LoopEventIn) error {
	_, err := b.s.AppendLoop(in)
	return err
}

func (b storeBackend) Hints(context.Context) []hint {
	return append(doctorHints(b.s), attemptHints(b.s, maxAttemptHints)...)
}

func (b storeBackend) ScreenPath(name string) string {
	p, err := b.s.ScreenPath(name)
	if err != nil {
		return ""
	}
	return p
}

func (b storeBackend) Close() error { return b.s.Close() }

// hubBackend talks to a running hub. Two shapes:
//
//   - unix:/path/to/swarmd.sock: the daemon socket, as the console uses it
//     for admin POSTs. Paths are /v1/p/<project>/... and the project is
//     created if absent. The socket's file mode is the authentication.
//   - http(s)://host[:port]: the console. Paths are
//     /console/v1/p/<project>/... and the POSTs need an admin: a bearer
//     token (-hub-token-file) for an authenticating proxy, or a trusted
//     identity header (-hub-header) on a loopback console.
type hubBackend struct {
	http    *http.Client
	base    string // scheme and host
	prefix  string // path prefix of the project's routes
	project string
	headers http.Header
}

// newHub parses -hub and prepares the client. It creates the project
// through the daemon socket when absent.
func newHub(ctx context.Context, cfg config) (*hubBackend, error) {
	h := &hubBackend{project: cfg.Project, headers: http.Header{}}
	switch {
	case strings.HasPrefix(cfg.Hub, "unix:"):
		sock := strings.TrimPrefix(strings.TrimPrefix(cfg.Hub, "unix:"), "//")
		if sock == "" {
			return nil, errors.New("-hub unix: needs a socket path")
		}
		h.http = &http.Client{Timeout: time.Minute, Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", sock)
			},
		}}
		h.base = "http://swarmd"
		h.prefix = "/v1/p/" + url.PathEscape(cfg.Project)
	case strings.HasPrefix(cfg.Hub, "http://") || strings.HasPrefix(cfg.Hub, "https://"):
		u, err := url.Parse(cfg.Hub)
		if err != nil || u.Host == "" {
			return nil, fmt.Errorf("invalid -hub %q", cfg.Hub)
		}
		h.http = &http.Client{Timeout: time.Minute}
		h.base = strings.TrimSuffix(cfg.Hub, "/")
		h.prefix = "/console/v1/p/" + url.PathEscape(cfg.Project)
	default:
		return nil, fmt.Errorf("-hub must be unix:<socket> or an http(s) URL, not %q", cfg.Hub)
	}
	if cfg.HubTokenFile != "" {
		b, err := os.ReadFile(cfg.HubTokenFile)
		if err != nil {
			return nil, fmt.Errorf("-hub-token-file: %w", err)
		}
		tok := strings.TrimSpace(string(b))
		if tok == "" {
			return nil, errors.New("-hub-token-file is empty")
		}
		h.headers.Set("Authorization", "Bearer "+tok)
	}
	if cfg.HubHeader != "" {
		name, value, ok := strings.Cut(cfg.HubHeader, ":")
		if !ok || strings.TrimSpace(name) == "" {
			return nil, errors.New("-hub-header must be Name: value")
		}
		h.headers.Set(strings.TrimSpace(name), strings.TrimSpace(value))
	}
	if strings.HasPrefix(cfg.Hub, "unix:") {
		body := map[string]string{"title": cfg.Title}
		if code, raw, err := h.do(ctx, "GET", "/v1/projects/"+url.PathEscape(cfg.Project), nil, nil); err != nil {
			return nil, err
		} else if code == 404 {
			if code, raw, err = h.do(ctx, "PUT", "/v1/projects/"+url.PathEscape(cfg.Project), body, nil); err != nil {
				return nil, err
			} else if code/100 != 2 {
				return nil, fmt.Errorf("create project %s: %d %s", cfg.Project, code, clip(string(raw), 300))
			}
		} else if code != 200 {
			return nil, fmt.Errorf("project %s: %d %s", cfg.Project, code, clip(string(raw), 300))
		}
	}
	return h, nil
}

// do sends one request to path (absolute on the hub) and decodes a 2xx
// JSON answer into out.
func (h *hubBackend) do(ctx context.Context, method, path string, in, out any) (int, []byte, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, h.base+path, body)
	if err != nil {
		return 0, nil, err
	}
	for k, v := range h.headers {
		req.Header[k] = v
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := h.http.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("hub %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if out != nil && resp.StatusCode/100 == 2 {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, raw, fmt.Errorf("hub %s %s: %w", method, path, err)
		}
	}
	return resp.StatusCode, raw, nil
}

// call is do for the project's routes, with a non-2xx answer as an error.
func (h *hubBackend) call(ctx context.Context, method, route string, in, out any) error {
	code, raw, err := h.do(ctx, method, h.prefix+route, in, out)
	if err != nil {
		return err
	}
	if code/100 == 2 {
		return nil
	}
	msg := strings.TrimSpace(string(raw))
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &e) == nil && e.Error != "" {
		msg = e.Error
	}
	err = fmt.Errorf("hub %s %s: %d %s", method, route, code, clip(msg, 500))
	switch code {
	case http.StatusConflict:
		return fmt.Errorf("%w: %s", swarm.ErrConflict, err.Error())
	case http.StatusNotFound:
		return fmt.Errorf("%w: %s", swarm.ErrMissing, err.Error())
	}
	return err
}

func (h *hubBackend) Evolution(ctx context.Context) (swarm.Evolution, error) {
	var ev swarm.Evolution
	err := h.call(ctx, "GET", "/evolution", nil, &ev)
	return ev, err
}

func (h *hubBackend) AddDirective(ctx context.Context, kind, text string) error {
	return h.call(ctx, "POST", "/directives", map[string]string{"kind": kind, "text": text}, nil)
}

func (h *hubBackend) AppendLoop(ctx context.Context, in swarm.LoopEventIn) error {
	return h.call(ctx, "POST", "/evolution/events", in, nil)
}

// Hints reads the doctor and the attempts through the API. Unlike the
// in-process doctor, the hub's has its scheduler and socket, so every
// check can be red. Blocked todos are not listed by the API and are left
// out.
func (h *hubBackend) Hints(ctx context.Context) []hint {
	var out []hint
	var doc swarm.Doctor
	var ev swarm.Evolution
	_ = h.call(ctx, "GET", "/evolution", nil, &ev)
	if err := h.call(ctx, "GET", "/doctor", nil, &doc); err == nil {
		out = append(out, redChecks(doc, ev.Head)...)
	}
	var att struct {
		Attempts []swarm.Attempt `json:"attempts"`
	}
	if err := h.call(ctx, "GET", "/attempts?limit=0", nil, &att); err == nil {
		var failed []hint
		for _, a := range att.Attempts {
			if h, ok := attemptHint(a); ok {
				failed = append(failed, h)
			}
		}
		out = append(out, failed[max(0, len(failed)-maxAttemptHints):]...)
	}
	return out
}

func (h *hubBackend) ScreenPath(string) string { return "" }
func (h *hubBackend) Close() error           { return nil }

// redChecks turns the red checks of a doctor report into hints.
func redChecks(d swarm.Doctor, head uint64) []hint {
	var out []hint
	for _, c := range d.Checks {
		if c.Status != swarm.Red {
			continue
		}
		text := fmt.Sprintf("red doctor check %q: %s", c.Title, clip(c.Detail, 600))
		if c.Fix != "" {
			text += " (suggested fix: " + clip(c.Fix, 300) + ")"
		}
		out = append(out, hint{Key: "doctor-" + c.ID, Text: text, Cause: autopilot.Cause{Node: "doctor/" + c.ID, Event: head}})
	}
	return out
}

// attemptHint is the hint of a failed or timed out attempt.
func attemptHint(a swarm.Attempt) (hint, bool) {
	if a.Outcome != swarm.OutcomeFailed && a.Outcome != swarm.OutcomeTimedOut {
		return hint{}, false
	}
	reason := a.Error
	if reason == "" {
		reason = "no reason recorded"
	}
	key := fmt.Sprintf("attempt-%s/%s-%d", a.Mission, a.Action, a.N)
	text := fmt.Sprintf("scheduler attempt %d of %s/%s %s: %s", a.N, a.Mission, a.Action, strings.ReplaceAll(a.Outcome, "_", " "), clip(reason, 500))
	return hint{Key: key, Text: text, Cause: autopilot.Cause{Node: "attempt/" + a.Mission + "/" + a.Action, Event: a.EndRev}}, true
}

// openBackend opens the store (-data) or connects to the hub (-hub).
func openBackend(ctx context.Context, cfg config) (backend, error) {
	if cfg.Hub != "" {
		return newHub(ctx, cfg)
	}
	s, err := openStore(cfg)
	if err != nil {
		return nil, err
	}
	return storeBackend{s}, nil
}
