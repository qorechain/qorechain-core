package keeper

import (
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// registrationIntegrity reports whether the v3.2.3 registration rules apply.
func (s *msgServer) registrationIntegrity(ctx sdk.Context) bool {
	return s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCRegistrationIntegrity)
}

// possessionFlag reports whether account records carry possession_proven
// (FeaturePQCPossessionFlag, v3.2.4). Below the switch no record is given it,
// so every record keeps the bytes it had.
func (s *msgServer) possessionFlag(ctx sdk.Context) bool {
	return s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCPossessionFlag)
}

// verifyProofOfPossession checks the optional proof that the registrant holds
// the key's secret. Absent, nothing is checked: exchanges onboarding deposit
// addresses must not need a signer update for v3.2.3. Present, it must verify.
func (s *msgServer) verifyProofOfPossession(ctx sdk.Context, msg *types.MsgRegisterPQCKeyV2) error {
	if len(msg.ProofOfPossession) == 0 {
		return nil
	}
	client := s.keeper.PQCClient()
	if client == nil {
		return types.ErrInvalidProofOfPossession.Wrap("no PQC verifier available")
	}
	bz := types.ProofOfPossessionSignBytes(ctx.ChainID(), uint32(msg.AlgorithmID), msg.Sender, msg.PublicKey)
	// From the calibration switch the proof is paid for before it runs.
	s.keeper.ChargeVerifyFromSwitch(ctx, 1, "pqc proof of possession verification")
	ok, err := client.Verify(msg.AlgorithmID, msg.PublicKey, bz, msg.ProofOfPossession)
	if err != nil {
		return types.ErrInvalidProofOfPossession.Wrap(err.Error())
	}
	if !ok {
		return types.ErrInvalidProofOfPossession
	}
	return nil
}

// checkNewKey applies the v3.2.3 rules to the key a rotation or migration
// moves to. Each rule has its own switch; below both nothing changes.
func (s *msgServer) checkNewKey(ctx sdk.Context, acct types.PQCAccountInfo, algo types.AlgorithmID, newPub []byte) error {
	if s.registrationIntegrity(ctx) && types.IsDegeneratePublicKey(algo, newPub) {
		return types.ErrWeakPQCKey.Wrap("the new key's t1 part is all zero, so anyone can forge its signatures")
	}
	if s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCRotationReplayGuard) && acct.HasRetiredKey(newPub) {
		return types.ErrPQCKeyReused.Wrap("an account may not return to a key it rotated or migrated away from; " +
			"a rotation signed before would become valid again")
	}
	return nil
}

// assertSignatureAlgorithmRemains refuses a governance change that would
// leave no active signature algorithm once algorithmID stops being active.
// Every account registration and rotation needs one.
func (s *msgServer) assertSignatureAlgorithmRemains(ctx sdk.Context, algorithmID types.AlgorithmID) error {
	for _, a := range s.keeper.GetActiveSignatureAlgorithms(ctx) {
		if a.ID != algorithmID && a.SignatureSize > 0 {
			return nil
		}
	}
	return types.ErrLastSignatureAlgorithm.Wrapf("algorithm %s is the last active signature algorithm", algorithmID)
}
