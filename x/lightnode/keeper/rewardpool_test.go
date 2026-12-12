package keeper

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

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
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"

	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// mainnetPool is the lightnode module account balance measured on mainnet at
// h=2035574 with zero registered nodes: 3,011,223.771465 QOR. It has accrued
// since genesis from the 3% light-node slice of the fee split, with nothing
// eligible to consume it.
var mainnetPool = sdkmath.NewInt(3_011_223_771_465)

// windowInflow is roughly what the fee split feeds the module account over one
// 100-block distribution window at the observed ~1.9 QOR/block.
var windowInflow = sdkmath.NewInt(190_000_000)

// --- bank test double -------------------------------------------------------

// bankStub is a minimal in-memory bank: a balance per address, with module
// accounts addressed the same way the chain addresses them.
type bankStub struct {
	balances map[string]sdkmath.Int
}

func newBankStub() *bankStub {
	return &bankStub{balances: make(map[string]sdkmath.Int)}
}

func (b *bankStub) get(addr string) sdkmath.Int {
	if v, ok := b.balances[addr]; ok {
		return v
	}
	return sdkmath.ZeroInt()
}

func (b *bankStub) set(addr string, amt sdkmath.Int) { b.balances[addr] = amt }

func (b *bankStub) add(addr string, amt sdkmath.Int) { b.balances[addr] = b.get(addr).Add(amt) }

func (b *bankStub) move(from, to string, amt sdk.Coins) error {
	v := amt.AmountOf("uqor")
	if b.get(from).LT(v) {
		return fmt.Errorf("insufficient funds: %s has %s, needs %s", from, b.get(from), v)
	}
	b.balances[from] = b.get(from).Sub(v)
	b.balances[to] = b.get(to).Add(v)
	return nil
}

func (b *bankStub) SendCoinsFromModuleToModule(_ context.Context, sender, recipient string, amt sdk.Coins) error {
	return b.move(moduleAddrOf(sender), moduleAddrOf(recipient), amt)
}

func (b *bankStub) SendCoinsFromModuleToAccount(_ context.Context, sender string, recipient sdk.AccAddress, amt sdk.Coins) error {
	return b.move(moduleAddrOf(sender), recipient.String(), amt)
}

func (b *bankStub) SendCoinsFromAccountToModule(_ context.Context, sender sdk.AccAddress, recipient string, amt sdk.Coins) error {
	return b.move(sender.String(), moduleAddrOf(recipient), amt)
}

func (b *bankStub) GetBalance(_ context.Context, addr sdk.AccAddress, denom string) sdk.Coin {
	if denom != "uqor" {
		return sdk.NewCoin(denom, sdkmath.ZeroInt())
	}
	return sdk.NewCoin("uqor", b.get(addr.String()))
}

func moduleAddrOf(name string) string { return authtypes.NewModuleAddress(name).String() }

// --- harness ----------------------------------------------------------------

// setupLightnodeKeeperWithBank builds a keeper wired to a real (in-memory) bank,
// so reward distribution and claims move actual balances.
func setupLightnodeKeeperWithBank(t *testing.T) (Keeper, sdk.Context, *bankStub) {
	t.Helper()

	storeKey := storetypes.NewKVStoreKey(types.StoreKey)
	db := dbm.NewMemDB()
	stateStore := store.NewCommitMultiStore(db, log.NewNopLogger(), storemetrics.NewNoOpMetrics())
	stateStore.MountStoreWithDB(storeKey, storetypes.StoreTypeIAVL, db)
	if err := stateStore.LoadLatestVersion(); err != nil {
		t.Fatalf("load latest version: %v", err)
	}

	cdc := codec.NewProtoCodec(codectypes.NewInterfaceRegistry())
	logger := log.NewNopLogger()
	bank := newBankStub()

	k := NewKeeper(cdc, storeKey, bank, stakingStub{}, alwaysLicensed{}, logger)

	ctx := sdk.NewContext(stateStore, cmtproto.Header{Height: 1}, false, logger)
	if err := k.SetParams(ctx, types.DefaultParams()); err != nil {
		t.Fatalf("SetParams: %v", err)
	}
	return k, ctx, bank
}

