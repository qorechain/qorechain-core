package types

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"testing"
)

// Robustness of the compact tx-meta record
// (0xB2) and the binary account record (0xB1).

// FuzzTxRecordBinaryDecode: arbitrary bytes never panic the decoder, and a
// value it accepts re-encodes to the same value (no information is lost on
// a read; a stored record is only ever produced by the encoder).
func FuzzTxRecordBinaryDecode(f *testing.F) {
	rec := sampleTxRecord()
	bz, _ := EncodeTxRecordBinary(&rec)
	f.Add(bz)
	f.Add([]byte{TxRecordBinaryV1, 0})
	f.Add([]byte{TxRecordBinaryV1, 7, 0, 0, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, in []byte) {
		got, err := DecodeTxRecordBinary(in, "s")
		if err != nil {
			return
		}
		re, err := EncodeTxRecordBinary(&got)
		if err != nil {
			// The decoder accepted a value the encoder can never write
			// (e.g. more than 255 keys): reported, not fatal.
			return
		}
		// Semantic round trip: decoding the re-encoding gives the same record.
		again, err := DecodeTxRecordBinary(re, "s")
		if err != nil {
			t.Fatalf("re-encoding of an accepted record does not decode: %v", err)
		}
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(again)
		if !bytes.Equal(a, b) {
			t.Fatalf("decode/encode/decode changed the record:\n%s\n%s", a, b)
		}
	})
}

// FuzzTxRecordBinaryCanonical: one record, one encoding. The decoder's
// doc says it is strict ("one encoding per record"); this checks that an
// accepted value is byte-identical to the encoder's output.
func FuzzTxRecordBinaryCanonical(f *testing.F) {
	rec := sampleTxRecord()
	bz, _ := EncodeTxRecordBinary(&rec)
	f.Add(bz)
	f.Fuzz(func(t *testing.T, in []byte) {
		got, err := DecodeTxRecordBinary(in, "s")
		if err != nil {
			return
		}
		re, err := EncodeTxRecordBinary(&got)
		if err != nil {
			t.Fatalf("decoder accepted a record the encoder refuses: %v", err)
		}
		if !bytes.Equal(re, in) {
			t.Fatalf("non-canonical encoding accepted:\n in %x\nout %x", in, re)
		}
	})
}

// FuzzTxRecordBinaryRoundTrip: a record built from fuzz input that the
// encoder accepts always decodes back to the same record.
func FuzzTxRecordBinaryRoundTrip(f *testing.F) {
	f.Add(uint8(4), uint8(1), uint8(2), []byte{1, 2, 3}, []byte("log"), "err", int64(-5), uint64(1<<63), true, uint8(3))
	f.Fuzz(func(t *testing.T, nkeys, sender, prog uint8, data, logb []byte, errs string, bt int64, big uint64, ok bool, ninner uint8) {
		n := int(nkeys % 70)
		k := func(i int) string { return Base58Encode([32]byte{byte(i), byte(i >> 8), 7}) }
		rec := SVMTxRecord{Signature: "s", Slot: big, Seq: big >> 3, BlockTime: bt, ComputeUnits: big >> 7,
			Success: ok, Meta: true, Fee: big >> 1, Err: errs}
		for i := 0; i < n; i++ {
			rec.Accounts = append(rec.Accounts, k(i))
		}
		rec.Sender = k(int(sender))
		if prog%5 != 0 {
			rec.ProgramID = k(int(prog))
		}
		if n > 0 && ok {
			for i := 0; i < n; i++ {
				rec.PreBalances = append(rec.PreBalances, big>>uint(i%64))
				post := big >> uint(i%64)
				if i%3 == 0 {
					post++
				}
				rec.PostBalances = append(rec.PostBalances, post)
			}
		}
		for g := 0; g < int(ninner%4); g++ {
			grp := SVMInnerInstructions{Index: uint8(g)}
			grp.Instructions = append(grp.Instructions, SVMCompiledInnerInstruction{
				ProgramIDIndex: uint8(g), Accounts: append([]uint8{}, data...), Data: append([]byte{}, data...), StackHeight: uint32(big)})
			rec.InnerInstructions = append(rec.InnerInstructions, grp)
		}
		if len(data) > 0 {
			rec.ReturnData = data
			if prog%2 == 0 {
				rec.ReturnProgram = k(int(prog) + 1)
			}
		}
		if len(logb) > 0 {
			rec.Logs = []string{string(logb), ""}
		}
		if sender%2 == 0 {
			rec.IndexedAlso = []string{k(int(sender) + 300)}
		}
		bz, err := EncodeTxRecordBinary(&rec)
		if err != nil {
			return
		}
		got, err := DecodeTxRecordBinary(bz, "s")
		if err != nil {
			t.Fatalf("encoder output refused by the decoder: %v", err)
		}
		a, _ := json.Marshal(normRec(rec))
		b, _ := json.Marshal(normRec(got))
		if !bytes.Equal(a, b) {
			t.Fatalf("round trip changed the record:\n%s\n%s", a, b)
		}
	})
}

