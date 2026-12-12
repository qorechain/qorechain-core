package keeper

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"

	sdkmath "cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// EIP-7702 delegation consent, the direct clear, and delegated-actor settlement.
// See x/pqc/types/evm_delegation.go for the rule and why it takes this shape.

// EVMCodeKeeper is what this module needs from the EVM module: the code an
// account carries, and a way to remove a delegation designator.
type EVMCodeKeeper interface {
	GetCodeHash(ctx sdk.Context, addr common.Address) common.Hash
	GetCode(ctx sdk.Context, codeHash common.Hash) []byte
	DeleteCodeHash(ctx sdk.Context, addr common.Address)
	GetNonce(ctx sdk.Context, addr common.Address) uint64
}

// evmCodeHolder is shared by every copy of the keeper, so the application can
// wire the EVM keeper after the module has been built.
type evmCodeHolder struct{ k EVMCodeKeeper }

// SetEVMCodeKeeper wires the EVM module. Until it is wired, the direct clear
// refuses and the consent query reports no current delegation.
func (k Keeper) SetEVMCodeKeeper(e EVMCodeKeeper) { k.evm.k = e }

func (k Keeper) currentDelegation(ctx sdk.Context, addr common.Address) (common.Address, bool) {
	if k.evm == nil || k.evm.k == nil {
		return common.Address{}, false
	}
	return ethtypes.ParseDelegation(k.evm.k.GetCode(ctx, k.evm.k.GetCodeHash(ctx, addr)))
}

// ---- Consent storage ----

// GetEVMDelegationConsent returns an account's consent and whether one is stored.
func (k Keeper) GetEVMDelegationConsent(ctx sdk.Context, addr sdk.AccAddress) (types.EVMDelegationConsent, bool) {
	bz := ctx.KVStore(k.storeKey).Get(types.EVMDelegationConsentKey(addr))
	if bz == nil {
		return types.EVMDelegationConsent{}, false
	}
	var c types.EVMDelegationConsent
	if err := json.Unmarshal(bz, &c); err != nil {
		// A consent that cannot be decoded is not a consent.
		k.logger.Error("undecodable EIP-7702 consent, treating as absent", "address", addr.String(), "error", err)
		return types.EVMDelegationConsent{}, false
	}
	return c, true
}

// SetEVMDelegationConsent stores a consent, replacing any earlier one.
func (k Keeper) SetEVMDelegationConsent(ctx sdk.Context, addr sdk.AccAddress, c types.EVMDelegationConsent) error {
	bz, err := json.Marshal(c)
	if err != nil {
		return fmt.Errorf("marshal EIP-7702 consent: %w", err)
	}
	ctx.KVStore(k.storeKey).Set(types.EVMDelegationConsentKey(addr), bz)
	return nil
}

// DeleteEVMDelegationConsent removes a consent.
func (k Keeper) DeleteEVMDelegationConsent(ctx sdk.Context, addr sdk.AccAddress) {
	ctx.KVStore(k.storeKey).Delete(types.EVMDelegationConsentKey(addr))
}

// ConsumeEVMDelegationConsent uses up the account's live consent to exactly
// this delegate, or refuses. It is called by the EVM-lane ante handler for each
// authorization tuple that will take effect, and only for those, so a tuple
// that execution would skip cannot burn a consent.
func (k Keeper) ConsumeEVMDelegationConsent(ctx sdk.Context, addr sdk.AccAddress, delegate common.Address) error {
	c, found := k.GetEVMDelegationConsent(ctx, addr)
	if !found {
		return types.ErrNoEVMDelegationConsent.Wrapf(
			"account %s has not consented to delegating its code to %s; send "+
				"MsgAuthorizeEVMDelegation, signed with its post-quantum key, first",
			addr.String(), delegate.Hex())
	}
	if !c.IsLive(uint64(ctx.BlockHeight())) {
		return types.ErrNoEVMDelegationConsent.Wrapf(
			"the EIP-7702 consent of %s expired at height %d", addr.String(), c.ExpiryHeight)
	}
	if !c.Matches(delegate) {
		return types.ErrNoEVMDelegationConsent.Wrapf(
			"account %s consented to delegating to %s, not to %s", addr.String(), c.Delegate, delegate.Hex())
	}
	k.DeleteEVMDelegationConsent(ctx, addr)
	return nil
}