// operatorAddr returns a distinct deterministic operator address.
func operatorAddr(i int) string {
	return sdk.AccAddress([]byte(fmt.Sprintf("lightnode-operator-%02d", i))).String()
}

// register onboards an operator at the given height, funding it first so the
// registration fee can be collected.
func register(t *testing.T, k Keeper, ctx sdk.Context, bank *bankStub, addr string, height int64) {
	t.Helper()
	bank.add(addr, sdkmath.NewInt(10_000_000)) // 10 QOR, covers the registration fee
	err := k.RegisterLightNode(ctx.WithBlockHeight(height), types.LightNodeInfo{
		Address:            addr,
		NodeType:           types.NodeTypeSX,
		Version:            "v1",
		Status:             types.NodeStatusActive,
		DelegatedStake:     "0",
		AccumulatedRewards: "0",
	})
	if err != nil {
		t.Fatalf("RegisterLightNode(%s) at %d: %v", addr, height, err)
	}
}

// blockTime maps a height to a wall-clock time at the measured mainnet cadence
// of 2.322 s per block, so entitlements accrue over realistic intervals.
func blockTime(height int64) time.Time {
	return time.Unix(1_767_225_600+height*2322/1000, 0).UTC()
}

// endBlock runs the module EndBlocker at the given height.
func endBlock(t *testing.T, k Keeper, ctx sdk.Context, height int64) {
	t.Helper()
	if err := k.EndBlocker(ctx.WithBlockHeight(height).WithBlockTime(blockTime(height))); err != nil {
		t.Fatalf("EndBlocker at %d: %v", height, err)
	}
}

// runUpgradeHandler does what the coordinated upgrade handler does at the plan
// height: establish the module account's accounting split. Reward accounting is
// dormant until it runs, so every case that expects a distribution must call it.
func runUpgradeHandler(t *testing.T, k Keeper, ctx sdk.Context, height int64) {
	t.Helper()
	k.EnsureRewardPoolInitialized(ctx.WithBlockHeight(height).WithBlockTime(blockTime(height)))
}

// uncapReward raises max_reward_per_block_per_node far above anything the tests
// can earn,
// so a case can exercise the accrual and liability accounting on its own without
// the rate bound interfering.
func uncapReward(t *testing.T, k Keeper, ctx sdk.Context) {
	t.Helper()
	p := k.GetParams(ctx)
	uncapped := sdkmath.NewInt(1_000_000_000_000)
	p.MaxRewardPerBlockPerNode = &uncapped
	if err := k.SetParams(ctx, p); err != nil {
		t.Fatalf("SetParams: %v", err)
	}
}

// qor renders a uqor amount as QOR, for readable failure messages.
func qor(amount sdkmath.Int) string {
	return sdkmath.LegacyNewDecFromInt(amount).QuoInt64(1_000_000).String()
}

// --- tests ------------------------------------------------------------------

// The first operator to register must NOT be credited the pool that accumulated
// while nobody was eligible. With a single eligible node the proportional split
// gives it weight/totalWeight = 1, so distributing the whole module balance
// hands one operator every QOR the module has ever received.
func TestFirstRegisteredNodeDoesNotReceiveThePreexistingPool(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)
	runUpgradeHandler(t, k, ctx, 1)

	addr := operatorAddr(1)
	register(t, k, ctx, bank, addr, 10)

	endBlock(t, k, ctx, 100)

	got := k.GetAccumulatedRewards(ctx, addr)
	if got.GTE(mainnetPool) {
		t.Fatalf("first node credited the entire pre-existing pool: %s QOR "+
			"(pool was %s QOR)", qor(got), qor(mainnetPool))
	}
	// Only the operator's own 1 QOR registration fee has arrived since the
	// upgrade, and the per-block bound holds it below even that.
	if got.GT(sdkmath.NewInt(1_000_000)) {
		t.Fatalf("credited %s QOR, more than everything that has arrived since "+
			"the upgrade", qor(got))
	}
}

