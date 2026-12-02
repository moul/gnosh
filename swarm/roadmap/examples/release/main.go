// Command release prints all three projections of a synthetic release rehearsal.
package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/gnosh-ai/gnosh/swarm/roadmap"
)

//go:embed roadmap.json
var planJSON string

//go:embed mem.json
var memJSON string

// render projects the embedded roadmap, or the roadmap file named by the
// optional first argument (used by goalloop/verify-roadmap.sh).
func render() error {
	source := planJSON
	if len(os.Args) == 2 {
		b, err := os.ReadFile(os.Args[1])
		if err != nil {
			return err
		}
		source = string(b)
	}
	plan, err := roadmap.DecodeRoadmap(strings.NewReader(source))
	if err != nil {
		return err
	}
	mem, err := roadmap.DecodeMem(strings.NewReader(memJSON))
	if err != nil {
		return err
	}
	views, err := roadmap.Project(plan, mem)
	if err != nil {
		return err
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	return out.Encode(views)
}

func main() {
	if err := render(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
