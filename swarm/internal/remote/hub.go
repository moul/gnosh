// Package remote runs a project's sessions on worker processes elsewhere.
//
// A worker polls the hub over HTTP with its own bearer token, runs each
// ensure or inspect it is handed with a driver on its own machine, and posts
// the report back. The hub is a swarm.Engine and a swarm.Pool: the
// scheduler names the attempt's worker from the connected ones, and every
// later call for that attempt goes to the same worker, which holds the
// session. Nothing is pushed to a worker; it only ever dials out.
package remote

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/runlog"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// Driver is the value a project's driver takes to run on remote workers.
const Driver = swarm.RemoteDriver

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// Status is what the hub knows of one worker.
type Status = swarm.WorkerStatus

// Request is one engine call handed to a worker.
type Request struct {
	ID   uint64    `json:"id"`
	Verb string    `json:"verb"`
	Job  swarm.Job `json:"job"`
}

// Reply is a worker's answer to one Request.
type Reply struct {
	ID     uint64       `json:"id"`
	Report swarm.Report `json:"report"`
	Error  string       `json:"error,omitempty"`
	// Trace is the run's captured conversation as the worker's driver wrote
	// it; the hub stores it where a local driver would have, so the run page
	// reads a remote run like a local one.
	Trace *runlog.Trace `json:"trace,omitempty"`
}

type result struct {
	report swarm.Report
	err    error
}

type pending struct {
	req   Request
	reply chan result
}

type worker struct {
	Status
	hash    [32]byte
	queue   []*pending
	taken   map[uint64]*pending
	wake    chan struct{}
	polling int
}

// Hub is the engine side. Configure the exported fields before first use.
type Hub struct {
	Wait  time.Duration // how long a poll is held open (default 8s)
	Stale time.Duration // a worker unseen this long gets no new work (default 45s)
	Now   func() time.Time

	mu      sync.Mutex
	seq     uint64
	workers map[string]*worker
}

// LoadTokens reads "name sha256:<hex>" lines; blank lines and # comments are
// skipped. Only the digest of a token is ever on the hub's disk.
func LoadTokens(path string) (*Hub, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseTokens(f)
}

// ParseTokens is LoadTokens on a reader.
func ParseTokens(r io.Reader) (*Hub, error) {
	h := &Hub{workers: map[string]*worker{}}
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 || !namePattern.MatchString(fields[0]) || !strings.HasPrefix(fields[1], "sha256:") {
			return nil, fmt.Errorf("worker tokens line %d: want \"name sha256:<hex>\"", n)
		}
		raw, err := hex.DecodeString(strings.TrimPrefix(fields[1], "sha256:"))
		if err != nil || len(raw) != 32 {
			return nil, fmt.Errorf("worker tokens line %d: bad digest", n)
		}
		if h.workers[fields[0]] != nil {
			return nil, fmt.Errorf("worker tokens line %d: %s listed twice", n, fields[0])
		}
		w := &worker{Status: Status{Name: fields[0]}, taken: map[uint64]*pending{}, wake: make(chan struct{}, 1)}
		copy(w.hash[:], raw)
		h.workers[fields[0]] = w
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(h.workers) == 0 {
		return nil, errors.New("worker tokens: no worker listed")
	}
	return h, nil
}

// Digest is the line a token file carries for a token.
func Digest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func (h *Hub) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

func (h *Hub) wait() time.Duration {
	if h.Wait > 0 {
		return h.Wait
	}
	return 8 * time.Second
}

func (h *Hub) stale() time.Duration {
	if h.Stale > 0 {
		return h.Stale
	}
	return 45 * time.Second
}

// live reports whether w polled recently or is polling now. Callers hold mu.
func (h *Hub) live(w *worker) bool {
	return w.polling > 0 || (!w.LastSeen.IsZero() && h.now().Sub(w.LastSeen) < h.stale())
}