// A distribution run may only hand out what the fee split has actually paid in
// since the previous run.
func TestOnlyTheAccrualSinceTheLastDistributionIsCredited(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)
	runUpgradeHandler(t, k, ctx, 1)
	uncapReward(t, k, ctx)

	addr := operatorAddr(1)
	register(t, k, ctx, bank, addr, 10)
	endBlock(t, k, ctx, 100)

	// One window of fees flows in.
	bank.add(moduleAddrOf(types.ModuleName), windowInflow)
	endBlock(t, k, ctx, 200)

	// The window's fees plus the operator's own registration fee, which also
	// arrived after the upgrade.
	want := windowInflow.Add(sdkmath.NewInt(1_000_000))
	got := k.GetAccumulatedRewards(ctx, addr)
	if !got.Equal(want) {
		t.Fatalf("credited %s QOR, want exactly the %s QOR that arrived since the upgrade",
			qor(got), qor(want))
	}
}

// Accumulated-but-unclaimed rewards are a liability still sitting in the module
// account. Distributing the whole balance again pays them out twice, leaving the
// module unable to honour the claims it has already promised.
func TestUnclaimedRewardsAreNotRedistributed(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)
	runUpgradeHandler(t, k, ctx, 1)
	uncapReward(t, k, ctx)

	addr := operatorAddr(1)
	register(t, k, ctx, bank, addr, 10)
	endBlock(t, k, ctx, 100)

	bank.add(moduleAddrOf(types.ModuleName), windowInflow)
	endBlock(t, k, ctx, 200)

	// No fees arrive in the next window, and the operator has not claimed.
	endBlock(t, k, ctx, 300)

	want := windowInflow.Add(sdkmath.NewInt(1_000_000))
	got := k.GetAccumulatedRewards(ctx, addr)
	if !got.Equal(want) {
		t.Fatalf("credited %s QOR after an empty window, want %s QOR unchanged",
			qor(got), qor(want))
	}
}

// The module must always hold enough to pay every reward it has credited.
func TestModuleStaysSolventAcrossManyDistributionRounds(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)
	runUpgradeHandler(t, k, ctx, 1)
	uncapReward(t, k, ctx)

	addrs := []string{operatorAddr(1), operatorAddr(2)}
	for _, a := range addrs {
		register(t, k, ctx, bank, a, 10)
	}

	for round := int64(1); round <= 20; round++ {
		bank.add(moduleAddrOf(types.ModuleName), windowInflow)
		endBlock(t, k, ctx, round*100)

		credited := sdkmath.ZeroInt()
		for _, a := range addrs {
			credited = credited.Add(k.GetAccumulatedRewards(ctx, a))
		}
		// Claims must be payable out of the distributable balance alone: the
		// reserved pool is not a cushion for over-crediting.
		payable := bank.get(moduleAddrOf(types.ModuleName)).Sub(k.GetRewardPool(ctx).Reserved)
		if credited.GT(payable) {
			t.Fatalf("round %d: module owes %s QOR but only %s QOR backs those claims",
				round, qor(credited), qor(payable))
		}
	}

	// Every operator can actually be paid.
	for _, a := range addrs {
		owed := k.GetAccumulatedRewards(ctx, a)
		paid, err := k.ClaimRewards(ctx, a)
		if err != nil {
			t.Fatalf("ClaimRewards(%s): %v", a, err)
		}
		if !paid.Equal(owed) {
			t.Fatalf("paid %s QOR, credited %s QOR", qor(paid), qor(owed))
		}
	}
}

// The proportional split itself is unchanged: two equally staked nodes share the
// window's accrual evenly.
func TestWindowAccrualIsSplitProportionallyBetweenNodes(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)
	runUpgradeHandler(t, k, ctx, 1)
	uncapReward(t, k, ctx)

	a, b := operatorAddr(1), operatorAddr(2)
	register(t, k, ctx, bank, a, 10)
	register(t, k, ctx, bank, b, 10)
	endBlock(t, k, ctx, 100)

	bank.add(moduleAddrOf(types.ModuleName), windowInflow)
	endBlock(t, k, ctx, 200)

	// Both registration fees also arrived after the upgrade.
	half := windowInflow.Add(sdkmath.NewInt(2_000_000)).QuoRaw(2)
	for _, addr := range []string{a, b} {
		if got := k.GetAccumulatedRewards(ctx, addr); !got.Equal(half) {
			t.Fatalf("%s credited %s QOR, want half of what arrived (%s QOR)",
				addr, qor(got), qor(half))
		}
	}
}

