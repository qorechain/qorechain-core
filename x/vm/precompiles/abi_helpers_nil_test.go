package precompiles

import (
	"math/big"
	"testing"
)

// An encoder given a nil *big.Int returns an error instead of
// panicking in the ABI packer; non-nil values encode as before.
func TestEncodersRefuseNilBigInt(t *testing.T) {
	one := big.NewInt(1)
	if _, err := EncodeAIRiskScoreOutput(nil, 1); err == nil {
		t.Fatal("nil score encoded")
	}
	if _, err := EncodeAIAnomalyCheckOutput(nil, true); err == nil {
		t.Fatal("nil anomaly score encoded")
	}
	for i := 0; i < 4; i++ {
		args := []*big.Int{one, one, one, one}
		args[i] = nil
		if _, err := EncodeRLConsensusParamsOutput(args[0], args[1], args[2], args[3]); err == nil {
			t.Fatalf("nil argument %d encoded", i)
		}
	}
	if out, err := EncodeRLConsensusParamsOutput(one, one, one, one); err != nil || len(out) != 128 {
		t.Fatalf("non-nil values: %d bytes, %v", len(out), err)
	}
	if out, err := EncodeAIRiskScoreOutput(one, 2); err != nil || len(out) != 64 {
		t.Fatalf("risk score: %d bytes, %v", len(out), err)
	}
	if out, err := EncodeAIAnomalyCheckOutput(one, true); err != nil || len(out) != 64 {
		t.Fatalf("anomaly: %d bytes, %v", len(out), err)
	}
}
