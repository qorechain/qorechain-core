package pqc

import (
	"bytes"
	"testing"

	gogoany "github.com/cosmos/gogoproto/types/any"

	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

func hybridExtWithKey(t *testing.T, pub []byte) *gogoany.Any {
	t.Helper()
	sig := types.PQCHybridSignature{AlgorithmID: types.AlgorithmDilithium5,
		PQCSignature: make([]byte, 4627), PQCPublicKey: pub}
	raw, err := sig.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return &gogoany.Any{TypeUrl: types.HybridSigTypeURL, Value: raw}
}

// From pqc-hybrid-embedded-key-degenerate a hybrid extension
// whose embedded key has an all-zero t1 is refused; below the switch it passes
// as before (only its length was checked). A usable embedded key passes either
// way, and so does an extension without one.
func TestHybridEmbeddedDegenerateKeyRefused(t *testing.T) {
	signer := bytes.Repeat([]byte{0x51}, 20)
	send := &banktypes.MsgSend{FromAddress: sdk.AccAddress(signer).String()}
	zeroT1 := make([]byte, 2592)
	copy(zeroT1, bytes.Repeat([]byte{0x77}, 32))
	usable := bytes.Repeat([]byte{0x09}, 2592)
	for _, on := range []bool{false, true} {
		var feats []string
		if on {
			feats = []string{types.FeaturePQCHybridEmbeddedKeyDegenerate}
		}
		for name, pub := range map[string][]byte{"degenerate": zeroT1, "usable": usable, "none": nil} {
			ctx, k := anteKeeper(t, feats...)
			tx := anteTx{msgs: []sdk.Msg{send}, signers: [][]byte{signer}, ext: []*gogoany.Any{hybridExtWithKey(t, pub)}}
			_, err := runHybrid(ctx, k, tx)
			refused := types.ErrWeakPQCKey.Is(err)
			if want := on && name == "degenerate"; refused != want {
				t.Errorf("switch=%v key=%s: refused=%v (err %v), want %v", on, name, refused, err, want)
			}
		}
	}
}
