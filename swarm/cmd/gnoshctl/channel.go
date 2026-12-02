// The stdio MCP child belongs to the background run. A separate operator
// process can inspect a question and answer it after the launcher disconnects.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

const notify = "notifications/claude/channel/permission"

var requestID = regexp.MustCompile("^[a-km-z]{5}$")
var ticketID = regexp.MustCompile("^[a-km-z]{5}\\.[0-9]+$")

type question struct {
	ID          string `json:"request_id"`
	Tool        string `json:"tool_name"`
	Description string `json:"description"`
	Preview     string `json:"input_preview"`
	Ticket      string `json:"ticket,omitempty"`
}

func controlDir() (string, error) {
	dir := os.Getenv("GNOSHCTL_DIR")
	if dir == "" {
		parent, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(parent, "gnoshctl")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !st.IsDir() || st.Mode().Perm()&0077 != 0 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return "", fmt.Errorf("%s must be an owner-only directory owned by this user", dir)
	}
	return dir, nil
}

func channel(session, dir string) error {
	ctx, cancel := context.WithCancel(context.Background())
	var serves sync.WaitGroup
	defer func() { cancel(); serves.Wait() }()
	var mu sync.Mutex
	enc := json.NewEncoder(os.Stdout)
	send := func(msg map[string]any) error {
		mu.Lock()
		defer mu.Unlock()
		msg["jsonrpc"] = "2.0"
		return enc.Encode(msg)
	}
	in := json.NewDecoder(os.Stdin)
	for {
		var m struct {
			Method string
			ID     json.RawMessage
			Params json.RawMessage
		}
		if err := in.Decode(&m); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		var result any
		switch m.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": "2025-06-18",
				"serverInfo":      map[string]string{"name": "control", "version": "1"},
				"capabilities": map[string]any{
					"tools":        struct{}{},
					"experimental": map[string]any{"claude/channel": struct{}{}, "claude/channel/permission": struct{}{}},
				},
			}
		case "tools/list":
			result = map[string]any{"tools": []any{}}
		case "ping":
			result = struct{}{}
		case notify + "_request":
			var q question
			if err := json.Unmarshal(m.Params, &q); err != nil || !requestID.MatchString(q.ID) {
				return errors.New("invalid permission request from Gnosh")
			}
			serves.Add(1)
			go func() {
				defer serves.Done()
				if err := offer(ctx, dir, session, q, send); err != nil && ctx.Err() == nil {
					fmt.Fprintln(os.Stderr, err)
				}
			}()
			continue
		default:
			if m.ID != nil {
				if err := send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32601, "message": "unknown method"}}); err != nil {
					return err
				}
			}
			continue
		}
		if err := send(map[string]any{"id": m.ID, "result": result}); err != nil {
			return err
		}
	}
}

// A fresh ticket is local to this run and question, even across a resume.
func offer(ctx context.Context, base, session string, q question, send func(map[string]any) error) error {
	dir, err := os.MkdirTemp(base, session+"."+q.ID+".")
	if err != nil {
		return err
	}
	defer os.Remove(dir)
	q.Ticket = strings.TrimPrefix(filepath.Base(dir), session+".")
	listener, err := net.Listen("unix", filepath.Join(dir, "q"))
	if err != nil {
		return err
	}
	defer listener.Close()
	end := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer end()
	for {
		conn, err := listener.Accept()
		if err != nil {
			return err
		}
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		var choice string
		err = json.NewEncoder(conn).Encode(q)
		if err == nil {
			err = json.NewDecoder(conn).Decode(&choice)
		}
		if err != nil || (choice != "allow" && choice != "deny") {
			conn.Close()
			continue
		}
		err = send(map[string]any{"method": notify, "params": map[string]string{"request_id": q.ID, "behavior": choice}})
		if err == nil {
			err = json.NewEncoder(conn).Encode("submitted")
		}
		conn.Close()
		return err
	}
}

func connect(dir string) (net.Conn, question, error) {
	var q question
	c, err := net.DialTimeout("unix", filepath.Join(dir, "q"), time.Second)
	if err != nil {
		return nil, q, err
	}
	_ = c.SetDeadline(time.Now().Add(4 * time.Second))
	if err := json.NewDecoder(c).Decode(&q); err != nil {
		c.Close()
		return nil, q, err
	}
	return c, q, nil
}

func pending(session string) error {
	base, err := controlDir()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return err
	}
	questions := []question{}
	for _, entry := range entries {
		ticket, ok := strings.CutPrefix(entry.Name(), session+".")
		if !ok || !entry.IsDir() || !ticketID.MatchString(ticket) {
			continue
		}
		conn, q, err := connect(filepath.Join(base, entry.Name()))
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
			continue
		}
		if err != nil {
			return err
		}
		conn.Close()
		questions = append(questions, q)
	}
	return json.NewEncoder(os.Stdout).Encode(questions)
}

func answer(session, ticket, choice string) error {
	if !ticketID.MatchString(ticket) {
		return errors.New("invalid question ticket")
	}
	base, err := controlDir()
	if err != nil {
		return err
	}
	c, q, err := connect(filepath.Join(base, session+"."+ticket))
	if err != nil {
		return err
	}
	defer c.Close()
	if q.Ticket != ticket {
		return errors.New("question changed")
	}
	if err := json.NewEncoder(c).Encode(choice); err != nil {
		return err
	}
	var receipt string
	if err := json.NewDecoder(c).Decode(&receipt); err != nil {
		return err
	}
	if receipt != "submitted" {
		return errors.New("missing verdict receipt")
	}
	return nil
}
