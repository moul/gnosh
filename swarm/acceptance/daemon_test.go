package acceptance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

var bins string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "swarm-bins-")
	if err != nil {
		panic(err)
	}
	bins = dir
	args := []string{"build"}
	if os.Getenv("SWARM_TEST_RACE") == "1" {
		args = append(args, "-race")
	}
	args = append(args, "-o", dir+"/", "./cmd/...")
	cmd := exec.Command("go", args...)
	cmd.Dir = ".."
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type lab struct {
	t                   *testing.T
	root, state, driver string
	env                 []string
	workers             int
	proc                *exec.Cmd
	client              *http.Client
}

func newLab(t *testing.T, driver string, workers int) *lab {
	t.Helper()
	root, err := os.MkdirTemp("", "swm-")
	must(t, err)
	t.Cleanup(func() { os.RemoveAll(root) })
	l := &lab{t: t, root: root, state: filepath.Join(root, "state"), driver: filepath.Join(bins, driver), workers: workers}
	l.env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + filepath.Join(root, "home"), "TMPDIR=" + filepath.Join(root, "tmp"), "LANG=C.UTF-8", "GORACE=atexit_sleep_ms=0"}
	must(t, os.MkdirAll(filepath.Join(root, "tmp"), 0700))
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", filepath.Join(l.state, "swarm.sock"))
	}}
	l.client = &http.Client{Transport: tr, Timeout: 3 * time.Second}
	t.Cleanup(func() { l.stop(false); tr.CloseIdleConnections() })
	return l
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wait(t *testing.T, label string, check func() (bool, string)) {
	t.Helper()
	last := ""
	for deadline := time.Now().Add(45 * time.Second); time.Now().Before(deadline); {
		ok, detail := check()
		if ok {
			return
		}
		last = detail
		time.Sleep(35 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s: %s", label, last)
}

// store is the default project's store, where the unscoped API writes.
func (l *lab) store() string { return swarm.ProjectDir(l.state, swarm.DefaultProject) }

func (l *lab) start() {
	l.t.Helper()
	cmd := exec.Command(filepath.Join(bins, "swarmd"), "-state", l.state, "-driver", l.driver, "-engine-id", filepath.Base(l.driver), "-workers", fmt.Sprint(l.workers), "-poll", "40ms")
	cmd.Env = l.env
	cmd.Stderr = os.Stderr
	must(l.t, cmd.Start())
	l.proc = cmd
	wait(l.t, "daemon socket", func() (bool, string) {
		status, b, err := l.request("GET", "/v1/health", nil)
		return err == nil && status == 200, fmt.Sprint(err, string(b))
	})
}

func (l *lab) stop(kill bool) {
	l.t.Helper()
	if l.proc == nil {
		return
	}
	p := l.proc
	l.proc = nil
	if kill {
		must(l.t, p.Process.Kill())
		err := p.Wait()
		var e *exec.ExitError
		if !errors.As(err, &e) || e.ProcessState.String() != "signal: killed" {
			l.t.Fatalf("expected a killed daemon, got %v", err)
		}
	} else {
		_ = p.Process.Signal(os.Interrupt)
		if err := p.Wait(); err != nil {
			l.t.Errorf("daemon shutdown: %v", err)
		}
	}
	l.client.CloseIdleConnections()
}

func (l *lab) request(method, path string, value any) (int, []byte, error) {
	var body io.Reader
	if value != nil {
		data, err := json.Marshal(value)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(data)
	}
	r, err := http.NewRequest(method, "http://swarm"+path, body)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	resp, err := l.client.Do(r)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, b, err
}

func (l *lab) mission(method, path string, body any, code int) swarm.Mission {
	l.t.Helper()
	status, b, err := l.request(method, path, body)
	must(l.t, err)
	if status != code {
		l.t.Fatalf("%s %s: %d: %s", method, path, status, b)
	}
	var m swarm.Mission
	must(l.t, json.Unmarshal(b, &m))
	return m
}

func (l *lab) until(id, label string, f func(swarm.Mission) bool) swarm.Mission {
	l.t.Helper()
	var m swarm.Mission
	wait(l.t, label, func() (bool, string) {
		m = l.mission("GET", "/v1/missions/"+id, nil, 200)
		var statuses []string
		for _, a := range m.Actions {
			statuses = append(statuses, a.ID+"="+a.Status+" "+a.Error)
		}
		return f(m), strings.Join(statuses, ", ")
	})
	return m
}

func (l *lab) command(dir, bin string, args ...string) *exec.Cmd {
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = l.env
	return cmd
}

func (l *lab) inspect(m string, a swarm.Action) (swarm.Report, error) {
	j := swarm.Job{Key: a.RunKey, Mission: m, Action: a.ID, Project: filepath.Join(l.store(), "projects", m), Control: filepath.Join(l.store(), "control", m), Prompt: a.Prompt, SessionID: a.SessionID}
	input, _ := json.Marshal(j)
	cmd := l.command(l.root, l.driver, "inspect")
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		var e *exec.ExitError
		if errors.As(err, &e) {
			return swarm.Report{}, fmt.Errorf("%w: %s", err, e.Stderr)
		}
		return swarm.Report{}, err
	}
	var r swarm.Report
	err = json.Unmarshal(out, &r)
	return r, err
}
