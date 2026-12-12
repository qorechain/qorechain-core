package types

import (
	"bytes"
	"testing"
)

// FuzzCrossVMInstruction: any byte string
// either fails to decode or decodes to exactly one instruction that encodes
// back to the same bytes, so the caller and the SVM cannot read a payload
// differently. Decoding never panics and never allocates beyond the input.
func FuzzCrossVMInstruction(f *testing.F) {
	var a [32]byte
	a[0] = 7
	f.Add(EncodeCrossVMInstruction(nil, nil))
	f.Add(EncodeCrossVMInstruction([]AccountMeta{{Address: a, IsSigner: true, IsWritable: true}}, []byte{2, 0, 0, 0}))
	f.Add([]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff})
	f.Add(append(EncodeCrossVMInstruction([]AccountMeta{{Address: a}}, []byte{1}), 0))
	f.Fuzz(func(t *testing.T, payload []byte) {
		metas, data, err := DecodeCrossVMInstruction(payload)
		if err != nil {
			return
		}
		if len(metas)*33 > len(payload) {
			t.Fatalf("%d accounts from %d bytes", len(metas), len(payload))
		}
		if got := EncodeCrossVMInstruction(metas, data); !bytes.Equal(got, payload) {
			t.Fatalf("decode/encode is not the identity:\n in  %x\n out %x", payload, got)
		}
	})
}
