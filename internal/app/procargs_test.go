package app

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestProcCommandLineOwnProcess(t *testing.T) {
	got, ok := procCommandLine(os.Getpid())
	if runtime.GOOS != "darwin" {
		if ok {
			t.Fatalf("procCommandLine answered on %s", runtime.GOOS)
		}
		return
	}
	if !ok || !strings.Contains(got, os.Args[0]) {
		t.Fatalf("own command line %q, ok %v, want it to name %q", got, ok, os.Args[0])
	}
}
