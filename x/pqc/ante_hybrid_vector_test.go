package pqc

import (
	"encoding/hex"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/cosmos/gogoproto/proto"
	gogoany "github.com/cosmos/gogoproto/types/any"
)

// canonicalB0Hex is the chain's B0 (TxBody-without-PQC-ext) for the shared
// cross-implementation fixture below. The public SDK has a matching test
// (packages/ts: hybrid-b0-vector) that must produce this exact hex, proving the
// chain (gogoproto) and SDK (ts-proto) agree byte-for-byte on what the PQC key
// signs. Verified equal 2026-06-23. If this ever changes, hybrid txs from the
// SDK stop verifying — update BOTH sides together.
const canonicalB0Hex = "0a89010a1c2f636f736d6f732e62616e6b2e763162657461312e4d736753656e6412690a2a716f7231717171717171717171717171717171717171717171717171717171717171717170396a376432122a716f72317777777777777777777777777777777777777777777777777777777777777777667a306a78351a0f0a0475716f721207313233343536371214716f7265636861696e2d73646b2d766563746f72"

// TestCanonicalB0Vector pins the chain's B0 encoding for the shared SDK fixture
// so any change to how the body is serialized (which would break SDK-signed
// hybrid txs) fails CI.
func TestCanonicalB0Vector(t *testing.T) {
	msg := &banktypes.MsgSend{
		FromAddress: "qor1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqp9j7d2",
		ToAddress:   "qor1wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwfz0jx5",
		Amount:      sdk.NewCoins(sdk.NewInt64Coin("uqor", 1234567)),
	}
	msgAny, err := gogoany.NewAnyWithCacheWithValue(msg)
	if err != nil {
		t.Fatalf("pack MsgSend: %v", err)
	}
	body := &txtypes.TxBody{
		Messages: []*gogoany.Any{msgAny},
		Memo:     "qorechain-sdk-vector",
	}
	b0, err := proto.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if got := hex.EncodeToString(b0); got != canonicalB0Hex {
		t.Fatalf("B0 vector drifted — SDK-signed hybrid txs would break.\n got=%s\nwant=%s", got, canonicalB0Hex)
	}
}
