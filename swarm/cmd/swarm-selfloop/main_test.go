package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// fakeLLM is an OpenAI-compatible chat endpoint that answers each role
// from a script and records the prompts it received.
type fakeLLM struct {
	mu        sync.Mutex
	proposals []string // the proposer's answer per round
	proposer  []string // the proposer's user messages
	round     int
}

func (f *fakeLLM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v1/chat/completions" {
		http.NotFound(w, r)
		return
	}
	var req struct {
		Messages []chatMessage `json:"messages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) != 2 {
		http.Error(w, "bad request", 400)
		return
	}
	system, user := req.Messages[0].Content, req.Messages[1].Content
	f.mu.Lock()
	var answer string
	switch {
	case strings.Contains(system, "proposer"):
		f.proposer = append(f.proposer, user)
		answer = f.proposals[min(f.round, len(f.proposals)-1)]
		f.round++
	case strings.Contains(system, "editor") && strings.Contains(user, "Greet louder"):
		answer = "<think>easy</think>```json\n{\"file\":\"swarm/hello/hello.go\",\"search\":\"\\\"hi\\\"\",\"replace\":\"\\\"hello\\\"\"}\n```"
	case strings.Contains(system, "editor"):
		answer = `{"file":"swarm/hello/hello.go","search":"not in the file","replace":"x"}`
	case strings.Contains(system, "reviewer"):
		answer = `{"verdict":"accept","reason":"small and correct"}`
	}
	f.mu.Unlock()
	json.NewEncoder(w).Encode(map[string]any{
		"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": answer}}},
		"usage":   map[string]int{"prompt_tokens": 90, "completion_tokens": 10, "total_tokens": 100},
	})
}

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git(context.Background(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// testRepo makes a git repo with one Go file under swarm/.
func testRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, "swarm", "hello"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "swarm", "hello", "hello.go"), []byte("package hello\n\nconst Greeting = \"hi\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, repo, "init", "-q", "-b", "main")
	gitT(t, repo, "add", "swarm")
	gitT(t, repo, "commit", "-q", "-m", "init")
	return repo
}

type harness struct {
	cfg   config
	llm   *fakeLLM
	gates int
}

func newHarness(t *testing.T, proposals ...string) *harness {
	t.Helper()
	h := &harness{llm: &fakeLLM{proposals: proposals}}
	srv := httptest.NewServer(h.llm)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	h.cfg = config{
		Data: filepath.Join(dir, "data"), Repo: testRepo(t), Worktree: filepath.Join(dir, "integ"),
		Project: "dogfood", LLM: srv.URL + "/v1", Model: "fake", Rounds: 1, PerRound: 3,
		Gate: func(context.Context, string) (bool, string) { h.gates++; return true, "fake gate passed" },
	}
	return h
}

func (h *harness) open(t *testing.T) *swarm.Store {
	t.Helper()
	s, err := openStore(h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestRoundProposesRunsGatesReviewsAndIntegrates(t *testing.T) {
	h := newHarness(t, `{"missions":[
		{"id":"greet","title":"Greet louder","cause":"charter","why":"hi is too short","file":"swarm/hello/hello.go","goal":"say hello"},
		{"id":"Greet","title":"Greet more","cause":"charter","why":"same id","file":"swarm/hello/hello.go","goal":"say hello"},
		{"id":"broken","title":"Rename nothing","cause":"nope","why":"bad edit","file":"swarm/hello/hello.go","goal":"break"}]}`)
	h.cfg.Prompt = "Make the greeting friendlier."
	if err := run(t.Context(), h.cfg); err != nil {
		t.Fatal(err)
	}
	p := h.llm.proposer[0]
	for _, want := range []string{defaultCharter, "Make the greeting friendlier.", "[charter]", "swarm/hello/hello.go"} {
		if !strings.Contains(p, want) {
			t.Fatalf("proposer prompt lacks %q:\n%s", want, p)
		}
	}
	wt := h.cfg.Worktree
	if got := gitT(t, wt, "rev-parse", "--abbrev-ref", "HEAD"); got != "integration" {
		t.Fatalf("worktree branch %q", got)
	}
	if got := gitT(t, wt, "log", "-1", "--format=%s"); got != "selfloop: Greet louder" {
		t.Fatalf("last commit %q", got)
	}
	if got := gitT(t, wt, "status", "--porcelain"); got != "" {
		t.Fatalf("worktree left dirty: %s", got)
	}
	b, _ := os.ReadFile(filepath.Join(wt, "swarm", "hello", "hello.go"))
	if !strings.Contains(string(b), `"hello"`) {
		t.Fatalf("edit not applied: %s", b)
	}
	if h.gates != 1 {
		t.Fatalf("%d gates, want 1 (the broken edit never reaches the gate)", h.gates)
	}

	ev := h.open(t).Evolution()
	c := ev.Counters
	if c.Rounds != 1 || c.Proposed != 2 || c.Accepted != 1 || c.Rejected != 1 || c.GateRuns != 1 || c.GatePasses != 1 {
		t.Fatalf("counters %+v", c)
	}
	// proposer 100 on the round, then run and review 100 each, then the broken run 100.
	if c.Tokens != 400 {
		t.Fatalf("tokens %d, want 400", c.Tokens)
	}
	greet, ok := ev.Mission("m1-greet")
	if !ok || greet.Stage != "integrated" || greet.Commit != gitT(t, wt, "rev-parse", "HEAD") || !strings.Contains(greet.Diffstat, "hello.go") || greet.Tokens != 200 {
		t.Fatalf("integrated mission %+v", greet)
	}
	if greet.CausedBy == nil || greet.CausedBy.Node != "directive/charter" || greet.Why != "hi is too short" {
		t.Fatalf("cause %+v", greet.Origin)
	}
	broken, ok := ev.Mission("m1-broken")
	if !ok || broken.Stage != "rejected" || !strings.Contains(broken.Reason, "matches 0 times") {
		t.Fatalf("rejected mission %+v", broken)
	}
	// An unknown cause key falls back to the newest prompt.
	if broken.CausedBy == nil || broken.CausedBy.Node != "directive/prompt" {
		t.Fatalf("fallback cause %+v", broken.Origin)
	}
	if greet.Title != "Greet louder" {
		t.Fatalf("a reused mission id replaced the first proposal: %+v", greet)
	}
	d := ev.Directives
	if d.Charter == nil || d.Charter.Author != "selfloop" || len(d.Prompts) != 1 || d.Prompts[0].Author != "selfloop" {
		t.Fatalf("directives %+v", d)
	}
}

func TestEditorRejectionRevertsAndFeedsTheNextRound(t *testing.T) {
	h := newHarness(t,
		`{"missions":[{"id":"broken","title":"Rename nothing","cause":"charter","why":"bad","file":"swarm/hello/hello.go","goal":"x"},{"id":"missing","title":"Edit a ghost","cause":"charter","why":"bad","file":"swarm/ghost.go","goal":"x"}]}`,
		`[]`)
	h.cfg.Rounds = 2
	if err := run(t.Context(), h.cfg); err != nil {
		t.Fatal(err)
	}
	if len(h.llm.proposer) != 2 {
		t.Fatalf("%d proposer calls", len(h.llm.proposer))
	}
	second := h.llm.proposer[1]
	for _, want := range []string{"[rejected-m1-broken]", "matches 0 times", "[rejected-m1-missing]", "not an existing file"} {
		if !strings.Contains(second, want) {
			t.Fatalf("second proposer prompt lacks %q:\n%s", want, second)
		}
	}
	if got := gitT(t, h.cfg.Worktree, "rev-list", "--count", "HEAD"); got != "1" {
		t.Fatalf("%s commits on integration, want 1", got)
	}
	c := h.open(t).Evolution().Counters
	if c.Rounds != 2 || c.Rejected != 2 || c.Accepted != 0 {
		t.Fatalf("counters %+v", c)
	}
}

func TestIntegratedWorkIsShownAndNotProposedAgain(t *testing.T) {
	greet := `{"missions":[{"id":"greet","title":"Greet louder","cause":"charter","why":"short","file":"swarm/hello/hello.go","goal":"say hello"}]}`
	h := newHarness(t, greet, strings.Replace(greet, `"id":"greet"`, `"id":"greet-v2"`, 1))
	h.cfg.Rounds = 2
	if err := run(t.Context(), h.cfg); err != nil {
		t.Fatal(err)
	}
	second := h.llm.proposer[1]
	for _, want := range []string{"Already integrated: do NOT propose", "m1-greet: Greet louder", "hello.go | 2"} {
		if !strings.Contains(second, want) {
			t.Fatalf("second proposer prompt lacks %q:\n%s", want, second)
		}
	}
	ev := h.open(t).Evolution()
	if c := ev.Counters; c.Proposed != 1 || c.Accepted != 1 || c.Rounds != 2 {
		t.Fatalf("the integrated title came back: %+v", c)
	}
	if _, ok := ev.Mission("m2-greet-v2"); ok {
		t.Fatal("m2-greet-v2 was proposed")
	}
}

func TestDecodeJSONAndMissionID(t *testing.T) {
	var v struct{ A int }
	if err := decodeJSON("<think>{\"A\":1}</think>sure: ```json\n{\"A\":2}\n```", &v); err != nil || v.A != 2 {
		t.Fatalf("%v %+v", err, v)
	}
	if got := missionID(3, "Fix the Doctor!", ""); got != "m3-fix-the-doctor" {
		t.Fatal(got)
	}
	if got := missionID(1, "", "  "); got != "m1-mission" {
		t.Fatal(got)
	}
	if _, ok := swarmPath("swarm/../etc/passwd"); ok {
		t.Fatal("escaping path accepted")
	}
}