func normRec(r SVMTxRecord) SVMTxRecord {
	if len(r.Accounts) == 0 {
		r.Accounts = nil
	}
	for g := range r.InnerInstructions {
		for i := range r.InnerInstructions[g].Instructions {
			ix := &r.InnerInstructions[g].Instructions[i]
			if len(ix.Accounts) == 0 {
				ix.Accounts = nil
			}
			if len(ix.Data) == 0 {
				ix.Data = nil
			}
		}
	}
	return r
}

// FuzzAccountBinaryDecode: the 0xB1 account decoder never panics, and an
// accepted value re-encodes byte for byte.
func FuzzAccountBinaryDecode(f *testing.F) {
	f.Add(EncodeAccountBinary(&SVMAccount{Address: [32]byte{1}, Lamports: 5, Data: []byte{1, 2}, DataLen: 2}))
	f.Fuzz(func(t *testing.T, in []byte) {
		a, err := DecodeAccountBinary(in)
		if err != nil {
			return
		}
		if re := EncodeAccountBinary(&a); !bytes.Equal(re, in) {
			t.Fatalf("non-canonical account accepted:\n in %x\nout %x", in, re)
		}
	})
}

// PoC (informational): the 0xB2 decoder accepts encodings the encoder never
// writes, against its own doc comment ("Strict ... one encoding per
// record"). Three independent cases, each a valid record re-encoded with a
// different byte string: a non-minimal uvarint, the sender written inline
// although it is one of the keys, and more than 255 keys. Nothing in
// consensus compares stored record bytes and every stored value comes from
// the encoder, so this is not a consensus issue today; it matters only if a
// later change starts hashing or comparing records, or importing them from
// genesis/state sync of an untrusted source.
func TestV329Review2_TxRecordNonCanonicalAccepted(t *testing.T) {
	base := SVMTxRecord{Signature: "s", Meta: true, Accounts: []string{Base58Encode([32]byte{1})}, Sender: Base58Encode([32]byte{1})}
	canon, err := EncodeTxRecordBinary(&base)
	if err != nil {
		t.Fatal(err)
	}
	// 1. non-minimal uvarint for slot: 0x80 0x00 instead of 0x00.
	nonMin := append([]byte{canon[0], canon[1], 0x80, 0x00}, canon[3:]...)
	// 2. sender inline (0xFF + key) instead of index 0.
	hdr := 2 + 5 + 1 + 32 // flags, five zero uvarints, n=1, one key
	inline := append(append(append([]byte{}, canon[:hdr]...), 0xFF), make([]byte, 32)...)
	inline[hdr+1] = 1
	inline = append(inline, canon[hdr+1:]...)
	// 3. 256 keys (the encoder refuses more than 255).
	many := []byte{TxRecordBinaryV1, 0, 0, 0, 0, 0, 0}
	many = binary.AppendUvarint(many, 256)
	many = append(many, make([]byte, 256*32)...)
	many = append(many, 0, 0xFE, 0, 0, 0, 0, 0, 0)
	var accepted []string
	for name, bz := range map[string][]byte{"non-minimal uvarint": nonMin, "inline sender that is key 0": inline, "256 keys": many} {
		if _, err := DecodeTxRecordBinary(bz, "s"); err == nil {
			accepted = append(accepted, name)
		}
	}
	if len(accepted) > 0 {
		t.Fatalf("decoder accepts non-canonical records: %v", accepted)
	}
}
