package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/logring"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// runtime is one project served by the daemon: its store, scheduler and
// API, under its own driver.
type runtime struct {
	meta   swarm.Project
	store  *swarm.Store
	api    http.Handler
	driver string // resolved executable
	engine string
	cancel context.CancelFunc
	done   chan error
}

// projects hosts every project of a state directory.
type projects struct {
	cfg  Config
	sock string
	ctx  context.Context
	fail chan error // a scheduler failed
	mu   sync.Mutex
	all  map[string]*runtime
}

func resolve(driver string) (string, error) {
	path, err := exec.LookPath(driver)
	if err != nil {
		return "", err
	}
	return filepath.Abs(path)
}

// start opens project meta and runs its scheduler.
func (p *projects) start(meta swarm.Project) (*runtime, error) {
	driver, engine := p.cfg.Driver, p.cfg.EngineID
	if meta.Driver != "" {
		driver = meta.Driver
	}
	if meta.Engine != "" {
		engine = meta.Engine
	}
	path, err := resolve(driver)
	if err != nil {
		return nil, fmt.Errorf("project %s: %w", meta.ID, err)
	}
	s, err := swarm.Open(swarm.ProjectDir(p.cfg.State, meta.ID), engine)
	if err != nil {
		return nil, fmt.Errorf("project %s: %w", meta.ID, err)
	}
	s.SetStamp(filepath.Base(path))
	log := p.cfg.Log
	project := meta.ID
	s.Observe(func(e swarm.JournalEntry) {
		level, what := logring.Info, e.Kind
		switch {
		case e.Kind == swarm.JournalError:
			level, what = logring.Warn, "driver error: "+e.Error
		case e.To == swarm.Failed || e.To == swarm.Blocked:
			level, what = logring.Error, e.From+" -> "+e.To+": "+e.Error
		case e.Action != "":
			what = e.From + " -> " + e.To
			if e.From == "" {
				what = e.To
			}
		case e.Node != "":
			what = e.Kind + " " + e.Node
		}
		prefix := ""
		if project != swarm.DefaultProject {
			prefix = "[" + project + "] "
		}
		log.Add(logring.Entry{At: e.At, Level: level, Source: "swarmd", Mission: e.Mission, Action: e.Action, Session: e.Session, Message: fmt.Sprintf("%srev %d %s %s", prefix, e.Rev, e.Action, what)})
	})
	insight := &swarm.Insight{Log: log, Socket: p.sock, Driver: path, Workers: p.cfg.Workers, Poll: p.cfg.Poll, StuckAfter: p.cfg.StuckAfter, Started: time.Now()}
	sched := &swarm.Scheduler{Store: s, Engine: swarm.Driver{Path: path}, Workers: p.cfg.Workers, Poll: p.cfg.Poll, CallTimeout: p.cfg.CallTimeout, Wake: make(chan struct{}, 1), Insight: insight}
	ctx, cancel := context.WithCancel(p.ctx)
	rt := &runtime{meta: meta, store: s, api: swarm.API(s, sched.Notify, insight), driver: path, engine: engine, cancel: cancel, done: make(chan error, 1)}
	go func() {
		err := sched.Run(ctx)
		rt.done <- err
		if err != nil {
			select {
			case p.fail <- fmt.Errorf("project %s: %w", meta.ID, err):
			default:
			}
		}
	}()
	log.Logf(logring.Info, "swarmd", "", "", "", "project %s: driver %s, engine %s", meta.ID, filepath.Base(path), engine)
	return rt, nil
}

func (rt *runtime) stop() {
	rt.cancel()
	<-rt.done
	rt.done <- nil // later stops return at once
	rt.store.Close()
}

func (p *projects) get(id string) *runtime {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.all[id]
}

func (p *projects) list() []swarm.Project {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []swarm.Project{}
	for _, rt := range p.all {
		out = append(out, rt.meta)
	}
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j].ID < out[i].ID {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func (p *projects) stopAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, rt := range p.all {
		rt.stop()
	}
}

type projectInfo struct {
	swarm.Project
	Build       string `json:"build"`
	Schema      int    `json:"schema"`
	DriverPath  string `json:"driver_path"`
	EngineID    string `json:"engine"`
	Missions    int    `json:"missions"`
	GraphEvents uint64 `json:"head"`
}

func (p *projects) info(rt *runtime) projectInfo {
	missions, _ := rt.store.List()
	_, head := rt.store.Journal(^uint64(0), "", 0)
	return projectInfo{Project: rt.meta, Build: swarm.Build(), Schema: swarm.SchemaVersion, DriverPath: filepath.Base(rt.driver), EngineID: rt.engine, Missions: len(missions), GraphEvents: head}
}

type projectBody struct {
	Title  string `json:"title"`
	Driver string `json:"driver,omitempty"`
	Engine string `json:"engine_id,omitempty"`
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, err error) {
	code := 503
	switch {
	case errors.Is(err, swarm.ErrInvalid):
		code = 400
	case errors.Is(err, swarm.ErrMissing):
		code = 404
	case errors.Is(err, swarm.ErrConflict):
		code = 409
	}
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func readBody(r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<16))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("%w: %v", swarm.ErrInvalid, err)
	}
	return nil
}

