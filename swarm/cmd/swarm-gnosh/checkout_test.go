package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckout(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	for _, step := range [][]string{
		{"init", "-q", "-b", "swarm", src},
		{"-C", src, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "base"},
	} {
		if _, err := git("", step...); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SWARM_GNOSH_CHECKOUT", "file://"+src)
	t.Setenv("SWARM_GNOSH_CHECKOUT_REF", "swarm")
	dir := filepath.Join(root, "projects", "m1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := checkout(dir, "m1"); err != nil {
		t.Fatal(err)
	}
	if err := checkout(dir, "m1"); err != nil { // idempotent
		t.Fatal(err)
	}
	if out, _ := git(dir, "remote"); out != "" {
		t.Fatalf("checkout keeps a remote: %q", out)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := commitWork(dir, "m1", "act"); err != nil {
		t.Fatal(err)
	}
	// A second commitWork on a second file adds a second commit.
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("y\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := commitWork(dir, "m1", "act2"); err != nil {
		t.Fatal(err)
	}
	if got := checkoutSummary(dir); !strings.Contains(got, "2 commit(s)") {
		t.Errorf("summary after a second commit %q lacks %q", got, "2 commit(s)")
	}
	if err := commitWork(dir, "m1", "act"); err != nil { // clean tree: no second commit
		t.Fatal(err)
	}
	got := checkoutSummary(dir)
	for _, want := range []string{"2 commit(s) on mission/m1", "swarm: m1/act", "a.txt"} {
		if !strings.Contains(got, want) {
			t.Errorf("summary %q lacks %q", got, want)
		}
	}
	if _, err := os.Stat(dir + ".checkout"); !os.IsNotExist(err) {
		t.Errorf("temporary clone left behind: %v", err)
	}

	// A directory with files and no checkout is refused, never overwritten.
	busy := filepath.Join(root, "projects", "m2")
	os.MkdirAll(busy, 0o700)
	os.WriteFile(filepath.Join(busy, "keep"), nil, 0o600)
	if err := checkout(busy, "m2"); err == nil {
		t.Error("checkout overwrote a non-empty directory")
	}

	t.Setenv("SWARM_GNOSH_CHECKOUT", "")
	empty := filepath.Join(root, "projects", "m3")
	os.MkdirAll(empty, 0o700)
	if err := checkout(empty, "m3"); err != nil || checkoutSummary(empty) != "" {
		t.Errorf("no checkout configured: err %v, summary %q", err, checkoutSummary(empty))
	}
}
