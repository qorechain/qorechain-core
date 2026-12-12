package keeper

import (
	"bytes"
	"crypto/ed25519"
	"strings"
	"testing"

	svmtypes "github.com/qorechain/qorechain-core/x/svm/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// The window-proof nonce could not be
// read by clients (no query returned it), and a proof over the wrong nonce
// was refused without naming the one expected. Query/SVMWindowKeyProof
// returns the nonce and the exact sign bytes; the window queries report the
// next nonce of the bound key; the refusal names expected_nonce.
func TestKeyProofNonceReadable(t *testing.T) {
	addr := windowAddr()
	ctx, k, s := svmWindowEnv(t, addr)
	enable(t, ctx, k, types.FeaturePQCSVMWindowKeyProof)
	priv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x4B}, ed25519.SeedSize))
	pub := priv.Public().(ed25519.PublicKey)
	var pk [32]byte
	copy(pk[:], pub)
	q := NewQueryServer(k)
	key := svmtypes.Base58Encode(pk)
	for n := uint64(0); n < 3; n++ {
		res, err := q.SVMWindowKeyProof(ctx, &types.QuerySVMWindowKeyProofRequest{SvmPubkey: key, Sender: addr.String()})
		if err != nil {
			t.Fatal(err)
		}
		want := string(types.SVMWindowKeyProofSignBytes(ctx.ChainID(), addr.String(), pk, n))
		if res.Nonce != n || res.SignBytes != want || !res.KeyProofRequired || res.ChainId != ctx.ChainID() {
			t.Fatalf("window %d: query %+v, want nonce %d and %q", n, res, n, want)
		}
		// A proof over the wrong nonce names the expected one.
		m := openSVM(addr, pub)
		m.SVMKeyProof = ed25519.Sign(priv, types.SVMWindowKeyProofSignBytes(ctx.ChainID(), addr.String(), pk, n+5))
		if _, err := s.OpenSVMWindow(ctx, m); err == nil || !strings.Contains(err.Error(), "expected_nonce=") ||
			!strings.Contains(err.Error(), "expected_nonce="+itoa(n)) {
			t.Fatalf("window %d: wrong-nonce refusal %v", n, err)
		}
		// The proof the query described opens the window.
		m.SVMKeyProof = ed25519.Sign(priv, []byte(res.SignBytes))
		if _, err := s.OpenSVMWindow(ctx, m); err != nil {
			t.Fatalf("window %d: the queried sign bytes: %v", n, err)
		}
		w, err := q.SVMWindow(ctx, &types.QuerySVMWindowRequest{Address: addr.String()})
		if err != nil || w.KeyProofNonce != n+1 {
			t.Fatalf("window %d: svm-window reports key_proof_nonce %d (%v), want %d", n, w.KeyProofNonce, err, n+1)
		}
		if _, err := s.CloseSVMWindow(ctx, &types.MsgCloseSVMWindow{Sender: addr.String()}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := q.SVMWindowKeyProof(ctx, &types.QuerySVMWindowKeyProofRequest{SvmPubkey: "not-base58-0OIl"}); err == nil {
		t.Fatal("an invalid key was answered")
	}
	if res, err := q.SVMWindowKeyProof(ctx, &types.QuerySVMWindowKeyProofRequest{SvmPubkey: key}); err != nil || res.SignBytes != "" {
		t.Fatalf("without a sender: %+v %v", res, err)
	}
}

func itoa(n uint64) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}
