// Command swarm-selfloop runs the swarm's self-improvement loop: each round
// a proposer reads the project's charter, prompts and signals and proposes
// missions; each mission becomes one search and replace edit in an
// integration worktree, passes a gate (go vet and go test), a review, and is
// committed on branch integration or reverted. Every step is a loop.* event
// in the project journal, which the console's Evolution view shows.
//
// With -data it opens the project store directly and takes its lock, so the
// daemon serving that store must be stopped, or the loop must run on a copy.
// With -hub it reads and writes through a running hub's API instead, and
// takes no lock: the console shows each event as it lands.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

const (
	defaultTitle   = "Dogfood: the swarm improves itself"
	defaultSubject = "the swarm module of gnosh, written in Go, with a web console under swarm/console/assets"
	defaultCharter = "Improve the swarm console and the reliability of the swarm: make what the console shows true, clear and actionable, and make failures visible and recoverable. Prefer small, safe, testable edits."
)

// config is one invocation of the loop.
type config struct {
	Data, Repo, Worktree string
	Project, Engine      string
	// Hub is unix:<daemon socket> or the console's http(s) URL; it
	// replaces Data.
	Hub, HubTokenFile, HubHeader string
	Title                        string // project title when it is created
	LLM, Model, Key      string
	Chromium, Prompt     string
	Rounds, PerRound     int
	Every                time.Duration // pause between rounds
	BudgetDay            int           // tokens per UTC day, 0 for none
	StopAfter            int           // consecutive empty rounds before exiting
	// Now is the clock of the budget; nil is time.Now.
	Now func() time.Time
	// GateCmd is a shell command run at the worktree root; empty runs go
	// vet and go test in the scope.
	GateCmd     string
	CharterFile string // posted as the charter when the project has none
	Scope       string // the directory the loop may edit; "." is the whole repo
	Subject     string // what the repository is, for the models
	// Gate runs the checks with the worktree root as dir; nil is built
	// from GateCmd.
	Gate func(ctx context.Context, dir string) (bool, string)
	Log  io.Writer
}

// gateLabel names the gate for the models.
func (c config) gateLabel() string {
	if c.GateCmd != "" {
		return c.GateCmd
	}
	return "go vet and go test"
}

