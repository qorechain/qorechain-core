package keeper

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// Storage and consumption of the EVM-lane authorisation window.
//
// The window is the post-quantum authorisation that an EVM transaction cannot carry
// itself. See x/pqc/types/evm_window.go for why it has to work this way.
//
// The account opens the window with a Cosmos-lane message. That is the whole
// security argument, and it is inherited rather than reimplemented: the Cosmos ante
// already requires an ML-DSA signature for any message outside the registration-only
// set, and MsgOpenEVMWindow is not in that set.
//
// That argument holds only for a message that is the transaction's own. The
// ante verifies the transaction's signers, so a window message dispatched
// from inside another one (authz MsgExec, an x/group proposal, a contract)
// was authorised by the grantee, the group or the contract, never by the
// account it names. From FeaturePQCConsentOuterSigner the handlers therefore
// check that the account is one of the signers whose post-quantum signature
// the ante verified (requireConsentSigner), and from
// FeaturePQCConsentAuthzLimiter the ante refuses these messages inside authz.

// GetEVMWindow returns an account's window and whether one is stored.
func (k Keeper) GetEVMWindow(ctx sdk.Context, addr sdk.AccAddress) (types.EVMAuthWindow, bool) {
	bz := ctx.KVStore(k.storeKey).Get(types.EVMWindowKey(addr))
	if bz == nil {
		return types.EVMAuthWindow{}, false
	}
	var w types.EVMAuthWindow
	if err := json.Unmarshal(bz, &w); err != nil {
		// A window that cannot be decoded must not be treated as an authorisation.
		k.logger.Error("undecodable EVM window, treating as absent", "address", addr.String(), "error", err)
		return types.EVMAuthWindow{}, false
	}
	return w, true
}

// SetEVMWindow stores a window.
func (k Keeper) SetEVMWindow(ctx sdk.Context, addr sdk.AccAddress, w types.EVMAuthWindow) error {
	bz, err := json.Marshal(w)
	if err != nil {
		return fmt.Errorf("marshal EVM window: %w", err)
	}
	ctx.KVStore(k.storeKey).Set(types.EVMWindowKey(addr), bz)
	return nil
}

// DeleteEVMWindow removes a window, which is how a revocation takes effect.
func (k Keeper) DeleteEVMWindow(ctx sdk.Context, addr sdk.AccAddress) {
	ctx.KVStore(k.storeKey).Delete(types.EVMWindowKey(addr))
}

// ConsumeEVMWindow admits one EVM transaction against the sender's window, or
// refuses it.
//
// Consumption happens in the ante handler, before execution, the same place and for
// the same reason the account sequence is consumed there: the decision to admit a
// transaction has to be made before it runs, and a transaction that is admitted and
// then fails has still used its authorisation. A caller who wants the failed
// attempt back has to open another window, which is the correct outcome. Holding the
// count until execution succeeded would let a stream of deliberately failing
// transactions probe an account without ever consuming its authorisation.
//
// outflow is the transferred value PLUS the maximum fee the transaction could pay,
// both converted to uqor rounding up. Both drain the account, so both are bounded.
func (k Keeper) ConsumeEVMWindow(ctx sdk.Context, addr sdk.AccAddress, outflow sdkmath.Int) error {
	height := uint64(ctx.BlockHeight())

	w, found := k.GetEVMWindow(ctx, addr)
	if !found {
		return types.ErrNoEVMWindow.Wrapf(
			"account %s has no open EVM authorisation window; open one with "+
				"MsgOpenEVMWindow, signed on the Cosmos lane with the account's "+
				"post-quantum key", addr.String())
	}
	if !w.IsLive(height, outflow) {
		blocks, txs, value := w.Remaining(height)
		return types.ErrEVMWindowExhausted.Wrapf(
			"the EVM authorisation window for %s does not admit this transaction "+
				"(remaining: %d blocks, %d transactions, %s uqor; this transaction "+
				"needs %s uqor)", addr.String(), blocks, txs, value, outflow)
	}

	w.UsedTxs++
	w.UsedValue = w.UsedValue.Add(outflow)
	if err := k.SetEVMWindow(ctx, addr, w); err != nil {
		return err
	}

	k.emitEVMWindowUsed(ctx, addr, w, outflow, types.EVMWindowUsedSourceAnte)
	return nil
}

