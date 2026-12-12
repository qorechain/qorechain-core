package keeper

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/stakingtier/types"
)

// InitGenesis writes the module state. It runs at InitChain on a chain whose
// genesis carries a "stakingtier" entry, and from the v3.2.4 upgrade handler
// with the default state on a chain that upgrades into the module. A pool
// without a clock starts it at this block.
func (k Keeper) InitGenesis(ctx sdk.Context, gs types.GenesisState) {
	if err := gs.Validate(); err != nil {
		panic(fmt.Sprintf("stakingtier genesis: %v", err))
	}
	if err := k.SetParams(ctx, gs.Params); err != nil {
		panic(fmt.Sprintf("stakingtier genesis params: %v", err))
	}
	pool := gs.Pool.Normalized()
	if pool.LastSettleTime == 0 {
		pool.LastSettleTime = ctx.BlockTime().Unix()
		pool.LastSettleHeight = ctx.BlockHeight()
	}
	if err := k.setPool(ctx, pool); err != nil {
		panic(fmt.Sprintf("stakingtier genesis pool: %v", err))
	}
	k.setNextLockID(ctx, gs.NextLockID)
	for _, l := range gs.Locks {
		if err := k.insertLock(ctx, l.Normalized()); err != nil {
			panic(fmt.Sprintf("stakingtier genesis lock %d: %v", l.ID, err))
		}
	}
	for _, c := range gs.Claimable {
		addr, err := sdk.AccAddressFromBech32(c.Address)
		if err != nil {
			panic(fmt.Sprintf("stakingtier genesis claimable %s: %v", c.Address, err))
		}
		k.setClaimable(ctx, addr, c.Amount)
	}
	// A settlement that was running over several blocks at export
	// (stakingtier-settle-work-bound) continues where it stopped.
	if gs.SettleRound != nil {
		if err := k.setSettleRound(ctx, *gs.SettleRound); err != nil {
			panic(fmt.Sprintf("stakingtier genesis settle round: %v", err))
		}
		for _, p := range gs.SettlePending {
			if p.LockID != 0 {
				k.setPending(ctx, types.SettlePendingLockKey(p.LockID), p.Owed)
				continue
			}
			op, err := sdk.AccAddressFromBech32(p.Operator)
			if err != nil {
				panic(fmt.Sprintf("stakingtier genesis settle pending %s: %v", p.Operator, err))
			}
			k.setPending(ctx, types.SettlePendingOperatorKey(op), p.Owed)
		}
	}
	// Everything owed must be in the module account. Bank's genesis has run.
	if pool.Outstanding.IsPositive() {
		if bal := k.ModuleBalance(ctx); pool.Outstanding.GT(bal) {
			panic(fmt.Sprintf("stakingtier genesis: outstanding %s exceeds the module balance %s", pool.Outstanding, bal))
		}
	}
}

// ExportGenesis exports the module state.
func (k Keeper) ExportGenesis(ctx sdk.Context) *types.GenesisState {
	locks := k.AllLocks(ctx)
	if locks == nil {
		locks = []types.Lock{}
	}
	claimable := k.allClaimable(ctx)
	if claimable == nil {
		claimable = []types.Claimable{}
	}
	gs := &types.GenesisState{
		Params:     k.GetParams(ctx),
		Pool:       k.GetPool(ctx),
		NextLockID: k.nextLockID(ctx),
		Locks:      locks,
		Claimable:  claimable,
	}
	if r, ok := k.GetSettleRound(ctx); ok {
		gs.SettleRound = &r
		gs.SettlePending = k.settlePendingEntries(ctx)
	}
	return gs
}
