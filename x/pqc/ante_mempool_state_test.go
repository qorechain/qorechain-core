package pqc

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"cosmossdk.io/log"
	"cosmossdk.io/store"
	storemetrics "cosmossdk.io/store/metrics"
	storetypes "cosmossdk.io/store/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/ffi"
	"github.com/qorechain/qorechain-core/x/pqc/keeper"
	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// stateAnteKeeper is anteKeeper with the native verifier and the built-in
// algorithms registered, so the message handler can run on the same state.
func stateAnteKeeper(t *testing.T, features ...string) (sdk.Context, keeper.Keeper) {
	t.Helper()
	key := storetypes.NewKVStoreKey(types.StoreKey)
	db := dbm.NewMemDB()
	cms := store.NewCommitMultiStore(db, log.NewNopLogger(), storemetrics.NewNoOpMetrics())
	cms.MountStoreWithDB(key, storetypes.StoreTypeIAVL, db)
	if err := cms.LoadLatestVersion(); err != nil {
		t.Fatal(err)
	}
	ctx := sdk.NewContext(cms, cmtproto.Header{Height: 5, ChainID: "qorechain-test"}, false, log.NewNopLogger()).
		WithChainID("qorechain-test").WithGasMeter(storetypes.NewInfiniteGasMeter())
	k := keeper.NewKeeper(codec.NewProtoCodec(codectypes.NewInterfaceRegistry()), key, ffi.NewFFIClient(), log.NewNopLogger())
	p := types.DefaultParams()
	p.HybridSignatureMode = types.HybridRequired
	if err := k.SetParams(ctx, p); err != nil {
		t.Fatal(err)
	}
	for _, a := range []types.AlgorithmInfo{types.DefaultDilithium5Info(), types.DefaultMLKEM1024Info()} {
		if err := k.RegisterAlgorithm(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range features {
		if err := k.EnableProtocolFeature(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	return ctx, k
}

func registerTestKey(t *testing.T, ctx sdk.Context, k keeper.Keeper, sender string) []byte {
	t.Helper()
	pub, _, err := k.PQCClient().Keygen(types.AlgorithmDilithium5)
	if err != nil {
		t.Fatal(err)
	}
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{
		Address: sender, PublicKey: pub, AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid, CreatedAtHeight: 1,
	}); err != nil {
		t.Fatal(err)
	}
	return pub
}

// A rotation whose signatures cannot be ML-DSA-87 signatures
// is refused in CheckTx with the code the handler gives it in block
// execution, so a malformed rotation no longer pays its fee. Block execution
// is unchanged: the decorator does not refuse it there, and the handler's
// answer is the same code.
func TestMempoolRotationSignatureSize(t *testing.T) {
	ctx, k := stateAnteKeeper(t, types.FeaturePQCRegistrationIntegrity, types.FeaturePQCRotationReplayGuard)
	signer := bytes.Repeat([]byte{0x31}, 20)
	sender := sdk.AccAddress(signer).String()
	old := registerTestKey(t, ctx, k, sender)
	newPub, _, err := k.PQCClient().Keygen(types.AlgorithmDilithium5)
	if err != nil {
		t.Fatal(err)
	}
	sigSize := int(types.DefaultDilithium5Info().SignatureSize)

	cases := []struct {
		name     string
		old, new int
		refused  bool
	}{
		{"short old signature", 10, sigSize, true},
		{"long new signature", sigSize, sigSize + 1, true},
		{"right sizes", sigSize, sigSize, false},
	}
	for _, c := range cases {
		msg := &types.MsgRotatePQCKey{
			Sender: sender, OldPublicKey: old, NewPublicKey: newPub,
			OldSignature: bytes.Repeat([]byte{1}, c.old), NewSignature: bytes.Repeat([]byte{2}, c.new),
		}
		tx := anteTx{msgs: []sdk.Msg{msg}, signers: [][]byte{signer}}

		ran, err := runHybrid(ctx.WithIsCheckTx(true), k, tx)
		if c.refused {
			if ran || !errors.Is(err, types.ErrDualSigInvalid) {
				t.Fatalf("%s: CheckTx ran=%v err=%v, want ErrDualSigInvalid", c.name, ran, err)
			}
		} else if err != nil && strings.Contains(err.Error(), "signature is") {
			t.Fatalf("%s: refused by the size check: %v", c.name, err)
		}
		gasBefore := ctx.GasMeter().GasConsumed()
		_ = NewPQCHybridVerifyDecorator(k, nil).mempoolStateKeyFilter(ctx.WithIsCheckTx(true), tx)
		if got := ctx.GasMeter().GasConsumed(); got != gasBefore {
			t.Fatalf("%s: the CheckTx filter charged %d gas", c.name, got-gasBefore)
		}

		// Block execution: the decorator never applies this filter.
		if _, err := runHybrid(ctx, k, tx); err != nil && strings.Contains(err.Error(), "signature is") {
			t.Fatalf("%s: block execution refused by the CheckTx filter: %v", c.name, err)
		}
		// The handler, on a branch, refuses the same transaction with the same code.
		if c.refused {
			cctx, _ := ctx.CacheContext()
			if _, err := keeper.NewMsgServer(k).RotatePQCKey(cctx, msg); !errors.Is(err, types.ErrDualSigInvalid) {
				t.Fatalf("%s: handler err=%v, want ErrDualSigInvalid", c.name, err)
			}
		}
	}
}

// A MsgRegisterPQCKeyV2 repeating the sender's registered key is refused in
// CheckTx with the handler's code (7), and only there: block execution still
// reaches the handler, which refuses it with the same code as before.
func TestMempoolDuplicateRegistration(t *testing.T) {
	for _, integrity := range []bool{false, true} {
		var feats []string
		if integrity {
			feats = append(feats, types.FeaturePQCRegistrationIntegrity)
		}
		ctx, k := stateAnteKeeper(t, feats...)
		signer := bytes.Repeat([]byte{0x41}, 20)
		sender := sdk.AccAddress(signer).String()
		pub := registerTestKey(t, ctx, k, sender)
		other, _, err := k.PQCClient().Keygen(types.AlgorithmDilithium5)
		if err != nil {
			t.Fatal(err)
		}
		reg := func(p []byte) *types.MsgRegisterPQCKeyV2 {
			return &types.MsgRegisterPQCKeyV2{Sender: sender, PublicKey: p, AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}
		}

		dup := anteTx{msgs: []sdk.Msg{reg(pub)}, signers: [][]byte{signer}}
		ran, err := runHybrid(ctx.WithIsCheckTx(true), k, dup)
		if ran || !errors.Is(err, types.ErrAccountAlreadyExists) || !strings.Contains(err.Error(), "exact public key") {
			t.Fatalf("integrity=%v: CheckTx ran=%v err=%v", integrity, ran, err)
		}
		// Block execution: not refused by the filter; the handler gives code 7.
		if _, err := runHybrid(ctx, k, dup); err != nil && strings.Contains(err.Error(), "exact public key") {
			t.Fatalf("integrity=%v: block execution refused by the CheckTx filter: %v", integrity, err)
		}
		cctx, _ := ctx.CacheContext()
		if _, err := keeper.NewMsgServer(k).RegisterPQCKeyV2(cctx, reg(pub)); !errors.Is(err, types.ErrAccountAlreadyExists) {
			t.Fatalf("integrity=%v: handler err=%v", integrity, err)
		}

		// A different key is not this filter's business.
		diff := anteTx{msgs: []sdk.Msg{reg(other)}, signers: [][]byte{signer}}
		if _, err := runHybrid(ctx.WithIsCheckTx(true), k, diff); err != nil && strings.Contains(err.Error(), "exact public key") {
			t.Fatalf("integrity=%v: a different key was refused as a duplicate", integrity)
		}
	}
}
