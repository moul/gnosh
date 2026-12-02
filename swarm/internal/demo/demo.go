// Package demo holds the English demonstration roadmap that swarm-console
// seeds with -seed-demo: four missions under a "Q1 launch" roadmap, submitted
// through the swarmd API like any other mission, and the pacing the built-in
// simulator applies to them so the console shows live progress.
package demo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// Env, set to "1" in the simulator's environment, paces demo actions.
const Env = "SWARM_SIM_DEMO"

// StuckAfter is the lease age the doctor flags in the demo, short enough
// that the demo's one silent session turns amber within a minute.
const StuckAfter = 25 * time.Second

// Step is one demo action with its simulated duration and outcome.
type Step struct {
	ID        string
	Prompt    string // empty for an operator input
	DependsOn []string
	Priority  int
	Seconds   int
	Result    string // proof text on success
	Failure   string // non-empty: the simulator fails this action
	Thought   string // what the session keeps in mem while it works
}

// Mission is one demo mission.
type Mission struct {
	ID, Title, Brief string
	Steps            []Step
	Facts, Rules     [][2]string // name, text: what the mission's mem keeps for every session
}

// Notes is the mem the simulated session of label (mission/action) shows.
func Notes(label, session string) (swarm.SessionNotes, bool) {
	for _, m := range Missions {
		for _, s := range m.Steps {
			if m.ID+"/"+s.ID != label {
				continue
			}
			n := swarm.SessionNotes{Session: session, Frame: s.ID}
			thought := s.Thought
			if thought == "" {
				thought = "Plan: " + strings.TrimSuffix(s.Prompt, ".") + ", then pop with what came of it."
			}
			n.Thoughts = append(n.Thoughts, swarm.MemNote{Name: "approach", Text: thought, By: session})
			for _, f := range m.Facts {
				n.Facts = append(n.Facts, swarm.MemNote{Name: f[0], Text: f[1]})
			}
			for _, r := range m.Rules {
				n.Rules = append(n.Rules, swarm.MemNote{Name: r[0], Text: r[1]})
			}
			return n, true
		}
	}
	return swarm.SessionNotes{}, false
}

// Objective is one node of the roadmap graph; each links missions.
type Objective struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Requires []string `json:"requires"`
	Missions []string `json:"missions"`
}

