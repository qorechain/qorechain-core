package pqc

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"testing"

	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	"github.com/cosmos/gogoproto/proto"
	gogoany "github.com/cosmos/gogoproto/types/any"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// signBytesCtx builds an sdk.Context whose TxBytes encode a TxRaw carrying the
// given body and auth-info bytes — the exact input getSignBytes(ctx, true) decodes via
// ctx.TxBytes(). This exercises the real production getSignBytes path (v0.53
// reads the raw tx from the context) without standing up a full app/codec.
func signBytesCtx(t *testing.T, bodyBytes, authBytes []byte) sdk.Context {
	t.Helper()
	raw := &txtypes.TxRaw{BodyBytes: bodyBytes, AuthInfoBytes: authBytes}
	rawBytes, err := raw.Marshal()
	if err != nil {
		t.Fatalf("marshal TxRaw: %v", err)
	}
	return sdk.Context{}.WithTxBytes(rawBytes)
}

// buildRealisticBody returns a TxBody with a real bank MsgSend message and a memo.
func buildRealisticBody(t *testing.T, memo string) *txtypes.TxBody {
	t.Helper()

	msg := &banktypes.MsgSend{
		FromAddress: "qor1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqp9j7d2",
		ToAddress:   "qor1wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwfz0jx5",
		Amount:      sdk.NewCoins(sdk.NewInt64Coin("uqor", 1234567)),
	}
	msgAny, err := gogoany.NewAnyWithCacheWithValue(msg)
	if err != nil {
		t.Fatalf("pack MsgSend into Any: %v", err)
	}

	return &txtypes.TxBody{
		Messages: []*gogoany.Any{msgAny},
		Memo:     memo,
	}
}

// pqcExtAny returns an Any extension_options entry carrying a PQCHybridSignature
// (the same JSON-in-Any encoding the chain reads in extractHybridSignature).
func pqcExtAny(t *testing.T, sig []byte) *gogoany.Any {
	t.Helper()
	hs := types.PQCHybridSignature{
		AlgorithmID:  types.AlgorithmDilithium5,
		PQCSignature: sig,
	}
	raw, err := json.Marshal(hs)
	if err != nil {
		t.Fatalf("marshal PQCHybridSignature: %v", err)
	}
	return &gogoany.Any{
		TypeUrl: types.HybridSigTypeURL,
		Value:   raw,
	}
}

// frameSignBytes replicates the length-prefixed framing of getSignBytes over an
// explicit B0 and authInfo, so the test independently derives the expected bytes.
func frameSignBytes(b0, auth []byte) []byte {
	buf := make([]byte, 4+len(b0)+4+len(auth))
	binary.BigEndian.PutUint32(buf[0:4], uint32(len(b0)))
	copy(buf[4:4+len(b0)], b0)
	binary.BigEndian.PutUint32(buf[4+len(b0):8+len(b0)], uint32(len(auth)))
	copy(buf[8+len(b0):], auth)
	return buf
}

// TestGetSignBytesExcludesPQCExtension is the core property test: attaching the
// PQCHybridSignature extension to the body must NOT change the bytes that get
// signed/verified. Without the fix, the extension bytes would be folded into the
// signed message, making the signature self-referential and unsatisfiable.
func TestGetSignBytesExcludesPQCExtension(t *testing.T) {
	auth := []byte("auth-info-bytes-verbatim")

	// Body WITHOUT the PQC extension.
	bodyNoExt := buildRealisticBody(t, "hybrid pqc test")
	bodyNoExtBytes, err := proto.Marshal(bodyNoExt)
	if err != nil {
		t.Fatalf("marshal body (no ext): %v", err)
	}

	// Same body WITH the PQC extension added (a realistic ~4627-byte sig).
	bodyWithExt := buildRealisticBody(t, "hybrid pqc test")
	bodyWithExt.ExtensionOptions = []*gogoany.Any{pqcExtAny(t, bytes.Repeat([]byte{0xAB}, 4627))}
	bodyWithExtBytes, err := proto.Marshal(bodyWithExt)
	if err != nil {
		t.Fatalf("marshal body (with ext): %v", err)
	}

	// Sanity: the two raw bodies MUST differ (the extension is really present).
	if bytes.Equal(bodyNoExtBytes, bodyWithExtBytes) {
		t.Fatal("precondition failed: bodies with and without PQC ext are byte-identical")
	}

	ctxNoExt := signBytesCtx(t, bodyNoExtBytes, auth)
	sbNoExt, err := getSignBytes(ctxNoExt, true)
	if err != nil {
		t.Fatalf("getSignBytes(no ext): %v", err)
	}
	sbWithExt, err := getSignBytes(signBytesCtx(t, bodyWithExtBytes, auth), true)
	if err != nil {
		t.Fatalf("getSignBytes(with ext): %v", err)
	}

	// THE KEY PROPERTY: signBytes is identical with or without the PQC extension.
	if !bytes.Equal(sbNoExt, sbWithExt) {
		t.Fatalf("KEY PROPERTY VIOLATED: PQC extension changed signBytes\n no-ext len=%d\n with-ext len=%d", len(sbNoExt), len(sbWithExt))
	}

	// Independently confirm the framing is the shared v2 form, computed over B0 =
	// the body marshalled WITHOUT the PQC extension, bound to the chain-id.
	expected := types.HybridSignBytes(ctxNoExt.ChainID(), bodyNoExtBytes, auth)
	if !bytes.Equal(sbWithExt, expected) {
		t.Fatalf("signBytes do not match the v2 framing over B0(no-ext)\n got len=%d\n want len=%d", len(sbWithExt), len(expected))
	}
}

