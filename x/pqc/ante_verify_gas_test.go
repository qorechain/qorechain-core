package pqc

import (
	"testing"

	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// v3.2.7 pqc-verify-gas-calibrated on the ante paths.

// From the switch a keyed signer's hybrid verification costs
// PQCVerifyGasCalibrated instead of PQCHybridVerifyGas, in block execution,
// the mempool and simulation alike; below it the price is what v3.2.5 set.
func TestHybridVerifyGasCalibrated(t *testing.T) {
	once, cal := types.FeaturePQCVerifyOncePerSigner, types.FeaturePQCVerifyGasCalibrated
	for _, c := range []struct {
		name     string
		features []string
		price    uint64
	}{
		{"verify-once only (v3.2.5 price)", []string{once}, types.PQCHybridVerifyGas},
		{"calibrated", []string{once, cal}, types.PQCVerifyGasCalibrated},
		// The calibration charges every verification even on a chain that
		// never turned on verify-once (none exists, but the price does not
		// depend on it).
		{"calibrated without verify-once", []string{cal}, types.PQCVerifyGasCalibrated},
	} {
		for _, mode := range []struct {
			name              string
			checkTx, simulate bool
			base              uint64
		}{
			{"deliver", false, false, historicalGas[1].deliver},
			{"checktx", true, false, historicalGas[1].deliver},
			{"simulate", true, true, historicalGas[1].simulate},
		} {
			s := newBoundSetup(t, 1, 0, c.features...)
			gas, err := s.runBoth(t, mode.checkTx, mode.simulate)
			if err != nil {
				t.Fatalf("%s %s: %v", c.name, mode.name, err)
			}
			if want := mode.base + c.price; gas != want {
				t.Fatalf("%s %s: gas %d, want %d (base %d + verification %d)", c.name, mode.name, gas, want, mode.base, c.price)
			}
		}
	}
	// Below both switches nothing is charged for the verification
	// (historical replay).
	s := newBoundSetup(t, 1, 0)
	if gas, err := s.runBoth(t, false, false); err != nil || gas != historicalGas[1].deliver {
		t.Fatalf("below both switches: gas %d err %v, want %d", gas, err, historicalGas[1].deliver)
	}
}

// Every keyed signer pays the calibrated price, even when signers share one
// key and the library runs once.
func TestHybridVerifyGasCalibratedPerSigner(t *testing.T) {
	once, cal := types.FeaturePQCVerifyOncePerSigner, types.FeaturePQCVerifyGasCalibrated
	g := func(feats ...string) uint64 {
		s := newBoundSetupKeys(t, 1, 2, true, feats...)
		gas, err := s.runBoth(t, false, false)
		if err != nil {
			t.Fatal(err)
		}
		return gas
	}
	if d := g(once, cal) - g(once); d != 3*(types.PQCVerifyGasCalibrated-types.PQCHybridVerifyGas) {
		t.Fatalf("3 keyed signers: the calibration added %d gas, want 3 x %d", d, types.PQCVerifyGasCalibrated-types.PQCHybridVerifyGas)
	}
}

// From the switch each multisig member signature costs the calibrated
// price; delivery and simulation move together, and a gas limit that cannot
// pay for the signatures never reaches the library.
func TestMultisigVerifyGasCalibrated(t *testing.T) {
	cal := types.FeaturePQCVerifyGasCalibrated
	gas := func(simulate bool, members []int, feats ...string) uint64 {
		f := newMSFixture(t, append([]string{types.FeaturePQCMultisig}, feats...)...)
		ctx, tx := f.signed(t, members...)
		g, reached, err := f.run(ctx, tx, false, simulate)
		if err != nil || !reached {
			t.Fatalf("members %v simulate=%v: reached=%v err %v", members, simulate, reached, err)
		}
		return g
	}
	for _, simulate := range []bool{false, true} {
		for _, members := range [][]int{{0, 2}, {0, 1, 2}} {
			d := gas(simulate, members, cal) - gas(simulate, members)
			if want := uint64(len(members)) * (types.PQCVerifyGasCalibrated - types.PQCHybridVerifyGas); d != want {
				t.Fatalf("%d signatures simulate=%v: the calibration added %d gas, want %d", len(members), simulate, d, want)
			}
		}
	}

	// Out of gas before the first verification at the calibrated price.
	f := newMSFixture(t, types.FeaturePQCMultisig, cal)
	ctx1, tx1 := f.signed(t, 0)
	pre, _, err := f.run(ctx1, tx1, false, false)
	if !types.ErrMultisigThreshold.Is(err) {
		t.Fatal(err)
	}
	ctx3, tx3 := f.signed(t, 0, 1, 2)
	f.client.verifies = 0
	lim, _ := ctx3.WithGasMeter(storetypes.NewGasMeter(pre + 3*types.PQCVerifyGasCalibrated - 1)).CacheContext()
	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("expected out of gas")
			}
		}()
		next := func(c sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { return c, nil }
		hybrid := func(c sdk.Context, tx sdk.Tx, sim bool) (sdk.Context, error) {
			return NewPQCHybridVerifyDecorator(f.k, f.client).AnteHandle(c, tx, sim, next)
		}
		_, _ = NewPQCVerifyDecorator(f.k, f.client).AnteHandle(lim, tx3, false, hybrid)
	}()
	if f.client.verifies != 0 {
		t.Fatalf("%d verifications ran on gas that could not pay for them", f.client.verifies)
	}
}
