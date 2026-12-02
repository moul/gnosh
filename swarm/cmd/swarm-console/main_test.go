package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestIdentityListener(t *testing.T) {
	for _, tt := range []struct {
		addr, header string
		refuse       bool
	}{
		{"127.0.0.1:0", "X-Console-Identity", false},
		{"[::1]:0", "X-Console-Identity", false},
		{":0", "X-Console-Identity", true},
		{"0.0.0.0:0", "X-Console-Identity", true},
		{"[::]:0", "X-Console-Identity", true},
		{"192.0.2.1:0", "X-Console-Identity", true},
		{":0", "", false},
	} {
		t.Run(tt.addr+tt.header, func(t *testing.T) {
			ln, _, err := listenConsole(tt.addr, tt.header)
			if tt.addr == "[::1]:0" && (errors.Is(err, syscall.EAFNOSUPPORT) || errors.Is(err, syscall.EADDRNOTAVAIL)) {
				t.Skip("IPv6 loopback is unavailable")
			}
			if ln != nil {
				defer ln.Close()
			}
			if tt.refuse {
				if err == nil || !strings.Contains(err.Error(), "-identity-header requires a loopback -listen address") {
					t.Fatalf("unexpected listener result: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestOneBinaryDeploy builds swarm-console, runs it with only -listen and
// -data, submits a mission over the embedded swarmd socket and waits for the
// built-in simulator's proofs to appear in the console feed.
func TestOneBinaryDeploy(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the binary")
	}
	root, err := os.MkdirTemp("", "swc-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	bin := filepath.Join(root, "swarm-console")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	data := filepath.Join(root, "d")
	cmd := exec.Command(bin, "-listen", "127.0.0.1:0", "-data", data)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
	}()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("no URL: %v\n%s", err, stderr.String())
	}
	base := strings.TrimSpace(line)

	sock := filepath.Join(data, "swarm.sock")
	unix := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
	mission := `{"actions":[{"id":"brief","kind":"input"},{"id":"left","kind":"gnosh","depends_on":["brief"],"prompt":"Check the left branch."},{"id":"right","kind":"gnosh","depends_on":["brief"],"prompt":"Check the right branch."}]}`
	put := func(path, body string) {
		req, _ := http.NewRequest(http.MethodPut, "http://swarm"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := unix.Do(req)
		if err != nil {
			t.Fatalf("PUT %s: %v\n%s", path, err, stderr.String())
		}
		res.Body.Close()
		if res.StatusCode >= 300 {
			t.Fatalf("PUT %s: %s", path, res.Status)
		}
	}
	put("/v1/missions/branches", mission)
	put("/v1/missions/branches/inputs/brief", `{"text":"Reviewed fixture"}`)

	deadline := time.Now().Add(20 * time.Second)
	for {
		res, err := http.Get(base + "/console/v1/feed")
		if err != nil {
			t.Fatal(err)
		}
		var b struct {
			Source string `json:"source"`
			Events []struct {
				Kind, Frame, Detail string
			} `json:"events"`
		}
		err = json.NewDecoder(res.Body).Decode(&b)
		res.Body.Close()
		if err != nil || b.Source != "daemon" {
			t.Fatalf("feed: %v %+v", err, b)
		}
		results := map[string]string{}
		for _, e := range b.Events {
			if e.Kind == "result" {
				results[e.Frame] = e.Detail
			}
		}
		if results["left"] == "completed branches/left" && results["right"] == "completed branches/right" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing proofs in feed: %v\n%s", results, stderr.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
}
