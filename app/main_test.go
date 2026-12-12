package app

import (
	"os"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// TestMain gives the whole package the address prefixes the binary sets in
// cmd/qorechaind before anything runs, and no test changes them afterwards.
//
// The prefixes are process-wide (sdk.Config) and so is the SDK's
// bytes->string address cache, which ignores the prefix. When some tests
// switched them on and others relied on the switch having happened (or not),
// the result depended on the test order: an address stringified under one
// prefix was served from the cache under the other, and keepers built with the
// "qor" codec could not read accounts written under "cosmos". Every test in
// this package now sees the chain's real addressing.
func TestMain(m *testing.M) {
	setQoreChainBech32Prefixes()
	os.Exit(m.Run())
}

func setQoreChainBech32Prefixes() {
	cfg := sdk.GetConfig()
	cfg.SetBech32PrefixForAccount("qor", "qorpub")
	cfg.SetBech32PrefixForValidator("qorvaloper", "qorvaloperpub")
	cfg.SetBech32PrefixForConsensusNode("qorvalcons", "qorvalconspub")
}
