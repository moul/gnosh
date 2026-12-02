package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Step struct {
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	Worker   string    `json:"worker_id"`
	Cursor   int       `json:"worker_cursor,omitempty"`
	Revision int       `json:"daemon_revision"`
}

type lab struct {
	mu      sync.Mutex
	log     *os.File
	marks   map[string]chan Checkpoint
	resume  chan struct{}
	fixture *fixture
}

func (l *lab) step(kind string, c Checkpoint) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	rev, err := l.fixture.latest()
	if err != nil {
		return err
	}
	return json.NewEncoder(l.log).Encode(Step{At: time.Now().UTC(), Kind: kind, Worker: c.Worker, Cursor: c.Cursor, Revision: rev})
}

func (l *lab) register(mux *http.ServeMux) {
	for mark, who := range map[string]string{"halfway": "alpha", "busy": "bravo", "winner": "bravo", "done/alpha": "alpha", "done/bravo": "bravo"} {
		l.marks[mark] = make(chan Checkpoint, 1)
		mux.HandleFunc("POST /lab/"+mark, func(w http.ResponseWriter, r *http.Request) {
			var c Checkpoint
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&c); err != nil || c.Worker != who {
				http.Error(w, "invalid checkpoint", 400)
				return
			}
			if err := l.step(mark, c); err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			select {
			case l.marks[mark] <- c:
			case <-r.Context().Done():
				return
			}
			if mark == "halfway" {
				select {
				case <-l.resume:
				case <-r.Context().Done():
					return
				}
			}
			respond(w, 200, true)
		})
	}
}

func (l *lab) await(ctx context.Context, mark string, exits <-chan error) (Checkpoint, error) {
	select {
	case c := <-l.marks[mark]:
		return c, nil
	case err := <-exits:
		return Checkpoint{}, err
	case <-ctx.Done():
		return Checkpoint{}, fmt.Errorf("waiting for %s: %w", mark, ctx.Err())
	}
}

func vmState(p *os.Process) (string, error) {
	body, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", p.Pid))
	if err != nil {
		return "", err
	}
	for _, s := range strings.Split(string(body), "\n") {
		if strings.HasPrefix(s, "State:") {
			return strings.Fields(s)[1], nil
		}
	}
	return "", errors.New("missing process state")
}

func freeze(p *os.Process) error {
	if err := p.Signal(syscall.SIGSTOP); err != nil {
		return err
	}
	until := time.Now().Add(2 * time.Second)
	for time.Now().Before(until) {
		state, err := vmState(p)
		if err != nil {
			return err
		}
		if state == "T" {
			return nil
		}
		time.Sleep(5 * time.Millisecond)
	}
	return errors.New("QEMU process did not enter stopped state")
}

func vm(ctx context.Context, qemu, kernel, initrd, name, port, out string, exits chan<- error) (*os.Process, func(), error) {
	serial := filepath.Join(out, name+".serial")
	log, err := os.Create(filepath.Join(out, name+".qemu.log"))
	if err != nil {
		return nil, nil, err
	}
	p := exec.CommandContext(ctx, qemu, "-name", "swarm-replay-"+name,
		"-machine", "pc,accel=tcg", "-cpu", "max", "-m", "256", "-smp", "1",
		"-nodefaults", "-display", "none", "-monitor", "none", "-serial", "file:"+serial, "-no-reboot",
		"-netdev", "user,id=guest", "-device", "e1000,netdev=guest", "-nic", "none",
		"-kernel", kernel, "-initrd", initrd,
		"-append", "console=ttyS0 quiet loglevel=0 panic=-1 rdinit=/init -- "+name+" http://10.0.2.2:"+port)
	p.Stdout, p.Stderr = log, log
	if err := p.Start(); err != nil {
		log.Close()
		return nil, nil, err
	}
	done := make(chan struct{})
	go func() {
		err := p.Wait()
		exits <- fmt.Errorf("%s VM exited (%v); see %s", name, err, serial)
		close(done)
	}()
	return p.Process, func() { _ = p.Process.Kill(); <-done; _ = log.Close() }, nil
}

func captureSerial(dir, name string) error {
	src, err := os.Open(filepath.Join(dir, name+".serial"))
	if err != nil {
		return err
	}
	defer src.Close()
	events, err := os.Create(filepath.Join(dir, name+".jsonl"))
	if err != nil {
		return err
	}
	defer events.Close()
	views, err := os.Create(filepath.Join(dir, name+".native.jsonl"))
	if err != nil {
		return err
	}
	defer views.Close()
	s := bufio.NewScanner(src)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		switch {
		case strings.HasPrefix(line, "OBS "):
			if _, err := fmt.Fprintln(events, strings.TrimPrefix(line, "OBS ")); err != nil {
				return err
			}
		case strings.HasPrefix(line, "VIEW "):
			if _, err := fmt.Fprintln(views, strings.TrimPrefix(line, "VIEW ")); err != nil {
				return err
			}
		}
	}
	return s.Err()
}

func runBench(ctx context.Context, qemu, kernel, initrd, swarmd, out string, ttl time.Duration) error {
	if ttl <= 0 {
		return errors.New("lease duration must be positive")
	}
	if err := os.Mkdir(out, 0700); err != nil {
		return fmt.Errorf("use a new output directory: %w", err)
	}
	n, stop, err := startNative(ctx, swarmd, out)
	if err != nil {
		return err
	}
	defer stop()
	journal, err := os.OpenFile(filepath.Join(out, "daemon.jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer journal.Close()
	f := newFixture(ttl, time.Now(), func(e Event) error {
		if err := json.NewEncoder(journal).Encode(e); err != nil {
			return err
		}
		return journal.Sync()
	})
	f.native = n
	log, err := os.Create(filepath.Join(out, "lab.jsonl"))
	if err != nil {
		return err
	}
	defer log.Close()
	mux := http.NewServeMux()
	f.handlers(mux)
	l := lab{log: log, marks: map[string]chan Checkpoint{}, resume: make(chan struct{}), fixture: f}
	l.register(mux)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	httpd := &http.Server{Handler: mux, ReadHeaderTimeout: 4 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	defer httpd.Close()
	go httpd.Serve(listener)
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	exits := make(chan error, 2)
	alpha, stopA, err := vm(ctx, qemu, kernel, initrd, "alpha", port, out, exits)
	if err != nil {
		return err
	}
	defer stopA()
	_, stopB, err := vm(ctx, qemu, kernel, initrd, "bravo", port, out, exits)
	if err != nil {
		return err
	}
	defer stopB()

	half, err := l.await(ctx, "halfway", exits)
	if err != nil {
		return err
	}
	if err := freeze(alpha); err != nil {
		return err
	}
	if err := l.step("vm.stopped", half); err != nil {
		return err
	}
	if _, err := l.await(ctx, "busy", exits); err != nil {
		return err
	}
	if _, err := l.await(ctx, "winner", exits); err != nil {
		return err
	}
	state, err := vmState(alpha)
	if err != nil {
		return err
	}
	if state != "T" {
		return fmt.Errorf("alpha was not stopped through reassignment, state %q", state)
	}
	if err := alpha.Signal(syscall.SIGCONT); err != nil {
		return err
	}
	if err := l.step("vm.resumed", half); err != nil {
		return err
	}
	close(l.resume)
	for _, name := range []string{"alpha", "bravo"} {
		if _, err := l.await(ctx, "done/"+name, exits); err != nil {
			return err
		}
		if err := captureSerial(out, name); err != nil {
			return err
		}
	}
	return checkRun(out, true)
}
