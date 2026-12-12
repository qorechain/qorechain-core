package types

import (
	"bytes"
	"testing"
)

// FuzzCrossVMMessageRecord: a stored queue
// record that decodes re-encodes to bytes that decode to the same record, and
// decoding arbitrary bytes never panics (the queue walk decodes every record
// it visits, so a panic would halt the block).
func FuzzCrossVMMessageRecord(f *testing.F) {
	seed := &CrossVMMessage{ID: "m-1", Sender: "qor1sender", SourceVM: VMTypeCosmWasm, TargetVM: VMTypeEVM,
		TargetContract: "0x00000000000000000000000000000000c0a7e101", Payload: []byte{1, 2}, Status: StatusPending,
		CreatedHeight: 7, PrepaidGas: 500_000}
	if bz, err := MarshalCrossVMMessage(seed); err == nil {
		f.Add(bz)
	}
	f.Add([]byte{})
	f.Add([]byte("{}"))
	f.Add([]byte{0x0a, 0xff, 0xff, 0xff, 0xff, 0x0f})
	f.Fuzz(func(t *testing.T, bz []byte) {
		m, err := UnmarshalCrossVMMessage(bz)
		if err != nil || m == nil {
			return
		}
		_ = m.Validate()
		out, err := MarshalCrossVMMessage(m)
		if err != nil {
			t.Fatalf("a decoded record does not encode: %v", err)
		}
		m2, err := UnmarshalCrossVMMessage(out)
		if err != nil {
			t.Fatalf("a re-encoded record does not decode: %v", err)
		}
		out2, _ := MarshalCrossVMMessage(m2)
		if !bytes.Equal(out, out2) {
			t.Fatalf("encoding is not stable:\n %x\n %x", out, out2)
		}
	})
}
