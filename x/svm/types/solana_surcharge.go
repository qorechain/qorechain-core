package types

import (
	"encoding/binary"
	"math/bits"

	sdkmath "cosmossdk.io/math"
)

// svm-solana-carrier-surcharge (v3.2.9): the carrier of a Solana transaction
// costing more than its base fee is paid by the Solana fee payer, by
// consensus, from the gas the carrier actually used.
const (
	// SolanaMaxCarrierGas bounds the gas limit of a carrier with the
	// surcharge (5 QOR at 0.1 uqor per gas): what a relayer can ever make a
	// fee payer put up.
	SolanaMaxCarrierGas uint64 = 50_000_000
	// SolanaSurchargeMarginGas is the fixed part of the margin a relayer may
	// plan above the gas a transaction used.
	SolanaSurchargeMarginGas uint64 = 50_000
)

// SolanaHoldPrefix records, from admission to execution, what the fee payer
// of a Solana transaction put up toward its carrier:
// 0x5C | signature(64) -> EncodeSolanaHold. (0x20/0x21 are custody keys and
// the status cache, 0x30/0x31 and 0x5A/0x5B the loader branch, 0x60/0x61 the
// RPC owner index.)
var SolanaHoldPrefix = []byte{0x5C}

// SolanaHoldKey is the hold record key of a Solana signature.
func SolanaHoldKey(sig [64]byte) []byte {
	return append(append(make([]byte, 0, 65), SolanaHoldPrefix...), sig[:]...)
}

// SolanaHold is what a fee payer put up at admission (uqor) and what its
// Solana fee already paid (uqor), and who it is: Acts (the account), Window
// (its bank account when it signs through an SVM window, else empty).
type SolanaHold struct {
	Hold, Base uint64
	// AnteGas is the carrier gas consumed when the hold was taken (end of
	// the Solana admission): settlement prices this plus what the Solana
	// message itself used, never another message's gas.
	AnteGas uint64
	Acts    [32]byte
	Window  []byte
}

// EncodeSolanaHold: hold(8) | base(8) | anteGas(8) | acts(32) | window bytes.
func EncodeSolanaHold(h SolanaHold) []byte {
	out := make([]byte, 56, 56+len(h.Window))
	binary.BigEndian.PutUint64(out[0:8], h.Hold)
	binary.BigEndian.PutUint64(out[8:16], h.Base)
	binary.BigEndian.PutUint64(out[16:24], h.AnteGas)
	copy(out[24:56], h.Acts[:])
	return append(out, h.Window...)
}

// DecodeSolanaHold is the inverse of EncodeSolanaHold.
func DecodeSolanaHold(bz []byte) (SolanaHold, bool) {
	if len(bz) < 56 {
		return SolanaHold{}, false
	}
	h := SolanaHold{Hold: binary.BigEndian.Uint64(bz[0:8]), Base: binary.BigEndian.Uint64(bz[8:16]),
		AnteGas: binary.BigEndian.Uint64(bz[16:24])}
	copy(h.Acts[:], bz[24:56])
	if len(bz) > 56 {
		h.Window = append([]byte(nil), bz[56:]...)
	}
	return h, true
}

// SolanaSurchargeGas is the carrier gas a fee payer is charged for after a
// successful execution: the carrier's gas limit, but never more than 5/4 of
// the gas the carrier actually used plus SolanaSurchargeMarginGas. An honest
// relayer plans 110% of the simulated gas plus the overhead, well inside
// that; a relayer that sets a higher limit pays the excess itself.
func SolanaSurchargeGas(limit, used uint64) uint64 {
	c := used + used/4
	if c < used {
		c = ^uint64(0)
	}
	if c+SolanaSurchargeMarginGas < c {
		c = ^uint64(0)
	} else {
		c += SolanaSurchargeMarginGas
	}
	if limit < c {
		return limit
	}
	return c
}

// GasFeeUqor is ceil(gas x rate) in uqor (0 for a non-positive rate,
// saturated).
func GasFeeUqor(gas uint64, rate sdkmath.LegacyDec) uint64 {
	if rate.IsNil() || !rate.IsPositive() {
		return 0
	}
	f := rate.MulInt(sdkmath.NewIntFromUint64(gas)).Ceil().TruncateInt()
	if !f.IsUint64() {
		return ^uint64(0)
	}
	return f.Uint64()
}

// SolanaSurchargeSettle splits a hold after a successful execution: what the
// fee payer owes the relayer beyond its base (due) and what goes back to it
// (refund). due = min(hold, ceil(SolanaSurchargeGas(limit, used) x rate) - base).
func SolanaSurchargeSettle(h SolanaHold, limit, used uint64, rate sdkmath.LegacyDec) (due, refund uint64) {
	charge := GasFeeUqor(SolanaSurchargeGas(limit, used), rate)
	if charge > h.Base {
		due = charge - h.Base
	}
	if due > h.Hold {
		due = h.Hold
	}
	return due, h.Hold - due
}

// LamportsOfUqor is uqor x LamportsPerUqor, saturated.
func LamportsOfUqor(uqor uint64) uint64 {
	hi, lo := bits.Mul64(uqor, LamportsPerUqor)
	if hi != 0 {
		return ^uint64(0)
	}
	return lo
}

// SolanaSignedCarrierCharge is what the fee payer of a Solana transaction pays
// under svm-solana-signed-carrier-bound, in lamports: the base fee when its
// carrier needs no more (needUqor: the carrier's fee), else the carrier's
// need, which may not exceed the fee the payer signed (signed = base fee + prioritization fee, lamports).
// The comparison is in whole uqor as feeUqor converts lamports (the relayer
// receives feeUqor(charge)), so feeUqor(charge) >= needUqor whenever ok. ok is
// false when the carrier needs more than the payer signed.
func SolanaSignedCarrierCharge(base, signed, needUqor uint64, feeUqor func(lamports uint64) uint64) (charge uint64, ok bool) {
	need := LamportsOfUqor(needUqor)
	if need <= base {
		return base, true
	}
	if signed < base || feeUqor(signed) < needUqor {
		return 0, false
	}
	if need < signed {
		return need, true
	}
	return signed, true
}
