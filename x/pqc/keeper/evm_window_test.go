package keeper

import (
	"testing"

	"cosmossdk.io/log"
	sdkmath "cosmossdk.io/math"
	"cosmossdk.io/store"
	storemetrics "cosmossdk.io/store/metrics"
	storetypes "cosmossdk.io/store/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// setupKeeper builds a keeper over an in-memory store. The window is pure state
// bookkeeping, so it needs no PQC client wired.
func setupKeeper(t *testing.T) (sdk.Context, Keeper) {
	t.Helper()
	key := storetypes.NewKVStoreKey(types.StoreKey)
	db := dbm.NewMemDB()
	cms := store.NewCommitMultiStore(db, log.NewNopLogger(), storemetrics.NewNoOpMetrics())
	cms.MountStoreWithDB(key, storetypes.StoreTypeIAVL, db)
	if err := cms.LoadLatestVersion(); err != nil {
		t.Fatalf("store: %v", err)
	}
	ctx := sdk.NewContext(cms, cmtproto.Header{Height: 1}, false, log.NewNopLogger())
	cdc := codec.NewProtoCodec(codectypes.NewInterfaceRegistry())
	return ctx, NewKeeper(cdc, key, nil, log.NewNopLogger())
}

func windowAddr() sdk.AccAddress { return sdk.AccAddress([]byte("an-evm-lane-account0")) }

func openWindow(t *testing.T, ctx sdk.Context, k Keeper, addr sdk.AccAddress,
	expiry, maxTxs uint64, maxValue int64,
) {
	t.Helper()
	if err := k.SetEVMWindow(ctx, addr, types.EVMAuthWindow{
		ExpiryHeight: expiry,
		MaxTxs:       maxTxs,
		MaxValue:     sdkmath.NewInt(maxValue),
		UsedValue:    sdkmath.ZeroInt(),
		OpenedHeight: uint64(ctx.BlockHeight()),
	}); err != nil {
		t.Fatalf("open window: %v", err)
	}
}

// The property the whole design rests on: with no window, the EVM lane admits
// nothing. A classical key alone can never move value, because opening a window
// requires a Cosmos-lane message and the Cosmos lane requires the post-quantum key.
func TestNoWindowMeansNoEVMTransaction(t *testing.T) {
	ctx, k := setupKeeper(t)

	err := k.ConsumeEVMWindow(ctx, windowAddr(), sdkmath.NewInt(1))
	if err == nil {
		t.Fatal("an EVM transaction was admitted with no authorisation window at all")
	}
	if !types.ErrNoEVMWindow.Is(err) {
		t.Fatalf("refused for the wrong reason: %v", err)
	}
}

// Consumption has to accumulate. If each transaction were checked against an
// untouched window, the bound would apply per transaction rather than to the window,
// and an attacker inside an open window could repeat the maximum indefinitely.
func TestConsumptionAccumulatesAcrossTransactions(t *testing.T) {
	ctx, k := setupKeeper(t)
	addr := windowAddr()
	openWindow(t, ctx, k, addr, 1000, 10, 100)

	for i := 0; i < 4; i++ {
		if err := k.ConsumeEVMWindow(ctx, addr, sdkmath.NewInt(25)); err != nil {
			t.Fatalf("transaction %d was refused inside its window: %v", i+1, err)
		}
	}

	w, _ := k.GetEVMWindow(ctx, addr)
	if w.UsedTxs != 4 || !w.UsedValue.Equal(sdkmath.NewInt(100)) {
		t.Fatalf("window recorded %d txs and %s value, want 4 and 100", w.UsedTxs, w.UsedValue)
	}

	// The value bound is now exactly full: the fifth transaction must be refused.
	if err := k.ConsumeEVMWindow(ctx, addr, sdkmath.NewInt(1)); err == nil {
		t.Fatal("a transaction was admitted past the window's value bound")
	}
}

// The transaction count binds even when plenty of value is left, and vice versa.
// Both matter: a count-only bound lets one huge transfer through, a value-only bound
// lets an unbounded number of small ones through.
func TestEitherBoundCanBeTheOneThatStops(t *testing.T) {
	ctx, k := setupKeeper(t)

	addr := sdk.AccAddress([]byte("count-bound-account0"))
	openWindow(t, ctx, k, addr, 1000, 2, 1_000_000)
	for i := 0; i < 2; i++ {
		if err := k.ConsumeEVMWindow(ctx, addr, sdkmath.NewInt(1)); err != nil {
			t.Fatalf("transaction %d refused: %v", i+1, err)
		}
	}
	if err := k.ConsumeEVMWindow(ctx, addr, sdkmath.NewInt(1)); err == nil {
		t.Fatal("the transaction count bound did not stop a third transaction")
	}

	addr2 := sdk.AccAddress([]byte("value-bound-account0"))
	openWindow(t, ctx, k, addr2, 1000, 1000, 50)
	if err := k.ConsumeEVMWindow(ctx, addr2, sdkmath.NewInt(51)); err == nil {
		t.Fatal("the value bound did not stop an oversized transaction")
	}
}

// Expiry is checked against the height at consumption, not the height at opening.
func TestWindowStopsAdmittingAfterItsExpiryHeight(t *testing.T) {
	ctx, k := setupKeeper(t)
	addr := windowAddr()
	openWindow(t, ctx, k, addr, 100, 10, 1000)

	if err := k.ConsumeEVMWindow(ctx.WithBlockHeight(100), addr, sdkmath.NewInt(1)); err != nil {
		t.Fatalf("a transaction at the expiry height was refused: %v", err)
	}
	if err := k.ConsumeEVMWindow(ctx.WithBlockHeight(101), addr, sdkmath.NewInt(1)); err == nil {
		t.Fatal("a transaction one block past expiry was admitted")
	}
}

// Revocation is the other half of a bounded authorisation. The holder of the
// post-quantum key must be able to end a window the moment they suspect the
// classical key is compromised, rather than waiting for it to expire.
func TestRevocationTakesEffectImmediately(t *testing.T) {
	ctx, k := setupKeeper(t)
	addr := windowAddr()
	openWindow(t, ctx, k, addr, 1000, 10, 1000)

	if err := k.ConsumeEVMWindow(ctx, addr, sdkmath.NewInt(1)); err != nil {
		t.Fatalf("the window did not admit its first transaction: %v", err)
	}

	k.DeleteEVMWindow(ctx, addr)

	if err := k.ConsumeEVMWindow(ctx, addr, sdkmath.NewInt(1)); err == nil {
		t.Fatal("a revoked window still admitted a transaction")
	}
}

// Opening REPLACES rather than extends. Extending would mean a fresh authorisation
// silently inherits the consumption of the one before it, so the holder could not
// tell what they had just authorised.
func TestOpeningReplacesTheExistingWindow(t *testing.T) {
	ctx, k := setupKeeper(t)
	addr := windowAddr()

	openWindow(t, ctx, k, addr, 1000, 10, 1000)
	if err := k.ConsumeEVMWindow(ctx, addr, sdkmath.NewInt(900)); err != nil {
		t.Fatalf("first transaction refused: %v", err)
	}

	openWindow(t, ctx, k, addr, 1000, 10, 1000)

	w, _ := k.GetEVMWindow(ctx, addr)
	if w.UsedTxs != 0 || !w.UsedValue.IsZero() {
		t.Fatalf("the replacement window inherited %d txs and %s value from the old one",
			w.UsedTxs, w.UsedValue)
	}
}

// Windows are per account. One account's consumption must never touch another's, or
// a busy account could exhaust an unrelated holder's authorisation.
func TestWindowsAreScopedToTheirAccount(t *testing.T) {
	ctx, k := setupKeeper(t)
	a := sdk.AccAddress([]byte("the-first-account-xx"))
	b := sdk.AccAddress([]byte("the-second-account-x"))

	openWindow(t, ctx, k, a, 1000, 1, 100)
	openWindow(t, ctx, k, b, 1000, 1, 100)

	if err := k.ConsumeEVMWindow(ctx, a, sdkmath.NewInt(100)); err != nil {
		t.Fatalf("account a refused: %v", err)
	}
	if err := k.ConsumeEVMWindow(ctx, b, sdkmath.NewInt(100)); err != nil {
		t.Fatalf("account b was affected by account a's consumption: %v", err)
	}
}
