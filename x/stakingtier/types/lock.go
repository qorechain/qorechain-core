package types

import (
	"fmt"
	"time"

	"cosmossdk.io/math"
)

// Lock commits part of an existing delegation to its validator until EndTime.
//
// The lock is recorded in delegation SHARES, not tokens. A slash lowers the
// tokens behind every share of the validator, so a lock shrinks exactly with
// the delegation it covers and never claims more than is there. When a
// redelegation slash removes shares from the delegation itself, the keeper
// caps the locks at what the delegation still holds, oldest lock first.
//
// The module keeps its own clock per lock (StartHeight, StartTime, EndTime):
// x/distribution's DelegatorStartingInfo is reset by every reward withdrawal
// and cannot tell how long stake has been committed.
type Lock struct {
	ID        uint64         `json:"id"`
	Delegator string         `json:"delegator"`
	Validator string         `json:"validator"`
	Shares    math.LegacyDec `json:"shares"`
	Months    uint32         `json:"months"`
	// TierBonusBps is the term's bonus when the lock was made. A later change
	// to the tiers does not alter a commitment already made; the light node
	// and validator bonuses and the ceiling are read at every settlement.
	TierBonusBps uint32 `json:"tier_bonus_bps"`
	StartHeight  int64  `json:"start_height"`
	StartTime    int64  `json:"start_time"`
	EndTime      int64  `json:"end_time"`
	// Accrued is bonus credited to this lock and not yet claimed. UnlockEarly
	// forfeits it.
	Accrued math.Int `json:"accrued"`
	// Released is set when the lock expires before its final period was
	// settled: it no longer restricts the delegation and is removed by the
	// next settlement.
	Released bool `json:"released,omitempty"`
}

// Normalized returns the lock with nil amounts read as zero.
func (l Lock) Normalized() Lock {
	if l.Accrued.IsNil() {
		l.Accrued = math.ZeroInt()
	}
	if l.Shares.IsNil() {
		l.Shares = math.LegacyZeroDec()
	}
	return l
}

// Validate checks a lock's own fields.
func (l Lock) Validate() error {
	l = l.Normalized()
	if l.ID == 0 {
		return fmt.Errorf("lock id must be positive")
	}
	if l.Delegator == "" || l.Validator == "" {
		return fmt.Errorf("lock %d: delegator and validator must be set", l.ID)
	}
	if !l.Shares.IsPositive() {
		return fmt.Errorf("lock %d: shares must be positive", l.ID)
	}
	if !allowedMonths(l.Months) {
		return fmt.Errorf("lock %d: months must be one of %v, got %d", l.ID, AllowedLockMonths, l.Months)
	}
	if l.TierBonusBps > BasisPoints {
		return fmt.Errorf("lock %d: tier_bonus_bps must be at most %d", l.ID, BasisPoints)
	}
	if l.StartTime <= 0 || l.EndTime <= l.StartTime {
		return fmt.Errorf("lock %d: end_time must be after a positive start_time", l.ID)
	}
	if l.Accrued.IsNegative() {
		return fmt.Errorf("lock %d: accrued must be non-negative", l.ID)
	}
	return nil
}

// LockEnd is when a lock of months made at start expired before the
// stakingtier-lockend-clamped switch: the same day and time, months calendar
// months later, in UTC, computed with time.AddDate. When that day does not
// exist in the target month, AddDate rolls into the following month (January
// 31 plus one month is March 3, or March 2 in a leap year), so such a lock
// ends up to three days late. Kept unchanged: locks made
// before the switch keep the end they were given. Deterministic for a given
// block time.
func LockEnd(start time.Time, months uint32) time.Time {
	return start.UTC().AddDate(0, int(months), 0)
}

// LockEndClamped is when a lock of months made at start expires from the
// stakingtier-lockend-clamped switch on: the same day and
// time, months calendar months later, in UTC, or the last day of the target
// month when that day does not exist in it. January 31 plus one month is
// February 28 (29 in a leap year); the end never rolls into the following
// month. Where the day exists it equals LockEnd. Deterministic for a given
// block time.
func LockEndClamped(start time.Time, months uint32) time.Time {
	s := start.UTC()
	y, m, d := s.Date()
	// Day 0 of the month after the target is the target month's last day.
	last := time.Date(y, m+time.Month(months)+1, 0, 0, 0, 0, 0, time.UTC).Day()
	if d > last {
		d = last
	}
	return time.Date(y, m+time.Month(months), d, s.Hour(), s.Minute(), s.Second(), s.Nanosecond(), time.UTC)
}

// LockEndAccepted reports whether endTime is a valid end for a lock of months
// that started at startTime (unix seconds): the end LockEnd gives (every lock
// made before stakingtier-lockend-clamped) or the end LockEndClamped gives
// (every lock made after it). The two differ only for a start day that does
// not exist in the target month. A genesis export carries locks of both kinds
// and must validate.
func LockEndAccepted(startTime int64, months uint32, endTime int64) bool {
	start := time.Unix(startTime, 0)
	return endTime == LockEnd(start, months).Unix() || endTime == LockEndClamped(start, months).Unix()
}

// Claimable is a credit owed to an address outside its open locks.
type Claimable struct {
	Address string   `json:"address"`
	Amount  math.Int `json:"amount"`
}