// Deregistering with rewards still credited must not silently destroy them: the
// coins backing them are in the module account, and the accounting has to stay
// consistent either way.
func TestDeregisterPaysOutUnclaimedRewards(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)
	runUpgradeHandler(t, k, ctx, 1)
	uncapReward(t, k, ctx)

	addr := operatorAddr(1)
	register(t, k, ctx, bank, addr, 10)
	endBlock(t, k, ctx, 100)

	bank.add(moduleAddrOf(types.ModuleName), windowInflow)
	endBlock(t, k, ctx, 200)

	before := bank.get(addr)
	owed := k.GetAccumulatedRewards(ctx, addr)
	if !owed.IsPositive() {
		t.Fatalf("precondition: operator should have unclaimed rewards, got %s", owed)
	}

	if err := k.DeregisterLightNode(ctx.WithBlockHeight(210), addr); err != nil {
		t.Fatalf("DeregisterLightNode: %v", err)
	}

	if got := bank.get(addr).Sub(before); !got.Equal(owed) {
		t.Fatalf("deregistration paid out %s QOR, want the %s QOR credited",
			qor(got), qor(owed))
	}
}

// --- reserved pool release --------------------------------------------------

// treasuryAddr is a stand-in for wherever governance decides the reserved pool
// should go.
func treasuryAddr() string { return sdk.AccAddress([]byte("qorechain-treasury--")).String() }

// Releasing to a destination moves the coins out of the module account and
// shrinks the reserved pool by the same amount.
func TestReserveReleaseToDestinationMovesCoinsOutOfTheModule(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)
	runUpgradeHandler(t, k, ctx, 1)
	endBlock(t, k, ctx, 100) // takes the snapshot

	amount := sdkmath.NewInt(1_000_000_000_000) // 1M QOR
	if err := k.ReleaseReserve(ctx, amount, treasuryAddr()); err != nil {
		t.Fatalf("ReleaseReserve: %v", err)
	}

	if got := bank.get(treasuryAddr()); !got.Equal(amount) {
		t.Fatalf("destination received %s QOR, want %s QOR", qor(got), qor(amount))
	}
	if got := bank.get(moduleAddrOf(types.ModuleName)); !got.Equal(mainnetPool.Sub(amount)) {
		t.Fatalf("module holds %s QOR, want %s QOR", qor(got), qor(mainnetPool.Sub(amount)))
	}
	if got := k.GetRewardPool(ctx).Reserved; !got.Equal(mainnetPool.Sub(amount)) {
		t.Fatalf("reserved is %s QOR, want %s QOR", qor(got), qor(mainnetPool.Sub(amount)))
	}
	// Releasing elsewhere must not turn the rest into light-node rewards.
	if got := k.DistributableRewards(ctx); !got.IsZero() {
		t.Fatalf("distributable is %s QOR, want zero", qor(got))
	}
}

// Releasing with no destination leaves the coins in the module account and hands
// them to light nodes through the ordinary distribution - earmarked as payable,
// so the settlement sweep does not simply reserve them again on the next run.
func TestReserveReleaseWithoutDestinationBecomesPayable(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)
	runUpgradeHandler(t, k, ctx, 1)

	addr := operatorAddr(1)
	register(t, k, ctx, bank, addr, 10)
	endBlock(t, k, ctx, 100)

	reservedBefore := k.GetRewardPool(ctx).Reserved
	amount := sdkmath.NewInt(1_000_000_000_000) // 1M QOR
	if err := k.ReleaseReserve(ctx, amount, ""); err != nil {
		t.Fatalf("ReleaseReserve: %v", err)
	}

	pool := k.GetRewardPool(ctx)
	if !pool.Payable.Equal(amount) {
		t.Fatalf("payable is %s QOR after releasing into distribution, want %s QOR",
			qor(pool.Payable), qor(amount))
	}
	if !pool.Reserved.Equal(reservedBefore.Sub(amount)) {
		t.Fatalf("reserved is %s QOR, want %s QOR (less the released amount)",
			qor(pool.Reserved), qor(reservedBefore.Sub(amount)))
	}

	// Operators earn it over time at the capped rate, and it is not swept back.
	creditedBefore := k.GetAccumulatedRewards(ctx, addr)
	for i := int64(2); i <= 20; i++ {
		endBlock(t, k, ctx, i*100)
	}

	credited := k.GetAccumulatedRewards(ctx, addr).Sub(creditedBefore)
	if !credited.IsPositive() {
		t.Fatal("released amount earned nothing over 19 windows")
	}
	if remaining := k.GetRewardPool(ctx).Payable; !remaining.Equal(amount.Sub(credited)) {
		t.Fatalf("payable is %s QOR, want %s QOR (released less earned)",
			qor(remaining), qor(amount.Sub(credited)))
	}
}

