package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/chain/rules"
)

// The reference daemon serves the same transition source as the chain.
// One process owns the snapshot. It acknowledges a mutation after fsync.
type daemon struct {
	mu      sync.Mutex
	file    string
	workers map[string]string
}

func (d *daemon) transition(owner string, req request) (reply, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now().UnixMilli()
	result := reply{Height: now}
	if !rules.Fingerprint(req.ID) {
		result.Status = "invalid"
		return result, nil
	}
	actions := map[string]*rules.Action{}
	data, err := os.ReadFile(d.file)
	if err == nil {
		err = json.Unmarshal(data, &actions)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return result, err
	}
	a := actions[req.ID]
	if a == nil {
		a = &rules.Action{}
		actions[req.ID] = a
	}
	before := a.View()
	switch req.Op {
	case "view":
		result.Status = before
	case "reserve":
		result.Status = a.Reserve(owner, now, (leaseBlocks * blockTarget).Milliseconds())
	case "submit":
		result.Status = a.Submit(owner, req.Epoch, req.Digest, now)
	default:
		return result, fmt.Errorf("unknown operation %q", req.Op)
	}
	if a.View() != before {
		raw, err := json.Marshal(actions)
		if err != nil {
			return result, err
		}
		if err = durableWrite(d.file, raw); err != nil {
			return result, err
		}
	}
	return result, nil
}

func durableWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".snapshot-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}

func startDaemon(file string, workers map[string]string) *httptest.Server {
	d := &daemon{file: file, workers: workers}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/action" {
			http.NotFound(w, r)
			return
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		owner := d.workers[token]
		if !ok || owner == "" {
			http.Error(w, "unknown worker", http.StatusUnauthorized)
			return
		}
		var req request
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		result, err := d.transition(owner, req)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(result)
	}))
}

func daemonRequest(ctx context.Context, cfg workerConfig, req request) (reply, error) {
	var out reply
	data, err := json.Marshal(req)
	if err != nil {
		return out, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.Endpoint+"/v1/action", bytes.NewReader(data))
	if err != nil {
		return out, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+cfg.Token)
	res, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return out, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return out, fmt.Errorf("daemon returned %s", res.Status)
	}
	err = json.NewDecoder(res.Body).Decode(&out)
	return out, err
}
