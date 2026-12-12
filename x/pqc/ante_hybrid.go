package pqc

import (
	"fmt"

	errorsmod "cosmossdk.io/errors"
	storetypes "cosmossdk.io/store/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	"github.com/cosmos/gogoproto/proto"
	gogoany "github.com/cosmos/gogoproto/types/any"

	"github.com/qorechain/qorechain-core/x/pqc/ffi"
	"github.com/qorechain/qorechain-core/x/pqc/keeper"
	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// PQCHybridVerifyDecorator extracts PQCHybridSignature TX extensions and verifies
// them via the FFI library. It implements verification logic:
//
//  1. Account has PQC key + extension present -> verify PQC sig, increment hybrid counter
//  2. No PQC key + extension with PQCPublicKey -> skip PQC verify, require MsgRegisterPQCKey
//  3. No PQC key + no extension -> if HybridRequired: reject; if HybridOptional: allow classical
//
// This decorator runs after the existing PQCVerifyDecorator and before AI anomaly checks.
type PQCHybridVerifyDecorator struct {
	pqcKeeper keeper.Keeper
	ffiClient ffi.PQCClient
}

// NewPQCHybridVerifyDecorator creates a new hybrid PQC verification ante handler decorator.
func NewPQCHybridVerifyDecorator(k keeper.Keeper, client ffi.PQCClient) PQCHybridVerifyDecorator {
	return PQCHybridVerifyDecorator{
		pqcKeeper: k,
		ffiClient: client,
	}
}

func (d PQCHybridVerifyDecorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	// Genesis (height 0) is exempt: gentxs are delivered during InitChain before
	// any account can register a PQC key; HybridRequired would otherwise reject
	// every gentx and panic InitChain.
	if ctx.BlockHeight() == 0 {
		return next(ctx, tx, simulate)
	}

	// The transaction's own top-level messages, for the handlers that require
	// their message to be the account's own (types.RequireOwnMessage). The
	// same values the router hands to the handlers; recording writes no state
	// and costs no gas.
	ctx = types.WithTopLevelMessages(ctx, tx.GetMsgs())

	// The transaction's EVM gas budget across every EVM run its messages
	// make (FeatureEVMTxTotalGasCap), the same cap as one EVM transaction.
	ctx = WithTxEVMGasBudget(ctx, d.pqcKeeper)

	// Node-local mempool filters (v3.2.3 stopgaps). CheckTx and ReCheckTx
	// only, so block validity is unchanged; the same rules reach block
	// execution through their protocol features.
	if ctx.IsCheckTx() {
		if err := mempoolKeyFilter(tx); err != nil {
			return ctx, err
		}
		if err := d.mempoolStateKeyFilter(ctx, tx); err != nil {
			return ctx, err
		}
	}

	// Stateless message rules that reach block execution only from their
	// protocol switch. They run here, before the fee is charged, which is
	// where ValidateBasic runs; ValidateBasic itself has no height, so it
	// cannot carry them without changing which historical transactions were
	// valid.
	enabled := func(f string) bool { return d.pqcKeeper.ProtocolFeatureEnabled(ctx, f) }
	for _, m := range tx.GetMsgs() {
		if err := types.FeatureGatedValidateBasic(m, enabled); err != nil {
			return ctx, err
		}
	}

	// The KEM key messages (v3.2.5) are authenticated by the account's
	// verified hybrid signature, whatever the hybrid mode would otherwise
	// let a classical-only transaction do.
	kemGate := txHasKEMKeyMsg(tx) && enabled(types.FeaturePQCKEMRegistry)

	hybridMode := d.pqcKeeper.GetHybridSignatureMode(ctx)

	// If hybrid mode is disabled, skip hybrid verification entirely.
	if hybridMode == types.HybridDisabled {
		if kemGate {
			return ctx, types.ErrPQCMaintenanceNeedsHybrid.Wrap(
				"KEM key messages need the account's hybrid signature, which this chain does not verify (hybrid mode: disabled)")
		}
		return next(ctx, tx, simulate)
	}

	// Extract hybrid signature extension from the TX (if present). From the
	// single-extension switch, and in the mempool before it, a second
	// hybrid option is refused instead of ignored.
	singleExt := ctx.IsCheckTx() || d.pqcKeeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCHybridSingleExtension)
	hybridSig, hasExtension, extErr := d.extractHybridSignature(tx, singleExt)
	if extErr != nil {
		return ctx, types.ErrMalformedExtension.Wrap(extErr.Error())
	}

	// Validate the hybrid signature format if present.
	if hasExtension {
		if err := hybridSig.Validate(); err != nil {
			return ctx, types.ErrInvalidHybridSig.Wrap(err.Error())
		}
		// From the switch the embedded key is held to the degenerate key
		// rule too; below it only its length was checked.
		if enabled(types.FeaturePQCHybridEmbeddedKeyDegenerate) {
			if err := hybridSig.ValidateEmbeddedKey(); err != nil {
				return ctx, err
			}
		}
	}

	// The post-quantum multisig (v3.2.7). The extension is bounded here,
	// before any state is read; below the switch it is never looked at (and
	// the app's ante refuses it as an unsupported extension option).
	multisigOn := enabled(types.FeaturePQCMultisig)
	var msExt multisigExt
	if multisigOn {
		var err error
		if msExt, err = extractMultisigSignature(tx); err != nil {
			return ctx, err
		}
	}
	// msJudged counts the multisig signers judged; one transaction may have
	// one, since it carries one extension.
	var msJudged []string
	judgeMultisig := func(ms multisigSigner) error {
		a := ms.addr.String()
		for _, prev := range msJudged {
			if prev == a {
				return nil
			}
		}
		if len(msJudged) > 0 {
			return types.ErrMalformedMultisigSig.Wrap("a transaction has at most one signer that holds a post-quantum multisig member set")
		}
		msJudged = append(msJudged, a)
		return d.verifyMultisig(ctx, ms, msExt, simulate)
	}
	// multisigDone refuses an extension that no signer's set used: nothing
	// verified it, so it cannot be what authorises the transaction.
	multisigDone := func() error {
		if msExt.present && len(msJudged) == 0 {
			return types.ErrMalformedMultisigSig.Wrap("the transaction carries a PQC multisig extension but no signer holds a member set")
		}
		return nil
	}
	// regOnly is the bootstrap exemption: from the switch it also admits the
	// first registration of a member set.
	regOnly := func() bool {
		return txIsRegistrationOnly(tx) || (multisigOn && txIsMultisigRegistrationOnly(tx))
	}

	// One pass over the signers from the switch (PQC-01, see signerPasses),
	// and in the mempool before it. Simulation keeps the delivered shape below
	// the switch, so its estimate stays what the block charges.
	once := d.pqcKeeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCVerifyOncePerSigner)
	onePass := once || (ctx.IsCheckTx() && !simulate)
	// What a verification costs: from verify-once PQCHybridVerifyGas, from
	// the calibration switch (v3.2.7) PQCVerifyGasCalibrated, charged then
	// whether or not verify-once is on. Below both nothing is charged here.
	calibrated := d.pqcKeeper.VerifyGasCalibrated(ctx)
	chargeVerify := once || calibrated
	verifyGas := types.PQCVerifyGas(calibrated)
	// From the degenerate key switch a stored key anyone can forge for
	// verifies nothing (refuseDegenerate), and its record may be replaced
	// classically, as a record holding no usable key may.
	degenerateRefused := enabled(types.FeaturePQCDegenerateKeyRefused)
	refuseDegenerate := func(acct types.PQCAccountInfo, addr string) error {
		if degenerateRefused && types.IsDegenerateRecord(acct) {
			return types.ErrWeakPQCKey.Wrapf(
				"the post-quantum key registered for %s has an all-zero t1 part, so anyone can forge its signatures "+
					"and it authorises nothing; register a new key with MsgRegisterPQCKeyV2, signed without the hybrid extension", addr)
		}
		return nil
	}

	// In simulate mode, validate extension format (already done above) and
	// algorithm status, but skip expensive FFI cryptographic verification (HI-07).
	// The gas follows delivery: the algorithm read, which delivery does not do
	// here, is off the meter, and the verification counter delivery writes is
	// charged on a discarded branch, as is, from the switch, the verification
	// itself.
	if simulate {
		// From the multisig switch the signers are read whether or not the
		// hybrid extension is present, as delivery reads them, so a multisig
		// signer is found and charged here too.
		if hasExtension || multisigOn {
			sigTx, ok := tx.(sdk.FeeTx)
			if !ok {
				return next(ctx, tx, simulate)
			}
			signers, rounds, err := signerPasses(tx, len(sigTx.GetMsgs()), onePass)
			if err != nil && onePass {
				return ctx, errorsmod.Wrapf(sdkerrors.ErrUnauthorized, "PQC: cannot read the transaction's signers: %v", err)
			}
			for range rounds {
				for _, signer := range signers {
					addr := sdk.AccAddress(signer).String()
					acct, found := d.pqcKeeper.GetPQCAccount(ctx, addr)
					if !found && multisigOn {
						if ms, isMS := d.lookupMultisig(ctx, signer); isMS {
							if err := judgeMultisig(ms); err != nil {
								return ctx, err
							}
							ctx = types.WithVerifiedOuterSigner(ctx, sdk.AccAddress(signer))
							continue
						}
					}
					if !found || !hasExtension {
						// No PQC account yet, OK for simulation. (Without
						// the hybrid extension this loop runs only from the
						// multisig switch, for the multisig signers above.)
						continue
					}
					algoStatus, err := checkAlgorithmStatus(ctx.WithGasMeter(storetypes.NewInfiniteGasMeter()), d.pqcKeeper, acct.AlgorithmID)
					if err != nil {
						return ctx, err
					}
					if algoStatus == types.StatusDisabled {
						return ctx, types.ErrAlgorithmDisabled.Wrapf(
							"algorithm %s is disabled", acct.AlgorithmID,
						)
					}
					if err := refuseDegenerate(acct, addr); err != nil {
						return ctx, err
					}
					if chargeVerify {
						ctx.GasMeter().ConsumeGas(verifyGas, "pqc hybrid signature verification")
					}
					chargeAsDelivered(ctx, d.pqcKeeper.IncrementHybridVerifications)
					// Delivery verifies this signer here; simulation records
					// it as delivery would with a valid signature.
					ctx = types.WithVerifiedOuterSigner(ctx, sdk.AccAddress(signer))
				}
			}
		}
		if multisigOn {
			if err := multisigDone(); err != nil {
				return ctx, err
			}
		}
		return next(ctx, tx, simulate)
	}

	// Extract signers from the transaction.
	sigTx, ok := tx.(sdk.FeeTx)
	if !ok {
		return next(ctx, tx, simulate)
	}

	signers, rounds, err := signerPasses(tx, len(sigTx.GetMsgs()), onePass)
	if err != nil && onePass {
		return ctx, errorsmod.Wrapf(sdkerrors.ErrUnauthorized, "PQC: cannot read the transaction's signers: %v", err)
	}
	// Below the switch block execution ignored the error and judged what
	// getSigners returned.

	// The sign bytes are the same for every signer and pass, and so is the
	// verdict of the library for one key: both are computed once per
	// transaction. Neither is metered, so this changes no gas, state, event
	// or error, only the work: before it a transaction of M messages decoded
	// and re-encoded its own body M times and verified M times (PQC-01).
	var signBytes []byte
	verifiedKeys := make(map[string]struct{})

	for range rounds {
		for _, signer := range signers {
			addr := sdk.AccAddress(signer).String()
			acct, hasPQC := d.pqcKeeper.GetPQCAccount(ctx, addr)

			// Only the verified path (1) may carry a KEM key message.
			if kemGate && !hasPQC {
				return ctx, types.ErrKEMNeedsSignatureKey.Wrapf(
					"%s has no registered post-quantum signature key; register one first, then publish the KEM key with the hybrid signature", addr)
			}
			if kemGate && !hasExtension {
				return ctx, types.ErrPQCMaintenanceNeedsHybrid.Wrapf(
					"account %s has a registered PQC key; KEM key messages need its hybrid signature", addr)
			}

			// A signer holding a member set is judged on it alone: no
			// classical-only exemption of any kind applies to it, a
			// replacement of the set included.
			if !hasPQC && multisigOn {
				if ms, isMS := d.lookupMultisig(ctx, signer); isMS {
					if err := judgeMultisig(ms); err != nil {
						return ctx, err
					}
					ctx = types.WithVerifiedOuterSigner(ctx, sdk.AccAddress(signer))
					continue
				}
			}

			switch {
			case hasPQC && hasExtension:
				// Path 1: Account has PQC key and extension is present.
				// Check algorithm ID mismatch before verification.
				if hybridSig.AlgorithmID != acct.AlgorithmID {
					return ctx, types.ErrInvalidHybridSig.Wrap("extension algorithm ID does not match registered key")
				}
				if err := refuseDegenerate(acct, addr); err != nil {
					return ctx, err
				}

				// Verify the PQC signature against the registered public key.
				if signBytes == nil {
					sb, sbErr := getSignBytes(ctx, d.pqcKeeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCSignBytesV2))
					if sbErr != nil {
						return ctx, types.ErrHybridSigInvalid.Wrapf("cannot extract sign bytes: %v", sbErr)
					}
					signBytes = sb
				}
				// From the switch each verification is paid for before it
				// runs, whether or not the verdict is already known.
				if chargeVerify {
					ctx.GasMeter().ConsumeGas(verifyGas, "pqc hybrid signature verification")
				}
				keyID := string(acct.PublicKey)
				if _, done := verifiedKeys[keyID]; !done {
					valid, err := d.ffiClient.Verify(acct.AlgorithmID, acct.PublicKey, signBytes, hybridSig.PQCSignature)
					if err != nil {
						return ctx, types.ErrHybridSigInvalid.Wrapf("PQC verification error for %s: %v", addr, err)
					}
					if !valid {
						return ctx, types.ErrHybridSigInvalid.Wrapf("PQC signature verification failed for %s", addr)
					}
					verifiedKeys[keyID] = struct{}{}
				}

				d.pqcKeeper.IncrementHybridVerifications(ctx)
				// The messages this signer names execute knowing its
				// post-quantum signature was verified (verified_signers.go).
				ctx = types.WithVerifiedOuterSigner(ctx, sdk.AccAddress(signer))

				ctx.EventManager().EmitEvent(sdk.NewEvent(
					"pqc_hybrid_verify",
					sdk.NewAttribute("address", addr),
					sdk.NewAttribute("algorithm_id", hybridSig.AlgorithmID.String()),
					sdk.NewAttribute("status", "verified"),
				))

			case !hasPQC && hasExtension && hybridMode == types.HybridRequired &&
				(ctx.IsCheckTx() || d.pqcKeeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCKeylessExtensionClosed)) &&
				!regOnly():
				// A keyless account attached a hybrid extension that nothing
				// can verify: there is no registered key to check it against.
				// Before this switch that path only logged, so under
				// HybridRequired any keyless account could transact on its
				// classical key alone by attaching an arbitrary extension, the
				// exact case the requirement exists to refuse. From the switch,
				// and in the mempool before it, it is treated like a keyless
				// account with no extension: only a registration may pass.
				return ctx, types.ErrHybridSigRequired.Wrapf(
					"account %s has no registered PQC key, so its hybrid extension cannot be verified; register the key first (hybrid mode: required)", addr,
				)

			case !hasPQC && hasExtension && hybridSig.HasPublicKey():
				// Path 2: No PQC key but extension includes a public key.
				// Previously this auto-registered the PQC key in the ante handler,
				// which mutated state before fee deduction — allowing key squatting
				// on arbitrary addresses without paying fees (HI-08).
				// Now we skip PQC verification and require explicit registration
				// via MsgRegisterPQCKey.
				ctx.Logger().Info(
					"PQC extension present but no PQC account registered; skipping PQC verify. Use MsgRegisterPQCKey to register.",
					"sender", addr,
				)

			case hasPQC && !hasExtension:
				// Account has a PQC key but sent no extension. Under HybridRequired
				// this is a downgrade attempt and must be rejected, unless the tx is
				// key maintenance (register/migrate), which is allowed classically so
				// keys can be rotated.
				//
				// NOT the full bootstrap set. txIsRegistrationOnly also admits
				// MsgUnjail, which exists so a validator whose operator account has
				// NO key is not jail-locked forever. An account that HAS a key needs
				// no such escape hatch, and admitting its unjail without the
				// post-quantum signature let a registered validator commit a
				// classical-only unjail on mainnet at height 1968026. The exemption
				// for keyless accounts stays in the branch below, where it belongs.
				if hybridMode == types.HybridRequired && !txIsKeyMaintenanceOnly(tx) {
					return ctx, types.ErrHybridSigRequired.Wrapf(
						"account %s has a registered PQC key and must include the hybrid signature extension (hybrid mode: required)", addr,
					)
				}
				// The exemption above admitted any register or migrate from a
				// keyed account on the strength of its classical key alone.
				// Every one of them then failed in the handler after the fee was
				// taken, so a holder of the classical key alone could burn the
				// account's balance as fees. From the switch,
				// and in the mempool before it, the only classical-only key
				// maintenance a keyed account may send is the repair of a record
				// that holds no usable key.
				if hybridMode == types.HybridRequired &&
					(ctx.IsCheckTx() || d.pqcKeeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCKeyedAccountMaintenanceHybrid)) &&
					!(txIsRepairRegistrationOnly(tx) && types.IsReplaceableRecord(acct, degenerateRefused) &&
						d.pqcKeeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCRegistrationIntegrity)) {
					return ctx, types.ErrPQCMaintenanceNeedsHybrid.Wrapf(
						"account %s has a registered PQC key; register and migrate need its hybrid signature", addr,
					)
				}
				continue

			case !hasPQC && !hasExtension:
				// Path 3: No PQC key and no extension. Under HybridRequired the tx is
				// rejected so every account must be PQC-enabled — EXCEPT a bootstrap
				// registration tx (MsgRegisterPQCKey/V2), which must be allowed
				// classically so a new account can register its first PQC key.
				if hybridMode == types.HybridRequired && !regOnly() {
					return ctx, types.ErrHybridSigRequired.Wrapf(
						"account %s must include a PQC hybrid signature extension (hybrid mode: required)", addr,
					)
				}

				// HybridOptional — allow classical-only transactions.
				ctx.EventManager().EmitEvent(sdk.NewEvent(
					"pqc_hybrid_classical_only",
					sdk.NewAttribute("address", addr),
					sdk.NewAttribute("hybrid_mode", hybridMode.String()),
				))
			}
		}
	}

	if multisigOn {
		if err := multisigDone(); err != nil {
			return ctx, err
		}
	}
	return next(ctx, tx, simulate)
}

