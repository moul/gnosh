package console

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"os"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// Both the project and daemon-wide endpoints return the effective mode and
// their own human queue. Legacy daemons can report a state or pause bit.
type controlStatus struct {
	State          string                       `json:"state"`
	Mode           string                       `json:"mode,omitempty"`
	Reason         string                       `json:"reason,omitempty"`
	Paused         *bool                        `json:"paused,omitempty"`
	Controls       map[string]autopilot.Control `json:"controls,omitempty"`
	Waiting        []swarm.HumanItem            `json:"waiting_on_human"`
	ControlEnabled bool                         `json:"control_enabled"`
}

func controlRoutes(mux *http.ServeMux, base string, client *http.Client, get getter) {
	enabled := client != nil && os.Getenv("SWARM_CONSOLE_CONTROL_STUB") == "1"
	mux.HandleFunc("GET "+base+"/autopilot/status", func(w http.ResponseWriter, r *http.Request) {
		status := controlStatus{State: "demo"}
		if client != nil {
			body, code, err := get(r.Context(), scope(r, "/v1/autopilot/status"), nil)
			status.State = "unknown"
			if err != nil || code != 404 && (code != 200 || json.Unmarshal(body, &status) != nil) {
				http.Error(w, "scheduler status unavailable", 503)
				return
			}
			if status.Mode != "" {
				status.State = status.Mode
			} else if status.Paused != nil {
				status.State = "running"
				if *status.Paused {
					status.State = "paused"
				}
			}
			status.ControlEnabled = enabled && status.Mode != ""
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(status)
	})
	if !enabled {
		return
	}
	mux.HandleFunc("POST "+base+"/autopilot/control", func(w http.ResponseWriter, r *http.Request) {
		media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if media != "application/json" {
			http.Error(w, "expected application/json", 415)
			return
		}
		var intent struct {
			Action string `json:"action"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		dec.DisallowUnknownFields()
		if dec.Decode(&intent) != nil || dec.Decode(new(any)) != io.EOF || (intent.Action != "pause" && intent.Action != "resume") {
			http.Error(w, "expected a pause or resume action", 400)
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), "POST", "http://swarm"+scope(r, "/v1/autopilot/"+intent.Action), nil)
		if err != nil {
			http.Error(w, "invalid control scope", 400)
			return
		}
		resp, err := client.Do(req)
		if err != nil {
			http.Error(w, "scheduler unavailable", 503)
			return
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, io.LimitReader(resp.Body, 32<<20))
	})
}
