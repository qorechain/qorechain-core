package keeper

import (
	"context"
	"crypto/ed25519"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"

	sdkmath "cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
	svmtypes "github.com/qorechain/qorechain-core/x/svm/types"
)

// Storage and consumption of the SVM-lane authorisation window (v3.2.9,
// FeatureSVMPQCWindow). See x/pqc/types/svm_window.go for the design; it is
// the EVM window for Solana-format transactions.
//
// Two records per window: the window under the account, and an index from
// the authorised ed25519 key to the account. One key authorises at most one
// account at a time, so a Solana transaction resolves to exactly one account.

// GetSVMWindow returns an account's SVM window.
func (k Keeper) GetSVMWindow(ctx sdk.Context, addr sdk.AccAddress) (types.SVMAuthWindow, bool) {
	bz := ctx.KVStore(k.storeKey).Get(types.SVMWindowKey(addr))
	if bz == nil {
		return types.SVMAuthWindow{}, false
	}
	var w types.SVMAuthWindow
	if err := json.Unmarshal(bz, &w); err != nil {
		k.logger.Error("undecodable SVM window, treating as absent", "address", addr.String(), "error", err)
		return types.SVMAuthWindow{}, false
	}
	return w, true
}

// SetSVMWindow stores a window and its key index.
func (k Keeper) SetSVMWindow(ctx sdk.Context, addr sdk.AccAddress, w types.SVMAuthWindow) error {
	pk, err := svmtypes.Base58DecodeCanonical(w.Pubkey)
	if err != nil {
		return types.ErrInvalidSVMWindow.Wrapf("window key: %v", err)
	}
	bz, err := json.Marshal(w)
	if err != nil {
		return fmt.Errorf("marshal SVM window: %w", err)
	}
	store := ctx.KVStore(k.storeKey)
	store.Set(types.SVMWindowKey(addr), bz)
	store.Set(types.SVMWindowByPubkeyKey(pk), addr)
	return nil
}

// DeleteSVMWindow removes an account's window and its key index. It reports
// whether there was one.
func (k Keeper) DeleteSVMWindow(ctx sdk.Context, addr sdk.AccAddress) bool {
	w, found := k.GetSVMWindow(ctx, addr)
	store := ctx.KVStore(k.storeKey)
	if found {
		if pk, err := svmtypes.Base58DecodeCanonical(w.Pubkey); err == nil {
			// Only drop the index if it still points here.
			if owner := store.Get(types.SVMWindowByPubkeyKey(pk)); sdk.AccAddress(owner).Equals(addr) {
				store.Delete(types.SVMWindowByPubkeyKey(pk))
			}
		}
	}
	store.Delete(types.SVMWindowKey(addr))
	return found
}

// GetSVMWindowByPubkey resolves an ed25519 key to the account whose window
// authorises it. found is false when no window names the key, or the index
// is stale (the account's window now names another key).
func (k Keeper) GetSVMWindowByPubkey(ctx sdk.Context, pubkey [32]byte) (sdk.AccAddress, types.SVMAuthWindow, bool) {
	owner := ctx.KVStore(k.storeKey).Get(types.SVMWindowByPubkeyKey(pubkey))
	if owner == nil {
		return nil, types.SVMAuthWindow{}, false
	}
	addr := sdk.AccAddress(owner)
	w, found := k.GetSVMWindow(ctx, addr)
	if !found || w.Pubkey != svmtypes.Base58Encode(pubkey) {
		return nil, types.SVMAuthWindow{}, false
	}
	return addr, w, true
}

// SVMWindowKeyUsable reports, for the Solana signer resolution, whether the
// account a window binds a key to may still act through it: from
// svm-window-key-usable-each-use it must hold a usable post-quantum key
// (UsablePQCKey, as the EVM lane requires from evm-window-usable-key); below
// the switch every window acts. Off the gas meter, so the gas is the same
// either side of it.
func (k Keeper) SVMWindowKeyUsable(ctx sdk.Context, addr sdk.AccAddress) bool {
	if !k.ProtocolFeatureEnabled(ctx.WithGasMeter(storetypes.NewInfiniteGasMeter()), types.FeatureSVMWindowKeyUsableEachUse) {
		return true
	}
	return k.UsablePQCKey(ctx, addr.String())
}

