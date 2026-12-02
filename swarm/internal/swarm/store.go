package swarm

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gnosh-ai/gnosh/swarm/sdk/agentapi"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Store struct {
	dir      string
	lock     *os.File
	mu       sync.Mutex
	missions map[string]Mission // published values (including children) are immutable
	fault    error
	journal  []JournalEntry // every change, in order; Rev is the index plus one
	torn     bool           // the journal had a torn tail, cut at load
	problems []string       // disagreements between the journal and the snapshots at load
	series   *series
	observe  func(JournalEntry)
	now      func() time.Time
	stamp    Stamp
}

type settings struct {
	Version int    `json:"version"`
	Engine  string `json:"engine"`
}

func Open(dir, engine string) (*Store, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("state directory must be private (mode 0700)")
	}
	lock, err := os.OpenFile(filepath.Join(dir, "daemon.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("state directory is locked: %w", err)
	}
	s := &Store{dir: dir, lock: lock, missions: map[string]Mission{}, series: newSeries(4000), now: time.Now, stamp: Stamp{Build: Build(), Engine: engine}}
	if err := migrate(dir); err != nil {
		s.Close()
		return nil, err
	}
	if err := s.load(engine); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.lock.Close() }
func (s *Store) Dir() string  { return s.dir }

// Observe calls fn after each journal entry is durable, under the store
// lock: fn must be quick and must not call the store.
func (s *Store) Observe(fn func(JournalEntry)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.observe = fn
}
func (s *Store) Project(id string) string { return filepath.Join(s.dir, "projects", id) }
func (s *Store) Control(id string) string { return filepath.Join(s.dir, "control", id) }

// Keep the old file reachable until the entire replacement is on disk.
func saveJSON(path string, value any) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".swarm-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := json.NewEncoder(f).Encode(value); err != nil {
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
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	return syncDir(dir)
}

func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func (s *Store) load(engine string) error {
	dir := filepath.Join(s.dir, "missions")
	for _, p := range []string{dir, filepath.Join(s.dir, "projects"), filepath.Join(s.dir, "control")} {
		if err := os.MkdirAll(p, 0700); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	configPath := filepath.Join(s.dir, "settings.json")
	data, err := os.ReadFile(configPath)
	want := settings{Version: 1, Engine: engine}
	switch {
	case errors.Is(err, os.ErrNotExist) && len(entries) == 0:
		if err := saveJSON(configPath, want); err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		var got settings
		if err := json.Unmarshal(data, &got); err != nil {
			return err
		}
		if got != want {
			return errors.New("state belongs to a different engine or schema version")
		}
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".swarm-") {
			continue
		}
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !segment.MatchString(id) || !e.Type().IsRegular() {
			return fmt.Errorf("unexpected state file %q", e.Name())
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return err
		}
		var m Mission
		if err := json.Unmarshal(data, &m); err != nil {
			return fmt.Errorf("mission %s: %w", id, err)
		}
		if m.ID != id || m.Revision == 0 || m.Status != m.status() {
			return fmt.Errorf("inconsistent mission %s", id)
		}
		if err := m.definition().validate(); err != nil {
			return fmt.Errorf("mission %s: %w", id, err)
		}
		for _, a := range m.Actions {
			switch a.Status {
			case Pending, Blocked:
			case Starting, Running, Failed, Succeeded:
				if a.Kind == "gnosh" && (a.RunKey == "" || a.Started == 0) {
					return fmt.Errorf("missing run identity in %s/%s", id, a.ID)
				}
				if a.Status == Succeeded && (a.Proof == nil || *a.Proof != *proof(a.Proof.Text) || a.Kind == "gnosh" && a.SessionID == "") {
					return fmt.Errorf("invalid proof in %s/%s", id, a.ID)
				}
			default:
				return fmt.Errorf("invalid status in %s/%s", id, a.ID)
			}
		}
		s.missions[id] = m
	}
	return s.loadJournal()
}

func (s *Store) loadJournal() error {
	entries, torn, err := loadJournal(filepath.Join(s.dir, journalName))
	if err != nil {
		return err
	}
	s.journal, s.torn = entries, torn
	journaled := map[string]bool{}
	for _, e := range entries {
		journaled[e.Mission] = true
		s.series.observe(e, s.journal)
	}
	if err := s.importMissions(journaled); err != nil {
		return err
	}
	s.problems = s.verifyJournal()
	return nil
}

