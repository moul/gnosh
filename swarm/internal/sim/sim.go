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
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// Invoked reports whether args (os.Args) is a driver or worker invocation,
// so a binary that embeds the simulator can dispatch to Main.
func Invoked(args []string) bool {
	return (len(args) == 2 && (args[1] == "ensure" || args[1] == "inspect")) || (len(args) == 5 && args[1] == "work")
}

// Main runs the driver protocol (ensure|inspect) or a detached worker.
func Main() {
	if len(os.Args) == 5 && os.Args[1] == "work" {
		if err := work(os.Args[2], os.Args[3], os.Args[4]); err != nil {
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
	cmd := exec.Command(bin, "work", dir, j.Key, j.Mission+"/"+j.Action)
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

func work(dir, key, label string) error {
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
	r := swarm.Report{Key: key, ID: "sim-" + key, Status: swarm.Running}
	// A plausible mem for the console: the session's thought on its frame
	// and the facts and rules of its mission, as a gnosh session keeps them.
	if notes, ok := demo.Notes(label, r.ID); ok && demo.Enabled() {
		if err := driver.Write(filepath.Join(dir, "mem.json"), notes); err != nil {
			return err
		}
	}
	if err := driver.Write(receipt, r); err != nil {
		return err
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
			return driver.Write(receipt, r)
		}
	} else if d, result, failure, ok := demo.Pace(label); ok && demo.Enabled() {
		time.Sleep(d)
		r.Status, r.Text, r.Error = swarm.Succeeded, result, failure
		if failure != "" {
			r.Status, r.Text = swarm.Failed, ""
		}
		return driver.Write(receipt, r)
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
	return driver.Write(receipt, r)
}