// The reserved pool is a ceiling: a release cannot invent QOR that is not there.
func TestReserveReleaseCannotExceedTheReservedPool(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)
	runUpgradeHandler(t, k, ctx, 1)
	endBlock(t, k, ctx, 100)

	err := k.ReleaseReserve(ctx, mainnetPool.AddRaw(1), treasuryAddr())
	if err == nil {
		t.Fatal("released more than the reserved pool holds, want an error")
	}
	if got := bank.get(treasuryAddr()); !got.IsZero() {
		t.Fatalf("failed release still moved %s QOR", qor(got))
	}
	if got := k.GetRewardPool(ctx).Reserved; !got.Equal(mainnetPool) {
		t.Fatalf("failed release changed reserved to %s QOR", qor(got))
	}
}

// Only the governance authority may move the reserved pool. Anyone else asking
// must be refused, and nothing may move.
func TestReleaseReserveRejectsNonGovernanceAuthority(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)
	runUpgradeHandler(t, k, ctx, 1)
	endBlock(t, k, ctx, 100)

	_, err := NewMsgServer(k).ReleaseReserve(ctx, &types.MsgReleaseLightNodeReserve{
		Authority:   operatorAddr(1),
		Amount:      mainnetPool.String(),
		Destination: treasuryAddr(),
	})
	if err == nil {
		t.Fatal("a non-governance account released the reserved pool, want an error")
	}
	if got := bank.get(treasuryAddr()); !got.IsZero() {
		t.Fatalf("rejected release still moved %s QOR", qor(got))
	}
}

// A governance-authored release goes through.
func TestReleaseReserveAcceptsGovernanceAuthority(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)
	runUpgradeHandler(t, k, ctx, 1)
	endBlock(t, k, ctx, 100)

	_, err := NewMsgServer(k).ReleaseReserve(ctx, &types.MsgReleaseLightNodeReserve{
		Authority:   k.Authority(),
		Amount:      mainnetPool.String(),
		Destination: treasuryAddr(),
	})
	if err != nil {
		t.Fatalf("ReleaseReserve by governance: %v", err)
	}
	if got := bank.get(treasuryAddr()); !got.Equal(mainnetPool) {
		t.Fatalf("destination received %s QOR, want the whole reserved pool (%s QOR)",
			qor(got), qor(mainnetPool))
	}
	if got := k.GetRewardPool(ctx).Reserved; !got.IsZero() {
		t.Fatalf("reserved is %s QOR after releasing all of it", qor(got))
	}
}

// The split has to be observable from outside the chain, otherwise there is no
// way to tell a reserved pool from distributable rewards on a running network.
func TestRewardPoolQueryReportsTheSplit(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)
	runUpgradeHandler(t, k, ctx, 1)
	uncapReward(t, k, ctx)

	addr := operatorAddr(1)
	register(t, k, ctx, bank, addr, 10)
	endBlock(t, k, ctx, 100)

	bank.add(moduleAddrOf(types.ModuleName), windowInflow)
	endBlock(t, k, ctx, 200)

	res, err := NewQueryServer(k).RewardPool(ctx, &types.QueryRewardPoolRequest{})
	if err != nil {
		t.Fatalf("RewardPool query: %v", err)
	}

	reserved := mainnetPool
	outstanding := windowInflow.Add(sdkmath.NewInt(1_000_000)) // window fees + registration fee
	for _, c := range []struct {
		field string
		got   string
		want  sdkmath.Int
	}{
		{"balance", res.Balance, reserved.Add(outstanding)},
		{"reserved", res.Reserved, reserved},
		{"outstanding", res.Outstanding, outstanding},
		{"payable", res.Payable, sdkmath.ZeroInt()},
		{"distributable", res.Distributable, sdkmath.ZeroInt()},
	} {
		if c.got != c.want.String() {
			t.Fatalf("%s = %s, want %s", c.field, c.got, c.want)
		}
	}
}

