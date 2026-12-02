package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

type NativeMission struct {
	ID       string `json:"id"`
	Revision int    `json:"revision"`
	Status   string `json:"status"`
	Actions  []struct {
		ID     string `json:"id"`
		Kind   string `json:"kind"`
		Status string `json:"status"`
		Ended  int    `json:"end_revision,omitempty"`
		Proof  *struct {
			Text   string `json:"text"`
			SHA256 string `json:"sha256"`
		} `json:"proof,omitempty"`
	} `json:"actions"`
}

type NativeView struct {
	Backend string         `json:"backend"`
	Mission *NativeMission `json:"mission,omitempty"`
}

// Only the read of this synthetic mission is relayed to the guests. The extension
// is the sole writer to the real daemon's input action after lease arbitration.
type native struct {
	client *http.Client
}

func (n native) request(method, path string, data []byte, out any) error {
	req, err := http.NewRequest(method, "http://swarm"+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := n.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("swarmd %s %s: %s %s", method, path, resp.Status, body)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

const nativePath = "/v1/missions/" + missionID

func (n native) view() (NativeView, error) {
	if n.client == nil {
		return NativeView{Backend: "fixture"}, nil
	}
	var m NativeMission
	if err := n.request("GET", nativePath, nil, &m); err != nil {
		return NativeView{}, err
	}
	return NativeView{Backend: "swarmd", Mission: &m}, nil
}

func proofText(e Event) string {
	return fmt.Sprintf("result=%s worker=%s attempt=%d sum(1..%d)=%d", e.Proof.ID, e.Worker, e.Attempt, e.Proof.Through, e.Proof.Total)
}

func (n native) accept(e Event) error {
	if n.client == nil {
		return nil
	}
	data, err := json.Marshal(map[string]string{"text": proofText(e)})
	if err != nil {
		return err
	}
	var m NativeMission
	if err := n.request("PUT", nativePath+"/inputs/"+actionID, data, &m); err != nil {
		return err
	}
	if m.ID != missionID || m.Status != "succeeded" || len(m.Actions) != 1 || m.Actions[0].Proof == nil || m.Actions[0].Proof.Text != proofText(e) {
		return fmt.Errorf("swarmd did not commit the winning proof")
	}
	return nil
}

func startNative(ctx context.Context, binary, dir string) (native, func(), error) {
	if binary == "" {
		return native{}, func() {}, nil
	}
	state := filepath.Join(dir, "native-state")
	if err := os.Mkdir(state, 0700); err != nil {
		return native{}, nil, err
	}
	log, err := os.Create(filepath.Join(dir, "swarmd.log"))
	if err != nil {
		return native{}, nil, err
	}
	// The scenario submits an external input. A driver invocation would be an error.
	p := exec.CommandContext(ctx, binary, "-state", state, "-driver", "/bin/false", "-engine-id", "replay-external-input", "-workers", "1")
	p.Stdout, p.Stderr = log, log
	if err := p.Start(); err != nil {
		log.Close()
		return native{}, nil, err
	}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(state, "swarm.sock"))
	}}
	n := native{&http.Client{Transport: tr, Timeout: 3 * time.Second}}
	stop := func() { tr.CloseIdleConnections(); _ = p.Process.Signal(os.Interrupt); _ = p.Wait(); _ = log.Close() }
	deadline := time.Now().Add(8 * time.Second)
	for {
		var health struct {
			Status string `json:"status"`
		}
		if err := n.request("GET", "/v1/health", nil, &health); err == nil && health.Status == "ok" {
			break
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			stop()
			return native{}, nil, fmt.Errorf("swarmd failed to open its Unix socket; see swarmd.log")
		}
		time.Sleep(50 * time.Millisecond)
	}
	def, err := json.Marshal(map[string]any{"actions": []map[string]string{{"id": actionID, "kind": "input"}}})
	if err == nil {
		var m NativeMission
		err = n.request("PUT", nativePath, def, &m)
		if err == nil && (m.ID != missionID || m.Status != "pending" || m.Revision != 1) {
			err = fmt.Errorf("unexpected initial native mission")
		}
	}
	if err != nil {
		stop()
		return native{}, nil, err
	}
	return n, stop, nil
}

func (w *worker) nativeView(ctx context.Context, stage string) error {
	var v NativeView
	if err := w.call(ctx, "GET", missionPath+"native", nil, &v); err != nil {
		return err
	}
	blob, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err := fmt.Printf("VIEW %s\n", blob); err != nil {
		return err
	}
	if v.Backend == "swarmd" && (v.Mission == nil || v.Mission.ID != missionID || v.Mission.Status != stage) {
		return fmt.Errorf("unexpected %s native mission: %s", stage, blob)
	}
	return nil
}