// txIsRegistrationOnly reports whether every message in the tx is bootstrap-exempt
// from the HybridRequired PQC-signature requirement. It is consulted for accounts
// with NO registered key; an account that holds one gets the narrower
// txIsKeyMaintenanceOnly instead. (An earlier version of this comment claimed the
// exemption was only ever consulted for keyless accounts. That was true of one of
// its two call sites and false of the other, which is how the unjail bypass
// survived review.) Exempt messages:
//   - PQC key register/migrate — the chicken-and-egg case: a brand-new account
//     must be able to register its first PQC key, and rotate keys.
//   - MsgUnjail — a validator whose operator account has no PQC key would
//     otherwise be permanently jail-locked (it cannot send ANY tx, including the
//     unjail needed to recover). Unjail is self-authorized (only the validator can
//     unjail itself) and the consensus key is separate, so allowing a keyless
//     validator to unjail classically is a safe escape hatch (v3.1.86). It should
//     then also register a PQC key; provisioning now does that up-front.
//
// txIsKeyMaintenanceOnly is the narrower exemption for accounts that already hold
// a key: only messages that manage the key itself may be sent without the
// post-quantum signature. MsgUnjail is deliberately absent; see the call site.
func txIsKeyMaintenanceOnly(tx sdk.Tx) bool {
	msgs := tx.GetMsgs()
	if len(msgs) == 0 {
		return false
	}
	for _, m := range msgs {
		switch m.(type) {
		case *types.MsgRegisterPQCKey, *types.MsgRegisterPQCKeyV2, *types.MsgMigratePQCKey:
		default:
			return false
		}
	}
	return true
}