// The snapshot must come from the upgrade handler, not from the EndBlocker.
// Before it runs the module is dormant; after it runs, distribution is live and
// the pre-existing pool is reserved.
func TestSnapshotComesFromTheUpgradeHandler(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)

	// Dormant: blocks run, nothing is established.
	endBlock(t, k, ctx, 100)
	if k.GetRewardPool(ctx).Initialized {
		t.Fatal("EndBlocker established the reward pool; only the upgrade handler may")
	}

	const upgradeHeight = int64(2_100_000)
	runUpgradeHandler(t, k, ctx, upgradeHeight)

	pool := k.GetRewardPool(ctx)
	if !pool.Initialized {
		t.Fatal("upgrade handler did not establish the reward pool")
	}
	if !pool.Reserved.Equal(mainnetPool) {
		t.Fatalf("reserved %s QOR at the upgrade, want the whole %s QOR pool",
			qor(pool.Reserved), qor(mainnetPool))
	}

	// An operator onboarding straight afterwards earns only what accrues.
	addr := operatorAddr(1)
	register(t, k, ctx, bank, addr, upgradeHeight+1)
	bank.add(moduleAddrOf(types.ModuleName), epochLump)
	endBlock(t, k, ctx, upgradeHeight+100)

	if credited := k.GetAccumulatedRewards(ctx, addr); credited.GT(epochLump) {
		t.Fatalf("credited %s QOR, more than the epoch that accrued", qor(credited))
	}
}

// A governance release before the split exists must be refused rather than
// quietly establishing it at whatever height the message happens to execute.
func TestReleaseBeforeTheUpgradeIsRefused(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)

	if err := k.ReleaseReserve(ctx, sdkmath.NewInt(1_000_000), treasuryAddr()); err == nil {
		t.Fatal("released reserve before the accounting existed, want an error")
	}
	if k.GetRewardPool(ctx).Initialized {
		t.Fatal("refused release still established the reward pool")
	}
}

// --- rate cap ---------------------------------------------------------------

// epochLump is what the fee split actually pays into the module account: one
// lump per inflation epoch (~43,200 blocks, ~27.9 h), measured on mainnet as
// 64,564 QOR landing between h=2030000 and h=2031000. Between lumps the module
// receives only transaction fees - 0.021 QOR over ~3,700 blocks. The commonly
// quoted "1.9 QOR/block" is this lump amortised, not a per-block flow.
var epochLump = sdkmath.NewInt(64_564_186_800)

// Reserving the historical pool is not enough on its own. Fees keep arriving
// while nobody is registered, and if that accrual stays merely distributable it
// rebuilds the same prize: the first operator to register collects everything
// banked since the upgrade.
func TestAccrualWhileNobodyIsRegisteredIsReservedNotBanked(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)
	runUpgradeHandler(t, k, ctx, 1)
	endBlock(t, k, ctx, 100)

	// A month of epoch lumps arrives with no light node registered.
	for round := int64(2); round <= 30; round++ {
		bank.add(moduleAddrOf(types.ModuleName), epochLump)
		endBlock(t, k, ctx, round*100)
	}

	banked := k.DistributableRewards(ctx)
	if !banked.IsZero() {
		t.Fatalf("%s QOR is sitting distributable with nobody registered; the first "+
			"operator to register collects it", qor(banked))
	}

	addr := operatorAddr(1)
	register(t, k, ctx, bank, addr, 3001)
	endBlock(t, k, ctx, 3100)

	if credited := k.GetAccumulatedRewards(ctx, addr); credited.GT(epochLump) {
		t.Fatalf("first operator credited %s QOR, more than a single epoch's accrual",
			qor(credited))
	}
}

