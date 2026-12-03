package swarm

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/logring"
)

// ---------------------------------------------------------------- metrics

// Sample is the state of the store just after one second of changes.
type Sample struct {
	At       time.Time      `json:"at"`
	Rev      uint64         `json:"rev"`
	Missions map[string]int `json:"missions"` // by mission status
	Todos    map[string]int `json:"todos"`    // by action status
	Active   int            `json:"active"`   // attempts holding a worker, including those waiting for input
	Done     int            `json:"done"`     // cumulative successes
	Failed   int            `json:"failed"`   // cumulative failures
	Retries  int            `json:"retries"`  // cumulative retries: driver errors retried at the next poll, and attempts retried by policy
}

// series is a bounded time series rebuilt from the journal at load and
// extended by each new entry. It is guarded by the store lock.
type series struct {
	limit     int
	samples   []Sample
	actions   map[string]map[string]string
	started   map[string]time.Time
	latencies []float64 // seconds from start to end of the most recent runs
	done      int
	failed    int
	retries   int
}

func newSeries(limit int) *series {
	return &series{limit: limit, actions: map[string]map[string]string{}, started: map[string]time.Time{}}
}

func (s *series) observe(e JournalEntry, _ []JournalEntry) {
	if e.Mission == "" {
		return // graph entries are not todos
	}
	if s.actions[e.Mission] == nil {
		s.actions[e.Mission] = map[string]string{}
	}
	key := e.Mission + "/" + e.Action
	for _, id := range e.Actions {
		if _, ok := s.actions[e.Mission][id]; !ok {
			s.actions[e.Mission][id] = Pending
		}
	}
	switch e.Kind {
	case JournalError:
		s.retries++
	case JournalStatus:
		s.actions[e.Mission][e.Action] = e.To
		if e.To == Pending && activeAttempt(e.From) {
			s.retries++ // an attempt failed and its policy retries it
		}
		switch e.To {
		case Starting, Running, Waiting:
			if _, ok := s.started[key]; !ok {
				s.started[key] = e.At
			}
		case Succeeded, Failed:
			if e.To == Succeeded {
				s.done++
			} else {
				s.failed++
			}
			if at, ok := s.started[key]; ok {
				s.latencies = append(s.latencies, e.At.Sub(at).Seconds())
				if len(s.latencies) > 2000 {
					s.latencies = s.latencies[len(s.latencies)-2000:]
				}
				delete(s.started, key)
			}
		}
	}
	sample := Sample{At: e.At.Truncate(time.Second), Rev: e.Rev, Missions: map[string]int{}, Todos: map[string]int{}, Done: s.done, Failed: s.failed, Retries: s.retries}
	for _, actions := range s.actions {
		m := Mission{}
		for _, status := range actions {
			sample.Todos[status]++
			if activeAttempt(status) {
				sample.Active++
			}
			m.Actions = append(m.Actions, Action{Status: status})
		}
		sample.Missions[m.status()]++
	}
	if n := len(s.samples); n > 0 && s.samples[n-1].At.Equal(sample.At) {
		s.samples[n-1] = sample
		return
	}
	s.samples = append(s.samples, sample)
	if len(s.samples) > s.limit {
		s.samples = slices.Delete(s.samples, 0, len(s.samples)-s.limit)
	}
}

// Metrics is the GET /v1/metrics reply.
type Metrics struct {
	Now         time.Time `json:"now"`
	Workers     int       `json:"workers"`
	Samples     []Sample  `json:"samples"`
	Latency     Latency   `json:"latency"`
	Totals      Sample    `json:"totals"`
	Utilisation float64   `json:"utilisation"` // active sessions over workers, now
	PerMinute   int       `json:"done_last_minute"`
	// Build is this daemon's build; Versions compares attempts by build,
	// engine version and model.
	Build    string        `json:"build,omitempty"`
	Versions []VersionStat `json:"versions,omitempty"`
}

// Latency is the start-to-end time of finished todos, in seconds.
type Latency struct {
	Count int     `json:"count"`
	P50   float64 `json:"p50"`
	P90   float64 `json:"p90"`
	Max   float64 `json:"max"`
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	i := int(p*float64(len(sorted)-1) + .5)
	return sorted[i]
}

