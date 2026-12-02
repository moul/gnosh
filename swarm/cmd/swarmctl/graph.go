package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Project and graph commands talk to swarmd's Unix socket directly; there
// is no HTTP write route for them.
var graphCommands = map[string]bool{"project": true, "note": true, "goal": true, "edge": true, "state": true, "score": true, "mission": true, "graph": true}

const graphUsage = `Project and graph commands (over -socket; -project ID, default demo):
  swarmctl -socket S project create ID -title T [-driver EXEC -engine-id ID]
  swarmctl -socket S project list
  swarmctl -socket S project set-driver ID (-driver EXEC -engine-id ID | -driver default)
  swarmctl -socket S -project P note ID -title T [-body B] [-state todo|done] [-author A] [-link L]... [-at RFC3339]
  swarmctl -socket S -project P state ID todo|done [-at RFC3339]
  swarmctl -socket S -project P goal ID -title T [-body B] [-depends A,B] [-requires JSON_ARRAY] [-at RFC3339]
  swarmctl -socket S -project P edge FROM TO [-remove] [-at RFC3339]      (FROM depends on TO)
  swarmctl -socket S -project P score GOAL VALUE [-metric M] [-version V] [-at RFC3339]
  swarmctl -socket S -project P mission ID < definition.json
  swarmctl -socket S -project P graph`

type links []string

func (l *links) String() string     { return strings.Join(*l, ",") }
func (l *links) Set(v string) error { *l = append(*l, v); return nil }

type sockClient struct {
	h    *http.Client
	base string // /v1/p/<project>
}

func newSockClient(socket, project string) sockClient {
	return sockClient{
		h: &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		}}},
		base: "/v1/p/" + url.PathEscape(project),
	}
}

func (c sockClient) call(ctx context.Context, method, path string, body any, out io.Writer) error {
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://swarm"+path, payload)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.h.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s %s: HTTP %d %s", method, path, resp.StatusCode, bytes.TrimSpace(data))
	}
	_, err = out.Write(data)
	return err
}

func atFlag(fs *flag.FlagSet) *string {
	return fs.String("at", "", "record the event at this RFC3339 time instead of now")
}

func parseAt(v string) (*time.Time, error) {
	if v == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return nil, fmt.Errorf("-at: %w", err)
	}
	return &t, nil
}

