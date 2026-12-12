package app

import (
	"encoding/json"
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/cosmos/cosmos-sdk/codec"
	clienttypes "github.com/cosmos/ibc-go/v10/modules/core/02-client/types"
	ibcexported "github.com/cosmos/ibc-go/v10/modules/core/exported"
	ibctypes "github.com/cosmos/ibc-go/v10/modules/core/types"
	ibctm "github.com/cosmos/ibc-go/v10/modules/light-clients/07-tendermint"
)

// The v3.2.3 least-privilege steps (module accounts that never
// mint or burn lose those permissions; the IBC client allow
// list drops the "*" wildcard that admitted 09-localhost) ran
// only in the v3.2.3 upgrade handler, so a chain started from this code
// began with the broad grants and allowed_clients ["*"]. A new chain now
// gets the same posture as the upgraded networks three ways:
//   - the permission table in app_config.go carries the reduced grants;
//   - `init` writes allowed_clients ["07-tendermint"] into the default
//     genesis (ApplyLeastPrivilegeGenesis);
//   - InitChain applies both steps to the state the genesis produced
//     (applyLeastPrivilegeAtGenesis), whatever the genesis file says.
// The live networks passed the v3.2.3 handler and never run InitChain again.

// ApplyLeastPrivilegeGenesis narrows the IBC client allow list of a genesis
// app state from the ibc-go default ["*"] to ["07-tendermint"]. A list the
// genesis author has already narrowed or chosen is left as it is.
func ApplyLeastPrivilegeGenesis(cdc codec.JSONCodec, appState map[string]json.RawMessage) error {
	raw, ok := appState[ibcexported.ModuleName]
	if !ok {
		return nil
	}
	var gen ibctypes.GenesisState
	if err := cdc.UnmarshalJSON(raw, &gen); err != nil {
		return fmt.Errorf("unmarshal ibc genesis: %w", err)
	}
	if !pinnableAllowedClients(gen.ClientGenesis.Params.AllowedClients) {
		return nil
	}
	gen.ClientGenesis.Params.AllowedClients = []string{ibctm.ModuleName}
	appState[ibcexported.ModuleName] = cdc.MustMarshalJSON(&gen)
	return nil
}

// pinnableAllowedClients reports whether an allow list is the wildcard the
// v3.2.3 handler replaces.
func pinnableAllowedClients(l []string) bool {
	return len(l) == 1 && l[0] == clienttypes.AllowAllClients
}

// applyLeastPrivilegeAtGenesis runs the v3.2.3 least-privilege steps on the
// state InitChain produced: the three module accounts are created (or
// narrowed, if the genesis file carried them) with the reduced grants, and a
// wildcard IBC client allow list is pinned to 07-tendermint.
func (app *QoreChainApp) applyLeastPrivilegeAtGenesis(ctx sdk.Context) error {
	return app.upgradeV3_2_3StakingVesting(ctx)
}
