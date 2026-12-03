package app

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"github.com/gnosh-ai/gnosh/internal/transcript"
)

func (f *printer) detailTime(at time.Time) time.Time {
	if f.runDetail {
		return at
	}
	return time.Time{}
}

// Snapshot the session-owned stack and the project's published mem state while
// this session still owns its transcript. A subsequent run may change either.
func (f *printer) runMemory(final bool) {
	c, ok := f.c.(*controls)
	if !ok {
		return
	}
	l := c.cur()
	var frames []map[string]string
	for _, e := range transcript.Conversation(l.ts.Entries()) {
		if e.Type == transcript.TypeFrame {
			frames = append(frames, map[string]string{"op": string(e.Op), "frame": e.Frame, "label": e.Label, "result": e.Result})
		}
	}
	memory := map[string]any{"stack": l.ts.Stack(), "frames": frames}
	if l.memStatusPath != "" {
		file, err := os.Open(l.memStatusPath)
		if err == nil {
			defer file.Close()
			var status struct {
				Mem json.RawMessage `json:"mem"`
			}
			err = json.NewDecoder(io.LimitReader(file, 1<<20)).Decode(&status)
			if err == nil {
				memory["state"] = status.Mem
			}
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			memory["error"] = "Memory state unavailable"
		}
	}
	data, err := json.Marshal(memory)
	if err != nil {
		return
	}
	sum := sha256.Sum256(data)
	if !final && sum == f.lastMemory {
		return
	}
	f.lastMemory = sum
	f.line(map[string]any{"type": "memory", "session_id": l.ts.ID(), "timestamp": f.p.now(), "memory": json.RawMessage(data)})
}