// ChargeSVMWindowTx admits one Solana transaction against the account's
// window and charges its fee (uqor), or refuses. Called by the SVM ante
// handler, so the charge stands even if the transaction then fails, as the
// EVM window's charge does.
func (k Keeper) ChargeSVMWindowTx(ctx sdk.Context, addr sdk.AccAddress, fee sdkmath.Int, solanaSig string) error {
	height := uint64(ctx.BlockHeight())
	w, found := k.GetSVMWindow(ctx, addr)
	if !found {
		return types.ErrNoSVMWindow.Wrapf("account %s has no open SVM authorisation window", addr)
	}
	if !w.IsLive(height, fee) {
		blocks, txs, value := w.Remaining(height)
		return types.ErrSVMWindowExhausted.Wrapf(
			"the SVM authorisation window for %s does not admit this transaction "+
				"(remaining: %d blocks, %d transactions, %s uqor; the fee is %s uqor)",
			addr, blocks, txs, value, fee)
	}
	w.UsedTxs++
	w.UsedValue = w.UsedValue.Add(fee)
	if err := k.SetSVMWindow(ctx, addr, w); err != nil {
		return err
	}
	k.emitSVMWindowUsed(ctx, addr, w, fee, types.EVMWindowUsedSourceAnte, solanaSig)
	return nil
}

// ChargeSVMWindowValue charges what an admitted transaction took from the
// account beyond its fee, or refuses (the caller reverts the transaction).
// A zero outflow charges and emits nothing.
func (k Keeper) ChargeSVMWindowValue(ctx sdk.Context, addr sdk.AccAddress, outflow sdkmath.Int, solanaSig string) error {
	if outflow.IsNil() || !outflow.IsPositive() {
		return nil
	}
	height := uint64(ctx.BlockHeight())
	w, found := k.GetSVMWindow(ctx, addr)
	if !found {
		return types.ErrNoSVMWindow.Wrapf("account %s has no open SVM authorisation window", addr)
	}
	if !w.CanSpend(height, outflow) {
		_, _, value := w.Remaining(height)
		return types.ErrSVMWindowExhausted.Wrapf(
			"the transaction takes %s uqor from %s, the SVM window has %s uqor left",
			outflow, addr, value)
	}
	w.UsedValue = w.UsedValue.Add(outflow)
	if err := k.SetSVMWindow(ctx, addr, w); err != nil {
		return err
	}
	k.emitSVMWindowUsed(ctx, addr, w, outflow, types.EVMWindowUsedSourceSettlement, solanaSig)
	return nil
}

// EventSVMWindowUsedSourceOnBehalf marks a charge to a window's on-behalf
// budget (a MsgExecuteProgram sent under an authz grant).
const EventSVMWindowUsedSourceOnBehalf = "on_behalf"

// ChargeSVMWindowOnBehalfTx admits one MsgExecuteProgram sent in the
// account's name under an authz grant against the window's on-behalf budget
// (separate from the ed25519 key's), or refuses.
func (k Keeper) ChargeSVMWindowOnBehalfTx(ctx sdk.Context, addr sdk.AccAddress) error {
	height := uint64(ctx.BlockHeight())
	w, found := k.GetSVMWindow(ctx, addr)
	if !found {
		return types.ErrNoSVMWindow.Wrapf("account %s has no open SVM authorisation window", addr)
	}
	if !w.OnBehalfAdmits(height) {
		return types.ErrSVMWindowExhausted.Wrapf(
			"the SVM window of %s admits no further execution under an authz grant "+
				"(on-behalf budget: %d of %d used, expiry height %d)", addr, w.OnBehalfUsedTxs, w.OnBehalfMaxTxs, w.ExpiryHeight)
	}
	w.OnBehalfUsedTxs++
	if err := k.SetSVMWindow(ctx, addr, w); err != nil {
		return err
	}
	k.emitSVMWindowUsed(ctx, addr, w, sdkmath.ZeroInt(), EventSVMWindowUsedSourceOnBehalf, "")
	return nil
}

