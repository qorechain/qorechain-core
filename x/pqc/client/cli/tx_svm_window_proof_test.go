package cli

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qorechain/qorechain-core/x/pqc/types"
	svmtypes "github.com/qorechain/qorechain-core/x/svm/types"
)

func writeKeypair(t *testing.T, priv ed25519.PrivateKey) string {
	t.Helper()
	ints := make([]int, len(priv))
	for i, b := range priv {
		ints[i] = int(b)
	}
	bz, _ := json.Marshal(ints)
	p := filepath.Join(t.TempDir(), "id.json")
	if err := os.WriteFile(p, bz, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// open-svm-window signs the key proof with a solana-cli keypair, takes a
// ready-made one, and refuses a keypair of another key, a proof that does not
// verify, both flags, or none.
func TestOpenSVMWindowKeyProofFlags(t *testing.T) {
	priv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32))
	var pk [32]byte
	copy(pk[:], priv.Public().(ed25519.PublicKey))
	const chain, sender = "qorechain-diana", "qor1sender"
	want := ed25519.Sign(priv, types.SVMWindowKeyProofSignBytes(chain, sender, pk, 0))
	run := func(keypair, proof string) ([]byte, error) {
		cmd := GetCmdOpenSVMWindow()
		if keypair != "" {
			_ = cmd.Flags().Set(flagSVMKeypair, keypair)
		}
		if proof != "" {
			_ = cmd.Flags().Set(flagSVMKeyProof, proof)
		}
		return svmWindowKeyProof(cmd, chain, sender, pk, 0)
	}
	got, err := run(writeKeypair(t, priv), "")
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("keypair: %x %v", got, err)
	}
	if got, err := run("", hex.EncodeToString(want)); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("hex proof: %v", err)
	}
	if got, err := run("", svmtypes.Base58EncodeBytes(want)); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("base58 proof: %v", err)
	}
	other := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{8}, 32))
	if _, err := run(writeKeypair(t, other), ""); err == nil {
		t.Fatal("a keypair of another key signed the proof")
	}
	bad := ed25519.Sign(other, types.SVMWindowKeyProofSignBytes(chain, sender, pk, 0))
	if _, err := run("", hex.EncodeToString(bad)); err == nil {
		t.Fatal("a proof by another key was accepted")
	}
	if _, err := run(writeKeypair(t, priv), hex.EncodeToString(want)); err == nil {
		t.Fatal("both flags accepted")
	}
	if _, err := run("", ""); err == nil || !strings.Contains(err.Error(), "qorechain-svm-window-key-v1|"+chain+"|"+sender) {
		t.Fatalf("no proof: %v", err)
	}
}

// The proof bytes name the chain, the sender and the key.
func TestSVMWindowKeyProofSignBytesBindEverything(t *testing.T) {
	var a, b [32]byte
	b[0] = 1
	base := string(types.SVMWindowKeyProofSignBytes("c", "s", a, 0))
	for _, other := range []string{
		string(types.SVMWindowKeyProofSignBytes("c2", "s", a, 0)),
		string(types.SVMWindowKeyProofSignBytes("c", "s2", a, 0)),
		string(types.SVMWindowKeyProofSignBytes("c", "s", b, 0)),
		string(types.SVMWindowKeyProofSignBytes("c", "s", a, 1)),
		string(types.SVMWindowKeyProofSignBytes("c", "s", a, 10)),
	} {
		if other == base {
			t.Fatal("proof bytes do not bind every input")
		}
	}
}
