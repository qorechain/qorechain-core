package pqc

import (
	"bytes"
	"errors"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	gogoany "github.com/cosmos/gogoproto/types/any"

	qpqc "github.com/qorechain/qorechain-pqc/go"

	"github.com/qorechain/qorechain-core/x/pqc/ffi"
	"github.com/qorechain/qorechain-core/x/pqc/types"
)

func kemMsg(t *testing.T, addr string) *types.MsgRegisterKEMKey {
	t.Helper()
	pub, _, err := qpqc.MLKEM1024.Keygen()
	if err != nil {
		t.Fatal(err)
	}
	return &types.MsgRegisterKEMKey{Sender: addr, AlgorithmID: types.AlgorithmMLKEM1024, PublicKey: pub}
}

func setHybridMode(t *testing.T, ctx sdk.Context, k interface {
	GetParams(sdk.Context) types.Params
	SetParams(sdk.Context, types.Params) error
}, m types.HybridSignatureMode) {
	t.Helper()
	p := k.GetParams(ctx)
	p.HybridSignatureMode = m
	if err := k.SetParams(ctx, p); err != nil {
		t.Fatal(err)
	}
}

// The KEM key messages need the account's hybrid signature in every hybrid
// mode, from the registry switch on; the mempool refuses them before it.
func TestKEMKeyMessagesNeedTheHybridSignature(t *testing.T) {
	signer := bytes.Repeat([]byte{0x41}, 20)
	addr := sdk.AccAddress(signer).String()
	keyed := types.PQCAccountInfo{Address: addr, PublicKey: bytes.Repeat([]byte{9}, 2592),
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}
	reg := kemMsg(t, addr)
	rm := &types.MsgRemoveKEMKey{Sender: addr}
	on := []string{types.FeaturePQCKEMRegistry}

	cases := []struct {
		name     string
		msg      sdk.Msg
		keyed    bool
		mode     types.HybridSignatureMode
		features []string
		checkTx  bool
		want     error // nil = admitted to the next decorator
	}{
		{"keyed, classical, optional mode, switch on", reg, true, types.HybridOptional, on, false, types.ErrPQCMaintenanceNeedsHybrid},
		{"keyed, classical removal, optional mode, switch on", rm, true, types.HybridOptional, on, false, types.ErrPQCMaintenanceNeedsHybrid},
		{"keyed, classical, required mode, switch on", reg, true, types.HybridRequired, on, false, types.ErrPQCMaintenanceNeedsHybrid},
		{"keyless, optional mode, switch on", reg, false, types.HybridOptional, on, false, types.ErrKEMNeedsSignatureKey},
		{"keyless, required mode, switch on", reg, false, types.HybridRequired, on, false, types.ErrKEMNeedsSignatureKey},
		{"keyed, disabled mode, switch on", reg, true, types.HybridDisabled, on, false, types.ErrPQCMaintenanceNeedsHybrid},
		// Below the switch the ante judges the message as before (the
		// handler refuses it); the mempool refuses it without the fee.
		{"keyed, classical, optional mode, below switch", reg, true, types.HybridOptional, nil, false, nil},
		{"keyed, mempool before switch", reg, true, types.HybridOptional, nil, true, types.ErrKEMRegistryNotEnabled},
		{"keyed removal, mempool before switch", rm, true, types.HybridOptional, nil, true, types.ErrKEMRegistryNotEnabled},
	}
	for _, c := range cases {
		ctx, k := anteKeeper(t, c.features...)
		setHybridMode(t, ctx, k, c.mode)
		if c.keyed {
			if err := k.SetPQCAccount(ctx, keyed); err != nil {
				t.Fatal(err)
			}
		}
		ran, err := runHybrid(ctx.WithIsCheckTx(c.checkTx), k, anteTx{msgs: []sdk.Msg{c.msg}, signers: [][]byte{signer}})
		if c.want == nil {
			if !ran {
				t.Errorf("%s: refused: %v", c.name, err)
			}
			continue
		}
		if ran || !errors.Is(err, c.want) {
			t.Errorf("%s: admitted=%v err=%v, want %v", c.name, ran, err, c.want)
		}
	}
}