// ChargeSVMWindowOnBehalfValue charges what an on-behalf execution took to
// the on-behalf value budget, or refuses (the caller reverts).
func (k Keeper) ChargeSVMWindowOnBehalfValue(ctx sdk.Context, addr sdk.AccAddress, outflow sdkmath.Int) error {
	if outflow.IsNil() || !outflow.IsPositive() {
		return nil
	}
	w, found := k.GetSVMWindow(ctx, addr)
	if !found {
		return types.ErrNoSVMWindow.Wrapf("account %s has no open SVM authorisation window", addr)
	}
	if !w.OnBehalfCanSpend(uint64(ctx.BlockHeight()), outflow) {
		return types.ErrSVMWindowExhausted.Wrapf(
			"the execution takes %s uqor from %s, the on-behalf budget of its SVM window has %s uqor left "+
				"(on_behalf_max_value must cover what each execution moves plus the SVM flat fee every nested message pays: "+
				"at least on_behalf_max_txs x the flat fee)",
			outflow, addr, w.OnBehalfMax().Sub(w.OnBehalfUsed()))
	}
	used := w.OnBehalfUsed().Add(outflow)
	w.OnBehalfUsedValue = &used
	if err := k.SetSVMWindow(ctx, addr, w); err != nil {
		return err
	}
	k.emitSVMWindowUsed(ctx, addr, w, outflow, EventSVMWindowUsedSourceOnBehalf, "")
	return nil
}

// EventSVMWindowUsedSourceBridge marks a charge to a window's EVM bridge
// budget (a call into the SVM through 0x0901 for the account, v3.2.10).
const EventSVMWindowUsedSourceBridge = "bridge"

// ChargeSVMWindowBridgeTx admits one call into the SVM through the EVM
// bridge for the account against the window's bridge budget
// (crossvm-bridge-svm), or refuses. The on-behalf budget is never used for
// it: that one is what authz grantees may spend.
func (k Keeper) ChargeSVMWindowBridgeTx(ctx sdk.Context, addr sdk.AccAddress) error {
	height := uint64(ctx.BlockHeight())
	w, found := k.GetSVMWindow(ctx, addr)
	if !found {
		return types.ErrNoSVMWindow.Wrapf("account %s has no open SVM authorisation window", addr)
	}
	if !w.BridgeAdmits(height) {
		return types.ErrSVMWindowExhausted.Wrapf(
			"the SVM window of %s admits no further call through the EVM bridge "+
				"(bridge budget: %d of %d used, expiry height %d; open a window with bridge_max_txs)",
			addr, w.BridgeUsedTxs, w.BridgeMaxTxs, w.ExpiryHeight)
	}
	w.BridgeUsedTxs++
	if err := k.SetSVMWindow(ctx, addr, w); err != nil {
		return err
	}
	k.emitSVMWindowUsed(ctx, addr, w, sdkmath.ZeroInt(), EventSVMWindowUsedSourceBridge, "")
	return nil
}

// ChargeSVMWindowBridgeValue charges what a bridge call took to the bridge
// value budget, or refuses (the caller reverts).
func (k Keeper) ChargeSVMWindowBridgeValue(ctx sdk.Context, addr sdk.AccAddress, outflow sdkmath.Int) error {
	if outflow.IsNil() || !outflow.IsPositive() {
		return nil
	}
	w, found := k.GetSVMWindow(ctx, addr)
	if !found {
		return types.ErrNoSVMWindow.Wrapf("account %s has no open SVM authorisation window", addr)
	}
	if !w.BridgeCanSpend(uint64(ctx.BlockHeight()), outflow) {
		return types.ErrSVMWindowExhausted.Wrapf(
			"the bridge call takes %s uqor from %s, the bridge budget of its SVM window has %s uqor left",
			outflow, addr, w.BridgeMax().Sub(w.BridgeUsed()))
	}
	used := w.BridgeUsed().Add(outflow)
	w.BridgeUsedValue = &used
	if err := k.SetSVMWindow(ctx, addr, w); err != nil {
		return err
	}
	k.emitSVMWindowUsed(ctx, addr, w, outflow, EventSVMWindowUsedSourceBridge, "")
	return nil
}

func (k Keeper) emitSVMWindowUsed(ctx sdk.Context, addr sdk.AccAddress, w types.SVMAuthWindow, charged sdkmath.Int, source, solanaSig string) {
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		types.EventTypeSVMWindowUsed,
		sdk.NewAttribute(types.AttributeKeyAddress, addr.String()),
		sdk.NewAttribute(types.AttributeKeySVMPubkey, w.Pubkey),
		sdk.NewAttribute(types.AttributeKeySolanaSignature, solanaSig),
		sdk.NewAttribute(types.AttributeKeyWindowOpenHeight, fmt.Sprint(w.OpenedHeight)),
		sdk.NewAttribute(types.AttributeKeyUsedTxs, fmt.Sprint(w.UsedTxs)),
		sdk.NewAttribute(types.AttributeKeyUsedValue, w.UsedValue.String()),
		sdk.NewAttribute(types.AttributeKeyTxValue, charged.String()),
		sdk.NewAttribute(types.AttributeKeySource, source),
	))
}

