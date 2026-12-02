package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestDogfoodSmoke is the end-to-end smoke: the console with -seed-demo,
// examples/dogfood.sh through swarmctl on its socket, the console routes of
// both projects, then a clean stop. SWARM_SMOKE_DATA picks the state
// directory (default: a temporary one, removed after).
func TestDogfoodSmoke(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the binaries")
	}
	root, err := os.MkdirTemp("", "swd-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	console, ctl := filepath.Join(root, "swarm-console"), filepath.Join(root, "swarmctl")
	for bin, pkg := range map[string]string{console: ".", ctl: "../swarmctl"} {
		if out, err := exec.Command("go", "build", "-o", bin, pkg).CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", pkg, err, out)
		}
	}
	data := os.Getenv("SWARM_SMOKE_DATA")
	if data == "" {
		data = filepath.Join(root, "d")
	}
	if data, err = filepath.Abs(data); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(console, "-listen", "127.0.0.1:0", "-data", data, "-seed-demo", "-demo-speed", "25")
	var stderr lockedBuffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("no URL: %v\n%s", err, stderr.String())
	}
	base := strings.TrimSpace(line)
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			_ = cmd.Process.Signal(syscall.SIGTERM)
			_ = cmd.Wait()
		}
	}
	defer stop()

	sock := filepath.Join(data, "swarm.sock")
	run := exec.Command("sh", "../../examples/dogfood.sh", sock)
	run.Env = append(os.Environ(), "SWARMCTL="+ctl)
	out, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("dogfood.sh: %v\n%s\n%s", err, out, stderr.String())
	}
	t.Logf("dogfood.sh: %s", strings.TrimSpace(string(out)))

	get := func(path string) []byte {
		t.Helper()
		res, err := http.Get(base + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 {
			t.Fatalf("GET %s: %d %s", path, res.StatusCode, body)
		}
		return body
	}
	var projects []struct{ ID, Title string }
	if json.Unmarshal(get("/console/v1/projects"), &projects); len(projects) != 2 || projects[0].Title != "Demo: v2.0 launch" || projects[1].Title != "Gnosh Swarm builds itself" {
		t.Fatalf("projects: %+v", projects)
	}
	var graph struct {
		Nodes []struct{ ID, Kind, State string }
		Edges []struct{ From, To string }
	}
	json.Unmarshal(get("/console/v1/p/dogfood/graph"), &graph)
	kinds := map[string]int{}
	for _, n := range graph.Nodes {
		kinds[n.Kind]++
	}
	if kinds["note"] != 7 || kinds["goal"] != 3 || kinds["mission"] != 1 || len(graph.Edges) != 11 {
		t.Fatalf("dogfood graph: %v, %d edges", kinds, len(graph.Edges))
	}
	var scores struct{ Scores []struct{ Version string } }
	if json.Unmarshal(get("/console/v1/p/dogfood/goals/tokens/scores"), &scores); len(scores.Scores) != 3 || scores.Scores[0].Version != "v1.9.0" {
		t.Fatalf("scores: %+v", scores)
	}
	var notes struct{ Notes []struct{ ID, Author string } }
	if json.Unmarshal(get("/console/v1/p/dogfood/notes"), &notes); len(notes.Notes) != 7 {
		t.Fatalf("notes: %+v", notes)
	}
	for _, n := range notes.Notes {
		if n.Author != "" {
			t.Errorf("viewer received the author of note %s", n.ID)
		}
	}
	if feed := string(get("/console/v1/p/dogfood/feed")); !strings.Contains(feed, "Gnosh Swarm builds itself") || !strings.Contains(feed, "tok-audit") || strings.Contains(feed, "storage-migration") {
		t.Fatalf("dogfood feed: %.300s", feed)
	}
	if page := string(get("/p/dogfood/")); !strings.Contains(page, "projectSwitcher") {
		t.Fatal("the project page lacks the switcher")
	}
	// The demo's history compares two builds from the start.
	var metrics struct{ Versions []struct{ Build string } }
	if json.Unmarshal(get("/console/v1/p/demo/metrics"), &metrics); len(metrics.Versions) < 2 {
		t.Fatalf("versions: %+v", metrics.Versions)
	}
	for _, p := range []string{"/console/v1/p/dogfood/history?limit=5", "/console/v1/p/dogfood/doctor", "/console/v1/p/dogfood/metrics", "/console/v1/history?limit=5", "/console/v1/p/demo/attempts?build=v1.9.0&limit=3"} {
		get(p)
	}
	// The dogfood mission runs on the simulator here, with its attempt
	// recorded like any other.
	deadline := time.Now().Add(30 * time.Second)
	for {
		var att struct {
			Attempts []struct{ Outcome, Build string }
		}
		json.Unmarshal(get("/console/v1/p/dogfood/attempts?mission=tok-audit"), &att)
		if len(att.Attempts) > 0 && att.Attempts[0].Outcome == "succeeded" && att.Attempts[0].Build != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("tok-audit attempts: %+v\n%s", att, stderr.String())
		}
		time.Sleep(200 * time.Millisecond)
	}
	stop()
	if out, _ := exec.Command("pgrep", "-f", console+" work").Output(); len(strings.TrimSpace(string(out))) != 0 {
		// Demo sessions are detached; stop the ones this smoke started.
		for _, pid := range strings.Fields(string(out)) {
			_ = exec.Command("kill", pid).Run()
		}
		t.Logf("stopped detached demo sessions: %s", strings.Fields(string(out)))
	}
	time.Sleep(300 * time.Millisecond)
	if out, _ := exec.Command("pgrep", "-f", console+" work").Output(); len(strings.TrimSpace(string(out))) != 0 {
		t.Fatalf("swarm-console work processes left: %s", out)
	}
}
