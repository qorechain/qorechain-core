package types

import (
	"encoding/json"
	"reflect"
	"testing"
)

func sampleTxRecord() SVMTxRecord {
	k := func(b byte) string { return Base58Encode([32]byte{b, 1}) }
	return SVMTxRecord{
		Signature: "sig", Slot: 1234567, Seq: 99, BlockTime: 1_800_000_000, Sender: k(1), ProgramID: k(3),
		Accounts: []string{k(1), k(2), k(3), k(4)}, Success: true, ComputeUnits: 150,
		Logs: []string{"Program 11111111111111111111111111111111 invoke [1]", "Program 11111111111111111111111111111111 success"},
		Meta: true, Fee: 45_000_000,
		PreBalances:  []uint64{998_000_000_000, 0, 1, 7},
		PostBalances: []uint64{994_955_005_000, 1_000_000_000, 1, 7},
		PreTokenBalances: []SVMTokenBalance{{AccountIndex: 3, Mint: k(9), Owner: k(8),
			ProgramID: Base58Encode(splTokenProgramKey), Amount: 5, Decimals: 6}},
		PostTokenBalances: []SVMTokenBalance{{AccountIndex: 3, Mint: k(9), Owner: k(8),
			ProgramID: Base58Encode(splToken2022Key), Amount: 4, Decimals: 6},
			{AccountIndex: 2, Mint: k(9), Owner: k(7), ProgramID: k(6), Amount: 1, Decimals: 0}},
		InnerInstructions: []SVMInnerInstructions{{Index: 1, Instructions: []SVMCompiledInnerInstruction{
			{ProgramIDIndex: 2, Accounts: []uint8{0, 1}, Data: []byte{2, 0, 0, 0}, StackHeight: 2}}}},
		ReturnData: []byte{7, 7}, ReturnProgram: k(3),
		IndexedAlso: []string{k(5)},
	}
}

// The binary record (svm-solana-tx-meta) carries every field a JSON record
// carries and reads back to the same value; JSON records are never mistaken
// for binary; decoding is strict.
func TestTxRecordBinaryRoundTrip(t *testing.T) {
	for name, rec := range map[string]SVMTxRecord{
		"full": sampleTxRecord(),
		"failed, sender outside the keys, no program": func() SVMTxRecord {
			r := sampleTxRecord()
			r.Success, r.Err, r.Sender, r.ProgramID = false, "boom", Base58Encode([32]byte{0xEE}), ""
			r.InnerInstructions, r.ReturnData, r.ReturnProgram, r.PreTokenBalances, r.PostTokenBalances = nil, nil, "", nil, nil
			return r
		}(),
	} {
		bz, err := EncodeTxRecordBinary(&rec)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodeTxRecordBinary(bz, rec.Signature)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// Compare through JSON (nil and empty are the same there).
		a, _ := json.Marshal(rec)
		b, _ := json.Marshal(got)
		if string(a) != string(b) {
			t.Fatalf("%s:\n%s\n%s", name, a, b)
		}
		js, _ := json.Marshal(&rec)
		if IsTxRecordBinary(js) || !IsTxRecordBinary(bz) {
			t.Fatal("format detection")
		}
		if len(bz)*3 > len(js)*2 {
			t.Fatalf("%s: binary %d bytes, JSON %d", name, len(bz), len(js))
		}
		t.Logf("%s: binary %d bytes, JSON %d", name, len(bz), len(js))
		for i := 0; i < len(bz); i++ {
			if _, err := DecodeTxRecordBinary(bz[:i], ""); err == nil {
				t.Fatalf("%s: truncated at %d accepted", name, i)
			}
		}
		if _, err := DecodeTxRecordBinary(append(append([]byte{}, bz...), 0), ""); err == nil {
			t.Fatal("trailing byte accepted")
		}
		bad := append([]byte{}, bz...)
		bad[1] |= 0x80
		if _, err := DecodeTxRecordBinary(bad, ""); err == nil {
			t.Fatal("unknown flag accepted")
		}
	}
}

// Every SVMTxRecord field is covered: a field added later must get an
// encoding (or this list), or binary records would lose it silently.
func TestTxRecordBinaryCoversEveryField(t *testing.T) {
	covered := map[string]bool{"Signature": true, "Slot": true, "Seq": true, "BlockTime": true, "Sender": true,
		"ProgramID": true, "Accounts": true, "Success": true, "ComputeUnits": true, "Logs": true, "Err": true,
		"Meta": true, "Fee": true, "PreBalances": true, "PostBalances": true, "PreTokenBalances": true,
		"PostTokenBalances": true, "InnerInstructions": true, "ReturnData": true, "ReturnProgram": true, "IndexedAlso": true}
	ty := reflect.TypeOf(SVMTxRecord{})
	for i := 0; i < ty.NumField(); i++ {
		if !covered[ty.Field(i).Name] {
			t.Fatalf("SVMTxRecord.%s is not encoded by EncodeTxRecordBinary", ty.Field(i).Name)
		}
	}
	if ty.NumField() != len(covered) {
		t.Fatal("field list out of date")
	}
}

// The gateway's carrier plan: the floor while 110% of the simulation plus
// the overhead fits in it (the base fee pays, no hold), else that plus the
// surcharge's hold-and-settlement overhead; saturated.
func TestSolanaPlannedCarrierGas(t *testing.T) {
	if g := SolanaPlannedCarrierGas(200_000, 450_000); g != 450_000 {
		t.Fatalf("fits the floor: %d", g)
	}
	if g := SolanaPlannedCarrierGas(4_000_000, 450_000); g != 4_400_000+SolanaCarrierOverheadGas+SolanaCarrierSurchargeOverheadGas {
		t.Fatalf("surcharged: %d", g)
	}
	if g := SolanaPlannedCarrierGas(^uint64(0)-1, 450_000); g != ^uint64(0) {
		t.Fatalf("saturation: %d", g)
	}
}
