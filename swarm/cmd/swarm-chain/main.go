// Command gnoshswarmchain replays and independently verifies a synthetic mission.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1"
)

func workerLabel(i int) string { return []string{"a", "b"}[i] }

func demo(args []string) error {
	fs := flag.NewFlagSet("demo", flag.ContinueOnError)
	out := fs.String("out", "", "new directory for the two operators' artifacts and signed witnesses")
	rounds := fs.Int("rounds", 5, "paired rounds (1-99)")
	root := fs.String("gno-root", "", "Gno v1.5.0 source directory; defaults to the current module dependency")
	runner := fs.String("runner", "", "optional off-chain executable: reads a JSON fixture on stdin and returns artifact bytes on stdout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *rounds < 1 || *rounds > 99 {
		return errors.New("expected 1-99 paired rounds")
	}
	if *root == "" {
		raw, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/gnolang/gno").Output()
		if err != nil {
			return fmt.Errorf("discover Gno stdlibs from module: %w", err)
		}
		*root = strings.TrimSpace(string(raw))
	}
	if *runner != "" {
		p, err := exec.LookPath(*runner)
		if err != nil {
			return err
		}
		*runner, err = filepath.Abs(p)
		if err != nil {
			return err
		}
	}
	var err error
	if *out == "" {
		*out, err = os.MkdirTemp("", "gnoshswarmchain-results-*")
	} else {
		err = os.Mkdir(*out, 0700)
	}
	if err != nil {
		return err
	}
	dir, err := filepath.Abs(*out)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "gnoshswarmchain-node-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(*rounds)*90*time.Second+time.Minute)
	defer cancel()
	keys := [2]secp256k1.PrivKeySecp256k1{secp256k1.GenPrivKey(), secp256k1.GenPrivKey()}
	net, err := startChain(ctx, *root, tmp, keys)
	if err != nil {
		return err
	}
	defer net.Node.Stop()

	trust := anchor{ChainID: net.ChainID, Validator: net.Validator, Realm: net.Realm}
	workers := map[string]string{}
	var daemonCfg, chainCfg [2]workerConfig
	for i, key := range keys {
		addr := key.PubKey().Address().String()
		trust.Workers[i] = addr
		var token [32]byte
		if _, err := rand.Read(token[:]); err != nil {
			return err
		}
		tok := hex.EncodeToString(token[:])
		workers[tok] = addr
		for _, backend := range []string{"daemon", "chain"} {
			p := filepath.Join(dir, backend, workerLabel(i))
			if err := os.MkdirAll(p, 0700); err != nil {
				return err
			}
			cfg := workerConfig{Backend: backend, Dir: p, Name: addr, Runner: *runner}
			if backend == "chain" {
				cfg.Endpoint, cfg.Realm, cfg.ChainID, cfg.Key = net.Endpoint, net.Realm, net.ChainID, key[:]
				chainCfg[i] = cfg
			} else {
				cfg.Token = tok
				daemonCfg[i] = cfg
			}
		}
	}
	raw, err := json.MarshalIndent(trust, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if err := os.WriteFile(filepath.Join(dir, "anchor.json"), raw, 0600); err != nil {
		return err
	}
	pin := digest(raw)
	fmt.Printf("Results %s\nTrust anchor SHA-256 %s\n", dir, pin)
	server := startDaemon(filepath.Join(tmp, "daemon.json"), workers)
	defer server.Close()
	for i := range daemonCfg {
		daemonCfg[i].Endpoint = server.URL
	}
	var trials []trial
	for round := 1; round <= *rounds; round++ {
		order := [][2]workerConfig{daemonCfg, chainCfg}
		if round%2 == 0 {
			order[0], order[1] = order[1], order[0]
		}
		for _, cfg := range order {
			t, err := runTrial(ctx, round, cfg)
			if err != nil {
				return fmt.Errorf("%s round %d: %w", cfg[0].Backend, round, err)
			}
			if t.Backend == "chain" {
				ev := evidence{Round: round}
				for _, s := range t.Samples {
					if s.Reply.Tx == "" {
						continue
					}
					w, err := net.witness(ctx, s.Reply.Height, s.Reply.Tx)
					if err != nil {
						return err
					}
					ev.Calls = append(ev.Calls, w)
				}
				b, err := amino.MarshalJSON(ev)
				if err != nil {
					return err
				}
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("round-%02d.proof.json", round)), b, 0600); err != nil {
					return err
				}
			}
			trials = append(trials, t)
			fmt.Printf("%s round %d: B canonical, A late, both readers agree\n", t.Backend, round)
		}
	}
	if err := writeCSV(dir, trials); err != nil {
		return err
	}
	if err := verifyBundle(dir, pin); err != nil {
		return err
	}
	fmt.Printf("Verified %d pairs. Offline: gnoshswarmchain verify -dir %q -anchor-sha %s\n", *rounds, dir, pin)
	return nil
}

func run() error {
	if len(os.Args) < 2 {
		return errors.New("usage: gnoshswarmchain demo|verify")
	}
	switch os.Args[1] {
	case "worker":
		return worker()
	case "demo":
		return demo(os.Args[2:])
	case "verify":
		fs := flag.NewFlagSet("verify", flag.ContinueOnError)
		dir := fs.String("dir", "", "evidence directory")
		pin := fs.String("anchor-sha", "", "independently obtained SHA-256 of anchor.json")
		if err := fs.Parse(os.Args[2:]); err != nil {
			return err
		}
		if *dir == "" || len(*pin) != 64 || fs.NArg() != 0 {
			return errors.New("verify requires -dir and -anchor-sha")
		}
		if err := verifyBundle(*dir, *pin); err != nil {
			return err
		}
		fmt.Println("Verified signed calls, outcomes, lease heights and off-chain artifacts.")
		return nil
	default:
		return errors.New("usage: gnoshswarmchain demo|verify")
	}
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
