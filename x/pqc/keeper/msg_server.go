package keeper

import (
	"context"
	"crypto/subtle"
	"encoding/json"

	storetypes "cosmossdk.io/store/types"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/govauth"
	"github.com/qorechain/qorechain-core/x/pqc/types"
)

type msgServer struct {
	keeper Keeper
}

// NewMsgServer returns an implementation of the MsgServer interface.
func NewMsgServer(keeper Keeper) *msgServer {
	return &msgServer{keeper: keeper}
}

// checkClassicalKey validates the optional ecdsa_pubkey of a registration and
// binds it to the signer. Below the v3.2.2 plan height the
// value is stored as sent, as it historically was, so those blocks replay
// unchanged. Checked last, after every historical refusal, so a registration
// that failed before fails with the same error now.
func (s *msgServer) checkClassicalKey(ctx sdk.Context, sender string, pub []byte) error {
	if !s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCECDSAPubkeyValidation) {
		return nil
	}
	return types.ValidateClassicalKey(sender, pub)
}

// refuseMultisigHolder refuses a single-signer registration from an account
// that holds a post-quantum member set (FeaturePQCMultisig): one key held by
// one person would replace k-of-n. No set exists before the switch, so the
// refusal cannot reach a historical block.
func (s *msgServer) refuseMultisigHolder(ctx sdk.Context, sender string) error {
	if !s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCMultisig) {
		return nil
	}
	addr, err := sdk.AccAddressFromBech32(sender)
	if err != nil {
		return nil // the historical handler reports a bad sender its own way
	}
	if s.keeper.HasPQCMultisig(ctx, addr) {
		return types.ErrMultisigConflict.Wrapf(
			"%s holds a post-quantum multisig member set; replace the set with register-multisig instead", sender)
	}
	return nil
}

// RegisterPQCKey handles the legacy MsgRegisterPQCKey message.
// Defaults to Dilithium-5 (AlgorithmID=1) for backward compatibility.
func (s *msgServer) registerPQCKeyImpl(goCtx context.Context, msg *types.MsgRegisterPQCKey) error {
	ctx := sdk.UnwrapSDKContext(goCtx)

	if err := s.refuseMultisigHolder(ctx, msg.Sender); err != nil {
		return err
	}

	if s.keeper.HasPQCAccount(ctx, msg.Sender) {
		return types.ErrAccountAlreadyExists
	}

	if s.registrationIntegrity(ctx) {
		if err := types.ValidateRegisteredKey(msg.KeyType, types.AlgorithmDilithium5, msg.DilithiumPubkey); err != nil {
			return err
		}
	}

	if err := s.checkClassicalKey(ctx, msg.Sender, msg.ECDSAPubkey); err != nil {
		return err
	}

	info := types.PQCAccountInfo{
		Address:         msg.Sender,
		PublicKey:       msg.DilithiumPubkey,
		AlgorithmID:     types.AlgorithmDilithium5, // Legacy default
		ECDSAPubkey:     msg.ECDSAPubkey,
		KeyType:         msg.KeyType,
		CreatedAtHeight: ctx.BlockHeight(),
	}

	if err := s.keeper.SetPQCAccount(ctx, info); err != nil {
		return err
	}

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"pqc_key_registered",
		sdk.NewAttribute("address", msg.Sender),
		sdk.NewAttribute("key_type", msg.KeyType),
		sdk.NewAttribute("algorithm_id", types.AlgorithmDilithium5.String()),
	))

	return nil
}