// parseInterleaved parses flags that may follow positional arguments.
func parseInterleaved(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

func runGraph(ctx context.Context, socket, project string, args []string, input io.Reader, out, diag io.Writer) error {
	if socket == "" {
		return errors.New("project and graph commands need -socket (or SWARM_SOCKET)")
	}
	c := newSockClient(socket, project)
	fs := flag.NewFlagSet("swarmctl "+args[0], flag.ContinueOnError)
	fs.SetOutput(diag)
	fs.Usage = func() { fmt.Fprintln(diag, graphUsage); fs.PrintDefaults() }
	need := func(pos []string, n int, what string) error {
		if len(pos) != n {
			fs.Usage()
			return fmt.Errorf("%s: expected %s", args[0], what)
		}
		return nil
	}
	switch args[0] {
	case "project":
		title := fs.String("title", "", "project title")
		driver := fs.String("driver", "", "driver executable (\"default\" with set-driver: the daemon's)")
		engine := fs.String("engine-id", "", "stable engine id of that driver and profile")
		pos, err := parseInterleaved(fs, args[1:])
		if err != nil {
			return err
		}
		if len(pos) == 0 {
			fs.Usage()
			return errors.New("project: expected create, list or set-driver")
		}
		switch pos[0] {
		case "list":
			return c.call(ctx, "GET", "/v1/projects", nil, out)
		case "create":
			if err := need(pos, 2, "create ID -title T"); err != nil {
				return err
			}
			return c.call(ctx, "PUT", "/v1/projects/"+url.PathEscape(pos[1]), map[string]string{"title": *title, "driver": *driver, "engine_id": *engine}, out)
		case "set-driver":
			if err := need(pos, 2, "set-driver ID -driver EXEC -engine-id ID"); err != nil {
				return err
			}
			return c.call(ctx, "PUT", "/v1/projects/"+url.PathEscape(pos[1])+"/driver", map[string]string{"driver": *driver, "engine_id": *engine}, out)
		}
		return fmt.Errorf("project: unknown subcommand %q", pos[0])
	case "note", "goal":
		title := fs.String("title", "", "title")
		body := fs.String("body", "", "text (markdown-ish)")
		state := fs.String("state", "", "note: todo or done")
		author := fs.String("author", "", "who wrote or did it")
		depends := fs.String("depends", "", "comma-separated ids this node depends on")
		var requires string
		if args[0] == "goal" {
			fs.StringVar(&requires, "requires", "", "ordered mission requirements as a JSON array")
		}
		var ls links
		fs.Var(&ls, "link", "a link (repeatable)")
		at := atFlag(fs)
		pos, err := parseInterleaved(fs, args[1:])
		if err != nil {
			return err
		}
		if err := need(pos, 1, "ID"); err != nil {
			return err
		}
		t, err := parseAt(*at)
		if err != nil {
			return err
		}
		spec := map[string]any{"kind": args[0], "title": *title, "body": *body, "author": *author, "links": []string(ls)}
		if *state != "" {
			spec["state"] = *state
		}
		if t != nil {
			spec["at"] = t
		}
		var deps []string
		for _, id := range strings.Split(*depends, ",") {
			if id = strings.TrimSpace(id); id != "" {
				deps = append(deps, id)
			}
		}
		if len(deps) > 0 {
			spec["depends_on"] = deps
		}
		if requires != "" {
			if !json.Valid([]byte(requires)) {
				return errors.New("-requires: expected a JSON array of mission requirements")
			}
			spec["requires"] = json.RawMessage(requires)
		}
		return c.call(ctx, "PUT", c.base+"/nodes/"+url.PathEscape(pos[0]), spec, out)
	case "state":
		at := atFlag(fs)
		pos, err := parseInterleaved(fs, args[1:])
		if err != nil {
			return err
		}
		if err := need(pos, 2, "ID todo|done"); err != nil {
			return err
		}
		t, err := parseAt(*at)
		if err != nil {
			return err
		}
		return c.call(ctx, "PUT", c.base+"/nodes/"+url.PathEscape(pos[0])+"/state", map[string]any{"state": pos[1], "at": t}, out)
	case "edge":
		remove := fs.Bool("remove", false, "remove the dependency")
		at := atFlag(fs)
		pos, err := parseInterleaved(fs, args[1:])
		if err != nil {
			return err
		}
		if err := need(pos, 2, "FROM TO"); err != nil {
			return err
		}
		t, err := parseAt(*at)
		if err != nil {
			return err
		}
		return c.call(ctx, "PUT", c.base+"/edges", map[string]any{"from": pos[0], "to": pos[1], "remove": *remove, "at": t}, out)
	case "score":
		metric := fs.String("metric", "", "what the value measures")
		version := fs.String("version", "", "the version that produced the score (default: the daemon's build)")
		at := atFlag(fs)
		pos, err := parseInterleaved(fs, args[1:])
		if err != nil {
			return err
		}
		if err := need(pos, 2, "GOAL VALUE"); err != nil {
			return err
		}
		v, err := strconv.ParseFloat(pos[1], 64)
		if err != nil {
			return fmt.Errorf("score: %w", err)
		}
		t, err := parseAt(*at)
		if err != nil {
			return err
		}
		return c.call(ctx, "POST", c.base+"/goals/"+url.PathEscape(pos[0])+"/scores", map[string]any{"value": v, "metric": *metric, "version": *version, "at": t}, out)
	case "mission":
		pos, err := parseInterleaved(fs, args[1:])
		if err != nil {
			return err
		}
		if err := need(pos, 1, "ID, with the definition on stdin"); err != nil {
			return err
		}
		var def any
		if err := json.NewDecoder(io.LimitReader(input, 1<<20)).Decode(&def); err != nil {
			return fmt.Errorf("mission definition: %w", err)
		}
		return c.call(ctx, "PUT", c.base+"/missions/"+url.PathEscape(pos[0]), def, out)
	case "graph":
		return c.call(ctx, "GET", c.base+"/graph", nil, out)
	}
	return fmt.Errorf("unknown command %q", args[0])
}
