package demo

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// past is one mission finished during the week before the demo starts.
type past struct {
	ID, Title, Subject string
	Day, Hour          int    // days before now, hour of the day (UTC)
	Fail               string // step that fails for good, after retries
}

var pastMissions = []past{
	{"ci-cache", "Warm CI caches", "the CI module and build caches", 7, 9, ""},
	{"auth-tokens-v1", "Rotate auth tokens", "session token rotation", 6, 10, ""},
	{"schema-v3", "Storage schema v3", "the storage schema v3 migration", 6, 14, ""},
	{"gno-realm-proto", "Lease realm prototype", "a prototype lease realm", 5, 11, ""},
	{"load-baseline", "Load-test baseline", "the load-test baseline", 4, 15, ""},
	{"nightly-fuzz", "Nightly fuzzing", "the nightly fuzz campaign", 3, 2, "build-b"},
	{"index-rebuild", "Rebuild the search index", "the search index rebuild", 3, 4, "verify"},
	{"status-page", "Public status page", "the public status page", 2, 9, ""},
	{"pricing-page", "Pricing page for v2", "the v2 pricing page", 2, 13, ""},
	{"sdk-preview", "SDK preview release", "the SDK preview release", 1, 10, ""},
}

func backfillIDs() []string {
	ids := make([]string, len(pastMissions))
	for i, p := range pastMissions {
		ids[i] = p.ID
	}
	return ids
}

func (p past) mission() Mission {
	sub := p.Subject
	return m(p.ID, p.Title, "Finished last week: "+sub+".",
		s("plan", "researcher", 0, "Plan "+sub+": scope, risks and checks.", "Plan for "+sub+" agreed: 5 steps, 2 risks.", "read docs/"+p.ID+".md", "write plans/"+p.ID+".md"),
		s("build-a", "builder", 0, "Build the first half of "+sub+".", "First half of "+sub+" merged with tests.", "edit "+p.ID+"/a.go", "go test ./"+p.ID+"/...").after("plan"),
		s("build-b", "builder", 0, "Build the second half of "+sub+".", "Second half of "+sub+" merged with tests.", "edit "+p.ID+"/b.go", "go test ./"+p.ID+"/...").after("plan"),
		s("review", "reviewer", 0, "Review "+sub+".", "Review of "+sub+" approved.", "git diff main..."+p.ID).after("build-a", "build-b"),
		s("verify", "operator", 0, "Verify "+sub+" on staging.", "Verified "+sub+" on staging.", "deploy --env staging "+p.ID).after("review"),
		s("ship", "operator", 0, "Ship "+sub+".", "Shipped "+sub+".", "deploy --env production "+p.ID).after("verify"),
	).mem([][2]string{kv(p.ID+"/owner", "Owned by the "+p.ID+" mission")}, [][2]string{kv("staging-first", "Verify on staging before production.")})
}

// Backfilled are last week's missions, as the backfill writes them.
var Backfilled = func() []Mission {
	out := make([]Mission, len(pastMissions))
	for i, p := range pastMissions {
		out[i] = p.mission()
	}
	return out
}()

// PreviousBuild stamps the older half of the backfilled week.
const PreviousBuild = "v1.9.0"

