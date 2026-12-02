package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	rpc "github.com/gnolang/gno/tm2/pkg/bft/rpc/client"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1"
	"github.com/gnosh-ai/gnosh/swarm/chain/rules"
)

type request struct {
	Op     string `json:"op"`
	ID     string `json:"id"`
	Epoch  int    `json:"epoch,omitempty"`
	Digest string `json:"digest,omitempty"`
}
type reply struct {
	Status string `json:"status"`
	Height int64  `json:"height,omitempty"`
	Tx     string `json:"tx,omitempty"`
	Error  string `json:"error,omitempty"`
}
type workerConfig struct {
	Backend, Endpoint, ChainID, Realm, Token, Name, Dir, Runner string
	Key                                                         []byte
}

func digest(b []byte) string {
	hash := sha256.Sum256(b)
	return hex.EncodeToString(hash[:])
}
func artifactName(id string, epoch int) string { return id + "-" + strconv.Itoa(epoch) + ".bin" }

// One child represents one operator. Only its coordinator requests cross the RPC boundary.
func worker() error {
	in := json.NewDecoder(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	var cfg workerConfig
	if err := in.Decode(&cfg); err != nil {
		return err
	}
	var client *rpc.RPCClient
	var key secp256k1.PrivKeySecp256k1
	if cfg.Backend == "chain" {
		if len(cfg.Key) != len(key) {
			return errors.New("invalid ephemeral key")
		}
		copy(key[:], cfg.Key)
		var err error
		client, err = rpc.NewHTTPClient(cfg.Endpoint)
		if err != nil {
			return err
		}
	}
	if err := out.Encode(reply{Status: "ready"}); err != nil {
		return err
	}
	for {
		var req request
		if err := in.Decode(&req); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		var res reply
		var err error
		switch {
		case !rules.Fingerprint(req.ID):
			res.Status = "invalid"
		case req.Op == "prepare":
			res, err = prepare(ctx, cfg, req)
		case req.Op == "recover":
			var body []byte
			body, err = os.ReadFile(filepath.Join(cfg.Dir, artifactName(req.ID, req.Epoch)))
			if err == nil {
				res.Status = digest(body)
			}
		case cfg.Backend == "chain":
			res, err = chainRequest(ctx, cfg, client, key, req)
		default:
			res, err = daemonRequest(ctx, cfg, req)
		}
		cancel()
		if err != nil {
			res.Error = err.Error()
		}
		if err := out.Encode(res); err != nil {
			return err
		}
	}
}

func prepare(ctx context.Context, cfg workerConfig, req request) (reply, error) {
	if req.Epoch < 1 {
		return reply{}, errors.New("invalid epoch")
	}
	input := struct {
		Action string `json:"action_sha256"`
		Worker string `json:"worker"`
		Epoch  int    `json:"epoch"`
	}{req.ID, cfg.Name, req.Epoch}
	body, err := json.Marshal(input)
	if err != nil {
		return reply{}, err
	}
	if cfg.Runner != "" {
		cmd := exec.CommandContext(ctx, cfg.Runner)
		cmd.Stdin = bytes.NewReader(body)
		cmd.Dir = cfg.Dir
		cmd.Stderr = os.Stderr
		body, err = cmd.Output()
		if err != nil {
			return reply{}, err
		}
	} else {
		body = append(body, '\n')
	}
	if len(body) == 0 || len(body) > 1<<20 {
		return reply{}, errors.New("expected 1 byte to 1 MiB of off-chain evidence")
	}
	if err := durableWrite(filepath.Join(cfg.Dir, artifactName(req.ID, req.Epoch)), body); err != nil {
		return reply{}, err
	}
	return reply{Status: digest(body)}, nil
}

type process struct {
	cmd     *exec.Cmd
	input   io.WriteCloser
	enc     *json.Encoder
	dec     *json.Decoder
	stopped bool
}

func startWorker(ctx context.Context, cfg workerConfig) (*process, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, exe, "worker")
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &process{cmd: cmd, input: stdin, enc: json.NewEncoder(stdin), dec: json.NewDecoder(stdout)}
	if err = p.enc.Encode(cfg); err == nil {
		var r reply
		if err = p.dec.Decode(&r); err == nil && r.Status != "ready" {
			err = errors.New("worker failed its handshake")
		}
	}
	if err != nil {
		p.cut()
		return nil, err
	}
	return p, nil
}
func (p *process) cut() error {
	if p.stopped {
		return nil
	}
	if err := p.cmd.Process.Kill(); err != nil {
		return err
	}
	p.stopped = true
	p.input.Close()
	err := p.cmd.Wait()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ProcessState.ExitCode() == -1 {
		return nil
	}
	return fmt.Errorf("expected killed worker, got %v", err)
}
func (p *process) close() {
	if !p.stopped {
		p.input.Close()
		p.cmd.Wait()
		p.stopped = true
	}
}
func (p *process) call(q request) (reply, error) {
	if err := p.enc.Encode(q); err != nil {
		return reply{}, err
	}
	var r reply
	if err := p.dec.Decode(&r); err != nil {
		return r, err
	}
	if r.Error != "" {
		return r, errors.New(r.Error)
	}
	return r, nil
}
