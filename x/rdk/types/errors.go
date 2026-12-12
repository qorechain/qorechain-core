package types

import errorsmod "cosmossdk.io/errors"

var (
	ErrRollupNotFound         = errorsmod.Register(ModuleName, 2, "rollup not found")
	ErrRollupAlreadyExists    = errorsmod.Register(ModuleName, 3, "rollup already exists")
	ErrRollupNotActive        = errorsmod.Register(ModuleName, 4, "rollup not active")
	ErrMaxRollupsReached      = errorsmod.Register(ModuleName, 5, "maximum rollups reached")
	ErrInsufficientStake      = errorsmod.Register(ModuleName, 6, "insufficient stake amount")
	ErrUnauthorized           = errorsmod.Register(ModuleName, 7, "unauthorized — only creator can manage rollup")
	ErrBatchNotFound          = errorsmod.Register(ModuleName, 8, "batch not found")
	ErrBatchAlreadyFinalized  = errorsmod.Register(ModuleName, 9, "batch already finalized")
	ErrChallengeWindowClosed  = errorsmod.Register(ModuleName, 10, "challenge window closed or not applicable")
	ErrInvalidProof           = errorsmod.Register(ModuleName, 11, "invalid proof")
	ErrProofRequired          = errorsmod.Register(ModuleName, 12, "proof required for this settlement mode")
	ErrDABlobTooLarge         = errorsmod.Register(ModuleName, 13, "DA blob exceeds maximum size")
	ErrDABlobNotFound         = errorsmod.Register(ModuleName, 14, "DA blob not found")
	ErrCelestiaDAStubed       = errorsmod.Register(ModuleName, 15, "Celestia DA backend is stubbed in v1.3.0")
	ErrInvalidSettlementMode  = errorsmod.Register(ModuleName, 16, "invalid settlement mode")
	ErrInvalidSequencerMode   = errorsmod.Register(ModuleName, 17, "invalid sequencer mode")
	ErrInvalidProofSystem     = errorsmod.Register(ModuleName, 18, "invalid proof system")
	ErrBasedSequencerOnly     = errorsmod.Register(ModuleName, 19, "based settlement requires based sequencer")
	ErrChallengeBondRequired  = errorsmod.Register(ModuleName, 20, "challenge bond is required")
	ErrVerificationKeyMissing = errorsmod.Register(ModuleName, 21, "ZK verification key not configured for rollup")
	ErrStarkNotSupported      = errorsmod.Register(ModuleName, 22, "STARK proof verification is not yet supported")
	ErrProofVerifyFailed      = errorsmod.Register(ModuleName, 23, "ZK proof verification failed")
	ErrNoOpenChallenge        = errorsmod.Register(ModuleName, 24, "no open challenge for this batch")
	ErrBatchNotChallenged     = errorsmod.Register(ModuleName, 25, "batch is not in challenged state")
	ErrDataUnavailable        = errorsmod.Register(ModuleName, 26, "batch data not available: no DA blob matches the data hash")
	ErrBatchNotFinalized      = errorsmod.Register(ModuleName, 27, "batch is not finalized: cross-layer withdrawals require a finalized batch")
	ErrWithdrawalAlreadyDone  = errorsmod.Register(ModuleName, 28, "withdrawal already executed")
	ErrInvalidWithdrawalProof = errorsmod.Register(ModuleName, 29, "withdrawal proof does not match the batch withdrawals root")
	ErrInvalidRollupID        = errorsmod.Register(ModuleName, 30, "invalid rollup id")
	ErrAnchorFailed           = errorsmod.Register(ModuleName, 31, "the signed state anchor for this batch was refused")
	// ErrInsufficientRollupEscrow is returned from v3.2.3 (FeatureRDKEscrowLedger)
	// when a withdrawal asks for more than the rollup still holds in escrow.
	// Before the switch the same shortfall was reported as ErrInvalidWithdrawalProof.
	ErrInsufficientRollupEscrow = errorsmod.Register(ModuleName, 32, "rollup escrow does not cover the withdrawal")
	// ErrInvalidWithdrawal is returned from v3.2.3 (FeatureRDKEscrowLedger) for a
	// withdrawal message whose fields are malformed before any state is read.
	ErrInvalidWithdrawal = errorsmod.Register(ModuleName, 33, "malformed withdrawal message")
	// ErrParamsUpdateNotEnabled is returned for MsgUpdateParams below v3.2.5
	// (FeatureRDKParamsRoute), when the module could not change its parameters.
	ErrParamsUpdateNotEnabled = errorsmod.Register(ModuleName, 34, "rdk parameter updates are not enabled at this height")
	// ErrInvalidParams is returned for a parameter set that fails validation.
	ErrInvalidParams = errorsmod.Register(ModuleName, 35, "invalid rdk parameters")
	// ErrSettlementPending is returned from v3.2.5 (FeatureRDKChallengeSettlement)
	// for a stop while a batch of the rollup is still submitted or challenged.
	ErrSettlementPending = errorsmod.Register(ModuleName, 36, "rollup has a batch that is not settled yet")
	// ErrVerificationKeyNotEnabled is returned below v3.2.7
	// (FeatureRDKZKVerificationKey) for MsgSetVerificationKey,
	// MsgUpdateVerificationKey and a MsgCreateRollup that carries a key.
	ErrVerificationKeyNotEnabled = errorsmod.Register(ModuleName, 37, "rdk verification key registration is not enabled at this height")
	// ErrInvalidVerificationKey is returned from v3.2.7 for a verification key
	// that does not decode for the rollup's proof system, so it can never
	// verify a batch.
	ErrInvalidVerificationKey = errorsmod.Register(ModuleName, 38, "invalid ZK verification key")
	// ErrVerificationKeyLocked is returned from v3.2.7 when a rollup's creator
	// tries to change its verification key after the first batch; from then on
	// only governance can (MsgUpdateVerificationKey).
	ErrVerificationKeyLocked = errorsmod.Register(ModuleName, 39, "verification key can only be changed by governance after the first batch")
	// ErrBatchLimitReached is returned from v3.2.8 (FeatureRDKMaxBatchesPerBlock)
	// for a batch beyond params.max_batches_per_block for its rollup in one block.
	ErrBatchLimitReached = errorsmod.Register(ModuleName, 40, "rollup reached max_batches_per_block in this block")
	// ErrRollupDataNotEnabled is returned below v3.2.8
	// (FeatureRDKPostRollupData) for MsgPostRollupData and for a parameter
	// update that sets a posted-data parameter.
	ErrRollupDataNotEnabled = errorsmod.Register(ModuleName, 41, "rollup data posting is not enabled at this height")
	// ErrRollupDataTooLarge is returned for a post above the per-message cap.
	ErrRollupDataTooLarge = errorsmod.Register(ModuleName, 42, "rollup data exceeds the per-message limit")
	// ErrRollupDataBlockFull is returned in block execution for a post that
	// would take the block's posted bytes above the per-block cap.
	ErrRollupDataBlockFull = errorsmod.Register(ModuleName, 43, "rollup data limit for this block reached")
	// ErrBasedSequencingNotEnabled is returned below v3.2.8
	// (FeatureRDKBasedSequencing) for MsgSetRollupSequencing, a
	// MsgCreateRollup that sets sequencing and a MsgSubmitBatch with inbox_end.
	ErrBasedSequencingNotEnabled = errorsmod.Register(ModuleName, 44, "based sequencing is not enabled at this height")
	// ErrBasedSequencingUnsupported is returned when a rollup that cannot be
	// based safely in this release (optimistic, stark, sovereign) asks for it.
	ErrBasedSequencingUnsupported = errorsmod.Register(ModuleName, 45, "based sequencing is not available for this rollup")
	// ErrInvalidInboxRange is returned for a based batch whose inbox range or
	// data_hash does not match the rollup's inbox, and for inbox_end on a
	// rollup that is not based.
	ErrInvalidInboxRange = errorsmod.Register(ModuleName, 46, "batch does not match the rollup inbox")
)

// ErrPostNotTxVisible refuses, from FeatureRDKPostRollupDataTxVisible, a
// MsgPostRollupData whose bytes are in no transaction body or group proposal.
var ErrPostNotTxVisible = errorsmod.Register(ModuleName, 55, "rollup data must be posted where the rollup's watchers read it")
