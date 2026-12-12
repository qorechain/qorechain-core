package stakingtier

import (
	"encoding/json"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// Both public networks have a genesis written before this module existed, so
// their genesis has no section for it. `genesis validate` and a replay from
// that genesis must accept it (the v3.2.4 host build caught the regression).
func TestGenesisWithoutTheModuleSection(t *testing.T) {
	for _, bz := range []json.RawMessage{nil, {}} {
		if err := (AppModuleBasic{}).ValidateGenesis(nil, nil, bz); err != nil {
			t.Fatalf("a genesis without a stakingtier section was refused: %v", err)
		}
	}
	if err := (AppModuleBasic{}).ValidateGenesis(nil, nil, AppModuleBasic{}.DefaultGenesis(nil)); err != nil {
		t.Fatalf("the default genesis was refused: %v", err)
	}
	// InitGenesis with no section must return before touching the keeper: a
	// zero-value module has no keeper, so any write here would panic.
	(AppModule{}).InitGenesis(sdk.Context{}, nil, nil)
	(AppModule{}).InitGenesis(sdk.Context{}, nil, json.RawMessage{})
}
