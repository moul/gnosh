package swarm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// SchemaVersion is the store layout this build writes. A store records its
// version in schema.json; at Open, the forward migrations below run in
// order, each keeping a copy of the journal as journal.v<N>.bak before it
// rewrites anything. A store newer than SchemaVersion is refused, never
// rewritten. A store written before schema.json existed is version 1.
const SchemaVersion = 3

const schemaName = "schema.json"

// Migration turns a store of version From into version From+1.
type Migration struct {
	From int
	Name string
	Run  func(dir string) error
}

// Migrations are applied in order under the project store lock.
var Migrations = []Migration{
	{From: 1, Name: "fold the simulator's attempt.json outputs into the journal and snapshots", Run: migrateAttemptFiles},
	{From: 2, Name: "bind autopilot controls, goals and planner tasks to the project graph", Run: migrateAutopilot},
}

type schemaFile struct {
	Version int    `json:"version"`
	Build   string `json:"build,omitempty"` // the build that last wrote it
}

// ReadSchema returns the store's schema version; present is false when
// the store has no schema file.
func ReadSchema(dir string) (version int, present bool, err error) {
	b, err := os.ReadFile(filepath.Join(dir, schemaName))
	if errors.Is(err, os.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	var f schemaFile
	if err := json.Unmarshal(b, &f); err != nil || f.Version < 1 {
		return 0, true, fmt.Errorf("invalid %s", schemaName)
	}
	return f.Version, true, nil
}

// WriteSchema records version as the store's schema.
func WriteSchema(dir string, version int) error {
	return saveJSON(filepath.Join(dir, schemaName), schemaFile{Version: version, Build: Build()})
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// migrate brings the store in dir to SchemaVersion. A fresh store is
// stamped with the current version.
func migrate(dir string) error {
	v, present, err := ReadSchema(dir)
	if err != nil {
		return err
	}
	if !present {
		if !exists(filepath.Join(dir, "settings.json")) && !exists(filepath.Join(dir, journalName)) {
			return WriteSchema(dir, SchemaVersion)
		}
		v = 1
	}
	if v > SchemaVersion {
		return fmt.Errorf("store schema v%d is newer than this build understands (v%d): refusing to start; run a newer swarm", v, SchemaVersion)
	}
	for v < SchemaVersion {
		var m *Migration
		for i := range Migrations {
			if Migrations[i].From == v {
				m = &Migrations[i]
			}
		}
		if m == nil {
			return fmt.Errorf("no migration from store schema v%d", v)
		}
		if err := backupJournal(dir, v); err != nil {
			return fmt.Errorf("back up the journal before migration v%d: %w", v, err)
		}
		if err := recoverBeforeMigration(dir); err != nil {
			return err
		}
		if err := m.Run(dir); err != nil {
			return fmt.Errorf("migration v%d to v%d (%s): %w", v, v+1, m.Name, err)
		}
		v++
		if err := WriteSchema(dir, v); err != nil {
			return err
		}
	}
	return nil
}

// backupJournal copies the journal to journal.v<N>.bak. An existing
// backup is kept: it is the original from an interrupted migration.
func backupJournal(dir string, version int) error {
	src := filepath.Join(dir, journalName)
	dst := filepath.Join(dir, fmt.Sprintf("journal.v%d.bak", version))
	if !exists(src) || exists(dst) {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := errors.Join(out.Sync(), out.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	return syncDir(dir)
}

// rewriteJournal replaces the journal atomically with entries.
func rewriteJournal(dir string, entries []JournalEntry) error {
	var buf bytes.Buffer
	for _, e := range entries {
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		buf.Write(append(b, '\n'))
	}
	tmp := filepath.Join(dir, ".swarm-journal")
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return err
	}
	f, err := os.Open(tmp)
	if err != nil {
		return err
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, journalName)); err != nil {
		return err
	}
	return syncDir(dir)
}

// legacyExecution is the attempt.json the simulator wrote beside each run
// before attempt outputs lived in the store (schema v1).
type legacyExecution struct {
	Outcome  string `json:"outcome"`
	ExitCode int    `json:"exit_code"`
	Attempts []struct {
		N        int    `json:"n"`
		Outcome  string `json:"outcome"`
		ExitCode int    `json:"exit_code"`
		Output   string `json:"output"`
		Stderr   string `json:"stderr"`
		Tools    []struct {
			Tool       string `json:"tool"`
			Input      string `json:"input"`
			Output     string `json:"output"`
			DurationMS int64  `json:"duration_ms"`
			OK         bool   `json:"ok"`
		} `json:"tools"`
	} `json:"attempts"`
}

func (x legacyExecution) output(text string) (*Output, *int) {
	o := &Output{Text: text}
	var stderr []string
	for _, a := range x.Attempts {
		if a.Output != "" {
			o.Text = a.Output
		}
		if a.Stderr != "" {
			stderr = append(stderr, fmt.Sprintf("attempt %d: %s", a.N, a.Stderr))
		}
		for _, t := range a.Tools {
			c := ToolCall{Name: t.Tool, Input: t.Input, Output: t.Output, DurationMS: t.DurationMS}
			if !t.OK {
				c.Error, c.Output = t.Output, ""
			}
			o.ToolCalls = append(o.ToolCalls, c)
		}
	}
	o.Stderr = strings.Join(stderr, "\n")
	code := x.ExitCode
	return bounded(o, text), &code
}

// migrateAttemptFiles (v1 to v2) moves what the simulator kept in
// control/<mission>/<run>/attempt.json into the store fields the console
// reads: Output, ExitCode and Outcome of the journal entry that ended the
// attempt, and of the mission snapshot. The files stay on disk.
func migrateAttemptFiles(dir string) error {
	entries, _, err := loadJournal(filepath.Join(dir, journalName))
	if err != nil {
		return err
	}
	read := func(mission, key string) (legacyExecution, bool) {
		var x legacyExecution
		b, err := os.ReadFile(filepath.Join(dir, "control", mission, key, "attempt.json"))
		if err != nil || json.Unmarshal(b, &x) != nil {
			return x, false
		}
		return x, true
	}
	changed := false
	for i, e := range entries {
		ends := e.Kind == JournalStatus && (e.From == Starting || e.From == Running) && e.To != Running && e.To != Starting
		if !ends || e.Output != nil || e.RunKey == "" {
			continue
		}
		x, ok := read(e.Mission, e.RunKey)
		if !ok {
			continue
		}
		entries[i].Output, entries[i].ExitCode = x.output(e.Result)
		if entries[i].Outcome == "" {
			entries[i].Outcome = terminalOutcome(e)
		}
		changed = true
	}
	if changed {
		if err := rewriteJournal(dir, entries); err != nil {
			return err
		}
	}
	snaps, err := os.ReadDir(filepath.Join(dir, "missions"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, f := range snaps {
		if !strings.HasSuffix(f.Name(), ".json") || strings.HasPrefix(f.Name(), ".") {
			continue
		}
		path := filepath.Join(dir, "missions", f.Name())
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var m Mission
		if err := json.Unmarshal(b, &m); err != nil {
			return err
		}
		dirty := false
		for i, a := range m.Actions {
			if a.Output != nil || a.RunKey == "" || (a.Status != Succeeded && a.Status != Failed) {
				continue
			}
			if x, ok := read(m.ID, a.RunKey); ok {
				text := ""
				if a.Proof != nil {
					text = a.Proof.Text
				}
				m.Actions[i].Output, m.Actions[i].ExitCode = x.output(text)
				if m.Actions[i].Outcome == "" {
					m.Actions[i].Outcome = map[string]string{Succeeded: OutcomeSucceeded, Failed: OutcomeFailed}[a.Status]
				}
				dirty = true
			}
		}
		if dirty {
			if err := saveJSON(path, m); err != nil {
				return err
			}
		}
	}
	return nil
}
