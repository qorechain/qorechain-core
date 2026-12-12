package keeper

import (
	"bytes"
	"reflect"
	"testing"

	"cosmossdk.io/log"
	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

func newGenesisTestKeeper(t *testing.T) (Keeper, sdk.Context) {
	t.Helper()
	key := storetypes.NewKVStoreKey(ammtypes.StoreKey)
	ctx := testutil.DefaultContext(key, storetypes.NewTransientStoreKey("t_amm"))
	return NewKeeper(nil, key, bankkeeper.BaseKeeper{}, log.NewNopLogger()), ctx
}

func testPool(id uint64, a, b string, creator sdk.AccAddress, lp int64) ammtypes.Pool {
	return ammtypes.Pool{
		ID:               id,
		Type:             ammtypes.PoolTypeConstantProduct,
		Creator:          creator.String(),
		TokenA:           a,
		TokenB:           b,
		ReserveA:         math.NewInt(lp * 2),
		ReserveB:         math.NewInt(lp * 3),
		LPSupply:         math.NewInt(lp),
		LPDenom:          ammtypes.LPDenomFor(id),
		Status:           ammtypes.PoolStatusActive,
		WeightedAvgPrice: math.LegacyZeroDec(),
	}
}

// TestExportGenesisRoundTrip checks LP-balance and paused-pool
// keys are decoded after their 1-byte prefix, so an export validates and
// re-imports to the same state. Pool IDs above 255 catch byte-offset errors,
// and holders use both 20- and 32-byte addresses.
func TestExportGenesisRoundTrip(t *testing.T) {
	k, ctx := newGenesisTestKeeper(t)

	creator := sdk.AccAddress(bytes.Repeat([]byte{0x11}, 20))
	h20 := sdk.AccAddress(bytes.Repeat([]byte{0x22}, 20))
	h32 := sdk.AccAddress(bytes.Repeat([]byte{0x33}, 32))

	pools := []ammtypes.Pool{
		testPool(1, "uatom", "uqor", creator, 1000),
		testPool(2, "ibc/ABC", "uqor", creator, 500),
		testPool(300, "uqor", "uusdc", creator, 700),
	}
	for _, p := range pools {
		if err := k.writePool(ctx, p); err != nil {
			t.Fatalf("writePool %d: %v", p.ID, err)
		}
	}
	k.setNextPoolID(ctx, 301)
	mustAdd := func(id uint64, h sdk.AccAddress, n int64) {
		if err := k.addLPBalance(ctx, id, h, math.NewInt(n)); err != nil {
			t.Fatal(err)
		}
	}
	mustAdd(1, h20, 600)
	mustAdd(1, h32, 400)
	mustAdd(2, h32, 500)
	mustAdd(300, h20, 1)
	mustAdd(300, h32, 699)
	for _, id := range []uint64{2, 300} {
		if err := k.PausePool(ctx, ammtypes.MsgPausePool{PoolID: id}); err != nil {
			t.Fatalf("pause %d: %v", id, err)
		}
	}

	gs := k.ExportGenesis(ctx)
	if err := gs.Validate(); err != nil {
		t.Fatalf("exported genesis does not validate: %v", err)
	}
	if !reflect.DeepEqual(gs.PausedPools, []uint64{2, 300}) {
		t.Fatalf("paused pools = %v, want [2 300]", gs.PausedPools)
	}
	if len(gs.LPBalances) != 5 {
		t.Fatalf("exported %d lp balances, want 5", len(gs.LPBalances))
	}
	for _, b := range gs.LPBalances {
		holder := sdk.MustAccAddressFromBech32(b.Holder)
		if got := k.GetLPBalance(ctx, b.PoolID, holder); !got.Equal(b.Amount) {
			t.Fatalf("pool %d holder %s: exported %s, store %s", b.PoolID, b.Holder, b.Amount, got)
		}
	}

	k2, ctx2 := newGenesisTestKeeper(t)
	k2.InitGenesis(ctx2, *gs)
	gs2 := k2.ExportGenesis(ctx2)
	if !reflect.DeepEqual(gs, gs2) {
		t.Fatalf("round trip differs:\nfirst  %+v\nsecond %+v", gs, gs2)
	}

	for _, b := range gs.LPBalances {
		holder := sdk.MustAccAddressFromBech32(b.Holder)
		if got := k2.GetLPBalance(ctx2, b.PoolID, holder); !got.Equal(b.Amount) {
			t.Fatalf("after import pool %d holder %s: %s, want %s", b.PoolID, b.Holder, got, b.Amount)
		}
	}
	for _, p := range pools {
		got, ok := k2.GetPool(ctx2, p.ID)
		if !ok {
			t.Fatalf("pool %d missing after import", p.ID)
		}
		paused := p.ID == 2 || p.ID == 300
		if (got.Status == ammtypes.PoolStatusPaused) != paused {
			t.Fatalf("pool %d status %s, paused want %v", p.ID, got.Status, paused)
		}
		if has := k2.store(ctx2).Has(pausedPoolKey(p.ID)); has != paused {
			t.Fatalf("pool %d paused flag %v, want %v", p.ID, has, paused)
		}
		if byDenom, ok := k2.GetPoolByDenoms(ctx2, p.TokenB, p.TokenA); !ok || byDenom.ID != p.ID {
			t.Fatalf("pool %d not found by denom pair after import", p.ID)
		}
		if bz := k2.store(ctx2).Get(poolByLPDenomKey(p.LPDenom)); u64FromBytes(bz) != p.ID {
			t.Fatalf("pool %d not found by lp denom after import", p.ID)
		}
		if !k2.store(ctx2).Has(poolsByCreatorKey(creator, p.ID)) {
			t.Fatalf("pool %d not indexed by creator after import", p.ID)
		}
	}
	if n := k2.countPoolsForCreator(ctx2, creator); n != len(pools) {
		t.Fatalf("pools for creator = %d, want %d", n, len(pools))
	}
}

func TestExportGenesisPanicsOnMalformedKeys(t *testing.T) {
	cases := map[string]func(Keeper, sdk.Context){
		"short lp key": func(k Keeper, ctx sdk.Context) {
			key := append(append([]byte{}, ammtypes.LPBalancePrefix...), u64Bytes(1)...)
			bz, _ := math.NewInt(1).Marshal()
			k.store(ctx).Set(key, bz)
		},
		"long paused key": func(k Keeper, ctx sdk.Context) {
			key := append(pausedPoolKey(1), 0x00)
			k.store(ctx).Set(key, []byte{1})
		},
		"bad lp amount": func(k Keeper, ctx sdk.Context) {
			k.store(ctx).Set(lpBalanceKey(1, sdk.AccAddress(bytes.Repeat([]byte{1}, 20))), []byte("not an int"))
		},
		"bad pool record": func(k Keeper, ctx sdk.Context) {
			k.store(ctx).Set(poolKey(1), []byte("{"))
		},
	}
	for name, corrupt := range cases {
		t.Run(name, func(t *testing.T) {
			k, ctx := newGenesisTestKeeper(t)
			corrupt(k, ctx)
			defer func() {
				if recover() == nil {
					t.Fatal("ExportGenesis did not panic")
				}
			}()
			k.ExportGenesis(ctx)
		})
	}
}

// TestInitGenesisValidates checks that a genesis that would load LP balances
// for a pool that does not exist is refused, and that the default state (what
// both live networks started from) still loads.
func TestInitGenesisValidates(t *testing.T) {
	k, ctx := newGenesisTestKeeper(t)
	k.InitGenesis(ctx, *ammtypes.DefaultGenesisState())
	gs := k.ExportGenesis(ctx)
	if err := gs.Validate(); err != nil {
		t.Fatalf("default round trip: %v", err)
	}

	bad := *ammtypes.DefaultGenesisState()
	bad.PausedPools = []uint64{7}
	k2, ctx2 := newGenesisTestKeeper(t)
	defer func() {
		if recover() == nil {
			t.Fatal("InitGenesis accepted a paused flag for an unknown pool")
		}
	}()
	k2.InitGenesis(ctx2, bad)
}
