package pqc

import (
	"crypto/subtle"

	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// mempoolStateKeyFilter refuses, before a transaction enters this node's
// mempool, PQC key messages that the message handler is certain to refuse
// given the current state. It is node-local: it runs in CheckTx and ReCheckTx
// only, block execution never calls it, so no block outcome, gas or event
// changes. Every refusal here carries the error code the handler would have
// returned, so the only difference a sender sees is that the fee is not taken.
//
// Its store reads run on an infinite gas meter: simulation does not run this
// filter, so charging them would make a gas limit taken from simulation
// insufficient in CheckTx.
func (d PQCHybridVerifyDecorator) mempoolStateKeyFilter(ctx sdk.Context, tx sdk.Tx) error {
	rctx := ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	for _, m := range tx.GetMsgs() {
		switch msg := m.(type) {
		case *types.MsgRotatePQCKey:
			if err := d.mempoolRotationCheck(rctx, msg); err != nil {
				return err
			}
		case *types.MsgRegisterPQCKeyV2:
			if err := d.mempoolDuplicateRegistrationCheck(rctx, msg); err != nil {
				return err
			}
		case *types.MsgRegisterKEMKey, *types.MsgRemoveKEMKey:
			// Until the registry opens the handler refuses both, after the
			// fee; refuse them here with its error instead.
			if !d.pqcKeeper.ProtocolFeatureEnabled(rctx, types.FeaturePQCKEMRegistry) {
				return types.ErrKEMRegistryNotEnabled.Wrapf("it is enabled by the %s protocol feature (no fee charged)", types.FeaturePQCKEMRegistry)
			}
		}
	}
	return nil
}

// mempoolRotationCheck applies the size rules of a rotation against the
// account's algorithm. MsgRotatePQCKey.ValidateBasic checks
// only that keys and signatures are present, and it also runs in block
// execution, so tightening it would change which transactions are valid.
// The handler already refuses a new key of the wrong size (ErrInvalidKeyLength)
// and a signature of the wrong size cannot verify (ErrDualSigInvalid); this
// gives the same answers before the fee is charged. Anything that needs more
// than the account's record and its algorithm is left to the handler.
func (d PQCHybridVerifyDecorator) mempoolRotationCheck(ctx sdk.Context, msg *types.MsgRotatePQCKey) error {
	// The handler's own refusals, in its order, up to the two this check
	// answers early. Whenever an earlier one applies, the handler gives its
	// own error and this check stays out of the way.
	acct, found := d.pqcKeeper.GetPQCAccount(ctx, msg.Sender)
	if !found {
		return nil
	}
	if subtle.ConstantTimeCompare(acct.PublicKey, msg.OldPublicKey) != 1 ||
		subtle.ConstantTimeCompare(msg.OldPublicKey, msg.NewPublicKey) == 1 {
		return nil
	}
	algo, err := d.pqcKeeper.GetAlgorithm(ctx, acct.AlgorithmID)
	if err != nil || algo.Status != types.StatusActive ||
		algo.Category != types.CategorySignature || algo.SignatureSize == 0 {
		return nil
	}
	// A new key of the wrong size is already refused statelessly
	// (types.MempoolKeyCheck: the old key matches the record, so it has the
	// algorithm's size, and both keys must have one size); repeated here so
	// the rule holds on its own.
	if uint32(len(msg.NewPublicKey)) != algo.PublicKeySize {
		return types.ErrInvalidKeyLength.Wrapf("expected %d bytes for %s, got %d", algo.PublicKeySize, algo.Name, len(msg.NewPublicKey))
	}
	if d.pqcKeeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCRegistrationIntegrity) &&
		types.IsDegeneratePublicKey(acct.AlgorithmID, msg.NewPublicKey) {
		return nil
	}
	if d.pqcKeeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCRotationReplayGuard) && acct.HasRetiredKey(msg.NewPublicKey) {
		return nil
	}
	// Only an algorithm whose signatures have one fixed size is judged by
	// size: ML-DSA-87 signatures are exactly SignatureSize bytes, and the
	// native verifier refuses any other length. A governance-added scheme may
	// have variable-length signatures, so it is left to verification.
	if acct.AlgorithmID != types.AlgorithmDilithium5 {
		return nil
	}
	if n := uint32(len(msg.OldSignature)); n != algo.SignatureSize {
		return types.ErrDualSigInvalid.Wrapf("old key signature is %d bytes, a %s signature is %d", n, algo.Name, algo.SignatureSize)
	}
	if n := uint32(len(msg.NewSignature)); n != algo.SignatureSize {
		return types.ErrDualSigInvalid.Wrapf("new key signature is %d bytes, a %s signature is %d", n, algo.Name, algo.SignatureSize)
	}
	return nil
}

// mempoolDuplicateRegistrationCheck refuses a MsgRegisterPQCKeyV2 whose sender
// already has exactly that public key registered. Outdated clients send it
// again on every start; the handler refuses it with ErrAccountAlreadyExists
// (pqc code 7) after the fee is taken. The same code is returned here, with
// the reason spelled out. A record the handler would let the registration
// replace (FeaturePQCRegistrationIntegrity: one holding no usable key) is left
// to the handler.
func (d PQCHybridVerifyDecorator) mempoolDuplicateRegistrationCheck(ctx sdk.Context, msg *types.MsgRegisterPQCKeyV2) error {
	if len(msg.PublicKey) == 0 {
		return nil
	}
	existing, found := d.pqcKeeper.GetPQCAccount(ctx, msg.Sender)
	if !found || subtle.ConstantTimeCompare(existing.PublicKey, msg.PublicKey) != 1 {
		return nil
	}
	if d.pqcKeeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCRegistrationIntegrity) && types.IsRepairableRecord(existing) {
		return nil
	}
	return types.ErrAccountAlreadyExists.Wrapf(
		"%s already has this exact public key registered; the registration is already done and "+
			"sending it again can only fail, so it was not admitted (no fee charged)", msg.Sender)
}