// TestGetSignBytesBindsDomainAndChainID pins what v2 added and why: the bytes the
// ML-DSA key signs are prefixed with a domain tag and the chain-id, so a signature
// the same key produced in any other context, a login challenge, a message-signing
// request, cannot be valid transaction sign-bytes, and a post-quantum signature
// made for one network does not verify on another.
func TestGetSignBytesBindsDomainAndChainID(t *testing.T) {
	body := buildRealisticBody(t, "domain-test")
	bodyBytes, err := proto.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	auth := []byte("auth-info")

	sb, err := getSignBytes(signBytesCtx(t, bodyBytes, auth), true)
	if err != nil {
		t.Fatalf("getSignBytes: %v", err)
	}
	if !bytes.HasPrefix(sb, []byte(types.HybridSignBytesDomain)) {
		t.Fatal("sign-bytes carry no domain tag; a signature from another context could be valid here")
	}

	// A different chain-id must produce different sign-bytes for the same tx.
	other := types.HybridSignBytes("some-other-chain", bodyBytes, auth)
	if bytes.Equal(sb, other) {
		t.Fatal("the chain-id is not bound: identical sign-bytes on two networks")
	}
}

// TestGetSignBytesTamperingChangesSignBytes ensures the signed bytes still
// commit to the message contents: changing a message (or the memo) MUST change
// signBytes, so the exclusion of the PQC ext does not weaken integrity.
func TestGetSignBytesTamperingChangesSignBytes(t *testing.T) {
	auth := []byte("auth-info-bytes-verbatim")

	bodyA := buildRealisticBody(t, "memo-A")
	bodyA.ExtensionOptions = []*gogoany.Any{pqcExtAny(t, bytes.Repeat([]byte{0x01}, 4627))}
	bytesA, err := proto.Marshal(bodyA)
	if err != nil {
		t.Fatalf("marshal A: %v", err)
	}

	// Tamper: different memo, same PQC ext.
	bodyB := buildRealisticBody(t, "memo-B-tampered")
	bodyB.ExtensionOptions = []*gogoany.Any{pqcExtAny(t, bytes.Repeat([]byte{0x01}, 4627))}
	bytesB, err := proto.Marshal(bodyB)
	if err != nil {
		t.Fatalf("marshal B: %v", err)
	}

	sbA, err := getSignBytes(signBytesCtx(t, bytesA, auth), true)
	if err != nil {
		t.Fatalf("getSignBytes A: %v", err)
	}
	sbB, err := getSignBytes(signBytesCtx(t, bytesB, auth), true)
	if err != nil {
		t.Fatalf("getSignBytes B: %v", err)
	}

	if bytes.Equal(sbA, sbB) {
		t.Fatal("tampering with the memo did not change signBytes")
	}
}

// TestGetSignBytesAuthInfoVerbatim confirms authInfo bytes are carried verbatim
// (changing them changes signBytes) and that the framing is length-prefixed.
func TestGetSignBytesAuthInfoVerbatim(t *testing.T) {
	body := buildRealisticBody(t, "auth-test")
	bodyBytes, err := proto.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	sb1, err := getSignBytes(signBytesCtx(t, bodyBytes, []byte("auth-1")), true)
	if err != nil {
		t.Fatalf("getSignBytes 1: %v", err)
	}
	sb2, err := getSignBytes(signBytesCtx(t, bodyBytes, []byte("auth-2-different")), true)
	if err != nil {
		t.Fatalf("getSignBytes 2: %v", err)
	}
	if bytes.Equal(sb1, sb2) {
		t.Fatal("changing authInfo bytes did not change signBytes")
	}

	// Verify the framing is length-prefixed: after the domain tag and the
	// BE64-prefixed chain-id comes BE32(len(B0)), for a body with no ext.
	off := len(types.HybridSignBytesDomain)
	chainLen := binary.BigEndian.Uint64(sb1[off : off+8])
	off += 8 + int(chainLen)
	gotLen := binary.BigEndian.Uint32(sb1[off : off+4])
	if int(gotLen) != len(bodyBytes) {
		t.Fatalf("B0 length prefix = %d, want B0 len %d", gotLen, len(bodyBytes))
	}
}
