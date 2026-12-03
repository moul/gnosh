// Package runlog stores a bounded, ordered conversation beside one driver receipt.
package runlog

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const File = "run.json"
const maxBytes = 2 << 20
const maxField = 48 << 10
const maxEvents = 2048

type Event struct {
	Kind     string    `json:"kind"`
	At       time.Time `json:"at,omitzero"`
	Text     string    `json:"text,omitempty"`
	Name     string    `json:"name,omitempty"`
	Turn     string    `json:"turn,omitempty"`
	ID       string    `json:"id,omitempty"`
	Agent    string    `json:"agent,omitempty"`
	Args     string    `json:"args,omitempty"`
	Meta     string    `json:"meta,omitempty"`
	Diff     string    `json:"diff,omitempty"`
	Split    bool      `json:"split,omitempty"`
	Stdout   string    `json:"stdout,omitempty"`
	Stderr   string    `json:"stderr,omitempty"`
	ExitCode *int      `json:"exit_code,omitempty"`
	Tokens   *Tokens   `json:"tokens,omitempty"`
	Error    bool      `json:"error,omitempty"`
}

type Tokens struct {
	Input  int64 `json:"input_tokens"`
	Output int64 `json:"output_tokens"`
	Write  int64 `json:"cache_creation_input_tokens,omitempty"`
	Read   int64 `json:"cache_read_input_tokens,omitempty"`
}

type MemoryPoint struct {
	After    int   `json:"after"`
	Snapshot Event `json:"snapshot"`
}

type Trace struct {
	Source string  `json:"source"`
	Events []Event `json:"events"`
	// Keep the latest memory and final report even if the conversation fills up.
	History     []MemoryPoint `json:"history,omitempty"`
	MemoryAfter int           `json:"memory_after,omitempty"`
	Memory      *Event        `json:"memory,omitempty"`
	Final       *Event        `json:"final,omitempty"`
	Truncated   bool          `json:"truncated,omitempty"`
	Offset      int64         `json:"offset,omitempty"` // last complete source log line
	size        int
}

// Keep large memory snapshots valid JSON so a long project state cannot
// hide the stack. On overflow retain complete recent frames in each list.
func boundedMemory(raw string) (string, bool) {
	const budget = 512 << 10
	if len(raw) <= budget/6 {
		return raw, false
	}
	if encoded, _ := json.Marshal(raw); len(encoded) <= budget {
		return raw, false
	}
	var full map[string]json.RawMessage
	_ = json.Unmarshal([]byte(raw), &full)
	kept := map[string]any{"error": "Memory snapshot exceeded the capture limit."}
	for _, key := range []string{"stack", "frames", "popped", "facts", "rules", "thoughts"} {
		var items []json.RawMessage
		if json.Unmarshal(full[key], &items) != nil {
			continue
		}
		// Each retained list has its own budget, measured as the JSON string
		// written to disk (JSON escapes count toward the limit too).
		start, used := len(items), 0
		for start > 0 {
			b, _ := json.Marshal(string(items[start-1]))
			if used+len(b)+1 > budget/8 {
				break
			}
			start--
			used += len(b) + 1
		}
		kept[key] = items[start:]
	}
	data, _ := json.Marshal(kept)
	return string(data), true
}

func (t *Trace) Add(e Event) {
	for _, p := range []*string{&e.Kind, &e.Turn, &e.Text, &e.Name, &e.ID, &e.Agent, &e.Args, &e.Meta, &e.Diff, &e.Stdout, &e.Stderr} {
		if p == &e.Text && e.Kind == "memory" {
			snapshot, cut := boundedMemory(e.Text)
			e.Text, t.Truncated = snapshot, t.Truncated || cut
		} else if len(*p) > maxField {
			*p = strings.ToValidUTF8((*p)[:maxField], "") + "…"
			t.Truncated = true
		}
	}
	switch e.Kind {
	case "memory":
		if t.Memory != nil && t.Memory.Text != e.Text && t.MemoryAfter < len(t.Events) {
			// Retain a small window of distinct turn snapshots independently of
			// the space reserved for the latest state.
			b, _ := json.Marshal(t.Memory)
			if len(b) <= 32<<10 {
				t.History = append(t.History, MemoryPoint{After: t.MemoryAfter, Snapshot: *t.Memory})
				if len(t.History) > 16 {
					t.History = t.History[1:]
				}
			}
		}
		t.MemoryAfter = len(t.Events)
		t.Memory = &e
	case "report":
		t.Final = &e
	default:
		b, _ := json.Marshal(e)
		if len(t.Events) >= maxEvents || t.size+len(b) > maxBytes {
			t.Truncated = true
			return
		}
		t.Events = append(t.Events, e)
		t.size += len(b)
	}
}

// Load returns nil for attempts made before drivers recorded conversations.
func Load(dir string) (*Trace, error) {
	return load(filepath.Join(dir, File))
}

// SealTimeout pins the last atomic snapshot when a scheduler abandons a worker.
// The worker may keep publishing in its own directory after the lease ends.
func SealTimeout(dir string) error {
	err := os.Link(filepath.Join(dir, File), filepath.Join(dir, "timeout.json"))
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrExist) {
		return nil
	}
	return err
}

func LoadTimeout(dir string) (*Trace, error) { return load(filepath.Join(dir, "timeout.json")) }

func load(path string) (*Trace, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const limit = 4 << 20
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if len(b) > limit {
		return nil, errors.New("run capture exceeds size limit")
	}
	var t Trace
	if err = json.Unmarshal(b, &t); err != nil {
		return nil, err
	}
	for _, e := range t.Events {
		b, _ := json.Marshal(e)
		t.size += len(b)
	}
	return &t, nil
}

func (t *Trace) Save(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".run-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(t)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, File))
}