func main() {
	var cfg config
	flag.StringVar(&cfg.Data, "data", "", "swarm state directory holding the project store (this or -hub)")
	flag.StringVar(&cfg.Hub, "hub", os.Getenv("SWARM_HUB"), "running hub: unix:<daemon socket>, or the console's http(s) URL (defaults to SWARM_HUB)")
	flag.StringVar(&cfg.HubTokenFile, "hub-token-file", "", "with an http(s) -hub: file holding a bearer token for the authenticating proxy")
	flag.StringVar(&cfg.HubHeader, "hub-header", "", "with an http(s) -hub: one \"Name: value\" header, e.g. the trusted identity header of a loopback console")
	flag.StringVar(&cfg.Title, "title", defaultTitle, "project title, used when the project is created")
	flag.StringVar(&cfg.Project, "project", "dogfood", "project id, created if absent")
	flag.StringVar(&cfg.Engine, "engine-id", "", "engine id of the store (default: the one it was created with, else sim-v1)")
	flag.StringVar(&cfg.Repo, "repo", "", "the gnosh repository to improve (required)")
	flag.StringVar(&cfg.Worktree, "worktree", "", "integration worktree, created on branch integration from the repo HEAD if absent (required)")
	flag.StringVar(&cfg.LLM, "llm", os.Getenv("SWARM_LLM_BASE"), "OpenAI-compatible base URL, e.g. https://host/v1 (defaults to SWARM_LLM_BASE)")
	flag.StringVar(&cfg.Model, "model", "qwen3.8-flash-next", "model id")
	flag.IntVar(&cfg.Rounds, "rounds", 1, "rounds to run; 0 runs until stopped (needs -every)")
	flag.DurationVar(&cfg.Every, "every", 0, "pause between two rounds, e.g. 30m (0: back to back)")
	flag.IntVar(&cfg.BudgetDay, "budget-day", 0, "most tokens the loop spends per UTC day, read from the journal; past it the loop waits for the next day (0: no budget)")
	flag.IntVar(&cfg.StopAfter, "stop-after", 0, "exit after this many consecutive rounds that integrate nothing (0: never)")
	flag.IntVar(&cfg.PerRound, "per-round", 2, "most missions proposed per round")
	flag.StringVar(&cfg.Chromium, "chromium", "", "headless chromium for before and after screenshots (empty disables them)")
	flag.StringVar(&cfg.Prompt, "prompt", "", "if set, recorded as an owner prompt before round 1")
	flag.StringVar(&cfg.GateCmd, "gate", "", "gate command run by sh at the worktree root, e.g. \"make gate\" (default: go vet and go test in the scope)")
	flag.StringVar(&cfg.CharterFile, "charter", "", "file posted as the charter when the project has none (default: the built-in dogfood charter)")
	flag.StringVar(&cfg.Scope, "scope", "swarm", "directory of the repo the loop may edit; \".\" is the whole repo")
	flag.StringVar(&cfg.Subject, "subject", defaultSubject, "what the repository is, told to the proposer, editor and reviewer")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "swarm-selfloop: unexpected argument %q\n", flag.Arg(0))
		os.Exit(2)
	}
	cfg.Key = os.Getenv("SWARM_LLM_KEY")
	cfg.Log = os.Stderr
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, cfg); err != nil {
		fmt.Fprintln(os.Stderr, "swarm-selfloop:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg config) error {
	switch {
	case (cfg.Data == "") == (cfg.Hub == ""):
		return errors.New("exactly one of -data and -hub is required")
	case cfg.Repo == "" || cfg.Worktree == "":
		return errors.New("-repo and -worktree are required")
	case cfg.LLM == "":
		return errors.New("-llm (or SWARM_LLM_BASE) is required")
	case !swarm.ValidProject(cfg.Project):
		return fmt.Errorf("invalid project id %q", cfg.Project)
	case cfg.Rounds < 0 || cfg.PerRound < 1:
		return errors.New("-rounds cannot be negative and -per-round must be at least 1")
	case cfg.Rounds == 0 && cfg.Every <= 0:
		return errors.New("-rounds 0 (no limit) needs -every")
	case cfg.Every < 0 || cfg.BudgetDay < 0 || cfg.StopAfter < 0:
		return errors.New("-every, -budget-day and -stop-after cannot be negative")
	}
	if cfg.Log == nil {
		cfg.Log = io.Discard
	}
	if cfg.Scope == "" {
		cfg.Scope = "swarm"
	}
	if cfg.Subject == "" {
		cfg.Subject = defaultSubject
	}
	if cfg.Gate == nil {
		cfg.Gate = shellGate(cfg.GateCmd, cfg.Scope)
	}
	if cfg.Title == "" {
		cfg.Title = defaultTitle
	}
	charter := defaultCharter
	if cfg.CharterFile != "" {
		b, err := os.ReadFile(cfg.CharterFile)
		if err != nil {
			return fmt.Errorf("-charter: %w", err)
		}
		if charter = strings.TrimSpace(string(b)); charter == "" {
			return errors.New("-charter file is empty")
		}
	}
	be, err := openBackend(ctx, cfg)
	if err != nil {
		return err
	}
	defer be.Close()
	wt, err := ensureWorktree(ctx, cfg.Repo, cfg.Worktree, cfg.Scope)
	if err != nil {
		return err
	}
	l := &loop{cfg: cfg, ctx: ctx, be: be, wt: wt, llm: &client{base: cfg.LLM, model: cfg.Model, key: cfg.Key, http: &http.Client{Timeout: 15 * time.Minute}}}
	ev, err := be.Evolution(ctx)
	if err != nil {
		return err
	}
	if ev.Directives.Charter == nil {
		if err := be.AddDirective(ctx, "charter", charter); err != nil {
			return err
		}
	}
	if strings.TrimSpace(cfg.Prompt) != "" {
		if err := be.AddDirective(ctx, "prompt", cfg.Prompt); err != nil {
			return err
		}
	}
	if err := l.rounds(ctx); err != nil {
		return err
	}
	if ev, err = be.Evolution(context.WithoutCancel(ctx)); err != nil {
		return err
	}
	c := ev.Counters
	l.logf("done: %d rounds, %d proposed, %d accepted, %d rejected, %d tokens", c.Rounds, c.Proposed, c.Accepted, c.Rejected, c.Tokens)
	return nil
}

// openStore opens the project's store, creating the project if absent.
func openStore(cfg config) (*swarm.Store, error) {
	root, err := filepath.Abs(cfg.Data)
	if err != nil {
		return nil, err
	}
	if _, err := swarm.MigrateLegacy(root); err != nil {
		return nil, err
	}
	if _, err := swarm.EnsureProject(root, cfg.Project, defaultTitle); err != nil {
		return nil, err
	}
	dir := swarm.ProjectDir(root, cfg.Project)
	engine := cfg.Engine
	if engine == "" {
		engine = "sim-v1"
		var s struct {
			Engine string `json:"engine"`
		}
		if b, err := os.ReadFile(filepath.Join(dir, "settings.json")); err == nil && json.Unmarshal(b, &s) == nil && s.Engine != "" {
			engine = s.Engine
		}
	}
	return swarm.Open(dir, engine)
}

// git runs git in dir and returns its trimmed output.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=swarm-selfloop", "GIT_AUTHOR_EMAIL=selfloop@localhost",
		"GIT_COMMITTER_NAME=swarm-selfloop", "GIT_COMMITTER_EMAIL=selfloop@localhost")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, clip(strings.TrimSpace(string(out)), 2000))
	}
	return strings.TrimSpace(string(out)), nil
}

