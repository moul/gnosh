// Command replay runs the deterministic goal-loop example.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/gnosh-ai/gnosh/swarm/goalloop/replay"
)

func main() {
	asJSON := flag.Bool("json", false, "emit the graph records and content-addressed evidence")
	flag.Parse()
	r, err := replay.Example(context.Background())
	if err == nil {
		if *asJSON {
			e := json.NewEncoder(os.Stdout)
			e.SetIndent("", "  ")
			err = e.Encode(r)
		} else {
			err = r.WriteText(os.Stdout)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
