package swarm

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
)

// Journal entry kinds.
const (
	JournalCreated  = "mission.created"
	JournalImported = "mission.imported" // a mission found without a journal
	JournalStatus   = "action.status"
	JournalError    = "action.error" // a driver error while the action keeps its status
	JournalPlanning = "mission.planning"
)

// JournalEntry is one durable change of the store. Rev is global and
// strictly increasing; replaying the entries up to Rev gives the state of
// every action at that revision.
type JournalEntry struct {
	Schema        int      `json:"schema,omitempty"`         // daemon-wide journal layout; project stores have schema.json
	Dependencies  []string `json:"dependencies,omitempty"`   // graph edges installed with this node
	DaemonControl bool     `json:"daemon_control,omitempty"` // pre-project global command, imported at startup

	Requires []autopilot.Requirement `json:"requires,omitempty"`
	Graph    []ActionSpec            `json:"todos,omitempty"` // new or revised graph definitions
	autopilot.Origin
	Nodes      []autopilot.Node   `json:"nodes,omitempty"`
	Control    *autopilot.Control `json:"control,omitempty"`
	Limits     *autopilot.Limits  `json:"limits,omitempty"`
	Goal       *autopilot.Goal    `json:"goal,omitempty"` // read only by the schema v3 migration
	Project    string             `json:"project,omitempty"`
	Usage      *autopilot.Usage   `json:"usage,omitempty"`
	Rev        uint64             `json:"rev"`
	At         time.Time          `json:"at"`
	Kind       string             `json:"kind"`
	Mission    string             `json:"mission"`
	MissionRev uint64             `json:"mission_rev"`
	Action     string             `json:"action,omitempty"`
	From       string             `json:"from,omitempty"`
	To         string             `json:"to,omitempty"`
	Session    string             `json:"session,omitempty"`
	RunKey     string             `json:"run_key,omitempty"`
	Error      string             `json:"error,omitempty"`
	Result     string             `json:"result,omitempty"`
	Actions    []string           `json:"actions,omitempty"` // on creation: every action, pending
	// Execution, on action entries; absent in journals written before.
	Attempt  int        `json:"attempt,omitempty"`
	Worker   string     `json:"worker,omitempty"`
	Outcome  string     `json:"outcome,omitempty"` // when an attempt ends
	ExitCode *int       `json:"exit_code,omitempty"`
	Output   *Output    `json:"output,omitempty"` // bounded, when an attempt ends
	NextAt   *time.Time `json:"next_attempt_at,omitempty"`
	// Version stamp of the writer, and of the engine when it reports one.
	Build         string `json:"build,omitempty"`
	Driver        string `json:"driver,omitempty"`
	Engine        string `json:"engine,omitempty"`
	EngineVersion string `json:"engine_version,omitempty"`
	Model         string `json:"model,omitempty"`
	// Graph entries (node.*, edge.*, goal.score); Mission is empty.
	Node     string   `json:"node,omitempty"`
	NodeKind string   `json:"node_kind,omitempty"`
	Title    string   `json:"title,omitempty"`
	Body     string   `json:"body,omitempty"`
	Author   string   `json:"author,omitempty"`
	Links    []string `json:"links,omitempty"`
	Target   string   `json:"target,omitempty"` // edge: Node depends on Target
	Value    *float64 `json:"value,omitempty"`
	Metric   string   `json:"metric,omitempty"`
	Version  string   `json:"version,omitempty"` // what produced a score
	// Directive entries (directive.charter, directive.prompt): the text,
	// with Author and At.
	Text string `json:"text,omitempty"`
	// Loop entries (loop.*): one step of the self-improvement loop.
	Loop *LoopEvent `json:"loop,omitempty"`
}

const journalName = "journal.jsonl"

// loadJournal reads the journal, cutting a torn tail, and returns the
// entries. A missing journal returns no entries and no error.
func loadJournal(path string) (entries []JournalEntry, torn bool, err error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0600)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	var good int64
	for {
		line, err := r.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			torn = len(bytes.TrimSpace(line)) != 0
			break
		}
		if err != nil {
			return nil, false, err
		}
		var e JournalEntry
		if json.Unmarshal(line, &e) != nil || e.Rev != uint64(len(entries))+1 {
			torn = true
			break
		}
		if e.Schema > SchemaVersion {
			return nil, false, fmt.Errorf("journal schema v%d is newer than v%d", e.Schema, SchemaVersion)
		}
		entries = append(entries, e)
		good += int64(len(line))
	}
	if torn {
		if err := f.Truncate(good); err != nil {
			return nil, false, err
		}
	}
	return entries, torn, nil
}

