package types

import "testing"

// ParseLimitAmountDecimal reads base 10 only; ParseLimitAmount (the reading
// below the switch) is unchanged.
func TestParseLimitAmountDecimal(t *testing.T) {
	for in, want := range map[string]int64{"": 0, "0": 0, "00": 0, "0100": 100, "100": 100, "007": 7} {
		v, err := ParseLimitAmountDecimal(in)
		if err != nil || v.Int64() != want {
			t.Errorf("%q: %v %v, want %d", in, v, err, want)
		}
	}
	for _, in := range []string{"0x10", "0b1", "0o7", "1_000", "-1", "+1", " 1", "1e3"} {
		if _, err := ParseLimitAmountDecimal(in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
	if v, _ := ParseLimitAmount("0100"); v.Int64() != 64 {
		t.Fatalf("the earlier reading changed: %v", v)
	}
}
