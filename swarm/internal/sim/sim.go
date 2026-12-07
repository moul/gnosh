// Package sim is a process-backed deterministic Swarm driver. Each session
// is a detached copy of the current executable, so it survives swarmd.
package sim

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/demo"
	"github.com/gnosh-ai/gnosh/swarm/internal/driver"
	"github.com/gnosh-ai/gnosh/swarm/internal/runlog"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// Invoked reports whether args (os.Args) is a driver or worker invocation,
// so a binary that embeds the simulator can dispatch to Main.
func Invoked(args []string) bool {
	return (len(args) == 2 && (args[1] == "ensure" || args[1] == "inspect")) || ((len(args) == 5 || len(args) == 6) && args[1] == "work")
}

// Main runs the driver protocol (ensure|inspect) or a detached worker.
func Main() {
	if (len(os.Args) == 5 || len(os.Args) == 6) && os.Args[1] == "work" {
		attempt := 1
		if len(os.Args) == 6 {
			attempt, _ = strconv.Atoi(os.Args[5])
		}
		if err := work(os.Args[2], os.Args[3], os.Args[4], attempt); err != nil {
			driver.Fail(err)
		}
		return
	}
	driver.Main(call)
}

func read(path string) (swarm.Report, error) {
	var r swarm.Report
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &r)
	}
	return r, err
}

func call(verb string, j swarm.Job) (swarm.Report, error) {
	dir := filepath.Join(j.Control, j.Key)
	receipt := filepath.Join(dir, "receipt.json")
	r, err := read(receipt)
	if err == nil && r.Status != swarm.Succeeded && r.Status != swarm.Failed {
		return reap(dir, receipt, r)
	}
	if verb == "inspect" || !errors.Is(err, os.ErrNotExist) {
		return r, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return r, err
	}
	bin, err := os.Executable()
	if err != nil {
		return r, err
	}
	// The engine process owns the session and its output file. Its lifetime
	// is independent of this short driver invocation and of swarmd.
	cmd := exec.Command(bin, "work", dir, j.Key, j.Mission+"/"+j.Action, strconv.Itoa(max(1, j.Attempt)))
	cmd.Env = append(os.Environ(), "SWARM_SIM_PROMPT="+j.Prompt)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return r, err
	}
	if err := cmd.Process.Release(); err != nil {
		return r, err
	}
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
		r, err = read(receipt)
		if !errors.Is(err, os.ErrNotExist) {
			return r, err
		}
		time.Sleep(10 * time.Millisecond)
	}
	return r, errors.New("simulator has not acknowledged the session")
}

// reap settles a receipt that still says running. The worker holds
// worker.lock for as long as it lives, so a free lock means it died (killed,
// host restarted, or an error after the first receipt) without writing its
// final report. Without this the receipt says running forever and the todo
// keeps its lease with no process behind it.
func reap(dir, receipt string, r swarm.Report) (swarm.Report, error) {
	lock, err := os.OpenFile(filepath.Join(dir, "worker.lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return r, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return r, nil // the worker is alive
		}
		return r, err
	}
	// The worker may have finished between the first read and the lock.
	if r, err = read(receipt); err != nil || r.Status == swarm.Succeeded || r.Status == swarm.Failed {
		return r, err
	}
	r.Status = swarm.Failed
	r.Error = "simulator worker exited without a final report"
	return r, driver.Write(receipt, r)
}

func work(dir, key, label string, attempt int) error {
	lock, err := os.OpenFile(filepath.Join(dir, "worker.lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil
		}
		return err
	}
	receipt := filepath.Join(dir, "receipt.json")
	if _, err := os.Stat(receipt); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "pid"), []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		return err
	}
	r := swarm.Report{Key: key, ID: "sim-" + key, Status: swarm.Running, EngineVersion: demo.EngineVersion}
	mission, step, scripted := demo.Lookup(label)
	scripted = scripted && demo.Enabled()
	if scripted {
		r.ID = demo.SessionID(step.Role, key)
	}
	if err := driver.Write(receipt, r); err != nil {
		return err
	}
	if scripted {
		// The demo script plays this attempt: tool calls and output in
		// the report, failures swarmd retries under the todo's policy, a
		// lost worker whose lease expires, and a mem stack pushed and
		// popped as the todo progresses.
		final, err := demo.Play(dir, key, attempt, mission, step, demo.RealClock{Speed: demo.Speed()})
		if err != nil {
			return err
		}
		return driver.Write(receipt, final)
	}
	trace := runlog.Trace{Source: "simulator"}
	record := func(kind, text string) { trace.Add(runlog.Event{Kind: kind, At: time.Now().UTC(), Text: text}) }
	record("system", "Complete the assigned todo and report the outcome.")
	record("prompt", os.Getenv("SWARM_SIM_PROMPT"))
	trace.Add(runlog.Event{Kind: "assistant", Text: "Checking " + label + ".", At: time.Now().UTC(), Tokens: &runlog.Tokens{Input: 30, Output: 8}})
	record("memory", `{"stack":[],"frames":[]}`)
	if err := trace.Save(dir); err != nil {
		return err
	}
	finish := func() error {
		text := r.Text
		if r.Error != "" {
			text = r.Error
		}
		record("report", text)
		if err := trace.Save(dir); err != nil {
			return err
		}
		return driver.Write(receipt, r)
	}
	if os.Getenv("SWARM_SIM_MANUAL") == "1" {
		released := false
		for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); {
			if _, err := os.Stat(filepath.Join(dir, "release")); err == nil {
				released = true
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if !released {
			r.Status = swarm.Failed
			r.Error = "fixture gate timed out"
			return finish()
		}
	} else {
		time.Sleep(80 * time.Millisecond)
	}
	r.Status = swarm.Succeeded
	r.Text = "completed " + label
	if label == os.Getenv("SWARM_SIM_FAIL") {
		r.Status = swarm.Failed
		r.Text = ""
		r.Error = fmt.Sprintf("simulated failure of %s", label)
	}
	return finish()
}
