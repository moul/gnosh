package console

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

type daemonAction struct {
	autopilot.Origin
	Title        string                         `json:"title"`
	WaitingSince string                         `json:"waiting_since"`
	ID           string                         `json:"id"`
	Kind         string                         `json:"kind"`
	Depends      []string                       `json:"depends_on"`
	Prompt       string                         `json:"prompt"`
	Worker       string                         `json:"worker"`
	Attempt      int                            `json:"attempt"`
	Since        string                         `json:"started_at"`
	Status       string                         `json:"status"`
	RunKey       string                         `json:"run_key"`
	Session      string                         `json:"session_id"`
	Started      uint64                         `json:"start_revision"`
	Ended        uint64                         `json:"end_revision"`
	Proof        *struct{ Text, SHA256 string } `json:"proof"`
	Error        string                         `json:"error"`
}
type daemonMission struct {
	autopilot.Origin
	Title    string         `json:"title"`
	Status   string         `json:"status"`
	ID       string         `json:"id"`
	Revision uint64         `json:"revision"`
	Actions  []daemonAction `json:"actions"`
}
type roadmapMetadata struct {
	Title       string  `json:"title"`
	Description string  `json:"description,omitempty"`
	Objectives  []event `json:"objectives"`
	// Missions optionally labels daemon missions: id, title and brief.
	Missions []event `json:"missions,omitempty"`
}

func daemonFeed(socket, roadmap string, inline []byte) (readFeed, error) {
	var meta roadmapMetadata
	b := inline
	if roadmap != "" {
		var err error
		if b, err = os.ReadFile(roadmap); err != nil {
			return nil, err
		}
	}
	if len(b) != 0 {
		if err := json.Unmarshal(b, &meta); err != nil {
			return nil, err
		}
	}
	client := daemonClient(socket)
	return func(r *http.Request) (string, []event, error) {
		meta := meta
		if id := r.PathValue("project"); id != "" && id != swarm.DefaultProject {
			// Another project: its own title, no programme metadata.
			meta = roadmapMetadata{Title: id}
			if req, err := http.NewRequestWithContext(r.Context(), "GET", "http://swarm/v1/projects/"+url.PathEscape(id), nil); err == nil {
				if resp, err := client.Do(req); err == nil {
					var p struct{ Title string }
					if resp.StatusCode == 200 && json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&p) == nil && p.Title != "" {
						meta.Title = p.Title
					}
					resp.Body.Close()
				}
			}
		}
		req, err := http.NewRequestWithContext(r.Context(), "GET", "http://swarm"+scope(r, "/v1/missions"), nil)
		if err != nil {
			return "", nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return "", nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", nil, fmt.Errorf("daemon returned %d", resp.StatusCode)
		}
		var missions []daemonMission
		if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&missions); err != nil {
			return "", nil, err
		}
		events, err := appendAutopilot(r, client, projectDaemon(missions, meta))
		if err != nil {
			return "", nil, err
		}
		content, err := json.Marshal(events)
		if err != nil {
			return "", nil, err
		}
		return digest(content)[:20], events, nil
	}, nil
}

var consoleState = map[string]string{
	"pending": "open", "starting": "active", "running": "active", "waiting": "waiting",
	"succeeded": "done", "failed": "failed", "blocked": "blocked",
}

func projectDaemon(missions []daemonMission, meta roadmapMetadata) []event {
	title := meta.Title
	if title == "" {
		title = "Swarm daemon missions"
	}
	out := []event{{Kind: "roadmap", ID: "swarm", Title: title, Description: meta.Description}}
	for _, o := range meta.Objectives {
		o.Kind = "objective"
		out = append(out, o)
	}
	labels := make(map[string]event, len(meta.Missions))
	for _, m := range meta.Missions {
		labels[m.ID] = m
	}
	for _, m := range missions {
		if len(meta.Objectives) == 0 {
			out = append(out, event{Synthetic: true, ID: m.ID, Kind: "objective", Title: m.ID, Missions: []string{m.ID}})
		}
		label := labels[m.ID]
		label.Title = cmp.Or(label.Title, m.Title, m.ID)
		out = append(out, event{Origin: m.Origin, Kind: "mission", ID: m.ID, Mission: m.ID, Title: label.Title, Brief: label.Brief, Revision: m.Revision, State: consoleState[m.Status]})
		paths := make(map[string]string, len(m.Actions))
		for _, a := range m.Actions {
			paths[a.ID] = a.Status
		}
		for _, a := range m.Actions {
			var parent string
			for prefix := a.ID; prefix != ""; {
				index := strings.LastIndexByte(prefix, '/')
				if index < 0 {
					break
				}
				prefix = prefix[:index]
				if _, exists := paths[prefix]; exists {
					parent = prefix
					break
				}
			}
			state := consoleState[a.Status]
			if a.WaitingSince != "" {
				state = "waiting"
			} else if a.Kind == "input" && a.Status == "pending" {
				ready := true
				for _, d := range a.Depends {
					if paths[d] != "succeeded" {
						ready = false
						break
					}
				}
				if ready {
					state = "waiting"
				}
			}
			out = append(out, event{Origin: a.Origin, Kind: "frame", Mission: m.ID, ID: a.ID, Title: cmp.Or(a.Title, a.ID), Path: a.ID, Parent: parent, State: state, Depends: a.Depends, Worker: a.Worker, ActionKind: a.Kind, Prompt: a.Prompt})
			if a.Kind == "input" && state == "waiting" {
				out = append(out, event{Kind: "decision", Mission: m.ID, ID: a.ID, Title: a.ID, Frame: a.ID, Detail: "This step waits for operator input in Swarm."})
			}
			if a.RunKey != "" {
				out = append(out, event{Kind: "run.started", Mission: m.ID, ID: a.RunKey, Frame: a.ID, Prompt: a.Prompt, Session: a.Session, State: state, At: a.Since, Attempt: a.Attempt, Worker: a.Worker, Revision: a.Started})
				if a.Ended > 0 {
					out = append(out, event{Kind: "run.ended", Mission: m.ID, ID: a.RunKey, Frame: a.ID, State: state, Text: a.Error, Revision: a.Ended})
				}
			}
			if a.Proof != nil {
				out = append(out, event{Kind: "result", Mission: m.ID, ID: a.ID, Frame: a.ID, Run: a.RunKey, Title: a.ID, Detail: a.Proof.Text, Artifact: a.Proof.SHA256})
			}
		}
	}
	for i := range out {
		out[i].Seq = i + 1
	}
	return out
}
