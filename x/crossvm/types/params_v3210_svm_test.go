package types_test

import (
	"bytes"
	"strings"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/crossvm/types"
	svmtypes "github.com/qorechain/qorechain-core/x/svm/types"
)

// crossvm-bridge-svm (v3.2.10): the allowlist's SVM entries and their pins.

var (
	svmProg    = [32]byte{7, 7, 7}
	svmProgB58 = svmtypes.Base58Encode(svmProg)
	svmEntry   = "svm:" + svmProgB58
	svmHash    = bytes.Repeat([]byte{0xab}, 32)
)

// cwEntry is rendered after TestMain set the chain's prefix.
func cwEntryOf() string { return "cosmwasm:" + sdk.AccAddress(bytes.Repeat([]byte{1}, 32)).String() }

func svmParams(entries []string, pins ...types.BridgeTargetPin) types.Params {
	p := types.DefaultParams()
	p.BridgeAllowedTargets = entries
	p.BridgeTargetPins = pins
	return p
}

func wantErr(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err %v, want %q", err, want)
	}
}

// Below the switch an update is exactly ValidateUpdate: every SVM entry and
// every SVM pin field refused.
func TestSVMBridge_UpdateBelowSwitchUnchanged(t *testing.T) {
	cwEntry := cwEntryOf()
	p := svmParams([]string{svmEntry})
	wantErr(t, p.ValidateUpdateWith(false), "the bridge only calls cosmwasm contracts")
	if (p.ValidateUpdateWith(false) == nil) != (p.ValidateUpdate() == nil) {
		t.Fatal("below the switch the update check differs from ValidateUpdate")
	}
	pinned := svmParams([]string{cwEntry}, types.BridgeTargetPin{Target: cwEntry, CodeID: 1, HistoryLen: 1, SVMCodeHash: svmHash})
	wantErr(t, pinned.ValidateUpdateWith(false), "cannot carry an SVM code hash")
}