func (k Keeper) getAllEVMDelegationConsents(ctx sdk.Context) []types.GenesisEVMDelegationConsent {
	iter := storetypes.KVStorePrefixIterator(ctx.KVStore(k.storeKey), types.EVMDelegationConsentPrefix)
	defer iter.Close()
	var out []types.GenesisEVMDelegationConsent
	for ; iter.Valid(); iter.Next() {
		var c types.EVMDelegationConsent
		if err := json.Unmarshal(iter.Value(), &c); err != nil {
			continue
		}
		addr := sdk.AccAddress(iter.Key()[len(types.EVMDelegationConsentPrefix):])
		out = append(out, types.GenesisEVMDelegationConsent{Address: addr.String(), Consent: c})
	}
	return out
}

func (k Keeper) getAllEVMWindows(ctx sdk.Context) []types.GenesisEVMWindow {
	iter := storetypes.KVStorePrefixIterator(ctx.KVStore(k.storeKey), types.EVMWindowPrefix)
	defer iter.Close()
	var out []types.GenesisEVMWindow
	for ; iter.Valid(); iter.Next() {
		var w types.EVMAuthWindow
		if err := json.Unmarshal(iter.Value(), &w); err != nil {
			continue
		}
		addr := sdk.AccAddress(iter.Key()[len(types.EVMWindowPrefix):])
		out = append(out, types.GenesisEVMWindow{Address: addr.String(), Window: w})
	}
	return out
}

// ---- Messages ----

// requireConsentSigner refuses, from FeaturePQCConsentOuterSigner, a consent
// message whose account did not sign the transaction with its post-quantum
// key: one sent through authz, an x/group proposal, a contract or any other
// nested dispatch. Below the switch it refuses nothing and reads nothing.
//
// From FeaturePQCConsentOwnMessage the message must moreover be one of the
// transaction's own top-level messages (types.RequireOwnMessage): a contract
// holding an authz grant from the account cannot send it in the account's
// name during a transaction the account signed to call that contract.
func (k Keeper) requireConsentSigner(ctx sdk.Context, account string, msg sdk.Msg) error {
	if !k.ProtocolFeatureEnabled(ctx, types.FeaturePQCConsentOuterSigner) {
		return nil
	}
	if k.ProtocolFeatureEnabled(ctx, types.FeaturePQCConsentOwnMessage) {
		return types.RequireOwnMessage(ctx, account, msg)
	}
	return types.RequireVerifiedOuterSigner(ctx, account)
}

// requireConsentFeature refuses the v3.2.2 messages below the plan height. A
// block below it must execute as it did under the binary that produced it,
// which had no handler for them.
func (k Keeper) requireConsentFeature(ctx sdk.Context) error {
	if !k.ProtocolFeatureEnabled(ctx, types.FeatureEVM7702AuthorityConsent) {
		return types.ErrInvalidEVMDelegation.Wrap("EIP-7702 delegation consent is not enabled on this chain yet")
	}
	return nil
}

// AuthorizeEVMDelegation handles MsgAuthorizeEVMDelegation.
func (s *msgServer) AuthorizeEVMDelegation(goCtx context.Context, msg *types.MsgAuthorizeEVMDelegation) (*types.MsgAuthorizeEVMDelegationResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if c := s.keeper.canonicalAcc(ctx, msg.Sender); c != msg.Sender {
		m := *msg
		m.Sender = c
		msg = &m
	}
	if err := s.keeper.requireConsentFeature(ctx); err != nil {
		return nil, err
	}
	if err := msg.Validate(); err != nil {
		return nil, types.ErrInvalidEVMDelegation.Wrap(err.Error())
	}
	addr, err := sdk.AccAddressFromBech32(msg.Sender)
	if err != nil {
		return nil, types.ErrInvalidEVMDelegation.Wrapf("invalid sender: %s", err)
	}
	// The consent is only as strong as the key that gave it. For a message
	// that is the transaction's own, the ante handler required the sender's
	// post-quantum signature; one dispatched through authz, a group or a
	// contract was signed by someone else, which the outer signer check
	// refuses from its switch. An account with no key could only have sent it
	// on a network that does not require one.
	if err := s.keeper.requireConsentSigner(ctx, msg.Sender, msg); err != nil {
		return nil, err
	}
	if _, found := s.keeper.GetPQCAccount(ctx, msg.Sender); !found {
		return nil, types.ErrInvalidEVMDelegation.Wrapf(
			"account %s has no registered post-quantum key; register one first", msg.Sender)
	}
	delegate, _ := types.ParseDelegate(msg.Delegate)

	height := uint64(ctx.BlockHeight())
	c := types.EVMDelegationConsent{
		Delegate:      strings.ToLower(delegate.Hex()),
		GrantedHeight: height,
		ExpiryHeight:  height + msg.Blocks,
	}
	if err := s.keeper.SetEVMDelegationConsent(ctx, addr, c); err != nil {
		return nil, err
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"pqc_evm_delegation_consent",
		sdk.NewAttribute("address", msg.Sender),
		sdk.NewAttribute("delegate", c.Delegate),
		sdk.NewAttribute("expiry_height", fmt.Sprint(c.ExpiryHeight)),
	))
	return &types.MsgAuthorizeEVMDelegationResponse{ExpiryHeight: c.ExpiryHeight}, nil
}