// A node's pay must be bounded by a rate on its own stake, not by whatever
// happens to be in the pot. The inflow is a once-per-epoch lump, so 431 of every
// 432 distribution windows carry nothing and one carries 64,564 QOR: without a
// rate bound, being registered during that one window IS the prize.
func TestEpochLumpIsNotHandedToWhoeverIsRegisteredInThatWindow(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)
	runUpgradeHandler(t, k, ctx, 1)

	addr := operatorAddr(1)
	register(t, k, ctx, bank, addr, 10)
	endBlock(t, k, ctx, 100)

	reservedBefore := k.GetRewardPool(ctx).Reserved
	creditedBefore := k.GetAccumulatedRewards(ctx, addr)
	accrued := k.DistributableRewards(ctx).Add(epochLump)
	bank.add(moduleAddrOf(types.ModuleName), epochLump)
	endBlock(t, k, ctx, 200)

	// stakingStub bonds 10,000 QOR; at the default 0.15/year over one ~232 s
	// window that is a fraction of a QOR, not 64,564 of them.
	credited := k.GetAccumulatedRewards(ctx, addr).Sub(creditedBefore)
	if credited.GT(sdkmath.NewInt(1_000_000)) {
		t.Fatalf("credited %s QOR from one epoch lump; the bound did not bind", qor(credited))
	}
	if !credited.IsPositive() {
		t.Fatalf("credited nothing at all; the operator should earn its capped rate")
	}

	swept := k.GetRewardPool(ctx).Reserved.Sub(reservedBefore)
	if !swept.Equal(accrued.Sub(credited)) {
		t.Fatalf("swept %s QOR to reserved, want the unearned remainder %s QOR",
			qor(swept), qor(accrued.Sub(credited)))
	}
}

// A node at full uptime earns the intended ~2,000 QOR a month and no more,
// however much is in the pot.
func TestActiveNodeEarnsTheIntendedMonthlyCap(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)
	runUpgradeHandler(t, k, ctx, 1000)

	addr := operatorAddr(1)
	register(t, k, ctx, bank, addr, 1000)

	// A month of operation at the 2.22 s/block cadence the cap was sized against.
	// The node heartbeats on its 1,000-block cadence or the grace check would
	// mark it inactive, and every window carries far more than it may earn.
	const blocksPerMonth = int64(2_592_000 * 100 / 222)
	for h := int64(2000); h <= 1000+blocksPerMonth; h += 1000 {
		bank.add(moduleAddrOf(types.ModuleName), epochLump)
		beat(t, k, ctx.WithBlockTime(blockTime(h)), addr, h)
		endBlock(t, k, ctx, h)
	}

	credited := k.GetAccumulatedRewards(ctx, addr)
	want := sdkmath.NewInt(2_000_000_000) // 2,000 QOR
	lo, hi := want.MulRaw(99).QuoRaw(100), want.MulRaw(101).QuoRaw(100)
	if credited.LT(lo) || credited.GT(hi) {
		t.Fatalf("earned %s QOR in a month, want ~%s QOR", qor(credited), qor(want))
	}
}

// Uptime scales the bound rather than merely gating it: a node just over the
// eligibility floor earns proportionally less than a flawless one.
func TestUptimeScalesTheRewardBound(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)
	runUpgradeHandler(t, k, ctx, 1000)

	perfect, patchy := operatorAddr(1), operatorAddr(2)
	register(t, k, ctx, bank, perfect, 1000)
	register(t, k, ctx, bank, patchy, 1000)

	// Both beat every window; the patchy one starts one expectation in arrears,
	// so it runs at a lower uptime factor throughout.
	if err := k.setLightNode(ctx, func() types.LightNodeInfo {
		info, _ := k.GetLightNode(ctx, patchy)
		info.TotalHeartbeats, info.ExpectedHeartbeats = 17, 20 // 0.85
		return info
	}()); err != nil {
		t.Fatalf("setLightNode: %v", err)
	}

	bank.add(moduleAddrOf(types.ModuleName), epochLump)
	endBlock(t, k, ctx, 2000)

	a, b := k.GetAccumulatedRewards(ctx, perfect), k.GetAccumulatedRewards(ctx, patchy)
	if !a.IsPositive() || !b.IsPositive() {
		t.Fatalf("both nodes should earn something: perfect=%s patchy=%s", a, b)
	}
	// 0.85 of the bound, within truncation.
	want := sdkmath.LegacyNewDecFromInt(a).MulInt64(85).QuoInt64(100).TruncateInt()
	if b.Sub(want).Abs().GT(sdkmath.NewInt(10)) {
		t.Fatalf("patchy node earned %s uqor, want ~%s uqor (0.85 of the perfect node's %s)",
			b, want, a)
	}
}

