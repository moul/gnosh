// Package daemon runs swarmd: one store and scheduler per project, and the
// provisional v1 API on a private Unix socket inside the state directory.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/logring"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// Config holds the swarmd parameters.
type Config struct {
	Planner      string        // optional local planner executable
	State        string        // private state directory
	Driver       string        // default headless engine adapter executable
	EngineID     string        // default stable backend/profile identity
	Workers      int           // maximum concurrent engine sessions per project
	Poll         time.Duration // engine reconciliation interval
	CallTimeout  time.Duration // timeout for one driver call
	Log          *logring.Ring // optional: where swarmd and driver lines go
	StuckAfter   time.Duration // the doctor flags a lease older than this (default 10 minutes)
	DefaultTitle string        // title of the default project when it is created (default "Demo")
	Remote       swarm.Pool    // optional: the workers a project with driver "remote" runs on
}

// Validate checks the configuration.
func (c Config) Validate() error {
	if c.State == "" || c.Driver == "" || c.EngineID == "" || c.Workers < 1 || c.Workers > 128 || c.Poll <= 0 || c.CallTimeout <= 0 {
		return errors.New("expected -state DIR -driver EXEC -engine-id ID, 1..128 workers and positive intervals")
	}
	return nil
}

// Socket is the API socket path for a state directory.
func Socket(state string) string { return filepath.Join(state, "swarm.sock") }

// Prepare migrates a pre-project store at state into the default project
// and makes sure the default project exists. Run calls it; a caller that
// writes into the default project before Run (the demo backfill) calls it
// first.
func Prepare(state, defaultTitle string) error {
	if err := os.MkdirAll(state, 0o700); err != nil {
		return err
	}
	if _, err := swarm.MigrateLegacy(state); err != nil {
		return fmt.Errorf("migrate the single-project store into %q: %w", swarm.DefaultProject, err)
	}
	if defaultTitle == "" {
		defaultTitle = "Demo"
	}
	_, err := swarm.EnsureProject(state, swarm.DefaultProject, defaultTitle)
	return err
}

// Run serves until ctx ends or a component fails. ready, when not nil, is
// called once the socket accepts connections.
func Run(ctx context.Context, cfg Config, ready func(socket string)) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if _, err := resolve(cfg.Driver); err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.State, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(cfg.State, "daemon.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("state directory is locked: %w", err)
	}
	if err := Prepare(cfg.State, cfg.DefaultTitle); err != nil {
		return err
	}
	if cfg.Log == nil {
		cfg.Log = logring.New(2000)
	}
	if cfg.StuckAfter <= 0 {
		cfg.StuckAfter = 10 * time.Minute
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	sock := Socket(cfg.State)
	global, err := swarm.OpenGlobalAutopilot(cfg.State)
	if err != nil {
		return err
	}
	if cfg.Planner != "" {
		cfg.Planner, err = resolve(cfg.Planner)
		if err != nil {
			return err
		}
	}
	p := &projects{global: global, ready: make(chan struct{}), cfg: cfg, sock: sock, ctx: ctx, fail: make(chan error, 1), all: map[string]*runtime{}}
	defer p.stopAll()
	metas, err := swarm.ListProjects(cfg.State)
	if err != nil {
		return err
	}
	for _, meta := range metas {
		rt, err := p.start(meta)
		if err != nil {
			return err
		}
		p.all[meta.ID] = rt
	}
	close(p.ready)
	if i, err := os.Lstat(sock); err == nil {
		if i.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("refusing to replace non-socket %s", sock)
		}
		if err := os.Remove(sock); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		return err
	}
	defer ln.Close()
	if err := os.Chmod(sock, 0600); err != nil {
		return err
	}
	cfg.Log.Logf(logring.Info, "swarmd", "", "", "", "listening on %s, build %s, %d projects, %d workers each", sock, swarm.Build(), len(metas), cfg.Workers)
	httpd := &http.Server{Handler: p.handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 30 * time.Second}
	httpDone := make(chan error, 1)
	go func() { httpDone <- httpd.Serve(ln) }()
	if ready != nil {
		ready(sock)
	}
	var result error
	select {
	case <-ctx.Done():
	case result = <-httpDone:
		httpDone = nil
	case result = <-p.fail:
	}
	cancel()
	closing, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if err := httpd.Shutdown(closing); err != nil && result == nil {
		result = err
	}
	if httpDone != nil {
		if err := <-httpDone; err != nil && !errors.Is(err, http.ErrServerClosed) && result == nil {
			result = err
		}
	}
	return result
}