// RegisterPQCKeyV2 handles the algorithm-aware MsgRegisterPQCKeyV2 message.
func (s *msgServer) registerPQCKeyV2Impl(goCtx context.Context, msg *types.MsgRegisterPQCKeyV2) error {
	ctx := sdk.UnwrapSDKContext(goCtx)

	if err := s.refuseMultisigHolder(ctx, msg.Sender); err != nil {
		return err
	}

	integrity := s.registrationIntegrity(ctx)
	// retired carries a repaired record's key history over to its new key.
	var retired [][]byte
	// replacing says an existing record is being replaced (a repair).
	replacing := false
	if integrity {
		// From the registration integrity switch a record that holds no
		// usable key (an empty or classical_only registration, which locked
		// the account) may be replaced. Nothing else may.
		// From the degenerate key switch so may a record whose key anyone
		// can forge signatures for.
		if existing, found := s.keeper.GetPQCAccount(ctx, msg.Sender); found {
			if !types.IsReplaceableRecord(existing, s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCDegenerateKeyRefused)) {
				return types.ErrAccountAlreadyExists
			}
			retired = existing.RetiredKeyHashes
			replacing = true
		}
	} else if s.keeper.HasPQCAccount(ctx, msg.Sender) {
		return types.ErrAccountAlreadyExists
	}

	// Verify algorithm exists and is active
	algo, err := s.keeper.GetAlgorithm(ctx, msg.AlgorithmID)
	if err != nil {
		return err
	}
	if algo.Status != types.StatusActive {
		return types.ErrAlgorithmNotActive.Wrapf("algorithm %s is %s", algo.Name, algo.Status)
	}

	// A key registered for authentication must be able to sign. See
	// assertSigningAlgorithm for why this is a fund-safety check, not a typo guard.
	if err := assertSigningAlgorithm(algo); err != nil {
		return err
	}

	// Validate key size matches algorithm spec
	if msg.KeyType != types.KeyTypeClassicalOnly {
		if uint32(len(msg.PublicKey)) != algo.PublicKeySize {
			return types.ErrInvalidKeyLength.Wrapf(
				"expected %d bytes for %s public key, got %d",
				algo.PublicKeySize, algo.Name, len(msg.PublicKey),
			)
		}
	}

	if integrity {
		if err := types.ValidateRegisteredKey(msg.KeyType, msg.AlgorithmID, msg.PublicKey); err != nil {
			return err
		}
		if err := s.verifyProofOfPossession(ctx, msg); err != nil {
			return err
		}
	}

	if err := s.checkClassicalKey(ctx, msg.Sender, msg.ECDSAPubkey); err != nil {
		return err
	}

	info := types.PQCAccountInfo{
		Address:          msg.Sender,
		PublicKey:        msg.PublicKey,
		AlgorithmID:      msg.AlgorithmID,
		ECDSAPubkey:      msg.ECDSAPubkey,
		KeyType:          msg.KeyType,
		CreatedAtHeight:  ctx.BlockHeight(),
		RetiredKeyHashes: retired,
	}
	// From pqc-possession-flag the record says whether this key was proven:
	// only a proof that verifyProofOfPossession accepted above sets it, and a
	// new record (including one replacing a repairable record) starts false.
	if s.possessionFlag(ctx) {
		info.PossessionProven = integrity && len(msg.ProofOfPossession) > 0
	}

	if err := s.keeper.SetPQCAccount(ctx, info); err != nil {
		return err
	}
	// A repair replaces a record that could not authorise anything, or whose
	// key anyone could forge: what was authorised under it (an EVM window, an
	// EIP-7702 consent) does not outlive it, as on a rotation. From
	// FeaturePQCRegistrationEndsEVMConsent; below it nothing is read.
	if replacing && s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCRegistrationEndsEVMConsent) {
		s.endEVMConsentOnReplace(ctx, msg.Sender)
	}
	// From pqc-registration-ends-svm-window the SVM window authorised under
	// the replaced record ends too, as on a rotation or migration.
	if replacing && s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCRegistrationEndsSVMWindow) {
		s.endSVMWindowOnKeyChange(ctx, msg.Sender)
	}

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"pqc_key_registered",
		sdk.NewAttribute("address", msg.Sender),
		sdk.NewAttribute("key_type", msg.KeyType),
		sdk.NewAttribute("algorithm_id", msg.AlgorithmID.String()),
	))

	return nil
}