// After any settlement nothing may be left dangling as distributable: whatever
// was not earned is reserved, so it cannot become a prize for a later arrival.
func TestNothingIsLeftDistributableAfterASettlement(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)
	runUpgradeHandler(t, k, ctx, 1)

	addr := operatorAddr(1)
	register(t, k, ctx, bank, addr, 10)

	for round := int64(1); round <= 10; round++ {
		bank.add(moduleAddrOf(types.ModuleName), epochLump)
		endBlock(t, k, ctx, round*100)
		if got := k.DistributableRewards(ctx); !got.IsZero() {
			t.Fatalf("round %d: %s QOR left distributable after settling", round, qor(got))
		}
	}
}

// Params stored before max_reward_rate existed decode with a nil rate. Reading
// them must fall back to the default, not panic in EndBlocker and halt the chain.
func TestStoredParamsWithoutMaxRewardRateFallBackToDefault(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)
	runUpgradeHandler(t, k, ctx, 1)

	// Write the pre-upgrade params JSON directly: every field except the new one.
	legacy := `{"registration_fee":"1000000","heartbeat_interval":1000,` +
		`"min_delegated_stake":"1000000000","reward_share":"0.030000000000000000",` +
		`"min_uptime_for_rewards":"0.800000000000000000","max_light_nodes":10000,` +
		`"heartbeat_grace_period":100}`
	ctx.KVStore(k.storeKey).Set(types.ParamsKey, []byte(legacy))

	if got := k.GetParams(ctx).MaxRewardPerBlock(); !got.Equal(sdkmath.NewInt(1713)) {
		t.Fatalf("pre-upgrade params must read the default bound, got %s", got)
	}
	// And they must be written back in the shape the history holds: a
	// SetParams of what was read must not materialise the new field.
	if err := k.SetParams(ctx, k.GetParams(ctx)); err != nil {
		t.Fatalf("SetParams: %v", err)
	}
	if got := string(ctx.KVStore(k.storeKey).Get(types.ParamsKey)); got != legacy {
		t.Fatalf("params bytes changed on a read-then-write round trip:\n got %s\nwant %s", got, legacy)
	}

	addr := operatorAddr(1)
	register(t, k, ctx, bank, addr, 10)
	endBlock(t, k, ctx, 100)
	bank.add(moduleAddrOf(types.ModuleName), epochLump)
	endBlock(t, k, ctx, 200) // must not panic
}

// --- upgrade determinism ----------------------------------------------------

// storeHash commits the multistore and returns the resulting hash, which is what
// the app hash is derived from.
func storeHash(t *testing.T, ctx sdk.Context) []byte {
	t.Helper()
	cms, ok := ctx.MultiStore().(interface{ Commit() storetypes.CommitID })
	if !ok {
		t.Fatal("test multistore does not support Commit")
	}
	return cms.Commit().Hash
}

// Blocks below the upgrade height must produce byte-identical state under the
// new binary, or every node that replays history - from the published archive,
// or from a state-sync snapshot older than the upgrade - diverges on app hash
// and halts. Taking the reserve snapshot on "the first block this process
// executes" makes the write depend on when the binary started rather than on
// chain state, which is a fork.
func TestPreUpgradeBlocksWriteNoState(t *testing.T) {
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)

	before := storeHash(t, ctx)

	// A node replaying pre-upgrade history with the new binary.
	for h := int64(100); h <= 2000; h += 100 {
		endBlock(t, k, ctx, h)
	}

	if after := storeHash(t, ctx); !bytes.Equal(before, after) {
		t.Fatalf("replaying pre-upgrade blocks changed state: %X -> %X\n"+
			"reward pool record: %+v", before, after, k.GetRewardPool(ctx))
	}
}
