package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// baseRef marks the commit a mission's checkout started from, so the
// terminal report can show exactly what the session committed on top of it.
const baseRef = "refs/swarm/base"

// checkout gives a mission a writable clone of SWARM_GNOSH_CHECKOUT, at
// SWARM_GNOSH_CHECKOUT_REF when set, before its first session. The clone has
// no remote at all: work stays as local commits on branch mission/<mission>
// until somebody outside the session collects them. The driver, not the
// session, commits what the session changed (commitWork). Without the variable the
// mission directory stays empty, as before.
func checkout(dir, mission string) error {
	src := os.Getenv("SWARM_GNOSH_CHECKOUT")
	if src == "" {
		return nil
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		return nil
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		return fmt.Errorf("mission directory %s has files but no checkout", dir)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Clone beside the directory and move it in whole, so a crash never
	// leaves a half clone that a retry would mistake for a finished one.
	tmp := dir + ".checkout"
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	args := []string{"clone", "-q", "--no-tags", "--depth=50"}
	if ref := os.Getenv("SWARM_GNOSH_CHECKOUT_REF"); ref != "" {
		args = append(args, "--branch", ref, "--single-branch")
	}
	if _, err := git("", append(args, src, tmp)...); err != nil {
		return err
	}
	name := envOr("SWARM_GNOSH_GIT_NAME", "Gnosh Swarm")
	email := envOr("SWARM_GNOSH_GIT_EMAIL", "swarm@invalid")
	for _, step := range [][]string{
		{"remote", "remove", "origin"},
		{"update-ref", baseRef, "HEAD"},
		{"checkout", "-q", "-b", "mission/" + mission},
		{"config", "user.name", name},
		{"config", "user.email", email},
		{"config", "commit.gpgsign", "false"},
	} {
		if _, err := git(tmp, step...); err != nil {
			return err
		}
	}
	if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(tmp, dir)
}

// commitWork records what a finished session left in its checkout as one
// commit with a fixed message. The session itself is given no git command:
// git's own flags (commit -F, add --pathspec-from-file) and environment can
// read or run things outside the mission, so committing is the driver's job.
// No-op without a checkout or without changes.
func commitWork(dir, mission, action string) error {
	if _, err := git(dir, "rev-parse", "--verify", "-q", baseRef); err != nil {
		return nil
	}
	if dirty, err := git(dir, "status", "--porcelain"); err != nil || dirty == "" {
		return err
	}
	if _, err := git(dir, "add", "-A", "--", "."); err != nil {
		return err
	}
	_, err := git(dir, "-c", "core.hooksPath=/dev/null", "commit", "-q", "--no-verify",
		"-m", fmt.Sprintf("swarm: %s/%s", mission, action))
	return err
}

// checkoutSummary is what a finished session left in its checkout: the
// commits on top of the base, the diff stat, and any uncommitted change.
// Empty when the mission has no checkout.
func checkoutSummary(dir string) string {
	if _, err := git(dir, "rev-parse", "--verify", "-q", baseRef); err != nil {
		return ""
	}
	var b strings.Builder
	branch, _ := git(dir, "branch", "--show-current")
	log, _ := git(dir, "log", "--oneline", "--no-decorate", baseRef+"..HEAD")
	// The log is only for display: a subject may hold a line break, so the
	// count comes from rev-list, and is 0 whenever it cannot be read.
	count, _ := git(dir, "rev-list", "--count", baseRef+"..HEAD")
	n, _ := strconv.Atoi(count)
	head, _ := git(dir, "rev-parse", "--short", "HEAD")
	fmt.Fprintf(&b, "Checkout: %d commit(s) on %s, head %s.\n", n, branch, head)
	if log != "" {
		b.WriteString(log + "\n")
	}
	if stat, _ := git(dir, "diff", "--stat", baseRef, "HEAD"); stat != "" {
		b.WriteString(stat + "\n")
	}
	if dirty, _ := git(dir, "status", "--porcelain"); dirty != "" {
		fmt.Fprintf(&b, "Uncommitted:\n%s\n", dirty)
	}
	return strings.TrimRight(b.String(), "\n")
}

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = []string{"GIT_TERMINAL_PROMPT=0"}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	out, err := cmd.CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil {
		return s, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, s)
	}
	return s, nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