// requireSVMWindowSigner is svm-window-own-message (v3.2.9): the SVM window
// messages take the EVM window messages' signer check, the same code path
// (requireConsentSigner), so from pqc-consent-own-message the message must
// be the account's own top-level message. The outer-signer floor checked
// before it stays unconditional.
func (k Keeper) requireSVMWindowSigner(ctx sdk.Context, account string, msg sdk.Msg) error {
	if !k.ProtocolFeatureEnabled(ctx, types.FeatureSVMWindowOwnMessage) {
		return nil
	}
	return k.requireConsentSigner(ctx, account, msg)
}

func (k Keeper) getAllSVMWindows(ctx sdk.Context) []types.GenesisSVMWindow {
	iter := storetypes.KVStorePrefixIterator(ctx.KVStore(k.storeKey), types.SVMWindowPrefix)
	defer iter.Close()
	var out []types.GenesisSVMWindow
	for ; iter.Valid(); iter.Next() {
		var w types.SVMAuthWindow
		if err := json.Unmarshal(iter.Value(), &w); err != nil {
			continue
		}
		addr := sdk.AccAddress(iter.Key()[len(types.SVMWindowPrefix):])
		out = append(out, types.GenesisSVMWindow{Address: addr.String(), Window: w})
	}
	return out
}

// OpenSVMWindow handles MsgOpenSVMWindow.
// svmWindowKeyProofGas is charged for the ed25519 verification of a window's
// key proof: what the SDK charges for an ed25519 transaction signature.
const svmWindowKeyProofGas = 590

