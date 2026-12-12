package keeper

import (
	"math/big"
	"testing"

	sdkmath "cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// windowUsedEvents returns the pqc_evm_window_used events on the context.
func windowUsedEvents(ctx sdk.Context) []sdk.Event {
	var out []sdk.Event
	for _, ev := range ctx.EventManager().Events() {
		if ev.Type == types.EventTypeEVMWindowUsed {
			out = append(out, ev)
		}
	}
	return out
}

func eventAttrs(ev sdk.Event) map[string]string {
	m := make(map[string]string, len(ev.Attributes))
	for _, a := range ev.Attributes {
		m[a.Key] = a.Value
	}
	return m
}

// From evm-window-used-event every admitted EVM transaction says what it took
// from the window and what the window has used after it, in the stored units.
func TestConsumeEVMWindowEmitsUsedEvent(t *testing.T) {
	ctx, k := setupKeeper(t)
	if err := k.EnableProtocolFeature(ctx, types.FeatureEVMWindowUsedEvent); err != nil {
		t.Fatal(err)
	}
	addr := windowAddr()
	openWindow(t, ctx, k, addr, 100, 5, 1_000) // opened at height 1

	ctx = ctx.WithBlockHeight(7).WithEventManager(sdk.NewEventManager())
	if err := k.ConsumeEVMWindow(ctx, addr, sdkmath.NewInt(25)); err != nil {
		t.Fatal(err)
	}
	if err := k.ConsumeEVMWindow(ctx, addr, sdkmath.NewInt(300)); err != nil {
		t.Fatal(err)
	}

	evs := windowUsedEvents(ctx)
	if len(evs) != 2 {
		t.Fatalf("want one event per admitted transaction, got %d", len(evs))
	}
	want := []map[string]string{
		{"used_txs": "1", "used_value": "25", "tx_value": "25", "source": "ante"},
		{"used_txs": "2", "used_value": "325", "tx_value": "300", "source": "ante"},
	}
	for i, ev := range evs {
		got := eventAttrs(ev)
		if len(got) != 7 {
			t.Fatalf("event %d: want 7 attributes, got %v", i, got)
		}
		if got[types.AttributeKeyAddress] != addr.String() {
			t.Fatalf("event %d: address %q, want %q", i, got[types.AttributeKeyAddress], addr.String())
		}
		if got[types.AttributeKeyEVMAddress] != common.BytesToAddress(addr).Hex() {
			t.Fatalf("event %d: evm_address %q", i, got[types.AttributeKeyEVMAddress])
		}
		if got[types.AttributeKeyWindowOpenHeight] != "1" {
			t.Fatalf("event %d: window_open_height %q, want 1", i, got[types.AttributeKeyWindowOpenHeight])
		}
		for key, v := range want[i] {
			if got[key] != v {
				t.Fatalf("event %d: %s = %q, want %q", i, key, got[key], v)
			}
		}
	}

	// The event agrees with the stored window.
	w, _ := k.GetEVMWindow(ctx, addr)
	if w.UsedTxs != 2 || !w.UsedValue.Equal(sdkmath.NewInt(325)) {
		t.Fatalf("stored window: %+v", w)
	}
}

// A refused transaction used nothing, so it reports nothing.
func TestRefusedConsumeEmitsNoUsedEvent(t *testing.T) {
	ctx, k := setupKeeper(t)
	if err := k.EnableProtocolFeature(ctx, types.FeatureEVMWindowUsedEvent); err != nil {
		t.Fatal(err)
	}
	addr := windowAddr()
	ctx = ctx.WithEventManager(sdk.NewEventManager())
	if err := k.ConsumeEVMWindow(ctx, addr, sdkmath.NewInt(1)); err == nil {
		t.Fatal("no window: admitted")
	}
	openWindow(t, ctx, k, addr, 100, 5, 10)
	if err := k.ConsumeEVMWindow(ctx, addr, sdkmath.NewInt(11)); err == nil {
		t.Fatal("over the value bound: admitted")
	}
	if n := len(windowUsedEvents(ctx)); n != 0 {
		t.Fatalf("refused transactions emitted %d events", n)
	}
}

// REPLAY. Below the switch the consumption emits exactly what it did before,
// which is nothing, and on either side of it the gas is the same: the switch
// is read off the meter and an event costs no gas.
func TestConsumeEVMWindowUsedEventWaitsForTheFeature(t *testing.T) {
	gasUsed := make(map[bool]storetypes.Gas)
	for _, on := range []bool{false, true} {
		ctx, k := setupKeeper(t)
		if on {
			if err := k.EnableProtocolFeature(ctx, types.FeatureEVMWindowUsedEvent); err != nil {
				t.Fatal(err)
			}
		}
		addr := windowAddr()
		openWindow(t, ctx, k, addr, 100, 5, 1_000)

		ctx = ctx.WithEventManager(sdk.NewEventManager()).WithGasMeter(storetypes.NewGasMeter(10_000_000))
		if err := k.ConsumeEVMWindow(ctx, addr, sdkmath.NewInt(25)); err != nil {
			t.Fatal(err)
		}
		gasUsed[on] = ctx.GasMeter().GasConsumed()

		n := len(ctx.EventManager().Events())
		if !on && n != 0 {
			t.Fatalf("feature off: consumption emitted %d events, want none", n)
		}
		if on && len(windowUsedEvents(ctx)) != 1 {
			t.Fatalf("feature on: want one %s event", types.EventTypeEVMWindowUsed)
		}
	}
	if gasUsed[false] != gasUsed[true] {
		t.Fatalf("gas differs across the switch: off %d, on %d", gasUsed[false], gasUsed[true])
	}

	// And both equal what the consumption cost before the event existed: one
	// read and one write of the window, nothing else on the meter.
	ctx, k := setupKeeper(t)
	addr := windowAddr()
	openWindow(t, ctx, k, addr, 100, 5, 1_000)
	ctx = ctx.WithGasMeter(storetypes.NewGasMeter(10_000_000))
	w, _ := k.GetEVMWindow(ctx, addr)
	w.UsedTxs++
	w.UsedValue = w.UsedValue.Add(sdkmath.NewInt(25))
	if err := k.SetEVMWindow(ctx, addr, w); err != nil {
		t.Fatal(err)
	}
	if before := ctx.GasMeter().GasConsumed(); gasUsed[true] != before {
		t.Fatalf("consumption gas changed: was %d, now %d", before, gasUsed[true])
	}
}

// ---- Settlement ----

// The settlement charges after execution: a delegated actor one transaction
// and the value it lost, the sender the value it lost beyond what it
// declared. From the switch on each charge is reported with source
// "settlement" and tx_value = what that charge added to the window.
//
// WHICH CONTEXT. The EVM keeper decides the settlement inside
// ApplyMessageWithConfig and applies it on the same context, which is the
// cache context ApplyTransaction opened with ctx.CacheContext(). Its commit
// function moves the cache context's events to the message context, which
// baseapp puts in the transaction result; when it is not called (a post-tx
// hook failed) the window write and the event are dropped together. This
// test drives the closure the same way.
func TestSettlementEmitsUsedEvent(t *testing.T) {
	ctx, k := setupKeeper(t)
	if err := k.EnableProtocolFeature(ctx, types.FeatureEVMWindowUsedEvent); err != nil {
		t.Fatal(err)
	}
	sender := sdk.AccAddress([]byte("the-relayer-account0"))
	victim := windowAddr()
	register(t, ctx, k, sender)
	register(t, ctx, k, victim)
	openWindow(t, ctx, k, victim, 100, 2, 30) // opened at height 1
	openWindow(t, ctx.WithBlockHeight(3), k, sender, 100, 1, 50)
	w, _ := k.GetEVMWindow(ctx, sender)
	w.UsedTxs = 1 // the ante handler's charge
	w.UsedValue = sdkmath.NewInt(10)
	_ = k.SetEVMWindow(ctx, sender, w)

	actors := []EVMActor{
		// declared 5, lost 45: 40 beyond the declared value
		{Address: sender, Delegated: true, Acted: true, StartWei: wei(100), EndWei: wei(55)},
		{Address: victim, Delegated: true, Acted: true, StartWei: wei(100), EndWei: wei(70)},
	}
	ctx = ctx.WithEventManager(sdk.NewEventManager())
	apply, err := k.SettleEVMActors(ctx, sender, false, wei(5), actors)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(ctx.EventManager().Events()); n != 0 {
		t.Fatalf("deciding the settlement emitted %d events; only applying it may", n)
	}

	tmpCtx, commit := ctx.CacheContext()
	if err := apply(tmpCtx); err != nil {
		t.Fatal(err)
	}
	if n := len(windowUsedEvents(ctx)); n != 0 {
		t.Fatalf("events reached the message context before the commit: %d", n)
	}
	commit()

	evs := windowUsedEvents(ctx)
	if len(evs) != 2 {
		t.Fatalf("want one event per charged window, got %d", len(evs))
	}
	want := []map[string]string{
		{"address": sender.String(), "evm_address": common.BytesToAddress(sender).Hex(), "window_open_height": "3",
			"used_txs": "1", "used_value": "50", "tx_value": "40", "source": "settlement"},
		{"address": victim.String(), "evm_address": common.BytesToAddress(victim).Hex(), "window_open_height": "1",
			"used_txs": "1", "used_value": "30", "tx_value": "30", "source": "settlement"},
	}
	for i, ev := range evs {
		got := eventAttrs(ev)
		if len(got) != len(want[i]) {
			t.Fatalf("event %d: attributes %v, want %v", i, got, want[i])
		}
		for key, v := range want[i] {
			if got[key] != v {
				t.Fatalf("event %d: %s = %q, want %q", i, key, got[key], v)
			}
		}
	}

	// An action with no value still takes a transaction, and says so.
	ctx = ctx.WithEventManager(sdk.NewEventManager())
	apply, err = k.SettleEVMActors(ctx, sender, false, big.NewInt(0), []EVMActor{
		{Address: victim, Delegated: true, Acted: true, StartWei: wei(70), EndWei: wei(70)},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = apply(ctx)
	evs = windowUsedEvents(ctx)
	if len(evs) != 1 {
		t.Fatalf("value-free action: want one event, got %d", len(evs))
	}
	if got := eventAttrs(evs[0]); got["used_txs"] != "2" || got["used_value"] != "30" || got["tx_value"] != "0" {
		t.Fatalf("value-free action: %v", got)
	}
}

// A settlement that is not committed (a post-transaction hook failed and
// ApplyTransaction dropped its cache context) leaves neither the charge nor
// the event.
func TestUncommittedSettlementLeavesNoUsedEvent(t *testing.T) {
	ctx, k := setupKeeper(t)
	if err := k.EnableProtocolFeature(ctx, types.FeatureEVMWindowUsedEvent); err != nil {
		t.Fatal(err)
	}
	victim := windowAddr()
	register(t, ctx, k, victim)
	openWindow(t, ctx, k, victim, 100, 2, 30)
	ctx = ctx.WithEventManager(sdk.NewEventManager())
	apply, err := k.SettleEVMActors(ctx, sdk.AccAddress([]byte("the-relayer-account0")), false, big.NewInt(0),
		[]EVMActor{{Address: victim, Delegated: true, Acted: true, StartWei: wei(100), EndWei: wei(70)}})
	if err != nil {
		t.Fatal(err)
	}
	tmpCtx, _ := ctx.CacheContext()
	if err := apply(tmpCtx); err != nil {
		t.Fatal(err)
	}
	if n := len(windowUsedEvents(ctx)); n != 0 {
		t.Fatalf("a dropped settlement left %d events", n)
	}
	if w, _ := k.GetEVMWindow(ctx, victim); w.UsedTxs != 0 {
		t.Fatalf("a dropped settlement left its charge: %+v", w)
	}
}

// REPLAY. Below the switch the settlement emits nothing, and it charges no gas
// on either side.
func TestSettlementUsedEventWaitsForTheFeature(t *testing.T) {
	for _, on := range []bool{false, true} {
		ctx, k := setupKeeper(t)
		if on {
			if err := k.EnableProtocolFeature(ctx, types.FeatureEVMWindowUsedEvent); err != nil {
				t.Fatal(err)
			}
		}
		victim := windowAddr()
		register(t, ctx, k, victim)
		openWindow(t, ctx, k, victim, 100, 2, 30)
		ctx = ctx.WithEventManager(sdk.NewEventManager()).WithGasMeter(storetypes.NewGasMeter(1_000_000))
		apply, err := k.SettleEVMActors(ctx, sdk.AccAddress([]byte("the-relayer-account0")), false, big.NewInt(0),
			[]EVMActor{{Address: victim, Delegated: true, Acted: true, StartWei: wei(100), EndWei: wei(70)}})
		if err != nil {
			t.Fatal(err)
		}
		if err := apply(ctx); err != nil {
			t.Fatal(err)
		}
		if g := ctx.GasMeter().GasConsumed(); g != 0 {
			t.Fatalf("feature=%v: the settlement charged %d gas", on, g)
		}
		n := len(ctx.EventManager().Events())
		if !on && n != 0 {
			t.Fatalf("feature off: the settlement emitted %d events, want none", n)
		}
		if on && len(windowUsedEvents(ctx)) != 1 {
			t.Fatalf("feature on: want one %s event", types.EventTypeEVMWindowUsed)
		}
	}
}
