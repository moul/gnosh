// Command swarmreplay runs the shared mission failure drill on Linux.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func main() {
	check := flag.Bool("check", false, "verify saved evidence and console without starting guests")
	out := flag.String("out", "", "new run directory, or recorded evidence for -check")
	kernel := flag.String("kernel", "", "Linux guest kernel")
	initrd := flag.String("initrd", "", "guest initramfs")
	qemu := flag.String("qemu", "qemu-system-x86_64", "QEMU executable")
	swarmd := flag.String("swarmd", "", "optional native Swarm daemon executable")
	ttl := flag.Duration("lease", 8*time.Second, "daemon-clock duration of each grant")
	guest := flag.String("worker", "", "guest mode, with the coordinator base URL")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var err error
	switch {
	case *check:
		if *out == "" {
			*out = filepath.Join("testdata", "two-vms")
		}
		err = checkRun(*out, false)
	case *guest != "":
		err = runWorker(ctx, *guest)
	case *out != "" && *kernel != "" && *initrd != "":
		err = runBench(ctx, *qemu, *kernel, *initrd, *swarmd, *out, *ttl)
	default:
		flag.Usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "swarmreplay:", err)
		os.Exit(1)
	}
}
