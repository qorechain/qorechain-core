package keeper

import (
	"bytes"
	"errors"
	"math/big"
	"strings"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// v3.2.8 EVM-lane authorisation (x/pqc/types/features_v328_evmauthz.go).

func scopedWindow(t *testing.T, ctx sdk.Context, k Keeper, addr sdk.AccAddress, nativeOnly bool, targets ...string) {
	t.Helper()
	if err := k.SetEVMWindow(ctx, addr, types.EVMAuthWindow{
		ExpiryHeight: 100, MaxTxs: 5, MaxValue: sdkmath.NewInt(10), UsedValue: sdkmath.ZeroInt(),
		NativeOnly: nativeOnly, AllowedTargets: types.NormalizeEVMWindowTargets(targets),
	}); err != nil {
		t.Fatal(err)
	}
}

var (
	listedTarget   = common.HexToAddress("0x00000000000000000000000000000000000000aa")
	unlistedTarget = common.HexToAddress("0x00000000000000000000000000000000000000bb")
	thiefAccount   = sdk.AccAddress([]byte("the-thief-own-accnt0"))
)

// The scope of a window bounds what the account's own delegated code
// does, in a transaction the account did not send: from the switch the
// settlement refuses an action outside it (native_only admits none,
// allowed_targets only listed recipients) and an action whose recipient is
// unknown; below it the actions are admitted, as before.
func TestSettlementHonoursTheScopeOfDelegatedActors(t *testing.T) {
	cases := []struct {
		name       string
		nativeOnly bool
		targets    []string
		actor      EVMActor
		refusedOn  bool
	}{
		{"native_only, unknown target", true, nil, EVMActor{Acted: true}, true},
		{"native_only, recorded target", true, nil, EVMActor{Acted: true, Targets: []common.Address{listedTarget}}, true},
		{"allowed_targets, unknown target", false, []string{listedTarget.Hex()}, EVMActor{Acted: true}, true},
		{"allowed_targets, unlisted target", false, []string{listedTarget.Hex()}, EVMActor{Acted: true, Targets: []common.Address{listedTarget, unlistedTarget}}, true},
		{"allowed_targets, creation", false, []string{listedTarget.Hex()}, EVMActor{Acted: true, Created: true}, true},
		{"allowed_targets, listed target", false, []string{listedTarget.Hex()}, EVMActor{Acted: true, Targets: []common.Address{listedTarget}}, false},
		{"no scope", false, nil, EVMActor{Acted: true, Targets: []common.Address{unlistedTarget}}, false},
	}
	for _, c := range cases {
		for _, on := range []bool{false, true} {
			ctx, k := setupKeeper(t)
			if on {
				enable(t, ctx, k, types.FeatureEVMDelegatedActorScope)
			}
			victim := windowAddr()
			register(t, ctx, k, victim)
			scopedWindow(t, ctx, k, victim, c.nativeOnly, c.targets...)
			a := c.actor
			a.Address, a.Delegated, a.StartWei, a.EndWei = victim, true, wei(100), wei(100)
			_, err := k.SettleEVMActors(ctx, thiefAccount, false, big.NewInt(0), []EVMActor{a})
			if want := on && c.refusedOn; want != (err != nil) {
				t.Errorf("%s, switch=%v: refused=%v (%v), want refused=%v", c.name, on, err != nil, err, want)
			}
		}
	}
}

// Two cases: an acted delegated account under a
// native_only window, and under an allowed_targets window, with no recorded
// recipient.
func TestSettlementHonoursNativeOnlyScope(t *testing.T) {
	ctx, k := setupKeeper(t)
	enable(t, ctx, k, types.FeatureEVMDelegatedActorScope)
	victim := windowAddr()
	register(t, ctx, k, victim)
	scopedWindow(t, ctx, k, victim, true)
	actor := EVMActor{Address: victim, Delegated: true, Acted: true, StartWei: wei(100), EndWei: wei(100)}
	if _, err := k.SettleEVMActors(ctx, thiefAccount, false, big.NewInt(0), []EVMActor{actor}); err == nil {
		t.Fatal("a native_only window admitted a contract call made by the account's delegated code")
	}
}

func TestSettlementHonoursAllowedTargets(t *testing.T) {
	ctx, k := setupKeeper(t)
	enable(t, ctx, k, types.FeatureEVMDelegatedActorScope)
	victim := windowAddr()
	register(t, ctx, k, victim)
	scopedWindow(t, ctx, k, victim, false, listedTarget.Hex())
	actor := EVMActor{Address: victim, Delegated: true, Acted: true, StartWei: wei(100), EndWei: wei(100)}
	if _, err := k.SettleEVMActors(ctx, thiefAccount, false, big.NewInt(0), []EVMActor{actor}); err == nil {
		t.Fatal("a window scoped by allowed_targets admitted an action without any check of its target")
	}
}

// The sender's own delegated code acting (a listed contract calling back into
// it) is bounded by the sender's scope too.
func TestSettlementHonoursTheSenderScope(t *testing.T) {
	for _, on := range []bool{false, true} {
		ctx, k := setupKeeper(t)
		if on {
			enable(t, ctx, k, types.FeatureEVMDelegatedActorScope)
		}
		sender := windowAddr()
		register(t, ctx, k, sender)
		scopedWindow(t, ctx, k, sender, false, listedTarget.Hex())
		a := EVMActor{Address: sender, Delegated: true, Acted: true, StartWei: wei(100), EndWei: wei(100),
			Targets: []common.Address{listedTarget, unlistedTarget}}
		_, err := k.SettleEVMActors(ctx, sender, false, big.NewInt(0), []EVMActor{a})
		if on != (err != nil) {
			t.Errorf("switch=%v: refused=%v (%v)", on, err != nil, err)
		}
	}
}

// the application side: a delegated account other than the sender acts
// in frame only with a usable key and a live window, and within its scope.
func TestCheckEVMActorStepCall(t *testing.T) {
	victim := windowAddr()
	step := EVMActorStep{Kind: EVMStepCall, From: thiefAccount, Actor: victim, Target: unlistedTarget, ValueWei: new(big.Int)}

	// Below both switches nothing is refused in frame.
	ctx, k := setupKeeper(t)
	if _, err := k.CheckEVMActorStep(ctx, step); err != nil {
		t.Fatalf("switches off: %v", err)
	}

	ctx, k = setupKeeper(t)
	enable(t, ctx, k, types.FeatureEVMDelegatedActorInFrame, types.FeatureEVMDelegatedActorScope)
	if _, err := k.CheckEVMActorStep(ctx, step); err == nil {
		t.Fatal("no key: admitted")
	}
	register(t, ctx, k, victim)
	if _, err := k.CheckEVMActorStep(ctx, step); err == nil {
		t.Fatal("no window: admitted")
	}
	openWindow(t, ctx, k, victim, 100, 5, 10)
	if _, err := k.CheckEVMActorStep(ctx, step); err != nil {
		t.Fatalf("live window: %v", err)
	}
	scopedWindow(t, ctx, k, victim, false, listedTarget.Hex())
	if _, err := k.CheckEVMActorStep(ctx, step); err == nil {
		t.Fatal("unlisted target: admitted")
	}
	step.Target = listedTarget
	if _, err := k.CheckEVMActorStep(ctx, step); err != nil {
		t.Fatalf("listed target: %v", err)
	}
	step.Kind = EVMStepCreate
	if _, err := k.CheckEVMActorStep(ctx, step); err == nil {
		t.Fatal("creation under allowed_targets: admitted")
	}
	// An exhausted window admits nothing.
	if err := k.SetEVMWindow(ctx, victim, types.EVMAuthWindow{ExpiryHeight: 100, MaxTxs: 1, UsedTxs: 1,
		MaxValue: sdkmath.NewInt(10), UsedValue: sdkmath.ZeroInt()}); err != nil {
		t.Fatal(err)
	}
	step.Kind = EVMStepCall
	if _, err := k.CheckEVMActorStep(ctx, step); err == nil {
		t.Fatal("exhausted window: admitted")
	}
	// A preauthorised (module) sender is not checked.
	step.From, step.FromPreauthorised = victim, true
	if _, err := k.CheckEVMActorStep(ctx, step); err != nil {
		t.Fatalf("preauthorised sender: %v", err)
	}
}

// Value out of a delegated account in frame: within the window, refused
// beyond it; the sender may lose beyond its declared value only what remains.
func TestCheckEVMActorStepValue(t *testing.T) {
	ctx, k := setupKeeper(t)
	enable(t, ctx, k, types.FeatureEVMDelegatedActorInFrame)
	victim := windowAddr()
	register(t, ctx, k, victim)
	openWindow(t, ctx, k, victim, 100, 5, 10)
	step := EVMActorStep{Kind: EVMStepValue, From: thiefAccount, Actor: victim, ValueWei: new(big.Int)}
	for _, c := range []struct {
		uqor int64
		ok   bool
	}{{-5, true}, {0, true}, {10, true}, {11, false}} {
		step.OutflowWei = wei(c.uqor)
		if _, err := k.CheckEVMActorStep(ctx, step); (err == nil) != c.ok {
			t.Errorf("outflow %d uqor: err=%v, want ok=%v", c.uqor, err, c.ok)
		}
	}
	// The sender: 4 declared, 14 lost is 10 extra, which fits; 15 does not.
	step.From, step.ValueWei = victim, wei(4)
	step.OutflowWei = wei(14)
	if _, err := k.CheckEVMActorStep(ctx, step); err != nil {
		t.Fatalf("sender within its window: %v", err)
	}
	step.OutflowWei = wei(15)
	if _, err := k.CheckEVMActorStep(ctx, step); err == nil {
		t.Fatal("sender beyond its window: admitted")
	}
}

// A signature recovered for a protected account (usable key) counts
// only inside a live window whose scope admits the verifying contract; the
// account's own code verifying its own signature is not bounded by the scope;
// the sender and unprotected accounts recover as always.
func TestCheckEVMActorStepSignature(t *testing.T) {
	ctx, k := integrityKeeper(t)
	enable(t, ctx, k, types.FeatureEVMEcrecoverWindow)
	victim := sdk.AccAddress(bytes.Repeat([]byte{0x31}, 20))
	key := newMLDSAKey(t, k)
	step := EVMActorStep{Kind: EVMStepSignature, From: thiefAccount, Actor: victim, Target: unlistedTarget}

	if rec, err := k.CheckEVMActorStep(ctx, step); err != nil || rec {
		t.Fatalf("no key: record=%v err=%v, want a plain recovery", rec, err)
	}
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: victim.String(), PublicKey: key.pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.CheckEVMActorStep(ctx, step); err == nil {
		t.Fatal("protected account without a window: signature accepted")
	}
	openWindow(t, ctx, k, victim, 100, 5, 10)
	if rec, err := k.CheckEVMActorStep(ctx, step); err != nil || !rec {
		t.Fatalf("window: record=%v err=%v", rec, err)
	}
	scopedWindow(t, ctx, k, victim, true)
	if _, err := k.CheckEVMActorStep(ctx, step); err == nil {
		t.Fatal("native_only window: a permit-style signature for a contract was accepted")
	}
	self := step
	self.Target = common.BytesToAddress(victim)
	if _, err := k.CheckEVMActorStep(ctx, self); err != nil {
		t.Fatalf("own code verifying own signature under native_only: %v", err)
	}
	scopedWindow(t, ctx, k, victim, false, listedTarget.Hex())
	if _, err := k.CheckEVMActorStep(ctx, step); err == nil {
		t.Fatal("unlisted verifier accepted")
	}
	step.Target = listedTarget
	if _, err := k.CheckEVMActorStep(ctx, step); err != nil {
		t.Fatalf("listed verifier: %v", err)
	}
	sender := step
	sender.From = victim
	if rec, err := k.CheckEVMActorStep(ctx, sender); err != nil || rec {
		t.Fatalf("sender's own signature: record=%v err=%v", rec, err)
	}
	// A classical_only record authorises nothing: the signature is refused,
	// as for a key without a window.
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: victim.String(), KeyType: types.KeyTypeClassicalOnly,
		AlgorithmID: types.AlgorithmDilithium5}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.CheckEVMActorStep(ctx, step); err == nil {
		t.Fatal("classical_only record: signature accepted")
	}
}

