// Command swarm-console serves the Swarm console.
//
// With -data it also runs swarmd in-process on that state directory, so one
// binary is enough for a test deploy. The default driver is the built-in
// deterministic simulator (this executable re-invoked as a driver); pass
// -driver to use another adapter such as swarm-gnosh.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/console"
	"github.com/gnosh-ai/gnosh/swarm/internal/daemon"
	"github.com/gnosh-ai/gnosh/swarm/internal/demo"
	"github.com/gnosh-ai/gnosh/swarm/internal/logring"
	"github.com/gnosh-ai/gnosh/swarm/internal/remote"
	"github.com/gnosh-ai/gnosh/swarm/internal/sim"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// workerPrefix is where remote workers poll the hub.
const workerPrefix = "/worker/v1"

func main() {
	if sim.Invoked(os.Args) {
		sim.Main()
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "swarm-console:", err)
		os.Exit(1)
	}
}

func run() error {
	listen := flag.String("listen", "127.0.0.1:7341", "HTTP listen address; a loopback address also requires a loopback Host header")
	identityHeader := flag.String("identity-header", "", "trusted proxy identity header (requires a loopback listener)")
	admins := flag.String("admins", os.Getenv("SWARM_CONSOLE_ADMINS"), "comma-separated admin identities (defaults to SWARM_CONSOLE_ADMINS)")
	data := flag.String("data", "", "state directory: run swarmd in-process there and show its missions")
	socket := flag.String("daemon-socket", "", "show the missions of an external swarmd through its Unix socket")
	roadmap := flag.String("roadmap", "", "optional roadmap metadata (JSON) for daemon mode")
	step := flag.Duration("step", 12*time.Second, "demo mode: delay between synthetic journal events (0 freezes it)")
	export := flag.String("export", "", "write the synthetic, offline HTML demo to this file and exit")
	drv := flag.String("driver", "", "with -data: engine adapter executable (default: built-in simulator)")
	engineID := flag.String("engine-id", "", "with -data: stable backend/profile identity (default sim-v1 for the simulator)")
	workers := flag.Int("workers", 2, "with -data: maximum concurrent engine sessions")
	seedDemo := flag.Bool("seed-demo", false, "with -data: on an empty store, write a week of history and submit the English \"v2.0 launch\" programme, played by the built-in simulator and a scripted director")
	demoSpeed := flag.Float64("demo-speed", 1, "with -seed-demo: divide every scripted duration by this factor")
	demoSeed := flag.Int64("demo-seed", 2026, "with -seed-demo: seed of the synthetic history")
	workerTokens := flag.String("worker-tokens", os.Getenv("SWARM_CONSOLE_WORKER_TOKENS"), "with -data: file (defaults to SWARM_CONSOLE_WORKER_TOKENS) of \"name sha256:<hex>\" lines; enables remote workers under "+workerPrefix+" and the project driver \"remote\"")
	flag.Parse()
	workersSet := false
	flag.Visit(func(f *flag.Flag) { workersSet = workersSet || f.Name == "workers" })
	if *seedDemo && !workersSet {
		*workers = demo.Workers
	}
	if *demoSpeed <= 0 {
		return errors.New("-demo-speed must be positive")
	}
	if flag.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", flag.Arg(0))
	}
	if *export != "" {
		if *socket != "" || *roadmap != "" || *data != "" {
			return errors.New("the offline export takes only demonstration data")
		}
		return console.Export(*export)
	}
	if *data != "" && *socket != "" {
		return errors.New("-data and -daemon-socket are exclusive")
	}
	if *data == "" && (*drv != "" || *engineID != "" || *seedDemo || *workerTokens != "") {
		return errors.New("-driver, -engine-id, -seed-demo and -worker-tokens require -data")
	}
	var hub *remote.Hub
	if *workerTokens != "" {
		var err error
		if hub, err = remote.LoadTokens(*workerTokens); err != nil {
			return err
		}
	}
	var roadmapJSON []byte
	if *seedDemo {
		// The simulator runs as a child of this process and inherits the pacing.
		if err := os.Setenv(demo.Env, "1"); err != nil {
			return err
		}
		if err := os.Setenv(demo.SpeedEnv, strconv.FormatFloat(*demoSpeed, 'g', -1, 64)); err != nil {
			return err
		}
		if *roadmap == "" {
			roadmapJSON = demo.Roadmap()
		}
	}
	ln, loopback, err := listenConsole(*listen, *identityHeader)
	if err != nil {
		return err
	}
	defer ln.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	// One in-process ring holds the swarmd, driver and console lines for
	// the Log view.
	logs := logring.New(4000)
	daemonDone := make(chan error, 1)
	if *data != "" {
		state, err := filepath.Abs(*data)
		if err != nil {
			return err
		}
		if n := len(daemon.Socket(state)); n > 100 {
			return fmt.Errorf("data directory path too long for a Unix socket (%d bytes); use a shorter path", n)
		}
		cfg := daemon.Config{State: state, Driver: *drv, EngineID: *engineID, Workers: *workers, Poll: 500 * time.Millisecond, CallTimeout: 20 * time.Second, Log: logs}
		if hub != nil {
			cfg.Remote = hub
		}
		fresh := false
		// A store written before projects becomes the "demo" project here.
		project := swarm.ProjectDir(state, swarm.DefaultProject)
		if *seedDemo {
			cfg.DefaultTitle = swarm.LegacyTitle
		}
		if err := daemon.Prepare(state, cfg.DefaultTitle); err != nil {
			return err
		}
		if *seedDemo {
			cfg.StuckAfter = demo.StuckAfter(*demoSpeed)
			if *drv == "" && (*engineID == "" || *engineID == "sim-v1") {
				// The history is written before swarmd opens the store, so
				// it replays like any journal; a store with state gets none.
				if fresh = demo.Fresh(project); fresh {
					n, err := demo.Backfill(project, "sim-v1", *demoSeed, time.Now())
					if err != nil {
						return fmt.Errorf("seed demo history: %w", err)
					}
					fmt.Fprintf(os.Stderr, "seed-demo: %d finished missions of the past week written\n", n)
				}
			}
		}
		if cfg.Driver == "" {
			if cfg.Driver, err = os.Executable(); err != nil {
				return err
			}
			if cfg.EngineID == "" {
				cfg.EngineID = "sim-v1"
			}
		}
		if err := cfg.Validate(); err != nil {
			return err
		}
		ready := make(chan struct{})
		go func() { daemonDone <- daemon.Run(ctx, cfg, func(string) { close(ready) }) }()
		select {
		case <-ready:
		case err := <-daemonDone:
			return fmt.Errorf("swarmd: %w", err)
		}
		*socket = daemon.Socket(state)
		fmt.Fprintf(os.Stderr, "swarmd: %s\n", *socket)
		if *seedDemo {
			n := 0
			if fresh || demo.Fresh(project) {
				if n, err = demo.Seed(ctx, *socket); err != nil {
					cancel()
					<-daemonDone
					return fmt.Errorf("seed demo: %w", err)
				}
			}
			fmt.Fprintf(os.Stderr, "seed-demo: %d missions submitted\n", n)
			// The director plays the people around the swarm: approvals,
			// escalations and the missions a finding spawns.
			go demo.Direct(ctx, *socket, *demoSpeed, *drv == "" && cfg.EngineID == "sim-v1", func(level, mission, action, text string) {
				logs.Logf(level, "director", mission, action, "", "%s", text)
			})
		}
	}

	handler, err := console.Handler(console.Config{DaemonSocket: *socket, Roadmap: *roadmap, RoadmapJSON: roadmapJSON, Step: *step, LoopbackOnly: loopback, IdentityHeader: *identityHeader, Admins: *admins, Log: logs})
	if err != nil {
		return err
	}
	if hub != nil {
		// Workers authenticate with their own bearer token, never with the
		// console's identity header, so their routes sit beside the console.
		mux := http.NewServeMux()
		mux.Handle(workerPrefix+"/", http.StripPrefix(workerPrefix, hub.Handler()))
		mux.Handle("/", handler)
		handler = mux
	}
	fmt.Printf("http://%s\n", ln.Addr())
	consoleDone := make(chan error, 1)
	go func() { consoleDone <- console.Serve(ctx, ln, handler) }()
	select {
	case err = <-consoleDone:
		cancel()
		if *data != "" {
			if derr := <-daemonDone; err == nil {
				err = derr
			}
		}
	case err = <-daemonDone:
		cancel()
		if cerr := <-consoleDone; err == nil {
			err = cerr
		}
	}
	return err
}

func listenConsole(addr, identityHeader string) (net.Listener, bool, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, false, fmt.Errorf("listen address: %w", err)
	}
	loopback := console.Loopback(host)
	requireLoopback := errors.New("-identity-header requires a loopback -listen address")
	if identityHeader != "" && !loopback {
		return nil, false, requireLoopback
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, false, err
	}
	if identityHeader != "" && !ln.Addr().(*net.TCPAddr).IP.IsLoopback() {
		ln.Close()
		return nil, false, requireLoopback
	}
	return ln, loopback, nil
}
