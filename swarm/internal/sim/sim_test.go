package sim

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/gnosh-ai/gnosh/swarm/internal/driver"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// A worker that died after its first receipt must not hold its todo forever:
// inspect reports the attempt failed once nobody holds worker.lock, and keeps
// reporting running while the worker is alive.
func TestInspectReapsDeadWorker(t *testing.T) {
	job := swarm.Job{Key: "k1", Mission: "release-check-22", Action: "compatibility", Control: t.TempDir()}
	dir := filepath.Join(job.Control, job.Key)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	receipt := filepath.Join(dir, "receipt.json")
	if err := driver.Write(receipt, swarm.Report{Key: job.Key, ID: "sim-k1", Status: swarm.Running}); err != nil {
		t.Fatal(err)
	}

	// Alive: another open file description holds the lock, as the worker does.
	held, err := os.OpenFile(filepath.Join(dir, "worker.lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	r, err := call("inspect", job)
	if err != nil || r.Status != swarm.Running {
		t.Fatalf("live worker: got %q, %v; want running", r.Status, err)
	}

	// Dead: the lock is free and the receipt still says running.
	held.Close()
	for _, verb := range []string{"inspect", "inspect", "ensure"} {
		r, err = call(verb, job)
		if err != nil || r.Status != swarm.Failed || r.Error == "" || r.Key != job.Key {
			t.Fatalf("%s after worker death: got %+v, %v; want failed", verb, r, err)
		}
	}
}