// Missions is the demo set, in submission order.
var Missions = []Mission{
	{ID: "docs-site", Title: "Ship the docs site", Brief: "Publish the user guides and the API reference on a static site, with every link checked.", Steps: []Step{
		{ID: "outline", Prompt: "Draft the docs site outline: getting started, concepts, guides, API reference.", Priority: 2, Seconds: 3, Result: "Outline with 4 sections and 18 pages committed to docs/outline.md."},
		{ID: "outline/write-guides", Prompt: "Write the getting-started and concepts guides from the outline.", DependsOn: []string{"outline"}, Priority: 2, Seconds: 6, Result: "Guides written: 7 pages, 5 runnable examples."},
		{ID: "outline/api-reference", Prompt: "Generate the API reference from the package doc comments.", DependsOn: []string{"outline"}, Priority: 2, Seconds: 6, Result: "API reference generated for 12 packages."},
		{ID: "publish-preview", Prompt: "Build the site and publish a preview build.", DependsOn: []string{"outline/write-guides", "outline/api-reference"}, Priority: 2, Seconds: 4, Result: "Preview build published, 25 pages rendered."},
		{ID: "publish-preview/check-links", Prompt: "Check every internal and external link of the preview build.", DependsOn: []string{"publish-preview"}, Priority: 2, Seconds: 2, Result: "312 links checked, 0 broken."},
	}, Facts: [][2]string{{"cmd/docs-build", "make docs builds the site into public/"}, {"docs/style", "Guides use second person and present tense."}}, Rules: [][2]string{{"no-broken-links", "Never publish a build with a broken internal link."}}},
	{ID: "issue-triage", Title: "Triage the open issues", Brief: "Export the open issues, label duplicates and summarise what blocks the launch.", Steps: []Step{
		{ID: "export-issues", Prompt: "Export the open issues of the tracker to issues.json.", Priority: 1, Seconds: 3, Result: "148 open issues exported."},
		{ID: "export-issues/label-duplicates", Prompt: "Label likely duplicates among the exported issues.", DependsOn: []string{"export-issues"}, Priority: 1, Seconds: 4, Failure: "issue tracker answered HTTP 429 (rate limited) after 60 label updates"},
		{ID: "export-issues/label-duplicates-retry", Prompt: "Retry the duplicate labelling with batched updates and backoff, skipping the 60 already labelled.", DependsOn: []string{"export-issues"}, Seconds: 7, Result: "Retry succeeded: 23 duplicates labelled in 3 batches."},
		{ID: "summarise-blockers", Prompt: "Summarise the issues that block the Q1 launch, grouped by area.", DependsOn: []string{"export-issues/label-duplicates-retry"}, Seconds: 9, Result: "9 launch blockers: 4 docs, 3 release, 2 realm."},
	}, Facts: [][2]string{{"tracker/rate-limit", "The tracker allows 60 label updates per minute."}}, Rules: [][2]string{{"no-close", "Label issues; never close one without a person."}}},
	{ID: "realm-leases", Title: "Gno realm: on-chain mission leases", Brief: "A Gno realm that leases a mission to one worker at a time, with expiry and renewal.", Steps: []Step{
		{ID: "draft-realm-api", Prompt: "Draft the realm API: Lease, Renew, Release and the expiry rule.", Seconds: 4, Result: "Realm API drafted: 3 functions, 1 event."},
		{ID: "draft-realm-api/lease-tests", Prompt: "Write table tests for lease, renewal, release and expiry.", DependsOn: []string{"draft-realm-api"}, Seconds: 7, Result: "14 tests written, all pass."},
		{ID: "draft-realm-api/expiry-logic", Prompt: "Implement lease expiry by block height.", DependsOn: []string{"draft-realm-api"}, Seconds: 11, Result: "Expiry implemented; a lease lapses after 100 blocks.", Thought: "Block height, not wall time: validators disagree on time."},
		// This session never reports back, so its lease ages and the doctor flags it.
		{ID: "draft-realm-api/gas-profile", Prompt: "Profile the gas cost of Lease and Renew under load.", DependsOn: []string{"draft-realm-api"}, Seconds: 1800, Result: "Gas profile recorded.", Thought: "The load generator stopped answering after 40 calls; waiting on it."},
		{ID: "approve-gas-budget", DependsOn: []string{"draft-realm-api/lease-tests", "draft-realm-api/expiry-logic"}},
		{ID: "approve-gas-budget/deploy-testnet", Prompt: "Deploy the realm to a local test network and run the tests against it.", DependsOn: []string{"approve-gas-budget"}, Seconds: 5, Result: "Realm deployed to the local test network."},
	}, Facts: [][2]string{{"realm/path", "gno.land/r/demo/leases"}, {"lease/expiry", "A lease lapses after 100 blocks unless renewed."}}, Rules: [][2]string{{"testnet-only", "Deploy to the local test network only, never to a public chain."}}},
	{ID: "release-pipeline", Title: "Harden the release pipeline", Brief: "Reproducible, signed release builds with an SBOM, proven by a dry run.", Steps: []Step{
		{ID: "pin-toolchain", Prompt: "Pin the Go toolchain and every CI action to an exact version.", Seconds: 3, Result: "Toolchain and 9 CI actions pinned."},
		{ID: "pin-toolchain/reproducible-build", Prompt: "Make two clean builds and compare their checksums.", DependsOn: []string{"pin-toolchain"}, Seconds: 5, Result: "Two clean builds are byte-identical."},
		{ID: "pin-toolchain/sbom", Prompt: "Generate an SBOM for the release artifacts.", DependsOn: []string{"pin-toolchain"}, Seconds: 4, Result: "SBOM generated: 41 modules."},
		{ID: "sign-artifacts", Prompt: "Sign the release artifacts and verify the signatures.", DependsOn: []string{"pin-toolchain/reproducible-build"}, Seconds: 4, Result: "6 artifacts signed and verified."},
		{ID: "dry-run-release", Prompt: "Run the whole release in dry-run mode.", DependsOn: []string{"sign-artifacts", "pin-toolchain/sbom"}, Seconds: 6, Result: "Dry run completed: 6 artifacts, SBOM, checksums."},
	}, Facts: [][2]string{{"cmd/release", "make release DRY_RUN=1"}, {"go/toolchain", "go1.27.1, pinned in go.mod"}}, Rules: [][2]string{{"sign-before-publish", "Every artifact is signed and verified before it is published."}}},
}

