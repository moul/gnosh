package swarm

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
)

// UnixAPI extends the daemon API on its private socket. The console uses its
// own allowlisted read routes and does not mount this handler.
func UnixAPI(s *Store, wake func(), in *Insight) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", API(s, wake, in))
	workers := 0
	if in != nil {
		workers = in.Workers
	}
	status := func(w http.ResponseWriter, r *http.Request) {
		scope := autopilot.Scope{Mission: r.URL.Query().Get("mission"), Project: r.URL.Query().Get("project")}
		v, err := s.AutopilotStatus(workers, scope)
		reply(w, 200, v, err)
	}
	mux.HandleFunc("GET /v1/autopilot", status)
	mux.HandleFunc("GET /v1/autopilot/status", status)
	mux.HandleFunc("POST /v1/autopilot/goals", func(w http.ResponseWriter, r *http.Request) {
		var g autopilot.Goal
		if decode(w, r, &g) {
			n, err := s.submitGoal(g)
			reply(w, 200, n, err)
		}
	})
	mux.HandleFunc("POST /v1/autopilot/limits", func(w http.ResponseWriter, r *http.Request) {
		l := autopilot.Defaults()
		if decode(w, r, &l) {
			reply(w, 200, l, s.setLimits(l))
		}
	})
	mux.HandleFunc("POST /v1/autopilot/{verb}", func(w http.ResponseWriter, r *http.Request) {
		var scope autopilot.Scope
		if r.ContentLength != 0 && !decode(w, r, &scope) {
			return
		}
		if err := s.command(scope, r.PathValue("verb")); err != nil {
			reply(w, 0, nil, err)
			return
		}
		v, err := s.AutopilotStatus(workers, scope)
		reply(w, 200, v, err)
	})
	mux.HandleFunc("GET /v1/provenance/{node...}", func(w http.ResponseWriter, r *http.Request) {
		chain, err := s.chain(r.PathValue("node"))
		reply(w, 200, chain, err)
	})
	mux.HandleFunc("POST /v1/runs/{key}/retry", func(w http.ResponseWriter, r *http.Request) {
		m, err := s.retryRun(r.PathValue("key"))
		if err == nil && wake != nil {
			wake()
		}
		reply(w, 200, m, err)
	})
	for path, verb := range map[string]string{"gate/approve": "approve", "gate/reject": "reject", "human/done": "done"} {
		mux.HandleFunc("POST /v1/"+path+"/{node...}", func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Message string `json:"message"`
			}
			if r.ContentLength != 0 && !decode(w, r, &body) {
				return
			}
			mission, action, qualified := strings.Cut(r.PathValue("node"), "/")
			if !qualified {
				action = mission
				var err error
				mission, err = s.findHuman(action)
				if err != nil {
					reply(w, 0, nil, err)
					return
				}
			}
			m, err := s.resolve(mission, action, verb, body.Message)
			reply(w, 200, m, err)
		})
	}
	return mux
}

func (s *Store) findHuman(action string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found string
	for _, m := range s.missions {
		for _, a := range m.Actions {
			if a.ID != action || (a.Kind != "gate" && a.Kind != "human") {
				continue
			}
			if found != "" {
				return "", fmt.Errorf("%w: qualify this node as mission/action", ErrConflict)
			}
			found = m.ID
		}
	}
	if found == "" {
		return "", ErrMissing
	}
	return found, nil
}
