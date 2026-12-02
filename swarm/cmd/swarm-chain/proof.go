package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"time"

	"github.com/gnolang/gno/gno.land/pkg/sdk/vm"
	"github.com/gnolang/gno/tm2/pkg/amino"
	bft "github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/merkle"
	"github.com/gnolang/gno/tm2/pkg/std"
)

type anchor struct {
	ChainID   string    `json:"chain_id"`
	Validator string    `json:"validator"`
	Realm     string    `json:"realm"`
	Workers   [2]string `json:"workers"`
}

type witness struct {
	Block      bft.SignedHeader
	Next       bft.SignedHeader
	Tx         bft.TxProof
	Result     bft.ABCIResult
	ResultPath merkle.SimpleProof
}
type evidence struct {
	Round int
	Calls []witness
}

func (n *network) witness(ctx context.Context, h int64, txHash string) (witness, error) {
	var w witness
	next := h + 1
	for {
		status, err := n.RPC.Status(ctx, nil)
		if err != nil {
			return w, err
		}
		if status.SyncInfo.LatestBlockHeight >= next {
			break
		}
		select {
		case <-ctx.Done():
			return w, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	block, err := n.RPC.Block(ctx, &h)
	if err != nil {
		return w, err
	}
	results, err := n.RPC.BlockResults(ctx, &h)
	if err != nil {
		return w, err
	}
	curr, err := n.RPC.Commit(ctx, &h)
	if err != nil {
		return w, err
	}
	following, err := n.RPC.Commit(ctx, &next)
	if err != nil {
		return w, err
	}
	txs := block.Block.Data.Txs
	ordered := bft.NewResults(results.Results.DeliverTxs)
	for i, tx := range txs {
		if hex.EncodeToString(tx.Hash()) != txHash {
			continue
		}
		if i >= len(ordered) {
			return w, errors.New("transaction result missing")
		}
		return witness{curr.SignedHeader, following.SignedHeader, txs.Proof(i), ordered[i], ordered.ProveResult(i)}, nil
	}
	return w, fmt.Errorf("transaction %s absent at height %d", txHash, h)
}

func verifyCall(a anchor, w witness) (vm.MsgCall, string, error) {
	var msg vm.MsgCall
	key, err := crypto.PubKeyFromBech32(a.Validator)
	if err != nil {
		return msg, "", err
	}
	set := bft.NewValidatorSet([]*bft.Validator{bft.NewValidator(key, 10)})
	for _, header := range []bft.SignedHeader{w.Block, w.Next} {
		if err := header.ValidateBasic(a.ChainID); err != nil {
			return msg, "", err
		}
		if !bytes.Equal(header.ValidatorsHash, set.Hash()) {
			return msg, "", errors.New("unexpected validator set")
		}
		if err := set.VerifyCommit(a.ChainID, header.Commit.BlockID, header.Height, header.Commit); err != nil {
			return msg, "", err
		}
	}
	if w.Next.Height != w.Block.Height+1 || !w.Next.LastBlockID.Equals(w.Block.Commit.BlockID) {
		return msg, "", errors.New("disconnected result header")
	}
	if err := w.Tx.Validate(w.Block.DataHash); err != nil {
		return msg, "", err
	}
	if w.Tx.Proof.Index != w.ResultPath.Index || w.Tx.Proof.Total != w.ResultPath.Total || int64(w.Tx.Proof.Total) != w.Block.NumTxs {
		return msg, "", errors.New("result position mismatch")
	}
	if err := w.ResultPath.Verify(w.Next.LastResultsHash, w.Result.Bytes()); err != nil {
		return msg, "", err
	}
	if w.Result.Error != nil {
		return msg, "", errors.New("transaction did not execute successfully")
	}
	var tx std.Tx
	if err := amino.Unmarshal(w.Tx.Data, &tx); err != nil {
		return msg, "", err
	}
	if len(tx.Msgs) != 1 || len(tx.Signatures) != 1 {
		return msg, "", errors.New("expected one signed call")
	}
	msg, ok := tx.Msgs[0].(vm.MsgCall)
	if !ok || msg.PkgPath != a.Realm || tx.Signatures[0].PubKey == nil || tx.Signatures[0].PubKey.Address() != msg.Caller {
		return msg, "", errors.New("unexpected signed realm call")
	}
	status, err := resultString(w.Result.Data)
	return msg, status, err
}

func verifyRound(a anchor, ev evidence, dir string) error {
	id := actionID(ev.Round)
	hashes := [2]string{}
	for i := range hashes {
		b, err := os.ReadFile(filepath.Join(dir, "chain", workerLabel(i), artifactName(id, i+1)))
		if err != nil {
			return err
		}
		hashes[i] = digest(b)
	}
	specs := steps(id, hashes)
	if len(ev.Calls) != len(specs) {
		return fmt.Errorf("expected %d receipts, got %d", len(specs), len(ev.Calls))
	}
	var previous, first, second int64
	for i, w := range ev.Calls {
		s := specs[i]
		msg, decision, err := verifyCall(a, w)
		if err != nil {
			return fmt.Errorf("%s: %w", s.Name, err)
		}
		args := []string{id}
		fn := "Reserve"
		if s.Req.Op == "submit" {
			fn = "Submit"
			args = append(args, strconv.Itoa(s.Req.Epoch), s.Req.Digest)
		}
		if msg.Caller.String() != a.Workers[s.Actor] || msg.Func != fn || !reflect.DeepEqual(msg.Args, args) || decision != s.Expect || w.Block.Height <= previous {
			return fmt.Errorf("%s: call, signer, height or decision mismatch", s.Name)
		}
		h := w.Block.Height
		switch s.Name {
		case "reserve":
			first = h
		case "busy":
			if h >= first+leaseBlocks {
				return errors.New("busy after expiry")
			}
		case "reclaim":
			second = h
			if h < first+leaseBlocks {
				return errors.New("early takeover")
			}
		case "publish":
			if h >= second+leaseBlocks {
				return errors.New("accepted after expiry")
			}
		}
		previous = h
	}
	return nil
}

func verifyBundle(dir, pin string) error {
	b, err := os.ReadFile(filepath.Join(dir, "anchor.json"))
	if err != nil {
		return err
	}
	if digest(b) != pin {
		return errors.New("anchor SHA-256 differs from the trusted pin")
	}
	var a anchor
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	files, err := filepath.Glob(filepath.Join(dir, "round-*.proof.json"))
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return errors.New("no proof bundle")
	}
	for i, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		var e evidence
		if err := amino.UnmarshalJSON(raw, &e); err != nil {
			return err
		}
		if e.Round != i+1 {
			return errors.New("round numbering mismatch")
		}
		if err := verifyRound(a, e, dir); err != nil {
			return fmt.Errorf("round %d: %w", e.Round, err)
		}
	}
	return nil
}