// emitEVMWindowUsed reports one charge to a window, for wallets: w is the
// window after the charge and charged what the charge added to its used
// value. From the feature on only, so replay below it emits what it did.
// Emitting charges no gas, and the switch is read off the meter.
//
// The event lives or dies with the charge. The ante handler's charge is
// emitted on the ante context, whose events baseapp keeps in the
// transaction's result whether execution then succeeds or reverts. The
// settlement's charge is emitted on the EVM keeper's cache context, whose
// commit moves its events to the message context with its writes.
func (k Keeper) emitEVMWindowUsed(ctx sdk.Context, addr sdk.AccAddress, w types.EVMAuthWindow, charged sdkmath.Int, source string) {
	if !k.ProtocolFeatureEnabled(ctx, types.FeatureEVMWindowUsedEvent) {
		return
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		types.EventTypeEVMWindowUsed,
		sdk.NewAttribute(types.AttributeKeyAddress, addr.String()),
		sdk.NewAttribute(types.AttributeKeyEVMAddress, common.BytesToAddress(addr).Hex()),
		sdk.NewAttribute(types.AttributeKeyWindowOpenHeight, fmt.Sprint(w.OpenedHeight)),
		sdk.NewAttribute(types.AttributeKeyUsedTxs, fmt.Sprint(w.UsedTxs)),
		sdk.NewAttribute(types.AttributeKeyUsedValue, w.UsedValue.String()),
		sdk.NewAttribute(types.AttributeKeyTxValue, charged.String()),
		sdk.NewAttribute(types.AttributeKeySource, source),
	))
}

