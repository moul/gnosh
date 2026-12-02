// Package gnoshtools exposes the same typed operations to a CLI or a Gnosh
// session over MCP. The operator fixes the mission, actor and URL before launch.
package gnoshtools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/gnosh-ai/gnosh/swarm/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type operation struct {
	name string
	add  func(*mcp.Server)
	call func(context.Context, []byte) (any, error)
}

func typed[I, O any](name, description string, call func(context.Context, I) (O, error)) operation {
	return operation{name: name,
		add: func(s *mcp.Server) {
			mcp.AddTool(s, &mcp.Tool{Name: name, Description: description}, func(ctx context.Context, _ *mcp.CallToolRequest, in I) (*mcp.CallToolResult, O, error) {
				out, err := call(ctx, in)
				return nil, out, err
			})
		},
		call: func(ctx context.Context, raw []byte) (any, error) {
			if len(raw) == 0 || bytes.TrimSpace(raw)[0] != '{' {
				return nil, errors.New("input must be a JSON object")
			}
			d := json.NewDecoder(bytes.NewReader(raw))
			d.DisallowUnknownFields()
			var in I
			if err := d.Decode(&in); err != nil {
				return nil, err
			}
			if err := d.Decode(new(any)); err != io.EOF {
				return nil, errors.New("expected exactly one JSON object")
			}
			return call(ctx, in)
		},
	}
}

func operations(c *sdk.Client) []operation {
	return []operation{
		typed("read_objective", "Read the objective, mission revision, proposed actions, structured observations and evidence.", c.ReadObjective),
		typed("propose_action", "Propose an action for an objective. Keep request_id stable across deliveries.", c.ProposeAction),
		typed("record_observation", "Record an action's structured measurement. Reuse its request_id on retry.", c.RecordObservation),
		typed("attach_evidence", "Attach a verifier's independent measurement and artifact digest to an observation.", c.AttachEvidence),
		typed("request_evaluation", "Ask Swarm to revise the objective plan from an observation and its verified evidence.", c.RequestEvaluation),
	}
}

// Call runs one tool with JSON input and returns its typed output.
func Call(ctx context.Context, c *sdk.Client, name string, raw []byte) (any, error) {
	raw = bytes.TrimSpace(raw)
	for _, op := range operations(c) {
		if op.name == name {
			return op.call(ctx, raw)
		}
	}
	return nil, fmt.Errorf("unknown operation %q", name)
}

func NewServer(c *sdk.Client) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "swarm", Version: "0.1.0"}, nil)
	for _, op := range operations(c) {
		op.add(s)
	}
	return s
}
