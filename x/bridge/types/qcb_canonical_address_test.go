package types

import (
	"bytes"
	"strings"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// Every QCB message and route address must be in its
// canonical (lower-case) bech32 form. Bech32 accepts the upper-case spelling
// of the same account, which used to give it a second rate-limit bucket.
func TestQCBCanonicalAccountRefusesAliases(t *testing.T) {
	acc := sdk.AccAddress(bytes.Repeat([]byte{7}, 20)).String()
	up := strings.ToUpper(acc)
	if err := QCBCanonicalAccount(acc); err != nil {
		t.Fatalf("canonical refused: %v", err)
	}
	if err := QCBCanonicalAccount(up); err == nil {
		t.Fatal("upper-case alias accepted")
	}
	if _, err := sdk.AccAddressFromBech32(up); err != nil {
		t.Fatalf("precondition: bech32 should parse the upper-case form: %v", err)
	}
	h32 := strings.Repeat("ab", 32)
	sig := make([]byte, 4627)
	msgs := map[string]sdk.HasValidateBasic{
		"withdraw":        MsgQCBWithdraw{Sender: up, Route: QCBRouteBase, Token: h32, Recipient: "000000000000000000000000" + strings.Repeat("ee", 20), Amount: "100"},
		"attest":          MsgQCBAttest{Attestor: up, Route: QCBRouteBase, Subject: h32, PQCSignature: sig, Kind: QCBAttestWithdrawalAuthorize},
		"release":         MsgQCBReleaseSignature{Signer: up, Subject: h32, Signature: make([]byte, 65), PQSignature: make([]byte, SLHDSASignatureSize)},
		"cancel change":   MsgQCBCancelPendingChange{Signer: up, ChangeId: 1},
		"guardian":        MsgQCBGuardianAction{Guardian: up, Route: QCBRouteBase, Action: QCBGuardianPause},
		"resolve":         MsgQCBResolveChallenge{Authority: up, Subject: h32},
		"sweep":           MsgQCBSweepFees{Authority: up, Route: QCBRouteBase, Token: h32, Destination: QCBSweepToFeeCollector},
		"finalise":        MsgQCBFinaliseDeposit{Submitter: up, Route: QCBRouteBase, Subject: h32, Digest: h32},
		"prove deposit":   MsgQCBProveDeposit{Submitter: up, Route: QCBRouteEthereum, Subject: h32, Proof: []byte{1}},
		"bootstrap":       MsgQCBEthBootstrap{Authority: up, Bootstrap: []byte{1}},
		"cancel withdraw": MsgQCBCancelWithdrawal{Signer: up, Subject: h32},
		"not released":    MsgQCBProveNotReleased{Submitter: up, Route: QCBRouteEthereum, Subject: h32, Proof: []byte{1}},
		"set params":      MsgQCBSetParams{Authority: up},
		"set route":       MsgQCBSetRoute{Authority: up},
		"set asset":       MsgQCBSetAsset{Authority: up},
	}
	for name, m := range msgs {
		err := m.ValidateBasic()
		if err == nil || !strings.Contains(err.Error(), "canonical") {
			t.Errorf("%s: upper-case address not refused as non-canonical: %v", name, err)
		}
	}
	// Canonical form passes the address check (the withdrawal is otherwise valid).
	w := msgs["withdraw"].(MsgQCBWithdraw)
	w.Sender = acc
	if err := w.ValidateBasic(); err != nil {
		t.Errorf("canonical withdrawal refused: %v", err)
	}
}
