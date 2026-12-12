package pqc

import (
	"fmt"

	errorsmod "cosmossdk.io/errors"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"

	"github.com/qorechain/qorechain-core/x/pqc/ffi"
	"github.com/qorechain/qorechain-core/x/pqc/keeper"
	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// PQCVerifyDecorator sits in the AnteHandler chain before standard signature verification.
// It checks for PQC signatures on transactions and verifies them via the Rust FFI library.
// v0.6.0: Supports multi-algorithm dispatch based on the account's registered AlgorithmID.
type PQCVerifyDecorator struct {
	pqcKeeper keeper.Keeper
	ffiClient ffi.PQCClient
}

// NewPQCVerifyDecorator creates a new PQC verification ante handler decorator.
func NewPQCVerifyDecorator(k keeper.Keeper, client ffi.PQCClient) PQCVerifyDecorator {
	return PQCVerifyDecorator{
		pqcKeeper: k,
		ffiClient: client,
	}
}

// NOTE: PQCVerifyDecorator checks algorithm status (Active/Migrating/Deprecated/Disabled)
// and increments usage counters. Actual cryptographic signature verification is performed
// by PQCHybridVerifyDecorator which MUST follow this decorator in the ante handler chain.
// See app/ante.go for the chain ordering.
func (d PQCVerifyDecorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	// Genesis (height 0) is exempt: gentxs (e.g. MsgCreateValidator) are delivered
	// during InitChain before any account can register a PQC key. Without this the
	// no-classical-fallback policy would reject every gentx and panic InitChain.
	if ctx.BlockHeight() == 0 {
		return next(ctx, tx, simulate)
	}

	params := d.pqcKeeper.GetParams(ctx)
	hybridMode := params.HybridSignatureMode

	// Extract signers from the transaction
	sigTx, ok := tx.(sdk.FeeTx)
	if !ok {
		if simulate {
			return next(ctx, tx, simulate)
		}
		return ctx, fmt.Errorf("PQC verification requires a fee transaction type")
	}

	once := d.pqcKeeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCVerifyOncePerSigner)
	multisigOn := d.pqcKeeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCMultisig)
	signers, rounds, err := signerPasses(tx, len(sigTx.GetMsgs()), once || (ctx.IsCheckTx() && !simulate))
	if err != nil {
		if once || (ctx.IsCheckTx() && !simulate) {
			return ctx, errorsmod.Wrapf(sdkerrors.ErrUnauthorized, "PQC: cannot read the transaction's signers: %v", err)
		}
		// Below the switch an error skipped the signers of every message.
		rounds = 0
	}
	for range rounds {
		for _, signer := range signers {
			addr := sdk.AccAddress(signer).String()

			// In simulate mode, still validate PQC account existence and algorithm
			// status, but skip the expensive cryptographic FFI verification.
			// This prevents simulate from being used to bypass PQC auth entirely
			// while keeping fee estimation fast (HI-07).
			//
			// The usage counters delivery writes are charged too, on a discarded
			// branch, so the estimate is what the block charges (see
			// chargeAsDelivered). Simulation never runs in a block.
			if simulate {
				acct, found := d.pqcKeeper.GetPQCAccount(ctx, addr)
				if !found && multisigOn {
					if handled, err := d.multisigSigner(ctx, signer, hybridMode, true); handled || err != nil {
						if err != nil {
							return ctx, err
						}
						continue
					}
				}
				if !found {
					// OK for simulation — account may not have PQC key yet
					if params.AllowClassicalFallback || txIsRegistrationOnly(tx) || (multisigOn && txIsMultisigRegistrationOnly(tx)) {
						chargeAsDelivered(ctx, d.pqcKeeper.IncrementClassicalFallbacks)
					}
					continue
				}
				algoStatus, err := checkAlgorithmStatus(ctx, d.pqcKeeper, acct.AlgorithmID)
				if err != nil {
					return ctx, err
				}
				if algoStatus == types.StatusDisabled {
					return ctx, types.ErrAlgorithmDisabled.Wrapf(
						"algorithm %s is disabled", acct.AlgorithmID,
					)
				}
				if acct.KeyType == types.KeyTypeHybrid || acct.KeyType == types.KeyTypePQCOnly {
					chargeAsDelivered(ctx, d.pqcKeeper.IncrementPQCVerifications)
				}
				continue
			}

			// Check if this account has a registered PQC key
			acct, hasPQC := d.pqcKeeper.GetPQCAccount(ctx, addr)
			// A signer holding a post-quantum multisig member set (v3.2.7) is
			// PQC-protected: the hybrid decorator verifies its k-of-n
			// signatures. It is not a classical fallback.
			if !hasPQC && multisigOn {
				if handled, err := d.multisigSigner(ctx, signer, hybridMode, false); handled || err != nil {
					if err != nil {
						return ctx, err
					}
					continue
				}
			}
			if !hasPQC {
				// No PQC key registered - allow if classical fallback is enabled OR
				// the tx is a PQC key registration/migration (bootstrap: a new
				// account must be able to register its first PQC key even with
				// classical fallback disabled).
				if params.AllowClassicalFallback || txIsRegistrationOnly(tx) || (multisigOn && txIsMultisigRegistrationOnly(tx)) {
					d.pqcKeeper.IncrementClassicalFallbacks(ctx)
					continue
				}
				return ctx, types.ErrClassicalFallback.Wrap("account has no PQC key and classical fallback is disabled")
			}

			// Account has PQC key - verify based on key type
			switch acct.KeyType {
			case types.KeyTypeClassicalOnly:
				// Classical only - skip PQC verification, let standard handler manage
				continue

			case types.KeyTypeHybrid, types.KeyTypePQCOnly:
				// Verify the algorithm is still active or migrating
				algoStatus, err := checkAlgorithmStatus(ctx, d.pqcKeeper, acct.AlgorithmID)
				if err != nil {
					return ctx, err
				}

				switch algoStatus {
				case types.StatusActive, types.StatusMigrating:
					// Algorithm is operational — actual PQC signature verification
					// happens in PQCHybridVerifyDecorator. This decorator validates
					// algorithm status is acceptable for transaction processing.
					d.pqcKeeper.IncrementPQCVerifications(ctx)

					ctx.EventManager().EmitEvent(sdk.NewEvent(
						"pqc_verify",
						sdk.NewAttribute("address", addr),
						sdk.NewAttribute("key_type", acct.KeyType),
						sdk.NewAttribute("algorithm_id", acct.AlgorithmID.String()),
						sdk.NewAttribute("hybrid_mode", hybridMode.String()),
						sdk.NewAttribute("status", "algorithm_active"),
					))

				case types.StatusDeprecated:
					// Deprecated but still verifiable - warn via event
					d.pqcKeeper.IncrementPQCVerifications(ctx)

					ctx.EventManager().EmitEvent(sdk.NewEvent(
						"pqc_verify",
						sdk.NewAttribute("address", addr),
						sdk.NewAttribute("key_type", acct.KeyType),
						sdk.NewAttribute("algorithm_id", acct.AlgorithmID.String()),
						sdk.NewAttribute("hybrid_mode", hybridMode.String()),
						sdk.NewAttribute("status", "deprecated_warning"),
					))

				case types.StatusDisabled:
					// Algorithm has been disabled - reject unless classical fallback
					if acct.KeyType == types.KeyTypeHybrid && params.AllowClassicalFallback {
						d.pqcKeeper.IncrementClassicalFallbacks(ctx)

						ctx.EventManager().EmitEvent(sdk.NewEvent(
							"pqc_verify",
							sdk.NewAttribute("address", addr),
							sdk.NewAttribute("key_type", acct.KeyType),
							sdk.NewAttribute("algorithm_id", acct.AlgorithmID.String()),
							sdk.NewAttribute("hybrid_mode", hybridMode.String()),
							sdk.NewAttribute("status", "algorithm_disabled_fallback"),
						))
						continue
					}
					return ctx, types.ErrAlgorithmDisabled.Wrapf(
						"algorithm %s is disabled and no classical fallback available",
						acct.AlgorithmID,
					)
				}
			}
		}
	}

	return next(ctx, tx, simulate)
}

