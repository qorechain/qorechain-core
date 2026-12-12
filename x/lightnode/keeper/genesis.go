package keeper

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// InitGenesis initializes the lightnode module state from genesis.
func (k Keeper) InitGenesis(ctx sdk.Context, gs types.GenesisState) {
	if err := k.SetParams(ctx, gs.Params); err != nil {
		panic(fmt.Sprintf("failed to set lightnode params: %v", err))
	}

	for _, node := range gs.LightNodes {
		if err := k.setLightNode(ctx, node); err != nil {
			panic(fmt.Sprintf("failed to store light node %s: %v", node.Address, err))
		}
	}

	if err := k.SetStats(ctx, gs.Stats); err != nil {
		panic(fmt.Sprintf("failed to set lightnode stats: %v", err))
	}

	// Only a genesis that carries the record writes it. The genuine genesis of
	// a network that upgrades into this binary has none, and writing one at
	// height 0 would create a store key the network's history never had.
	if gs.RewardPool != nil {
		if err := k.SetRewardPool(ctx, *gs.RewardPool); err != nil {
			panic(fmt.Sprintf("failed to set lightnode reward pool: %v", err))
		}
		// The pool's parts are all carved out of the module
		// balance, so they cannot add up to more than it. Bank's genesis has
		// already run, so the balance is known here. Only at chain start.
		pool := gs.RewardPool.Normalized()
		if pool.Initialized {
			committed := pool.Reserved.Add(pool.Payable).Add(pool.Outstanding)
			if balance := k.ModuleBalance(ctx); committed.GT(balance) {
				panic(fmt.Sprintf("lightnode genesis: reward pool reserved+payable+outstanding %s exceeds the module balance %s",
					committed, balance))
			}
		}
	}
}

// ExportGenesis exports the lightnode module state to genesis.
func (k Keeper) ExportGenesis(ctx sdk.Context) *types.GenesisState {
	return &types.GenesisState{
		Params:     k.GetParams(ctx),
		LightNodes: k.GetAllLightNodes(ctx),
		Stats:      k.GetStats(ctx),
		RewardPool: k.storedRewardPool(ctx),
	}
}
