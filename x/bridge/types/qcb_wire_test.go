package types

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"math/big"
	"testing"

	sdkmath "cosmossdk.io/math"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/math"
	"github.com/ethereum/go-ethereum/signer/core/apitypes"
)

func mustHex32(t *testing.T, s string) [32]byte {
	t.Helper()
	b, err := ParseHex32(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func leftPad20(t *testing.T, addr string) [32]byte {
	t.Helper()
	b, err := ParseHexBytes(addr)
	if err != nil || len(b) != 20 {
		t.Fatalf("bad address %s", addr)
	}
	var out [32]byte
	copy(out[12:], b)
	return out
}

// TestQCBWithdrawalDigestMatchesGethEIP712 checks the EVM digest against the
// independent EIP-712 implementation in go-ethereum (apitypes), which is the
// one wallets and Foundry agree with.
func TestQCBWithdrawalDigestMatchesGethEIP712(t *testing.T) {
	vault := "0x1111111111111111111111111111111111111111"
	f := QCBWithdrawalFields{
		ChainIDHash: QCBChainIDHash("qorechain-diana"),
		Kind:        QCBKindEVM,
		DstChainID:  11155111,
		Vault:       leftPad20(t, vault),
		Nonce:       7,
		Token:       leftPad20(t, "0x2222222222222222222222222222222222222222"),
		Recipient:   leftPad20(t, "0x3333333333333333333333333333333333333333"),
		Amount:      sdkmath.NewIntFromUint64(1_500_000),
		Expiry:      1_800_000_000,
	}
	got, err := QCBWithdrawalDigest(f)
	if err != nil {
		t.Fatal(err)
	}
	td := apitypes.TypedData{
		Types: apitypes.Types{
			"EIP712Domain": {
				{Name: "name", Type: "string"}, {Name: "version", Type: "string"},
				{Name: "chainId", Type: "uint256"}, {Name: "verifyingContract", Type: "address"},
			},
			"QCBWithdrawal": {
				{Name: "qoreChainIdHash", Type: "bytes32"}, {Name: "nonce", Type: "uint64"},
				{Name: "token", Type: "bytes32"}, {Name: "recipient", Type: "bytes32"},
				{Name: "amount", Type: "uint256"}, {Name: "expiry", Type: "uint64"},
			},
		},
		PrimaryType: "QCBWithdrawal",
		Domain: apitypes.TypedDataDomain{
			Name: QCBDomainName, Version: QCBDomainVersion,
			ChainId:           math.NewHexOrDecimal256(11155111),
			VerifyingContract: common.HexToAddress(vault).Hex(),
		},
		Message: apitypes.TypedDataMessage{
			"qoreChainIdHash": f.ChainIDHash[:],
			"nonce":           "7",
			"token":           f.Token[:],
			"recipient":       f.Recipient[:],
			"amount":          "1500000",
			"expiry":          "1800000000",
		},
	}
	want, _, err := apitypes.TypedDataAndHash(td)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got[:], want) {
		t.Fatalf("digest %x, geth EIP-712 %x", got, want)
	}
}

func TestQCBDepositIDIgnoresNonKeyFields(t *testing.T) {
	ch := QCBChainIDHash("qorechain-vladi")
	v := leftPad20(t, "0x1111111111111111111111111111111111111111")
	a := QCBDepositID(ch, 1, v, 5)
	if a != QCBDepositID(ch, 1, v, 5) {
		t.Fatal("not deterministic")
	}
	if a == QCBDepositID(ch, 1, v, 6) || a == QCBDepositID(ch, 8453, v, 5) ||
		a == QCBDepositID(QCBChainIDHash("qorechain-diana"), 1, v, 5) {
		t.Fatal("deposit id does not bind nonce, chain or network")
	}
}

func TestQCBDepositDigestBindsEveryField(t *testing.T) {
	base := QCBDepositFields{
		ChainIDHash: QCBChainIDHash("qorechain-vladi"), SrcChainID: 1,
		Vault: leftPad20(t, "0x1111111111111111111111111111111111111111"), Nonce: 1,
		Token:     leftPad20(t, "0x2222222222222222222222222222222222222222"),
		Recipient: leftPad20(t, "0x3333333333333333333333333333333333333333"),
		Amount:    sdkmath.NewInt(10), SrcTxRef: bytes.Repeat([]byte{9}, 32),
	}
	d0, _ := QCBDepositDigest(base)
	muts := []func(*QCBDepositFields){
		func(f *QCBDepositFields) { f.ChainIDHash[0] ^= 1 },
		func(f *QCBDepositFields) { f.SrcChainID = 56 },
		func(f *QCBDepositFields) { f.Vault[31] ^= 1 },
		func(f *QCBDepositFields) { f.Nonce = 2 },
		func(f *QCBDepositFields) { f.Token[31] ^= 1 },
		func(f *QCBDepositFields) { f.Recipient[31] ^= 1 },
		func(f *QCBDepositFields) { f.Amount = sdkmath.NewInt(11) },
		func(f *QCBDepositFields) { f.SrcTxRef = bytes.Repeat([]byte{8}, 32) },
	}
	for i, m := range muts {
		f := base
		m(&f)
		d, err := QCBDepositDigest(f)
		if err != nil || d == d0 {
			t.Fatalf("mutation %d not bound", i)
		}
	}
	over := base
	over.Amount = sdkmath.NewIntFromBigInt(new(big.Int).Neg(big.NewInt(1)))
	if _, err := QCBDepositDigest(over); err == nil {
		t.Fatal("negative amount accepted")
	}
}

func TestQCBDomainSeparatorEVMRefusesWideVault(t *testing.T) {
	var v [32]byte
	v[0] = 1
	if _, err := QCBDomainSeparator(QCBKindEVM, 1, v); err == nil {
		t.Fatal("evm domain accepted a 32-byte vault")
	}
	if _, err := QCBDomainSeparator(QCBKindSVM, 1399811149, v); err != nil {
		t.Fatal(err)
	}
	if _, err := QCBDomainSeparator("cosmos", 1, v); err == nil {
		t.Fatal("unknown kind accepted")
	}
}

func TestQCBAttestationSignBytesDomain(t *testing.T) {
	var s [32]byte
	a := QCBAttestationSignBytes("qorechain-diana", QCBAttestDeposit, s, nil)
	b := QCBAttestationSignBytes("qorechain-vladi", QCBAttestDeposit, s, nil)
	c := QCBAttestationSignBytes("qorechain-diana", QCBAttestWithdrawalAuthorize, s, nil)
	if bytes.Equal(a, b) || bytes.Equal(a, c) {
		t.Fatal("chain id or kind not bound")
	}
	if !bytes.HasPrefix(a, []byte(QCBAttestationPrefix)) {
		t.Fatal("prefix")
	}
}

// TestQCBWireVectors prints the vectors of QCB-WIRE-SPEC section 9 and pins
// them, so a change to any encoding fails here first.
func TestQCBWireVectors(t *testing.T) {
	h := func(b [32]byte) string { return "0x" + hex.EncodeToString(b[:]) }
	lines := []string{}
	add := func(k, v string) { lines = append(lines, fmt.Sprintf("%s = %s", k, v)) }

	add("qoreChainIdHash(qorechain-vladi)", h(QCBChainIDHash("qorechain-vladi")))
	add("qoreChainIdHash(qorechain-diana)", h(QCBChainIDHash("qorechain-diana")))
	add("DEPOSIT_ID_TAG", h(qcbDepositIDTag))
	add("DEPOSIT_TYPEHASH", h(qcbDepositTypeHash))
	add("WITHDRAWAL_TYPEHASH", h(qcbWithdrawalTypeHash))
	add("EIP712_DOMAIN_TYPEHASH_EVM", h(qcbEIP712DomainEVMTypeHash))
	add("EIP712_DOMAIN_TYPEHASH_SVM", h(qcbEIP712DomainSVMTypeHash))

	// Vector A: EVM deposit on Sepolia for diana.
	vault := leftPad20(t, "0x1111111111111111111111111111111111111111")
	dep := QCBDepositFields{
		ChainIDHash: QCBChainIDHash("qorechain-diana"), SrcChainID: 11155111, Vault: vault, Nonce: 1,
		Token:     [32]byte{},
		Recipient: leftPad20(t, "0x00112233445566778899aabbccddeeff00112233"),
		Amount:    sdkmath.NewIntFromUint64(1_000_000_000_000_000_000),
		SrcTxRef:  mustHexBytes(t, "0xabababababababababababababababababababababababababababababababab"),
	}
	id := QCBDepositID(dep.ChainIDHash, dep.SrcChainID, dep.Vault, dep.Nonce)
	dg, _ := QCBDepositDigest(dep)
	add("A.depositId", h(id))
	add("A.depositDigest", h(dg))
	add("A.attestationPayload(hex)", "0x"+hex.EncodeToString(QCBAttestationSignBytes("qorechain-diana", QCBAttestDeposit, id, dg[:])))

	// Vector B: Solana devnet deposit of an SPL mint.
	var prog, mint [32]byte
	for i := range prog {
		prog[i] = byte(i + 1)
		mint[i] = byte(0xa0 + i)
	}
	depB := QCBDepositFields{
		ChainIDHash: QCBChainIDHash("qorechain-diana"), SrcChainID: 1399811150, Vault: prog, Nonce: 42,
		Token: mint, Recipient: dep.Recipient, Amount: sdkmath.NewInt(2_500_000),
		SrcTxRef: bytes.Repeat([]byte{0xcd}, 64),
	}
	idB := QCBDepositID(depB.ChainIDHash, depB.SrcChainID, depB.Vault, depB.Nonce)
	dgB, _ := QCBDepositDigest(depB)
	add("B.depositId", h(idB))
	add("B.depositDigest", h(dgB))

	// Vector C: EVM withdrawal (Sepolia, diana).
	wC := QCBWithdrawalFields{
		ChainIDHash: QCBChainIDHash("qorechain-diana"), Kind: QCBKindEVM, DstChainID: 11155111, Vault: vault,
		Nonce: 1, Token: [32]byte{}, Recipient: leftPad20(t, "0x3333333333333333333333333333333333333333"),
		Amount: sdkmath.NewIntFromUint64(500_000_000_000_000_000), Expiry: 1_800_000_000,
	}
	domC, _ := QCBDomainSeparator(wC.Kind, wC.DstChainID, wC.Vault)
	shC, _ := QCBWithdrawalStructHash(wC)
	dC, _ := QCBWithdrawalDigest(wC)
	add("C.domainSeparator", h(domC))
	add("C.structHash", h(shC))
	add("C.withdrawalDigest", h(dC))

	// Vector D: Solana withdrawal (devnet, diana).
	var owner [32]byte
	for i := range owner {
		owner[i] = byte(0x40 + i)
	}
	wD := QCBWithdrawalFields{
		ChainIDHash: QCBChainIDHash("qorechain-diana"), Kind: QCBKindSVM, DstChainID: 1399811150, Vault: prog,
		Nonce: 3, Token: mint, Recipient: owner, Amount: sdkmath.NewInt(1_000_000), Expiry: 1_800_000_000,
	}
	domD, _ := QCBDomainSeparator(wD.Kind, wD.DstChainID, wD.Vault)
	dD, _ := QCBWithdrawalDigest(wD)
	add("D.domainSeparator", h(domD))
	add("D.withdrawalDigest", h(dD))

	for _, l := range lines {
		t.Log(l)
	}
	pinned := map[string]string{
		"qoreChainIdHash(qorechain-vladi)": "0xa5e6a47efe86dc72136a0030d8c5229ee00333feeed7fd5ef2e4b392bb454b5f",
		"qoreChainIdHash(qorechain-diana)": "0xe863578802483e2432dbb42d54e2ab20486fd9ed8085beafe02ecb298d52e7ff",
		"A.depositId":                      "0x1243a54b8a438ba91f0c4dac5af509c4f1917729d48d1779e60ed2f373352df3",
		"A.depositDigest":                  "0x7fc91710ba595fbea01d44a9bd362d8f17f3b7e1ea8485ab04958b12e4500cb7",
		"B.depositId":                      "0xed08289a2ea9c6f37b7124191cc426e808bd7b88f7ef84e7928c5ccaf680fef9",
		"B.depositDigest":                  "0x3bd00788d023fe3500f9cd751f0b2d0ed916ca4395273b11bc8f040619c30e56",
		"C.withdrawalDigest":               "0xdf72a54270318d8ce86c8c358c9e6458a8afbcb42e5731946f683adfb6458c0d",
		"D.withdrawalDigest":               "0xba9e96a6ea91ae96c0abe8dd1908ea39a25e854f116db779d1c60e9cb12f3a94",
	}
	for k, want := range pinned {
		found := false
		for _, l := range lines {
			if l == k+" = "+want {
				found = true
			}
		}
		if !found {
			t.Errorf("vector %s changed, want %s", k, want)
		}
	}
}

func mustHexBytes(t *testing.T, s string) []byte {
	t.Helper()
	b, err := ParseHexBytes(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestQCBReleaseSlotVector(t *testing.T) {
	var d [32]byte
	d[31] = 1
	base := QCBReleaseBaseSlot()
	if base[31] != 0 {
		t.Fatal("ERC-7201 base slot must end in 0x00")
	}
	t.Logf("release base slot = 0x%x", base)
	t.Logf("release slot(digest=1) = 0x%x", QCBReleaseSlot(d))
	// Spec revision 5, section 9.6: pinned, and cross-checked against the
	// vaults' Foundry tests (qcb-contracts) and tools/slhgen release-slot.
	vc := mustHexBytes(t, "0xdf72a54270318d8ce86c8c358c9e6458a8afbcb42e5731946f683adfb6458c0d")
	var c [32]byte
	copy(c[:], vc)
	slotC := QCBReleaseSlot(c)
	marker := QCBReleaseMarkerSlot()
	for name, got := range map[string][]byte{
		"base slot":    base[:],
		"marker slot":  marker[:],
		"marker value": QCBReleaseMarkerValue[:],
		"slot(C)":      slotC[:],
	} {
		want := map[string]string{
			"base slot":    "6b807544c0bcac35e326fff80f72ccd7e295fe47e0dab257a180a74b8dc39f00",
			"marker slot":  "6b807544c0bcac35e326fff80f72ccd7e295fe47e0dab257a180a74b8dc39f01",
			"marker value": "e8041c271dbcc53b2ebcefd06b5f9c60d5f2e4e5174712ca68776e54b33e333e",
			"slot(C)":      "00ed67e8f67010a84f31b96184f6c3effaa98b89797c27738123e981654376b9",
		}[name]
		if fmt.Sprintf("%x", got) != want {
			t.Fatalf("%s = %x, want %s", name, got, want)
		}
	}
	s1 := QCBReleaseSlot(d)
	if h := fmt.Sprintf("%x", s1); h[:4] != "6f9d" || h[60:] != "c2a9" {
		t.Fatalf("slot(digest=1) = %s", h)
	}
}