// An accepted signature is settled against the live window and its scope,
// and charges nothing (anyone could replay a public signature to use the
// window up); without a live window the settlement refuses.
func TestSettlementChecksAcceptedSignaturesWithoutCharge(t *testing.T) {
	ctx, k := setupKeeper(t)
	victim := windowAddr()
	register(t, ctx, k, victim)
	openWindow(t, ctx, k, victim, 100, 5, 10)
	a := EVMActor{Address: victim, Signed: true, SignedFor: []common.Address{listedTarget, listedTarget},
		StartWei: new(big.Int), EndWei: new(big.Int)}
	apply, err := k.SettleEVMActors(ctx, thiefAccount, false, big.NewInt(0), []EVMActor{a})
	if err != nil {
		t.Fatal(err)
	}
	if err := apply(ctx); err != nil {
		t.Fatal(err)
	}
	if w, _ := k.GetEVMWindow(ctx, victim); w.UsedTxs != 0 || !w.UsedValue.IsZero() {
		t.Fatalf("used txs %d value %s, want nothing charged", w.UsedTxs, w.UsedValue)
	}
	// A signature of an account whose code also acted: the action is
	// charged, once.
	acted := a
	acted.Delegated, acted.Acted = true, true
	apply, err = k.SettleEVMActors(ctx, thiefAccount, false, big.NewInt(0), []EVMActor{acted})
	if err != nil {
		t.Fatal(err)
	}
	if err := apply(ctx); err != nil {
		t.Fatal(err)
	}
	if w, _ := k.GetEVMWindow(ctx, victim); w.UsedTxs != 1 {
		t.Fatalf("acting account: used txs %d, want 1", w.UsedTxs)
	}
	scopedWindow(t, ctx, k, victim, true)
	if _, err := k.SettleEVMActors(ctx, thiefAccount, false, big.NewInt(0), []EVMActor{a}); err == nil {
		t.Fatal("native_only window: settled a signature for a contract")
	}
	k.DeleteEVMWindow(ctx, victim)
	if _, err := k.SettleEVMActors(ctx, thiefAccount, false, big.NewInt(0), []EVMActor{a}); err == nil {
		t.Fatal("no window: settled a signature")
	}
}

