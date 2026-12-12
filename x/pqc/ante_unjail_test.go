package pqc

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	protov2 "google.golang.org/protobuf/proto"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

type fakeTx struct{ msgs []sdk.Msg }

func (f fakeTx) GetMsgs() []sdk.Msg                    { return f.msgs }
func (f fakeTx) GetMsgsV2() ([]protov2.Message, error) { return nil, nil }

// TestUnjailBootstrapExempt proves a keyless validator can recover: an
// MsgUnjail-only tx is bootstrap-exempt (so it passes the PQC ante when the
// account has no PQC key), while mixing it with any non-exempt msg is not.
func TestUnjailBootstrapExempt(t *testing.T) {
	cases := []struct {
		name string
		msgs []sdk.Msg
		want bool
	}{
		{"unjail only", []sdk.Msg{&slashingtypes.MsgUnjail{}}, true},
		{"register only", []sdk.Msg{&types.MsgRegisterPQCKeyV2{}}, true},
		{"unjail + register", []sdk.Msg{&slashingtypes.MsgUnjail{}, &types.MsgRegisterPQCKeyV2{}}, true},
		{"unjail + bank send (NOT exempt)", []sdk.Msg{&slashingtypes.MsgUnjail{}, &banktypes.MsgSend{}}, false},
		{"bank send only", []sdk.Msg{&banktypes.MsgSend{}}, false},
		{"empty", nil, false},
	}
	for _, c := range cases {
		if got := txIsRegistrationOnly(fakeTx{msgs: c.msgs}); got != c.want {
			t.Errorf("%s: txIsRegistrationOnly = %v, want %v", c.name, got, c.want)
		}
	}
}