// MigratePQCKey handles dual-signature key migration.
func (s *msgServer) migratePQCKeyImpl(goCtx context.Context, msg *types.MsgMigratePQCKey) error {
	ctx := sdk.UnwrapSDKContext(goCtx)

	// Get existing account
	acct, found := s.keeper.GetPQCAccount(ctx, msg.Sender)
	if !found {
		return types.ErrAccountNotFound
	}

	// Verify old key matches
	if subtle.ConstantTimeCompare(acct.PublicKey, msg.OldPublicKey) != 1 {
		return types.ErrKeyMigrationFailed.Wrap("old public key does not match registered key")
	}

	// Check migration is active for the account's current algorithm
	migration, hasMigration := s.keeper.GetMigration(ctx, acct.AlgorithmID)
	if !hasMigration {
		return types.ErrMigrationNotActive.Wrapf("no active migration for algorithm %s", acct.AlgorithmID)
	}

	// Verify the new algorithm matches the migration target
	if msg.NewAlgorithmID != migration.ToAlgorithmID {
		return types.ErrKeyMigrationFailed.Wrapf(
			"migration target is %s, not %s",
			migration.ToAlgorithmID, msg.NewAlgorithmID,
		)
	}

	// Verify new algorithm is active
	newAlgo, err := s.keeper.GetAlgorithm(ctx, msg.NewAlgorithmID)
	if err != nil {
		return err
	}

	// Even though the target is pinned by the governance-declared migration, a
	// migration to a non-signing algorithm would brick every account that follows
	// it, so the same rule applies here.
	if err := assertSigningAlgorithm(newAlgo); err != nil {
		return err
	}
	if newAlgo.Status != types.StatusActive {
		return types.ErrAlgorithmNotActive.Wrapf("target algorithm %s is %s", newAlgo.Name, newAlgo.Status)
	}
	if uint32(len(msg.NewPublicKey)) != newAlgo.PublicKeySize {
		return types.ErrInvalidKeyLength.Wrapf("expected %d bytes for %s, got %d", newAlgo.PublicKeySize, newAlgo.Name, len(msg.NewPublicKey))
	}
	if err := s.checkNewKey(ctx, acct, msg.NewAlgorithmID, msg.NewPublicKey); err != nil {
		return err
	}

	// Verify both signatures using the FFI client
	pqcClient := s.keeper.PQCClient()

	// Both keys sign the same bytes, and those bytes name the destination key.
	// The v1 preimage named the account, the algorithms and the height but not
	// the keys, so the new signature proved control of SOME key while the
	// message decided which one got stored: a captured migration replayed with
	// the destination swapped was accepted.
	migrationMsg := types.MigrationSignBytes(
		ctx.ChainID(), msg.Sender, uint32(acct.AlgorithmID), uint32(msg.NewAlgorithmID), ctx.BlockHeight(),
		msg.OldPublicKey, msg.NewPublicKey,
	)
	if !s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCSignBytesV2) {
		// Below the release switch the chain verifies the preimage wallets
		// signed historically, so history replays byte-identically.
		migrationMsg = types.MigrationSignBytesLegacy(
			ctx.ChainID(), msg.Sender, uint32(acct.AlgorithmID), uint32(msg.NewAlgorithmID), ctx.BlockHeight())
	}
	// From the calibration switch each signature is paid for before it runs.
	s.keeper.ChargeVerifyFromSwitch(ctx, 1, "pqc migration old key signature verification")
	oldValid, err := pqcClient.Verify(acct.AlgorithmID, msg.OldPublicKey, migrationMsg, msg.OldSignature)
	if err != nil {
		return types.ErrDualSigInvalid.Wrap(err.Error())
	}
	if !oldValid {
		return types.ErrDualSigInvalid.Wrap("old key signature verification failed")
	}

	// Verify new signature with new algorithm
	s.keeper.ChargeVerifyFromSwitch(ctx, 1, "pqc migration new key signature verification")
	newValid, err := pqcClient.Verify(msg.NewAlgorithmID, msg.NewPublicKey, migrationMsg, msg.NewSignature)
	if err != nil {
		return types.ErrDualSigInvalid.Wrap(err.Error())
	}
	if !newValid {
		return types.ErrDualSigInvalid.Wrap("new key signature verification failed")
	}

	// Capture old algorithm before overwriting for the migration event
	oldAlgorithmID := acct.AlgorithmID

	// Update account with new key
	if s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCRotationReplayGuard) {
		acct.RetireKey(acct.PublicKey)
	}
	acct.PublicKey = msg.NewPublicKey
	acct.AlgorithmID = msg.NewAlgorithmID
	acct.MigrationPublicKey = nil
	acct.MigrationAlgorithmID = 0
	// The new key signed the v2 preimage, which names the chain, the account
	// and the new key: that is a proof of possession of it.
	if s.possessionFlag(ctx) {
		acct.PossessionProven = s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCSignBytesV2)
	}

	if err := s.keeper.SetPQCAccount(ctx, acct); err != nil {
		return err
	}
	s.endEVMConsentOnKeyChange(ctx, msg.Sender)
	s.endSVMWindowOnKeyChange(ctx, msg.Sender)

	// Update migration counters
	migration.MigratedAccounts++
	if migration.RemainingAccounts > 0 {
		migration.RemainingAccounts--
	}
	if err := s.keeper.SetMigration(ctx, migration); err != nil {
		return err
	}

	// Update stats
	stats := s.keeper.GetStats(ctx)
	stats.TotalKeyMigrations++
	stats.TotalDualSigVerifies += 2
	s.keeper.SetStats(ctx, stats)

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"pqc_key_migrated",
		sdk.NewAttribute("address", msg.Sender),
		sdk.NewAttribute("from_algorithm", oldAlgorithmID.String()),
		sdk.NewAttribute("to_algorithm", msg.NewAlgorithmID.String()),
	))

	return nil
}