// txHasKEMKeyMsg reports whether the tx carries a KEM key message.
func txHasKEMKeyMsg(tx sdk.Tx) bool {
	for _, m := range tx.GetMsgs() {
		if types.IsKEMKeyMsg(m) {
			return true
		}
	}
	return false
}

// txIsRepairRegistrationOnly reports whether every message is a
// MsgRegisterPQCKeyV2, the one message that may replace a record holding no
// usable key (FeaturePQCRegistrationIntegrity).
func txIsRepairRegistrationOnly(tx sdk.Tx) bool {
	msgs := tx.GetMsgs()
	if len(msgs) == 0 {
		return false
	}
	for _, m := range msgs {
		if _, ok := m.(*types.MsgRegisterPQCKeyV2); !ok {
			return false
		}
	}
	return true
}

// mempoolKeyFilter refuses PQC key messages that can only fail or that would
// lock the account, before they enter this node's mempool. Node-local.
func mempoolKeyFilter(tx sdk.Tx) error {
	for _, m := range tx.GetMsgs() {
		if err := types.MempoolKeyCheck(m); err != nil {
			return err
		}
	}
	return nil
}

func txIsRegistrationOnly(tx sdk.Tx) bool {
	msgs := tx.GetMsgs()
	if len(msgs) == 0 {
		return false
	}
	for _, m := range msgs {
		switch m.(type) {
		case *types.MsgRegisterPQCKey, *types.MsgRegisterPQCKeyV2, *types.MsgMigratePQCKey,
			*slashingtypes.MsgUnjail:
		default:
			return false
		}
	}
	return true
}

