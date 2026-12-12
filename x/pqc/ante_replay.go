package pqc

import (
	"encoding/binary"
	"fmt"
	"math"
	"time"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
)

// PQCReplayGuard is an AnteHandler decorator that provides anti-replay
// protection for PQC-signed transactions. It extracts a timestamp embedded in
// the transaction's PQC extension options and rejects the transaction if the
// timestamp drifts more than maxTimeDrift from the current block time.
//
// Backward-compatible: transactions without a PQC timestamp extension are
// passed through without modification.
type PQCReplayGuard struct {
	maxTimeDrift time.Duration
}

// NewPQCReplayGuard creates a new anti-replay guard with the specified maximum
// allowed time drift between the transaction timestamp and the block time.
// The recommended default is 5 minutes.
func NewPQCReplayGuard(maxDrift time.Duration) PQCReplayGuard {
	return PQCReplayGuard{
		maxTimeDrift: maxDrift,
	}
}

// DefaultPQCReplayGuard creates a PQCReplayGuard with the default 5-minute
// drift tolerance.
func DefaultPQCReplayGuard() PQCReplayGuard {
	return NewPQCReplayGuard(5 * time.Minute)
}

// pqcTimestampExtensionTypeURL is the type URL used for PQC replay-guard
// timestamp extensions embedded in transaction extension options.
const pqcTimestampExtensionTypeURL = "/qorechain.pqc.v1.PQCTimestampExtension"

// AnteHandle implements the sdk.AnteDecorator interface. It inspects the
// transaction for a PQC timestamp extension and validates that the embedded
// timestamp is within the acceptable drift window relative to the block time.
func (g PQCReplayGuard) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	if simulate {
		return next(ctx, tx, simulate)
	}

	// Attempt to extract the PQC timestamp from transaction extension options.
	txTimestamp, found := extractPQCTimestamp(tx)
	if !found {
		// No PQC timestamp extension present — pass through for backward compatibility.
		return next(ctx, tx, simulate)
	}

	blockTime := ctx.BlockTime()

	// Compute the absolute drift between the tx timestamp and block time.
	drift := blockTime.Sub(txTimestamp)
	if drift < 0 {
		drift = -drift
	}

	if drift > g.maxTimeDrift {
		return ctx, fmt.Errorf(
			"pqc replay guard: transaction timestamp drift %s exceeds maximum allowed %s (block_time=%s, tx_time=%s)",
			drift, g.maxTimeDrift, blockTime.Format(time.RFC3339), txTimestamp.Format(time.RFC3339),
		)
	}

	// Emit an event for observability.
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"pqc_replay_guard",
		sdk.NewAttribute("tx_timestamp", txTimestamp.Format(time.RFC3339)),
		sdk.NewAttribute("drift_ms", fmt.Sprintf("%d", drift.Milliseconds())),
		sdk.NewAttribute("status", "ok"),
	))

	return next(ctx, tx, simulate)
}

// extractPQCTimestamp attempts to extract a PQC timestamp from the
// transaction's extension options. The timestamp is stored as an 8-byte
// big-endian Unix timestamp (seconds) in the extension value field.
//
// Returns the parsed timestamp and true if found, or zero-time and false
// if no PQC timestamp extension is present.
func extractPQCTimestamp(tx sdk.Tx) (time.Time, bool) {
	extTx, ok := tx.(ante.HasExtensionOptionsTx)
	if !ok {
		return time.Time{}, false
	}

	// SECURITY: Only extract timestamps from critical (signed) extensions.
	// Non-critical extensions are unsigned and can be modified by relayers.
	for _, opt := range extTx.GetExtensionOptions() {
		if opt.GetTypeUrl() == pqcTimestampExtensionTypeURL {
			val := opt.GetValue()
			if len(val) >= 8 {
				unixSec := binary.BigEndian.Uint64(val[:8])
				// Sanity check: reject timestamps obviously out of range
				// (before 2020-01-01 or overflowing int64).
				if unixSec < 1577836800 || unixSec > uint64(math.MaxInt64) {
					return time.Time{}, false
				}
				return time.Unix(int64(unixSec), 0), true
			}
		}
	}

	return time.Time{}, false
}