// OpenEVMWindow handles MsgOpenEVMWindow.
func (s *msgServer) OpenEVMWindow(goCtx context.Context, msg *types.MsgOpenEVMWindow) (*types.MsgOpenEVMWindowResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if c := s.keeper.canonicalAcc(ctx, msg.Sender); c != msg.Sender {
		m := *msg
		m.Sender = c
		msg = &m
	}

	// A scope is honoured only from the feature on. Below it the binary that
	// produced the block did not know the fields, so a window that asked for
	// one must not be opened without it: the holder would believe tokens were
	// bounded when they were not.
	if msg.HasScope() && !s.keeper.ProtocolFeatureEnabled(ctx, types.FeatureEVMPQCWindowTargets) {
		return nil, types.ErrInvalidEVMWindow.Wrap(
			"native_only and allowed_targets are not enabled on this chain yet")
	}
	// Validators likewise only from their own switch.
	if len(msg.Validators) > 0 && !s.keeper.ProtocolFeatureEnabled(ctx, types.FeatureEVMWindowValidators) {
		return nil, types.ErrInvalidEVMWindow.Wrap("validators are not enabled on this chain yet")
	}
	// Staking validators likewise only from their own switch.
	if len(msg.StakingValidators) > 0 && !s.keeper.ProtocolFeatureEnabled(ctx, types.FeatureEVMWindowStakingValidators) {
		return nil, types.ErrInvalidEVMWindow.Wrap("staking_validators are not enabled on this chain yet")
	}
	// IBC receivers likewise only from their own switch.
	if len(msg.IbcReceivers) > 0 && !s.keeper.ProtocolFeatureEnabled(ctx, types.FeatureEVMPrecompileMethodAllowlist) {
		return nil, types.ErrInvalidEVMWindow.Wrap("ibc_receivers are not enabled on this chain yet")
	}
	if err := msg.Validate(); err != nil {
		return nil, types.ErrInvalidEVMWindow.Wrap(err.Error())
	}
	addr, err := sdk.AccAddressFromBech32(msg.Sender)
	if err != nil {
		return nil, types.ErrInvalidEVMWindow.Wrapf("invalid sender: %s", err)
	}
	if err := s.keeper.requireConsentSigner(ctx, msg.Sender, msg); err != nil {
		return nil, err
	}

	// An account with no registered key cannot open a window, and therefore cannot
	// use the EVM lane at all. This is the rule that closes the enrolment gap: the
	// chain states that every account must hold an ML-DSA key before transacting,
	// and until now that was true of the Cosmos lane only.
	if _, found := s.keeper.GetPQCAccount(ctx, msg.Sender); !found {
		return nil, types.ErrInvalidEVMWindow.Wrapf(
			"account %s has no registered post-quantum key; register one before "+
				"using the EVM lane", msg.Sender)
	}

	height := uint64(ctx.BlockHeight())
	// Opening REPLACES any existing window rather than extending it. Extending would
	// mean a second authorisation silently inherits the consumption of the first, so
	// the holder could not tell what they had just authorised.
	w := types.EVMAuthWindow{
		ExpiryHeight: height + msg.Blocks,
		MaxTxs:       msg.MaxTxs,
		UsedTxs:      0,
		MaxValue:     msg.MaxValue,
		UsedValue:    sdkmath.ZeroInt(),
		OpenedHeight: height,
		// Both are empty unless the feature is on (refused above otherwise),
		// and empty fields are omitted from the stored form.
		NativeOnly:     msg.NativeOnly,
		AllowedTargets: types.NormalizeEVMWindowTargets(msg.AllowedTargets),
		// Empty unless its switch is on (refused above otherwise).
		Validators: types.NormalizeEVMWindowTargets(msg.Validators),
		// Empty unless its switch is on (refused above otherwise).
		StakingValidators: types.NormalizeStakingValidators(msg.StakingValidators),
		// Empty unless its switch is on (refused above otherwise).
		IBCReceivers: msg.IbcReceivers,
	}
	if err := s.keeper.SetEVMWindow(ctx, addr, w); err != nil {
		return nil, err
	}

	attrs := []sdk.Attribute{
		sdk.NewAttribute("address", msg.Sender),
		sdk.NewAttribute("expiry_height", fmt.Sprint(w.ExpiryHeight)),
		sdk.NewAttribute("max_txs", fmt.Sprint(w.MaxTxs)),
		sdk.NewAttribute("max_value", w.MaxValue.String()),
	}
	if w.NativeOnly {
		attrs = append(attrs, sdk.NewAttribute("native_only", "true"))
	}
	if len(w.AllowedTargets) > 0 {
		attrs = append(attrs, sdk.NewAttribute("allowed_targets", strings.Join(w.AllowedTargets, ",")))
	}
	if len(w.Validators) > 0 {
		attrs = append(attrs, sdk.NewAttribute("validators", strings.Join(w.Validators, ",")))
	}
	if len(w.StakingValidators) > 0 {
		attrs = append(attrs, sdk.NewAttribute("staking_validators", strings.Join(w.StakingValidators, ",")))
	}
	if len(w.IBCReceivers) > 0 {
		attrs = append(attrs, sdk.NewAttribute("ibc_receivers", strings.Join(w.IBCReceivers, ",")))
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent("pqc_evm_window_opened", attrs...))
	return &types.MsgOpenEVMWindowResponse{ExpiryHeight: w.ExpiryHeight}, nil
}

