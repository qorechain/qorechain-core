package keeper

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"

	qpqc "github.com/qorechain/qorechain-pqc/go"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

func newKEMPub(t *testing.T) []byte {
	t.Helper()
	pub, _, err := qpqc.MLKEM1024.Keygen()
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

// kemAccount is an account holding a usable signature key.
func kemAccount(t *testing.T, ctx sdk.Context, k Keeper, b byte) (string, sdk.AccAddress) {
	t.Helper()
	addr := sdk.AccAddress(bytes.Repeat([]byte{b}, 20))
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: addr.String(), PublicKey: newMLDSAKey(t, k).pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
		t.Fatal(err)
	}
	return addr.String(), addr
}

// Below the plan height both messages refuse and write nothing: a block below
// it must execute as the binary that produced it did.
func TestKEMRegistryWaitsForTheFeature(t *testing.T) {
	ctx, k := integrityKeeper(t)
	s := NewMsgServer(k)
	sender, addr := kemAccount(t, ctx, k, 0x71)
	_, err := s.RegisterKEMKey(ctx, &types.MsgRegisterKEMKey{Sender: sender, AlgorithmID: types.AlgorithmMLKEM1024, PublicKey: newKEMPub(t)})
	if !errors.Is(err, types.ErrKEMRegistryNotEnabled) {
		t.Fatalf("registration below the switch: %v", err)
	}
	if _, found := k.GetKEMKey(ctx, addr); found {
		t.Fatal("a key was stored below the switch")
	}
	if _, err := s.RemoveKEMKey(ctx, &types.MsgRemoveKEMKey{Sender: sender}); !errors.Is(err, types.ErrKEMRegistryNotEnabled) {
		t.Fatalf("removal below the switch: %v", err)
	}
}

func TestKEMRegistryRegisterReplaceRemove(t *testing.T) {
	ctx, k := integrityKeeper(t, types.FeaturePQCKEMRegistry)
	s := NewMsgServer(k)
	q := NewQueryServer(k)
	sender, addr := kemAccount(t, ctx, k, 0x72)

	pub := newKEMPub(t)
	res, err := s.RegisterKEMKey(ctx, &types.MsgRegisterKEMKey{Sender: sender, AlgorithmID: types.AlgorithmMLKEM1024, PublicKey: pub})
	if err != nil {
		t.Fatal(err)
	}
	if res.Replaced {
		t.Fatal("a first registration reported a replacement")
	}
	var sawEvent bool
	for _, e := range ctx.EventManager().Events() {
		if e.Type == "pqc_kem_key_registered" {
			sawEvent = true
		}
	}
	if !sawEvent {
		t.Fatal("no pqc_kem_key_registered event")
	}

	// The query answers by bech32 and by 0x.
	for _, a := range []string{sender, common.BytesToAddress(addr).Hex()} {
		got, err := q.KEMKey(ctx, &types.QueryKEMKeyRequest{Address: a})
		if err != nil {
			t.Fatal(err)
		}
		if !got.Found || !bytes.Equal(got.Key.PublicKey, pub) || got.Key.AlgorithmName != "mlkem1024" ||
			got.Key.Address != sender || got.Key.RegisteredHeight != ctx.BlockHeight() {
			t.Fatalf("query by %s: %+v", a, got)
		}
	}

	// The same key again can only waste the fee.
	if _, err := s.RegisterKEMKey(ctx, &types.MsgRegisterKEMKey{Sender: sender, AlgorithmID: types.AlgorithmMLKEM1024, PublicKey: pub}); !errors.Is(err, types.ErrKEMKeyUnchanged) {
		t.Fatalf("re-registering the same key: %v", err)
	}

	// Another key replaces it.
	ctx = ctx.WithBlockHeight(ctx.BlockHeight() + 10)
	pub2 := newKEMPub(t)
	res, err = s.RegisterKEMKey(ctx, &types.MsgRegisterKEMKey{Sender: sender, AlgorithmID: types.AlgorithmMLKEM1024, PublicKey: pub2})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Replaced {
		t.Fatal("a replacement was not reported")
	}
	info, _ := k.GetKEMKey(ctx, addr)
	if !bytes.Equal(info.PublicKey, pub2) || info.RegisteredHeight != ctx.BlockHeight() {
		t.Fatalf("after replacement: %+v", info)
	}

	// Removal, then nothing to remove.
	if _, err := s.RemoveKEMKey(ctx, &types.MsgRemoveKEMKey{Sender: sender}); err != nil {
		t.Fatal(err)
	}
	if got, _ := q.KEMKey(ctx, &types.QueryKEMKeyRequest{Address: sender}); got.Found {
		t.Fatal("the key is still published after removal")
	}
	if _, err := s.RemoveKEMKey(ctx, &types.MsgRemoveKEMKey{Sender: sender}); !errors.Is(err, types.ErrKEMKeyNotFound) {
		t.Fatalf("second removal: %v", err)
	}
	if _, err := q.KEMKey(ctx, &types.QueryKEMKeyRequest{Address: "nonsense"}); err == nil {
		t.Fatal("a bad address was answered")
	}
}

