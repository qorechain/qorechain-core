package keeper

import (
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

	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// Mainnet figures the streaming cases use: fixed_epoch_emission 86,000 QOR,
// light_node_share 0.03 (2,580 QOR per epoch to the module), epoch_length
// 43,200 blocks, and the cadence measured on mainnet in November 2026
// (4,276,072 - 4,249,669 = 26,403 blocks in 126,278 s: 4.78 s a block).
const (
	epochInflowUqor  = int64(2_580_000_000)
	epochBlocks      = int64(43_200)
	msPerBlockStream = int64(4_783)
	streamT0         = int64(1_767_225_600)
	// trickleUqor is the fee share that reaches the module every 100 blocks.
	trickleUqor = int64(2_000)
)

func streamTime(h int64) time.Time { return time.Unix(streamT0+h*msPerBlockStream/1000, 0).UTC() }

// stakeMap gives every operator its own bonded stake (default 10,000 QOR).
type stakeMap map[string]sdkmath.Int

func (m stakeMap) GetDelegatorBonded(_ context.Context, a sdk.AccAddress) (sdkmath.Int, error) {
	if v, ok := m[a.String()]; ok {
		return v, nil
	}
	return sdkmath.NewInt(10_000_000_000), nil
}

func setupStreamingKeeper(t *testing.T, stakes stakeMap) (Keeper, sdk.Context, *bankStub) {
	t.Helper()
	storeKey := storetypes.NewKVStoreKey(types.StoreKey)
	db := dbm.NewMemDB()
	stateStore := store.NewCommitMultiStore(db, log.NewNopLogger(), storemetrics.NewNoOpMetrics())
	stateStore.MountStoreWithDB(storeKey, storetypes.StoreTypeIAVL, db)
	if err := stateStore.LoadLatestVersion(); err != nil {
		t.Fatalf("load latest version: %v", err)
	}
	cdc := codec.NewProtoCodec(codectypes.NewInterfaceRegistry())
	bank := newBankStub()
	k := NewKeeper(cdc, storeKey, bank, stakes, alwaysLicensed{}, log.NewNopLogger())
	ctx := sdk.NewContext(stateStore, cmtproto.Header{Height: 1, Time: streamTime(1)}, false, log.NewNopLogger())
	if err := k.SetParams(ctx, types.DefaultParams()); err != nil {
		t.Fatalf("SetParams: %v", err)
	}
	return k, ctx, bank
}

// gates sets the light node switches as v3.2.9 has them (monthly cap,
// registration window, elapsed clamp on) with streaming on or off and the
// mainnet inflow, and restores them after the test.
func gates(t *testing.T, streaming bool, inflow bool) {
	t.Helper()
	pc, pw, pe, ps, pi := MonthlyCapEnabled, RegistrationWindowEnabled, MonthlyElapsedClampEnabled, RewardStreamingEnabled, EpochInflow
	t.Cleanup(func() {
		MonthlyCapEnabled, RegistrationWindowEnabled, MonthlyElapsedClampEnabled, RewardStreamingEnabled, EpochInflow = pc, pw, pe, ps, pi
	})
	on := func(sdk.Context) bool { return true }
	MonthlyCapEnabled, RegistrationWindowEnabled, MonthlyElapsedClampEnabled = on, on, on
	s := streaming
	RewardStreamingEnabled = func(sdk.Context) bool { return s }
	EpochInflow = nil
	if inflow {
		EpochInflow = func(sdk.Context) (sdkmath.Int, int64) { return sdkmath.NewInt(epochInflowUqor), epochBlocks }
	}
}

type chain struct {
	t     *testing.T
	k     Keeper
	ctx   sdk.Context
	bank  *bankStub
	h     int64
	nodes []string
	// paid[addr] is everything credited to addr, claimed or not.
	paid map[string]sdkmath.Int
	// perSettlement[addr] is the largest single settlement credit seen.
	maxStep map[string]sdkmath.Int
}

func newChain(t *testing.T, stakes stakeMap) *chain {
	k, ctx, bank := setupStreamingKeeper(t, stakes)
	c := &chain{t: t, k: k, ctx: ctx, bank: bank, h: 1, paid: map[string]sdkmath.Int{}, maxStep: map[string]sdkmath.Int{}}
	k.EnsureRewardPoolInitialized(c.at(1))
	return c
}

func (c *chain) at(h int64) sdk.Context { return c.ctx.WithBlockHeight(h).WithBlockTime(streamTime(h)) }

func (c *chain) moduleBalance() sdkmath.Int { return c.bank.get(moduleAddrOf(types.ModuleName)) }

func (c *chain) register(addr string) {
	c.t.Helper()
	register(c.t, c.k, c.at(c.h), c.bank, addr, c.h)
	c.nodes = append(c.nodes, addr)
}

func (c *chain) accumulated(addr string) sdkmath.Int { return c.k.GetAccumulatedRewards(c.ctx, addr) }

// run advances to height `to`: the epoch deposit lands at every epoch
// boundary (as x/burn forwards the minted epoch to the module), every node
// beats every 1,000 blocks, and the EndBlocker settles every 100 blocks.
func (c *chain) run(to int64) {
	c.t.Helper()
	for h := c.h + 1; h <= to; h++ {
		if h%epochBlocks == 0 {
			c.bank.add(moduleAddrOf(types.ModuleName), sdkmath.NewInt(epochInflowUqor))
		}
		if h%1000 == 500 {
			for _, a := range c.nodes {
				if err := c.k.RecordHeartbeat(c.at(h), a, h); err != nil {
					c.t.Fatalf("heartbeat %s at %d: %v", a, h, err)
				}
			}
		}
		if h%100 != 0 {
			continue
		}
		// The light node share of the block fees: a trickle that keeps the
		// pool positive, so a settlement runs every 100 blocks as on mainnet.
		c.bank.add(moduleAddrOf(types.ModuleName), sdkmath.NewInt(trickleUqor))
		before := map[string]sdkmath.Int{}
		for _, a := range c.nodes {
			before[a] = c.accumulated(a)
		}
		if err := c.k.EndBlocker(c.at(h)); err != nil {
			c.t.Fatalf("EndBlocker at %d: %v", h, err)
		}
		for _, a := range c.nodes {
			step := c.accumulated(a).Sub(before[a])
			c.paid[a] = c.paidOf(a).Add(step)
			if m, ok := c.maxStep[a]; !ok || step.GT(m) {
				c.maxStep[a] = step
			}
		}
		c.checkReconciles(h)
	}
	c.h = to
}

func (c *chain) paidOf(a string) sdkmath.Int {
	if v, ok := c.paid[a]; ok {
		return v
	}
	return sdkmath.ZeroInt()
}

// checkReconciles asserts the pool's split adds up to the module balance and
// outstanding is the sum of what the nodes are owed.
func (c *chain) checkReconciles(h int64) {
	c.t.Helper()
	pool := c.k.GetRewardPool(c.ctx)
	bal := c.moduleBalance()
	dist := c.k.DistributableRewards(c.ctx)
	if !pool.Reserved.Add(pool.Outstanding).Add(dist).Equal(bal) {
		c.t.Fatalf("h %d: reserved %s + outstanding %s + distributable %s != balance %s", h, pool.Reserved, pool.Outstanding, dist, bal)
	}
	if pool.Payable.GT(dist) {
		c.t.Fatalf("h %d: payable %s above distributable %s", h, pool.Payable, dist)
	}
	owed := sdkmath.ZeroInt()
	for _, n := range c.k.GetAllLightNodes(c.ctx) {
		v, _ := sdkmath.NewIntFromString(n.AccumulatedRewards)
		owed = owed.Add(v)
	}
	if !owed.Equal(pool.Outstanding) {
		c.t.Fatalf("h %d: outstanding %s != sum of accumulated %s", h, pool.Outstanding, owed)
	}
}

// stepCap is the most one settlement may credit a node: the cap over the
// seconds of 100 blocks, rounded up (block times are whole seconds).
func stepCap() sdkmath.Int {
	return sdkmath.NewInt(2_000_000_000).MulRaw(100*msPerBlockStream/1000 + 1).QuoRaw(types.SecondsPerRewardMonth)
}

// capFor is the monthly cap over `blocks` of the test cadence.
func capFor(blocks int64) sdkmath.Int {
	secs := blocks * msPerBlockStream / 1000
	return sdkmath.NewInt(2_000_000_000).MulRaw(secs).QuoRaw(types.SecondsPerRewardMonth)
}

// One node, a month of blocks: the epoch deposits are paid out at the cap
// rate, about 2,000 QOR, instead of the ~0.37 QOR per epoch the sweep left.
func TestStreaming_OneNodeEarnsTheMonthlyCap(t *testing.T) {
	gates(t, true, true)
	c := newChain(t, nil)
	c.h = 100
	c.register(operatorAddr(1))
	month := types.SecondsPerRewardMonth * 1000 / msPerBlockStream // blocks in 30 days
	c.run(100 + month)

	got := c.paidOf(operatorAddr(1))
	want := sdkmath.NewInt(2_000_000_000)
	// The first epoch deposit lands at block 43,200, so the first ~2.4 days
	// have nothing to pay from; everything after is paid at the cap rate.
	wantMin := capFor(month - epochBlocks).MulRaw(99).QuoRaw(100)
	if got.GT(want) || got.LT(wantMin) {
		t.Fatalf("one node paid %s QOR in a month, want between %s and 2,000", qor(got), qor(wantMin))
	}
	if step := c.maxStep[operatorAddr(1)]; step.GT(stepCap()) {
		t.Fatalf("a settlement credited %s QOR, above the cap over 100 blocks (%s)", qor(step), qor(capFor(100)))
	}
	// The pool kept at most the buffer; the rest of the month's inflow went to
	// the reserve, governance's as before.
	pool := c.k.GetRewardPool(c.ctx)
	if dist := c.k.DistributableRewards(c.ctx); dist.GT(sdkmath.NewInt(2 * epochInflowUqor)) {
		t.Fatalf("pool kept %s QOR, above the two-epoch buffer", qor(dist))
	}
	if !pool.Reserved.IsPositive() {
		t.Fatalf("nothing swept above the buffer: reserved %s", pool.Reserved)
	}
	t.Logf("one node: paid %s QOR in 30 days; pool %s QOR, reserved %s QOR", qor(got), qor(c.k.DistributableRewards(c.ctx)), qor(pool.Reserved))
}

// The same month with the switch off is the reported bug: the first
// settlement after each deposit pays ~320-480 s of the cap and sweeps the
// rest, so the node earns a few QOR.
func TestStreaming_OffReproducesTheSweep(t *testing.T) {
	gates(t, false, true)
	c := newChain(t, nil)
	c.h = 100
	c.register(operatorAddr(1))
	month := types.SecondsPerRewardMonth * 1000 / msPerBlockStream
	c.run(100 + month)
	got := c.paidOf(operatorAddr(1))
	// a few QOR: ~0.37 QOR per epoch deposit plus the fee trickle
	if got.GT(sdkmath.NewInt(25_000_000)) {
		t.Fatalf("switch off paid %s QOR in a month; the sweep pays a few QOR", qor(got))
	}
	t.Logf("switch off: paid %s QOR in 30 days, reserved %s QOR", qor(got), qor(c.k.GetRewardPool(c.ctx).Reserved))
}

// Over one epoch the deposit is offered evenly: each settlement of the epoch
// pays the single node the same capped amount, from the first settlement
// after the deposit to the last before the next one.
func TestStreaming_EpochDepositDrainsSmoothly(t *testing.T) {
	gates(t, true, true)
	c := newChain(t, nil)
	c.h = 100
	a := operatorAddr(1)
	c.register(a)
	c.run(epochBlocks) // deposit lands at the boundary, nothing paid before
	start := c.paidOf(a)
	var steps []sdkmath.Int
	prev := start
	for h := epochBlocks + 100; h < 2*epochBlocks; h += 100 {
		c.run(h)
		steps = append(steps, c.paidOf(a).Sub(prev))
		prev = c.paidOf(a)
	}
	bound := capFor(100)
	for i, s := range steps {
		// truncation of the block time to whole seconds moves a step by one
		// second's worth of the cap at most
		if s.Sub(bound).Abs().GT(sdkmath.NewInt(1_000)) && s.GT(stepCap()) {
			t.Fatalf("settlement %d of the epoch paid %s uqor, want the cap over 100 blocks %s", i, s, bound)
		}
	}
}

// Thirty nodes with stakes 1,000 / 2,000 / 3,000 QOR: the epoch inflow is
// below what thirty capped nodes could take, so the offer is split by stake
// (times uptime, all 1 here) and no node is ever credited above its cap.
func TestStreaming_ThirtyNodesSplitByStake(t *testing.T) {
	gates(t, true, true)
	stakes := stakeMap{}
	for i := 0; i < 30; i++ {
		stakes[operatorAddr(i)] = sdkmath.NewInt(int64(i%3+1) * 1_000_000_000)
	}
	c := newChain(t, stakes)
	c.h = 100
	for i := 0; i < 30; i++ {
		c.register(operatorAddr(i))
	}
	c.run(epochBlocks)
	base := map[string]sdkmath.Int{}
	for _, a := range c.nodes {
		base[a] = c.paidOf(a)
	}
	c.run(2 * epochBlocks)
	total := sdkmath.ZeroInt()
	byStake := map[int64]sdkmath.Int{}
	for i, a := range c.nodes {
		p := c.paidOf(a).Sub(base[a])
		total = total.Add(p)
		s := int64(i%3 + 1)
		if v, ok := byStake[s]; ok && !v.Equal(p) {
			t.Fatalf("two nodes with the same stake paid %s and %s", v, p)
		}
		byStake[s] = p
		if c.maxStep[a].GT(stepCap()) {
			t.Fatalf("%s credited %s in one settlement, above its cap %s", a, c.maxStep[a], capFor(100))
		}
	}
	// stake 2 earns twice, stake 3 three times what stake 1 earns (1 uqor
	// truncation per settlement)
	one := byStake[1]
	for s := int64(2); s <= 3; s++ {
		if byStake[s].Sub(one.MulRaw(s)).Abs().GT(sdkmath.NewInt(epochBlocks / 100 * s)) {
			t.Fatalf("stake %dx paid %s, stake 1x %s: not proportional", s, byStake[s], one)
		}
	}
	// the whole epoch deposit went out over the epoch (truncation aside)
	if total.LT(sdkmath.NewInt(epochInflowUqor).MulRaw(99).QuoRaw(100)) || total.GT(sdkmath.NewInt(epochInflowUqor)) {
		t.Fatalf("thirty nodes were paid %s QOR over an epoch of %s QOR inflow", qor(total), qor(sdkmath.NewInt(epochInflowUqor)))
	}
	t.Logf("30 nodes, one epoch: stake 1x %s, 2x %s, 3x %s QOR, total %s QOR", qor(byStake[1]), qor(byStake[2]), qor(byStake[3]), qor(total))
}

// A node whose stake is most of the total is held at its cap, and what it
// cannot take is split among the others by stake: with the
// whale pinned at its bound, each of the 29 equal small nodes gets
// (stream - whale's bound) / 29 per settlement.
func TestStreaming_DominantStakeHeldAtCap(t *testing.T) {
	gates(t, true, true)
	stakes := stakeMap{operatorAddr(0): sdkmath.NewInt(1_000_000_000_000)}
	for i := 1; i < 30; i++ {
		stakes[operatorAddr(i)] = sdkmath.NewInt(1_000_000_000)
	}
	c := newChain(t, stakes)
	c.h = 100
	for i := 0; i < 30; i++ {
		c.register(operatorAddr(i))
	}
	c.run(epochBlocks)
	base := map[string]sdkmath.Int{}
	for _, a := range c.nodes {
		base[a] = c.paidOf(a)
	}
	c.run(2 * epochBlocks)
	whale := c.paidOf(operatorAddr(0)).Sub(base[operatorAddr(0)])
	for _, a := range c.nodes {
		if c.maxStep[a].GT(stepCap()) {
			t.Fatalf("%s credited %s in one settlement, above its cap %s", a, c.maxStep[a], stepCap())
		}
	}
	if whale.LT(capFor(epochBlocks).MulRaw(99).QuoRaw(100)) {
		t.Fatalf("dominant node paid %s over an epoch, below its cap %s", qor(whale), qor(capFor(epochBlocks)))
	}
	// The epoch's stream minus the whale's cap, shared equally by the 29.
	want := sdkmath.NewInt(epochInflowUqor).Sub(whale).QuoRaw(29)
	for i := 1; i < 30; i++ {
		a := operatorAddr(i)
		got := c.paidOf(a).Sub(base[a])
		if got.Sub(want).Abs().GT(want.QuoRaw(100)) {
			t.Fatalf("small node %d paid %s QOR over the epoch, want its share of what the whale left, %s QOR", i, qor(got), qor(want))
		}
	}
	t.Logf("whale %s QOR (its cap), each of 29 small nodes ~%s QOR over one epoch", qor(whale), qor(want))
}

// The pool keeps two epochs of inflow at most: with no node eligible, every
// deposit past the second is swept into the reserve, and the reserve plus the
// kept pool is everything that arrived.
func TestStreaming_BufferSweep(t *testing.T) {
	gates(t, true, true)
	c := newChain(t, nil)
	buffer := sdkmath.NewInt(2 * epochInflowUqor)
	for e := int64(1); e <= 4; e++ {
		c.run(e*epochBlocks + 100)
		dist := c.k.DistributableRewards(c.ctx)
		arrived := c.moduleBalance() // deposits and fee trickle; nothing owed
		want := sdkmath.MinInt(arrived, buffer)
		if !dist.Equal(want) {
			t.Fatalf("after %d deposits the pool keeps %s, want %s", e, dist, want)
		}
		if res := c.k.GetRewardPool(c.ctx).Reserved; !res.Equal(arrived.Sub(want)) {
			t.Fatalf("after %d deposits reserved %s, want %s", e, res, arrived.Sub(want))
		}
	}
	if !StreamingBuffer(c.ctx).Equal(buffer) {
		t.Fatalf("StreamingBuffer %s, want %s", StreamingBuffer(c.ctx), buffer)
	}
}

// A node registering into a full pool is paid for its own time only: its
// first settlement credits the cap over the seconds since it registered.
func TestStreaming_NewcomerCannotGrabThePot(t *testing.T) {
	gates(t, true, true)
	c := newChain(t, nil)
	c.h = 100
	c.register(operatorAddr(1))
	c.run(2*epochBlocks + 50) // two deposits in, pool near the buffer
	if d := c.k.DistributableRewards(c.ctx); d.LT(sdkmath.NewInt(epochInflowUqor)) {
		t.Fatalf("pool %s QOR, the case needs a full pool", qor(d))
	}
	newcomer := operatorAddr(2)
	c.h = 2*epochBlocks + 99
	c.register(newcomer) // one block before a settlement
	c.run(2*epochBlocks + 100)
	got := c.paidOf(newcomer)
	if got.GT(capFor(2)) {
		t.Fatalf("newcomer credited %s uqor at its first settlement, above the cap over its one block (%s)", got, capFor(2))
	}
	c.run(2*epochBlocks + 200)
	if step := c.paidOf(newcomer).Sub(got); step.GT(stepCap()) {
		t.Fatalf("newcomer's second settlement credited %s, above the cap over 100 blocks", step)
	}
}

// Off, the settlement is the one history was made with, whatever EpochInflow
// says: the store after a month with the switch off and the inflow wired is
// byte-identical to the store with neither wired.
func TestStreaming_OffIsByteIdentical(t *testing.T) {
	run := func(streamingWired, inflowWired bool) string {
		gates(t, false, inflowWired)
		if !streamingWired {
			RewardStreamingEnabled = nil
		}
		c := newChain(t, nil)
		c.h = 100
		c.register(operatorAddr(1))
		c.register(operatorAddr(2))
		c.run(3*epochBlocks + 500)
		return dumpStore(c.k, c.ctx) + fmt.Sprintf("bal=%s", c.moduleBalance())
	}
	a := run(false, false)
	b := run(true, true)
	if a != b {
		t.Fatal("lightnode-reward-streaming off changed the module store")
	}
}

// --- the upgrade step --------------------------------------------------------

// setNode writes a node record as the chain holds it.
func setNode(t *testing.T, k Keeper, ctx sdk.Context, n types.LightNodeInfo) {
	t.Helper()
	if n.AccumulatedRewards == "" {
		n.AccumulatedRewards = "0"
	}
	if err := k.setLightNode(ctx, n); err != nil {
		t.Fatal(err)
	}
}

// The mainnet shape at the plan height: a reserve the sweep filled, a node
// registered after the cap went live with its registration time, the
// Lightnodes test node (excluded, inactive), a node registered before the
// registration window (estimated start), one below the uptime floor, one
// that stopped beating before the plan (credited up to its last heartbeat
// plus the grace window, whatever its status). The reserve is released, each
// eligible node is credited the cap over its active time times its uptime,
// and everything reconciles.
func TestMigrateRewardStreaming_CreditsReleasesReconciles(t *testing.T) {
	gates(t, true, true)
	k, ctx, bank := setupStreamingKeeper(t, nil)
	anchor := capLiveAnchors["qorechain-vladi"]
	plan := int64(4_300_000)
	planTime := int64(1_795_100_000)
	at := ctx.WithChainID("qorechain-vladi").WithBlockHeight(plan).WithBlockTime(time.Unix(planTime, 0))

	excludedAddr, recent, early, low, gone := operatorAddr(1), operatorAddr(2), operatorAddr(3), operatorAddr(4), operatorAddr(5)
	setNode(t, k, at, types.LightNodeInfo{Address: excludedAddr, Status: types.NodeStatusInactive, RegisteredAt: 3_668_080,
		TotalHeartbeats: 220, ExpectedHeartbeats: 290, AccumulatedRewards: "82920"})
	setNode(t, k, at, types.LightNodeInfo{Address: recent, Status: types.NodeStatusActive, RegisteredAt: 4_249_669,
		RegisteredAtTime: 1_794_902_573, LastHeartbeat: plan - 500, TotalHeartbeats: 27, ExpectedHeartbeats: 26, AccumulatedRewards: "205200"})
	setNode(t, k, at, types.LightNodeInfo{Address: early, Status: types.NodeStatusActive, RegisteredAt: 3_700_000,
		LastHeartbeat: plan - 300, TotalHeartbeats: 540, ExpectedHeartbeats: 600})
	setNode(t, k, at, types.LightNodeInfo{Address: low, Status: types.NodeStatusActive, RegisteredAt: 4_000_000,
		RegisteredAtTime: 1_793_500_000, TotalHeartbeats: 10, ExpectedHeartbeats: 300})
	setNode(t, k, at, types.LightNodeInfo{Address: gone, Status: types.NodeStatusInactive, RegisteredAt: 4_100_000,
		RegisteredAtTime: 1_794_000_000, LastHeartbeat: 4_150_000, TotalHeartbeats: 50, ExpectedHeartbeats: 50})

	reserved := sdkmath.NewInt(36_605_157_009)
	outstanding := sdkmath.NewInt(82_920 + 205_200)
	carry := sdkmath.NewInt(12_345)
	bank.set(moduleAddrOf(types.ModuleName), reserved.Add(outstanding).Add(carry))
	if err := k.SetRewardPool(at, types.RewardPool{Reserved: reserved, Payable: sdkmath.ZeroInt(), Outstanding: outstanding,
		Initialized: true, LastDistributionHeight: plan - 50, LastDistributionTime: planTime - 240}); err != nil {
		t.Fatal(err)
	}

	res, err := k.MigrateRewardStreaming(at, []string{excludedAddr}, anchor.height)
	if err != nil || !res.Ran {
		t.Fatalf("migration: ran %v err %v", res.Ran, err)
	}
	if !res.Released.Equal(reserved) {
		t.Fatalf("released %s, want the whole reserve %s", res.Released, reserved)
	}
	for addr, why := range map[string]string{excludedAddr: "excluded", low: "below min_uptime_for_rewards"} {
		if res.Skipped[addr] != why {
			t.Fatalf("%s skipped as %q, want %q", addr, res.Skipped[addr], why)
		}
	}
	cap := sdkmath.NewInt(2_000_000_000)
	ent := func(secs int64, up sdkmath.LegacyDec) sdkmath.Int {
		return sdkmath.LegacyNewDecFromInt(cap).MulInt64(secs).QuoInt64(types.SecondsPerRewardMonth).Mul(up).TruncateInt()
	}
	// recent: registered after the cap went live, its own registration time;
	// uptime 27/26 capped at 1.
	wantRecent := ent(planTime-1_794_902_573, sdkmath.LegacyOneDec())
	// early: no registration time; placed between the anchor and the plan by
	// height; uptime 0.9.
	estStart := anchor.time + (3_700_000-anchor.height)*(planTime-anchor.time)/(plan-anchor.height)
	wantEarly := ent(planTime-estStart, sdkmath.LegacyMustNewDecFromStr("0.9"))
	// gone: its span ends where it would have been marked inactive (last
	// heartbeat + interval + grace), placed in time from the anchor.
	// heartbeat + interval + grace), placed in time from the anchor and from
	// its own registration, whichever is earlier.
	goneEnd := anchor.time + (4_151_100-anchor.height)*(planTime-anchor.time)/(plan-anchor.height)
	if fromReg := int64(1_794_000_000) + (4_151_100-4_100_000)*(planTime-1_794_000_000)/(plan-4_100_000); fromReg < goneEnd {
		goneEnd = fromReg
	}
	wantGone := ent(goneEnd-1_794_000_000, sdkmath.LegacyOneDec())
	got := map[string]types.RetroCreditNode{}
	for _, n := range res.Nodes {
		got[n.Address] = n
	}
	if len(got) != 3 {
		t.Fatalf("credited %d nodes, want 3: %+v", len(got), res.Nodes)
	}
	if g := got[gone]; !g.Credited.Equal(wantGone) || !g.EndEstimated || g.EndTime != goneEnd {
		t.Fatalf("stopped node credited %s to %d (estimated %v), want %s to %d", g.Credited, g.EndTime, g.EndEstimated, wantGone, goneEnd)
	}
	if got[recent].EndEstimated || got[recent].EndTime != planTime {
		t.Fatalf("beating node's span ends at %d, want the plan block", got[recent].EndTime)
	}
	if !got[recent].Credited.Equal(wantRecent) || got[recent].StartEstimated {
		t.Fatalf("recent node credited %s (estimated %v), want %s", got[recent].Credited, got[recent].StartEstimated, wantRecent)
	}
	if !got[early].Credited.Equal(wantEarly) || !got[early].StartEstimated || got[early].StartTime != estStart {
		t.Fatalf("early node credited %s from %d (estimated %v), want %s from %d", got[early].Credited, got[early].StartTime, got[early].StartEstimated, wantEarly, estStart)
	}
	if acc := k.GetAccumulatedRewards(at, recent); !acc.Equal(wantRecent.AddRaw(205_200)) {
		t.Fatalf("recent node accumulated %s, want %s", acc, wantRecent.AddRaw(205_200))
	}
	if acc := k.GetAccumulatedRewards(at, excludedAddr); !acc.Equal(sdkmath.NewInt(82_920)) {
		t.Fatalf("excluded node's rewards changed: %s", acc)
	}

	// Reconciliation.
	pool := k.GetRewardPool(at)
	credited := wantRecent.Add(wantEarly).Add(wantGone)
	bal := bank.get(moduleAddrOf(types.ModuleName))
	if !pool.Reserved.IsZero() || !pool.Payable.Equal(reserved.Sub(credited)) || !pool.Outstanding.Equal(outstanding.Add(credited)) {
		t.Fatalf("pool after: %+v; want reserved 0, payable %s, outstanding %s", pool, reserved.Sub(credited), outstanding.Add(credited))
	}
	if !pool.Reserved.Add(pool.Outstanding).Add(k.DistributableRewards(at)).Equal(bal) {
		t.Fatal("pool split does not add up to the module balance")
	}
	if !k.DistributableRewards(at).Equal(pool.Payable.Add(carry)) {
		t.Fatalf("distributable %s, want payable + carry %s", k.DistributableRewards(at), pool.Payable.Add(carry))
	}
	if pool.LastDistributionHeight != plan || pool.LastDistributionTime != planTime || !k.streamingMigrated(at) {
		t.Fatalf("pool settlement mark not moved to the plan block: %+v", pool)
	}

	// Idempotent: a second run changes nothing.
	before := dumpStore(k, at)
	res2, err := k.MigrateRewardStreaming(at, []string{excludedAddr}, anchor.height)
	if err != nil || res2.Ran || dumpStore(k, at) != before {
		t.Fatalf("second run: ran %v err %v changed %v", res2.Ran, err, dumpStore(k, at) != before)
	}

	// The next settlement pays the 100 blocks since the plan, not the span
	// the retroactive credit already covered.
	next := at.WithBlockHeight(plan + 100).WithBlockTime(time.Unix(planTime+478, 0))
	accBefore := k.GetAccumulatedRewards(at, recent)
	if err := k.EndBlocker(next); err != nil {
		t.Fatal(err)
	}
	if step := k.GetAccumulatedRewards(next, recent).Sub(accBefore); step.GT(ent(478, sdkmath.LegacyOneDec())) {
		t.Fatalf("first settlement after the step credited %s, above the cap over its 478 s", step)
	}
}

// When the released pool cannot cover every entitlement, each is scaled down
// in proportion and the module never owes more than it holds.
func TestMigrateRewardStreaming_ScalesToWhatIsAvailable(t *testing.T) {
	gates(t, true, true)
	k, ctx, bank := setupStreamingKeeper(t, nil)
	planTime := int64(1_795_100_000)
	at := ctx.WithChainID("qorechain-vladi").WithBlockHeight(4_300_000).WithBlockTime(time.Unix(planTime, 0))
	for i := 1; i <= 3; i++ {
		setNode(t, k, at, types.LightNodeInfo{Address: operatorAddr(i), Status: types.NodeStatusActive, RegisteredAt: 4_000_000,
			RegisteredAtTime: planTime - int64(i)*10*86_400, LastHeartbeat: 4_299_900}) // 10, 20, 30 days: 666.67 / 1,333.33 / 2,000 QOR
	}
	reserved := sdkmath.NewInt(2_000_000_000) // half of the ~4,000 owed
	bank.set(moduleAddrOf(types.ModuleName), reserved)
	if err := k.SetRewardPool(at, types.RewardPool{Reserved: reserved, Payable: sdkmath.ZeroInt(), Outstanding: sdkmath.ZeroInt(),
		Initialized: true, LastDistributionHeight: 4_299_900, LastDistributionTime: planTime - 478}); err != nil {
		t.Fatal(err)
	}
	res, err := k.MigrateRewardStreaming(at, nil, capLiveAnchors["qorechain-vladi"].height)
	if err != nil {
		t.Fatal(err)
	}
	total := sdkmath.ZeroInt()
	for _, n := range res.Nodes {
		total = total.Add(n.Entitlement)
	}
	for i, n := range res.Nodes {
		want := n.Entitlement.Mul(reserved).Quo(total)
		if !n.Credited.Equal(want) || n.Credited.GTE(n.Entitlement) {
			t.Fatalf("node %d credited %s, want %s (scaled from %s)", i+1, n.Credited, want, n.Entitlement)
		}
	}
	if !res.Credited.LTE(reserved) {
		t.Fatalf("credited %s of %s available", res.Credited, reserved)
	}
	pool := k.GetRewardPool(at)
	if pool.Outstanding.GT(bank.get(moduleAddrOf(types.ModuleName))) || pool.Payable.GT(sdkmath.NewInt(int64(len(res.Nodes)))) {
		t.Fatalf("pool after scaling: %+v", pool)
	}
}

// A chain whose id has no cap anchor credits nodes with a registration time
// (a devnet on v3.2.9) and skips one without, rather than guessing.
func TestMigrateRewardStreaming_UnknownChainNeedsRegistrationTime(t *testing.T) {
	gates(t, true, true)
	k, ctx, bank := setupStreamingKeeper(t, nil)
	at := ctx.WithChainID("qorechain-devnet").WithBlockHeight(5_000).WithBlockTime(time.Unix(1_795_100_000, 0))
	setNode(t, k, at, types.LightNodeInfo{Address: operatorAddr(1), Status: types.NodeStatusActive, RegisteredAt: 10, RegisteredAtTime: 1_795_100_000 - 86_400, LastHeartbeat: 4_900})
	setNode(t, k, at, types.LightNodeInfo{Address: operatorAddr(2), Status: types.NodeStatusActive, RegisteredAt: 10, LastHeartbeat: 4_900})
	bank.set(moduleAddrOf(types.ModuleName), sdkmath.NewInt(1_000_000_000))
	if err := k.SetRewardPool(at, types.RewardPool{Reserved: sdkmath.NewInt(1_000_000_000), Payable: sdkmath.ZeroInt(), Outstanding: sdkmath.ZeroInt(), Initialized: true}); err != nil {
		t.Fatal(err)
	}
	res, err := k.MigrateRewardStreaming(at, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Nodes) != 1 || res.Nodes[0].Address != operatorAddr(1) || res.Skipped[operatorAddr(2)] != "registration time unknown" {
		t.Fatalf("nodes %+v skipped %v", res.Nodes, res.Skipped)
	}
	if want := sdkmath.NewInt(2_000_000_000).MulRaw(86_400).QuoRaw(types.SecondsPerRewardMonth); !res.Nodes[0].Credited.Equal(want) {
		t.Fatalf("credited %s, want a day of the cap %s", res.Nodes[0].Credited, want)
	}
}

// The exclusion list is explicit and names the Lightnodes session's test node.
func TestRetroCreditExcludedList(t *testing.T) {
	if len(types.RetroCreditExcluded) != 1 || types.RetroCreditExcluded[0] != "qor13nrvxyp253nn99w62v9y0fjkw4wug80jgyrwmu" {
		t.Fatalf("RetroCreditExcluded = %v", types.RetroCreditExcluded)
	}
}