// ClearEVMDelegation handles MsgClearEVMDelegation: it removes the sender's
// delegation designator on the Cosmos lane. The transaction carrying it moves
// the account sequence, which is the account's EVM nonce, so every tuple the
// account signed before is invalid afterwards, as a clearing tuple would leave
// it.
func (s *msgServer) ClearEVMDelegation(goCtx context.Context, msg *types.MsgClearEVMDelegation) (*types.MsgClearEVMDelegationResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if c := s.keeper.canonicalAcc(ctx, msg.Sender); c != msg.Sender {
		m := *msg
		m.Sender = c
		msg = &m
	}
	if err := s.keeper.requireConsentFeature(ctx); err != nil {
		return nil, err
	}
	addr, err := sdk.AccAddressFromBech32(msg.Sender)
	if err != nil {
		return nil, types.ErrInvalidEVMDelegation.Wrapf("invalid sender: %s", err)
	}
	if err := s.keeper.requireConsentSigner(ctx, msg.Sender, msg); err != nil {
		return nil, err
	}
	if _, found := s.keeper.GetPQCAccount(ctx, msg.Sender); !found {
		return nil, types.ErrInvalidEVMDelegation.Wrapf(
			"account %s has no registered post-quantum key; register one first", msg.Sender)
	}
	if s.keeper.evm == nil || s.keeper.evm.k == nil {
		return nil, types.ErrInvalidEVMDelegation.Wrap("the EVM module is not available")
	}
	evmAddr := common.BytesToAddress(addr)
	target, ok := s.keeper.currentDelegation(ctx, evmAddr)
	if !ok {
		return nil, types.ErrInvalidEVMDelegation.Wrapf("account %s carries no EIP-7702 delegation", msg.Sender)
	}
	s.keeper.evm.k.DeleteCodeHash(ctx, evmAddr)
	s.keeper.DeleteEVMDelegationConsent(ctx, addr)

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"pqc_evm_delegation_cleared",
		sdk.NewAttribute("address", msg.Sender),
		sdk.NewAttribute("delegate", strings.ToLower(target.Hex())),
	))
	return &types.MsgClearEVMDelegationResponse{}, nil
}

// ---- Delegated-actor settlement ----

// EVMActor is one account an EVM execution touched, as the settlement sees it.
type EVMActor struct {
	Address   sdk.AccAddress
	Delegated bool
	Acted     bool
	// StartWei and EndWei are the account's balance before and after, in the
	// EVM denomination.
	StartWei *big.Int
	EndWei   *big.Int

	// Recorded by the in-frame checks (evm_actor_steps.go), empty below their
	// switches: the recipients of the account's actions, whether it created
	// a contract, the contracts that accepted its signature, and the native
	// allowance it granted (EVM denomination).
	Targets     []common.Address
	Created     bool
	Signed      bool
	SignedFor   []common.Address
	ApprovedWei *big.Int
	// AuthorisedActions counts the actions the account's code took in a
	// frame where its own signature had been accepted.
	AuthorisedActions int
	// CreditedWei is native value stateful precompiles paid the account in
	// the execution (a reward claim, a module payout); it does not offset
	// what the account sends.
	CreditedWei *big.Int
	// PreauthorisedWei is what spenders took from the account under native
	// allowances granted before this execution: the window paid for them
	// when they were granted.
	PreauthorisedWei *big.Int
}

