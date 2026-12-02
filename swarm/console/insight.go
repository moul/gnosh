package console

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/logring"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

func daemonClient(socket string) *http.Client {
	transport := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	return &http.Client{Timeout: 4 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// insightRoutes registers the read-only views' JSON routes. Each is a GET
// that reads the daemon's diagnostic API; a later role check wraps them
// together with the feed.
func insightRoutes(mux *http.ServeMux, cfg Config) {
	var client *http.Client
	if cfg.DaemonSocket != "" {
		client = daemonClient(cfg.DaemonSocket)
	}
	get := func(ctx context.Context, path string, query url.Values) ([]byte, int, error) {
		u := url.URL{Scheme: "http", Host: "swarm", Path: path, RawQuery: query.Encode()}
		req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
		if err != nil {
			return nil, 0, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, 0, err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		return body, resp.StatusCode, err
	}
	send := func(w http.ResponseWriter, code int, body []byte) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write(body)
	}
	sendJSON := func(w http.ResponseWriter, code int, v any) {
		body, _ := json.Marshal(v)
		send(w, code, append(body, '\n'))
	}
	// proxy forwards the named query parameters to a daemon route.
	proxy := func(path func(*http.Request) string, params ...string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if client == nil {
				sendJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "this view needs a Swarm daemon: start the console with -data or -daemon-socket"})
				return
			}
			q := url.Values{}
			for _, p := range params {
				if v := r.URL.Query().Get(p); v != "" {
					q.Set(p, v)
				}
			}
			body, code, err := get(r.Context(), scope(r, path(r)), q)
			if err != nil {
				cfg.Log.Logf(logring.Warn, "console", "", "", "", "daemon %s: %v", scope(r, path(r)), err)
				sendJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "daemon unavailable"})
				return
			}
			send(w, code, body)
		}
	}
	fixed := func(p string) func(*http.Request) string { return func(*http.Request) string { return p } }
	mux.HandleFunc("GET /console/v1/projects", proxy(fixed("/v1/projects")))
	var historyMu sync.Mutex
	histories := map[string]*doctorHistory{}
	// Every view route exists unscoped (the default project) and scoped
	// to a project: /console/v1/p/{project}/...
	for _, base := range []string{"/console/v1", "/console/v1/p/{project}"} {
		controlRoutes(mux, base, client, get)
		insightProjectRoutes(mux, cfg, base, client, proxy, fixed, sendJSON, get, func(project string) *doctorHistory {
			historyMu.Lock()
			defer historyMu.Unlock()
			if histories[project] == nil {
				histories[project] = &doctorHistory{limit: 360}
			}
			return histories[project]
		})
	}
}

// scope rewrites a daemon /v1 path to the request's project.
func scope(r *http.Request, path string) string {
	if id := r.PathValue("project"); id != "" && strings.HasPrefix(path, "/v1/") && path != "/v1/projects" {
		return "/v1/p/" + url.PathEscape(id) + strings.TrimPrefix(path, "/v1")
	}
	return path
}

func insightProjectRoutes(mux *http.ServeMux, cfg Config, base string, client *http.Client,
	proxy func(func(*http.Request) string, ...string) http.HandlerFunc, fixed func(string) func(*http.Request) string,
	sendJSON func(http.ResponseWriter, int, any), get getter, historyOf func(string) *doctorHistory) {
	mux.HandleFunc("GET "+base+"/graph", proxy(fixed("/v1/graph"), "rev"))
	mux.HandleFunc("GET "+base+"/notes", proxy(fixed("/v1/notes")))
	mux.HandleFunc("GET "+base+"/goals/{id}/scores", proxy(func(r *http.Request) string { return "/v1/goals/" + url.PathEscape(r.PathValue("id")) + "/scores" }))
	mux.HandleFunc("GET "+base+"/history", proxy(fixed("/v1/journal"), "after", "limit", "mission", "build"))
	mux.HandleFunc("GET "+base+"/history/state", proxy(fixed("/v1/journal/state"), "rev"))
	mux.HandleFunc("GET "+base+"/metrics", proxy(fixed("/v1/metrics")))
	mux.HandleFunc("GET "+base+"/mem", proxy(fixed("/v1/mem")))
	mux.HandleFunc("GET "+base+"/mem/{id}", proxy(func(r *http.Request) string { return "/v1/mem/" + url.PathEscape(r.PathValue("id")) }))
	mux.HandleFunc("GET "+base+"/mem/{id}/stack", proxy(func(r *http.Request) string { return "/v1/mem/" + url.PathEscape(r.PathValue("id")) + "/stack" }, "session", "rev"))
	mux.HandleFunc("GET "+base+"/attempts", proxy(fixed("/v1/attempts"), "mission", "action", "session", "worker", "build", "model", "limit"))
	mux.HandleFunc("GET "+base+"/exec/{id}/{action...}", proxy(func(r *http.Request) string {
		parts := strings.Split(r.PathValue("action"), "/")
		for i, p := range parts {
			parts[i] = url.PathEscape(p)
		}
		return "/v1/exec/" + url.PathEscape(r.PathValue("id")) + "/" + strings.Join(parts, "/")
	}))
	logs := proxy(fixed("/v1/logs"), "after", "limit", "level", "mission", "session", "source", "q")
	mux.HandleFunc("GET "+base+"/logs", func(w http.ResponseWriter, r *http.Request) {
		if client != nil {
			logs(w, r)
			return
		}
		// Without a daemon the console's own lines are the log.
		q := r.URL.Query()
		var after, limit uint64
		for name, dst := range map[string]*uint64{"after": &after, "limit": &limit} {
			if v := q.Get(name); v != "" {
				n, err := strconv.ParseUint(v, 10, 32)
				if err != nil {
					sendJSON(w, 400, map[string]string{"error": "invalid " + name})
					return
				}
				*dst = n
			}
		}
		entries, last := cfg.Log.Query(logring.Filter{After: after, Level: q.Get("level"), Mission: q.Get("mission"), Session: q.Get("session"), Source: q.Get("source"), Text: q.Get("q"), Limit: int(limit)})
		sendJSON(w, 200, map[string]any{"last": last, "capacity": cfg.Log.Cap(), "entries": entries})
	})
	history := func(r *http.Request) *doctorHistory { return historyOf(r.PathValue("project")) }
	mux.HandleFunc("GET "+base+"/doctor", func(w http.ResponseWriter, r *http.Request) {
		d := doctor(r.Context(), client != nil, func(ctx context.Context, p string, q url.Values) ([]byte, int, error) {
			return get(ctx, scope(r, p), q)
		})
		for i := range d.Checks {
			if d.Checks[i].Area == "" {
				d.Checks[i].Area = swarm.CheckArea(d.Checks[i].ID)
			}
		}
		history(r).add(d)
		sendJSON(w, 200, d)
	})
	mux.HandleFunc("GET "+base+"/doctor/history", func(w http.ResponseWriter, r *http.Request) {
		h := history(r)
		sendJSON(w, 200, map[string]any{"limit": h.limit, "runs": h.list()})
	})
}