// Objectives is the "Q1 launch" roadmap: a graph of mission subgraphs.
var Objectives = []Objective{
	{ID: "OBJ-1", Title: "Harden the release pipeline", Requires: []string{}, Missions: []string{"release-pipeline"}},
	{ID: "OBJ-2", Title: "Triage the open issues", Requires: []string{}, Missions: []string{"issue-triage"}},
	{ID: "OBJ-3", Title: "On-chain mission leases", Requires: []string{"OBJ-1"}, Missions: []string{"realm-leases"}},
	{ID: "OBJ-4", Title: "Ship the docs site", Requires: []string{"OBJ-2"}, Missions: []string{"docs-site"}},
}

// Definition is the swarmd definition of m.
func (m Mission) Definition() swarm.Definition {
	var d swarm.Definition
	for _, s := range m.Steps {
		kind := "gnosh"
		if s.Prompt == "" {
			kind = "input"
		}
		d.Actions = append(d.Actions, swarm.ActionSpec{ID: s.ID, Kind: kind, DependsOn: s.DependsOn, Prompt: s.Prompt, Priority: s.Priority})
	}
	return d
}

// Roadmap returns the console roadmap metadata for the demo set.
func Roadmap() []byte {
	type label struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Brief string `json:"brief"`
	}
	labels := make([]label, len(Missions))
	for i, m := range Missions {
		labels[i] = label{m.ID, m.Title, m.Brief}
	}
	b, err := json.Marshal(map[string]any{"title": "Q1 launch", "description": "Four missions that together ship the Q1 launch.", "objectives": Objectives, "missions": labels})
	if err != nil {
		panic(err)
	}
	return b
}

// Pace returns the simulated duration and outcome of the action labelled
// mission/action. ok is false for an action outside the demo set.
func Pace(label string) (d time.Duration, result, failure string, ok bool) {
	for _, m := range Missions {
		for _, s := range m.Steps {
			if m.ID+"/"+s.ID == label {
				return time.Duration(s.Seconds) * time.Second, s.Result, s.Failure, true
			}
		}
	}
	return 0, "", "", false
}

// Seed submits the demo missions to the swarmd API on socket, unless the
// store already holds a mission. It returns the number of missions created.
func Seed(ctx context.Context, socket string) (int, error) {
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}}
	call := func(method, path string, body, out any) error {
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
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		if err != nil {
			return err
		}
		if resp.StatusCode/100 != 2 {
			return fmt.Errorf("%s %s: %d %s", method, path, resp.StatusCode, bytes.TrimSpace(data))
		}
		if out != nil {
			return json.Unmarshal(data, out)
		}
		return nil
	}
	var existing []json.RawMessage
	if err := call("GET", "/v1/missions", nil, &existing); err != nil {
		return 0, err
	}
	if len(existing) != 0 {
		return 0, nil
	}
	for i, m := range Missions {
		if err := call("PUT", "/v1/missions/"+m.ID, m.Definition(), nil); err != nil {
			return i, err
		}
	}
	return len(Missions), nil
}

// Enabled reports whether the simulator runs in demo pacing mode.
func Enabled() bool { return os.Getenv(Env) == "1" }
