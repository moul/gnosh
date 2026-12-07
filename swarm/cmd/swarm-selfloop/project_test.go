package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A non-Go repository: the scope is the whole repo, the gate is a shell
// command, the charter comes from a file, the roadmap goals are candidate
// missions, and a mission may create a new file.
func TestOtherRepoWithShellGateCharterFileAndRoadmap(t *testing.T) {
	h := newHarness(t, `{"missions":[{"id":"econ-tips","title":"Add tips","cause":"goal-econ-tips","why":"the roadmap asks for it","file":"gno.land/r/wiki/tip.gno","goal":"func Tip"}]}`)
	repo := filepath.Join(t.TempDir(), "wiki")
	for name, body := range map[string]string{
		"gno.land/r/wiki/wiki.gno": "package wiki\n",
		"charter.md":               "A wiki realm with its own economy.\n",
		".swarm/roadmap.json": `{"done":[{"id":"base"}],"goals":[
			{"id":"econ-tips","title":"Tip an article's author","depends_on":["base"],"requires":[{"objective":"Tip transfers WIKI.","verify":"a test"}],"check":"make gate"},
			{"id":"later","title":"Blocked goal","depends_on":["econ-tips"]}]}`,
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(repo, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitT(t, repo, "init", "-q", "-b", "main")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-q", "-m", "init")
	cfg := h.cfg
	cfg.Repo, cfg.Project, cfg.Scope, cfg.Subject = repo, "wikirealm", ".", "a Gno wiki realm"
	cfg.CharterFile = filepath.Join(repo, "charter.md")
	cfg.Gate = nil
	cfg.GateCmd = "test -f gno.land/r/wiki/tip.gno"
	if err := run(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	p := h.llm.proposer[0]
	for _, want := range []string{"A wiki realm with its own economy.", "[goal-econ-tips] roadmap goal: Tip an article's author. Tip transfers WIKI.", "gno.land/r/wiki/wiki.gno"} {
		if !strings.Contains(p, want) {
			t.Fatalf("proposer prompt lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "Blocked goal") {
		t.Fatalf("a goal with an unmet dependency is offered:\n%s", p)
	}
	if got := gitT(t, cfg.Worktree, "log", "-1", "--format=%s", "--name-only"); !strings.Contains(got, "selfloop: Add tips") || !strings.Contains(got, "gno.land/r/wiki/tip.gno") {
		t.Fatalf("the new file is not integrated: %s", got)
	}
	s, err := openStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ev := s.Evolution()
	m, ok := ev.Mission("m1-econ-tips")
	if !ok || m.Stage != "integrated" || m.CausedBy == nil || m.CausedBy.Node != "roadmap/econ-tips" {
		t.Fatalf("mission: %+v", m)
	}
	if !strings.Contains(ev.Timeline[len(ev.Timeline)-3].Reason, "test -f gno.land/r/wiki/tip.gno passed") {
		t.Fatalf("the gate is not the shell command: %+v", ev.Timeline)
	}
}
