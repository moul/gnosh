package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/sdk"
	"github.com/gnosh-ai/gnosh/swarm/sdk/internal/sim"
)

type daemon struct {
	t                             *testing.T
	binary, driver, state, socket string
	command                       *exec.Cmd
	logs                          bytes.Buffer
}

func localDaemon(t *testing.T) *daemon {
	t.Helper()
	bin := os.Getenv("SWARMD_BIN")
	if bin == "" {
		return nil
	}
	bin, err := filepath.Abs(bin)
	if err != nil {
		t.Fatal(err)
	}
	driver, err := filepath.Abs(os.Getenv("SWARM_DRIVER"))
	if err != nil || os.Getenv("SWARM_DRIVER") == "" {
		t.Fatal("set SWARM_DRIVER to the swarmsim binary")
	}
	state := filepath.Join(t.TempDir(), "state")
	d := &daemon{t: t, binary: bin, driver: driver, state: state, socket: filepath.Join(state, "swarm.sock")}
	t.Cleanup(d.stop)
	d.start()
	definition := map[string]any{"actions": []map[string]string{{"id": "fixture", "kind": "input"}}, "goals": []sdk.GoalSpec{sim.ReferenceGoal(objectiveID)}}
	data, err := json.Marshal(definition)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, "http://swarm.local/v1/missions/"+missionID, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := d.http().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		message, _ := io.ReadAll(res.Body)
		t.Fatalf("create mission: %s %s", res.Status, message)
	}
	return d
}
func (d *daemon) http() *http.Client {
	transport := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", d.socket)
	}}
	return &http.Client{Transport: transport, Timeout: time.Second}
}
func (d *daemon) start() {
	d.t.Helper()
	d.command = exec.Command(d.binary, "-state", d.state, "-driver", d.driver, "-engine-id", "sdk-test")
	d.command.Stdout = &d.logs
	d.command.Stderr = &d.logs
	if err := d.command.Start(); err != nil {
		d.command = nil
		d.t.Fatal(err)
	}
	c := d.http()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		res, err := c.Get("http://swarm.local/v1/health")
		if err == nil {
			res.Body.Close()
			if res.StatusCode == 200 {
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	d.stop()
	d.t.Fatalf("daemon readiness: %s", d.logs.String())
}
func (d *daemon) stop() {
	if d.command == nil {
		return
	}
	_ = d.command.Process.Signal(os.Interrupt)
	done := make(chan error, 1)
	go func() { done <- d.command.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			d.t.Errorf("stop swarmd: %v %s", err, d.logs.String())
		}
	case <-time.After(7 * time.Second):
		_ = d.command.Process.Kill()
		<-done
		d.t.Errorf("daemon shutdown timed out")
	}
	d.command = nil
}
func (d *daemon) client(actor string) *sdk.Client {
	d.t.Helper()
	c, err := sdk.NewUnixClient(d.socket, missionID, actor)
	if err != nil {
		d.t.Fatal(err)
	}
	return c
}

func TestUnixRedeliveryAfterRestart(t *testing.T) {
	d := localDaemon(t)
	if d == nil {
		t.Skip("set SWARMD_BIN and SWARM_DRIVER")
	}
	c := d.client("observer")
	a := propose(t, c)
	input := sdk.RecordObservationInput{WriteOptions: sdk.WriteOptions{RequestID: "sample", IfRevision: &a.Revision}, ActionID: a.ID, Result: measurement(49)}
	first, err := c.RecordObservation(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	d.stop()
	d.start()
	c = d.client("observer")
	again, err := c.RecordObservation(t.Context(), input)
	if err != nil || !reflect.DeepEqual(first, again) {
		t.Fatalf("original %+v, replay %+v, error %v", first, again, err)
	}
	goal := read(t, c)
	if len(goal.Observations) != 1 || goal.Revision != first.Revision {
		t.Fatalf("state after restart: %+v", goal)
	}
	t.Logf("persistent socket replay returned %s at revision %d with one observation", again.ID, again.Revision)
}