// outflowWei is what the account gave up in this execution: its balance
// decrease plus the native allowance it granted, less what spenders took
// under allowances it had already paid for.
func (a EVMActor) outflowWei() *big.Int {
	d := new(big.Int).Sub(a.StartWei, a.EndWei)
	if a.ApprovedWei != nil {
		d.Add(d, a.ApprovedWei)
	}
	if a.PreauthorisedWei != nil {
		d.Sub(d, a.PreauthorisedWei)
	}
	if a.CreditedWei != nil {
		d.Add(d, a.CreditedWei)
	}
	return d
}

// windowCharge converts an outflow in the EVM denomination to the uqor a
// window is charged, rounding up. An amount no window can hold (wider than
// 255 bits, beyond what the conversion accepts) is refused as an ordinary
// error, so only the call that asked for it fails.
func windowCharge(wei *big.Int, who string) (sdkmath.Int, error) {
	if wei.Sign() <= 0 {
		return sdkmath.ZeroInt(), nil
	}
	if wei.BitLen() > 255 {
		return sdkmath.Int{}, types.ErrEVMDelegatedActorWindow.Wrapf(
			"pqc: %s would move more than any EVM authorisation window can cover", who)
	}
	return types.WeiToUqorRoundUp(sdkmath.NewIntFromBigInt(wei)), nil
}

// settledScope applies the window's scope to what the account's code did
// and to the contracts its signature was accepted for, from the recorded
// steps. An action whose recipient was not recorded cannot be shown to be in
// scope and is refused.
func settledScope(w types.EVMAuthWindow, a EVMActor, actions bool) error {
	sc := scopeOf(w)
	if actions && a.Acted {
		if (w.NativeOnly || len(w.AllowedTargets) > 0) && len(a.Targets) == 0 && !a.Created {
			return types.ErrEVMDelegatedActorWindow.Wrapf(
				"pqc: the window of %s has a scope and the recipient of its code's action is not known", a.Address.String())
		}
		if a.Created {
			if err := actionInScope(sc, a.Address, true, common.Address{}); err != nil {
				return err
			}
		}
		for _, t := range a.Targets {
			if err := actionInScope(sc, a.Address, false, t); err != nil {
				return err
			}
		}
	}
	for _, v := range a.SignedFor {
		if err := signatureInScope(sc, a.Address, v); err != nil {
			return err
		}
	}
	return nil
}

