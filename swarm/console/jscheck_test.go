package console

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// Every JS asset parses (node --check); skipped where node is absent.
func TestScriptsParse(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	files, err := filepath.Glob(filepath.Join("assets", "*.js"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no assets: %v", err)
	}
	listed := map[string]bool{}
	for _, name := range scriptFiles {
		listed[name] = true
	}
	for _, f := range files {
		if out, err := exec.Command(node, "--check", f).CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", f, err, out)
		}
		if !listed[filepath.Base(f)] {
			t.Errorf("%s is not in scriptFiles", f)
		}
	}
	t.Logf("node --check: %d files ok", len(files))
}
