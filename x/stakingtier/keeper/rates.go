package keeper

import (
	"cosmossdk.io/math"

	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/qorechain/qorechain-core/x/stakingtier/types"
)

// The rate rules of a settlement, shared by SettleEpochBonus and the queries
// so a query states the rate the next settlement pays and cannot drift from
// it. Pure functions of their inputs: they run in consensus.

// validatorBonusRate is the validator bonus on an active validator's
// self-bond at the gross base: validator_bonus_bps cut to the room left under
// max_total_apy_bps (settlement step 3).
func validatorBonusRate(p types.Params, grossBase math.LegacyDec) math.LegacyDec {
	return types.CappedBonusBps(p.ValidatorBonusBps, grossBase, p.MaxTotalAPYBps)
}

// lockBaseRate is the base a lock's bonus is capped against (settlement step
// 4): a delegator's base is net of the validator's commission; an operator's
// own self-bond earns the gross base, plus the validator bonus it already
// takes from the ceiling when hasValidatorPart.
func lockBaseRate(grossBase math.LegacyDec, v *stakingtypes.Validator, selfBond bool,
	validatorPart math.LegacyDec, hasValidatorPart bool,
) math.LegacyDec {
	if !selfBond {
		return types.NetOfCommission(grossBase, v.Commission.Rate)
	}
	if hasValidatorPart {
		return grossBase.Add(validatorPart)
	}
	return grossBase
}

// lockBonusRate is the bonus a lock earns: its term's bonus plus the light
// node bonus when the holder qualifies, cut to the room left under
// max_total_apy_bps above lockBase (settlement step 4).
func lockBonusRate(p types.Params, tierBps uint32, lightNode bool, lockBase math.LegacyDec) math.LegacyDec {
	return types.CappedBonusBps(types.LockBonusBps(p, tierBps, lightNode, false), lockBase, p.MaxTotalAPYBps)
}