// diff lists the journal entries that turn old into next.
func diff(old *Mission, next Mission) []JournalEntry {
	var out []JournalEntry
	base := JournalEntry{Mission: next.ID, MissionRev: next.Revision}
	before := map[string]Action{}
	if old == nil {
		e := base
		e.Kind = JournalCreated
		e.To = Pending
		for _, a := range next.Actions {
			e.Actions = append(e.Actions, a.ID)
		}
		out = append(out, e)
	} else {
		for _, a := range old.Actions {
			before[a.ID] = a
		}
		if old.Planning != next.Planning {
			e := base
			e.Kind = JournalPlanning
			out = append(out, e)
		}
	}
	for _, a := range next.Actions {
		prev, ok := before[a.ID]
		if ok && prev.Status == a.Status && prev.Error == a.Error && prev.SessionID == a.SessionID {
			continue
		}
		if old == nil && a.Status == Pending {
			continue
		}
		e := base
		e.Action, e.To, e.Session, e.RunKey, e.Error = a.ID, a.Status, a.SessionID, a.RunKey, a.Error
		e.Kind = JournalStatus
		if ok {
			e.From = prev.Status
		}
		if ok && prev.Status == a.Status {
			e.Kind = JournalError
		}
		if a.Proof != nil && a.Status == Succeeded {
			e.Result = a.Proof.Text
		}
		e.Attempt, e.Worker = a.Attempt, a.Worker
		e.EngineVersion, e.Model = a.EngineVersion, a.Model
		if e.Kind == JournalStatus && ok && activeAttempt(prev.Status) && !activeAttempt(a.Status) {
			// The attempt ended: keep what it produced.
			e.Outcome, e.ExitCode, e.Output, e.NextAt = a.Outcome, a.ExitCode, a.Output, a.NextAt
		}
		out = append(out, e)
	}
	return out
}

// appendJournal writes entries durably, assigning their revisions. The
// caller holds s.mu.
func (s *Store) appendJournal(entries []JournalEntry) error {
	s.stampEvents(entries, s.now().UTC())
	return s.appendStamped(entries)
}

func (s *Store) stampEvents(entries []JournalEntry, now time.Time) {
	for i := range entries {
		entries[i].Rev = uint64(len(s.journal) + i + 1)
		if entries[i].At.IsZero() {
			entries[i].At = now
		}
		e := &entries[i]
		e.Project = s.projectID
		s.stamp.apply(e)
		last := s.pilot.Last[autopilot.Todo(e.Mission, e.Action)]
		if last == 0 {
			last = uint64(len(s.journal) + 1)
		}
		e.SetOrigin(last)
	}
}

// SetOrigin fills provenance for an event without a more specific cause.
// previous is the last known revision of its todo, or its creation revision.
func (e *JournalEntry) SetOrigin(previous uint64) {
	if e.CausedBy != nil {
		return
	}
	switch {
	case e.Kind == JournalCreated || e.Kind == JournalImported:
		e.Origin = autopilot.MissionOrigin(e.Rev)
	case e.To == Starting:
		e.Origin = autopilot.Because(autopilot.Todo(e.Mission, e.Action), previous, "The todo was ready for dispatch.")
	case e.RunKey != "" && e.Action != "":
		e.Origin = autopilot.Because(autopilot.Attempt(e.RunKey), previous, "Driver reported "+e.To+".")
	case e.Action != "":
		e.Origin = autopilot.Because(autopilot.Todo(e.Mission, e.Action), previous, "Todo transition: "+e.Kind+".")
	case e.Control != nil:
		e.Origin = autopilot.Because("operator", e.Rev, e.Control.Reason)
	case e.Kind == JournalNodeAdded:
		e.Origin = autopilot.Because("operator", e.Rev, "Operator added "+e.Title+".")
	default:
		e.Origin = autopilot.Because("operator", e.Rev, "Operator recorded "+e.Kind+".")
	}
}

func (s *Store) appendStamped(entries []JournalEntry) error {
	if len(entries) == 0 {
		return nil
	}
	if err := appendEntries(filepath.Join(s.dir, journalName), entries, len(s.journal) == 0); err != nil {
		return err
	}
	s.journal = append(s.journal, entries...)
	for _, e := range entries {
		s.foldEvent(e)
		s.series.observe(e, s.journal)
		if s.observe != nil {
			s.observe(e)
		}
	}
	for _, e := range entries {
		if e.Kind != JournalError {
			select {
			case s.changed <- struct{}{}:
			default:
			}
			break
		}
	}
	return nil
}

// ActionState is one action replayed from the journal.
type ActionState struct {
	Kind         string     `json:"kind,omitempty"`
	DependsOn    []string   `json:"depends_on,omitempty"`
	Prompt       string     `json:"prompt,omitempty"`
	WaitingSince *time.Time `json:"waiting_since,omitempty"`
	Status       string     `json:"status"`
	Session      string     `json:"session,omitempty"`
	Error        string     `json:"error,omitempty"`
	Result       string     `json:"result,omitempty"`
}

// MissionState is one mission replayed from the journal.
type MissionState struct {
	ID       string                 `json:"id"`
	Revision uint64                 `json:"revision"`
	Actions  map[string]ActionState `json:"actions"`
}