// extractHybridSignature attempts to extract a PQCHybridSignature from the TX's
// extension options. Returns the signature, whether it was found, and any error.
// If the extension type URL matches but the payload is malformed, an error is
// returned so the caller can reject the transaction (ME-06).
//
// With single set, a transaction carrying more than one hybrid option is
// refused. Without it the first option is used and any later one is never
// read, which is what block execution did before FeaturePQCHybridSingleExtension.
func (d PQCHybridVerifyDecorator) extractHybridSignature(tx sdk.Tx, single bool) (types.PQCHybridSignature, bool, error) {
	extTx, ok := tx.(ante.HasExtensionOptionsTx)
	if !ok {
		return types.PQCHybridSignature{}, false, nil
	}

	opts := extTx.GetExtensionOptions()
	if single {
		n := 0
		for _, opt := range opts {
			if opt.GetTypeUrl() == types.HybridSigTypeURL {
				n++
			}
		}
		if n > 1 {
			return types.PQCHybridSignature{}, false, fmt.Errorf("%d PQC hybrid signature extensions; a transaction carries at most one", n)
		}
	}

	// Check both extension options and non-critical extension options.
	for _, opt := range opts {
		if opt.GetTypeUrl() == types.HybridSigTypeURL {
			var sig types.PQCHybridSignature
			if err := sig.Unmarshal(opt.GetValue()); err != nil {
				return types.PQCHybridSignature{}, false, fmt.Errorf("malformed PQC extension: %w", err)
			}
			return sig, true, nil
		}
	}

	// SECURITY: PQC signatures MUST only be in critical extensions.
	// Non-critical extensions are unsigned and can be modified by relayers.

	return types.PQCHybridSignature{}, false, nil
}