// rotatePQCKeyImpl replaces an account's PQC key with a new key of the SAME
// algorithm (compromised-key rotation / moving a legacy-derived key to the
// canonical derivation). Dual-signed over domain-separated bytes: the OLD key
// proves ownership, the NEW key proves control. No algorithm migration record is
// required. The signed bytes carry no nonce, so the old key no longer matching
// the registered key does not by itself stop a replay: after A->B->A the A->B
// message verifies again. From FeaturePQCRotationReplayGuard
// the account may not return to a key it used before, which closes that.
func (s *msgServer) rotatePQCKeyImpl(goCtx context.Context, msg *types.MsgRotatePQCKey) error {
	ctx := sdk.UnwrapSDKContext(goCtx)

	// From the rotate-key-size switch the stateless size rule runs first, as
	// ValidateBasic would, also for a rotation dispatched without the ante. Below it the handler's own order is unchanged.
	if s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCRotateKeySizeCheck) {
		if err := types.ValidateRotationKeySizes(msg); err != nil {
			return err
		}
	}

	acct, found := s.keeper.GetPQCAccount(ctx, msg.Sender)
	if !found {
		return types.ErrAccountNotFound
	}
	// old key must match the currently-registered key
	if subtle.ConstantTimeCompare(acct.PublicKey, msg.OldPublicKey) != 1 {
		return types.ErrKeyMigrationFailed.Wrap("old public key does not match registered key")
	}
	// new key must be a real change and the correct size for the account's algorithm
	if subtle.ConstantTimeCompare(msg.OldPublicKey, msg.NewPublicKey) == 1 {
		return types.ErrKeyMigrationFailed.Wrap("new public key must differ from the current key")
	}
	algo, err := s.keeper.GetAlgorithm(ctx, acct.AlgorithmID)
	if err != nil {
		return err
	}
	if algo.Status != types.StatusActive {
		return types.ErrAlgorithmNotActive.Wrapf("algorithm %s is %s", algo.Name, algo.Status)
	}

	// Rotating TO a non-signing algorithm bricks the account exactly as registering
	// one does, and from a state where recovery needs a signature it cannot make.
	if err := assertSigningAlgorithm(algo); err != nil {
		return err
	}
	if uint32(len(msg.NewPublicKey)) != algo.PublicKeySize {
		return types.ErrInvalidKeyLength.Wrapf("expected %d bytes for %s, got %d", algo.PublicKeySize, algo.Name, len(msg.NewPublicKey))
	}
	if err := s.checkNewKey(ctx, acct, acct.AlgorithmID, msg.NewPublicKey); err != nil {
		return err
	}

	// dual-signature over the domain-separated bytes (same algorithm for both)
	signBytes := types.RotationSignBytes(ctx.ChainID(), uint32(acct.AlgorithmID), msg.Sender, msg.OldPublicKey, msg.NewPublicKey)
	pqcClient := s.keeper.PQCClient()
	// From the calibration switch each signature is paid for before it runs.
	s.keeper.ChargeVerifyFromSwitch(ctx, 1, "pqc rotation old key signature verification")
	oldValid, err := pqcClient.Verify(acct.AlgorithmID, msg.OldPublicKey, signBytes, msg.OldSignature)
	if err != nil {
		return types.ErrDualSigInvalid.Wrap(err.Error())
	}
	if !oldValid {
		return types.ErrDualSigInvalid.Wrap("old key signature verification failed")
	}
	s.keeper.ChargeVerifyFromSwitch(ctx, 1, "pqc rotation new key signature verification")
	newValid, err := pqcClient.Verify(acct.AlgorithmID, msg.NewPublicKey, signBytes, msg.NewSignature)
	if err != nil {
		return types.ErrDualSigInvalid.Wrap(err.Error())
	}
	if !newValid {
		return types.ErrDualSigInvalid.Wrap("new key signature verification failed")
	}

	if s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCRotationReplayGuard) {
		acct.RetireKey(acct.PublicKey)
	}
	acct.PublicKey = msg.NewPublicKey
	// The new key signed the rotation bytes, which name the chain, the
	// algorithm, the account and the new key: a proof of possession of it.
	if s.possessionFlag(ctx) {
		acct.PossessionProven = true
	}
	if err := s.keeper.SetPQCAccount(ctx, acct); err != nil {
		return err
	}
	s.endEVMConsentOnKeyChange(ctx, msg.Sender)
	s.endSVMWindowOnKeyChange(ctx, msg.Sender)

	stats := s.keeper.GetStats(ctx)
	stats.TotalKeyMigrations++
	stats.TotalDualSigVerifies += 2
	s.keeper.SetStats(ctx, stats)

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"pqc_key_rotated",
		sdk.NewAttribute("address", msg.Sender),
		sdk.NewAttribute("algorithm_id", acct.AlgorithmID.String()),
	))
	return nil
}

