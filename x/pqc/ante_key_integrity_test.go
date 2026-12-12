package pqc

import (
	"bytes"
	"errors"
	"testing"

	"cosmossdk.io/log"
	"cosmossdk.io/store"
	storemetrics "cosmossdk.io/store/metrics"
	storetypes "cosmossdk.io/store/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	signingtypes "github.com/cosmos/cosmos-sdk/types/tx/signing"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	gogoany "github.com/cosmos/gogoproto/types/any"
	protov2 "google.golang.org/protobuf/proto"

	"github.com/qorechain/qorechain-core/x/pqc/keeper"
	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// anteTx is the smallest transaction the hybrid decorator can judge.
type anteTx struct {
	msgs    []sdk.Msg
	signers [][]byte
	ext     []*gogoany.Any
}

func (t anteTx) GetMsgs() []sdk.Msg                                   { return t.msgs }
func (t anteTx) GetMsgsV2() ([]protov2.Message, error)                { return nil, nil }
func (t anteTx) GetGas() uint64                                       { return 200000 }
func (t anteTx) GetFee() sdk.Coins                                    { return nil }
func (t anteTx) FeePayer() []byte                                     { return t.signers[0] }
func (t anteTx) FeeGranter() []byte                                   { return nil }
func (t anteTx) GetSigners() ([][]byte, error)                        { return t.signers, nil }
func (t anteTx) GetPubKeys() ([]cryptotypes.PubKey, error)            { return nil, nil }
func (t anteTx) GetSignaturesV2() ([]signingtypes.SignatureV2, error) { return nil, nil }
func (t anteTx) GetExtensionOptions() []*gogoany.Any                  { return t.ext }
func (t anteTx) GetNonCriticalExtensionOptions() []*gogoany.Any       { return nil }

func anteKeeper(t *testing.T, features ...string) (sdk.Context, keeper.Keeper) {
	t.Helper()
	key := storetypes.NewKVStoreKey(types.StoreKey)
	db := dbm.NewMemDB()
	cms := store.NewCommitMultiStore(db, log.NewNopLogger(), storemetrics.NewNoOpMetrics())
	cms.MountStoreWithDB(key, storetypes.StoreTypeIAVL, db)
	if err := cms.LoadLatestVersion(); err != nil {
		t.Fatal(err)
	}
	ctx := sdk.NewContext(cms, cmtproto.Header{Height: 5}, false, log.NewNopLogger())
	k := keeper.NewKeeper(codec.NewProtoCodec(codectypes.NewInterfaceRegistry()), key, nil, log.NewNopLogger())
	p := types.DefaultParams()
	p.HybridSignatureMode = types.HybridRequired
	if err := k.SetParams(ctx, p); err != nil {
		t.Fatal(err)
	}
	for _, f := range features {
		if err := k.EnableProtocolFeature(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	return ctx, k
}

func runHybrid(ctx sdk.Context, k keeper.Keeper, tx anteTx) (bool, error) {
	ran := false
	next := func(c sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { ran = true; return c, nil }
	_, err := NewPQCHybridVerifyDecorator(k, nil).AnteHandle(ctx, tx, false, next)
	return ran, err
}

// Classical-only key maintenance from an account that holds a
// key passed the ante, so the fee was taken and the handler then failed.
func TestKeyedAccountMaintenanceNeedsHybrid(t *testing.T) {
	signer := bytes.Repeat([]byte{7}, 20)
	addr := sdk.AccAddress(signer).String()
	usable := types.PQCAccountInfo{Address: addr, PublicKey: bytes.Repeat([]byte{9}, 2592),
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}
	locked := types.PQCAccountInfo{Address: addr, AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeClassicalOnly}
	regV2 := &types.MsgRegisterPQCKeyV2{Sender: addr, PublicKey: bytes.Repeat([]byte{3}, 2592),
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}
	migrate := &types.MsgMigratePQCKey{Sender: addr}
	both := []string{types.FeaturePQCKeyedAccountMaintenanceHybrid, types.FeaturePQCRegistrationIntegrity}

	cases := []struct {
		name     string
		record   *types.PQCAccountInfo
		msg      sdk.Msg
		features []string
		checkTx  bool
		admitted bool
	}{
		{"keyed register, below switch", &usable, regV2, nil, false, true},
		{"keyed migrate, below switch", &usable, migrate, nil, false, true},
		{"keyed register, switch on", &usable, regV2, both, false, false},
		{"keyed migrate, switch on", &usable, migrate, both, false, false},
		{"keyed register, mempool before switch", &usable, regV2, nil, true, false},
		{"locked record repair, switches on", &locked, regV2, both, false, true},
		{"locked record repair, mempool with switches", &locked, regV2, both, true, true},
		{"locked record repair, integrity off", &locked, regV2, []string{types.FeaturePQCKeyedAccountMaintenanceHybrid}, false, false},
		{"locked record migrate, switches on", &locked, migrate, both, false, false},
		{"keyless register, switches on", nil, regV2, both, false, true},
	}
	for _, c := range cases {
		ctx, k := anteKeeper(t, c.features...)
		ctx = ctx.WithIsCheckTx(c.checkTx)
		if c.record != nil {
			if err := k.SetPQCAccount(ctx, *c.record); err != nil {
				t.Fatal(err)
			}
		}
		ran, err := runHybrid(ctx, k, anteTx{msgs: []sdk.Msg{c.msg}, signers: [][]byte{signer}})
		if ran != c.admitted {
			t.Errorf("%s: admitted=%v err=%v, want admitted=%v", c.name, ran, err, c.admitted)
		}
		if !c.admitted && !errors.Is(err, types.ErrPQCMaintenanceNeedsHybrid) {
			t.Errorf("%s: %v is not ErrPQCMaintenanceNeedsHybrid", c.name, err)
		}
	}
}

func hybridExt(t *testing.T) *gogoany.Any {
	t.Helper()
	sig := types.PQCHybridSignature{AlgorithmID: types.AlgorithmDilithium5,
		PQCSignature: make([]byte, 4627), PQCPublicKey: make([]byte, 2592)}
	raw, err := sig.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return &gogoany.Any{TypeUrl: types.HybridSigTypeURL, Value: raw}
}

// A second hybrid option was ignored and committed unverified.
func TestSingleHybridExtension(t *testing.T) {
	signer := bytes.Repeat([]byte{8}, 20)
	send := &banktypes.MsgSend{FromAddress: sdk.AccAddress(signer).String()}
	two := anteTx{msgs: []sdk.Msg{send}, signers: [][]byte{signer}, ext: []*gogoany.Any{hybridExt(t), hybridExt(t)}}
	one := anteTx{msgs: []sdk.Msg{send}, signers: [][]byte{signer}, ext: []*gogoany.Any{hybridExt(t)}}

	cases := []struct {
		name     string
		tx       anteTx
		features []string
		checkTx  bool
		admitted bool
	}{
		// The account holds no key and carries a public key in the extension,
		// the path that only logs; so the ante judges the extensions alone.
		{"two, below switch (diana 7563165 replays)", two, nil, false, true},
		{"two, switch on", two, []string{types.FeaturePQCHybridSingleExtension}, false, false},
		{"two, mempool before switch", two, nil, true, false},
		{"one, switch on", one, []string{types.FeaturePQCHybridSingleExtension}, false, true},
	}
	for _, c := range cases {
		ctx, k := anteKeeper(t, c.features...)
		p := k.GetParams(ctx)
		p.HybridSignatureMode = types.HybridOptional
		if err := k.SetParams(ctx, p); err != nil {
			t.Fatal(err)
		}
		ran, err := runHybrid(ctx.WithIsCheckTx(c.checkTx), k, c.tx)
		if ran != c.admitted {
			t.Errorf("%s: admitted=%v err=%v, want %v", c.name, ran, err, c.admitted)
		}
		if !c.admitted && !errors.Is(err, types.ErrMalformedExtension) {
			t.Errorf("%s: %v is not ErrMalformedExtension", c.name, err)
		}
	}
}

// The mempool refuses registrations that would lock the account; block
// execution below the switch does not.
func TestMempoolKeyFilter(t *testing.T) {
	signer := bytes.Repeat([]byte{6}, 20)
	addr := sdk.AccAddress(signer).String()
	tx := anteTx{msgs: []sdk.Msg{&types.MsgRegisterPQCKey{Sender: addr, KeyType: types.KeyTypeClassicalOnly}}, signers: [][]byte{signer}}
	ctx, k := anteKeeper(t)
	if ran, err := runHybrid(ctx, k, tx); !ran {
		t.Fatalf("block execution below the switch refused it: %v", err)
	}
	if ran, err := runHybrid(ctx.WithIsCheckTx(true), k, tx); ran || !errors.Is(err, types.ErrWeakPQCKey) {
		t.Fatalf("mempool admitted a classical_only registration: %v", err)
	}
}

// Reported 2026-10-15 by the SDK session: under HybridRequired a keyless
// account passed the ante by attaching any hybrid extension, because that path
// only logged. Mainnet had 0 such transactions since v3.2.0.
func TestKeylessExtensionClosed(t *testing.T) {
	signer := bytes.Repeat([]byte{6}, 20)
	addr := sdk.AccAddress(signer).String()
	send := &banktypes.MsgSend{FromAddress: addr}
	reg := &types.MsgRegisterPQCKeyV2{Sender: addr, PublicKey: bytes.Repeat([]byte{3}, 2592),
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}
	on := []string{types.FeaturePQCKeylessExtensionClosed}

	cases := []struct {
		name     string
		msg      sdk.Msg
		features []string
		checkTx  bool
		admitted bool
	}{
		{"send, below switch (replay)", send, nil, false, true},
		{"send, switch on", send, on, false, false},
		{"send, mempool before switch", send, nil, true, false},
		{"registration with extension, switch on", reg, on, false, true},
	}
	for _, c := range cases {
		ctx, k := anteKeeper(t, c.features...)
		tx := anteTx{msgs: []sdk.Msg{c.msg}, signers: [][]byte{signer}, ext: []*gogoany.Any{hybridExt(t)}}
		ran, err := runHybrid(ctx.WithIsCheckTx(c.checkTx), k, tx)
		if ran != c.admitted {
			t.Errorf("%s: admitted=%v err=%v, want %v", c.name, ran, err, c.admitted)
		}
		if !c.admitted && !errors.Is(err, types.ErrHybridSigRequired) {
			t.Errorf("%s: %v is not ErrHybridSigRequired", c.name, err)
		}
	}
}
