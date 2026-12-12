package pqc

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
	rdktypes "github.com/qorechain/qorechain-core/x/rdk/types"
)

// The v3.2.8 rdk messages are user messages: no classical-only exemption of
// the hybrid ante covers them, alone or next to a key registration, so they
// need the post-quantum signature like every other user message.
func TestRDKDataMessagesNeedTheHybridSignature(t *testing.T) {
	for _, m := range []sdk.Msg{
		&rdktypes.MsgPostRollupData{RollupID: "roll", Data: []byte{1}},
		&rdktypes.MsgSetRollupSequencing{RollupID: "roll", Sequencing: "based"},
		&rdktypes.MsgSubmitBatch{RollupID: "roll", InboxEnd: 1},
		&rdktypes.MsgCreateRollup{RollupID: "roll", Sequencing: "based"},
		&rdktypes.MsgDepositToRollup{RollupID: "roll", Amount: 1},
		&rdktypes.MsgBondRollupSubmitter{RollupID: "roll", Amount: 1},
		&rdktypes.MsgUnbondRollupSubmitter{RollupID: "roll"},
		&rdktypes.MsgSetRollupMembers{RollupID: "roll"},
	} {
		for _, tx := range []fakeTx{
			{msgs: []sdk.Msg{m}},
			{msgs: []sdk.Msg{&types.MsgRegisterPQCKeyV2{}, m}},
		} {
			if txIsRegistrationOnly(tx) || txIsKeyMaintenanceOnly(tx) || txIsRepairRegistrationOnly(tx) {
				t.Fatalf("%T passes a classical-only exemption", m)
			}
		}
	}
}
