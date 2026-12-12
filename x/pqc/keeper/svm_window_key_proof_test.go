package keeper

import (
	"bytes"
	"crypto/ed25519"
	"testing"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// Svm_key_proof signs only
// (chain id, sender, key). It carries no nonce, no window parameters and no
// validity, so one proof, once given, lets the sender bind the key again
// after every close, for ever (each window lasts up to the EVM window
// maximum; the sender reopens at will). While bound, the key's signatures act
// only as the sender's account, so the key holder can no longer spend what
// sits in the key's own Solana account (credits to it keep arriving there),
// nor bind the key to any other account. The holder has no way to revoke the
// proof: only the sender closes a window.
//
// A fix must refuse the same proof after the window it opened is closed
// (a per-key nonce, or the open height/expiry, in the signed bytes). This
// test FAILS while the closed window's proof opens a new one.
func TestKeyProofReplaysAfterClose(t *testing.T) {
	addr := windowAddr()
	ctx, k, s := svmWindowEnv(t, addr)
	enable(t, ctx, k, types.FeaturePQCSVMWindowKeyProof)
	priv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x5A}, ed25519.SeedSize))
	pub := priv.Public().(ed25519.PublicKey)
	var pk [32]byte
	copy(pk[:], pub)
	proof := ed25519.Sign(priv, types.SVMWindowKeyProofSignBytes(ctx.ChainID(), addr.String(), pk, 0))

	m := openSVM(addr, pub)
	m.SVMKeyProof = proof
	if _, err := s.OpenSVMWindow(ctx, m); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CloseSVMWindow(ctx, &types.MsgCloseSVMWindow{Sender: addr.String()}); err != nil {
		t.Fatal(err)
	}
	// Much later, without the key holder.
	ctx = ctx.WithBlockHeight(ctx.BlockHeight() + 1_000_000)
	again := openSVM(addr, pub)
	again.SVMKeyProof = proof
	if _, err := s.OpenSVMWindow(ctx, again); err == nil {
		t.Fatal("the proof of a closed window bound the key again, a million blocks later, without its holder")
	}
	// The holder's fresh proof (the key's next count) opens it; the count is
	// exported with the windows.
	if n := k.SVMWindowKeyNonce(ctx, pk); n != 1 {
		t.Fatalf("key nonce %d after one window, want 1", n)
	}
	again.SVMKeyProof = ed25519.Sign(priv, types.SVMWindowKeyProofSignBytes(ctx.ChainID(), addr.String(), pk, 1))
	if _, err := s.OpenSVMWindow(ctx, again); err != nil {
		t.Fatalf("the holder's fresh proof: %v", err)
	}
	gs := k.ExportGenesis(ctx)
	if len(gs.SVMWindowKeyNonces) != 1 || gs.SVMWindowKeyNonces[0].Nonce != 2 {
		t.Fatalf("exported key nonces %+v, want one at 2", gs.SVMWindowKeyNonces)
	}
	def := types.DefaultGenesisState()
	def.SVMWindowKeyNonces = gs.SVMWindowKeyNonces
	if err := def.Validate(); err != nil {
		t.Fatalf("exported key nonces: %v", err)
	}
	def.SVMWindowKeyNonces = append(def.SVMWindowKeyNonces, def.SVMWindowKeyNonces[0])
	if err := def.Validate(); err == nil {
		t.Fatal("a duplicate key nonce passed genesis validation")
	}
}
