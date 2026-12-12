package keeper

import (
	"errors"
	"testing"

	"cosmossdk.io/log"
	"cosmossdk.io/math"
	"cosmossdk.io/store"
	"cosmossdk.io/store/metrics"
	storetypes "cosmossdk.io/store/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/inflation/types"
)

// FeatureInflationEmissionCapGuard.

func setupInflationKeeper(t *testing.T) (Keeper, sdk.Context) {
	t.Helper()
	key := storetypes.NewKVStoreKey(types.StoreKey)
	db := dbm.NewMemDB()
	ms := store.NewCommitMultiStore(db, log.NewNopLogger(), metrics.NewNoOpMetrics())
	ms.MountStoreWithDB(key, storetypes.StoreTypeIAVL, db)
	if err := ms.LoadLatestVersion(); err != nil {
		t.Fatal(err)
	}
	k := NewKeeper(codec.NewProtoCodec(codectypes.NewInterfaceRegistry()), key, nil, log.NewNopLogger())
	return k, sdk.NewContext(ms, cmtproto.Header{Height: 10}, false, log.NewNopLogger())
}

// mainnetCap is the 114,285,714 QOR cap the v3.1.94 release set.
var mainnetCap = math.NewInt(114_285_714_000_000)

// storeCapped stores fixed-mode params with the mainnet cap and a minted total.
func storeCapped(t *testing.T, k Keeper, ctx sdk.Context, minted math.Int) {
	t.Helper()
	p := types.DefaultParams()
	p.EmissionMode = types.EmissionModeFixed
	fixed := math.NewInt(1_000_000)
	p.FixedEpochEmission = &fixed
	c := mainnetCap
	p.MaxTotalEmission = &c
	if err := k.SetParams(ctx, p); err != nil {
		t.Fatal(err)
	}
	info := types.DefaultEpochInfo()
	info.TotalMinted = minted
	if err := k.setEpochInfo(ctx, info); err != nil {
		t.Fatal(err)
	}
}

func update(k Keeper, ctx sdk.Context, capAmt math.Int) error {
	msg := &types.MsgUpdateParams{
		Authority:          k.Authority(),
		Schedule:           []types.Tier{{Year: 1, InflationRate: math.LegacyNewDecWithPrec(2, 2)}},
		EpochLength:        43_200,
		Enabled:            true,
		EmissionMode:       types.EmissionModeFixed,
		FixedEpochEmission: math.NewInt(1_000_000),
		MaxTotalEmission:   capAmt,
	}
	_, err := NewMsgServerImpl(k).UpdateParams(ctx, msg)
	return err
}

func withCapGuard(t *testing.T, on bool) {
	t.Helper()
	prev := EmissionCapGuardEnabled
	EmissionCapGuardEnabled = func(sdk.Context) bool { return on }
	t.Cleanup(func() { EmissionCapGuardEnabled = prev })
}

func TestEmissionCapGuard(t *testing.T) {
	minted := math.NewInt(50_000_000_000_000)
	cases := []struct {
		name    string
		cap     math.Int
		okOff   bool
		okOn    bool
		wantCap math.Int // stored cap after a successful update
	}{
		{"omitted (zero value)", math.Int{}, true, false, math.ZeroInt()},
		{"explicit zero", math.ZeroInt(), true, false, math.ZeroInt()},
		{"below minted", minted.SubRaw(1), true, false, minted.SubRaw(1)},
		{"equal to minted (stop)", minted, true, true, minted},
		{"lower but above minted", minted.AddRaw(1), true, true, minted.AddRaw(1)},
		{"raised", mainnetCap.MulRaw(2), true, true, mainnetCap.MulRaw(2)},
	}
	for _, c := range cases {
		for _, on := range []bool{false, true} {
			withCapGuard(t, on)
			k, ctx := setupInflationKeeper(t)
			storeCapped(t, k, ctx, minted)
			err := update(k, ctx, c.cap)
			want := c.okOff
			if on {
				want = c.okOn
			}
			if (err == nil) != want {
				t.Errorf("%s switch=%v: err=%v, want ok=%v", c.name, on, err, want)
				continue
			}
			if err != nil {
				if !errors.Is(err, types.ErrEmissionCapRemoved) {
					t.Errorf("%s: error %v is not ErrEmissionCapRemoved", c.name, err)
				}
				if got := k.GetParams(ctx).EmissionCap(); !got.Equal(mainnetCap) {
					t.Errorf("%s: refused update still changed the cap to %s", c.name, got)
				}
				continue
			}
			if got := k.GetParams(ctx).EmissionCap(); !got.Equal(c.wantCap) {
				t.Errorf("%s switch=%v: stored cap %s, want %s", c.name, on, got, c.wantCap)
			}
		}
	}
}

// With no cap stored there is nothing to protect: an uncapped update is still
// accepted, as it is today.
func TestEmissionCapGuardNoStoredCap(t *testing.T) {
	withCapGuard(t, true)
	k, ctx := setupInflationKeeper(t)
	if err := update(k, ctx, math.ZeroInt()); err != nil {
		t.Fatalf("uncapped update refused with no cap stored: %v", err)
	}
}

func TestInflationQueries(t *testing.T) {
	k, ctx := setupInflationKeeper(t)
	minted := math.NewInt(50_000_000_000_000)
	storeCapped(t, k, ctx, minted)
	q := NewQueryServerImpl(k)
	p, err := q.Params(ctx, &types.QueryParamsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if p.MaxTotalEmission != mainnetCap.String() || p.EmissionMode != types.EmissionModeFixed {
		t.Fatalf("params query: %+v", p)
	}
	e, err := q.EpochInfo(ctx, &types.QueryEpochInfoRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if e.TotalMinted != minted.String() || e.RemainingEmission != mainnetCap.Sub(minted).String() {
		t.Fatalf("epoch info query: %+v", e)
	}
	if e.NextEpochHeight != e.BlockStart+k.GetParams(ctx).EpochLength {
		t.Fatalf("next epoch height %d", e.NextEpochHeight)
	}
}