// Replay folds entries with Rev <= rev into the state of every mission.
func Replay(entries []JournalEntry, rev uint64) map[string]*MissionState {
	out := map[string]*MissionState{}
	for _, e := range entries {
		if e.Rev > rev {
			break
		}
		if e.Mission == "" || e.MissionRev == 0 {
			continue
		}
		m := out[e.Mission]
		if m == nil {
			m = &MissionState{ID: e.Mission, Actions: map[string]ActionState{}}
			out[e.Mission] = m
		}
		m.Revision = e.MissionRev
		for _, id := range e.Actions {
			if _, ok := m.Actions[id]; !ok {
				m.Actions[id] = ActionState{Status: Pending}
			}
		}
		for _, spec := range e.Graph {
			a := m.Actions[spec.ID]
			a.Kind, a.DependsOn, a.Prompt = spec.Kind, spec.DependsOn, spec.Prompt
			if a.Status == "" {
				a.Status = Pending
			}
			m.Actions[spec.ID] = a
		}
		if e.Action == "" {
			continue
		}
		a := m.Actions[e.Action]
		switch e.Kind {
		case "human.waiting":
			at := e.At
			a.WaitingSince = &at
			m.Actions[e.Action] = a
			continue
		case "gate.rejected", "gate.approved", "human.done":
			a.WaitingSince = nil
			m.Actions[e.Action] = a
			continue
		case JournalStatus, JournalError:
		default:
			continue
		}
		a.Status, a.Session, a.Error = e.To, e.Session, e.Error
		a.Result = e.Result
		m.Actions[e.Action] = a
	}
	return out
}

// Journal returns a copy of the entries after rev, at most limit (0: all),
// optionally of one mission, and the head revision.
func (s *Store) Journal(after uint64, mission string, limit int) ([]JournalEntry, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []JournalEntry{}
	for _, e := range s.journal {
		if e.Rev <= after || (mission != "" && e.Mission != mission) {
			continue
		}
		out = append(out, e)
		if limit > 0 && len(out) == limit {
			break
		}
	}
	return out, uint64(len(s.journal))
}

// StateAt replays the journal up to rev (0 or past the head: the head).
func (s *Store) StateAt(rev uint64) (map[string]*MissionState, uint64) {
	s.mu.Lock()
	entries := s.journal
	s.mu.Unlock()
	head := uint64(len(entries))
	if rev == 0 || rev > head {
		rev = head
	}
	return Replay(entries, rev), rev
}

// verifyJournal compares a full replay with the snapshots and lists every
// disagreement. The caller holds s.mu.
func (s *Store) verifyJournal() []string {
	state := Replay(s.journal, uint64(len(s.journal)))
	var problems []string
	for id, m := range s.missions {
		got := state[id]
		if got == nil {
			problems = append(problems, fmt.Sprintf("mission %s has no journal entry", id))
			continue
		}
		for _, a := range m.Actions {
			status := got.Actions[a.ID].Status
			if status == "" {
				status = Pending
			}
			if status != a.Status {
				problems = append(problems, fmt.Sprintf("%s/%s is %s, the journal replays %s", id, a.ID, a.Status, status))
			}
		}
	}
	for id := range state {
		if _, ok := s.missions[id]; !ok {
			problems = append(problems, fmt.Sprintf("journal mission %s has no snapshot", id))
		}
	}
	sort.Strings(problems)
	return problems
}

// imported journals missions found on disk with no journal entry, so a
// store written before the journal existed still replays.
func (s *Store) importMissions(journaled map[string]bool) error {
	ids := make([]string, 0, len(s.missions))
	for id := range s.missions {
		if !journaled[id] {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	var entries []JournalEntry
	for _, id := range ids {
		m := s.missions[id]
		imported := JournalEntry{Kind: JournalImported, Mission: id, MissionRev: m.Revision, To: m.Status}
		for _, a := range m.Actions {
			imported.Actions = append(imported.Actions, a.ID)
		}
		entries = append(entries, imported)
		for _, a := range m.Actions {
			if a.Status == Pending {
				continue
			}
			e := JournalEntry{Kind: JournalStatus, Mission: id, MissionRev: m.Revision, Action: a.ID, To: a.Status, Session: a.SessionID, RunKey: a.RunKey, Error: a.Error}
			if a.Proof != nil && a.Status == Succeeded {
				e.Result = a.Proof.Text
			}
			// A pre-journal snapshot can only witness its last attempt.
			if a.RunKey != "" && a.Status != Starting {
				start := JournalEntry{Kind: JournalStatus, Mission: id, MissionRev: m.Revision, Project: s.projectID, Action: a.ID, To: Starting, RunKey: a.RunKey, Attempt: a.Attempt, Worker: a.Worker}
				entries = append(entries, start)
				e.From = Starting
			}
			e.Attempt, e.Worker, e.Usage = a.Attempt, a.Worker, a.Usage
			entries = append(entries, e)
		}
	}
	return s.appendJournal(entries)
}

func appendEntries(path string, entries []JournalEntry, first bool) error {
	var buf bytes.Buffer
	for i := range entries {
		b, err := json.Marshal(entries[i])
		if err != nil {
			return err
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if first {
		if err := syncDir(filepath.Dir(path)); err != nil {
			return err
		}
	}
	return nil
}
