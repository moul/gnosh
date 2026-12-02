package swarm

import (
	"math"
	"net/http"
	"sort"
	"strconv"
	"time"
)

// Unstamped names, in filters and version tables, what was recorded
// before entries carried a build stamp.
const Unstamped = "unstamped"

// VersionStat summarises the attempts run under one build, engine version
// and model, so a metric compares across versions.
type VersionStat struct {
	Build            string  `json:"build"`
	Engine           string  `json:"engine,omitempty"`
	EngineVersion    string  `json:"engine_version,omitempty"`
	Model            string  `json:"model,omitempty"`
	First            string  `json:"first_at"`
	Attempts         int     `json:"attempts"`
	Succeeded        int     `json:"succeeded"`
	Failed           int     `json:"failed"`
	Retried          int     `json:"retried"`
	MeanSeconds      float64 `json:"mean_seconds"`
	P50Seconds       float64 `json:"p50_seconds"`
	ToolCalls        int     `json:"tool_calls"`
	ToolCallAttempts int     `json:"tool_call_attempts"`
}

// Versions groups the finished attempts by version stamp, oldest first.
func (s *Store) Versions() []VersionStat {
	s.mu.Lock()
	entries, now := s.journal, s.now().UTC()
	s.mu.Unlock()
	type key struct{ b, e, ev, m string }
	stats := map[key]*VersionStat{}
	durations := map[key][]float64{}
	var order []key
	for _, a := range replayAttempts(entries, now) {
		if a.EndedAt == nil {
			continue
		}
		b := a.Build
		if b == "" {
			b = Unstamped
		}
		k := key{b, a.Engine, a.EngineVersion, a.Model}
		st := stats[k]
		if st == nil {
			st = &VersionStat{Build: b, Engine: a.Engine, EngineVersion: a.EngineVersion, Model: a.Model, First: a.StartedAt.Format(time.RFC3339)}
			stats[k] = st
			order = append(order, k)
		}
		st.Attempts++
		switch {
		case a.Outcome == OutcomeSucceeded:
			st.Succeeded++
		case a.Retried:
			st.Retried++
		default:
			st.Failed++
		}
		if count, ok := a.Output.toolCalls(); ok {
			st.ToolCallAttempts++
			st.ToolCalls += count
		}
		durations[k] = append(durations[k], a.Duration)
	}
	out := make([]VersionStat, 0, len(order))
	for _, k := range order {
		st, d := stats[k], durations[k]
		sum := 0.0
		for _, x := range d {
			sum += x
		}
		sort.Float64s(d)
		st.MeanSeconds = math.Round(sum/float64(len(d))*1000) / 1000
		st.P50Seconds = percentile(d, .5)
		out = append(out, *st)
	}
	return out
}

func parseAt(v string) (*time.Time, error) {
	if v == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return nil, invalidf("at must be RFC3339")
	}
	return &t, nil
}

// graphRoutes registers the project graph: GET routes for the console,
// PUT/POST writes for swarmctl over the socket.
func graphRoutes(mux *http.ServeMux, s *Store) {
	mux.HandleFunc("GET /v1/graph", func(w http.ResponseWriter, r *http.Request) {
		var rev uint64
		if v := r.URL.Query().Get("rev"); v != "" {
			n, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				write(w, 400, map[string]string{"error": "invalid rev"})
				return
			}
			rev = n
		}
		write(w, 200, s.Graph(rev))
	})
	mux.HandleFunc("GET /v1/notes", func(w http.ResponseWriter, r *http.Request) {
		g := s.Graph(0)
		notes := []GraphNode{}
		for _, n := range g.Nodes {
			if n.Kind == KindNote {
				notes = append(notes, n)
			}
		}
		write(w, 200, map[string]any{"head": g.Head, "notes": notes})
	})
	mux.HandleFunc("GET /v1/goals/{id}/scores", func(w http.ResponseWriter, r *http.Request) {
		n, ok := s.Graph(0).Node(r.PathValue("id"))
		if !ok || n.Kind != KindGoal {
			reply(w, 0, nil, ErrMissing)
			return
		}
		scores := n.Scores
		if scores == nil {
			scores = []ScorePoint{}
		}
		write(w, 200, map[string]any{"goal": n.ID, "title": n.Title, "scores": scores})
	})
	mux.HandleFunc("PUT /v1/nodes/{id}", func(w http.ResponseWriter, r *http.Request) {
		var spec NodeSpec
		if !decode(w, r, &spec) {
			return
		}
		n, changed, err := s.PutNode(r.PathValue("id"), spec)
		reply(w, 200, map[string]any{"node": n, "changed": changed}, err)
	})
	mux.HandleFunc("PUT /v1/nodes/{id}/state", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			State string     `json:"state"`
			At    *time.Time `json:"at,omitempty"`
		}
		if !decode(w, r, &in) {
			return
		}
		n, err := s.SetNodeState(r.PathValue("id"), in.State, in.At)
		reply(w, 200, n, err)
	})
	mux.HandleFunc("PUT /v1/edges", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			From   string     `json:"from"`
			To     string     `json:"to"`
			Remove bool       `json:"remove,omitempty"`
			At     *time.Time `json:"at,omitempty"`
		}
		if !decode(w, r, &in) {
			return
		}
		changed, err := s.Edge(in.From, in.To, in.Remove, in.At)
		reply(w, 200, map[string]any{"from": in.From, "to": in.To, "changed": changed}, err)
	})
	mux.HandleFunc("POST /v1/goals/{id}/scores", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Value   *float64   `json:"value"`
			Metric  string     `json:"metric,omitempty"`
			Version string     `json:"version,omitempty"`
			At      *time.Time `json:"at,omitempty"`
		}
		if !decode(w, r, &in) {
			return
		}
		if in.Value == nil {
			reply(w, 0, nil, invalidf("value is required"))
			return
		}
		p, err := s.Score(r.PathValue("id"), *in.Value, in.Metric, in.Version, in.At)
		reply(w, 201, p, err)
	})
}
