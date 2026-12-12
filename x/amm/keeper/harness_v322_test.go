package keeper

import (
	"context"
	"fmt"
	"testing"

	"cosmossdk.io/log"
	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

// ledgerBank is a multi-denomination bank kept in its own KV store, so it
// commits and reverts with the context exactly as x/bank does (a cache context
// that is not written leaves no coin moved). It refuses to overdraw, so a swap
// that pays out coins a pool does not own shows up either as an error or as
// the module balance falling below the pools' books.
type ledgerBank struct {
	key storetypes.StoreKey
	ctx func() sdk.Context // the environment's current context, for test helpers
	// sendDisabled lists denoms whose transfers x/bank would refuse.
	sendDisabled map[string]bool
	// metadata is the bank denom metadata the keeper may read.
	metadata map[string]banktypes.Metadata
}

// GetDenomMetaData answers as x/bank does for the denoms in metadata.
func (b *ledgerBank) GetDenomMetaData(_ context.Context, denom string) (banktypes.Metadata, bool) {
	md, ok := b.metadata[denom]
	return md, ok
}

// IsSendEnabledCoins answers as x/bank does for the denoms in sendDisabled.
func (b *ledgerBank) IsSendEnabledCoins(_ context.Context, coins ...sdk.Coin) error {
	for _, c := range coins {
		if b.sendDisabled[c.Denom] {
			return banktypes.ErrSendDisabled.Wrapf("%s transfers are currently disabled", c.Denom)
		}
	}
	return nil
}

var burnedKey = []byte("burned")

// The chain's bond denomination; the pool creation fee is charged in it.
func init() { sdk.DefaultBondDenom = "uqor" }

func modAddr(name string) string { return authtypes.NewModuleAddress(name).String() }

func (b *ledgerBank) get(ctx context.Context, k string) sdk.Coins {
	bz := sdk.UnwrapSDKContext(ctx).KVStore(b.key).Get([]byte(k))
	if len(bz) == 0 {
		return sdk.NewCoins()
	}
	c, err := sdk.ParseCoinsNormalized(string(bz))
	if err != nil {
		panic(err)
	}
	return c
}

func (b *ledgerBank) put(ctx context.Context, k string, c sdk.Coins) {
	sdk.UnwrapSDKContext(ctx).KVStore(b.key).Set([]byte(k), []byte(c.String()))
}

func (b *ledgerBank) balance(addr string) sdk.Coins { return b.get(b.ctx(), addr) }

func (b *ledgerBank) burnedCoins() sdk.Coins { return b.get(b.ctx(), string(burnedKey)) }

func (b *ledgerBank) fund(addr string, coins ...sdk.Coin) {
	ctx := b.ctx()
	have := b.get(ctx, addr)
	for _, c := range coins {
		have = have.Add(c)
	}
	b.put(ctx, addr, have)
}

func (b *ledgerBank) move(ctx context.Context, from, to string, amt sdk.Coins) error {
	have := b.get(ctx, from)
	next, neg := have.SafeSub(amt...)
	if neg {
		return fmt.Errorf("insufficient funds: %s has %s, needs %s", from, have, amt)
	}
	b.put(ctx, from, next)
	b.put(ctx, to, b.get(ctx, to).Add(amt...))
	return nil
}

func (b *ledgerBank) SendCoinsFromAccountToModule(ctx context.Context, sender sdk.AccAddress, recipient string, amt sdk.Coins) error {
	return b.move(ctx, sender.String(), modAddr(recipient), amt)
}

func (b *ledgerBank) SendCoinsFromModuleToAccount(ctx context.Context, sender string, recipient sdk.AccAddress, amt sdk.Coins) error {
	return b.move(ctx, modAddr(sender), recipient.String(), amt)
}

func (b *ledgerBank) SendCoinsFromModuleToModule(ctx context.Context, sender, recipient string, amt sdk.Coins) error {
	return b.move(ctx, modAddr(sender), modAddr(recipient), amt)
}

func (b *ledgerBank) BurnCoins(ctx context.Context, moduleName string, amt sdk.Coins) error {
	from := modAddr(moduleName)
	next, neg := b.get(ctx, from).SafeSub(amt...)
	if neg {
		return fmt.Errorf("burn: insufficient funds in %s", moduleName)
	}
	b.put(ctx, from, next)
	b.put(ctx, string(burnedKey), b.get(ctx, string(burnedKey)).Add(amt...))
	return nil
}

// gates sets the three v3.2.2 switches for one test and restores them after.
func gates(t *testing.T, integrity, fee, impact bool) {
	t.Helper()
	prev := [3]func(sdk.Context) bool{SwapIntegrityEnabled, ProtocolFeeEnabled, SwapImpactCapEnabled}
	prevRec, prevBurn := RecordProtocolFee, BurnPoolCreationFee
	SwapIntegrityEnabled = func(sdk.Context) bool { return integrity }
	ProtocolFeeEnabled = func(sdk.Context) bool { return fee }
	SwapImpactCapEnabled = func(sdk.Context) bool { return impact }
	RecordProtocolFee, BurnPoolCreationFee = nil, nil
	t.Cleanup(func() {
		SwapIntegrityEnabled, ProtocolFeeEnabled, SwapImpactCapEnabled = prev[0], prev[1], prev[2]
		RecordProtocolFee, BurnPoolCreationFee = prevRec, prevBurn
	})
}

func legacyGates(t *testing.T) { gates(t, false, false, false) }
func fixedGates(t *testing.T)  { gates(t, true, true, true) }

type ammEnv struct {
	k    Keeper
	ctx  sdk.Context
	bank *ledgerBank
}

func newAMMEnv(t *testing.T) *ammEnv {
	t.Helper()
	key := storetypes.NewKVStoreKey(ammtypes.StoreKey)
	bankKey := storetypes.NewKVStoreKey("ledger_bank")
	ctx := testutil.DefaultContextWithKeys(
		map[string]*storetypes.KVStoreKey{ammtypes.StoreKey: key, "ledger_bank": bankKey},
		map[string]*storetypes.TransientStoreKey{"t_amm_v322": storetypes.NewTransientStoreKey("t_amm_v322")}, nil)
	ctx = ctx.WithBlockHeight(100).WithGasMeter(storetypes.NewInfiniteGasMeter())
	e := &ammEnv{ctx: ctx}
	e.bank = &ledgerBank{key: bankKey, ctx: func() sdk.Context { return e.ctx }}
	e.k = newKeeper(nil, key, e.bank, log.NewNopLogger())
	if err := e.k.SetParams(ctx, ammtypes.DefaultParams()); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *ammEnv) setParams(t *testing.T, mut func(*ammtypes.Params)) {
	t.Helper()
	p := e.k.GetParams(e.ctx)
	mut(&p)
	if err := e.k.SetParams(e.ctx, p); err != nil {
		t.Fatal(err)
	}
}

func addr(b byte) sdk.AccAddress {
	a := make([]byte, 20)
	for i := range a {
		a[i] = b
	}
	return sdk.AccAddress(a)
}

func coin(denom string, amt int64) sdk.Coin { return sdk.NewInt64Coin(denom, amt) }

func bigCoin(denom, amt string) sdk.Coin {
	v, ok := math.NewIntFromString(amt)
	if !ok {
		panic(amt)
	}
	return sdk.NewCoin(denom, v)
}

// createPool funds the creator with the deposit and the creation fee and
// creates the pool through the real handler.
func (e *ammEnv) createPool(t *testing.T, creator sdk.AccAddress, a, b sdk.Coin, typ ammtypes.PoolType, amp uint32) ammtypes.Pool {
	t.Helper()
	fee := e.k.GetParams(e.ctx).PoolCreationFee
	e.bank.fund(creator.String(), a, b, sdk.NewCoin(sdk.DefaultBondDenom, fee))
	p, _, err := e.k.CreatePool(e.ctx, ammtypes.MsgCreatePool{
		Creator: creator.String(), PoolType: typ, InitialDepositA: a, InitialDepositB: b,
		AmplificationCoefficient: amp,
	})
	if err != nil {
		t.Fatalf("create pool %s/%s: %v", a.Denom, b.Denom, err)
	}
	return p
}

// setPool writes a pool with the given reserves directly and backs it with the
// same coins in the module account, for states CreatePool cannot reach cheaply.
func (e *ammEnv) setPool(t *testing.T, id uint64, typ ammtypes.PoolType, amp uint32, a, b sdk.Coin) ammtypes.Pool {
	t.Helper()
	p := ammtypes.Pool{
		ID: id, Type: typ, Creator: addr(0xC0).String(),
		TokenA: a.Denom, TokenB: b.Denom, ReserveA: a.Amount, ReserveB: b.Amount,
		LPSupply: math.OneInt(), LPDenom: ammtypes.LPDenomFor(id),
		Status: ammtypes.PoolStatusActive, WeightedAvgPrice: math.LegacyZeroDec(),
	}
	if typ == ammtypes.PoolTypeStableSwap {
		p.AmplificationCoefficient = amp
	}
	if err := e.k.writePool(e.ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := e.k.addLPBalance(e.ctx, id, addr(0xC0), math.OneInt()); err != nil {
		t.Fatal(err)
	}
	if e.k.nextPoolID(e.ctx) <= id {
		e.k.setNextPoolID(e.ctx, id+1)
	}
	e.bank.fund(modAddr(ammtypes.ModuleName), a, b)
	return p
}

func (e *ammEnv) pool(t *testing.T, id uint64) ammtypes.Pool {
	t.Helper()
	p, ok := e.k.GetPool(e.ctx, id)
	if !ok {
		t.Fatalf("pool %d missing", id)
	}
	return p
}

// checkBooks asserts the module-balance invariant: for every denomination the
// AMM module account holds at least what the pools' reserves say it holds, and
// every pool's LP balances add up to its LP supply.
func (e *ammEnv) checkBooks(t *testing.T) {
	t.Helper()
	if err := e.booksError(); err != nil {
		t.Fatal(err)
	}
}

func (e *ammEnv) booksError() error {
	owed := sdk.NewCoins()
	for _, p := range e.k.GetAllPools(e.ctx) {
		owed = owed.Add(sdk.NewCoin(p.TokenA, p.ReserveA), sdk.NewCoin(p.TokenB, p.ReserveB))
		lp := math.ZeroInt()
		it := storetypes.KVStorePrefixIterator(e.k.store(e.ctx), append(append([]byte{}, ammtypes.LPBalancePrefix...), u64Bytes(p.ID)...))
		for ; it.Valid(); it.Next() {
			var v math.Int
			if err := v.Unmarshal(it.Value()); err != nil {
				it.Close()
				return err
			}
			lp = lp.Add(v)
		}
		it.Close()
		if !lp.Equal(p.LPSupply) {
			return fmt.Errorf("pool %d: LP balances %s != LP supply %s", p.ID, lp, p.LPSupply)
		}
	}
	held := e.bank.balance(modAddr(ammtypes.ModuleName))
	for _, c := range owed {
		if held.AmountOf(c.Denom).LT(c.Amount) {
			return fmt.Errorf("module holds %s %s, pools book %s", held.AmountOf(c.Denom), c.Denom, c.Amount)
		}
	}
	return nil
}

// tx runs one handler call the way a transaction does: on error, neither the
// AMM store nor the bank keeps anything it wrote.
func (e *ammEnv) tx(f func(ctx sdk.Context) error) error {
	cc, write := e.ctx.CacheContext()
	if err := f(cc); err != nil {
		return err
	}
	write()
	return nil
}
