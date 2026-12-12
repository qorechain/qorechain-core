package genesisvalidate_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	abstractaccounttypes "github.com/qorechain/qorechain-core/x/abstractaccount/types"
	babylontypes "github.com/qorechain/qorechain-core/x/babylon/types"
	burntypes "github.com/qorechain/qorechain-core/x/burn/types"
	inflationtypes "github.com/qorechain/qorechain-core/x/inflation/types"
	lightnodetypes "github.com/qorechain/qorechain-core/x/lightnode/types"
	multilayertypes "github.com/qorechain/qorechain-core/x/multilayer/types"
	rlconsensustypes "github.com/qorechain/qorechain-core/x/rlconsensus/types"
	stakingtiertypes "github.com/qorechain/qorechain-core/x/stakingtier/types"
	xqoretypes "github.com/qorechain/qorechain-core/x/xqore/types"
)

type validator interface{ Validate() error }

// TestRealGenesisFilesStillValidate runs the tightened genesis validation on
// every file named in QORE_GENESIS_FILES (comma-separated paths to a genesis
// file or a `qorechaind export`), for instance the published genesis files of
// both networks and an export of each. A module absent from a file is
// skipped, as InitChain skips it. Without the variable the test is skipped.
func TestRealGenesisFilesStillValidate(t *testing.T) {
	files := os.Getenv("QORE_GENESIS_FILES")
	if files == "" {
		t.Skip("QORE_GENESIS_FILES not set")
	}
	modules := map[string]func() validator{
		"burn":            func() validator { return &burntypes.GenesisState{} },
		"lightnode":       func() validator { return &lightnodetypes.GenesisState{} },
		"xqore":           func() validator { return &xqoretypes.GenesisState{} },
		"inflation":       func() validator { return &inflationtypes.GenesisState{} },
		"abstractaccount": func() validator { return &abstractaccounttypes.GenesisState{} },
		"rlconsensus":     func() validator { return &rlconsensustypes.GenesisState{} },
		"babylon":         func() validator { return &babylontypes.GenesisState{} },
		// Stakingtier (lock end time, settle round) and
		// multilayer (anchor replay guard) were tightened too. Neither is in a
		// published genesis file (stakingtier arrived with the v3.2.4 upgrade),
		// so run this on a fresh `qorechaind export` of each network before
		// the release.
		"stakingtier": func() validator { return &stakingtiertypes.GenesisState{} },
		"multilayer":  func() validator { return &multilayertypes.GenesisState{} },
	}
	for _, path := range strings.Split(files, ",") {
		bz, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			ChainID  string                     `json:"chain_id"`
			AppState map[string]json.RawMessage `json:"app_state"`
		}
		if err := json.Unmarshal(bz, &doc); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		for name, mk := range modules {
			raw, ok := doc.AppState[name]
			if !ok {
				t.Logf("%s (%s): %s absent", path, doc.ChainID, name)
				continue
			}
			gs := mk()
			if err := json.Unmarshal(raw, gs); err != nil {
				t.Fatalf("%s (%s): %s: decode: %v", path, doc.ChainID, name, err)
			}
			if err := gs.Validate(); err != nil {
				t.Errorf("%s (%s): %s: %v", path, doc.ChainID, name, err)
				continue
			}
			t.Logf("%s (%s): %s ok", path, doc.ChainID, name)
		}
	}
}
