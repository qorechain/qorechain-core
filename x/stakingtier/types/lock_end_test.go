package types

import (
	"testing"
	"time"
)

func utc(y int, m time.Month, d, hh, mm, ss int) time.Time {
	return time.Date(y, m, d, hh, mm, ss, 0, time.UTC)
}

// LockEnd (time.AddDate) rolls a start day that does not exist
// in the target month into the following month; LockEndClamped ends on the
// target month's last day instead.
func TestLockEndClamped(t *testing.T) {
	cases := []struct {
		name    string
		start   time.Time
		months  uint32
		clamped time.Time
		old     time.Time // what LockEnd gives (unchanged, pre-switch locks)
	}{
		// Jan 29-31 plus one month, common year (2027) and leap year (2028).
		{"2027-01-29 +1", utc(2027, 1, 29, 0, 0, 0), 1, utc(2027, 2, 28, 0, 0, 0), utc(2027, 3, 1, 0, 0, 0)},
		{"2027-01-30 +1", utc(2027, 1, 30, 0, 0, 0), 1, utc(2027, 2, 28, 0, 0, 0), utc(2027, 3, 2, 0, 0, 0)},
		{"2027-01-31 +1", utc(2027, 1, 31, 0, 0, 0), 1, utc(2027, 2, 28, 0, 0, 0), utc(2027, 3, 3, 0, 0, 0)},
		{"2028-01-29 +1 leap", utc(2028, 1, 29, 0, 0, 0), 1, utc(2028, 2, 29, 0, 0, 0), utc(2028, 2, 29, 0, 0, 0)},
		{"2028-01-30 +1 leap", utc(2028, 1, 30, 0, 0, 0), 1, utc(2028, 2, 29, 0, 0, 0), utc(2028, 3, 1, 0, 0, 0)},
		{"2028-01-31 +1 leap", utc(2028, 1, 31, 0, 0, 0), 1, utc(2028, 2, 29, 0, 0, 0), utc(2028, 3, 2, 0, 0, 0)},
		// Lock terms (3, 6, 12) from the report and the triage.
		{"2027-01-31 +3", utc(2027, 1, 31, 0, 0, 0), 3, utc(2027, 4, 30, 0, 0, 0), utc(2027, 5, 1, 0, 0, 0)},
		{"2026-08-31 +6", utc(2026, 8, 31, 0, 0, 0), 6, utc(2027, 2, 28, 0, 0, 0), utc(2027, 3, 3, 0, 0, 0)},
		{"2027-08-31 +6 leap", utc(2027, 8, 31, 0, 0, 0), 6, utc(2028, 2, 29, 0, 0, 0), utc(2028, 3, 2, 0, 0, 0)},
		{"2027-08-29 +6 leap, day exists", utc(2027, 8, 29, 0, 0, 0), 6, utc(2028, 2, 29, 0, 0, 0), utc(2028, 2, 29, 0, 0, 0)},
		{"2028-02-29 +12", utc(2028, 2, 29, 0, 0, 0), 12, utc(2029, 2, 28, 0, 0, 0), utc(2029, 3, 1, 0, 0, 0)},
		{"2027-02-28 +12 into leap", utc(2027, 2, 28, 0, 0, 0), 12, utc(2028, 2, 28, 0, 0, 0), utc(2028, 2, 28, 0, 0, 0)},
		{"2027-03-31 +6", utc(2027, 3, 31, 0, 0, 0), 6, utc(2027, 9, 30, 0, 0, 0), utc(2027, 10, 1, 0, 0, 0)},
		{"2026-11-30 +3", utc(2026, 11, 30, 0, 0, 0), 3, utc(2027, 2, 28, 0, 0, 0), utc(2027, 3, 2, 0, 0, 0)},
		{"2026-11-28 +3", utc(2026, 11, 28, 0, 0, 0), 3, utc(2027, 2, 28, 0, 0, 0), utc(2027, 2, 28, 0, 0, 0)},
		{"2026-11-29 +3", utc(2026, 11, 29, 0, 0, 0), 3, utc(2027, 2, 28, 0, 0, 0), utc(2027, 3, 1, 0, 0, 0)},
		{"2026-12-31 +3 (year roll, day exists)", utc(2026, 12, 31, 0, 0, 0), 3, utc(2027, 3, 31, 0, 0, 0), utc(2027, 3, 31, 0, 0, 0)},
		{"2026-10-31 +3 exact", utc(2026, 10, 31, 0, 0, 0), 3, utc(2027, 1, 31, 0, 0, 0), utc(2027, 1, 31, 0, 0, 0)},
		{"2026-11-18 +3 exact", utc(2026, 11, 18, 0, 0, 0), 3, utc(2027, 2, 18, 0, 0, 0), utc(2027, 2, 18, 0, 0, 0)},
		{"2026-05-31 +12", utc(2026, 5, 31, 0, 0, 0), 12, utc(2027, 5, 31, 0, 0, 0), utc(2027, 5, 31, 0, 0, 0)},
		// The time of day is kept, clamped or not.
		{"2026-08-31 23:59:59 +6", utc(2026, 8, 31, 23, 59, 59), 6, utc(2027, 2, 28, 23, 59, 59), utc(2027, 3, 3, 23, 59, 59)},
		{"2027-05-31 13:45:07 +3", utc(2027, 5, 31, 13, 45, 7), 3, utc(2027, 8, 31, 13, 45, 7), utc(2027, 8, 31, 13, 45, 7)},
	}
	for _, c := range cases {
		if got := LockEndClamped(c.start, c.months); !got.Equal(c.clamped) {
			t.Errorf("%s: LockEndClamped = %s, want %s", c.name, got, c.clamped)
		}
		if got := LockEnd(c.start, c.months); !got.Equal(c.old) {
			t.Errorf("%s: LockEnd = %s, want %s (the pre-switch formula must not change)", c.name, got, c.old)
		}
	}
}