// There is deliberately no handler for MsgAddAlgorithm. The message has no
// route in the Msg service, so no transaction, grant or proposal can carry it,
// and the handler that used to sit here had no authority check: wiring it as
// it was would have let anyone register an algorithm. Adding a signature
// algorithm also needs a verifier compiled into the binary, so it is done by a
// software upgrade (see docs/ALGORITHM_AGILITY.md).

func (s *msgServer) deprecateAlgorithmImpl(goCtx context.Context, msg *types.MsgDeprecateAlgorithm) error {
	// Governance-only: the `authority` field is this message's declared signer,
	// so it proves nothing by itself. See x/govauth.
	if err := govauth.Assert(msg.Authority); err != nil {
		return err
	}

	ctx := sdk.UnwrapSDKContext(goCtx)

	// Verify algorithm exists
	algo, err := s.keeper.GetAlgorithm(ctx, msg.AlgorithmID)
	if err != nil {
		return err
	}
	if algo.Status != types.StatusActive {
		return types.ErrAlgorithmNotActive.Wrapf("algorithm %s is already %s", algo.Name, algo.Status)
	}

	// Verify replacement algorithm exists and is active
	replacement, err := s.keeper.GetAlgorithm(ctx, msg.ReplacementAlgID)
	if err != nil {
		return err
	}
	if replacement.Status != types.StatusActive {
		return types.ErrAlgorithmNotActive.Wrapf("replacement algorithm %s is not active", replacement.Name)
	}

	// From the governance guards switch the replacement must be able to sign,
	// and deprecating must leave an active signature algorithm.
	if s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCAlgorithmGovernanceGuards) {
		if err := assertSigningAlgorithm(replacement); err != nil {
			return err
		}
		if err := s.assertSignatureAlgorithmRemains(ctx, msg.AlgorithmID); err != nil {
			return err
		}
	}

	// Check no existing migration for this algorithm
	if _, exists := s.keeper.GetMigration(ctx, msg.AlgorithmID); exists {
		return types.ErrMigrationActive
	}

	// Set algorithm to migrating status
	if err := s.keeper.UpdateAlgorithmStatus(ctx, msg.AlgorithmID, types.StatusMigrating); err != nil {
		return err
	}

	// Create migration record
	migrationBlocks := msg.MigrationBlocks
	if migrationBlocks <= 0 {
		migrationBlocks = types.DefaultMigrationBlocks
	}

	// Count existing accounts using the deprecated algorithm
	var remainingAccounts uint64
	store := ctx.KVStore(s.keeper.storeKey)
	iter := storetypes.KVStorePrefixIterator(store, types.AccountPrefix)
	defer iter.Close()
	for ; iter.Valid(); iter.Next() {
		var acct types.PQCAccountInfo
		if err := json.Unmarshal(iter.Value(), &acct); err != nil {
			continue
		}
		if acct.AlgorithmID == msg.AlgorithmID {
			remainingAccounts++
		}
	}

	migration := types.MigrationInfo{
		FromAlgorithmID:   msg.AlgorithmID,
		ToAlgorithmID:     msg.ReplacementAlgID,
		StartHeight:       ctx.BlockHeight(),
		EndHeight:         ctx.BlockHeight() + migrationBlocks,
		RemainingAccounts: remainingAccounts,
	}

	return s.keeper.SetMigration(ctx, migration)
}

