// Package daemon runs swarmd: the mission store, the scheduler and the
// provisional v1 API on a private Unix socket inside the state directory.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/logring"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// Config holds the swarmd parameters.
type Config struct {
	State       string        // private state directory
	Driver      string        // headless engine adapter executable
	EngineID    string        // stable backend/profile identity
	Workers     int           // maximum concurrent engine sessions
	Poll        time.Duration // engine reconciliation interval
	CallTimeout time.Duration // timeout for one driver call
	Log         *logring.Ring // optional: where swarmd and driver lines go
	StuckAfter  time.Duration // the doctor flags a lease older than this (default 10 minutes)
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

// Run serves until ctx ends or a component fails. ready, when not nil, is
// called once the socket accepts connections.
func Run(ctx context.Context, cfg Config, ready func(socket string)) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	path, err := exec.LookPath(cfg.Driver)
	if err != nil {
		return err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.State, 0o700); err != nil {
		return err
	}
	s, err := swarm.Open(cfg.State, cfg.EngineID)
	if err != nil {
		return err
	}
	defer s.Close()
	sock := Socket(cfg.State)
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
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if cfg.Log == nil {
		cfg.Log = logring.New(2000)
	}
	if cfg.StuckAfter <= 0 {
		cfg.StuckAfter = 10 * time.Minute
	}
	insight := &swarm.Insight{Log: cfg.Log, Socket: sock, Driver: path, Workers: cfg.Workers, Poll: cfg.Poll, StuckAfter: cfg.StuckAfter, Started: time.Now()}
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
		}
		cfg.Log.Add(logring.Entry{At: e.At, Level: level, Source: "swarmd", Mission: e.Mission, Action: e.Action, Session: e.Session, Message: fmt.Sprintf("rev %d %s %s", e.Rev, e.Action, what)})
	})
	cfg.Log.Logf(logring.Info, "swarmd", "", "", "", "listening on %s, driver %s, %d workers", sock, filepath.Base(path), cfg.Workers)
	scheduler := &swarm.Scheduler{Store: s, Engine: swarm.Driver{Path: path}, Workers: cfg.Workers, Poll: cfg.Poll, CallTimeout: cfg.CallTimeout, Wake: make(chan struct{}, 1), Insight: insight}
	httpd := &http.Server{Handler: swarm.API(s, scheduler.Notify, insight), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 30 * time.Second}
	httpDone, workDone := make(chan error, 1), make(chan error, 1)
	go func() { httpDone <- httpd.Serve(ln) }()
	go func() { workDone <- scheduler.Run(ctx) }()
	if ready != nil {
		ready(sock)
	}
	var result error
	select {
	case <-ctx.Done():
	case result = <-httpDone:
		httpDone = nil
	case result = <-workDone:
		workDone = nil
	}
	cancel()
	closing, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if err := httpd.Shutdown(closing); err != nil && result == nil {
		result = err
	}
	if workDone != nil {
		if err := <-workDone; err != nil && result == nil {
			result = err
		}
	}
	if httpDone != nil {
		if err := <-httpDone; err != nil && !errors.Is(err, http.ErrServerClosed) && result == nil {
			result = err
		}
	}
	return result
}
