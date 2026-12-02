// Package logring keeps the most recent log lines of swarmd, its driver and
// the console in memory, so the console can show and filter them without a
// log file. The ring is bounded: once full, the oldest line goes first.
package logring

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// Levels, from the least to the most severe.
const (
	Debug = "debug"
	Info  = "info"
	Warn  = "warn"
	Error = "error"
)

var rank = map[string]int{Debug: 0, Info: 1, Warn: 2, Error: 3}

// Entry is one log line.
type Entry struct {
	Seq     uint64    `json:"seq"`
	At      time.Time `json:"at"`
	Level   string    `json:"level"`
	Source  string    `json:"source"` // swarmd, driver, console
	Mission string    `json:"mission,omitempty"`
	Action  string    `json:"action,omitempty"`
	Session string    `json:"session,omitempty"`
	Message string    `json:"message"`
}

// Ring is a bounded, concurrency-safe buffer of entries. The zero value is
// not usable; call New. A nil *Ring discards every line.
type Ring struct {
	mu      sync.Mutex
	entries []Entry
	start   int // index of the oldest entry once full
	next    uint64
	now     func() time.Time
}

// New returns a ring that holds at most capacity lines.
func New(capacity int) *Ring {
	if capacity < 1 {
		capacity = 1
	}
	return &Ring{entries: make([]Entry, 0, capacity), now: time.Now}
}

// Add appends e, setting its sequence number and, if zero, its time.
func (r *Ring) Add(e Entry) {
	if r == nil {
		return
	}
	if _, ok := rank[e.Level]; !ok {
		e.Level = Info
	}
	e.Message = strings.TrimSpace(e.Message)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next++
	e.Seq = r.next
	if e.At.IsZero() {
		e.At = r.now().UTC()
	}
	if len(r.entries) < cap(r.entries) {
		r.entries = append(r.entries, e)
		return
	}
	r.entries[r.start] = e
	r.start = (r.start + 1) % len(r.entries)
}

// Logf adds a formatted line.
func (r *Ring) Logf(level, source, mission, action, session, format string, args ...any) {
	r.Add(Entry{Level: level, Source: source, Mission: mission, Action: action, Session: session, Message: fmt.Sprintf(format, args...)})
}

// Filter selects entries. Zero fields match everything.
type Filter struct {
	After   uint64 // only entries with a larger sequence number
	Level   string // this level or a more severe one
	Mission string
	Session string
	Source  string
	Text    string // case-insensitive substring of the message or ids
	Limit   int    // the most recent Limit matches; 0 means all
}

// Query returns the matching entries in order, and the last sequence number
// the ring has assigned, which a follower passes back as After.
func (r *Ring) Query(f Filter) ([]Entry, uint64) {
	if r == nil {
		return []Entry{}, 0
	}
	min := rank[f.Level]
	text := strings.ToLower(f.Text)
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []Entry{}
	for i := range r.entries {
		e := r.entries[(r.start+i)%len(r.entries)]
		if e.Seq <= f.After || rank[e.Level] < min ||
			(f.Mission != "" && e.Mission != f.Mission) ||
			(f.Session != "" && e.Session != f.Session) ||
			(f.Source != "" && e.Source != f.Source) {
			continue
		}
		if text != "" && !strings.Contains(strings.ToLower(e.Message+" "+e.Mission+" "+e.Action+" "+e.Session), text) {
			continue
		}
		out = append(out, e)
	}
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[len(out)-f.Limit:]
	}
	return out, r.next
}

// Len is the number of lines held.
func (r *Ring) Len() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.entries)
}

// Cap is the most lines the ring holds.
func (r *Ring) Cap() int {
	if r == nil {
		return 0
	}
	return cap(r.entries)
}

// Writer returns an io.Writer that adds each written line at level from
// source, so a standard logger or a child's stderr can feed the ring.
func (r *Ring) Writer(level, source string) *LineWriter {
	return &LineWriter{ring: r, level: level, source: source}
}

// LineWriter splits writes into lines.
type LineWriter struct {
	mu            sync.Mutex
	ring          *Ring
	level, source string
	partial       []byte
}

func (w *LineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.partial = append(w.partial, p...)
	for {
		i := strings.IndexByte(string(w.partial), '\n')
		if i < 0 {
			break
		}
		if line := strings.TrimSpace(string(w.partial[:i])); line != "" {
			w.ring.Add(Entry{Level: w.level, Source: w.source, Message: line})
		}
		w.partial = w.partial[i+1:]
	}
	if len(w.partial) > 8192 {
		w.ring.Add(Entry{Level: w.level, Source: w.source, Message: string(w.partial)})
		w.partial = nil
	}
	return len(p), nil
}
