package types

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestAccountBinaryRoundTripAndJSONCoexist(t *testing.T) {
	for _, a := range []SVMAccount{
		{Address: [32]byte{1}, Lamports: 7, DataLen: 3, Data: []byte{1, 2, 3}, Owner: [32]byte{9}, Executable: true, RentEpoch: 5},
		{Address: [32]byte{2}, Lamports: ^uint64(0), Data: []byte{}, Owner: [32]byte{}, RentEpoch: ^uint64(0)},
		// A chunked loader Buffer record: metadata in Data, the full length in DataLen.
		{Address: [32]byte{4}, Lamports: 9, DataLen: 1 << 20, Data: make([]byte, 37), Owner: [32]byte{5}, Chunked: true},
	} {
		bz := EncodeAccountBinary(&a)
		got, err := DecodeAccountBinary(bz)
		if err != nil {
			t.Fatal(err)
		}
		if got.Address != a.Address || got.Lamports != a.Lamports || got.DataLen != a.DataLen || string(got.Data) != string(a.Data) ||
			got.Owner != a.Owner || got.Executable != a.Executable || got.Chunked != a.Chunked || got.RentEpoch != a.RentEpoch || got.Data == nil {
			t.Fatalf("%+v != %+v", got, a)
		}
		// Every JSON record starts with '{': never mistaken for binary.
		js, _ := json.Marshal(&a)
		if IsAccountBinary(js) || !IsAccountBinary(bz) {
			t.Fatal("format detection")
		}
		if len(bz) >= len(js) {
			t.Fatalf("binary %d bytes not smaller than JSON %d", len(bz), len(js))
		}
	}
	// 100 KB of data: about 75% of the JSON size.
	big := SVMAccount{Address: [32]byte{3}, DataLen: 100_000, Data: make([]byte, 100_000)}
	js, _ := json.Marshal(&big)
	if b := EncodeAccountBinary(&big); len(b)*4 > len(js)*3+400 {
		t.Fatalf("binary %d vs json %d", len(b), len(js))
	}
	// Strict decoding.
	ok := EncodeAccountBinary(&SVMAccount{Address: [32]byte{1}})
	bad := append([]byte(nil), ok...)
	bad[81] = 4
	for _, b := range [][]byte{nil, ok[:20], bad, append([]byte{0x7B}, ok[1:]...)} {
		if _, err := DecodeAccountBinary(b); err == nil {
			t.Fatalf("accepted %x", b)
		}
	}
}

// Every SVMAccount field must travel in the binary layout: a field added on
// another branch fails here until the layout encodes it.
func TestAccountBinaryCoversEveryField(t *testing.T) {
	if n := reflect.TypeOf(SVMAccount{}).NumField(); n != AccountBinaryFields {
		t.Fatalf("SVMAccount has %d fields, the binary layout encodes %d: extend EncodeAccountBinary/DecodeAccountBinary", n, AccountBinaryFields)
	}
	bad := EncodeAccountBinary(&SVMAccount{Address: [32]byte{1}})
	bad[81] = 0x04 // a reserved flag bit (bit 0 executable, bit 1 chunked)
	if _, err := DecodeAccountBinary(bad); err == nil {
		t.Fatal("a reserved flag bit was accepted")
	}
}