// A native allowance is an outflow of its owner: within the window it
// is admitted and recorded, beyond it refused; an owner with no usable key
// (a contract) is not asked about. The settlement counts it with the balance.
func TestNativeAllowanceCountsAgainstTheWindow(t *testing.T) {
	ctx, k := setupKeeper(t)
	owner := windowAddr()
	step := EVMActorStep{Kind: EVMStepAllowance, From: thiefAccount, Actor: owner, ValueWei: new(big.Int), OutflowWei: wei(10)}
	if rec, err := k.CheckEVMActorStep(ctx, step); err != nil || rec {
		t.Fatalf("owner without a key: record=%v err=%v", rec, err)
	}
	ctx, k = integrityKeeper(t)
	key := newMLDSAKey(t, k)
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: owner.String(), PublicKey: key.pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.CheckEVMActorStep(ctx, step); err == nil {
		t.Fatal("no window: allowance admitted")
	}
	openWindow(t, ctx, k, owner, 100, 5, 10)
	if rec, err := k.CheckEVMActorStep(ctx, step); err != nil || !rec {
		t.Fatalf("within the window: record=%v err=%v", rec, err)
	}
	step.OutflowWei = wei(11)
	if _, err := k.CheckEVMActorStep(ctx, step); err == nil {
		t.Fatal("beyond the window: allowance admitted")
	}
	// Settled with the balance: 3 lost and 8 approved is 11, beyond 10.
	a := EVMActor{Address: owner, StartWei: wei(100), EndWei: wei(97), ApprovedWei: wei(8)}
	if _, err := k.SettleEVMActors(ctx, thiefAccount, false, big.NewInt(0), []EVMActor{a}); err == nil {
		t.Fatal("settlement ignored the approved amount")
	}
	a.ApprovedWei = wei(7)
	if _, err := k.SettleEVMActors(ctx, thiefAccount, false, big.NewInt(0), []EVMActor{a}); err != nil {
		t.Fatalf("within the window: %v", err)
	}
}

