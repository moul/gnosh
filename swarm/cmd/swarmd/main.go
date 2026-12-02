// Command swarmd orchestrates missions as DAGs of Gnosh sessions.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/daemon"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "swarmd:", err)
		os.Exit(1)
	}
}

func run() error {
	var cfg daemon.Config
	flag.StringVar(&cfg.State, "state", "", "private state directory (required)")
	flag.StringVar(&cfg.Driver, "driver", "", "headless engine adapter executable (required)")
	flag.StringVar(&cfg.EngineID, "engine-id", "", "stable backend/profile identity (required)")
	flag.StringVar(&cfg.Planner, "planner", "", "optional local planner executable (default: built-in planner)")
	flag.IntVar(&cfg.Workers, "workers", 2, "maximum concurrent engine sessions")
	flag.DurationVar(&cfg.Poll, "poll", 500*time.Millisecond, "engine reconciliation interval")
	flag.DurationVar(&cfg.CallTimeout, "driver-timeout", 20*time.Second, "timeout for one local driver call")
	flag.Parse()
	if flag.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", flag.Arg(0))
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return daemon.Run(ctx, cfg, nil)
}