// doctorRun is one doctor result, kept for the per-check status history.
type doctorRun struct {
	At     time.Time         `json:"at"`
	Status string            `json:"status"`
	Checks map[string]string `json:"checks"`
}

// doctorHistory is a bounded ring of doctor runs, newest last. A run less
// than a second after the previous one replaces it, so polling from
// several tabs does not flood the ring.
type doctorHistory struct {
	mu    sync.Mutex
	limit int
	runs  []doctorRun
}

func (h *doctorHistory) add(d swarm.Doctor) {
	run := doctorRun{At: d.Now, Status: d.Status, Checks: make(map[string]string, len(d.Checks))}
	for _, c := range d.Checks {
		run.Checks[c.ID] = c.Status
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if n := len(h.runs); n > 0 && run.At.Sub(h.runs[n-1].At) < time.Second {
		h.runs[n-1] = run
		return
	}
	h.runs = append(h.runs, run)
	if len(h.runs) > h.limit {
		h.runs = append([]doctorRun(nil), h.runs[len(h.runs)-h.limit:]...)
	}
}

func (h *doctorHistory) list() []doctorRun {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]doctorRun{}, h.runs...)
}

type getter func(context.Context, string, url.Values) ([]byte, int, error)

// doctor adds the console's own checks to the daemon's.
func doctor(ctx context.Context, daemon bool, get getter) swarm.Doctor {
	now := time.Now().UTC()
	out := swarm.Doctor{Now: now}
	console := swarm.Check{ID: "console", Title: "Console serves", Status: swarm.Green, Detail: "read-only views over GET"}
	if !daemon {
		out.Checks = []swarm.Check{console, {ID: "daemon", Title: "Daemon up", Status: swarm.Amber, Detail: "the console shows its synthetic demo journal; no daemon is attached", Fix: "start the console with -data DIR (in-process swarmd) or -daemon-socket PATH"}}
		out.Status = swarm.Worst(out.Checks)
		return out
	}
	started := time.Now()
	body, code, err := get(ctx, "/v1/doctor", nil)
	rtt := time.Since(started)
	var d swarm.Doctor
	if err == nil && code == 200 {
		err = json.NewDecoder(bytes.NewReader(body)).Decode(&d)
	} else if err == nil {
		err = fmt.Errorf("daemon answered HTTP %d", code)
	}
	if err != nil {
		out.Checks = []swarm.Check{console, {ID: "daemon", Title: "Daemon up", Status: swarm.Red, Detail: err.Error(), Fix: "start swarmd on its state directory, or check the -daemon-socket path"}}
		out.Status = swarm.Worst(out.Checks)
		return out
	}
	out.Checks = append([]swarm.Check{console}, d.Checks...)
	skew := now.Sub(d.Now)
	if skew < 0 {
		skew = -skew
	}
	sync := swarm.Check{ID: "skew", Title: "Console and daemon clocks agree", Status: swarm.Green, Detail: fmt.Sprintf("skew %s, round trip %s", skew.Round(time.Millisecond), rtt.Round(time.Millisecond))}
	if skew > 2*time.Second+rtt {
		sync.Status, sync.Fix = swarm.Amber, "sync both hosts' clocks with NTP"
	}
	out.Checks = append(out.Checks, sync)
	out.Status = swarm.Worst(out.Checks)
	return out
}