// Fresh reports whether dir holds no Swarm state yet.
func Fresh(dir string) bool {
	entries, err := os.ReadDir(filepath.Join(dir, "missions"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false
	}
	if len(entries) != 0 {
		return false
	}
	_, err = os.Stat(filepath.Join(dir, "journal.jsonl"))
	return errors.Is(err, os.ErrNotExist)
}

type pending struct {
	at time.Time
	e  swarm.JournalEntry
}

func runKey(r *rand.Rand) string {
	var b [16]byte
	r.Read(b[:])
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// Backfill writes last week's missions, their journal and their run
// directories into the fresh state directory dir for engine, as swarmd would
// have, deterministically for seed. It returns the number of missions written,
// 0 when dir already holds state.
func Backfill(dir, engine string, seed int64, now time.Time) (int, error) {
	if !Fresh(dir) {
		return 0, nil
	}
	for _, sub := range []string{"missions", "projects", "control"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			return 0, err
		}
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return 0, err
	}
	if err := write(filepath.Join(dir, "settings.json"), map[string]any{"version": 1, "engine": engine}); err != nil {
		return 0, err
	}
	if err := swarm.WriteSchema(dir, swarm.SchemaVersion); err != nil {
		return 0, err
	}
	rng := rand.New(rand.NewSource(seed))
	day := now.UTC().Truncate(24 * time.Hour)
	var events []pending
	snapshots := map[string]*swarm.Mission{}
	for i, p := range pastMissions {
		mi := Backfilled[i]
		start := day.Add(-time.Duration(p.Day)*24*time.Hour + time.Duration(p.Hour)*time.Hour + time.Duration(rng.Intn(50))*time.Minute)
		if start.After(now.Add(-2 * time.Hour)) {
			start = now.Add(-2 * time.Hour)
		}
		snap := &swarm.Mission{ID: mi.ID}
		snapshots[mi.ID] = snap
		created := swarm.JournalEntry{Kind: swarm.JournalCreated, Mission: mi.ID, To: swarm.Pending}
		for _, st := range mi.Steps {
			created.Actions = append(created.Actions, st.ID)
			snap.Actions = append(snap.Actions, swarm.Action{ActionSpec: mi.Definition().Actions[len(snap.Actions)], Status: swarm.Pending})
		}
		events = append(events, pending{start, created})
		ended := map[string]time.Time{}
		state := map[string]string{}
		for _, st := range mi.Steps { // steps are in dependency order
			begin := start.Add(time.Duration(5+rng.Intn(25)) * time.Second)
			bad := ""
			for _, d := range st.DependsOn {
				begin = maxTime(begin, ended[d].Add(time.Duration(1+rng.Intn(20))*time.Second))
				if state[d] != swarm.Succeeded {
					bad = d
				}
			}
			at := func(e swarm.JournalEntry, t time.Time) {
				e.Mission, e.Action = mi.ID, st.ID
				events = append(events, pending{t, e})
			}
			if bad != "" {
				state[st.ID] = swarm.Blocked
				ended[st.ID] = begin
				a := &snap.Actions[actionIndex(mi, st.ID)]
				a.Status, a.Error = swarm.Blocked, "prerequisite "+bad+" did not succeed"
				at(swarm.JournalEntry{Kind: swarm.JournalStatus, From: swarm.Pending, To: swarm.Blocked, Error: a.Error}, begin)
				continue
			}
			// Latencies from half a minute to about twenty minutes, longer
			// on the night of the failure spike.
			secs := 30 + rng.Intn(240)
			if rng.Intn(4) == 0 {
				secs += 300 + rng.Intn(900)
			}
			if p.Day == 3 {
				secs += 600
			}
			step := st
			step.Seconds = secs
			if p.Day == 3 && st.Event == "" {
				step.Flaky = 1 + rng.Intn(3) // the bad night: 503s, retried by policy
			}
			if st.ID == p.Fail {
				step.Event, step.Flaky = GiveUp, 0
			}
			// Each attempt is its own run, journalled as swarmd journals
			// attempts under the todo's retry policy.
			a := &snap.Actions[actionIndex(mi, st.ID)]
			t := begin
			var report swarm.Report
			for n := 1; ; n++ {
				key := runKey(rng)
				session := SessionID(st.Role, key)
				worker := fmt.Sprintf("w%d", 1+rng.Intn(Workers))
				run := filepath.Join(dir, "control", mi.ID, key)
				if err := os.MkdirAll(run, 0o700); err != nil {
					return 0, err
				}
				clock := &FakeClock{T: t}
				var err error
				if report, err = Play(run, key, n, mi, step, clock); err != nil {
					return 0, err
				}
				end := maxTime(clock.T, t.Add(2*time.Second))
				if report.Status == swarm.Succeeded {
					end = maxTime(end, t.Add(time.Duration(secs)*time.Second))
				}
				at(swarm.JournalEntry{Kind: swarm.JournalStatus, From: swarm.Pending, To: swarm.Starting, RunKey: key, Attempt: n, Worker: worker}, t)
				at(swarm.JournalEntry{Kind: swarm.JournalStatus, From: swarm.Starting, To: swarm.Running, RunKey: key, Session: session, Attempt: n, Worker: worker}, t.Add(time.Second))
				last := swarm.JournalEntry{Kind: swarm.JournalStatus, From: swarm.Running, To: report.Status, RunKey: key, Session: session, Error: report.Error, Result: report.Text,
					Attempt: n, Worker: worker, Outcome: report.Outcome, ExitCode: report.ExitCode, Output: report.Output, EngineVersion: report.EngineVersion, Model: report.Model}
				retry := report.Status == swarm.Failed && n < Policy.MaxAttempts
				if retry {
					next := end.Add(Policy.Delay(n))
					last.To, last.NextAt = swarm.Pending, &next
				}
				at(last, end)
				started := t
				a.RunKey, a.SessionID, a.Status, a.Error, a.StartedAt = key, session, last.To, report.Error, &started
				a.Attempt, a.Worker, a.Outcome, a.ExitCode, a.Output = n, worker, report.Outcome, report.ExitCode, report.Output
				a.EngineVersion, a.Model = report.EngineVersion, report.Model
				if !retry {
					ended[st.ID], state[st.ID] = end, report.Status
					break
				}
				t = *last.NextAt
			}
			if report.Status == swarm.Succeeded {
				sum := sha256.Sum256([]byte(report.Text))
				a.Proof = &swarm.Proof{Text: report.Text, SHA256: hex.EncodeToString(sum[:])}
			}
		}
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].at.Before(events[j].at) })
	f, err := os.OpenFile(filepath.Join(dir, "journal.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	w := bufio.NewWriter(f)
	revs := map[string]uint64{}
	lastTodo := map[string]uint64{}
	for i, p := range events {
		e := p.e
		revs[e.Mission]++
		e.Rev, e.At, e.MissionRev = uint64(i+1), p.at.UTC(), revs[e.Mission]
		e.Project = swarm.DefaultProject
		for _, id := range e.Actions {
			lastTodo[e.Mission+"/"+id] = e.Rev
		}
		todo := e.Mission + "/" + e.Action
		e.SetOrigin(lastTodo[todo])
		if e.Action != "" {
			lastTodo[todo] = e.Rev
		}
		// The first half of the week ran on the previous release, so the
		// metrics compare two versions from the start.
		e.Build, e.Driver, e.Engine = swarm.Build(), "swarm-console", engine
		if now.Sub(p.at) > 4*24*time.Hour {
			e.Build = PreviousBuild
		}
		snap := snapshots[e.Mission]
		snap.Revision = e.MissionRev
		if e.Action != "" {
			a := &snap.Actions[actionIndexByID(snap, e.Action)]
			switch e.To {
			case swarm.Starting:
				a.Started = e.MissionRev
			case swarm.Succeeded, swarm.Failed, swarm.Blocked:
				a.Ended = e.MissionRev
			}
		}
		b, err := json.Marshal(e)
		if err != nil {
			f.Close()
			return 0, err
		}
		w.Write(append(b, '\n'))
	}
	if err := errors.Join(w.Flush(), f.Sync(), f.Close()); err != nil {
		return 0, err
	}
	for _, snap := range snapshots {
		snap.Status = status(snap.Actions)
		if err := write(filepath.Join(dir, "missions", snap.ID+".json"), snap); err != nil {
			return 0, err
		}
		for _, sub := range []string{"projects", "control"} {
			if err := os.MkdirAll(filepath.Join(dir, sub, snap.ID), 0o700); err != nil {
				return 0, err
			}
		}
	}
	return len(snapshots), nil
}

func actionIndex(mi Mission, id string) int {
	for i, st := range mi.Steps {
		if st.ID == id {
			return i
		}
	}
	panic("unknown step " + id)
}

func actionIndexByID(m *swarm.Mission, id string) int {
	for i, a := range m.Actions {
		if a.ID == id {
			return i
		}
	}
	panic("unknown action " + id)
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// status mirrors the store's mission status rule.
func status(actions []swarm.Action) string {
	active, pending, bad := false, false, false
	for _, a := range actions {
		switch a.Status {
		case swarm.Failed, swarm.Blocked:
			bad = true
		case swarm.Starting, swarm.Running:
			active = true
		case swarm.Pending:
			pending = true
		}
	}
	switch {
	case active:
		return swarm.Running
	case bad:
		return swarm.Failed
	case pending:
		return swarm.Pending
	default:
		return swarm.Succeeded
	}
}
