package keeper

import (
	"fmt"
	"math/big"
	"strings"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// EVMActorValueBound, read once per account and execution, decides every
// outflow exactly as CheckEVMActorStep does for a value step: across
// windows (none, live, partly used, used up, out of transactions, expired),
// keys, the sender and other accounts, preauthorisation, the switch, and
// outflows at and around each boundary.
func TestEVMActorValueBoundMatchesTheValueStep(t *testing.T) {
	huge := new(big.Int).Lsh(big.NewInt(1), 256)
	windows := map[string]*types.EVMAuthWindow{
		"none":        nil,
		"live":        {ExpiryHeight: 100, MaxTxs: 5, MaxValue: sdkmath.NewInt(10), UsedValue: sdkmath.ZeroInt()},
		"partly used": {ExpiryHeight: 100, MaxTxs: 5, UsedTxs: 2, MaxValue: sdkmath.NewInt(10), UsedValue: sdkmath.NewInt(7)},
		"value spent": {ExpiryHeight: 100, MaxTxs: 5, MaxValue: sdkmath.NewInt(10), UsedValue: sdkmath.NewInt(10)},
		"txs spent":   {ExpiryHeight: 100, MaxTxs: 5, UsedTxs: 5, MaxValue: sdkmath.NewInt(10), UsedValue: sdkmath.ZeroInt()},
		"expired":     {ExpiryHeight: 1, MaxTxs: 5, MaxValue: sdkmath.NewInt(10), UsedValue: sdkmath.ZeroInt()},
		"huge":        {ExpiryHeight: 100, MaxTxs: 5, MaxValue: sdkmath.NewIntFromBigInt(new(big.Int).Lsh(big.NewInt(1), 250)), UsedValue: sdkmath.ZeroInt()},
	}
	for _, featureOn := range []bool{true, false} {
		for name, win := range windows {
			for _, registered := range []bool{true, false} {
				for _, who := range []string{"other", "sender", "preauthorised sender"} {
					ctx, k := setupKeeper(t)
					ctx = ctx.WithBlockHeight(10)
					if featureOn {
						enable(t, ctx, k, types.FeatureEVMDelegatedActorInFrame)
					}
					victim := windowAddr()
					if registered {
						register(t, ctx, k, victim)
					}
					if win != nil {
						if err := k.SetEVMWindow(ctx, victim, *win); err != nil {
							t.Fatal(err)
						}
					}
					step := EVMActorStep{Kind: EVMStepValue, From: thiefAccount, Actor: victim, ValueWei: new(big.Int)}
					if who != "other" {
						step.From, step.ValueWei = victim, wei(4)
						step.FromPreauthorised = who == "preauthorised sender"
					}
					bound, refuse := k.EVMActorValueBound(ctx, step)
					var points []*big.Int
					for _, u := range []int64{-5, 0, 3, 4, 7, 13, 14, 15} {
						w := wei(u)
						points = append(points, new(big.Int).Sub(w, big.NewInt(1)), w, new(big.Int).Add(w, big.NewInt(1)))
					}
					if bound != nil {
						points = append(points, new(big.Int).Sub(bound, big.NewInt(1)), bound, new(big.Int).Add(bound, big.NewInt(1)))
					}
					points = append(points, huge)
					for _, out := range points {
						step.OutflowWei = out
						_, err := k.CheckEVMActorStep(ctx, step)
						admitted := bound == nil || out.Cmp(bound) <= 0
						if (err == nil) != admitted {
							t.Fatalf("%s", fmt.Sprintf("switch=%v window=%s registered=%v %s outflow=%s: step err=%v, bound=%v (refusal %v)",
								featureOn, name, registered, who, out, err, bound, refuse))
						}
					}
				}
			}
		}
	}
	_ = sdk.AccAddress{}
}

// staking_validators in MsgOpenEVMWindow: refused below
// evm-window-staking-validators, stored in canonical form and named from it,
// and bounded and checked by Validate.
func TestWindowStakingValidators(t *testing.T) {
	victim := windowAddr()
	named := sdk.ValAddress([]byte("a-named-validator-01")).String()
	other := sdk.ValAddress([]byte("another-validator-02")).String()
	for _, on := range []bool{false, true} {
		ctx, k := setupKeeper(t)
		enable(t, ctx, k, types.FeatureEVM7702AuthorityConsent)
		if on {
			enable(t, ctx, k, types.FeatureEVMWindowStakingValidators)
		}
		register(t, ctx, k, victim)
		_, err := NewMsgServer(k).OpenEVMWindow(ctx, &types.MsgOpenEVMWindow{Sender: victim.String(), Blocks: 10, MaxTxs: 2,
			MaxValue: sdkmath.NewInt(5), StakingValidators: []string{named}})
		if !on {
			if err == nil {
				t.Fatal("switch off: staking_validators accepted")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		w, _ := k.GetEVMWindow(ctx, victim)
		if len(w.StakingValidators) != 1 || !w.NamesStakingValidator(named) || w.NamesStakingValidator(other) ||
			w.NamesStakingValidator("nope") || w.HasScope() {
			t.Fatalf("stored window %+v", w)
		}
	}
	many := make([]string, types.MaxEVMWindowTargets+1)
	for i := range many {
		many[i] = sdk.ValAddress(big.NewInt(int64(i + 1)).FillBytes(make([]byte, 20))).String()
	}
	for _, m := range []types.MsgOpenEVMWindow{
		{Blocks: 1, MaxTxs: 1, MaxValue: sdkmath.NewInt(1), StakingValidators: many},
		{Blocks: 1, MaxTxs: 1, MaxValue: sdkmath.NewInt(1), StakingValidators: []string{named, named}},
		{Blocks: 1, MaxTxs: 1, MaxValue: sdkmath.NewInt(1), StakingValidators: []string{"nope"}},
		{Blocks: 1, MaxTxs: 1, MaxValue: sdkmath.NewInt(1), StakingValidators: []string{victim.String()}},
	} {
		if m.Validate() == nil {
			t.Fatalf("invalid staking_validators admitted: %v", m.StakingValidators)
		}
	}
}

// EVMActorStepDecider, read once per account and execution, decides call,
// creation, signature and validator steps exactly as CheckEVMActorStep:
// across windows (none, live, scoped, native-only, with validators, used
// up, expired), keys, switches, the sender and other accounts, and targets
// listed, unlisted and the account itself.
func TestEVMActorStepDeciderMatchesTheSteps(t *testing.T) {
	listed := common.HexToAddress("0x00000000000000000000000000000000000000aa")
	named := common.HexToAddress("0x00000000000000000000000000000000000000cc")
	victim := windowAddr()
	base := func() types.EVMAuthWindow {
		return types.EVMAuthWindow{ExpiryHeight: 100, MaxTxs: 5, MaxValue: sdkmath.NewInt(10), UsedValue: sdkmath.ZeroInt()}
	}
	windows := map[string]*types.EVMAuthWindow{"none": nil}
	w := base()
	windows["live"] = &w
	sc := base()
	sc.AllowedTargets = types.NormalizeEVMWindowTargets([]string{listed.Hex()})
	sc.Validators = types.NormalizeEVMWindowTargets([]string{named.Hex()})
	windows["scoped"] = &sc
	no := base()
	no.NativeOnly = true
	windows["native only"] = &no
	spent := base()
	spent.UsedTxs = 5
	windows["txs spent"] = &spent
	exp := base()
	exp.ExpiryHeight = 1
	windows["expired"] = &exp
	targets := []common.Address{listed, named, common.HexToAddress("0x00000000000000000000000000000000000000bb"), common.BytesToAddress(victim)}
	kinds := []EVMActorStepKind{EVMStepCall, EVMStepCreate, EVMStepSignature, EVMStepValidator}
	for _, features := range [][]string{nil, {types.FeatureEVMDelegatedActorInFrame}, {types.FeatureEVMDelegatedActorScope},
		{types.FeatureEVMDelegatedActorInFrame, types.FeatureEVMDelegatedActorScope, types.FeatureEVMWindowUsableKey}} {
		for name, win := range windows {
			for _, registered := range []bool{true, false} {
				for _, who := range []string{"other", "sender", "preauthorised sender"} {
					ctx, k := setupKeeper(t)
					ctx = ctx.WithBlockHeight(10)
					for _, f := range features {
						enable(t, ctx, k, f)
					}
					if registered {
						register(t, ctx, k, victim)
					}
					if win != nil {
						if err := k.SetEVMWindow(ctx, victim, *win); err != nil {
							t.Fatal(err)
						}
					}
					step := EVMActorStep{From: thiefAccount, Actor: victim, ValueWei: new(big.Int)}
					if who != "other" {
						step.From = victim
						step.FromPreauthorised = who == "preauthorised sender"
					}
					decide := k.EVMActorStepDecider(ctx, step)
					for _, kind := range kinds {
						for _, target := range targets {
							s := step
							s.Kind, s.Target = kind, target
							r1, e1 := k.CheckEVMActorStep(ctx, s)
							r2, e2 := decide(s)
							if r1 != r2 || (e1 == nil) != (e2 == nil) || (e1 != nil && e1.Error() != e2.Error()) {
								t.Fatalf("features=%v window=%s registered=%v %s kind=%d target=%s: step (%v, %v), decider (%v, %v)",
									features, name, registered, who, kind, target.Hex(), r1, e1, r2, e2)
							}
						}
					}
				}
			}
		}
	}
}

// ibc_receivers in MsgOpenEVMWindow: refused below
// evm-precompile-method-allowlist, stored from it, matched exactly, and
// bounded and checked by Validate.
func TestWindowIBCReceivers(t *testing.T) {
	victim := windowAddr()
	entry := "channel-0/cosmos1receiver"
	for _, on := range []bool{false, true} {
		ctx, k := setupKeeper(t)
		enable(t, ctx, k, types.FeatureEVM7702AuthorityConsent)
		if on {
			enable(t, ctx, k, types.FeatureEVMPrecompileMethodAllowlist)
		}
		register(t, ctx, k, victim)
		_, err := NewMsgServer(k).OpenEVMWindow(ctx, &types.MsgOpenEVMWindow{Sender: victim.String(), Blocks: 10, MaxTxs: 2,
			MaxValue: sdkmath.NewInt(5), IbcReceivers: []string{entry}})
		if !on {
			if err == nil {
				t.Fatal("switch off: ibc_receivers accepted")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		w, _ := k.GetEVMWindow(ctx, victim)
		if !w.NamesIBCReceiver("channel-0", "cosmos1receiver") || w.NamesIBCReceiver("channel-1", "cosmos1receiver") ||
			w.NamesIBCReceiver("channel-0", "cosmos1other") || w.NamesIBCReceiver("", "") || w.HasScope() {
			t.Fatalf("stored window %+v", w)
		}
	}
	many := make([]string, types.MaxEVMWindowTargets+1)
	for i := range many {
		many[i] = fmt.Sprintf("channel-%d/r", i)
	}
	for _, bad := range [][]string{many, {entry, entry}, {"nochannel"}, {"/r"}, {"c/"}, {"c/a b"}, {"c/a,b"}, {strings.Repeat("x", types.MaxIBCReceiverLen) + "/r"}} {
		m := types.MsgOpenEVMWindow{Blocks: 1, MaxTxs: 1, MaxValue: sdkmath.NewInt(1), IbcReceivers: bad}
		if m.Validate() == nil {
			t.Fatalf("invalid ibc_receivers admitted: %v", bad)
		}
	}
}