func (s *Store) put(m Mission) (Mission, error) {
	m.Status = m.status()
	var old *Mission
	if prev, ok := s.missions[m.ID]; ok {
		old = &prev
	}
	// The journal is written ahead of the snapshot: a crash between the two
	// leaves an entry the doctor reports, never a change the journal lacks.
	if err := s.appendJournal(diff(old, m)); err != nil {
		s.fault = fmt.Errorf("append journal: %w", err)
		return Mission{}, s.fault
	}
	err := saveJSON(filepath.Join(s.dir, "missions", m.ID+".json"), m)
	if err != nil {
		s.fault = fmt.Errorf("persist mission: %w", err)
		return Mission{}, s.fault
	}
	s.missions[m.ID] = m
	return m, nil
}

func sameDefinition(a, b Definition) bool {
	return slices.Equal(a.Goals, b.Goals) && slices.EqualFunc(a.Actions, b.Actions, func(x, y ActionSpec) bool {
		return x.ID == y.ID && x.Kind == y.Kind && x.Prompt == y.Prompt && x.Priority == y.Priority && slices.Equal(x.DependsOn, y.DependsOn) && samePolicy(x.Retry, y.Retry)
	})
}

func (s *Store) Create(id string, d Definition) (Mission, bool, error) {
	var planning *agentapi.State
	if !segment.MatchString(id) {
		return Mission{}, false, fmt.Errorf("%w: invalid mission id", ErrInvalid)
	}
	if err := d.validate(); err != nil {
		return Mission{}, false, err
	}
	if len(d.Goals) != 0 {
		var err error
		planning, err = agentapi.NewState(id, d.Goals)
		if err != nil {
			return Mission{}, false, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		if err := checkPlanningIDs(d, planning); err != nil {
			return Mission{}, false, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fault != nil {
		return Mission{}, false, s.fault
	}
	if m, ok := s.missions[id]; ok {
		if !sameDefinition(m.definition(), d) {
			return Mission{}, false, fmt.Errorf("%w: mission already has another definition", ErrConflict)
		}
		return m, false, nil
	}
	for _, dir := range []string{s.Project(id), s.Control(id)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return Mission{}, false, err
		}
		if err := syncDir(filepath.Dir(dir)); err != nil {
			return Mission{}, false, err
		}
	}
	m := Mission{ID: id, Revision: 1, Planning: planning}
	for _, spec := range d.Actions {
		m.Actions = append(m.Actions, Action{ActionSpec: spec, Status: Pending})
	}
	m, err := s.put(m)
	return m, true, err
}

func (s *Store) List() ([]Mission, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fault != nil {
		return nil, s.fault
	}
	missions := make([]Mission, 0, len(s.missions))
	for _, m := range s.missions {
		missions = append(missions, m)
	}
	sort.Slice(missions, func(i, j int) bool { return missions[i].ID < missions[j].ID })
	return missions, nil
}

func (s *Store) Get(id string) (Mission, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fault != nil {
		return Mission{}, s.fault
	}
	m, ok := s.missions[id]
	if !ok {
		return Mission{}, ErrMissing
	}
	return m, nil
}

// change holds the store lock across the revision check and durable write.
// Engine calls always run outside this critical section.
func (s *Store) change(id, act string, update func(*Action, Mission) (bool, error)) (Mission, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fault != nil {
		return Mission{}, s.fault
	}
	m, ok := s.missions[id]
	if !ok {
		return Mission{}, ErrMissing
	}
	idx := slices.IndexFunc(m.Actions, func(a Action) bool { return a.ID == act })
	if idx < 0 {
		return Mission{}, ErrMissing
	}
	next := m
	next.Actions = slices.Clone(m.Actions)
	next.Revision++
	changed, err := update(&next.Actions[idx], next)
	if err != nil {
		return Mission{}, err
	}
	if !changed {
		return m, nil
	}
	return s.put(next)
}

func (s *Store) Input(id, act, text string) (Mission, error) {
	if strings.TrimSpace(text) == "" {
		return Mission{}, fmt.Errorf("%w: evidence text is required", ErrInvalid)
	}
	return s.change(id, act, func(a *Action, m Mission) (bool, error) {
		if a.Kind != "input" {
			return false, fmt.Errorf("%w: action is not an input", ErrConflict)
		}
		if a.Status == Succeeded && a.Proof.Text == text {
			return false, nil
		}
		ready, _ := prerequisites(*a, actionStates(m))
		if a.Status != Pending || !ready {
			return false, fmt.Errorf("%w: input unavailable or evidence differs", ErrConflict)
		}
		a.Status = Succeeded
		a.Ended = m.Revision
		a.Proof = proof(text)
		return true, nil
	})
}