// ensureWorktree returns the absolute path of the integration worktree,
// adding it from the repo HEAD if absent. It must be on branch integration
// and clean.
func ensureWorktree(ctx context.Context, repo, path, scope string) (string, error) {
	repo, err := filepath.Abs(repo)
	if err != nil {
		return "", err
	}
	if path, err = filepath.Abs(path); err != nil {
		return "", err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if _, err := git(ctx, repo, "worktree", "add", "-B", "integration", path, "HEAD"); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	branch, err := git(ctx, path, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	if branch != "integration" {
		return "", fmt.Errorf("worktree %s is on branch %q, not integration", path, branch)
	}
	status, err := git(ctx, path, "status", "--porcelain")
	if err != nil {
		return "", err
	}
	if status != "" {
		return "", fmt.Errorf("worktree %s has uncommitted changes", path)
	}
	if _, err := os.Stat(filepath.Join(path, scope)); err != nil {
		return "", fmt.Errorf("worktree %s has no %s directory: %w", path, scope, err)
	}
	return path, nil
}

// shellGate runs command with sh at the worktree root, or go vet and go
// test in the scope when command is empty.
func shellGate(command, scope string) func(context.Context, string) (bool, string) {
	if command == "" {
		return func(ctx context.Context, root string) (bool, string) {
			return goGate(ctx, filepath.Join(root, scope))
		}
	}
	return func(ctx context.Context, root string) (bool, string) {
		cmd := exec.CommandContext(ctx, "sh", "-c", command)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			return false, command + " failed: " + tail(string(out), 3000)
		}
		return true, command + " passed"
	}
}

// goGate runs go vet and go test in dir, on that module alone: a go.work
// in a parent of the worktree must not decide what is built.
func goGate(ctx context.Context, dir string) (bool, string) {
	for _, args := range [][]string{{"vet", "./..."}, {"test", "-count=1", "./..."}} {
		cmd := exec.CommandContext(ctx, "go", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return false, "go " + args[0] + " failed: " + tail(string(out), 3000)
		}
	}
	return true, "go vet and go test passed"
}
