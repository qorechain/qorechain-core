package keeper

import (
	"math/big"

	sdkmath "cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// The window rule applied at the moment an account acts on the EVM lane, and
// the key an account needs for the lane at all. See
// x/pqc/types/features_v328_evmauthz.go for what each switch changes.

// ---- Usable key (FeatureEVMWindowUsableKey) ----

// UsablePQCKey reports whether the account holds a post-quantum key that can
// authorise anything: a record that is not replaceable (empty, classical
// only, or, from FeaturePQCDegenerateKeyRefused, degenerate) under an
// algorithm governance has not disabled (an unknown one counts as disabled,
// as the hybrid check treats it). Off the gas meter.
func (k Keeper) UsablePQCKey(ctx sdk.Context, address string) bool {
	free := ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	acct, found := k.GetPQCAccount(free, address)
	if !found {
		return false
	}
	if types.IsReplaceableRecord(acct, k.ProtocolFeatureEnabled(free, types.FeaturePQCDegenerateKeyRefused)) {
		return false
	}
	algo, err := k.GetAlgorithm(free, acct.AlgorithmID)
	if err != nil {
		// Built-in algorithms written before the algorithm registry count as
		// active, as in the hybrid check.
		return acct.AlgorithmID == types.AlgorithmDilithium5
	}
	return algo.Status != types.StatusDisabled
}

// EVMLaneKey is the key the EVM lane requires of an account: a stored record,
// read as before (on the caller's meter), and from FeatureEVMWindowUsableKey a
// usable one, checked off the meter so the gas is the same either side of the
// switch.
func (k Keeper) EVMLaneKey(ctx sdk.Context, address string) bool {
	if !k.HasPQCAccount(ctx, address) {
		return false
	}
	if k.ProtocolFeatureEnabled(ctx, types.FeatureEVMWindowUsableKey) {
		return k.UsablePQCKey(ctx, address)
	}
	return true
}

// ---- In-frame steps ----

// EVMActorStepKind says what an account is about to do inside an EVM
// execution.
type EVMActorStepKind int

const (
	// EVMStepCall: a call to code or to a stateful precompile (Target).
	EVMStepCall EVMActorStepKind = iota + 1
	// EVMStepCreate: a contract creation.
	EVMStepCreate
	// EVMStepValue: a transfer of native value; OutflowWei is the account's
	// net outflow in the execution once it has moved.
	EVMStepValue
	// EVMStepSignature: the ecrecover precompile recovered the account for
	// the contract Target.
	EVMStepSignature
	// EVMStepAllowance: the account grants a native allowance; OutflowWei is
	// its net outflow including it.
	EVMStepAllowance
	// EVMStepValidator: does the account name Target as a validator of its
	// signature (its window lists it in validators or allowed_targets)?
	// record answers.
	EVMStepValidator
)

// EVMActorStep is one step of an account inside an EVM execution.
type EVMActorStep struct {
	Kind EVMActorStepKind
	// From, FromPreauthorised and ValueWei describe the execution's sender as
	// the settlement does.
	From              sdk.AccAddress
	FromPreauthorised bool
	ValueWei          *big.Int
	Actor             sdk.AccAddress
	Target            common.Address
	OutflowWei        *big.Int
}

// CheckEVMActorStep decides a step at the moment it is taken. An error
// refuses it, which fails that one call (or returns the empty result of
// ecrecover). record says, for a signature or an allowance, that the account
// is protected and the step must be settled. It writes nothing and reads off
// the gas meter, so the gas of an execution does not depend on it.
//
// Below FeatureEVMDelegatedActorInFrame and FeatureEVMDelegatedActorScope a
// call, creation or value step admits everything, as the settlement alone
// decided before; the signature and allowance steps are only asked from
// their own switches.
func (k Keeper) CheckEVMActorStep(ctx sdk.Context, s EVMActorStep) (record bool, err error) {
	free := ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	height := uint64(ctx.BlockHeight())
	isSender := s.Actor.Equals(s.From)
	if isSender && s.FromPreauthorised {
		// Authorised by its own module (abstract account, cross-VM): not
		// settled, so not checked.
		return false, nil
	}
	actor := s.Actor.String()

	switch s.Kind {
	case EVMStepValidator:
		w, found := k.GetEVMWindow(free, s.Actor)
		return found && w.NamesValidator(s.Target), nil

	case EVMStepSignature:
		// No record at all: an account the post-quantum rule does not cover
		// (a contract, an account that never registered a key).
		if !k.HasPQCAccount(free, actor) {
			return false, nil
		}
		// A record that authorises nothing (empty, classical-only,
		// degenerate) is treated as a key without a window: its classical
		// signature is not accepted for it. Its owner repairs it with
		// MsgRegisterPQCKeyV2 and then opens a window.
		if !k.UsablePQCKey(free, actor) {
			return false, types.ErrEVMDelegatedActorWindow.Wrapf(
				"pqc: %s holds a post-quantum record that authorises nothing, so its signature is not accepted", actor)
		}
		// The sender's own signature: its transaction already authorised it,
		// within its window's scope, if it has one, as for any signature.
		if isSender {
			if w, found := k.GetEVMWindow(free, s.Actor); found && w.HasScope() {
				return false, signatureInScope(scopeOf(w), s.Actor, s.Target)
			}
			return false, nil
		}
		w, found := k.GetEVMWindow(free, s.Actor)
		if !found || !w.IsLive(height, sdkmath.ZeroInt()) {
			return false, types.ErrEVMDelegatedActorWindow.Wrapf(
				"pqc: %s holds a post-quantum key and no window covering a signature", actor)
		}
		if err := signatureInScope(scopeOf(w), s.Actor, s.Target); err != nil {
			return false, err
		}
		// Recorded so the settlement checks the scope again; never charged.
		return true, nil

	case EVMStepCall, EVMStepCreate:
		scope := k.ProtocolFeatureEnabled(free, types.FeatureEVMDelegatedActorScope)
		if isSender {
			// The ante handler admitted the sender's transaction; its own
			// delegated code acting is bounded by the window's scope.
			if !scope {
				return false, nil
			}
			if w, found := k.GetEVMWindow(free, s.Actor); found {
				return false, actionInScope(scopeOf(w), s.Actor, s.Kind == EVMStepCreate, s.Target)
			}
			return false, nil
		}
		if k.ProtocolFeatureEnabled(free, types.FeatureEVMDelegatedActorInFrame) {
			if !k.EVMLaneKey(free, actor) {
				return false, types.ErrEVMDelegatedActorWindow.Wrapf(
					"pqc: delegated account %s has no usable post-quantum key, so its code cannot act", actor)
			}
			w, found := k.GetEVMWindow(free, s.Actor)
			if !found || !w.IsLive(height, sdkmath.ZeroInt()) {
				return false, types.ErrEVMDelegatedActorWindow.Wrapf(
					"pqc: delegated account %s has no window covering this action", actor)
			}
		}
		if scope {
			if w, found := k.GetEVMWindow(free, s.Actor); found {
				return false, actionInScope(scopeOf(w), s.Actor, s.Kind == EVMStepCreate, s.Target)
			}
		}
		return false, nil

	case EVMStepValue:
		if !k.ProtocolFeatureEnabled(free, types.FeatureEVMDelegatedActorInFrame) {
			return false, nil
		}
		return false, k.checkOutflow(free, s, isSender, height)

	case EVMStepAllowance:
		if !k.UsablePQCKey(free, actor) {
			return false, nil
		}
		if err := k.checkOutflow(free, s, isSender, height); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

// checkOutflow is the settlement's value rule for one account, in frame: the
// sender may lose beyond its declared value only what remains of its window;
// any other account may lose only what its live window admits.
func (k Keeper) checkOutflow(free sdk.Context, s EVMActorStep, isSender bool, height uint64) error {
	outflow := s.OutflowWei
	if outflow == nil {
		outflow = new(big.Int)
	}
	if isSender {
		extra := new(big.Int).Set(outflow)
		if s.ValueWei != nil {
			extra.Sub(extra, s.ValueWei)
		}
		if extra.Sign() <= 0 {
			return nil
		}
		charge, err := windowCharge(extra, "sender "+s.Actor.String())
		if err != nil {
			return err
		}
		w, found := k.GetEVMWindow(free, s.Actor)
		if !found || height > w.ExpiryHeight || w.MaxValue.IsNil() || w.UsedValue.IsNil() ||
			w.UsedValue.Add(charge).GT(w.MaxValue) {
			return types.ErrEVMDelegatedActorWindow.Wrapf(
				"pqc: sender %s would move %s uqor beyond the value it declared, and its window does not cover it",
				s.Actor.String(), charge)
		}
		return nil
	}
	if outflow.Sign() <= 0 {
		return nil
	}
	charge, err := windowCharge(outflow, "account "+s.Actor.String())
	if err != nil {
		return err
	}
	if !k.EVMLaneKey(free, s.Actor.String()) {
		return types.ErrEVMDelegatedActorWindow.Wrapf(
			"pqc: account %s has no usable post-quantum key, so its code cannot move value", s.Actor.String())
	}
	w, found := k.GetEVMWindow(free, s.Actor)
	if !found || !w.IsLive(height, charge) {
		return types.ErrEVMDelegatedActorWindow.Wrapf(
			"pqc: account %s has no window covering %s uqor", s.Actor.String(), charge)
	}
	return nil
}

// EVMActorStepDecider reads, once per account and execution, everything
// CheckEVMActorStep reads for the account's call, creation, signature and
// validator steps (the switches, its post-quantum record, its window and the
// window's scope), and returns a function that decides each such step from
// that snapshot, as CheckEVMActorStep would: a loop of calls to distinct
// targets then costs one set of reads, not one per target. Nothing it reads
// changes before the execution ends (windows and keys change only through
// the account's own top-level Cosmos messages). Steps of another kind, or of
// another actor or sender, go to CheckEVMActorStep. It writes nothing and
// reads off the gas meter.
func (k Keeper) EVMActorStepDecider(ctx sdk.Context, s EVMActorStep) func(EVMActorStep) (bool, error) {
	free := ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	height := uint64(ctx.BlockHeight())
	isSender := s.Actor.Equals(s.From)
	if isSender && s.FromPreauthorised {
		return func(EVMActorStep) (bool, error) { return false, nil }
	}
	actor := s.Actor.String()
	scopeOn := k.ProtocolFeatureEnabled(free, types.FeatureEVMDelegatedActorScope)
	inFrameOn := k.ProtocolFeatureEnabled(free, types.FeatureEVMDelegatedActorInFrame)
	hasRecord := k.HasPQCAccount(free, actor)
	usable := hasRecord && k.UsablePQCKey(free, actor)
	laneKey := !isSender && inFrameOn && k.EVMLaneKey(free, actor)
	w, found := k.GetEVMWindow(free, s.Actor)
	sc := scopeOf(w)
	live := found && w.IsLive(height, sdkmath.ZeroInt())
	return func(t EVMActorStep) (bool, error) {
		if !t.Actor.Equals(s.Actor) || !t.From.Equals(s.From) || t.FromPreauthorised != s.FromPreauthorised {
			return k.CheckEVMActorStep(ctx, t)
		}
		switch t.Kind {
		case EVMStepValidator:
			return found && w.NamesValidator(t.Target), nil

		case EVMStepSignature:
			if !hasRecord {
				return false, nil
			}
			if !usable {
				return false, types.ErrEVMDelegatedActorWindow.Wrapf(
					"pqc: %s holds a post-quantum record that authorises nothing, so its signature is not accepted", actor)
			}
			if isSender {
				if found && w.HasScope() {
					return false, signatureInScope(sc, s.Actor, t.Target)
				}
				return false, nil
			}
			if !live {
				return false, types.ErrEVMDelegatedActorWindow.Wrapf(
					"pqc: %s holds a post-quantum key and no window covering a signature", actor)
			}
			if err := signatureInScope(sc, s.Actor, t.Target); err != nil {
				return false, err
			}
			return true, nil

		case EVMStepCall, EVMStepCreate:
			if isSender {
				if !scopeOn || !found {
					return false, nil
				}
				return false, actionInScope(sc, s.Actor, t.Kind == EVMStepCreate, t.Target)
			}
			if inFrameOn {
				if !laneKey {
					return false, types.ErrEVMDelegatedActorWindow.Wrapf(
						"pqc: delegated account %s has no usable post-quantum key, so its code cannot act", actor)
				}
				if !live {
					return false, types.ErrEVMDelegatedActorWindow.Wrapf(
						"pqc: delegated account %s has no window covering this action", actor)
				}
			}
			if scopeOn && found {
				return false, actionInScope(sc, s.Actor, t.Kind == EVMStepCreate, t.Target)
			}
			return false, nil
		}
		return k.CheckEVMActorStep(ctx, t)
	}
}

// EVMActorValueBound is the value rule of CheckEVMActorStep (EVMStepValue,
// checkOutflow) as a bound, read once per account and execution: the largest
// net outflow, in wei, the account may reach (nil: any), and the refusal for
// an outflow above it. Nothing it reads changes before the execution ends
// (the window is charged at settlement), so comparing each transfer with the
// bound decides exactly as checkOutflow does:
//
//   - another account: an outflow up to what its live window has left
//     (MaxValue - UsedValue, in uqor, times 10^12 wei), provided it holds a
//     usable post-quantum key and the window has a transaction left; else
//     none (bound 0);
//   - the sender: its declared value plus what its window has left, or its
//     declared value alone without a window covering it.
//
// The bound is capped at 2^255 - 1 wei, the largest outflow checkOutflow
// prices. It writes nothing and reads off the gas meter.
func (k Keeper) EVMActorValueBound(ctx sdk.Context, s EVMActorStep) (*big.Int, error) {
	free := ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	height := uint64(ctx.BlockHeight())
	isSender := s.Actor.Equals(s.From)
	if isSender && s.FromPreauthorised {
		return nil, nil
	}
	if !k.ProtocolFeatureEnabled(free, types.FeatureEVMDelegatedActorInFrame) {
		return nil, nil
	}
	actor := s.Actor.String()
	if isSender {
		base := new(big.Int)
		if s.ValueWei != nil && s.ValueWei.Sign() > 0 {
			base.Set(s.ValueWei)
		}
		refuse := types.ErrEVMDelegatedActorWindow.Wrapf(
			"pqc: sender %s would move value beyond what it declared, and its window does not cover it", actor)
		w, found := k.GetEVMWindow(free, s.Actor)
		if !found || height > w.ExpiryHeight || w.MaxValue.IsNil() || w.UsedValue.IsNil() {
			return base, refuse
		}
		return base.Add(base, windowRemainingWei(w)), refuse
	}
	if !k.EVMLaneKey(free, actor) {
		return new(big.Int), types.ErrEVMDelegatedActorWindow.Wrapf(
			"pqc: account %s has no usable post-quantum key, so its code cannot move value", actor)
	}
	refuse := types.ErrEVMDelegatedActorWindow.Wrapf("pqc: account %s has no window covering this value", actor)
	w, found := k.GetEVMWindow(free, s.Actor)
	if !found || height > w.ExpiryHeight || w.UsedTxs >= w.MaxTxs || w.MaxValue.IsNil() || w.UsedValue.IsNil() {
		return new(big.Int), refuse
	}
	return windowRemainingWei(w), refuse
}

// maxPricedWei is the largest outflow windowCharge prices (255 bits).
var maxPricedWei = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 255), big.NewInt(1))

// windowRemainingWei is what the window has left, in wei, capped at
// maxPricedWei: an outflow of at most this many wei rounds up to at most
// what is left in uqor.
func windowRemainingWei(w types.EVMAuthWindow) *big.Int {
	left := w.MaxValue.Sub(w.UsedValue)
	if !left.IsPositive() {
		return new(big.Int)
	}
	wei := new(big.Int).Mul(left.BigInt(), big.NewInt(1_000_000_000_000))
	if wei.Cmp(maxPricedWei) > 0 {
		wei.Set(maxPricedWei)
	}
	return wei
}

// actionInScope applies the window's scope to an action of the account's own
// code: native_only admits none, allowed_targets admits calls to listed
// recipients and no creation.
func actionInScope(sc windowScope, actor sdk.AccAddress, create bool, target common.Address) error {
	if sc.nativeOnly {
		return types.ErrEVMDelegatedActorWindow.Wrapf(
			"pqc: the window of %s admits native QOR transfers only, not a contract call or creation by its code",
			actor.String())
	}
	if len(sc.listed) == 0 {
		return nil
	}
	if create {
		return types.ErrEVMDelegatedActorWindow.Wrapf(
			"pqc: the window of %s admits listed recipients only, not a contract creation by its code", actor.String())
	}
	if !sc.lists(target) {
		return types.ErrEVMDelegatedActorWindow.Wrapf(
			"pqc: the window of %s does not list %s, which its code called", actor.String(), target.Hex())
	}
	return nil
}

// signatureInScope applies the window's scope to a signature of the account
// accepted for verifier. The account's own code checking its own signature
// (a delegated wallet) is not bounded here: what that code then does is,
// action by action. Any other verifier holds an authority over the account
// once it accepts the signature (a permit, an order), so native_only admits
// none and allowed_targets must list it.
func signatureInScope(sc windowScope, actor sdk.AccAddress, verifier common.Address) error {
	if verifier == common.BytesToAddress(actor) {
		return nil
	}
	if sc.nativeOnly {
		return types.ErrEVMDelegatedActorWindow.Wrapf(
			"pqc: the window of %s admits native QOR transfers only, not a signature for %s", actor.String(), verifier.Hex())
	}
	if len(sc.listed) > 0 && !sc.lists(verifier) {
		return types.ErrEVMDelegatedActorWindow.Wrapf(
			"pqc: the window of %s does not list %s, which asked for its signature", actor.String(), verifier.Hex())
	}
	return nil
}

// windowScope is a window's scope with its allowed targets parsed once.
type windowScope struct {
	nativeOnly bool
	listed     map[common.Address]struct{}
}

func scopeOf(w types.EVMAuthWindow) windowScope {
	sc := windowScope{nativeOnly: w.NativeOnly}
	if len(w.AllowedTargets) > 0 {
		sc.listed = make(map[common.Address]struct{}, len(w.AllowedTargets))
		for _, t := range w.AllowedTargets {
			sc.listed[common.HexToAddress(t)] = struct{}{}
		}
	}
	return sc
}

func (sc windowScope) lists(a common.Address) bool {
	_, ok := sc.listed[a]
	return ok
}

// EVMRemainingTxs is how many transactions the account's window has left at
// this height (zero without a live window), for the actions its code takes
// under its own signature. Off the gas meter.
func (k Keeper) EVMRemainingTxs(ctx sdk.Context, actor sdk.AccAddress) uint64 {
	free := ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	w, found := k.GetEVMWindow(free, actor)
	if !found || !w.IsLive(uint64(ctx.BlockHeight()), sdkmath.ZeroInt()) || w.UsedTxs >= w.MaxTxs {
		return 0
	}
	return w.MaxTxs - w.UsedTxs
}