// A block time given in another zone ends at the same instant as in UTC.
func TestLockEndClampedZone(t *testing.T) {
	zone := time.FixedZone("UTC+9", 9*3600)
	// 2026-09-01 05:00 in UTC+9 is 2026-08-31 20:00 UTC.
	start := time.Date(2026, 9, 1, 5, 0, 0, 0, zone)
	if got, want := LockEndClamped(start, 6), utc(2027, 2, 28, 20, 0, 0); !got.Equal(want) || got.Location() != time.UTC {
		t.Fatalf("LockEndClamped = %s, want %s in UTC", got, want)
	}
}

// Over every start day of 2026-2033 (two leap years) and every term from 1 to
// 12 months: the clamped end is in the target month, on the start day or the
// month's last day, never after LockEnd and at most three days before it, and
// equal to LockEnd whenever the start day exists in the target month.
func TestLockEndClampedProperties(t *testing.T) {
	for s := utc(2026, 1, 1, 7, 30, 0); s.Year() < 2034; s = s.AddDate(0, 0, 1) {
		for months := uint32(1); months <= 12; months++ {
			c, o := LockEndClamped(s, months), LockEnd(s, months)
			tm := time.Month((int(s.Month())-1+int(months))%12 + 1)
			ty := s.Year() + (int(s.Month())-1+int(months))/12
			if c.Month() != tm || c.Year() != ty {
				t.Fatalf("%s +%d: %s is not in %d-%02d", s, months, c, ty, tm)
			}
			last := time.Date(ty, tm+1, 0, 0, 0, 0, 0, time.UTC).Day()
			if want := min(s.Day(), last); c.Day() != want {
				t.Fatalf("%s +%d: day %d, want %d", s, months, c.Day(), want)
			}
			if c.Hour() != 7 || c.Minute() != 30 {
				t.Fatalf("%s +%d: time of day lost: %s", s, months, c)
			}
			if s.Day() <= last && !c.Equal(o) {
				t.Fatalf("%s +%d: clamped %s differs from LockEnd %s although the day exists", s, months, c, o)
			}
			if c.After(o) || o.Sub(c) > 3*24*time.Hour {
				t.Fatalf("%s +%d: clamped %s, LockEnd %s", s, months, c, o)
			}
			if !LockEndAccepted(s.Unix(), months, c.Unix()) || !LockEndAccepted(s.Unix(), months, o.Unix()) {
				t.Fatalf("%s +%d: an end of either formula must be accepted", s, months)
			}
		}
	}
}

func TestLockEndAccepted(t *testing.T) {
	start := utc(2026, 8, 31, 12, 0, 0).Unix()
	for _, c := range []struct {
		end  int64
		want bool
	}{
		{utc(2027, 3, 3, 12, 0, 0).Unix(), true},  // LockEnd (a lock made before the switch)
		{utc(2027, 2, 28, 12, 0, 0).Unix(), true}, // LockEndClamped (after it)
		{utc(2027, 3, 1, 12, 0, 0).Unix(), false}, // between the two
		{utc(2027, 3, 2, 12, 0, 0).Unix(), false},
		{utc(2027, 3, 3, 12, 0, 0).Unix() + 1, false},
		{utc(2027, 2, 28, 12, 0, 0).Unix() - 1, false},
	} {
		if got := LockEndAccepted(start, 6, c.end); got != c.want {
			t.Errorf("end %s: accepted=%v, want %v", time.Unix(c.end, 0).UTC(), got, c.want)
		}
	}
}

// Genesis validation accepts a lock whose end
// is either formula's and refuses any other end.
func TestGenesisLockEndEitherFormula(t *testing.T) {
	start := utc(2026, 8, 31, 9, 0, 0)
	for name, c := range map[string]struct {
		end int64
		ok  bool
	}{
		"pre-switch end (LockEnd)":         {LockEnd(start, 6).Unix(), true},
		"post-switch end (LockEndClamped)": {LockEndClamped(start, 6).Unix(), true},
		"one second off":                   {LockEndClamped(start, 6).Unix() + 1, false},
		"a day between the two":            {LockEndClamped(start, 6).Unix() + 86400, false},
	} {
		g := testGenesis(t)
		g.Locks[0].StartTime = start.Unix()
		g.Locks[0].EndTime = c.end
		err := g.Validate()
		if c.ok && err != nil {
			t.Errorf("%s: refused: %v", name, err)
		}
		if !c.ok && err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