// From the switch the EVM lane requires a usable key: a classical_only
// or empty record, a degenerate one (with its own switch) or one under a
// disabled algorithm admits nothing; below it a stored record suffices.
func TestEVMLaneRequiresAUsableKey(t *testing.T) {
	zeroT1 := make([]byte, 2592)
	zeroT1[0] = 0x80
	type rec struct {
		name string
		info func(addr string, pub []byte) types.PQCAccountInfo
	}
	recs := []rec{
		{"classical_only", func(a string, _ []byte) types.PQCAccountInfo {
			return types.PQCAccountInfo{Address: a, KeyType: types.KeyTypeClassicalOnly, AlgorithmID: types.AlgorithmDilithium5}
		}},
		{"empty", func(a string, _ []byte) types.PQCAccountInfo {
			return types.PQCAccountInfo{Address: a, KeyType: types.KeyTypeHybrid, AlgorithmID: types.AlgorithmDilithium5}
		}},
		{"degenerate", func(a string, _ []byte) types.PQCAccountInfo {
			return types.PQCAccountInfo{Address: a, PublicKey: zeroT1, KeyType: types.KeyTypeHybrid, AlgorithmID: types.AlgorithmDilithium5}
		}},
	}
	for _, r := range recs {
		for _, on := range []bool{false, true} {
			feats := []string{types.FeaturePQCDegenerateKeyRefused}
			if on {
				feats = append(feats, types.FeatureEVMWindowUsableKey)
			}
			ctx, k := integrityKeeper(t, feats...)
			addr := sdk.AccAddress(bytes.Repeat([]byte{0x41}, 20))
			if err := k.SetPQCAccount(ctx, r.info(addr.String(), nil)); err != nil {
				t.Fatal(err)
			}
			openWindow(t, ctx, k, addr, 100, 5, 10)
			if got := k.EVMLaneKey(ctx, addr.String()); got == on {
				t.Errorf("%s, switch=%v: lane key=%v", r.name, on, got)
			}
			a := EVMActor{Address: addr, Delegated: true, Acted: true, StartWei: wei(1), EndWei: wei(1)}
			_, err := k.SettleEVMActors(ctx, thiefAccount, false, big.NewInt(0), []EVMActor{a})
			if on != (err != nil) {
				t.Errorf("%s, switch=%v: settlement refused=%v (%v)", r.name, on, err != nil, err)
			}
		}
	}

	// A disabled algorithm: a usable key until governance disables it.
	ctx, k := integrityKeeper(t, types.FeatureEVMWindowUsableKey)
	addr := sdk.AccAddress(bytes.Repeat([]byte{0x42}, 20))
	key := newMLDSAKey(t, k)
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: addr.String(), PublicKey: key.pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
		t.Fatal(err)
	}
	if !k.EVMLaneKey(ctx, addr.String()) {
		t.Fatal("a usable key was refused")
	}
	if err := k.UpdateAlgorithmStatus(ctx, types.AlgorithmDilithium5, types.StatusDisabled); err != nil {
		t.Fatal(err)
	}
	if k.EVMLaneKey(ctx, addr.String()) {
		t.Fatal("a key under a disabled algorithm is still usable on the EVM lane")
	}
}

