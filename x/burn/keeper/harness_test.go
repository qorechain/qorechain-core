package keeper

import (
	"context"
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
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"

	"github.com/qorechain/qorechain-core/x/burn/types"
)

// bankStub is an in-memory bank: enough to watch coins leave a module account
// and arrive somewhere, which is what the stranded-share release has to prove.
type bankStub struct {
	balances map[string]math.Int
}

func newBankStub() *bankStub { return &bankStub{balances: map[string]math.Int{}} }

func (b *bankStub) set(addr sdk.AccAddress, amount math.Int) {
	b.balances[addr.String()] = amount
}

func (b *bankStub) get(key string) math.Int {
	if v, ok := b.balances[key]; ok {
		return v
	}
	return math.ZeroInt()
}

func (b *bankStub) BurnCoins(_ context.Context, moduleName string, coins sdk.Coins) error {
	addr := authtypes.NewModuleAddress(moduleName).String()
	b.balances[addr] = b.get(addr).Sub(coins.AmountOf(types.BondDenom))
	return nil
}

func (b *bankStub) SendCoinsFromModuleToModule(_ context.Context, from, to string, amt sdk.Coins) error {
	f := authtypes.NewModuleAddress(from).String()
	t := authtypes.NewModuleAddress(to).String()
	b.balances[f] = b.get(f).Sub(amt.AmountOf(types.BondDenom))
	b.balances[t] = b.get(t).Add(amt.AmountOf(types.BondDenom))
	return nil
}

func (b *bankStub) SendCoinsFromModuleToAccount(_ context.Context, from string, to sdk.AccAddress, amt sdk.Coins) error {
	f := authtypes.NewModuleAddress(from).String()
	amount := amt.AmountOf(types.BondDenom)
	if b.get(f).LT(amount) {
		return types.ErrInsufficientFunds.Wrapf("module %s holds %s, asked %s", from, b.get(f), amount)
	}
	b.balances[f] = b.get(f).Sub(amount)
	b.balances[to.String()] = b.get(to.String()).Add(amount)
	return nil
}

func (b *bankStub) GetBalance(_ context.Context, addr sdk.AccAddress, denom string) sdk.Coin {
	return sdk.NewCoin(denom, b.get(addr.String()))
}

// setupBurnKeeperWithLiability builds a burn keeper over an in-memory store and
// bank, with the distribution module reporting a fixed liability.
func setupBurnKeeperWithLiability(t *testing.T, owed math.Int) (Keeper, sdk.Context, *bankStub) {
	t.Helper()

	storeKey := storetypes.NewKVStoreKey(types.StoreKey)
	db := dbm.NewMemDB()
	stateStore := store.NewCommitMultiStore(db, log.NewNopLogger(), metrics.NewNoOpMetrics())
	stateStore.MountStoreWithDB(storeKey, storetypes.StoreTypeIAVL, db)
	if err := stateStore.LoadLatestVersion(); err != nil {
		t.Fatalf("load latest version: %v", err)
	}

	logger := log.NewNopLogger()
	bank := newBankStub()
	gov := authtypes.NewModuleAddress("gov").String()
	k := NewKeeper(
		codec.NewProtoCodec(codectypes.NewInterfaceRegistry()),
		storeKey, bank, liabilityStub{owed: owed}, gov, logger,
	)

	ctx := sdk.NewContext(stateStore, cmtproto.Header{Height: 100}, false, logger)
	return k, ctx, bank
}