// SettleEVMActors decides the settlement of one EVM execution against the
// windows of the accounts that acted in it, and returns the function that
// records it. It writes nothing itself.
//
// The rule is the window's own, applied to the actor instead of the signer:
//   - a delegated account other than the sender that acted (made an outgoing
//     call to code or a stateful precompile, or created a contract) or lost
//     native value must hold a post-quantum key and a live window, which admits
//     one more transaction and the value it lost;
//   - the sender of an EVM-lane transaction already had its declared value
//     and fee admitted by the ante handler; anything it lost beyond the
//     declared value (delegated code of its own, a precompile debit) must fit
//     in what remains of its window's value. Its transaction count is not
//     touched again: the ante handler counted this transaction.
//   - a module-internal sender was authorised by its own module and is not
//     settled.
//
// Reads and writes are off the gas meter: the settlement is not something the
// sender bought, and gas must be identical with and without it.
func (k Keeper) SettleEVMActors(ctx sdk.Context, from sdk.AccAddress, fromPreauthorised bool, valueWei *big.Int, actors []EVMActor) (func(sdk.Context) error, error) {
	free := ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	height := uint64(ctx.BlockHeight())
	// v3.2.8: the scope bounds the actions of the account's own code
	// (FeatureEVMDelegatedActorScope), and the key must be usable
	// (FeatureEVMWindowUsableKey, inside EVMLaneKey).
	scope := k.ProtocolFeatureEnabled(free, types.FeatureEVMDelegatedActorScope)
	costOnly := k.ProtocolFeatureEnabled(free, types.FeatureEVMDelegatedActorChargeOnCost)

	type charge struct {
		addr    sdk.AccAddress
		w       types.EVMAuthWindow
		outflow sdkmath.Int
	}
	var charges []charge

	for _, a := range actors {
		decrease := a.outflowWei()
		if a.Address.Equals(from) {
			if fromPreauthorised {
				continue
			}
			if scope && a.Delegated && a.Acted {
				if w, found := k.GetEVMWindow(free, a.Address); found {
					if err := settledScope(w, a, true); err != nil {
						return nil, err
					}
				}
			}
			extra := new(big.Int).Sub(decrease, valueWei)
			if extra.Sign() <= 0 {
				continue
			}
			outflow, err := windowCharge(extra, "sender "+a.Address.String())
			if err != nil {
				return nil, err
			}
			w, found := k.GetEVMWindow(free, a.Address)
			if !found || height > w.ExpiryHeight || w.MaxValue.IsNil() || w.UsedValue.IsNil() ||
				w.UsedValue.Add(outflow).GT(w.MaxValue) {
				return nil, types.ErrEVMDelegatedActorWindow.Wrapf(
					"pqc: sender %s moved %s uqor beyond the value it declared, and its window does not cover it",
					a.Address.String(), outflow)
			}
			w.UsedValue = w.UsedValue.Add(outflow)
			charges = append(charges, charge{a.Address, w, outflow})
			continue
		}
		// An account is charged here when its delegated code acted or it lost
		// value, or (recorded only from its switch) it granted a native
		// allowance. A contract accepting its signature (recorded from the
		// ecrecover switch) is checked against its live window and scope but
		// charged nothing: a signature is public once used, and anyone could
		// otherwise use up the account's window by replaying it.
		approving := a.ApprovedWei != nil && a.ApprovedWei.Sign() > 0
		acting := a.Delegated && (a.Acted || decrease.Sign() > 0)
		charged := acting || approving
		if !charged && !a.Signed {
			continue
		}
		// From FeatureEVMDelegatedActorChargeOnCost an account that is not
		// the sender is checked for every action, but charged window
		// transactions only for what costs it something it authorised: one
		// for each action its code took in a frame where its own signature
		// had been accepted (whoever verified it below that frame), and at
		// least one when it lost value or granted an allowance. A stranger
		// calling its code (a fallback handler, a receive hook), even after
		// replaying an old signature of it in another frame, uses nothing.
		txs := uint64(1)
		if costOnly {
			txs = uint64(a.AuthorisedActions)
			if txs == 0 && (decrease.Sign() > 0 || approving) {
				txs = 1
			}
			charged = txs > 0
		}
		outflow, err := windowCharge(decrease, "account "+a.Address.String())
		if err != nil {
			return nil, err
		}
		if !k.EVMLaneKey(free, a.Address.String()) {
			return nil, types.ErrEVMDelegatedActorWindow.Wrapf(
				"pqc: delegated account %s has no registered post-quantum key, so its code cannot act",
				a.Address.String())
		}
		w, found := k.GetEVMWindow(free, a.Address)
		if !found || !w.IsLive(height, outflow) {
			return nil, types.ErrEVMDelegatedActorWindow.Wrapf(
				"pqc: delegated account %s has no window covering this action (%s uqor)",
				a.Address.String(), outflow)
		}
		if err := settledScope(w, a, scope && a.Delegated); err != nil {
			return nil, err
		}
		if !charged {
			continue
		}
		if w.UsedTxs+txs > w.MaxTxs {
			return nil, types.ErrEVMDelegatedActorWindow.Wrapf(
				"pqc: the window of %s has %d transactions left, this execution used %d under its signature",
				a.Address.String(), w.MaxTxs-w.UsedTxs, txs)
		}
		w.UsedTxs += txs
		w.UsedValue = w.UsedValue.Add(outflow)
		charges = append(charges, charge{a.Address, w, outflow})
	}

	return func(c sdk.Context) error {
		c = c.WithGasMeter(storetypes.NewInfiniteGasMeter())
		for _, ch := range charges {
			if err := k.SetEVMWindow(c, ch.addr, ch.w); err != nil {
				return err
			}
			k.emitEVMWindowUsed(c, ch.addr, ch.w, ch.outflow, types.EVMWindowUsedSourceSettlement)
		}
		return nil
	}, nil
}