// CloseEVMWindow handles MsgCloseEVMWindow.
//
// Revocation is the other half of a bounded authorisation: the holder of the
// post-quantum key must be able to end it the moment they suspect the classical key
// is compromised, without waiting for the window to expire.
func (s *msgServer) CloseEVMWindow(goCtx context.Context, msg *types.MsgCloseEVMWindow) (*types.MsgCloseEVMWindowResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if c := s.keeper.canonicalAcc(ctx, msg.Sender); c != msg.Sender {
		m := *msg
		m.Sender = c
		msg = &m
	}

	addr, err := sdk.AccAddressFromBech32(msg.Sender)
	if err != nil {
		return nil, types.ErrInvalidEVMWindow.Wrapf("invalid sender: %s", err)
	}
	if err := s.keeper.requireConsentSigner(ctx, msg.Sender, msg); err != nil {
		return nil, err
	}
	s.keeper.DeleteEVMWindow(ctx, addr)
	// One revocation ends every EVM-lane authorisation, including a pending
	// EIP-7702 consent. Only from the plan height: the delete costs gas even
	// on an absent key, and a close below it must cost what it did.
	if s.keeper.ProtocolFeatureEnabled(ctx, types.FeatureEVM7702AuthorityConsent) {
		s.keeper.DeleteEVMDelegationConsent(ctx, addr)
	}

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"pqc_evm_window_closed",
		sdk.NewAttribute("address", msg.Sender),
	))
	return &types.MsgCloseEVMWindowResponse{}, nil
}

// endEVMConsentOnKeyChange deletes the account's EVM window and EIP-7702
// consent when its post-quantum key is replaced by a rotation or a migration,
// from FeaturePQCRotationEndsEVMConsent: they were authorised by the key that
// was just retired. It emits pqc_evm_window_closed, as MsgCloseEVMWindow
// does, with reason key_change, only when there was something to end. Below
// the switch it reads and writes nothing.
func (s *msgServer) endEVMConsentOnKeyChange(ctx sdk.Context, sender string) {
	if !s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCRotationEndsEVMConsent) {
		return
	}
	s.endEVMConsentOnReplace(ctx, sender)
}

// endEVMConsentOnReplace deletes the account's EVM window and EIP-7702
// consent and emits pqc_evm_window_closed with reason key_change, only when
// there was something to end. Its callers decide the switch.
func (s *msgServer) endEVMConsentOnReplace(ctx sdk.Context, sender string) {
	addr, err := sdk.AccAddressFromBech32(sender)
	if err != nil {
		return
	}
	// From pqc-key-change-clears-evm-delegation the
	// EIP-7702 delegation the retired key authorised is removed too, whether
	// or not a window or a consent is left to end. Below the switch nothing
	// of it is read.
	if s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCKeyChangeClearsEVMDelegation) {
		s.clearEVMDelegationOnKeyChange(ctx, addr, sender)
	}
	store := ctx.KVStore(s.keeper.storeKey)
	hadWindow := store.Has(types.EVMWindowKey(addr))
	hadConsent := store.Has(types.EVMDelegationConsentKey(addr))
	if !hadWindow && !hadConsent {
		return
	}
	s.keeper.DeleteEVMWindow(ctx, addr)
	s.keeper.DeleteEVMDelegationConsent(ctx, addr)
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"pqc_evm_window_closed",
		sdk.NewAttribute("address", sender),
		sdk.NewAttribute("reason", "key_change"),
	))
}

// clearEVMDelegationOnKeyChange removes the account's EIP-7702 delegation
// designator, as MsgClearEVMDelegation does, when its post-quantum key is
// replaced, and emits pqc_evm_delegation_cleared with reason key_change. An
// account without a designator (no code, or contract code, which is never a
// delegation) is left as it is and nothing is emitted.
func (s *msgServer) clearEVMDelegationOnKeyChange(ctx sdk.Context, addr sdk.AccAddress, sender string) {
	if s.keeper.evm == nil || s.keeper.evm.k == nil {
		return
	}
	evmAddr := common.BytesToAddress(addr)
	target, ok := s.keeper.currentDelegation(ctx, evmAddr)
	if !ok {
		return
	}
	s.keeper.evm.k.DeleteCodeHash(ctx, evmAddr)
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"pqc_evm_delegation_cleared",
		sdk.NewAttribute("address", sender),
		sdk.NewAttribute("delegate", strings.ToLower(target.Hex())),
		sdk.NewAttribute("reason", "key_change"),
	))
}