// Metrics returns the series and its summaries.
func (s *Store) Metrics(workers int) Metrics {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	out := Metrics{Now: now, Workers: workers, Samples: slices.Clone(s.series.samples)}
	lat := slices.Clone(s.series.latencies)
	sort.Float64s(lat)
	out.Latency = Latency{Count: len(lat), P50: percentile(lat, .5), P90: percentile(lat, .9)}
	if len(lat) > 0 {
		out.Latency.Max = lat[len(lat)-1]
	}
	if n := len(out.Samples); n > 0 {
		out.Totals = out.Samples[n-1]
		if workers > 0 {
			out.Utilisation = float64(out.Totals.Active) / float64(workers)
		}
		for i := n - 1; i >= 0; i-- {
			if now.Sub(out.Samples[i].At) > time.Minute {
				out.PerMinute = out.Totals.Done - out.Samples[i].Done
				break
			}
			if i == 0 {
				out.PerMinute = out.Totals.Done
			}
		}
	}
	if out.Samples == nil {
		out.Samples = []Sample{}
	}
	return out
}

// ---------------------------------------------------------------- mem

// MemNote is one thought, fact or rule a session left in mem.
type MemNote struct {
	Name string `json:"name"`
	Text string `json:"text"`
	By   string `json:"by,omitempty"` // the session
}

// SessionNotes is what a driver writes, as mem.json beside its receipt in
// the run's control directory, to show what its session keeps in mem: the
// thoughts on its frame and the project's facts and rules it read or set.
type SessionNotes struct {
	Session  string    `json:"session"`
	Frame    string    `json:"frame"`
	Thoughts []MemNote `json:"thoughts,omitempty"`
	Facts    []MemNote `json:"facts,omitempty"`
	Rules    []MemNote `json:"rules,omitempty"`
}

// MemTodo is one todo of the mission's mem, as gnosh models it: a frame
// with the todos under it.
type MemTodo struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Prompt    string     `json:"prompt,omitempty"`
	Kind      string     `json:"kind"`
	State     string     `json:"state"` // open, doing, done, dropped, blocked, waiting
	Parallel  bool       `json:"parallel,omitempty"`
	HeldBy    string     `json:"held_by,omitempty"`
	RunKey    string     `json:"run_key,omitempty"`
	Result    string     `json:"result,omitempty"`
	Error     string     `json:"error,omitempty"`
	DependsOn []string   `json:"depends_on,omitempty"`
	Thoughts  []MemNote  `json:"thoughts,omitempty"`
	Todos     []*MemTodo `json:"todos,omitempty"`
}

// MemSession is one session that worked on the mission.
type MemSession struct {
	ID     string   `json:"id"`
	State  string   `json:"state"` // working, waiting or ended
	Holds  []string `json:"holds"`
	Frames []string `json:"frames"`
}

// MemView is a mission's mem: one gnosh project shared by its sessions.
type MemView struct {
	Mission  string       `json:"mission"`
	Revision uint64       `json:"revision"`
	Open     int          `json:"open"`
	Done     int          `json:"done"`
	Todos    []*MemTodo   `json:"todos"`
	Sessions []MemSession `json:"sessions"`
	Facts    []MemNote    `json:"facts"`
	Rules    []MemNote    `json:"rules"`
}

var memState = map[string]string{Pending: "open", Starting: "doing", Running: "doing", Waiting: "waiting", Succeeded: "done", Failed: "dropped", Blocked: "blocked"}

func readNotes(path string) (SessionNotes, bool) {
	var n SessionNotes
	data, err := os.ReadFile(path)
	if err != nil || len(data) > 1<<20 || json.Unmarshal(data, &n) != nil {
		return n, false
	}
	return n, true
}