// DisableAlgorithm emergency-disables an algorithm.
func (s *msgServer) disableAlgorithmImpl(goCtx context.Context, msg *types.MsgDisableAlgorithm) error {
	// Governance-only: the `authority` field is this message's declared signer,
	// so it proves nothing by itself. See x/govauth.
	if err := govauth.Assert(msg.Authority); err != nil {
		return err
	}

	ctx := sdk.UnwrapSDKContext(goCtx)

	algo, err := s.keeper.GetAlgorithm(ctx, msg.AlgorithmID)
	if err != nil {
		return err
	}

	if algo.Status == types.StatusDisabled {
		return types.ErrAlgorithmDisabled.Wrapf("algorithm %s is already disabled", algo.Name)
	}

	if s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCAlgorithmGovernanceGuards) {
		if err := s.assertSignatureAlgorithmRemains(ctx, msg.AlgorithmID); err != nil {
			return err
		}
	}

	if err := s.keeper.UpdateAlgorithmStatus(ctx, msg.AlgorithmID, types.StatusDisabled); err != nil {
		return err
	}

	// Clean up any active migration
	s.keeper.DeleteMigration(ctx, msg.AlgorithmID)

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"pqc_algorithm_disabled",
		sdk.NewAttribute("algorithm_id", msg.AlgorithmID.String()),
		sdk.NewAttribute("reason", msg.Reason),
	))

	return nil
}

// assertSigningAlgorithm rejects an algorithm that cannot produce signatures.
//
// WHY THIS IS NOT JUST INPUT VALIDATION. Registration previously checked three
// things: that the account had no key yet, that the algorithm existed and was
// Active, and that the public-key length matched the algorithm spec. It never
// asked what the algorithm IS. ML-KEM-1024 (id 2) is registered as Active with
// Category "kem" and SignatureSize 0 (x/pqc/types/algorithm.go): it is a key
// ENCAPSULATION mechanism and cannot sign anything.
//
// Under the chain's PQC-required posture, an account that registers it can never
// produce a valid hybrid signature again, and there is no way back: the migrate
// and rotate paths both require a verification against the key already on file,
// which that key can never satisfy. A single transaction carrying a wrong
// algorithm id therefore bricks an account permanently. No attacker is needed.
//
// Both the Category and the SignatureSize are checked: the category says what the
// algorithm is meant to be, and a zero signature size catches a registry entry
// that claims to sign but was added without the size that makes it possible.
func assertSigningAlgorithm(algo types.AlgorithmInfo) error {
	if algo.Category != types.CategorySignature {
		return types.ErrInvalidAlgorithm.Wrapf(
			"algorithm %s is a %s scheme and cannot sign; an account registering it "+
				"would be permanently unable to transact", algo.Name, algo.Category)
	}
	if algo.SignatureSize == 0 {
		return types.ErrInvalidAlgorithm.Wrapf(
			"algorithm %s declares no signature size and cannot sign", algo.Name)
	}
	return nil
}