// A repair by MsgRegisterPQCKeyV2 ends the window and the EIP-7702
// consent the replaced record had, from the switch; below it both survive.
func TestRegistrationRepairEndsEVMConsent(t *testing.T) {
	for _, on := range []bool{false, true} {
		feats := []string{types.FeaturePQCRegistrationIntegrity}
		if on {
			feats = append(feats, types.FeaturePQCRegistrationEndsEVMConsent)
		}
		ctx, k := integrityKeeper(t, feats...)
		s := NewMsgServer(k)
		locked := sdk.AccAddress(bytes.Repeat([]byte{0x51}, 20))
		if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: locked.String(), KeyType: types.KeyTypeClassicalOnly,
			AlgorithmID: types.AlgorithmDilithium5}); err != nil {
			t.Fatal(err)
		}
		openWindow(t, ctx, k, locked, 100, 5, 10)
		if err := k.SetEVMDelegationConsent(ctx, locked, types.EVMDelegationConsent{Delegate: "0x01", ExpiryHeight: 100}); err != nil {
			t.Fatal(err)
		}
		key := newMLDSAKey(t, k)
		if err := s.registerPQCKeyV2Impl(ctx, &types.MsgRegisterPQCKeyV2{Sender: locked.String(), PublicKey: key.pub,
			AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
			t.Fatalf("repair: %v", err)
		}
		_, hasWindow := k.GetEVMWindow(ctx, locked)
		_, hasConsent := k.GetEVMDelegationConsent(ctx, locked)
		if on && (hasWindow || hasConsent) {
			t.Errorf("switch on: window=%v consent=%v survived the repair", hasWindow, hasConsent)
		}
		if !on && (!hasWindow || !hasConsent) {
			t.Errorf("switch off: window=%v consent=%v, want both kept as before", hasWindow, hasConsent)
		}
	}
}