// Idle implements swarm.Pool: the first connected worker, by name, that
// holds no active attempt.
func (h *Hub) Idle(busy map[string]bool) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	names := make([]string, 0, len(h.workers))
	for name, w := range h.workers {
		if !busy[name] && h.live(w) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

// Workers lists every configured worker, by name.
func (h *Hub) Workers() []Status {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Status, 0, len(h.workers))
	for _, w := range h.workers {
		s := w.Status
		s.Connected = h.live(w)
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Call implements swarm.Engine. The job goes to the worker the scheduler
// pinned the attempt to; a worker that is not connected is an error the
// scheduler retries on its next poll, never a reason to move the session.
func (h *Hub) Call(ctx context.Context, verb string, job swarm.Job) (swarm.Report, error) {
	h.mu.Lock()
	w := h.workers[job.Worker]
	if w == nil {
		h.mu.Unlock()
		return swarm.Report{}, fmt.Errorf("no remote worker named %q", job.Worker)
	}
	if !h.live(w) {
		h.mu.Unlock()
		return swarm.Report{}, fmt.Errorf("remote worker %s is not connected", w.Name)
	}
	h.seq++
	p := &pending{req: Request{ID: h.seq, Verb: verb, Job: job}, reply: make(chan result, 1)}
	w.queue = append(w.queue, p)
	select {
	case w.wake <- struct{}{}:
	default:
	}
	h.mu.Unlock()
	select {
	case r := <-p.reply:
		return r.report, r.err
	case <-ctx.Done():
		h.mu.Lock()
		w.queue = removePending(w.queue, p)
		delete(w.taken, p.req.ID)
		h.mu.Unlock()
		return swarm.Report{}, fmt.Errorf("remote worker %s: %w", w.Name, ctx.Err())
	}
}

func removePending(q []*pending, p *pending) []*pending {
	for i, x := range q {
		if x == p {
			return append(q[:i], q[i+1:]...)
		}
	}
	return q
}

func (h *Hub) auth(r *http.Request) *worker {
	name := r.Header.Get("X-Swarm-Worker")
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(token))
	h.mu.Lock()
	defer h.mu.Unlock()
	w := h.workers[name]
	if w == nil {
		// Spend the same comparison so a wrong name is not faster.
		subtle.ConstantTimeCompare(sum[:], make([]byte, 32))
		return nil
	}
	if subtle.ConstantTimeCompare(sum[:], w.hash[:]) != 1 {
		return nil
	}
	return w
}

// Handler serves POST /poll and POST /reply for workers, and nothing else.
// Mount it under a prefix with http.StripPrefix.
func (h *Hub) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /poll", h.poll)
	mux.HandleFunc("POST /reply", h.reply)
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Cache-Control", "no-store")
		if h.auth(r) == nil {
			http.Error(rw, "unauthorized", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(rw, r)
	})
}

func (h *Hub) poll(rw http.ResponseWriter, r *http.Request) {
	w := h.auth(r)
	var hello struct {
		Version string `json:"version"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&hello)
	// The console's server has a short write timeout; a held poll needs longer.
	_ = http.NewResponseController(rw).SetWriteDeadline(time.Now().Add(h.wait() + 10*time.Second))
	h.mu.Lock()
	w.LastSeen = h.now()
	if len(hello.Version) <= 80 {
		w.Version = hello.Version
	}
	w.polling++
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		w.polling--
		w.LastSeen = h.now()
		h.mu.Unlock()
	}()
	timer := time.NewTimer(h.wait())
	defer timer.Stop()
	for {
		h.mu.Lock()
		if len(w.queue) > 0 {
			p := w.queue[0]
			w.queue = w.queue[1:]
			w.taken[p.req.ID] = p
			h.mu.Unlock()
			rw.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(rw).Encode(p.req); err != nil {
				h.mu.Lock()
				if w.taken[p.req.ID] == p {
					delete(w.taken, p.req.ID)
					w.queue = append([]*pending{p}, w.queue...)
				}
				h.mu.Unlock()
			}
			return
		}
		h.mu.Unlock()
		select {
		case <-w.wake:
		case <-timer.C:
			rw.WriteHeader(http.StatusNoContent)
			return
		case <-r.Context().Done():
			return
		}
	}
}

func (h *Hub) reply(rw http.ResponseWriter, r *http.Request) {
	w := h.auth(r)
	var rep Reply
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&rep); err != nil {
		http.Error(rw, "bad reply", http.StatusBadRequest)
		return
	}
	h.mu.Lock()
	p := w.taken[rep.ID]
	delete(w.taken, rep.ID)
	w.LastSeen = h.now()
	if p != nil {
		w.Calls++
		w.Last = p.req.Job.Key
		if rep.Error != "" {
			w.Errors++
		}
	}
	h.mu.Unlock()
	if p == nil {
		// The caller gave up; ensure is idempotent and the next poll asks again.
		rw.WriteHeader(http.StatusGone)
		return
	}
	if rep.Trace != nil && filepath.IsAbs(p.req.Job.Control) && p.req.Job.Key != "" {
		// The directory comes from the hub's own request, never from the worker.
		dir := filepath.Join(p.req.Job.Control, p.req.Job.Key)
		if err := os.MkdirAll(dir, 0o700); err == nil {
			_ = rep.Trace.Save(dir)
		}
	}
	res := result{report: rep.Report}
	if rep.Error != "" {
		res = result{err: fmt.Errorf("remote worker %s: %s", w.Name, rep.Error)}
	}
	p.reply <- res
	rw.WriteHeader(http.StatusNoContent)
}
