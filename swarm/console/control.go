package console

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// Both the project and daemon-wide endpoints return the effective mode and
// their own human queue. Legacy daemons can report a state or pause bit.
type controlStatus struct {
	Limits         *autopilot.Limits            `json:"limits,omitempty"`
	Today          *autopilot.Usage             `json:"usage_today,omitempty"`
	State          string                       `json:"state"`
	Mode           string                       `json:"mode,omitempty"`
	Reason         string                       `json:"reason,omitempty"`
	Paused         *bool                        `json:"paused,omitempty"`
	Controls       map[string]autopilot.Control `json:"controls,omitempty"`
	Waiting        []swarm.HumanItem            `json:"waiting_on_human"`
	ControlEnabled bool                         `json:"control_enabled"`
	Role           string                       `json:"role,omitempty"`
}

func controlRoutes(mux *http.ServeMux, base string, client *http.Client, get getter, access accessPolicy) {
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
		}
		role := access.resolve(r).Role
		status.ControlEnabled = client != nil && role == "admin" && status.Mode != ""
		status.Role = ""
		if role == "viewer" || access.header != "" {
			status.Role = role
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(status)
	})
	if access.header == "" && !access.legacyControl {
		return
	}
	post := func(route string, handler http.HandlerFunc) {
		mux.HandleFunc("POST "+base+route, func(w http.ResponseWriter, r *http.Request) {
			if access.resolve(r).Role != "admin" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"error":"read-only"}`)
				return
			}
			if client == nil {
				http.Error(w, "control requires a daemon", http.StatusServiceUnavailable)
				return
			}
			if project := r.PathValue("project"); project != "" && !swarm.ValidProject(project) {
				http.Error(w, "invalid project", http.StatusBadRequest)
				return
			}
			media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if media != "application/json" {
				http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
				return
			}
			handler(w, r)
		})
	}
	actions := []string{"pause", "resume"}
	if access.header != "" {
		actions = append(actions, "step")
	}
	post("/autopilot/control", func(w http.ResponseWriter, r *http.Request) {
		var intent struct {
			Action string `json:"action"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		dec.DisallowUnknownFields()
		if dec.Decode(&intent) != nil || dec.Decode(new(any)) != io.EOF || !slices.Contains(actions, intent.Action) {
			http.Error(w, "expected a "+strings.Join(actions, " or ")+" action", 400)
			return
		}
		forwardControl(w, r, client, "/v1/autopilot/"+intent.Action, nil)
	})
	if access.header == "" {
		return
	}
	post("/runs/{key}/retry", func(w http.ResponseWriter, r *http.Request) {
		key := r.PathValue("key")
		if !swarm.ValidProject(key) {
			http.Error(w, "invalid run", 400)
			return
		}
		forwardControl(w, r, client, "/v1/runs/"+url.PathEscape(key)+"/retry", nil)
	})
	// The author of a directive is the proxy identity, never the body.
	post("/directives", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
			http.Error(w, "expected {kind, text}", 400)
			return
		}
		body, _ := json.Marshal(map[string]string{"kind": in.Kind, "text": in.Text, "author": access.resolve(r).Identity})
		forwardControl(w, r, client, "/v1/directives", bytes.NewReader(body))
	})
	for _, route := range []string{"/evolution/events", "/evolution/promote"} {
		post(route, func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
			if err != nil {
				http.Error(w, "could not read the event", http.StatusBadRequest)
				return
			}
			forwardControl(w, r, client, "/v1"+route, bytes.NewReader(body))
		})
	}
	for _, decision := range []string{"gate/approve", "gate/reject", "human/done"} {
		post("/"+decision+"/{mission}/{action...}", func(w http.ResponseWriter, r *http.Request) {
			mission, action := r.PathValue("mission"), r.PathValue("action")
			if !swarm.ValidProject(mission) || !fs.ValidPath(action) || action == "." {
				http.Error(w, "invalid mission or action", http.StatusBadRequest)
				return
			}
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
			if err != nil {
				http.Error(w, "could not read decision", http.StatusBadRequest)
				return
			}
			node := url.URL{Path: mission + "/" + action}
			forwardControl(w, r, client, "/v1/"+decision+"/"+node.EscapedPath(), bytes.NewReader(body))
		})
	}
}

func forwardControl(w http.ResponseWriter, r *http.Request, client *http.Client, path string, body io.Reader) {
	req, err := http.NewRequestWithContext(r.Context(), "POST", "http://127.0.0.1"+scope(r, path), body)
	if err != nil {
		http.Error(w, "invalid control scope", 400)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "scheduler unavailable", 503)
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 32<<20))
}