// getSignBytes derives the canonical message that the PQC key signs/verifies.
//
// WALLET <-> CHAIN CONTRACT (the "embedded signature" pattern):
//
// The PQCHybridSignature is carried inside TxBody.extension_options as an Any
// whose type_url == types.HybridSigTypeURL. That Any contains the PQC signature
// itself. If we signed the raw GetBodyBytes(), the signature would have to cover
// the very bytes that hold the signature — a self-referential, unsatisfiable
// requirement that no wallet could ever produce. (See HI/PQC sign-bytes fix.)
//
// To break the self-reference, both sides compute B0 = the canonical protobuf
// serialization of the TxBody with the PQC extension_options entry REMOVED.
// Every other field (messages, memo, timeout_height/timestamp, unordered,
// non_critical_extension_options, and any NON-PQC extension_options) is
// preserved in its original order. authInfo bytes are used verbatim.
//
//	signBytes = BE32(len(B0)) || B0 || BE32(len(authInfoBytes)) || authInfoBytes
//
// The wallet MUST:
//  1. Build the TxBody WITHOUT the PQC extension and marshal it -> B0.
//  2. Compute signBytes as above and ML-DSA-87-sign it.
//  3. ADD the PQCHybridSignature (with the real signature) to
//     extension_options, then broadcast.
//
// The chain re-derives B0 by stripping the PQC ext from the received body, so
// adding/removing that extension does not change signBytes. This is the exact
// spec the public SDK implements independently.
func getSignBytes(ctx sdk.Context, v2 bool) ([]byte, error) {
	// In Cosmos SDK v0.53 the decoded tx no longer exposes GetBodyBytes(); the
	// raw transaction bytes are available on the context. Decode them as a TxRaw
	// to obtain the canonical body_bytes and auth_info_bytes — exactly the fields
	// the client signs over.
	txBytes := ctx.TxBytes()
	if len(txBytes) == 0 {
		return nil, fmt.Errorf("no tx bytes on context")
	}
	var raw txtypes.TxRaw
	if err := raw.Unmarshal(txBytes); err != nil {
		return nil, fmt.Errorf("decode TxRaw: %w", err)
	}
	b0, err := bodyBytesWithoutPQCExt(raw.BodyBytes)
	if err != nil {
		return nil, err
	}
	auth := raw.AuthInfoBytes
	// Which form is verified is a fact of chain state, switched at one height
	// on every node by the release upgrade: below it, what every wallet signed
	// historically; from it, the domain-tagged, chain-bound form.
	if !v2 {
		return types.HybridSignBytesLegacy(b0, auth), nil
	}
	return types.HybridSignBytes(ctx.ChainID(), b0, auth), nil
}