// multisigSigner judges, for PQCVerifyDecorator, a signer without a
// single-signer key that may hold a post-quantum multisig member set
// (FeaturePQCMultisig). It reports whether the signer holds one. The set's
// algorithm must still be operational; the signatures themselves are
// verified by PQCHybridVerifyDecorator.
func (d PQCVerifyDecorator) multisigSigner(ctx sdk.Context, signer []byte, hybridMode types.HybridSignatureMode, simulate bool) (bool, error) {
	info, found := d.pqcKeeper.GetPQCMultisig(ctx, sdk.AccAddress(signer))
	if !found {
		return false, nil
	}
	status, err := checkAlgorithmStatus(ctx, d.pqcKeeper, info.AlgorithmID)
	if err != nil {
		return true, err
	}
	if status == types.StatusDisabled {
		return true, types.ErrAlgorithmDisabled.Wrapf("algorithm %s of the multisig member set is disabled", info.AlgorithmID)
	}
	if simulate {
		chargeAsDelivered(ctx, d.pqcKeeper.IncrementPQCVerifications)
		return true, nil
	}
	d.pqcKeeper.IncrementPQCVerifications(ctx)
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"pqc_verify",
		sdk.NewAttribute("address", sdk.AccAddress(signer).String()),
		sdk.NewAttribute("key_type", "multisig"),
		sdk.NewAttribute("algorithm_id", info.AlgorithmID.String()),
		sdk.NewAttribute("hybrid_mode", hybridMode.String()),
		sdk.NewAttribute("status", "algorithm_active"),
	))
	return true, nil
}