// Mem builds the mem view of mission id from its actions and the notes its
// sessions left.
func (s *Store) Mem(id string) (MemView, error) {
	m, err := s.Get(id)
	if err != nil {
		return MemView{}, err
	}
	v := MemView{Mission: id, Revision: m.Revision, Todos: []*MemTodo{}, Sessions: []MemSession{}, Facts: []MemNote{}, Rules: []MemNote{}}
	byID := map[string]*MemTodo{}
	sessions := map[string]*MemSession{}
	facts, rules := map[string]MemNote{}, map[string]MemNote{}
	for _, a := range m.Actions {
		t := &MemTodo{ID: a.ID, Title: a.ID[strings.LastIndexByte(a.ID, '/')+1:], Prompt: a.Prompt, Kind: a.Kind, State: memState[a.Status], RunKey: a.RunKey, Error: a.Error, DependsOn: a.DependsOn}
		t.Title = strings.ReplaceAll(t.Title, "-", " ")
		if a.Kind == "input" && a.Status == Pending {
			t.State = "waiting"
		}
		if a.Proof != nil {
			t.Result = a.Proof.Text
		}
		if t.State == "done" {
			v.Done++
		} else if t.State != "dropped" {
			v.Open++
		}
		if activeAttempt(a.Status) {
			t.HeldBy = a.SessionID
			if t.HeldBy == "" {
				t.HeldBy = "lease " + a.RunKey[:min(8, len(a.RunKey))]
			}
		}
		if a.RunKey != "" {
			if notes, ok := readNotes(filepath.Join(s.Control(id), a.RunKey, "mem.json")); ok {
				t.Thoughts = append(t.Thoughts, notes.Thoughts...)
				for _, f := range notes.Facts {
					f.By = notes.Session
					facts[f.Name] = f
				}
				for _, r := range notes.Rules {
					r.By = notes.Session
					rules[r.Name] = r
				}
			}
		}
		if a.Status == Failed && a.Error != "" {
			t.Thoughts = append(t.Thoughts, MemNote{Name: "why-dropped", Text: a.Error, By: a.SessionID})
		}
		if a.SessionID != "" {
			ms := sessions[a.SessionID]
			if ms == nil {
				ms = &MemSession{ID: a.SessionID, State: "ended", Holds: []string{}}
				sessions[a.SessionID] = ms
			}
			ms.Frames = append(ms.Frames, a.ID)
			if t.HeldBy == a.SessionID {
				ms.State = "working"
				if a.Status == Waiting {
					ms.State = Waiting
				}
				ms.Holds = append(ms.Holds, a.ID)
			}
		}
		byID[a.ID] = t
	}
	for _, a := range m.Actions {
		t := byID[a.ID]
		parent := ""
		for prefix := a.ID; ; {
			i := strings.LastIndexByte(prefix, '/')
			if i < 0 {
				break
			}
			prefix = prefix[:i]
			if byID[prefix] != nil {
				parent = prefix
				break
			}
		}
		if parent == "" {
			v.Todos = append(v.Todos, t)
		} else {
			byID[parent].Todos = append(byID[parent].Todos, t)
		}
	}
	// A todo whose todos do not wait on one another is parallel: any
	// session may take any of them, as mem's .Parallel() says.
	var mark func([]*MemTodo)
	mark = func(todos []*MemTodo) {
		for _, t := range todos {
			if len(t.Todos) > 1 {
				siblings := map[string]bool{}
				for _, c := range t.Todos {
					siblings[c.ID] = true
				}
				t.Parallel = !slices.ContainsFunc(t.Todos, func(c *MemTodo) bool {
					return slices.ContainsFunc(c.DependsOn, func(d string) bool { return siblings[d] })
				})
			}
			mark(t.Todos)
		}
	}
	mark(v.Todos)
	for _, ms := range sessions {
		v.Sessions = append(v.Sessions, *ms)
	}
	sort.Slice(v.Sessions, func(i, j int) bool {
		activeI, activeJ := v.Sessions[i].State != "ended", v.Sessions[j].State != "ended"
		if activeI != activeJ {
			return activeI
		}
		return v.Sessions[i].ID < v.Sessions[j].ID
	})
	for _, f := range facts {
		v.Facts = append(v.Facts, f)
	}
	for _, r := range rules {
		v.Rules = append(v.Rules, r)
	}
	sort.Slice(v.Facts, func(i, j int) bool { return v.Facts[i].Name < v.Facts[j].Name })
	sort.Slice(v.Rules, func(i, j int) bool { return v.Rules[i].Name < v.Rules[j].Name })
	return v, nil
}

// ---------------------------------------------------------------- doctor

// Check statuses.
const (
	Green = "green"
	Amber = "amber"
	Red   = "red"
)

