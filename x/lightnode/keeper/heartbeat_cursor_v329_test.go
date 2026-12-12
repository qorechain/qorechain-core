package keeper

import (
	"bytes"
	"fmt"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// From lightnode-heartbeat-cursor the heartbeat grace check
// visits at most MaxHeartbeatChecksPerBlock nodes per block.

func setHeartbeatCursor(t *testing.T, on bool) {
	t.Helper()
	prev := HeartbeatCursorEnabled
	HeartbeatCursorEnabled = func(sdk.Context) bool { return on }
	t.Cleanup(func() { HeartbeatCursorEnabled = prev })
}

func manyNodesAddr(i int) string {
	return sdk.AccAddress([]byte(fmt.Sprintf("hb-cursor-operator-%05d", i))).String()
}

// registerMany registers n active nodes at height 1, with the registration
// fee collected when bank is set.
func registerMany(t *testing.T, k Keeper, ctx sdk.Context, bank *bankStub, n int) {
	t.Helper()
	registerManyAt(t, k, ctx.WithBlockHeight(1), bank, n)
}

// registerManyAt registers n active nodes at ctx's height.
func registerManyAt(t *testing.T, k Keeper, ctx sdk.Context, bank *bankStub, n int) {
	t.Helper()
	p := k.GetParams(ctx)
	if p.MaxLightNodes < uint64(n) {
		p.MaxLightNodes = uint64(n)
		if err := k.SetParams(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < n; i++ {
		if bank != nil {
			register(t, k, ctx, bank, manyNodesAddr(i), ctx.BlockHeight())
			continue
		}
		if err := k.RegisterLightNode(ctx, types.LightNodeInfo{
			Address: manyNodesAddr(i), NodeType: types.NodeTypeSX, Version: "v1",
			Status: types.NodeStatusActive, DelegatedStake: "0", AccumulatedRewards: "0",
		}); err != nil {
			t.Fatalf("register %d: %v", i, err)
		}
	}
}

func inactiveCount(k Keeper, ctx sdk.Context) int {
	return len(k.GetLightNodesByStatus(ctx, string(types.NodeStatusInactive)))
}

// dumpStore is every key and value of the module store, in key order.
func dumpStore(k Keeper, ctx sdk.Context) string {
	var b bytes.Buffer
	it := ctx.KVStore(k.storeKey).Iterator(nil, nil)
	defer it.Close()
	for ; it.Valid(); it.Next() {
		fmt.Fprintf(&b, "%x=%x\n", it.Key(), it.Value())
	}
	return b.String()
}

// overdueHeight is far past every node's deadline and not a distribution block.
const overdueHeight = int64(1_000_001)

// More nodes than the bound: each block marks at most the bound, and every
// overdue node is inactive after ceil(nodes / bound) blocks. The stats follow.
func TestHeartbeatCursor_ManyNodesBoundedRoundRobin(t *testing.T) {
	setHeartbeatCursor(t, true)
	k, ctx := setupLightnodeKeeper(t)
	n := 2*MaxHeartbeatChecksPerBlock + MaxHeartbeatChecksPerBlock/2
	registerMany(t, k, ctx, nil, n)
	rounds := (n + MaxHeartbeatChecksPerBlock - 1) / MaxHeartbeatChecksPerBlock

	for b := 1; b <= rounds; b++ {
		h := overdueHeight + int64(b-1)
		if err := k.EndBlocker(ctx.WithBlockHeight(h)); err != nil {
			t.Fatal(err)
		}
		want := b * MaxHeartbeatChecksPerBlock
		if want > n {
			want = n
		}
		if got := inactiveCount(k, ctx); got != want {
			t.Fatalf("block %d: %d inactive, want %d", b, got, want)
		}
		if b < rounds && !ctx.KVStore(k.storeKey).Has(types.HeartbeatCursorKey) {
			t.Fatalf("block %d: no cursor mid-round", b)
		}
	}
	// With more nodes than the bound the walk never idles: the cursor stays
	// and the next round starts where this block stopped.
	if !ctx.KVStore(k.storeKey).Has(types.HeartbeatCursorKey) {
		t.Fatal("no cursor with more nodes than the bound")
	}
	if st := k.GetStats(ctx); st.TotalActive != 0 {
		t.Fatalf("stats still count %d active nodes", st.TotalActive)
	}
}

// Below the switch every node is checked in one block and no cursor exists.
func TestHeartbeatCursor_OffWalksEveryNode(t *testing.T) {
	setHeartbeatCursor(t, false)
	k, ctx := setupLightnodeKeeper(t)
	n := MaxHeartbeatChecksPerBlock + 10
	registerMany(t, k, ctx, nil, n)
	if err := k.EndBlocker(ctx.WithBlockHeight(overdueHeight)); err != nil {
		t.Fatal(err)
	}
	if got := inactiveCount(k, ctx); got != n {
		t.Fatalf("%d of %d inactive", got, n)
	}
	if ctx.KVStore(k.storeKey).Has(types.HeartbeatCursorKey) {
		t.Fatal("a cursor was written below the switch")
	}
}

// With no more nodes than the bound, every block leaves exactly the state the
// full walk leaves, events included, and no cursor.
func TestHeartbeatCursor_SmallChainIdenticalEveryBlock(t *testing.T) {
	run := func(on bool) (string, int) {
		setHeartbeatCursor(t, on)
		k, ctx := setupLightnodeKeeper(t)
		registerMany(t, k, ctx, nil, 50)
		events := 0
		for h := overdueHeight; h < overdueHeight+5; h++ {
			c := ctx.WithBlockHeight(h).WithEventManager(sdk.NewEventManager())
			if err := k.EndBlocker(c); err != nil {
				t.Fatal(err)
			}
			events += len(c.EventManager().Events())
		}
		return dumpStore(k, ctx), events
	}
	offState, offEvents := run(false)
	onState, onEvents := run(true)
	if offState != onState || offEvents != onEvents {
		t.Fatalf("state or events differ: events off=%d on=%d", offEvents, onEvents)
	}
}

// On a reward distribution block (height % 100 == 0) every node is checked
// first, as before: the rewards and the state are what the full walk gives,
// even with more nodes than the bound and a round in progress.
func TestHeartbeatCursor_DistributionBlockSameAsFullWalk(t *testing.T) {
	run := func(on bool) string {
		setHeartbeatCursor(t, on)
		k, ctx, bank := setupLightnodeKeeperWithBank(t)
		bank.set(moduleAddrOf(types.ModuleName), mainnetPool)
		// Registered at 1000 (pool clock too); even nodes heartbeat at 2000 and
		// stay active (deadline 1,100 blocks), odd nodes are overdue by 2999.
		dist := int64(3000)
		at := ctx.WithBlockHeight(1000)
		k.EnsureRewardPoolInitialized(at)
		n := MaxHeartbeatChecksPerBlock + 300
		registerManyAt(t, k, at, bank, n)
		for i := 0; i < n; i += 2 {
			if err := k.RecordHeartbeat(ctx.WithBlockHeight(2000), manyNodesAddr(i), 2000); err != nil {
				t.Fatal(err)
			}
		}
		// A partial round leaves a cursor before the distribution block.
		if err := k.EndBlocker(ctx.WithBlockHeight(dist - 1)); err != nil {
			t.Fatal(err)
		}
		bank.add(moduleAddrOf(types.ModuleName), epochLump)
		if err := k.EndBlocker(ctx.WithBlockHeight(dist)); err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		total := sdkmath.ZeroInt()
		for i := 0; i < n; i++ {
			r := k.GetAccumulatedRewards(ctx, manyNodesAddr(i))
			total = total.Add(r)
			fmt.Fprintf(&b, "%d:%s ", i, r)
		}
		if !total.IsPositive() {
			t.Fatal("nothing was distributed; the test does not exercise the distribution")
		}
		fmt.Fprintf(&b, "inactive=%d stats=%+v", inactiveCount(k, ctx), k.GetStats(ctx))
		return b.String()
	}
	if off, on := run(false), run(true); off != on {
		t.Fatalf("the distribution block differs from the full walk:\noff=%.300s\non =%.300s", off, on)
	}
}
