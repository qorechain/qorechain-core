package pqc

import (
	"testing"

	storetypes "cosmossdk.io/store/types"
	"github.com/ethereum/go-ethereum/common"

	evmtypes "github.com/cosmos/evm/x/vm/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// Calldata to a precompile: only the recipient matters to the ante handler,
// which never decodes it.
var stakingDelegateCall = common.FromHex("0x00000000" +
	"0000000000000000000000003333333333333333333333333333333333333333")

// Plan item 20: an unscoped window refuses an EVM transaction addressed to
// any value-moving standard precompile, before the window is charged, and
// refuses nothing else it admitted before.
func TestUnscopedWindowRefusesValueMovingPrecompiles(t *testing.T) {
	e := newEnv7702(t, types.FeatureEVMPQCAuthorisationWindow, types.FeatureEVMPQCWindowTargets,
		types.FeatureEVMPrecompileWindowScope)

	for _, p := range types.EVMValueMovingPrecompiles {
		if err, _ := e.run(e.dynTx(e.sponsor, addrPtr(p), stakingDelegateCall), false); err == nil ||
			!types.ErrEVMWindowExhausted.Is(err) {
			t.Fatalf("%s: an unscoped window admitted it: %v", p.Hex(), err)
		}
	}
	if w, _ := e.k.GetEVMWindow(e.ctx, accOf(e.sponsor)); w.UsedTxs != 0 {
		t.Fatalf("refused transactions charged the window: %+v", w)
	}

	for name, to := range map[string]common.Address{
		"bank (read-only)": types.EVMBankPrecompile,
		"slashing":         types.EVMSlashingPrecompile,
		"pqcVerify":        common.HexToAddress("0x0000000000000000000000000000000000000A01"),
		"token":            scopeToken,
	} {
		if err, _ := e.run(e.dynTx(e.sponsor, addrPtr(to), erc20Transfer), false); err != nil {
			t.Fatalf("%s: an unscoped window refused it: %v", name, err)
		}
	}
	if err, _ := e.run(e.dynTx(e.sponsor, nil, []byte{0x60, 0x00}), false); err != nil {
		t.Fatalf("an unscoped window refused a contract creation: %v", err)
	}
}

// A window that lists the precompile admits it, and only it.
func TestWindowListingAPrecompileAdmitsIt(t *testing.T) {
	e := newEnv7702(t, types.FeatureEVMPQCAuthorisationWindow, types.FeatureEVMPQCWindowTargets,
		types.FeatureEVMPrecompileWindowScope)
	e.scopeWindow(e.sponsor, false, types.EVMStakingPrecompile.Hex())

	if err, _ := e.run(e.dynTx(e.sponsor, addrPtr(types.EVMStakingPrecompile), stakingDelegateCall), false); err != nil {
		t.Fatalf("a window listing the staking precompile refused it: %v", err)
	}
	if err, _ := e.run(e.dynTx(e.sponsor, addrPtr(types.EVMGovPrecompile), stakingDelegateCall), false); err == nil {
		t.Fatal("a window listing staking admitted gov")
	}
}

// native_only never admits a precompile call, listed or not.
func TestNativeOnlyWindowRefusesPrecompiles(t *testing.T) {
	e := newEnv7702(t, types.FeatureEVMPQCAuthorisationWindow, types.FeatureEVMPQCWindowTargets,
		types.FeatureEVMPrecompileWindowScope)
	e.scopeWindow(e.sponsor, true, types.EVMStakingPrecompile.Hex())
	if err, _ := e.run(e.dynTx(e.sponsor, addrPtr(types.EVMStakingPrecompile), stakingDelegateCall), false); err == nil {
		t.Fatal("a native_only window admitted a staking call")
	}
}

// Feature off: an unscoped window admits the precompile call exactly as
// before, at the same gas, so blocks below the v3.2.5 height replay as they
// were produced.
func TestPrecompileWindowRuleOffBelowTheFeature(t *testing.T) {
	gasWith := func(features ...string) (storetypes.Gas, error) {
		e := newEnv7702(t, features...)
		e.ctx = e.ctx.WithGasMeter(storetypes.NewGasMeter(10_000_000))
		err, _ := e.run(e.dynTx(e.sponsor, addrPtr(types.EVMStakingPrecompile), stakingDelegateCall), false)
		return e.ctx.GasMeter().GasConsumed(), err
	}
	base := []string{types.FeatureEVMPQCAuthorisationWindow, types.FeatureEVMPQCWindowTargets}
	off, err := gasWith(base...)
	if err != nil {
		t.Fatalf("feature off: the staking call was refused: %v", err)
	}
	// The same transaction to an ordinary contract, with the feature on,
	// costs what it did with the feature off: the rule reads off the meter.
	e := newEnv7702(t, append(base, types.FeatureEVMPrecompileWindowScope)...)
	e.ctx = e.ctx.WithGasMeter(storetypes.NewGasMeter(10_000_000))
	if err, _ := e.run(e.dynTx(e.sponsor, addrPtr(scopeToken), stakingDelegateCall), false); err != nil {
		t.Fatal(err)
	}
	if on := e.ctx.GasMeter().GasConsumed(); off == 0 || on != off {
		t.Fatalf("the precompile rule charged gas: off=%d on=%d", off, on)
	}
}

// Simulation is not refused: it moves nothing and is how a wallet learns the
// gas of a call before opening the window for it.
func TestPrecompileWindowRuleLeavesSimulationAlone(t *testing.T) {
	e := newEnv7702(t, types.FeatureEVMPQCAuthorisationWindow, types.FeatureEVMPQCWindowTargets,
		types.FeatureEVMPrecompileWindowScope)
	var msg *evmtypes.MsgEthereumTx = e.dynTx(e.sponsor, addrPtr(types.EVMStakingPrecompile), stakingDelegateCall)
	if err, _ := e.run(msg, true); err != nil {
		t.Fatalf("simulation was refused: %v", err)
	}
}