func (s *msgServer) OpenSVMWindow(goCtx context.Context, msg *types.MsgOpenSVMWindow) (*types.MsgOpenSVMWindowResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if c := s.keeper.canonicalAcc(ctx, msg.Sender); c != msg.Sender {
		m := *msg
		m.Sender = c
		msg = &m
	}
	if !s.keeper.ProtocolFeatureEnabled(ctx, types.FeatureSVMPQCWindow) {
		return nil, types.ErrInvalidSVMWindow.Wrap("the SVM authorisation window is not enabled on this chain yet")
	}
	if err := msg.Validate(); err != nil {
		return nil, types.ErrInvalidSVMWindow.Wrap(err.Error())
	}
	// The EVM bridge budget exists from crossvm-bridge-svm (v3.2.10); below
	// it a request that sets it is refused, as one carrying the fields was
	// before they existed.
	if msg.HasBridgeBudget() && !s.keeper.ProtocolFeatureEnabled(ctx, types.FeatureCrossVMBridgeSVM) {
		return nil, types.ErrInvalidSVMWindow.Wrap("bridge_max_txs and bridge_max_value are not enabled at this height")
	}
	addr, err := sdk.AccAddressFromBech32(msg.Sender)
	if err != nil {
		return nil, types.ErrInvalidSVMWindow.Wrapf("invalid sender: %s", err)
	}
	// A new message: the outer-signer rule applies from its first block,
	// whatever FeaturePQCConsentOuterSigner says.
	if err := types.RequireVerifiedOuterSigner(ctx, msg.Sender); err != nil {
		return nil, err
	}
	if err := s.keeper.requireSVMWindowSigner(ctx, msg.Sender, msg); err != nil {
		return nil, err
	}
	if _, found := s.keeper.GetPQCAccount(ctx, msg.Sender); !found {
		return nil, types.ErrInvalidSVMWindow.Wrapf(
			"account %s has no registered post-quantum key; register one before using the SVM lane", msg.Sender)
	}

	pk := msg.Pubkey32()
	// From pqc-svm-window-key-proof the window needs the Solana key's own
	// signature over this chain, this sender and this key: a Solana public
	// key is public, and without the proof any account could bind someone
	// else's key to itself (and so keep its owner from binding it).
	keyProven := false
	if s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCSVMWindowKeyProof) {
		keyProven = true
		ctx.GasMeter().ConsumeGas(svmWindowKeyProofGas, "svm window key proof")
		// The proof signs the key's count of windows opened so far, so it
		// opens this window only.
		nonce := s.keeper.SVMWindowKeyNonce(ctx, pk)
		signBytes := types.SVMWindowKeyProofSignBytes(ctx.ChainID(), msg.Sender, pk, nonce)
		if len(msg.SVMKeyProof) != ed25519.SignatureSize ||
			!ed25519.Verify(ed25519.PublicKey(pk[:]), signBytes, msg.SVMKeyProof) {
			// The expected nonce is named in the error (the ABCI log
			// of the refusal, and the simulation's error), so an SDK that
			// signed another nonce sees which; Query/SVMWindowKeyProof gives
			// it ahead.
			return nil, types.ErrInvalidSVMWindow.Wrapf(
				"svm_key_proof must be the signature of %s over %q (expected_nonce=%d; Query/SVMWindowKeyProof returns it): prove that you hold the Solana key the window binds",
				svmtypes.Base58Encode(pk), signBytes, nonce)
		}
	}
	// One key, one account: a key another account's window still names is
	// refused, so a transaction it signs resolves to exactly one account.
	if other, _, found := s.keeper.GetSVMWindowByPubkey(ctx, pk); found && !other.Equals(addr) {
		return nil, types.ErrInvalidSVMWindow.Wrapf(
			"%s is authorised by another account's SVM window", svmtypes.Base58Encode(pk))
	}

	// Opening replaces the account's window, its key included.
	s.keeper.DeleteSVMWindow(ctx, addr)

	height := uint64(ctx.BlockHeight())
	w := types.SVMAuthWindow{
		Pubkey:          svmtypes.Base58Encode(pk),
		ExpiryHeight:    height + msg.Blocks,
		MaxTxs:          msg.MaxTxs,
		MaxValue:        msg.MaxValue,
		UsedValue:       sdkmath.ZeroInt(),
		OpenedHeight:    height,
		AllowedPrograms: append([]string(nil), msg.AllowedPrograms...),
		KeyProven:       keyProven,
	}
	if len(w.AllowedPrograms) == 0 {
		w.AllowedPrograms = nil
	}
	// The on-behalf budget (svm-execute-on-behalf-window), stored only when
	// the account set one.
	if msg.OnBehalfMaxTxs > 0 {
		max := sdkmath.ZeroInt()
		if v := msg.OnBehalfMaxValue; v != nil && !v.IsNil() {
			max = *v
		}
		used := sdkmath.ZeroInt()
		w.OnBehalfMaxTxs, w.OnBehalfMaxValue, w.OnBehalfUsedValue = msg.OnBehalfMaxTxs, &max, &used
	}
	// The EVM bridge budget (crossvm-bridge-svm), stored only when set: a
	// window without one (every window opened before the switch) admits no
	// call through 0x0901.
	if msg.BridgeMaxTxs > 0 {
		max := sdkmath.ZeroInt()
		if v := msg.BridgeMaxValue; v != nil && !v.IsNil() {
			max = *v
		}
		used := sdkmath.ZeroInt()
		w.BridgeMaxTxs, w.BridgeMaxValue, w.BridgeUsedValue = msg.BridgeMaxTxs, &max, &used
	}
	if err := s.keeper.SetSVMWindow(ctx, addr, w); err != nil {
		return nil, err
	}
	if keyProven {
		s.keeper.setSVMWindowKeyNonce(ctx, pk, s.keeper.SVMWindowKeyNonce(ctx, pk)+1)
	}

	attrs := []sdk.Attribute{
		sdk.NewAttribute(types.AttributeKeyAddress, msg.Sender),
		sdk.NewAttribute(types.AttributeKeySVMPubkey, w.Pubkey),
		sdk.NewAttribute("expiry_height", fmt.Sprint(w.ExpiryHeight)),
		sdk.NewAttribute("max_txs", fmt.Sprint(w.MaxTxs)),
		sdk.NewAttribute("max_value", w.MaxValue.String()),
	}
	if len(w.AllowedPrograms) > 0 {
		attrs = append(attrs, sdk.NewAttribute("allowed_programs", strings.Join(w.AllowedPrograms, ",")))
	}
	if w.OnBehalfMaxTxs > 0 {
		attrs = append(attrs, sdk.NewAttribute("on_behalf_max_txs", fmt.Sprint(w.OnBehalfMaxTxs)),
			sdk.NewAttribute("on_behalf_max_value", w.OnBehalfMax().String()))
	}
	if w.BridgeMaxTxs > 0 {
		attrs = append(attrs, sdk.NewAttribute("bridge_max_txs", fmt.Sprint(w.BridgeMaxTxs)),
			sdk.NewAttribute("bridge_max_value", w.BridgeMax().String()))
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent(types.EventTypeSVMWindowOpened, attrs...))
	return &types.MsgOpenSVMWindowResponse{ExpiryHeight: w.ExpiryHeight}, nil
}