// chargeAsDelivered runs write, bookkeeping that only delivery performs, on a
// branch of ctx that is never written back. The branch shares ctx's gas meter,
// so a simulation pays what the block will charge for it and stores nothing.
// Without this a hybrid transaction was estimated about 15k gas below what it
// used (the PQC and hybrid verification counters, the burn and CosmWasm
// transaction counters), and about 35k below when simulated without a fee.
func chargeAsDelivered(ctx sdk.Context, write func(sdk.Context)) {
	branch, _ := ctx.CacheContext()
	write(branch)
}

// checkAlgorithmStatus returns the current status of the specified algorithm.
// If the algorithm is not found in the registry, it defaults to Active for
// built-in algorithms (Dilithium-5, ML-KEM-1024) to maintain backward compatibility.
func checkAlgorithmStatus(ctx sdk.Context, pqcKeeper keeper.Keeper, algorithmID types.AlgorithmID) (types.AlgorithmStatus, error) {
	algo, err := pqcKeeper.GetAlgorithm(ctx, algorithmID)
	if err != nil {
		// For built-in algorithms not yet registered in the store (pre-v0.6.0 genesis),
		// treat as active for backward compatibility.
		if algorithmID == types.AlgorithmDilithium5 || algorithmID == types.AlgorithmMLKEM1024 {
			return types.StatusActive, nil
		}
		return 0, types.ErrInvalidAlgorithm.Wrapf("unknown algorithm %s", algorithmID)
	}
	return algo.Status, nil
}

// getSigners extracts the transaction's signer addresses. In Cosmos SDK v0.53
// messages no longer expose a GetSigners() method (it was removed in v0.50);
// signers are derived from the signing context and exposed on the tx via
// authsigning.SigVerifiableTx. The previous per-message implementation always
// returned nil here, which silently turned the entire PQC ante into a no-op.
func getSigners(tx sdk.Tx) ([][]byte, error) {
	sigVerTx, ok := tx.(authsigning.SigVerifiableTx)
	if !ok {
		return nil, nil
	}
	return sigVerTx.GetSigners()
}

// signerPasses returns the signers the PQC decorators judge and how many
// passes they make over them. Below FeaturePQCVerifyOncePerSigner block
// execution made one pass per message, each over the signers of the whole
// transaction, so the same signer was judged, its counters written and its
// signature verified once per message. A further pass repeats the verdict of
// the first, so one pass refuses and admits exactly what several do; with
// once set that is what is made, and a getSigners error is returned for the
// caller to refuse. Without it the historical shape is kept and the error is
// returned for the caller to treat the way it always did.
func signerPasses(tx sdk.Tx, nMsgs int, once bool) ([][]byte, int, error) {
	signers, err := getSigners(tx)
	if !once {
		return signers, nMsgs, err
	}
	if err != nil {
		return nil, 0, err
	}
	return signers, min(nMsgs, 1), nil
}