// F2: from the own-message switch a consent message must be one of the
// transaction's own top-level messages; the account having signed the
// transaction is not enough. Below it the outer-signer rule alone applies.
func TestConsentMessageMustBeTheAccountsOwn(t *testing.T) {
	victim := windowAddr()
	for _, on := range []bool{false, true} {
		for _, topLevel := range []bool{false, true} {
			ctx, k := setupKeeper(t)
			enable(t, ctx, k, types.FeatureEVM7702AuthorityConsent, types.FeaturePQCConsentOuterSigner)
			if on {
				enable(t, ctx, k, types.FeaturePQCConsentOwnMessage)
			}
			register(t, ctx, k, victim)
			msg := &types.MsgOpenEVMWindow{Sender: victim.String(), Blocks: 10, MaxTxs: 1, MaxValue: sdkmath.NewInt(5)}
			ctx = types.WithVerifiedOuterSigner(ctx, victim)
			if topLevel {
				ctx = types.WithTopLevelMessages(ctx, []sdk.Msg{msg})
			} else {
				// The transaction's own message is a call to a contract; the
				// window message is the contract's dispatch, an equal value
				// that is not the transaction's.
				own := *msg
				ctx = types.WithTopLevelMessages(ctx, []sdk.Msg{&own})
			}
			_, err := NewMsgServer(k).OpenEVMWindow(ctx, msg)
			wantRefused := on && !topLevel
			if wantRefused && !errors.Is(err, types.ErrSignerNotPQCVerified) {
				t.Errorf("switch on, dispatched: got %v, want ErrSignerNotPQCVerified", err)
			}
			if !wantRefused && err != nil {
				t.Errorf("switch=%v top-level=%v: %v", on, topLevel, err)
			}
		}
	}
}

// The sender's own signature is bounded by its window's scope too, when the
// window has one: a listed router forwarding to an unlisted signature
// checker gets the empty result. An unscoped window and the account's own
// code checking its own signature are not bounded.
func TestSenderSignatureFollowsTheScope(t *testing.T) {
	ctx, k := integrityKeeper(t, types.FeatureEVMEcrecoverWindow)
	sender := sdk.AccAddress(bytes.Repeat([]byte{0x61}, 20))
	key := newMLDSAKey(t, k)
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: sender.String(), PublicKey: key.pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
		t.Fatal(err)
	}
	step := EVMActorStep{Kind: EVMStepSignature, From: sender, Actor: sender, Target: unlistedTarget}
	openWindow(t, ctx, k, sender, 100, 5, 10)
	if rec, err := k.CheckEVMActorStep(ctx, step); err != nil || rec {
		t.Fatalf("unscoped: record=%v err=%v", rec, err)
	}
	scopedWindow(t, ctx, k, sender, false, listedTarget.Hex())
	if _, err := k.CheckEVMActorStep(ctx, step); err == nil {
		t.Fatal("scoped: the sender's signature was accepted by an unlisted checker")
	}
	step.Target = listedTarget
	if _, err := k.CheckEVMActorStep(ctx, step); err != nil {
		t.Fatalf("scoped, listed checker: %v", err)
	}
	step.Target = common.BytesToAddress(sender)
	if _, err := k.CheckEVMActorStep(ctx, step); err != nil {
		t.Fatalf("scoped, own code: %v", err)
	}
}

// Outflows no window can hold (wider than 255 bits) are refused as an
// ordinary error, in frame and in the settlement, never by a panic.
func TestHugeOutflowsAreRefusedNotPanicking(t *testing.T) {
	ctx, k := integrityKeeper(t, types.FeatureEVMDelegatedActorInFrame)
	owner := sdk.AccAddress(bytes.Repeat([]byte{0x62}, 20))
	key := newMLDSAKey(t, k)
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: owner.String(), PublicKey: key.pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
		t.Fatal(err)
	}
	openWindow(t, ctx, k, owner, 100, 5, 10)
	huge := new(big.Int).Lsh(big.NewInt(1), 300)
	for _, kind := range []EVMActorStepKind{EVMStepAllowance, EVMStepValue} {
		for _, from := range []sdk.AccAddress{owner, thiefAccount} {
			if _, err := k.CheckEVMActorStep(ctx, EVMActorStep{Kind: kind, From: from, Actor: owner,
				ValueWei: new(big.Int), OutflowWei: huge}); err == nil {
				t.Fatalf("kind %d, from %s: a huge outflow was admitted", kind, from)
			}
		}
	}
	a := EVMActor{Address: owner, Delegated: true, StartWei: new(big.Int), EndWei: new(big.Int), ApprovedWei: huge}
	if _, err := k.SettleEVMActors(ctx, thiefAccount, false, big.NewInt(0), []EVMActor{a}); err == nil {
		t.Fatal("settlement admitted a huge outflow")
	}
}

