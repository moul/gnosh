package swarm

import (
	"encoding/json"
	"errors"
	"github.com/gnosh-ai/gnosh/swarm/sdk/agentapi"
	"io"
	"mime"
	"net/http"
)

// API serves the v1 API. in, when not nil, adds the read-only diagnostic
// routes (journal, state, logs, doctor, metrics, mem).
func API(s *Store, wake func(), in *Insight) http.Handler {
	mux := http.NewServeMux()
	agentapi.Register(mux, s)
	if in == nil {
		in = &Insight{}
	}
	Diagnostics(mux, s, in)
	graphRoutes(mux, s)
	evolutionRoutes(mux, s)
	mux.HandleFunc("GET /v1/health", func(w http.ResponseWriter, r *http.Request) {
		_, err := s.List()
		reply(w, 200, map[string]string{"status": "ok", "version": "v1"}, err)
	})
	mux.HandleFunc("GET /v1/missions", func(w http.ResponseWriter, r *http.Request) {
		m, err := s.List()
		reply(w, 200, m, err)
	})
	mux.HandleFunc("GET /v1/missions/{id}", func(w http.ResponseWriter, r *http.Request) {
		m, err := s.Get(r.PathValue("id"))
		reply(w, 200, m, err)
	})
	mux.HandleFunc("PUT /v1/missions/{id}", func(w http.ResponseWriter, r *http.Request) {
		var d Definition
		if !decode(w, r, &d) {
			return
		}
		m, created, err := s.Create(r.PathValue("id"), d)
		if created && err == nil {
			wake()
			w.Header().Set("Location", r.URL.Path)
		}
		code := 200
		if created {
			code = 201
		}
		reply(w, code, m, err)
	})
	mux.HandleFunc("PUT /v1/missions/{id}/inputs/{action...}", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Text string `json:"text"`
		}
		if !decode(w, r, &input) {
			return
		}
		m, err := s.Input(r.PathValue("id"), r.PathValue("action"), input.Text)
		if err == nil {
			wake()
		}
		reply(w, 200, m, err)
	})
	return mux
}

func decode(w http.ResponseWriter, r *http.Request, obj any) bool {
	t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || t != "application/json" {
		write(w, 415, map[string]string{"error": "expected application/json"})
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	err = d.Decode(obj)
	if err == nil {
		err = d.Decode(new(any))
		if errors.Is(err, io.EOF) {
			return true
		}
		if err == nil {
			err = errors.New("expected one JSON value")
		}
	}
	code := 400
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		code = 413
	}
	write(w, code, map[string]string{"error": err.Error()})
	return false
}

func reply(w http.ResponseWriter, code int, v any, err error) {
	if err == nil {
		write(w, code, v)
		return
	}
	switch {
	case errors.Is(err, ErrInvalid):
		code = 400
	case errors.Is(err, ErrMissing):
		code = 404
	case errors.Is(err, ErrConflict):
		code = 409
	default:
		code = 503
	}
	write(w, code, map[string]string{"error": err.Error()})
}

func write(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
