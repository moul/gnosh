package swarm

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// DefaultProject is the project the unscoped /v1 routes address, and the
// one a store written before projects existed becomes.
const DefaultProject = "demo"

// LegacyTitle is the title of the project a pre-project store becomes.
const LegacyTitle = "Demo: v2.0 launch"

// Project is one tenant of a swarm state directory: an independent story
// with its own store under <root>/projects/<id>/ (missions, journal, graph,
// mem, history, metrics) and its own driver.
type Project struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Driver  string    `json:"driver,omitempty"`    // empty: the daemon's default driver
	Engine  string    `json:"engine_id,omitempty"` // empty: the daemon's default engine id
	Created time.Time `json:"created_at"`
}

const projectFile = "project.json"

// ProjectDir is the store directory of project id under root.
func ProjectDir(root, id string) string { return filepath.Join(root, "projects", id) }

// ValidProject reports whether id can name a project.
func ValidProject(id string) bool { return segment.MatchString(id) && !strings.HasPrefix(id, ".") }

// ReadProject reads the metadata of project id.
func ReadProject(root, id string) (Project, error) {
	var p Project
	b, err := os.ReadFile(filepath.Join(ProjectDir(root, id), projectFile))
	if errors.Is(err, os.ErrNotExist) {
		return p, ErrMissing
	}
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return p, fmt.Errorf("project %s: %w", id, err)
	}
	if p.ID != id {
		return p, fmt.Errorf("project %s: metadata names %q", id, p.ID)
	}
	return p, nil
}

// WriteProject writes the metadata of p, creating its directory.
func WriteProject(root string, p Project) error {
	if !ValidProject(p.ID) {
		return fmt.Errorf("%w: invalid project id", ErrInvalid)
	}
	if strings.TrimSpace(p.Title) == "" || len(p.Title) > 200 {
		return fmt.Errorf("%w: a title of 1 to 200 bytes is required", ErrInvalid)
	}
	dir := ProjectDir(root, p.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	if p.Created.IsZero() {
		p.Created = time.Now().UTC()
	}
	return saveJSON(filepath.Join(dir, projectFile), p)
}

// EnsureProject creates project id with title unless it exists.
func EnsureProject(root, id, title string) (Project, error) {
	p, err := ReadProject(root, id)
	if !errors.Is(err, ErrMissing) {
		return p, err
	}
	p = Project{ID: id, Title: title, Created: time.Now().UTC()}
	return p, WriteProject(root, p)
}

// ListProjects lists the projects under root, sorted by id.
func ListProjects(root string) ([]Project, error) {
	entries, err := os.ReadDir(filepath.Join(root, "projects"))
	if errors.Is(err, os.ErrNotExist) {
		return []Project{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Project{}
	for _, e := range entries {
		if !e.IsDir() || !ValidProject(e.Name()) {
			continue
		}
		p, err := ReadProject(root, e.Name())
		if errors.Is(err, ErrMissing) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// legacyNames are the entries of a store written before projects; they
// move, as they are, into projects/demo.
var legacyNames = []string{"settings.json", schemaName, journalName, pendingCommit, "missions", "projects", "control"}

// MigrateLegacy moves a single-project store found at root (one written
// before projects existed, recognised by root/settings.json) into project
// DefaultProject titled LegacyTitle. No file is rewritten: every entry is
// renamed into a staging directory that becomes projects/demo, so an
// interrupted migration resumes at the next start. It reports whether it
// migrated anything.
func MigrateLegacy(root string) (bool, error) {
	staging := filepath.Join(root, ".migrate-"+DefaultProject)
	if !exists(filepath.Join(root, "settings.json")) && !exists(staging) {
		return false, nil
	}
	if exists(filepath.Join(ProjectDir(root, DefaultProject), projectFile)) && !exists(staging) {
		return false, errors.New("both a legacy store and a demo project exist; move one aside")
	}
	if v, _, err := ReadSchema(root); err != nil || v > SchemaVersion {
		if err != nil {
			return false, err
		}
		return false, fmt.Errorf("store schema v%d is newer than v%d", v, SchemaVersion)
	}
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return false, err
	}
	for _, name := range legacyNames {
		from, to := filepath.Join(root, name), filepath.Join(staging, name)
		if !exists(from) || exists(to) {
			continue
		}
		if err := os.Rename(from, to); err != nil {
			return false, err
		}
	}
	baks, _ := filepath.Glob(filepath.Join(root, "journal.v*.bak"))
	for _, b := range baks {
		if err := os.Rename(b, filepath.Join(staging, filepath.Base(b))); err != nil {
			return false, err
		}
	}
	if err := syncDir(root); err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Join(root, "projects"), 0o700); err != nil {
		return false, err
	}
	if !exists(filepath.Join(staging, projectFile)) {
		meta := Project{ID: DefaultProject, Title: LegacyTitle, Created: time.Now().UTC()}
		if err := saveJSON(filepath.Join(staging, projectFile), meta); err != nil {
			return false, err
		}
	}
	if err := os.Rename(staging, ProjectDir(root, DefaultProject)); err != nil {
		return false, err
	}
	if err := syncDir(filepath.Join(root, "projects")); err != nil {
		return false, err
	}
	return true, nil
}

// SetEngine rewrites the engine id a closed store belongs to. The caller
// guarantees no run of the old engine is in flight.
func SetEngine(dir, engine string) error {
	path := filepath.Join(dir, "settings.json")
	if !exists(path) {
		return nil
	}
	return saveJSON(path, settings{Version: 1, Engine: engine})
}

// Busy reports whether a mission of the store has a run in flight.
func (s *Store) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.missions {
		for _, a := range m.Actions {
			if a.Status == Starting || a.Status == Running {
				return true
			}
		}
	}
	return false
}