func TestSVMBridge_UpdateShapes(t *testing.T) {
	cwEntry := cwEntryOf()
	if err := svmParams([]string{cwEntry, svmEntry}, types.BridgeTargetPin{Target: svmEntry, SVMCodeHash: svmHash, SVMDeploySlot: 3}).ValidateUpdateWith(true); err != nil {
		t.Fatalf("a pinned SVM entry beside a CosmWasm one: %v", err)
	}
	wantErr(t, svmParams([]string{"svm:0OIl"}).ValidateUpdateWith(true), "invalid program address")
	wantErr(t, svmParams([]string{"svm:1" + svmProgB58}).ValidateUpdateWith(true), "invalid program address")
	wantErr(t, svmParams([]string{svmEntry, svmEntry}).ValidateUpdateWith(true), "listed twice")
	wantErr(t, svmParams([]string{svmEntry}, types.BridgeTargetPin{Target: svmEntry, SVMCodeHash: svmHash[:31]}).ValidateUpdateWith(true), "32-byte SVM code hash")
	wantErr(t, svmParams([]string{svmEntry}, types.BridgeTargetPin{Target: svmEntry, SVMCodeHash: svmHash, CodeID: 1, HistoryLen: 1}).ValidateUpdateWith(true), "cannot carry a CosmWasm code")
	wantErr(t, svmParams([]string{svmEntry}, types.BridgeTargetPin{Target: "svm:" + svmtypes.Base58Encode([32]byte{9}), SVMCodeHash: svmHash}).ValidateUpdateWith(true), "names no allowlist entry")
	wantErr(t, svmParams([]string{"evm:0x" + strings.Repeat("11", 20)}).ValidateUpdateWith(true), "only calls cosmwasm")
	many := make([]string, 0, types.MaxBridgeAllowedTargets+1)
	for i := 0; i <= types.MaxBridgeAllowedTargets; i++ {
		many = append(many, "svm:"+svmtypes.Base58Encode([32]byte{byte(i), 1}))
	}
	wantErr(t, svmParams(many).ValidateUpdateWith(true), "max")
	// Every pin stored before v3.2.10 (CosmWasm, no SVM field) still validates.
	if err := svmParams([]string{cwEntry}, types.BridgeTargetPin{Target: cwEntry, CodeID: 4, HistoryLen: 2}).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestSVMBridge_ProgramPins(t *testing.T) {
	cwEntry := cwEntryOf()
	var hash, gov [32]byte
	copy(hash[:], svmHash)
	gov[0] = 0x99
	deployer := [32]byte{0x55}
	lookup := func(st types.BridgeProgramState) types.BridgeProgramLookup {
		return func(string, bool) types.BridgeProgramState { return st }
	}
	pinned := svmParams([]string{svmEntry}, types.BridgeTargetPin{Target: svmEntry, SVMCodeHash: svmHash, SVMDeploySlot: 5})
	unpinned := svmParams([]string{svmEntry})
	live := types.BridgeProgramState{Found: true, HasAuthority: true, Authority: deployer, CodeHash: hash, DeploySlot: 5}

	if err := pinned.CheckBridgeProgramCode(svmProgB58, lookup(live), gov); err != nil {
		t.Fatalf("matching pin: %v", err)
	}
	moved := live
	moved.DeploySlot = 6
	wantErr(t, pinned.CheckBridgeProgramCode(svmProgB58, lookup(moved), gov), "deployed again since")
	other := live
	other.CodeHash = [32]byte{1}
	wantErr(t, pinned.CheckBridgeProgramCode(svmProgB58, lookup(other), gov), "now runs code")
	wantErr(t, pinned.CheckBridgeProgramCode(svmProgB58, lookup(types.BridgeProgramState{}), gov), "names no deployed program")
	wantErr(t, pinned.CheckBridgeProgramCode(svmProgB58, lookup(types.BridgeProgramState{Found: true, Native: true}), gov), "names no deployed program")

	wantErr(t, unpinned.CheckBridgeProgramCode(svmProgB58, lookup(live), gov), "is not governance")
	legacy := live
	legacy.LegacyABI = true
	wantErr(t, pinned.CheckBridgeProgramCode(svmProgB58, lookup(legacy), gov), "legacy-ABI")
	wantErr(t, unpinned.CheckBridgeProgramCode(svmProgB58, lookup(types.BridgeProgramState{Found: true, LegacyABI: true}), gov), "legacy-ABI")
	wantErr(t, pinned.ValidateBridgeSVMPins(lookup(legacy), gov), "legacy-ABI")
	wantErr(t, unpinned.CheckBridgeProgramCode(svmProgB58, lookup(types.BridgeProgramState{}), gov), "names no program")
	for name, st := range map[string]types.BridgeProgramState{
		"immutable":  {Found: true},
		"governance": {Found: true, HasAuthority: true, Authority: gov},
		"built-in":   {Found: true, Native: true},
	} {
		if err := unpinned.CheckBridgeProgramCode(svmProgB58, lookup(st), gov); err != nil {
			t.Fatalf("unpinned %s: %v", name, err)
		}
		if err := unpinned.ValidateBridgeSVMPins(lookup(st), gov); err != nil {
			t.Fatalf("update, unpinned %s: %v", name, err)
		}
	}
	if err := pinned.ValidateBridgeSVMPins(lookup(live), gov); err != nil {
		t.Fatal(err)
	}
	wantErr(t, unpinned.ValidateBridgeSVMPins(lookup(live), gov), "bridge_target_pins")
	wantErr(t, pinned.ValidateBridgeSVMPins(lookup(moved), gov), "deployed again")
	wantErr(t, pinned.ValidateBridgeSVMPins(lookup(types.BridgeProgramState{Found: true, Native: true}), gov), "built-in program")
	// The CosmWasm half skips SVM entries; the SVM half skips CosmWasm ones.
	both := svmParams([]string{cwEntry, svmEntry})
	if err := both.ValidateBridgePins(func(string) types.BridgeContractState {
		return types.BridgeContractState{Found: true, CodeID: 1, HistoryLen: 1}
	}, "gov"); err != nil {
		t.Fatalf("CosmWasm pins with an SVM entry: %v", err)
	}
	if err := both.ValidateBridgeSVMPins(lookup(types.BridgeProgramState{Found: true}), gov); err != nil {
		t.Fatalf("SVM pins with a CosmWasm entry: %v", err)
	}
}

// MsgUpdateParams.ValidateBasic follows SetSVMBridgeShapesAdmitted: off (the
// default, and below crossvm-bridge-svm) it is the v3.2.9 check, same error.
func TestSVMBridge_ValidateBasicFollowsTheSwitch(t *testing.T) {
	t.Cleanup(func() { types.SetSVMBridgeShapesAdmitted(false) })
	msg := &types.MsgUpdateParams{
		Authority: sdk.AccAddress(bytes.Repeat([]byte{2}, 20)).String(), MaxMessageSize: 1024, MaxQueueSize: 10,
		QueueTimeoutBlocks: 10, Enabled: true, BridgeAllowedTargets: []string{svmEntry},
	}
	types.SetSVMBridgeShapesAdmitted(false)
	want := msg.Params().ValidateUpdate()
	if want == nil {
		t.Fatal("ValidateUpdate admits an svm entry")
	}
	if err := msg.ValidateBasic(); err == nil || err.Error() != want.Error() {
		t.Fatalf("off: %v, want %v", err, want)
	}
	types.SetSVMBridgeShapesAdmitted(true)
	if err := msg.ValidateBasic(); err != nil {
		t.Fatalf("on: %v", err)
	}
}

// bridge_svm_strict_cpi: listed svm: entries only, once; refused below the
// switch; absent from every stored params before v3.2.10.
func TestSVMBridge_StrictCPIShapes(t *testing.T) {
	cwEntry := cwEntryOf()
	p := svmParams([]string{cwEntry, svmEntry})
	p.BridgeSVMStrictCPI = []string{svmEntry}
	if err := p.ValidateUpdateWith(true); err != nil || !p.SVMStrictCPI(svmProgB58) {
		t.Fatalf("strict entry: %v", err)
	}
	wantErr(t, p.ValidateUpdateWith(false), "not enabled at this height")
	p.BridgeSVMStrictCPI = []string{cwEntry}
	wantErr(t, p.ValidateUpdateWith(true), "names no listed svm: entry")
	p.BridgeSVMStrictCPI = []string{svmEntry, svmEntry}
	wantErr(t, p.ValidateUpdateWith(true), "listed twice")
	p.BridgeSVMStrictCPI = []string{"svm:" + svmtypes.Base58Encode([32]byte{4})}
	wantErr(t, p.Validate(), "names no listed svm: entry")
}

// StrictCPIDropped names the strict entries an update would turn permissive
// while keeping them listed; an entry taken off the allowlist is not one.
func TestSVMBridge_StrictCPIDropped(t *testing.T) {
	other := "svm:" + svmtypes.Base58Encode([32]byte{9})
	old := svmParams([]string{svmEntry, other})
	old.BridgeSVMStrictCPI = []string{svmEntry, other}
	next := svmParams([]string{svmEntry})
	if got := old.StrictCPIDropped(next); len(got) != 1 || got[0] != svmEntry {
		t.Fatalf("dropped %v", got)
	}
	next.BridgeSVMStrictCPI = []string{svmEntry}
	if got := old.StrictCPIDropped(next); len(got) != 0 {
		t.Fatalf("kept, yet dropped %v", got)
	}
}

// A strict entry for a built-in program is refused at update.
func TestSVMBridge_StrictCPIOnBuiltinRefused(t *testing.T) {
	p := svmParams([]string{svmEntry})
	p.BridgeSVMStrictCPI = []string{svmEntry}
	builtin := func(string, bool) types.BridgeProgramState {
		return types.BridgeProgramState{Found: true, Native: true}
	}
	wantErr(t, p.ValidateBridgeSVMPins(builtin, [32]byte{}), "built-in program")
	p.BridgeSVMStrictCPI = nil
	if err := p.ValidateBridgeSVMPins(builtin, [32]byte{}); err != nil {
		t.Fatalf("the built-in listed without strict mode: %v", err)
	}
}

// What an update remembers as delisted while strict, and what it may not list
// again without strict mode.
func TestSVMBridge_StrictDelisted(t *testing.T) {
	other := "svm:" + svmtypes.Base58Encode([32]byte{9})
	cur := svmParams([]string{svmEntry, other})
	cur.BridgeSVMStrictCPI = []string{svmEntry}
	delist := svmParams([]string{other})
	if got := cur.NextStrictDelisted(delist); len(got) != 1 || got[0] != svmEntry {
		t.Fatalf("remembered %v", got)
	}
	delist.BridgeSVMStrictDelisted = cur.NextStrictDelisted(delist)
	if err := delist.Validate(); err != nil {
		t.Fatal(err)
	}
	relist := svmParams([]string{svmEntry, other})
	if got := delist.StrictCPIRelisted(relist); len(got) != 1 || got[0] != svmEntry {
		t.Fatalf("relisted %v", got)
	}
	relist.BridgeSVMStrictCPI = []string{svmEntry}
	if got := delist.StrictCPIRelisted(relist); len(got) != 0 {
		t.Fatalf("relisted strict, yet %v", got)
	}
	if got := delist.NextStrictDelisted(relist); len(got) != 0 {
		t.Fatalf("still remembered %v", got)
	}
	dup := svmParams(nil)
	dup.BridgeSVMStrictDelisted = []string{svmEntry, svmEntry}
	wantErr(t, dup.Validate(), "not a single svm: entry")
}

// A pinned entry is checked on its records (deploy slot) before its code is
// hashed: an upgraded program is refused without the hash being read.
func TestSVMBridge_PinSlotBeforeHash(t *testing.T) {
	var hash [32]byte
	copy(hash[:], svmHash)
	pinned := svmParams([]string{svmEntry}, types.BridgeTargetPin{Target: svmEntry, SVMCodeHash: svmHash, SVMDeploySlot: 5})
	hashed := 0
	lookup := func(slot uint64) types.BridgeProgramLookup {
		return func(_ string, withHash bool) types.BridgeProgramState {
			st := types.BridgeProgramState{Found: true, DeploySlot: slot}
			if withHash {
				hashed++
				st.CodeHash = hash
			}
			return st
		}
	}
	wantErr(t, pinned.CheckBridgeProgramCode(svmProgB58, lookup(6), [32]byte{}), "deployed again since")
	wantErr(t, pinned.ValidateBridgeSVMPins(lookup(6), [32]byte{}), "deployed again since")
	if hashed != 0 {
		t.Fatalf("the code was hashed %d times for an upgraded program", hashed)
	}
	if err := pinned.CheckBridgeProgramCode(svmProgB58, lookup(5), [32]byte{}); err != nil || hashed != 1 {
		t.Fatalf("matching slot: %v, hashed %d", err, hashed)
	}
}
