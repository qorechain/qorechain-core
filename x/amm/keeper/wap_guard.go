package keeper

import (
	"fmt"
	"math/big"

	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

// WAPRangeGuardEnabled reports whether amm-wap-range-guard is on. Wired by the app; unwired means off, and
// EndBlock runs the historical EWMA step.
var WAPRangeGuardEnabled func(ctx sdk.Context) bool

func wapRangeGuardOn(ctx sdk.Context) bool {
	return WAPRangeGuardEnabled != nil && WAPRangeGuardEnabled(ctx)
}

// WAPMaxBits bounds, from amm-wap-range-guard, the integer part of a pool's
// spot price and weighted average that EndBlock will step: both must be below
// 2^WAPMaxBits.
//
// WHY 200. LegacyDec carries at most 315 bits internally, value x 10^18, so a
// decimal stops at about 2^255.2. The EWMA step computes average x 99 first,
// which overflows (and panics, outside any transaction: a chain halt) once the
// average passes about 2^248.6. Through the real handlers the reachable spot
// price was measured at about 2^245 (impact cap 500 bps) and 2^241 (cap 0):
// safe by 3-4 bits, by accident. 2^200 leaves 48 bits of headroom under the
// Mul(99) limit and is still a price ratio of about 1.6e60, far beyond any
// real pair, so no meaningful pool is affected: a pool past it keeps its last
// average and its swaps work as before.
const WAPMaxBits = 200

// wapReserveMaxBits bounds each reserve before it is turned into a decimal:
// LegacyNewDecFromInt panics on an Int at or above about 2^255.2, and Int
// itself allows 256 bits.
const wapReserveMaxBits = 254

var wapMax = math.LegacyNewDecFromInt(math.NewIntFromBigInt(new(big.Int).Lsh(big.NewInt(1), WAPMaxBits)))

// wapInRange reports whether the pool's EWMA step stays inside the decimal
// range: reserves convertible, spot and the stored average below 2^WAPMaxBits.
// The spot is bounded with integer division before any decimal is built.
func wapInRange(p ammtypes.Pool) bool {
	if p.ReserveA.BigInt().BitLen() > wapReserveMaxBits || p.ReserveB.BigInt().BitLen() > wapReserveMaxBits {
		return false
	}
	if p.ReserveB.Quo(p.ReserveA).BigInt().BitLen() > WAPMaxBits {
		return false
	}
	if !p.WeightedAvgPrice.IsNil() && !p.WeightedAvgPrice.LT(wapMax) {
		return false
	}
	return true
}

// refreshPoolWAPGuarded is the EWMA step from amm-wap-range-guard: range
// checked (wapInRange), and under a recover that logs and skips the pool, so
// no value in one pool's record can halt EndBlock. The step writes only at its
// end, so a recovered pool is left unchanged.
func (k Keeper) refreshPoolWAPGuarded(ctx sdk.Context, st storetypes.KVStore, bz []byte) {
	defer func() {
		if r := recover(); r != nil {
			k.logger.Error("amm: pool average price step skipped", "panic", fmt.Sprint(r), "height", ctx.BlockHeight())
		}
	}()
	refreshPoolWAP(st, bz, true)
}
