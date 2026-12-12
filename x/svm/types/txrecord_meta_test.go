package types

import (
	"encoding/json"
	"testing"
)

// A record written without svm-solana-tx-meta encodes byte for byte as
// before the metadata fields existed.
func TestSVMTxRecordEncodingUnchangedWithoutMeta(t *testing.T) {
	rec := SVMTxRecord{Signature: "S", Slot: 7, Seq: 3, BlockTime: 9, Sender: "a", ProgramID: "p",
		Accounts: []string{"x", "y"}, Success: true, ComputeUnits: 150, Logs: []string{"l"}}
	bz, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"signature":"S","slot":7,"seq":3,"block_time":9,"sender":"a","program_id":"p","accounts":["x","y"],"success":true,"compute_units":150,"logs":["l"]}`
	if string(bz) != want {
		t.Fatalf("encoding changed:\n got %s\nwant %s", bz, want)
	}
	fail := SVMTxRecord{Signature: "F", Err: "e"}
	bz, _ = json.Marshal(fail)
	if string(bz) != `{"signature":"F","slot":0,"seq":0,"block_time":0,"sender":"","program_id":"","accounts":null,"success":false,"compute_units":0,"err":"e"}` {
		t.Fatalf("failed record encoding changed: %s", bz)
	}
}

func TestOwnerIndexKeys(t *testing.T) {
	var o, a [32]byte
	o[0], a[31] = 1, 2
	k := OwnerIndexKey(o, a)
	if len(k) != 65 || k[0] != 0x60 || k[1] != 1 || k[64] != 2 {
		t.Fatalf("key %x", k)
	}
	p := OwnerIndexOwnerPrefix(o)
	if len(p) != 33 || string(k[:33]) != string(p) {
		t.Fatal("prefix")
	}
}