// handler routes /v1/projects, /v1/p/{project}/... and, for the default
// project, every other /v1 route.
func (p *projects) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/projects", func(w http.ResponseWriter, r *http.Request) {
		out := []projectInfo{}
		for _, meta := range p.list() {
			if rt := p.get(meta.ID); rt != nil {
				out = append(out, p.info(rt))
			}
		}
		writeJSON(w, 200, out)
	})
	mux.HandleFunc("GET /v1/projects/{id}", func(w http.ResponseWriter, r *http.Request) {
		rt := p.get(r.PathValue("id"))
		if rt == nil {
			fail(w, swarm.ErrMissing)
			return
		}
		writeJSON(w, 200, p.info(rt))
	})
	mux.HandleFunc("PUT /v1/projects/{id}", func(w http.ResponseWriter, r *http.Request) {
		var body projectBody
		if err := readBody(r, &body); err != nil {
			fail(w, err)
			return
		}
		id := r.PathValue("id")
		p.mu.Lock()
		defer p.mu.Unlock()
		if rt := p.all[id]; rt != nil {
			if rt.meta.Title != body.Title {
				fail(w, fmt.Errorf("%w: project %s exists with another title", swarm.ErrConflict, id))
				return
			}
			writeJSON(w, 200, p.info(rt))
			return
		}
		meta := swarm.Project{ID: id, Title: body.Title, Driver: body.Driver, Engine: body.Engine, Created: time.Now().UTC()}
		if (meta.Driver == "") != (meta.Engine == "") {
			fail(w, fmt.Errorf("%w: pass both a driver and an engine id, or neither", swarm.ErrInvalid))
			return
		}
		if meta.Driver != "" {
			if _, err := resolve(meta.Driver); err != nil {
				fail(w, fmt.Errorf("%w: %v", swarm.ErrInvalid, err))
				return
			}
		}
		if err := swarm.WriteProject(p.cfg.State, meta); err != nil {
			fail(w, err)
			return
		}
		rt, err := p.start(meta)
		if err != nil {
			fail(w, err)
			return
		}
		p.all[id] = rt
		writeJSON(w, 201, p.info(rt))
	})
	mux.HandleFunc("PUT /v1/projects/{id}/driver", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Driver string `json:"driver"`
			Engine string `json:"engine_id"`
		}
		if err := readBody(r, &body); err != nil {
			fail(w, err)
			return
		}
		if body.Driver == "default" {
			body.Driver, body.Engine = "", ""
		} else if body.Driver == "" || body.Engine == "" {
			fail(w, fmt.Errorf("%w: pass a driver and an engine id, or the driver \"default\"", swarm.ErrInvalid))
			return
		}
		if body.Driver != "" {
			if _, err := resolve(body.Driver); err != nil {
				fail(w, fmt.Errorf("%w: %v", swarm.ErrInvalid, err))
				return
			}
		}
		id := r.PathValue("id")
		p.mu.Lock()
		defer p.mu.Unlock()
		rt := p.all[id]
		if rt == nil {
			fail(w, swarm.ErrMissing)
			return
		}
		if rt.meta.Driver == body.Driver && rt.meta.Engine == body.Engine {
			writeJSON(w, 200, p.info(rt))
			return
		}
		if rt.store.Busy() {
			fail(w, fmt.Errorf("%w: a run is in flight; set the driver when the project is idle", swarm.ErrConflict))
			return
		}
		rt.stop()
		meta := rt.meta
		meta.Driver, meta.Engine = body.Driver, body.Engine
		engine := meta.Engine
		if engine == "" {
			engine = p.cfg.EngineID
		}
		err := errors.Join(swarm.WriteProject(p.cfg.State, meta), swarm.SetEngine(swarm.ProjectDir(p.cfg.State, id), engine))
		if err != nil {
			meta = rt.meta
		}
		next, serr := p.start(meta)
		if serr != nil {
			delete(p.all, id)
			fail(w, errors.Join(err, serr))
			return
		}
		p.all[id] = next
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, p.info(next))
	})
	scoped := func(w http.ResponseWriter, r *http.Request, id, rest string) {
		rt := p.get(id)
		if rt == nil {
			fail(w, fmt.Errorf("%w: no project %q", swarm.ErrMissing, id))
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/v1/" + rest
		r2.URL.RawPath = ""
		rt.api.ServeHTTP(w, r2)
	}
	mux.HandleFunc("/v1/p/{project}/{rest...}", func(w http.ResponseWriter, r *http.Request) {
		scoped(w, r, r.PathValue("project"), r.PathValue("rest"))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		scoped(w, r, swarm.DefaultProject, strings.TrimPrefix(r.URL.Path, "/v1/"))
	})
	return mux
}
