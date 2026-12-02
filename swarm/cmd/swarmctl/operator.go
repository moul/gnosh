package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"net/url"
	"strings"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
)

func operator(ctx context.Context, args []string, socket, project, mission string, out, diagnostics io.Writer) error {
	if len(args) < 2 {
		return errors.New("expected an operator command")
	}
	method, path := "POST", ""
	var body any
	fs := flag.NewFlagSet(args[0]+" "+args[1], flag.ContinueOnError)
	fs.SetOutput(diagnostics)
	switch args[0] {
	case "autopilot":
		fs.StringVar(&project, "project", project, "project scope")
		fs.StringVar(&mission, "mission", mission, "mission scope")
		if err := fs.Parse(args[2:]); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return errors.New("unexpected autopilot arguments")
		}
		path = "/v1/autopilot/" + args[1]
		switch args[1] {
		case "pause", "resume", "step", "drain":
			body = autopilot.Scope{Mission: mission}
		case "status":
			method = "GET"
			q := url.Values{}
			q.Set("mission", mission)
			path += "?" + q.Encode()
		default:
			return errors.New("expected pause, resume, step, drain or status")
		}
	case "gate", "human":
		if (args[0] == "gate" && args[1] != "approve" && args[1] != "reject") || (args[0] == "human" && args[1] != "done") || len(args) < 3 {
			return errors.New("expected gate approve|reject ID -m COMMENT or human done ID [-m OUTPUT]")
		}
		message := fs.String("m", "", "review comment or manual action output")
		if err := fs.Parse(args[3:]); err != nil {
			return err
		}
		if fs.NArg() != 0 || (args[0] == "gate" && strings.TrimSpace(*message) == "") {
			return errors.New("a gate decision requires -m COMMENT after the node ID")
		}
		node := args[2]
		if mission != "" {
			node = mission + "/" + node
		}
		parts := strings.Split(node, "/")
		for i, part := range parts {
			if part == "" || part == "." || part == ".." {
				return errors.New("invalid node ID")
			}
			parts[i] = url.PathEscape(part)
		}
		path = "/v1/" + args[0] + "/" + args[1] + "/" + strings.Join(parts, "/")
		body = map[string]string{"message": *message}
	}
	c := newSockClient(socket, project)
	if project != "" {
		path = c.base + strings.TrimPrefix(path, "/v1")
	}
	return c.call(ctx, method, path, body, out)
}
