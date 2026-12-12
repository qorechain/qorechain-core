package cli

import (
	"strings"
	"testing"
	"time"

	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	"os"

	qpqc "github.com/qorechain/qorechain-pqc/go"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// testMnemonic is a valid 24-word BIP-39 phrase (test vector, no funds).
const testMnemonic = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon " +
	"abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon art"

// A canonical input (lower-case bech32 address, single-spaced lower-case
// words) derives exactly the key it derived before: the seed is the hash of
// the literal preimage, for both derivations. A re-cased address, an
// upper-case or oddly spaced phrase derive that same key; a phrase that is
// not a valid mnemonic and an address that is not bech32 are refused.
func TestPQCDerivationCanonicalisesInputs(t *testing.T) {
	addr := sdk.AccAddress([]byte("pqc-derivation-test-")).String()
	want := qpqc.Shake256([]byte("qorechain:pqc:v1|"+addr+"|"+testMnemonic), 32)
	wantBridge := qpqc.Shake256([]byte(testMnemonic), 32)
	got, err := deriveDilithiumSeed("adapter", addr, testMnemonic)
	if err != nil || string(got) != string(want) {
		t.Fatalf("canonical adapter input changed its key: %v", err)
	}
	if got, err := deriveDilithiumSeed("bridge", addr, testMnemonic); err != nil || string(got) != string(wantBridge) {
		t.Fatalf("canonical bridge input changed its key: %v", err)
	}
	messy := "  " + strings.ToUpper(strings.ReplaceAll(testMnemonic, " ", " \n\t ")) + "\n"
	for _, a := range []string{strings.ToUpper(addr), " " + addr + " "} {
		got, err := deriveDilithiumSeed("adapter", a, messy)
		if err != nil || string(got) != string(want) {
			t.Fatalf("address %q / messy phrase: not the canonical key (%v)", a, err)
		}
	}
	if got, err := deriveDilithiumSeed("bridge", addr, messy); err != nil || string(got) != string(wantBridge) {
		t.Fatalf("bridge, messy phrase: not the canonical key (%v)", err)
	}
	wrongPrefix, err := sdk.Bech32ifyAddressBytes("zzz", []byte("pqc-derivation-test-"))
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string][2]string{
		"bad checksum": {addr, strings.Replace(testMnemonic, " art", " abandon", 1)},
		"unknown word": {addr, strings.Replace(testMnemonic, "abandon", "qorechain", 1)},
		"empty phrase": {addr, "  "},
		"not bech32":   {"0x" + strings.Repeat("ab", 20), testMnemonic},
		"wrong prefix": {wrongPrefix, testMnemonic},
	} {
		if _, err := deriveDilithiumSeed("adapter", c[0], c[1]); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// `tx pqc cosign` keeps every field of the input body and the auth info's
// tip: timeout timestamp, unordered (with no signer sequence, as the chain
// requires), timeout height, memo, extension and non-critical extension
// options. Both signatures cover them; the PQC signature verifies over the B0
// the chain re-derives (the final body without the hybrid extension).
func TestCosignKeepsEveryBodyField(t *testing.T) {
	fx := newCLIFixture(t)
	// An extension option type the decoder knows, as a chain's are.
	fx.ctx.InterfaceRegistry.RegisterImplementations((*txtypes.TxExtensionOptionI)(nil), &banktypes.MsgSend{})
	ts := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	send := banktypes.NewMsgSend(fx.from, fx.from, sdk.NewCoins(sdk.NewInt64Coin("uqor", 5)))
	msgAny, _ := codectypes.NewAnyWithValue(send)
	extAny, _ := codectypes.NewAnyWithValue(banktypes.NewMsgSend(fx.from, fx.from, sdk.NewCoins(sdk.NewInt64Coin("uqor", 1))))
	ncAny, _ := codectypes.NewAnyWithValue(banktypes.NewMsgSend(fx.from, fx.from, sdk.NewCoins(sdk.NewInt64Coin("uqor", 2))))
	in := txtypes.Tx{
		Body: &txtypes.TxBody{Messages: []*codectypes.Any{msgAny}, Memo: "keep", TimeoutHeight: 77, Unordered: true,
			TimeoutTimestamp: &ts, ExtensionOptions: []*codectypes.Any{extAny}, NonCriticalExtensionOptions: []*codectypes.Any{ncAny}},
		AuthInfo: &txtypes.AuthInfo{Fee: &txtypes.Fee{Amount: sdk.NewCoins(sdk.NewInt64Coin("uqor", 2000)), GasLimit: 200000},
			Tip: &txtypes.Tip{Amount: sdk.NewCoins(sdk.NewInt64Coin("uqor", 3)), Tipper: fx.from.String()}},
	}
	js, err := fx.ctx.Codec.MarshalJSON(&in)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fx.txFile, js, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.run(getCmdCosign(), "", fx.txFile, "--from", fx.keyName, "--pqc-key", "pq",
		"--chain-id", testChainID, "--offline", "--account-number", "5", "--sequence", "7", "--sign-bytes", "v2"); err != nil {
		t.Fatal(err)
	}
	raw := fx.decodePrinted(t)
	var body txtypes.TxBody
	if err := body.Unmarshal(raw.BodyBytes); err != nil {
		t.Fatal(err)
	}
	var auth txtypes.AuthInfo
	if err := auth.Unmarshal(raw.AuthInfoBytes); err != nil {
		t.Fatal(err)
	}
	if body.Memo != "keep" || body.TimeoutHeight != 77 || !body.Unordered || body.TimeoutTimestamp == nil || !body.TimeoutTimestamp.Equal(ts) {
		t.Fatalf("body fields lost: %+v", body)
	}
	if len(body.NonCriticalExtensionOptions) != 1 || len(body.ExtensionOptions) != 2 ||
		body.ExtensionOptions[0].TypeUrl != extAny.TypeUrl || body.ExtensionOptions[1].TypeUrl != types.HybridSigTypeURL {
		t.Fatalf("extension options: %+v / %+v", body.ExtensionOptions, body.NonCriticalExtensionOptions)
	}
	if auth.Tip == nil || !auth.Tip.Amount.Equal(in.AuthInfo.Tip.Amount) {
		t.Fatalf("tip lost: %+v", auth.Tip)
	}
	if len(auth.SignerInfos) != 1 || auth.SignerInfos[0].Sequence != 0 {
		t.Fatalf("an unordered tx must carry sequence 0: %+v", auth.SignerInfos)
	}
	rec, _ := fx.ctx.Keyring.Key(fx.keyName)
	pub, _ := rec.GetPubKey()
	doc, _ := (&txtypes.SignDoc{BodyBytes: raw.BodyBytes, AuthInfoBytes: raw.AuthInfoBytes, ChainId: testChainID, AccountNumber: 5}).Marshal()
	if !pub.VerifySignature(doc, raw.Signatures[0]) {
		t.Fatal("classical signature does not cover the final body")
	}
	var ext types.PQCHybridSignature
	if err := ext.Unmarshal(body.ExtensionOptions[1].Value); err != nil {
		t.Fatal(err)
	}
	b0Body := body
	b0Body.ExtensionOptions = body.ExtensionOptions[:1]
	b0, _ := b0Body.Marshal()
	if !qpqc.MLDSA87.Verify(fx.pqcPub, types.HybridSignBytes(testChainID, b0, raw.AuthInfoBytes), ext.PQCSignature) {
		t.Fatal("PQC signature does not verify over the B0 the chain derives")
	}
}
