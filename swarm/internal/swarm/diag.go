package swarm

import (
	"net/http"
	"strconv"

	"github.com/gnosh-ai/gnosh/swarm/internal/logring"
)

// Diagnostics registers the read-only diagnostic routes on mux. Every
// route is a GET with no side effect, so a later role check can wrap them
// all at once.
func Diagnostics(mux *http.ServeMux, s *Store, in *Insight) {
	uintParam := func(r *http.Request, name string) (uint64, bool) {
		v := r.URL.Query().Get(name)
		if v == "" {
			return 0, true
		}
		n, err := strconv.ParseUint(v, 10, 64)
		return n, err == nil
	}
	bad := func(w http.ResponseWriter, name string) {
		write(w, 400, map[string]string{"error": "invalid " + name})
	}
	mux.HandleFunc("GET /v1/journal", func(w http.ResponseWriter, r *http.Request) {
		after, ok := uintParam(r, "after")
		limit, ok2 := uintParam(r, "limit")
		if !ok || !ok2 || limit > 100000 {
			bad(w, "after or limit")
			return
		}
		build := r.URL.Query().Get("build")
		n := int(limit)
		if build != "" {
			n = 0
		}
		entries, head := s.Journal(after, r.URL.Query().Get("mission"), n)
		if build != "" {
			kept := entries[:0]
			for _, e := range entries {
				if e.Build == build || (build == Unstamped && e.Build == "") {
					kept = append(kept, e)
				}
			}
			entries = kept
			if limit > 0 && len(entries) > int(limit) {
				entries = entries[:limit]
			}
		}
		write(w, 200, map[string]any{"head": head, "entries": entries})
	})
	mux.HandleFunc("GET /v1/journal/state", func(w http.ResponseWriter, r *http.Request) {
		rev, ok := uintParam(r, "rev")
		if !ok {
			bad(w, "rev")
			return
		}
		state, at := s.StateAt(rev)
		_, head := s.Journal(^uint64(0), "", 0)
		write(w, 200, map[string]any{"rev": at, "head": head, "missions": state, "autopilot": s.pilotAt(at)})
	})
	mux.HandleFunc("GET /v1/logs", func(w http.ResponseWriter, r *http.Request) {
		after, ok := uintParam(r, "after")
		limit, ok2 := uintParam(r, "limit")
		if !ok || !ok2 || limit > 100000 {
			bad(w, "after or limit")
			return
		}
		q := r.URL.Query()
		entries, last := in.Log.Query(logring.Filter{After: after, Level: q.Get("level"), Mission: q.Get("mission"), Session: q.Get("session"), Source: q.Get("source"), Text: q.Get("q"), Limit: int(limit)})
		write(w, 200, map[string]any{"last": last, "capacity": in.Log.Cap(), "entries": entries})
	})
	mux.HandleFunc("GET /v1/doctor", func(w http.ResponseWriter, r *http.Request) {
		write(w, 200, s.Doctor(in))
	})
	mux.HandleFunc("GET /v1/metrics", func(w http.ResponseWriter, r *http.Request) {
		m := s.Metrics(in.Workers)
		m.Versions = s.Versions()
		m.Build = Build()
		write(w, 200, m)
	})
	mux.HandleFunc("GET /v1/mem", func(w http.ResponseWriter, r *http.Request) {
		missions, err := s.List()
		if err != nil {
			reply(w, 0, nil, err)
			return
		}
		views := make([]MemView, 0, len(missions))
		for _, m := range missions {
			v, err := s.Mem(m.ID)
			if err != nil {
				reply(w, 0, nil, err)
				return
			}
			views = append(views, v)
		}
		write(w, 200, views)
	})
	mux.HandleFunc("GET /v1/live", func(w http.ResponseWriter, r *http.Request) { write(w, 200, s.liveWindow()) })
	mux.HandleFunc("GET /v1/runs/{key}", func(w http.ResponseWriter, r *http.Request) {
		v, err := s.Run(r.PathValue("key"))
		reply(w, 200, v, err)
	})
	mux.HandleFunc("GET /v1/attempts", func(w http.ResponseWriter, r *http.Request) {
		limit, ok := uintParam(r, "limit")
		if !ok || limit > 100000 {
			bad(w, "limit")
			return
		}
		q := r.URL.Query()
		attempts, head := s.Attempts(AttemptFilter{Mission: q.Get("mission"), Action: q.Get("action"), Session: q.Get("session"), Worker: q.Get("worker"), Build: q.Get("build"), Model: q.Get("model"), Limit: int(limit)})
		write(w, 200, map[string]any{"head": head, "now": s.now().UTC(), "attempts": attempts})
	})
	mux.HandleFunc("GET /v1/exec/{id}/{action...}", func(w http.ResponseWriter, r *http.Request) {
		v, err := s.Exec(r.PathValue("id"), r.PathValue("action"))
		reply(w, 200, v, err)
	})
	mux.HandleFunc("GET /v1/mem/{id}/stack", func(w http.ResponseWriter, r *http.Request) {
		rev, ok := uintParam(r, "rev")
		if !ok {
			bad(w, "rev")
			return
		}
		v, err := s.MemStack(r.PathValue("id"), r.URL.Query().Get("session"), rev)
		reply(w, 200, v, err)
	})
	mux.HandleFunc("GET /v1/mem/{id}", func(w http.ResponseWriter, r *http.Request) {
		v, err := s.Mem(r.PathValue("id"))
		reply(w, 200, v, err)
	})
}
