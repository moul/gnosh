// Command swarm-worker runs a Swarm project's sessions on this machine for a
// remote swarmd. It dials out to the hub, takes the ensure and inspect calls
// the scheduler pins to its name, runs them with a local driver (such as
// swarm-gnosh) under -root, and posts the reports back. It listens on nothing.
//
//	swarm-worker -hub https://console.example/worker/v1 -name w1 \
//	    -token-file ~/.config/swarm-worker/token -driver /usr/local/bin/swarm-gnosh -root ~/swarm-worker
//
// The hub lists the worker's name with the sha256 of its token
// (`swarm-worker -digest < tokenfile` prints that line).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/remote"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "swarm-worker:", err)
		os.Exit(1)
	}
}

func run() error {
	hub := flag.String("hub", "", "hub base URL (the console's worker prefix)")
	name := flag.String("name", "", "this worker's name, as the hub lists it")
	tokenFile := flag.String("token-file", "", "file holding this worker's bearer token (or SWARM_WORKER_TOKEN)")
	drv := flag.String("driver", "", "local engine adapter executable, e.g. swarm-gnosh")
	root := flag.String("root", "", "absolute directory for mission checkouts and run control files")
	resolve := flag.String("resolve", "", "optional host:port:addr pinning the hub's name to an address, like curl --resolve")
	digest := flag.Bool("digest", false, "read a token on stdin and print its hub line digest, then exit")
	flag.Parse()
	if *digest {
		raw, err := io.ReadAll(io.LimitReader(os.Stdin, 4096))
		if err != nil {
			return err
		}
		fmt.Println(remote.Digest(strings.TrimSpace(string(raw))))
		return nil
	}
	if flag.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", flag.Arg(0))
	}
	token := os.Getenv("SWARM_WORKER_TOKEN")
	if *tokenFile != "" {
		raw, err := os.ReadFile(*tokenFile)
		if err != nil {
			return err
		}
		token = strings.TrimSpace(string(raw))
	}
	if token == "" {
		return errors.New("no token: pass -token-file or set SWARM_WORKER_TOKEN")
	}
	path, err := exec.LookPath(*drv)
	if err != nil {
		return fmt.Errorf("driver: %w", err)
	}
	if path, err = filepath.Abs(path); err != nil {
		return err
	}
	if err := os.MkdirAll(*root, 0o700); err != nil {
		return err
	}
	client := &http.Client{Timeout: 60 * time.Second}
	if *resolve != "" {
		parts := strings.SplitN(*resolve, ":", 3)
		if len(parts) != 3 {
			return errors.New("-resolve wants host:port:addr")
		}
		want, addr := parts[0]+":"+parts[1], parts[2]+":"+parts[1]
		tr := http.DefaultTransport.(*http.Transport).Clone()
		dial := tr.DialContext
		tr.DialContext = func(ctx context.Context, network, a string) (net.Conn, error) {
			if a == want {
				a = addr
			}
			return dial(ctx, network, a)
		}
		client.Transport = tr
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	logger := log.New(os.Stderr, "swarm-worker "+*name+": ", log.LstdFlags|log.LUTC)
	c := &remote.Client{URL: *hub, Name: *name, Token: token, Engine: swarm.Driver{Path: path}, Root: *root, HTTP: client, Version: swarm.Build(), Logf: logger.Printf}
	logger.Printf("polling %s, driver %s, root %s, build %s", *hub, filepath.Base(path), *root, swarm.Build())
	return c.Run(ctx)
}
