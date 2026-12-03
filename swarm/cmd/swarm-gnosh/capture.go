package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/runlog"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

type envelope struct {
	Errors                                  []string
	IsError                                 bool `json:"is_error"`
	Usage                                   *runlog.Tokens
	Type, Subtype, Text, Result, Diff, Name string
	CallID                                  string    `json:"tool_use_id"`
	Session                                 string    `json:"session_id"`
	Agent                                   string    `json:"agent_id"`
	At                                      time.Time `json:"timestamp"`
	Parts                                   json.RawMessage
	Attachments                             json.RawMessage
	Memory                                  json.RawMessage
	Meta                                    json.RawMessage `json:"tool_use_result"`
	Message                                 json.RawMessage
}

type nativeMessage struct {
	ID      string
	Usage   *runlog.Tokens
	Content []struct {
		Type, ID, Name, Text, Thinking string
		CallID                         string `json:"tool_use_id"`
		Input, Content                 json.RawMessage
		Error                          bool `json:"is_error"`
	}
}

// jsonText keeps structured inputs and results readable and preserves numbers.
func jsonText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if raw[0] == '"' && json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

func captureLine(t *runlog.Trace, line []byte, session string) {
	var v envelope
	if json.Unmarshal(line, &v) != nil || v.Session != session {
		return
	}
	e := runlog.Event{At: v.At, Agent: v.Agent}
	switch v.Type {
	case "system":
		if v.Subtype == "prompt" {
			e.Kind, e.Text = "system", v.Text
		} else {
			e.Kind, e.Name, e.Meta = "event", v.Subtype, string(line)
		}
	case "prompt":
		e.Kind, e.Text, e.Meta, e.Args = "prompt", v.Text, jsonText(v.Parts), jsonText(v.Attachments)
	case "shell_end":
		e.Kind, e.ID, e.Name, e.Text = "shell_end", v.CallID, v.Name, v.Text
		e.Meta = jsonText(v.Meta)
		captureShell(t, &e, v.Meta)
	case "memory":
		e.Kind, e.Text = "memory", jsonText(v.Memory)
	case "result", "turn_result":
		e.Kind, e.Text, e.Error, e.Meta = "report", v.Result, v.IsError, string(line)
		if e.Text == "" {
			e.Text = strings.Join(v.Errors, "\n")
		}
		if v.Type == "turn_result" {
			e.Kind, e.Tokens = v.Type, v.Usage
		}
	case "assistant", "user":
		var msg nativeMessage
		if json.Unmarshal(v.Message, &msg) != nil {
			return
		}
		for _, b := range msg.Content {
			block := e
			block.Turn = msg.ID
			block.Tokens = msg.Usage
			block.ID = msg.ID
			switch b.Type {
			case "text":
				block.Kind, block.Text = v.Type, b.Text
			case "thinking":
				block.Kind, block.Text = "thinking", b.Thinking
			case "tool_use":
				block.Kind, block.ID, block.Name, block.Args = "call", b.ID, b.Name, jsonText(b.Input)
			case "tool_result":
				block.Kind, block.ID, block.Text, block.Error = "result", b.CallID, jsonText(b.Content), b.Error
				block.Meta, block.Diff = jsonText(v.Meta), v.Diff
				captureShell(t, &block, v.Meta)
			default:
				block.Kind, block.Text = "event", string(line)
			}
			t.Add(block)
		}
		return
	case "":
		return
	default:
		e.Kind, e.Name, e.Meta = "event", v.Type, string(line)
	}
	t.Add(e)
}

func captureShell(t *runlog.Trace, e *runlog.Event, meta json.RawMessage) {
	var shell struct {
		ExitCode        *int
		Stdout, Stderr  *string
		StreamTruncated bool
	}
	if json.Unmarshal(meta, &shell) == nil {
		e.ExitCode = shell.ExitCode
		e.Split = shell.Stdout != nil || shell.Stderr != nil
		if shell.Stdout != nil {
			e.Stdout = *shell.Stdout
		}
		if shell.Stderr != nil {
			e.Stderr = *shell.Stderr
		}
		t.Truncated = t.Truncated || shell.StreamTruncated
	}
}

// Read complete JSONL records without allocating in proportion to a command's
// output. Leave an unfinished final line for the next inspection.
func readLines(src io.Reader, consume func([]byte), skipped func()) (int64, error) {
	const maxLine = 8 << 20
	r := bufio.NewReader(src)
	var offset int64
	for {
		var line []byte
		size := 0
		for {
			part, err := r.ReadSlice('\n')
			size += len(part)
			if size <= maxLine {
				line = append(line, part...)
			}
			if errors.Is(err, bufio.ErrBufferFull) {
				continue
			}
			if errors.Is(err, io.EOF) {
				return offset, nil
			}
			if err != nil {
				return offset, err
			}
			break
		}
		offset += int64(size)
		if size > maxLine {
			skipped()
		} else {
			consume(line)
		}
	}
}

// The registry row has already been matched by project, name and session ID.
// Persist the source offset with the events so a restarted poll cannot double
// count or lose a completed line.
func captureLog(j swarm.Job, path string) (os.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dir := filepath.Join(j.Control, j.Key)
	t, err := runlog.Load(dir)
	if err != nil {
		return nil, err
	}
	if t == nil {
		t = &runlog.Trace{Source: "gnosh"}
	}
	if _, err = f.Seek(t.Offset, io.SeekStart); err != nil {
		return nil, err
	}
	n, err := readLines(f, func(line []byte) { captureLine(t, line, j.SessionID) }, func() { t.Truncated = true })
	if err != nil {
		return nil, err
	}
	if n > 0 {
		t.Offset += n
		if err := t.Save(dir); err != nil {
			return nil, err
		}
	}
	return f.Stat()
}
