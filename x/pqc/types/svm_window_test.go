package types

import (
	"crypto/ed25519"
	"crypto/sha256"
	"testing"

	sdkmath "cosmossdk.io/math"

	svmtypes "github.com/qorechain/qorechain-core/x/svm/types"
)

func goodSVMWindowMsg() MsgOpenSVMWindow {
	seed := sha256.Sum256([]byte("svm window test key"))
	pk := []byte(ed25519.NewKeyFromSeed(seed[:]).Public().(ed25519.PublicKey))
	return MsgOpenSVMWindow{
		Sender: "x", SVMPubkey: pk, Blocks: 100, MaxTxs: 3, MaxValue: sdkmath.NewInt(1_000_000),
	}
}

func TestSVMWindowValidate(t *testing.T) {
	if err := (goodSVMWindowMsg()).Validate(); err != nil {
		t.Fatal(err)
	}
	canonical := svmtypes.CosmosToSVMAddress(make([]byte, 20))
	canonical[0] = 1
	bad := map[string]func(m *MsgOpenSVMWindow){
		"short key":     func(m *MsgOpenSVMWindow) { m.SVMPubkey = m.SVMPubkey[:31] },
		"zero key":      func(m *MsgOpenSVMWindow) { m.SVMPubkey = make([]byte, 32) },
		"canonical key": func(m *MsgOpenSVMWindow) { m.SVMPubkey = canonical[:] },
		// Small order: anyone can forge a signature for it (order 2 point).
		"small-order key": func(m *MsgOpenSVMWindow) {
			k := make([]byte, 32)
			for i := range k {
				k[i] = 0xff
			}
			k[0], k[31] = 0xec, 0x7f
			m.SVMPubkey = k
		},
		// Off the curve: a PDA-like address no key controls.
		"off-curve key": func(m *MsgOpenSVMWindow) { m.SVMPubkey = offCurveKey(t) },
		"no blocks":     func(m *MsgOpenSVMWindow) { m.Blocks = 0 },
		"long":          func(m *MsgOpenSVMWindow) { m.Blocks = MaxEVMWindowBlocks + 1 },
		"no txs":        func(m *MsgOpenSVMWindow) { m.MaxTxs = 0 },
		"many txs":      func(m *MsgOpenSVMWindow) { m.MaxTxs = MaxEVMWindowTxs + 1 },
		"no value":      func(m *MsgOpenSVMWindow) { m.MaxValue = sdkmath.ZeroInt() },
		"nil value":     func(m *MsgOpenSVMWindow) { m.MaxValue = sdkmath.Int{} },
		"bad program":   func(m *MsgOpenSVMWindow) { m.AllowedPrograms = []string{"0OIl"} },
		"non-canonical program": func(m *MsgOpenSVMWindow) {
			m.AllowedPrograms = []string{"1111111111111111111111111111111112"}
		},
		"dup program": func(m *MsgOpenSVMWindow) {
			m.AllowedPrograms = []string{"11111111111111111111111111111111", "11111111111111111111111111111111"}
		},
	}
	for name, f := range bad {
		m := goodSVMWindowMsg()
		f(&m)
		if m.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestSVMWindowBounds(t *testing.T) {
	w := SVMAuthWindow{ExpiryHeight: 10, MaxTxs: 2, MaxValue: sdkmath.NewInt(100), UsedValue: sdkmath.ZeroInt()}
	if !w.IsLive(10, sdkmath.NewInt(100)) || w.IsLive(11, sdkmath.ZeroInt()) || w.IsLive(5, sdkmath.NewInt(101)) {
		t.Fatal("height/value bounds wrong")
	}
	w.UsedTxs = 2
	if w.IsLive(5, sdkmath.ZeroInt()) {
		t.Fatal("tx bound not enforced")
	}
	if !w.CanSpend(5, sdkmath.NewInt(100)) || w.CanSpend(5, sdkmath.NewInt(101)) {
		t.Fatal("CanSpend must ignore the tx count and keep the value bound")
	}
	if (SVMAuthWindow{}).IsLive(0, sdkmath.ZeroInt()) {
		t.Fatal("an empty window is live")
	}
	w.AllowedPrograms = []string{svmtypes.Base58Encode(svmtypes.SPLTokenAddress)}
	if !w.AllowsProgram(svmtypes.SPLTokenAddress) || w.AllowsProgram(svmtypes.SystemProgramAddress) {
		t.Fatal("program scope wrong")
	}
}

func TestReleaseV329Features(t *testing.T) {
	svm := [][]string{V329SVMFeatures, V329SVM2Features, V329SVMSysvarFeatures, V329SVMDupFeatures, V329SVMLoaderFeatures, V329SVMALTFeatures, V329SVMRPCFeatures, V329SVMSignedBoundFeatures, V329SVMR6Features, V329SVMR7Features, V329SVMR8Features, V329SVMRelayQuotaFeatures}
	for _, f := range concatFeatures(svm...) {
		found := false
		for _, a := range AllProtocolFeatures {
			if a == f {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s not released", f)
		}
	}
	if len(ReleaseV3_2_9ProtocolFeatures) != len(V329SVMFeatures)+len(V329EVMFeatures)+len(V329FixFeatures)+len(V329QCBFeatures)+len(V329SVM2Features)+len(V329SVMSysvarFeatures)+len(V329Fix2Features)+len(V329TestNativeFeatures)+len(V329IncidentFeatures)+len(V329AuditFeatures)+len(V329TestEVMFeatures)+len(V329TestWasmFeatures)+len(V329TestXVMFeatures)+len(V329Fix3Features)+len(V329LockEndFeatures)+len(V329SVMDupFeatures)+len(V329SVMLoaderFeatures)+len(V329SVMALTFeatures)+len(V329SVMRPCFeatures)+len(V329SVMSignedBoundFeatures)+len(V329SVMR6Features)+len(V329SVMR7Features)+len(V329SVMR8Features)+len(V329SVMRelayQuotaFeatures)+len(V329LightnodeRewardFeatures) {
		t.Fatal("v3.2.9 release list differs from the sum of its feature files")
	}
}

// offCurveKey is a 32-byte address that is not an ed25519 point.
func offCurveKey(t *testing.T) []byte {
	t.Helper()
	for i := 0; i < 256; i++ {
		a := sha256.Sum256([]byte{0x0F, byte(i)})
		if !svmtypes.IsCanonicalWalletAddress(a) && !svmtypes.IsSolanaSignerKey(a) {
			return a[:]
		}
	}
	t.Fatal("no off-curve sample")
	return nil
}