// From evm-delegated-actor-charge-on-cost a delegated account that is not
// the sender is charged a window transaction only for what costs it: lost
// value, a granted allowance, or one per action its code took in a frame
// where its own signature had been accepted. Its actions are still checked:
// without a live window they are refused, charged or not.
func TestDelegatedActorChargedOnlyOnCost(t *testing.T) {
	victim := windowAddr()
	self := common.BytesToAddress(victim)
	cases := []struct {
		name  string
		actor EVMActor
		want  uint64
	}{
		{"acted only", EVMActor{Acted: true, StartWei: wei(5), EndWei: wei(5)}, 0},
		{"lost value", EVMActor{Acted: true, StartWei: wei(5), EndWei: wei(4)}, 1},
		{"its own signature accepted in another frame", EVMActor{Acted: true, Signed: true, SignedFor: []common.Address{self}, StartWei: wei(5), EndWei: wei(5)}, 0},
		{"two actions under its own signature", EVMActor{Acted: true, Signed: true, SignedFor: []common.Address{self}, AuthorisedActions: 2, StartWei: wei(5), EndWei: wei(5)}, 2},
		{"granted an allowance", EVMActor{StartWei: wei(5), EndWei: wei(5), ApprovedWei: wei(1)}, 1},
	}
	for _, c := range cases {
		for _, on := range []bool{false, true} {
			ctx, k := setupKeeper(t)
			if on {
				enable(t, ctx, k, types.FeatureEVMDelegatedActorChargeOnCost)
			}
			register(t, ctx, k, victim)
			openWindow(t, ctx, k, victim, 100, 5, 10)
			a := c.actor
			a.Address, a.Delegated = victim, true
			apply, err := k.SettleEVMActors(ctx, thiefAccount, false, big.NewInt(0), []EVMActor{a})
			if err != nil {
				t.Fatalf("%s switch=%v: %v", c.name, on, err)
			}
			if err := apply(ctx); err != nil {
				t.Fatal(err)
			}
			want := c.want
			if !on {
				want = 1
			}
			if w, _ := k.GetEVMWindow(ctx, victim); w.UsedTxs != want {
				t.Errorf("%s switch=%v: used %d, want %d", c.name, on, w.UsedTxs, want)
			}
			// Without a live window it is refused, charged or not.
			k.DeleteEVMWindow(ctx, victim)
			if _, err := k.SettleEVMActors(ctx, thiefAccount, false, big.NewInt(0), []EVMActor{a}); err == nil {
				t.Errorf("%s switch=%v: admitted without a window", c.name, on)
			}
		}
	}
}

// A signature of an account whose record authorises nothing is refused (as
// for a key without a window), not accepted as for an account with no
// record.
func TestReplaceableRecordSignatureRefused(t *testing.T) {
	ctx, k := integrityKeeper(t, types.FeatureEVMEcrecoverWindow)
	actor := sdk.AccAddress(bytes.Repeat([]byte{0x63}, 20))
	step := EVMActorStep{Kind: EVMStepSignature, From: thiefAccount, Actor: actor, Target: unlistedTarget}
	if rec, err := k.CheckEVMActorStep(ctx, step); err != nil || rec {
		t.Fatalf("no record: record=%v err=%v", rec, err)
	}
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: actor.String(), KeyType: types.KeyTypeClassicalOnly,
		AlgorithmID: types.AlgorithmDilithium5}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.CheckEVMActorStep(ctx, step); err == nil {
		t.Fatal("classical-only record: signature accepted")
	}
}