// A KEM registration carrying the account's valid hybrid signature is
// admitted; one with a signature that does not verify is refused by the
// verification itself.
func TestKEMKeyRegistrationWithTheHybridSignature(t *testing.T) {
	ctx, k := anteKeeper(t, types.FeaturePQCKEMRegistry, types.FeaturePQCSignBytesV2)
	client := ffi.NewFFIClient()
	pub, sk, err := client.Keygen(types.AlgorithmDilithium5)
	if err != nil {
		t.Fatal(err)
	}
	signer := bytes.Repeat([]byte{0x42}, 20)
	addr := sdk.AccAddress(signer).String()
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: addr, PublicKey: pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
		t.Fatal(err)
	}
	msg := kemMsg(t, addr)

	build := func(valid bool) (sdk.Context, anteTx) {
		msgAny, err := gogoany.NewAnyWithCacheWithValue(msg)
		if err != nil {
			t.Fatal(err)
		}
		body := &txtypes.TxBody{Messages: []*gogoany.Any{msgAny}}
		b0, err := body.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		auth := []byte("auth-info")
		sig, err := client.Sign(types.AlgorithmDilithium5, sk, types.HybridSignBytes(ctx.ChainID(), b0, auth))
		if err != nil {
			t.Fatal(err)
		}
		if !valid {
			sig[10] ^= 0xff
		}
		hs := types.PQCHybridSignature{AlgorithmID: types.AlgorithmDilithium5, PQCSignature: sig}
		raw, err := hs.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		ext := &gogoany.Any{TypeUrl: types.HybridSigTypeURL, Value: raw}
		body.ExtensionOptions = []*gogoany.Any{ext}
		bodyBytes, err := body.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		txRaw, err := (&txtypes.TxRaw{BodyBytes: bodyBytes, AuthInfoBytes: auth}).Marshal()
		if err != nil {
			t.Fatal(err)
		}
		return ctx.WithTxBytes(txRaw), anteTx{msgs: []sdk.Msg{msg}, signers: [][]byte{signer}, ext: []*gogoany.Any{ext}}
	}

	for _, mode := range []types.HybridSignatureMode{types.HybridOptional, types.HybridRequired} {
		setHybridMode(t, ctx, k, mode)
		c, tx := build(true)
		ran := false
		next := func(c sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { ran = true; return c, nil }
		if _, err := NewPQCHybridVerifyDecorator(k, client).AnteHandle(c, tx, false, next); err != nil || !ran {
			t.Fatalf("mode %s: a hybrid-signed KEM registration was refused: %v", mode, err)
		}
		c, tx = build(false)
		ran = false
		if _, err := NewPQCHybridVerifyDecorator(k, client).AnteHandle(c, tx, false, next); ran || !errors.Is(err, types.ErrHybridSigInvalid) {
			t.Fatalf("mode %s: a KEM registration with a bad signature: admitted=%v err=%v", mode, ran, err)
		}
	}
}

// From the switch a rotation whose keys differ in
// length is refused before the fee, in block execution too; below it block
// execution judges it as before. (The mempool already refused it.)
func TestRotationKeySizeRuleInTheAnte(t *testing.T) {
	signer := bytes.Repeat([]byte{0x43}, 20)
	addr := sdk.AccAddress(signer).String()
	rot := &types.MsgRotatePQCKey{Sender: addr, OldPublicKey: bytes.Repeat([]byte{9}, 2592),
		NewPublicKey: bytes.Repeat([]byte{3}, 100), OldSignature: []byte{1}, NewSignature: []byte{1}}
	keyed := types.PQCAccountInfo{Address: addr, PublicKey: rot.OldPublicKey,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}

	for _, c := range []struct {
		name     string
		features []string
		checkTx  bool
		admitted bool
	}{
		{"block execution, below switch (replay)", nil, false, true},
		{"block execution, switch on", []string{types.FeaturePQCRotateKeySizeCheck}, false, false},
		{"mempool, below switch", nil, true, false},
	} {
		ctx, k := anteKeeper(t, c.features...)
		// Optional mode with no extension: the classical key maintenance path
		// that otherwise admits the rotation to the handler.
		setHybridMode(t, ctx, k, types.HybridOptional)
		if err := k.SetPQCAccount(ctx, keyed); err != nil {
			t.Fatal(err)
		}
		ran, err := runHybrid(ctx.WithIsCheckTx(c.checkTx), k, anteTx{msgs: []sdk.Msg{rot}, signers: [][]byte{signer}})
		if ran != c.admitted {
			t.Errorf("%s: admitted=%v err=%v, want %v", c.name, ran, err, c.admitted)
		}
		if !c.admitted && !errors.Is(err, types.ErrInvalidKeyLength) {
			t.Errorf("%s: %v is not ErrInvalidKeyLength", c.name, err)
		}
	}
}