// CloseSVMWindow handles MsgCloseSVMWindow.
func (s *msgServer) CloseSVMWindow(goCtx context.Context, msg *types.MsgCloseSVMWindow) (*types.MsgCloseSVMWindowResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if c := s.keeper.canonicalAcc(ctx, msg.Sender); c != msg.Sender {
		m := *msg
		m.Sender = c
		msg = &m
	}
	if !s.keeper.ProtocolFeatureEnabled(ctx, types.FeatureSVMPQCWindow) {
		return nil, types.ErrInvalidSVMWindow.Wrap("the SVM authorisation window is not enabled on this chain yet")
	}
	addr, err := sdk.AccAddressFromBech32(msg.Sender)
	if err != nil {
		return nil, types.ErrInvalidSVMWindow.Wrapf("invalid sender: %s", err)
	}
	if err := types.RequireVerifiedOuterSigner(ctx, msg.Sender); err != nil {
		return nil, err
	}
	if err := s.keeper.requireSVMWindowSigner(ctx, msg.Sender, msg); err != nil {
		return nil, err
	}
	s.keeper.DeleteSVMWindow(ctx, addr)
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		types.EventTypeSVMWindowClosed,
		sdk.NewAttribute(types.AttributeKeyAddress, msg.Sender),
	))
	return &types.MsgCloseSVMWindowResponse{}, nil
}

// endSVMWindowOnKeyChange deletes the account's SVM window when its
// post-quantum key is rotated or migrated, from FeatureSVMPQCWindow: the
// retired key authorised it. Below the switch it reads and writes nothing.
func (s *msgServer) endSVMWindowOnKeyChange(ctx sdk.Context, sender string) {
	if !s.keeper.ProtocolFeatureEnabled(ctx, types.FeatureSVMPQCWindow) {
		return
	}
	addr, err := sdk.AccAddressFromBech32(sender)
	if err != nil {
		return
	}
	if !s.keeper.DeleteSVMWindow(ctx, addr) {
		return
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		types.EventTypeSVMWindowClosed,
		sdk.NewAttribute(types.AttributeKeyAddress, sender),
		sdk.NewAttribute("reason", "key_change"),
	))
}

// SVMWindowKeyNonce is how many windows the proofs of pubkey have opened
// (types.SVMWindowKeyNonceKey): the nonce the key's next proof signs.
func (k Keeper) SVMWindowKeyNonce(ctx sdk.Context, pubkey [32]byte) uint64 {
	bz := ctx.KVStore(k.storeKey).Get(types.SVMWindowKeyNonceKey(pubkey))
	if len(bz) != 8 {
		return 0
	}
	return binary.BigEndian.Uint64(bz)
}

func (k Keeper) setSVMWindowKeyNonce(ctx sdk.Context, pubkey [32]byte, n uint64) {
	bz := make([]byte, 8)
	binary.BigEndian.PutUint64(bz, n)
	ctx.KVStore(k.storeKey).Set(types.SVMWindowKeyNonceKey(pubkey), bz)
}

// getAllSVMWindowKeyNonces exports the keys' window-proof counts, in store
// (key) order.
func (k Keeper) getAllSVMWindowKeyNonces(ctx sdk.Context) []types.GenesisSVMWindowKeyNonce {
	iter := storetypes.KVStorePrefixIterator(ctx.KVStore(k.storeKey), types.SVMWindowKeyNoncePrefix)
	defer iter.Close()
	var out []types.GenesisSVMWindowKeyNonce
	for ; iter.Valid(); iter.Next() {
		key := iter.Key()[len(types.SVMWindowKeyNoncePrefix):]
		if len(key) != 32 || len(iter.Value()) != 8 {
			continue
		}
		var pk [32]byte
		copy(pk[:], key)
		out = append(out, types.GenesisSVMWindowKeyNonce{
			Pubkey: svmtypes.Base58Encode(pk), Nonce: binary.BigEndian.Uint64(iter.Value())})
	}
	return out
}
