package types

import (
	"os"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// TestMain gives every test of this package (both the internal and the
// external test package share this binary) the chain's address prefixes before
// any of them runs, and no test changes them afterwards. Validation here
// checks the "qor" prefix, and the SDK's bytes->string address cache ignores
// the prefix, so an address first rendered under the SDK default "cosmos" kept
// that rendering for the rest of the run and the result depended on the test
// order.
func TestMain(m *testing.M) {
	cfg := sdk.GetConfig()
	cfg.SetBech32PrefixForAccount("qor", "qorpub")
	cfg.SetBech32PrefixForValidator("qorvaloper", "qorvaloperpub")
	cfg.SetBech32PrefixForConsensusNode("qorvalcons", "qorvalconspub")
	os.Exit(m.Run())
}
