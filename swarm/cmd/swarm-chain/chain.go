package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/chain"

	"github.com/gnolang/gno/gno.land/pkg/gnoclient"
	"github.com/gnolang/gno/gno.land/pkg/gnoland"
	"github.com/gnolang/gno/gno.land/pkg/integration"
	"github.com/gnolang/gno/gno.land/pkg/sdk/vm"
	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/bft/node"
	rpc "github.com/gnolang/gno/tm2/pkg/bft/rpc/client"
	ct "github.com/gnolang/gno/tm2/pkg/bft/rpc/core/types"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1"
	"github.com/gnolang/gno/tm2/pkg/std"
)

var transitionSource, realmSource = chain.TransitionSource, chain.RealmSource

const blockTarget = 200 * time.Millisecond
const leaseBlocks = 10

type network struct {
	Node                                *node.Node
	RPC                                 *rpc.RPCClient
	Endpoint, Realm, ChainID, Validator string
}

func startChain(ctx context.Context, gnoRoot, tmp string, keys [2]secp256k1.PrivKeySecp256k1) (*network, error) {
	cfg := integration.TestingMinimalNodeConfig(gnoRoot)
	cfg.StdlibDir = filepath.Join(gnoRoot, "gnovm", "stdlibs")
	cfg.TMConfig.SetRootDir(tmp)
	cfg.TMConfig.Consensus.CreateEmptyBlocks = true
	cfg.TMConfig.Consensus.TimeoutCommit = blockTarget
	owner := secp256k1.GenPrivKey()
	addr := owner.PubKey().Address()
	state := cfg.Genesis.AppState.(gnoland.GnoGenesisState)
	state.Balances = nil
	state.Auth.Params.UnrestrictedAddrs = nil
	for _, k := range []secp256k1.PrivKeySecp256k1{owner, keys[0], keys[1]} {
		state.Balances = append(state.Balances, gnoland.Balance{Address: k.PubKey().Address(), Amount: std.MustParseCoins("100000000000000ugnot")})
	}
	cfg.Genesis.AppState = state
	n, err := gnoland.NewInMemoryNode(slog.New(slog.DiscardHandler), cfg)
	if err != nil {
		return nil, err
	}
	if err = n.Start(); err != nil {
		return nil, err
	}
	failed := true
	defer func() {
		if failed {
			n.Stop()
		}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-n.Ready():
	}
	endpoint := n.Config().RPC.ListenAddress
	client, err := rpc.NewHTTPClient(endpoint)
	if err != nil {
		return nil, err
	}
	net := &network{n, client, endpoint, "gno.land/r/" + addr.String() + "/rules", cfg.Genesis.ChainID, crypto.PubKeyToBech32(cfg.PrivValidator.PubKey())}
	actors := fmt.Sprintf("package rules\nconst leaseBlocks = %d\nfunc allowed(addr string) bool { return addr == %q || addr == %q }\n", leaseBlocks, keys[0].PubKey().Address().String(), keys[1].PubKey().Address().String())
	msg := vm.NewMsgAddPackage(addr, net.Realm, []*std.MemFile{
		{Name: "state.gno", Body: transitionSource}, {Name: "coord.gno", Body: realmSource},
		{Name: "workers.gno", Body: actors}, {Name: "gnomod.toml", Body: fmt.Sprintf("module = %q\ngno = \"0.9\"\n", net.Realm)},
	})
	msg.Package.Sort()
	msg.MaxDeposit = std.MustParseCoins("100000000000ugnot")
	if _, err := broadcast(ctx, client, net.ChainID, owner, msg); err != nil {
		return nil, fmt.Errorf("deploy realm: %w", err)
	}
	failed = false
	return net, nil
}

func broadcast(ctx context.Context, rpcClient *rpc.RPCClient, chainID string, key secp256k1.PrivKeySecp256k1, msg std.Msg) (*ct.ResultBroadcastTxCommit, error) {
	client := gnoclient.Client{RPCClient: rpcClient}
	account, _, err := client.QueryAccount(key.PubKey().Address())
	if err != nil {
		return nil, err
	}
	tx := std.Tx{Msgs: []std.Msg{msg}, Fee: std.NewFee(1500000000, std.MustParseCoin("5000000ugnot"))}
	signBytes, err := tx.GetSignBytes(chainID, account.AccountNumber, account.Sequence)
	if err != nil {
		return nil, err
	}
	sig, err := key.Sign(signBytes)
	if err != nil {
		return nil, err
	}
	tx.Signatures = []std.Signature{{PubKey: key.PubKey(), Signature: sig}}
	data, err := amino.Marshal(tx)
	if err != nil {
		return nil, err
	}
	res, err := rpcClient.BroadcastTxCommit(ctx, data)
	if err != nil {
		return nil, err
	}
	if res.CheckTx.IsErr() {
		return nil, fmt.Errorf("CheckTx: %v %s", res.CheckTx.Error, res.CheckTx.Log)
	}
	if res.DeliverTx.IsErr() {
		return nil, fmt.Errorf("DeliverTx: %v %s", res.DeliverTx.Error, res.DeliverTx.Log)
	}
	return res, nil
}

func resultString(data []byte) (string, error) {
	s := strings.TrimSpace(string(data))
	if !strings.HasPrefix(s, "(") || !strings.HasSuffix(s, " string)") {
		return "", fmt.Errorf("unexpected Gno return %q", s)
	}
	return strconv.Unquote(strings.TrimSuffix(s[1:], " string)"))
}

func chainRequest(ctx context.Context, cfg workerConfig, rpcClient *rpc.RPCClient, key secp256k1.PrivKeySecp256k1, req request) (reply, error) {
	if req.Op == "view" {
		client := gnoclient.Client{RPCClient: rpcClient}
		view, _, err := client.Render(cfg.Realm, req.ID)
		if err != nil {
			return reply{}, err
		}
		// vm/qrender leaves the ABCI response height unset. Consensus status
		// carries the height used to decide when to attempt the next claim.
		current, err := rpcClient.Status(ctx, nil)
		if err != nil {
			return reply{}, err
		}
		return reply{Status: view, Height: current.SyncInfo.LatestBlockHeight}, nil
	}
	msg := vm.MsgCall{Caller: key.PubKey().Address(), PkgPath: cfg.Realm, MaxDeposit: std.MustParseCoins("100000000000ugnot")}
	switch req.Op {
	case "reserve":
		msg.Func, msg.Args = "Reserve", []string{req.ID}
	case "submit":
		msg.Func, msg.Args = "Submit", []string{req.ID, strconv.Itoa(req.Epoch), req.Digest}
	default:
		return reply{}, fmt.Errorf("unknown operation %q", req.Op)
	}
	res, err := broadcast(ctx, rpcClient, cfg.ChainID, key, msg)
	if err != nil {
		return reply{}, err
	}
	s, err := resultString(bytes.TrimSpace(res.DeliverTx.Data))
	return reply{Status: s, Height: res.Height, Tx: hex.EncodeToString(res.Hash)}, err
}
