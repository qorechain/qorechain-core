package types

import (
	"bytes"
	"strings"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// The SVM window messages (new in v3.2.9) refuse a
// non-canonical (upper-case bech32) sender.
func TestSVMWindowMsgsRefuseNonCanonicalSender(t *testing.T) {
	acc := sdk.AccAddress(bytes.Repeat([]byte{5}, 20)).String()
	up := strings.ToUpper(acc)
	for name, m := range map[string]sdk.HasValidateBasic{
		"open":  &MsgOpenSVMWindow{Sender: up},
		"close": &MsgCloseSVMWindow{Sender: up},
	} {
		if err := m.ValidateBasic(); err == nil || !strings.Contains(err.Error(), "canonical") {
			t.Errorf("%s: upper-case sender not refused as non-canonical: %v", name, err)
		}
	}
	if err := (&MsgCloseSVMWindow{Sender: acc}).ValidateBasic(); err != nil {
		t.Errorf("canonical close refused: %v", err)
	}
}