func TestKEMRegistryRefusals(t *testing.T) {
	ctx, k := integrityKeeper(t, types.FeaturePQCKEMRegistry)
	s := NewMsgServer(k)
	pub := newKEMPub(t)

	// No signature key, and a record that holds none.
	keyless := sdk.AccAddress(bytes.Repeat([]byte{0x73}, 20)).String()
	if _, err := s.RegisterKEMKey(ctx, &types.MsgRegisterKEMKey{Sender: keyless, AlgorithmID: types.AlgorithmMLKEM1024, PublicKey: pub}); !errors.Is(err, types.ErrKEMNeedsSignatureKey) {
		t.Fatalf("keyless sender: %v", err)
	}
	locked := sdk.AccAddress(bytes.Repeat([]byte{0x74}, 20)).String()
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: locked, KeyType: types.KeyTypeClassicalOnly}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterKEMKey(ctx, &types.MsgRegisterKEMKey{Sender: locked, AlgorithmID: types.AlgorithmMLKEM1024, PublicKey: pub}); !errors.Is(err, types.ErrKEMNeedsSignatureKey) {
		t.Fatalf("record without a key: %v", err)
	}
	if _, err := s.RemoveKEMKey(ctx, &types.MsgRemoveKEMKey{Sender: keyless}); !errors.Is(err, types.ErrKEMNeedsSignatureKey) {
		t.Fatalf("keyless removal: %v", err)
	}

	sender, _ := kemAccount(t, ctx, k, 0x75)
	// The stateless rules hold in the handler too (nested dispatch skips
	// ValidateBasic): a key that fails the FIPS 203 check, and a signature
	// algorithm.
	bad := append([]byte{}, pub...)
	bad[0], bad[1] = 0xff, bad[1]|0x0f
	if _, err := s.RegisterKEMKey(ctx, &types.MsgRegisterKEMKey{Sender: sender, AlgorithmID: types.AlgorithmMLKEM1024, PublicKey: bad}); !errors.Is(err, types.ErrInvalidKEMKey) {
		t.Fatalf("unreduced key: %v", err)
	}
	if _, err := s.RegisterKEMKey(ctx, &types.MsgRegisterKEMKey{Sender: sender, AlgorithmID: types.AlgorithmDilithium5, PublicKey: make([]byte, 2592)}); !errors.Is(err, types.ErrInvalidAlgorithm) {
		t.Fatalf("signature algorithm: %v", err)
	}

	// Algorithms governance added: the registry decides.
	gsig := types.DefaultDilithium5Info()
	gsig.ID, gsig.Name = 9, "gov-signature"
	gkem := types.DefaultMLKEM1024Info()
	gkem.ID, gkem.Name, gkem.PublicKeySize = 10, "gov-kem", 1184
	for _, a := range []types.AlgorithmInfo{gsig, gkem} {
		if err := k.RegisterAlgorithm(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.RegisterKEMKey(ctx, &types.MsgRegisterKEMKey{Sender: sender, AlgorithmID: 9, PublicKey: make([]byte, 2592)}); !errors.Is(err, types.ErrInvalidAlgorithm) {
		t.Fatalf("governance signature algorithm: %v", err)
	}
	if _, err := s.RegisterKEMKey(ctx, &types.MsgRegisterKEMKey{Sender: sender, AlgorithmID: 10, PublicKey: make([]byte, 1000)}); !errors.Is(err, types.ErrInvalidKEMKey) {
		t.Fatalf("wrong size for the registry: %v", err)
	}
	if _, err := s.RegisterKEMKey(ctx, &types.MsgRegisterKEMKey{Sender: sender, AlgorithmID: 10, PublicKey: bytes.Repeat([]byte{1}, 1184)}); err != nil {
		t.Fatalf("a key of a governance-added KEM was refused: %v", err)
	}
	if _, err := s.RegisterKEMKey(ctx, &types.MsgRegisterKEMKey{Sender: sender, AlgorithmID: 11, PublicKey: make([]byte, 1184)}); err == nil {
		t.Fatal("an unknown algorithm was accepted")
	}

	// A KEM that is not active.
	if err := k.UpdateAlgorithmStatus(ctx, types.AlgorithmMLKEM1024, types.StatusDisabled); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterKEMKey(ctx, &types.MsgRegisterKEMKey{Sender: sender, AlgorithmID: types.AlgorithmMLKEM1024, PublicKey: pub}); !errors.Is(err, types.ErrAlgorithmNotActive) {
		t.Fatalf("disabled algorithm: %v", err)
	}
}

// An export carries the published keys and an import restores them. An
// export with none omits the field, so it is byte-identical to one taken
// before the registry existed.
func TestGenesisCarriesKEMKeys(t *testing.T) {
	ctx, k := integrityKeeper(t, types.FeaturePQCKEMRegistry)
	bz, err := json.Marshal(k.ExportGenesis(ctx))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(bz, []byte("kem_keys")) {
		t.Fatal("an export with no KEM key carries the field")
	}

	sender, addr := kemAccount(t, ctx, k, 0x76)
	pub := newKEMPub(t)
	if _, err := NewMsgServer(k).RegisterKEMKey(ctx, &types.MsgRegisterKEMKey{Sender: sender, AlgorithmID: types.AlgorithmMLKEM1024, PublicKey: pub}); err != nil {
		t.Fatal(err)
	}
	gs := k.ExportGenesis(ctx)
	if len(gs.KEMKeys) != 1 {
		t.Fatalf("export has %d KEM keys", len(gs.KEMKeys))
	}
	if err := gs.Validate(); err != nil {
		t.Fatalf("the export does not validate: %v", err)
	}
	ctx2, k2 := setupKeeper(t)
	k2.InitGenesis(ctx2, *gs)
	got, found := k2.GetKEMKey(ctx2, addr)
	if !found || !bytes.Equal(got.PublicKey, pub) {
		t.Fatal("the imported chain lost the KEM key")
	}
}

// Below the switch the handler's order of
// refusals is unchanged (an unknown account says so first); from it the size
// rule comes first, as ValidateBasic would put it, also for dispatch paths
// that skip the ante.
func TestRotationKeySizeRuleInTheHandler(t *testing.T) {
	for _, on := range []bool{false, true} {
		var feats []string
		if on {
			feats = []string{types.FeaturePQCRotateKeySizeCheck}
		}
		ctx, k := integrityKeeper(t, feats...)
		s := NewMsgServer(k)
		msg := &types.MsgRotatePQCKey{Sender: integrityAddr(0x77), OldPublicKey: make([]byte, 2592),
			NewPublicKey: make([]byte, 100), OldSignature: []byte{1}, NewSignature: []byte{1}}
		err := s.rotatePQCKeyImpl(ctx, msg)
		if on && !errors.Is(err, types.ErrInvalidKeyLength) {
			t.Fatalf("switch on: %v", err)
		}
		if !on && !errors.Is(err, types.ErrAccountNotFound) {
			t.Fatalf("switch off: the historical first refusal changed: %v", err)
		}

		// The reporter's case on a keyed account: refused either way, with
		// the same code, and the stored key is untouched.
		key := newMLDSAKey(t, k)
		sender := integrityAddr(0x78)
		if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: sender, PublicKey: key.pub,
			AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
			t.Fatal(err)
		}
		msg = &types.MsgRotatePQCKey{Sender: sender, OldPublicKey: key.pub, NewPublicKey: make([]byte, 100),
			OldSignature: []byte{1}, NewSignature: []byte{1}}
		if err := s.rotatePQCKeyImpl(ctx, msg); !errors.Is(err, types.ErrInvalidKeyLength) {
			t.Fatalf("switch=%v: mis-sized rotation: %v", on, err)
		}
		acct, _ := k.GetPQCAccount(ctx, sender)
		if !bytes.Equal(acct.PublicKey, key.pub) {
			t.Fatal("a refused rotation changed the stored key")
		}
	}
}
