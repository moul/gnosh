// Command swarmctl invokes a single mission-scoped Swarm operation or serves
// all five as Gnosh tools over MCP stdio.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/gnosh-ai/gnosh/swarm/sdk"
	"github.com/gnosh-ai/gnosh/swarm/sdk/gnoshtools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		var api *sdk.APIError
		if errors.As(err, &api) {
			_ = json.NewEncoder(os.Stderr).Encode(api)
		} else {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, input io.Reader, output, diagnostics io.Writer) error {
	fs := flag.NewFlagSet("swarmctl", flag.ContinueOnError)
	fs.SetOutput(diagnostics)
	base := fs.String("url", os.Getenv("SWARM_URL"), "daemon base URL (or SWARM_URL)")
	socket := fs.String("socket", os.Getenv("SWARM_SOCKET"), "daemon Unix socket (or SWARM_SOCKET)")
	mission := fs.String("mission", os.Getenv("SWARM_MISSION"), "mission ID (or SWARM_MISSION)")
	project := fs.String("project", os.Getenv("SWARM_PROJECT"), "project ID (or SWARM_PROJECT)")
	actor := fs.String("actor", os.Getenv("SWARM_ACTOR"), "actor ID (or SWARM_ACTOR)")
	fs.Usage = func() {
		fmt.Fprintln(diagnostics, "swarmctl (-socket FILE | -url URL) -mission ID -actor ID COMMAND [JSON]")
		fmt.Fprintln(diagnostics, "Commands: read-objective, propose-action, record-observation, attach-evidence, request-evaluation, mcp")
		fmt.Fprintln(diagnostics, "Each operation reads one JSON object from its argument or stdin. The mcp command uses stdio.")
		fmt.Fprintln(diagnostics, "swarmctl -socket FILE [-project ID] [-mission ID] autopilot pause|resume|step|drain|status")
		fmt.Fprintln(diagnostics, "swarmctl -socket FILE gate approve|reject MISSION/ACTION -m COMMENT")
		fmt.Fprintln(diagnostics, "swarmctl -socket FILE human done MISSION/ACTION [-m OUTPUT]")
		fs.PrintDefaults()
	}
	usage := fs.Usage
	fs.Usage = func() { usage(); fmt.Fprintln(diagnostics, graphUsage) }
	if err := fs.Parse(args); err != nil {
		return err
	}
	rest := fs.Args()
	if len(rest) > 0 && graphCommands[rest[0]] {
		if *project == "" {
			*project = "demo"
		}
		return runGraph(ctx, *socket, *project, rest, input, output, diagnostics)
	}
	if len(rest) > 0 && (rest[0] == "autopilot" || rest[0] == "gate" || rest[0] == "human") {
		if *socket == "" || *base != "" {
			return errors.New("operator commands require -socket FILE")
		}
		return operator(ctx, rest, *socket, *project, *mission, output, diagnostics)
	}
	if len(rest) < 1 || len(rest) > 2 {
		fs.Usage()
		return errors.New("expected one command and optional JSON input")
	}
	var c *sdk.Client
	var err error
	switch {
	case *socket != "" && *base == "":
		c, err = sdk.NewUnixClient(*socket, *mission, *actor)
	case *socket == "" && *base != "":
		c, err = sdk.NewClient(*base, *mission, *actor, nil)
	default:
		return errors.New("pass exactly one of -socket and -url")
	}
	if err != nil {
		return err
	}
	if rest[0] == "mcp" {
		if len(rest) != 1 {
			return errors.New("mcp takes no input argument")
		}
		return gnoshtools.NewServer(c).Run(ctx, &mcp.StdioTransport{})
	}
	if len(rest) == 2 {
		input = strings.NewReader(rest[1])
	}
	const maxInput = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(input, maxInput+1))
	if err != nil {
		return err
	}
	if len(raw) > maxInput {
		return errors.New("input exceeds 1 MiB")
	}
	out, err := gnoshtools.Call(ctx, c, strings.ReplaceAll(rest[0], "-", "_"), raw)
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(out)
}