// Check is one doctor line. A line that is not green names its fix.
type Check struct {
	ID     string `json:"id"`
	Area   string `json:"area,omitempty"` // service, security, storage, driver or scheduler
	Title  string `json:"title"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// CheckArea groups a check id for the console.
func CheckArea(id string) string {
	switch id {
	case "daemon", "console", "skew":
		return "service"
	case "data-dir", "socket":
		return "security"
	case "store", "replay", "clock":
		return "storage"
	case "driver", "driver-errors", "retries", "workers":
		return "driver"
	}
	return "scheduler"
}

// Doctor is the GET /v1/doctor reply.
type Doctor struct {
	Status string    `json:"status"` // the worst check
	Now    time.Time `json:"now"`
	Checks []Check   `json:"checks"`
}

// Worst returns the most severe status of checks.
func Worst(checks []Check) string {
	worst := Green
	for _, c := range checks {
		if c.Status == Red {
			return Red
		}
		if c.Status == Amber {
			worst = Amber
		}
	}
	return worst
}

// Insight carries what the read-only diagnostic routes need beyond the
// store: the daemon's configuration and the scheduler's heartbeat.
type Insight struct {
	Log        *logring.Ring
	Socket     string
	Driver     string
	Workers    int
	Poll       time.Duration
	StuckAfter time.Duration // a lease older than this is amber, three times older red
	Started    time.Time
	Pool       Pool         // optional: remote workers, reported by the doctor
	beat       atomic.Int64 // unix nanoseconds of the scheduler's last step
}

// Beat records a completed scheduler step.
func (in *Insight) Beat(t time.Time) { in.beat.Store(t.UnixNano()) }

func (in *Insight) lastBeat() time.Time {
	if n := in.beat.Load(); n != 0 {
		return time.Unix(0, n)
	}
	return time.Time{}
}

func round(d time.Duration) string { return d.Round(time.Second).String() }

// Doctor runs every check.
func (s *Store) Doctor(in *Insight) Doctor {
	now := s.now()
	var checks []Check
	add := func(id, title, status, detail, fix string) {
		if status == Green {
			fix = ""
		}
		checks = append(checks, Check{ID: id, Area: CheckArea(id), Title: title, Status: status, Detail: detail, Fix: fix})
	}
	up := "serving the v1 API"
	if !in.Started.IsZero() {
		up += ", up " + round(now.Sub(in.Started))
	}
	add("daemon", "Daemon up", Green, up, "")

	if info, err := os.Stat(s.dir); err != nil {
		add("data-dir", "Data directory private", Red, err.Error(), "recreate the state directory and restart swarmd")
	} else if perm := info.Mode().Perm(); perm != 0o700 {
		add("data-dir", "Data directory private", Red, fmt.Sprintf("mode %o", perm), "chmod 700 "+s.dir)
	} else {
		add("data-dir", "Data directory private", Green, "mode 700", "")
	}
	if in.Socket != "" {
		if info, err := os.Lstat(in.Socket); err != nil {
			add("socket", "API socket private", Red, err.Error(), "restart swarmd so it recreates its socket")
		} else if info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0o600 {
			add("socket", "API socket private", Red, fmt.Sprintf("mode %v", info.Mode()), "chmod 600 "+in.Socket)
		} else {
			add("socket", "API socket private", Green, "unix socket, mode 600", "")
		}
	}

	s.mu.Lock()
	fault, torn, problems, head := s.fault, s.torn, slices.Clone(s.problems), len(s.journal)
	missions := make([]Mission, 0, len(s.missions))
	for _, m := range s.missions {
		missions = append(missions, m)
	}
	var lastAt time.Time
	if head > 0 {
		lastAt = s.journal[head-1].At
	}
	s.mu.Unlock()
	sort.Slice(missions, func(i, j int) bool { return missions[i].ID < missions[j].ID })
	switch {
	case fault != nil:
		add("store", "Store writable", Red, fault.Error(), "free disk space or fix permissions under "+s.dir+", then restart swarmd")
	default:
		add("store", "Store writable", Green, fmt.Sprintf("%d missions", len(missions)), "")
	}
	switch {
	case len(problems) > 0:
		add("replay", "Journal replays to the snapshots", Red, fmt.Sprintf("%d disagreements, first: %s", len(problems), problems[0]), "stop swarmd, keep a copy of "+filepath.Join(s.dir, journalName)+", and restart: the snapshots are the authority")
	case torn:
		add("replay", "Journal replays to the snapshots", Amber, fmt.Sprintf("%d entries; a torn tail was cut at load", head), "nothing to do unless it repeats; check the disk if it does")
	default:
		add("replay", "Journal replays to the snapshots", Green, fmt.Sprintf("%d entries replay to %d snapshots", head, len(missions)), "")
	}
	if in.Driver != "" {
		if info, err := os.Stat(in.Driver); err != nil {
			add("driver", "Driver reachable", Red, err.Error(), "install the driver or pass -driver with its absolute path")
		} else if info.Mode()&0o111 == 0 || info.IsDir() {
			add("driver", "Driver reachable", Red, in.Driver+" is not executable", "chmod +x "+in.Driver)
		} else {
			add("driver", "Driver reachable", Green, filepath.Base(in.Driver)+" is executable", "")
		}
	}

	if in.Pool != nil {
		var seen []string
		up := 0
		ws := in.Pool.Workers()
		for _, w := range ws {
			ago := "never seen"
			if !w.LastSeen.IsZero() {
				ago = "seen " + round(now.Sub(w.LastSeen)) + " ago"
			}
			if w.Connected {
				up++
			}
			seen = append(seen, fmt.Sprintf("%s %s, %d calls", w.Name, ago, w.Calls))
		}
		status := Green
		switch {
		case up == 0:
			status = Red
		case up < len(ws):
			status = Amber
		}
		add("workers", "Remote workers connected", status, fmt.Sprintf("%d of %d: %s", up, len(ws), strings.Join(seen, "; ")), "start the missing swarm-worker processes and check they reach the hub")
	}

	// Leases: when did each active action start, from the journal.
	started := map[string]time.Time{}
	s.mu.Lock()
	for _, e := range s.journal {
		if e.Kind == JournalStatus && e.To == Starting {
			started[e.Mission+"/"+e.Action] = e.At
		}
	}
	s.mu.Unlock()
	var stuck, erring, backoff, exhausted []string
	stuckStatus := Green
	active, ready := 0, 0
	keys := map[string]map[string]bool{}
	for _, m := range missions {
		keys[m.ID] = map[string]bool{}
	}
	// Every attempt's run, not only the latest: retried attempts keep
	// their run directories.
	s.mu.Lock()
	for _, e := range s.journal {
		if e.RunKey != "" && keys[e.Mission] != nil {
			keys[e.Mission][e.RunKey] = true
		}
	}
	s.mu.Unlock()
	for _, m := range missions {
		states := actionStates(m)
		for _, a := range m.Actions {
			if a.RunKey != "" {
				keys[m.ID][a.RunKey] = true
			}
			switch a.Status {
			case Starting, Running, Waiting:
				active++
				age := now.Sub(started[m.ID+"/"+a.ID])
				if in.StuckAfter > 0 && !started[m.ID+"/"+a.ID].IsZero() && age > in.StuckAfter {
					holder := a.SessionID
					if holder == "" {
						holder = "run " + a.RunKey
					}
					stuck = append(stuck, fmt.Sprintf("%s/%s held by %s for %s", m.ID, a.ID, holder, round(age)))
					if age > 3*in.StuckAfter {
						stuckStatus = Red
					} else if stuckStatus != Red {
						stuckStatus = Amber
					}
				}
				if a.Error != "" {
					erring = append(erring, m.ID+"/"+a.ID+": "+a.Error)
				}
			case Pending:
				if ok, _ := prerequisites(a, states); ok && a.Kind == "gnosh" {
					if a.NextAt != nil && now.Before(*a.NextAt) {
						backoff = append(backoff, fmt.Sprintf("%s/%s attempt %d of %d in %s", m.ID, a.ID, a.Attempt+1, a.Retry.Effective().MaxAttempts, round(a.NextAt.Sub(now))))
					} else {
						ready++
					}
				}
			case Failed:
				if a.Attempt > 1 {
					exhausted = append(exhausted, fmt.Sprintf("%s/%s failed after %d attempts: %s", m.ID, a.ID, a.Attempt, a.Error))
				}
			}
		}
	}
	if len(stuck) > 0 {
		add("leases", "No stuck lease", stuckStatus, strings.Join(stuck, "; "), "inspect the session that holds it (swarmctl get MISSION); if its engine lost it, stop that session so the driver reports it failed")
	} else {
		add("leases", "No stuck lease", Green, fmt.Sprintf("%d active, none older than %s", active, round(in.StuckAfter)), "")
	}
	if len(erring) > 0 {
		add("driver-errors", "Active sessions answer", Amber, strings.Join(erring, "; "), "read the driver lines in the Log view; the scheduler retries each poll")
	} else {
		add("driver-errors", "Active sessions answer", Green, "no driver error on an active session", "")
	}

	switch {
	case len(exhausted) > 0:
		add("retries", "Retries recover", Amber, strings.Join(exhausted, "; "), "open the todo's execution detail, read each attempt's output, fix the cause, then resubmit the mission under a new id")
	case len(backoff) > 0:
		add("retries", "Retries recover", Green, fmt.Sprintf("%d waiting out a backoff: %s", len(backoff), strings.Join(backoff, "; ")), "")
	default:
		add("retries", "Retries recover", Green, "no todo exhausted its retry policy", "")
	}

	// Orphans: a run directory no action names. Idle: a session that ended
	// while its directory still holds a live worker lock is not checked.
	var orphans []string
	for _, m := range missions {
		entries, err := os.ReadDir(s.Control(m.ID))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() && !keys[m.ID][e.Name()] {
				orphans = append(orphans, m.ID+"/"+e.Name())
			}
		}
	}
	if len(orphans) > 0 {
		add("orphans", "No orphan session", Amber, fmt.Sprintf("%d run directories no action names: %s", len(orphans), strings.Join(orphans[:min(3, len(orphans))], ", ")), "remove them under "+filepath.Join(s.dir, "control")+" once their engine sessions are stopped")
	} else {
		add("orphans", "No orphan session", Green, "every run directory belongs to an action", "")
	}
	switch {
	case in.Workers > 0 && ready > 0 && active < in.Workers:
		add("idle", "No idle worker while work waits", Amber, fmt.Sprintf("%d ready, %d of %d workers busy", ready, active, in.Workers), "wait one poll; if it stays, the scheduler is stalled: check the Log view and restart swarmd")
	default:
		add("idle", "No idle worker while work waits", Green, fmt.Sprintf("%d of %d workers busy", active, in.Workers), "")
	}
	switch {
	case in.Workers > 0 && ready > 4*in.Workers:
		add("queue", "Queue depth", Amber, fmt.Sprintf("%d ready todos for %d workers", ready, in.Workers), "raise -workers, or accept the wait")
	default:
		add("queue", "Queue depth", Green, fmt.Sprintf("%d ready todos for %d workers", ready, in.Workers), "")
	}

	beat := in.lastBeat()
	switch lag := now.Sub(beat); {
	case in.Poll <= 0:
	case beat.IsZero():
		add("lag", "Scheduler keeps time", Amber, "no scheduler step yet", "wait one poll; if it stays, restart swarmd")
	case lag > 30*in.Poll:
		add("lag", "Scheduler keeps time", Red, "last step "+round(lag)+" ago", "a driver call may hang: read the Log view, then restart swarmd")
	case lag > 5*in.Poll:
		add("lag", "Scheduler keeps time", Amber, "last step "+round(lag)+" ago", "a driver call is slow; read the Log view")
	default:
		add("lag", "Scheduler keeps time", Green, fmt.Sprintf("last step %s ago, polling every %s", lag.Round(time.Millisecond), in.Poll), "")
	}
	if !lastAt.IsZero() && lastAt.After(now.Add(2*time.Second)) {
		add("clock", "Clock moves forward", Red, "the last journal entry is "+round(lastAt.Sub(now))+" in the future", "fix the system clock (NTP), then restart swarmd")
	} else {
		add("clock", "Clock moves forward", Green, "journal times are in the past", "")
	}
	return Doctor{Status: Worst(checks), Now: now.UTC(), Checks: checks}
}