// Actions under the account's own signature beyond what its window has left
// are refused at settlement too (in frame they are refused first).
func TestAuthorisedActionsBeyondTheWindowRefused(t *testing.T) {
	ctx, k := setupKeeper(t)
	enable(t, ctx, k, types.FeatureEVMDelegatedActorChargeOnCost)
	victim := windowAddr()
	register(t, ctx, k, victim)
	openWindow(t, ctx, k, victim, 100, 2, 10)
	a := EVMActor{Address: victim, Delegated: true, Acted: true, AuthorisedActions: 3, StartWei: wei(5), EndWei: wei(5)}
	if _, err := k.SettleEVMActors(ctx, thiefAccount, false, big.NewInt(0), []EVMActor{a}); err == nil {
		t.Fatal("three actions under its signature admitted by a two-transaction window")
	}
	if got := k.EVMRemainingTxs(ctx, victim); got != 2 {
		t.Fatalf("remaining %d, want 2", got)
	}
}

// validators in MsgOpenEVMWindow: refused below evm-window-validators,
// stored normalised from it, and answered by the validator step together
// with allowed_targets.
func TestWindowValidators(t *testing.T) {
	victim := windowAddr()
	v := "0x00000000000000000000000000000000000000CC"
	for _, on := range []bool{false, true} {
		ctx, k := setupKeeper(t)
		enable(t, ctx, k, types.FeatureEVM7702AuthorityConsent)
		if on {
			enable(t, ctx, k, types.FeatureEVMWindowValidators)
		}
		register(t, ctx, k, victim)
		_, err := NewMsgServer(k).OpenEVMWindow(ctx, &types.MsgOpenEVMWindow{Sender: victim.String(), Blocks: 10, MaxTxs: 2,
			MaxValue: sdkmath.NewInt(5), Validators: []string{v}})
		if !on {
			if err == nil {
				t.Fatal("switch off: validators accepted")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		w, _ := k.GetEVMWindow(ctx, victim)
		if len(w.Validators) != 1 || w.Validators[0] != strings.ToLower(v) || w.HasScope() {
			t.Fatalf("stored window %+v", w)
		}
		ask := func(target common.Address) bool {
			rec, err := k.CheckEVMActorStep(ctx, EVMActorStep{Kind: EVMStepValidator, From: thiefAccount, Actor: victim, Target: target})
			return err == nil && rec
		}
		if !ask(common.HexToAddress(v)) || ask(unlistedTarget) {
			t.Fatal("validator step answers wrongly")
		}
	}
	// Bounds.
	many := make([]string, types.MaxEVMWindowTargets+1)
	for i := range many {
		many[i] = common.BigToAddress(big.NewInt(int64(i + 1))).Hex()
	}
	for _, m := range []types.MsgOpenEVMWindow{
		{Blocks: 1, MaxTxs: 1, MaxValue: sdkmath.NewInt(1), Validators: many},
		{Blocks: 1, MaxTxs: 1, MaxValue: sdkmath.NewInt(1), Validators: []string{v, v}},
		{Blocks: 1, MaxTxs: 1, MaxValue: sdkmath.NewInt(1), Validators: []string{"nope"}},
	} {
		if m.Validate() == nil {
			t.Fatalf("invalid validators admitted: %v", m.Validators)
		}
	}
}

// Native value a precompile paid the account (a reward claim) does not
// offset what it sends: the settlement counts the payment back into its
// outflow.
func TestPrecompileCreditsDoNotOffsetOutflow(t *testing.T) {
	ctx, k := setupKeeper(t)
	victim := windowAddr()
	register(t, ctx, k, victim)
	openWindow(t, ctx, k, victim, 100, 5, 10)
	// Received 8 from a reward claim, sent 12: net 4, gross 12 > 10.
	a := EVMActor{Address: victim, Delegated: true, Acted: true, StartWei: wei(100), EndWei: wei(96), CreditedWei: wei(8)}
	if _, err := k.SettleEVMActors(ctx, thiefAccount, false, big.NewInt(0), []EVMActor{a}); err == nil {
		t.Fatal("a reward payment offset the account's outflow")
	}
	a.CreditedWei = nil
	if _, err := k.SettleEVMActors(ctx, thiefAccount, false, big.NewInt(0), []EVMActor{a}); err != nil {
		t.Fatalf("net 4 within 10: %v", err)
	}
}