// bodyBytesWithoutPQCExt returns B0: the deterministic protobuf serialization of
// the given TxBody bytes with the PQCHybridSignature extension_options entry
// (type_url == types.HybridSigTypeURL) removed. All other fields and the order
// of the remaining extension options are preserved.
//
// gogoproto.Marshal is deterministic for these canonical messages (fields are
// emitted in ascending tag order and there are no maps), so re-marshalling the
// decoded body yields stable, reproducible bytes that the wallet can match.
func bodyBytesWithoutPQCExt(bodyBytes []byte) ([]byte, error) {
	var body txtypes.TxBody
	if err := proto.Unmarshal(bodyBytes, &body); err != nil {
		return nil, fmt.Errorf("cannot decode tx body: %w", err)
	}

	// Drop only the PQC extension; keep every other extension in order.
	if len(body.ExtensionOptions) > 0 {
		filtered := make([]*gogoany.Any, 0, len(body.ExtensionOptions))
		for _, opt := range body.ExtensionOptions {
			if opt != nil && opt.GetTypeUrl() == types.HybridSigTypeURL {
				continue
			}
			filtered = append(filtered, opt)
		}
		// Normalize empty slice to nil so the re-marshalled bytes are identical
		// to a body that never carried the PQC extension at all.
		if len(filtered) == 0 {
			body.ExtensionOptions = nil
		} else {
			body.ExtensionOptions = filtered
		}
	}

	b0, err := proto.Marshal(&body)
	if err != nil {
		return nil, fmt.Errorf("cannot re-encode tx body without PQC extension: %w", err)
	}
	return b0, nil
}

// WithTxEVMGasBudget gives a Cosmos transaction its EVM gas budget across
// every EVM run its messages make, from FeatureEVMTxTotalGasCap: the
// transaction gas cap (EVMLimits). Read off the gas meter, so the
// transaction's gas does not depend on it.
func WithTxEVMGasBudget(ctx sdk.Context, k keeper.Keeper) sdk.Context {
	if !k.ProtocolFeatureEnabled(ctx, types.FeatureEVMTxTotalGasCap) {
		return ctx
	}
	return withTxEVMGasBudget(ctx, k.GetEVMLimits(ctx).TxMaxGasOrDefault())
}
