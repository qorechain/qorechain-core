package types

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"

	sdkmath "cosmossdk.io/math"
	"golang.org/x/crypto/sha3"
)

// QCB wire formats, v1 (v3.2.9). This file is the reference encoder for
// The EVM vault, the Solana program, the
// attestor and the watchtower must produce exactly these bytes. Every hashed
// struct is the Solidity ABI encoding of static fields (one 32-byte word per
// field) hashed with Keccak-256.

// Keccak256 is the Ethereum Keccak-256.
func Keccak256(parts ...[]byte) [32]byte {
	h := sha3.NewLegacyKeccak256()
	for _, p := range parts {
		h.Write(p)
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

// Domain tags and type hashes (QCB-WIRE-SPEC 1.4).
const (
	QCBDepositIDTagString        = "qcb-deposit-id-v1"
	QCBDepositTypeString         = "QCBDeposit(bytes32 qoreChainIdHash,uint64 srcChainId,bytes32 vault,uint64 nonce,bytes32 token,bytes32 recipient,uint256 amount,bytes32 srcTxRefHash)"
	QCBWithdrawalTypeString      = "QCBWithdrawal(bytes32 qoreChainIdHash,uint64 nonce,bytes32 token,bytes32 recipient,uint256 amount,uint64 expiry)"
	QCBEIP712DomainEVMTypeString = "EIP712Domain(string name,string version,uint256 chainId,address verifyingContract)"
	QCBEIP712DomainSVMTypeString = "EIP712Domain(string name,string version,uint256 chainId,bytes32 salt)"
	QCBDomainName                = "QoreChain Bridge"
	QCBDomainVersion             = "1"
	QCBAttestationPrefix         = "qorechain-bridge-attestation-v3"
)

// Route kinds.
const (
	QCBKindEVM = "evm"
	QCBKindSVM = "svm"
)

// Attestation kinds (QCB-WIRE-SPEC 4).
const (
	QCBAttestDeposit               uint32 = 1
	QCBAttestWithdrawalAuthorize   uint32 = 2
	QCBAttestWithdrawalExecuted    uint32 = 3
	QCBAttestWithdrawalNotExecuted uint32 = 4
	// QCBAttestEthCheckpoint co-signs a finalized Ethereum beacon header the
	// light client stored: subject = its hash_tree_root (the block root), body
	// = BE64(slot) || genesis_validators_root. A deposit proof may only hang
	// from a checkpoint the attestor quorum co-signed (the ML-DSA-87 factor of
	// the light-client path, QCB-WIRE-SPEC 2.6 and 4).
	QCBAttestEthCheckpoint uint32 = 5
)

// Not-executed reasons.
const (
	QCBReasonExpired   uint32 = 1
	QCBReasonCancelled uint32 = 2
	// QCBReasonVaultStopped: the vault did not pay for a bridge-side cause
	// (its guardian cancelled the release, it was paused through expiry, its
	// own caps or minimum refused it, the committee was rotated). Accepted
	// after expiry plus grace; a refund for it returns the fee.
	QCBReasonVaultStopped uint32 = 3
)

var (
	qcbDepositIDTag            = Keccak256([]byte(QCBDepositIDTagString))
	qcbDepositTypeHash         = Keccak256([]byte(QCBDepositTypeString))
	qcbWithdrawalTypeHash      = Keccak256([]byte(QCBWithdrawalTypeString))
	qcbEIP712DomainEVMTypeHash = Keccak256([]byte(QCBEIP712DomainEVMTypeString))
	qcbEIP712DomainSVMTypeHash = Keccak256([]byte(QCBEIP712DomainSVMTypeString))
	qcbDomainNameHash          = Keccak256([]byte(QCBDomainName))
	qcbDomainVersionHash       = Keccak256([]byte(QCBDomainVersion))
)

// maxUint256 bounds every amount the wire carries.
var maxUint256 = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))

// QCBChainIDHash is keccak256(utf8(chain-id)) (QCB-WIRE-SPEC 1.1).
func QCBChainIDHash(chainID string) [32]byte { return Keccak256([]byte(chainID)) }

func wordUint64(v uint64) []byte {
	w := make([]byte, 32)
	binary.BigEndian.PutUint64(w[24:], v)
	return w
}

func wordUint256(v sdkmath.Int) ([]byte, error) {
	b := v.BigInt()
	if b.Sign() < 0 || b.Cmp(maxUint256) > 0 {
		return nil, fmt.Errorf("amount %s does not fit uint256", v)
	}
	w := make([]byte, 32)
	b.FillBytes(w)
	return w, nil
}

// ParseHex32 parses a 32-byte value given as 64 hex characters, with or
// without 0x, in either case. The canonical form (FormatHex32) is lower case
// without 0x.
func ParseHex32(s string) ([32]byte, error) {
	var out [32]byte
	b, err := ParseHexBytes(s)
	if err != nil {
		return out, err
	}
	if len(b) != 32 {
		return out, fmt.Errorf("want 32 bytes, got %d", len(b))
	}
	copy(out[:], b)
	return out, nil
}

// ParseHexBytes parses hex with an optional 0x prefix.
func ParseHexBytes(s string) ([]byte, error) {
	s = strings.TrimPrefix(strings.TrimPrefix(s, "0x"), "0X")
	if len(s)%2 != 0 {
		return nil, fmt.Errorf("odd hex length")
	}
	return hex.DecodeString(s)
}

// FormatHex32 is the canonical text form of a 32-byte value.
func FormatHex32(b [32]byte) string { return hex.EncodeToString(b[:]) }

// CanonicalHex32 parses and re-formats, so every stored value has one form.
func CanonicalHex32(s string) (string, error) {
	b, err := ParseHex32(s)
	if err != nil {
		return "", err
	}
	return FormatHex32(b), nil
}

// QCBDepositID is the replay key of a deposit (QCB-WIRE-SPEC 2.3).
func QCBDepositID(chainIDHash [32]byte, srcChainID uint64, vault [32]byte, nonce uint64) [32]byte {
	return Keccak256(qcbDepositIDTag[:], chainIDHash[:], wordUint64(srcChainID), vault[:], wordUint64(nonce))
}

// QCBDepositFields are the decoded fields of a canonical deposit.
type QCBDepositFields struct {
	ChainIDHash [32]byte
	SrcChainID  uint64
	Vault       [32]byte
	Nonce       uint64
	Token       [32]byte
	Recipient   [32]byte
	Amount      sdkmath.Int
	SrcTxRef    []byte
}

// QCBDepositDigest is what deposit attestations sign (QCB-WIRE-SPEC 2.4).
func QCBDepositDigest(f QCBDepositFields) ([32]byte, error) {
	amt, err := wordUint256(f.Amount)
	if err != nil {
		return [32]byte{}, err
	}
	ref := Keccak256(f.SrcTxRef)
	return Keccak256(qcbDepositTypeHash[:], f.ChainIDHash[:], wordUint64(f.SrcChainID), f.Vault[:],
		wordUint64(f.Nonce), f.Token[:], f.Recipient[:], amt, ref[:]), nil
}

// QCBWithdrawalFields are the fields of a withdrawal digest.
type QCBWithdrawalFields struct {
	ChainIDHash [32]byte
	Kind        string // QCBKindEVM or QCBKindSVM
	DstChainID  uint64
	Vault       [32]byte
	Nonce       uint64
	Token       [32]byte
	Recipient   [32]byte
	Amount      sdkmath.Int
	Expiry      uint64
}

// QCBDomainSeparator is the EIP-712 domain separator of a vault
// (QCB-WIRE-SPEC 3.3). EVM vaults use the standard verifyingContract form,
// which requires the vault word to hold a left-padded 20-byte address; the
// Solana program uses salt = program id.
func QCBDomainSeparator(kind string, dstChainID uint64, vault [32]byte) ([32]byte, error) {
	switch kind {
	case QCBKindEVM:
		for _, b := range vault[:12] {
			if b != 0 {
				return [32]byte{}, fmt.Errorf("evm vault must be a left-padded 20-byte address")
			}
		}
		return Keccak256(qcbEIP712DomainEVMTypeHash[:], qcbDomainNameHash[:], qcbDomainVersionHash[:],
			wordUint64(dstChainID), vault[:]), nil
	case QCBKindSVM:
		return Keccak256(qcbEIP712DomainSVMTypeHash[:], qcbDomainNameHash[:], qcbDomainVersionHash[:],
			wordUint64(dstChainID), vault[:]), nil
	}
	return [32]byte{}, fmt.Errorf("unknown route kind %q", kind)
}

// QCBWithdrawalStructHash is the EIP-712 struct hash (QCB-WIRE-SPEC 3.2).
func QCBWithdrawalStructHash(f QCBWithdrawalFields) ([32]byte, error) {
	amt, err := wordUint256(f.Amount)
	if err != nil {
		return [32]byte{}, err
	}
	return Keccak256(qcbWithdrawalTypeHash[:], f.ChainIDHash[:], wordUint64(f.Nonce), f.Token[:],
		f.Recipient[:], amt, wordUint64(f.Expiry)), nil
}

// QCBWithdrawalDigest is the digest the classical committee signs and the
// id of the withdrawal everywhere (QCB-WIRE-SPEC 3.3).
func QCBWithdrawalDigest(f QCBWithdrawalFields) ([32]byte, error) {
	dom, err := QCBDomainSeparator(f.Kind, f.DstChainID, f.Vault)
	if err != nil {
		return [32]byte{}, err
	}
	sh, err := QCBWithdrawalStructHash(f)
	if err != nil {
		return [32]byte{}, err
	}
	return Keccak256([]byte{0x19, 0x01}, dom[:], sh[:]), nil
}

// QCBAttestationSignBytes is the ML-DSA-87 payload of a v3 attestation
// (QCB-WIRE-SPEC 4).
func QCBAttestationSignBytes(chainID string, kind uint32, subject [32]byte, body []byte) []byte {
	out := make([]byte, 0, len(QCBAttestationPrefix)+8+len(chainID)+1+32+len(body))
	out = append(out, QCBAttestationPrefix...)
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(chainID)))
	out = append(out, n[:]...)
	out = append(out, chainID...)
	out = append(out, byte(kind))
	out = append(out, subject[:]...)
	return append(out, body...)
}

// Vault release state (QCB-WIRE-SPEC 3.9). The EVM vault keeps
// mapping(bytes32 withdrawalDigest => uint8 state) in the ERC-7201 namespace
// "qorechain.qcb.vault.releases"; QoreChain reads it with a light-client
// storage proof before an ethereum refund.
const (
	QCBReleaseNamespace         = "qorechain.qcb.vault.releases"
	QCBReleaseStateNone   uint8 = 0
	QCBReleaseStateQueued uint8 = 1
	QCBReleaseStateDone   uint8 = 2
	QCBReleaseStateCancel uint8 = 3
)

// QCBReleaseBaseSlot is the ERC-7201 base slot of the release mapping:
// keccak256(abi.encode(uint256(keccak256(namespace)) - 1)) & ~bytes32(uint256(0xff)).
func QCBReleaseBaseSlot() [32]byte {
	h := Keccak256([]byte(QCBReleaseNamespace))
	n := new(big.Int).SetBytes(h[:])
	n.Sub(n, big.NewInt(1))
	var w [32]byte
	n.FillBytes(w[:])
	base := Keccak256(w[:])
	base[31] = 0
	return base
}

// QCBReleaseSlot is the storage slot of one digest's release state:
// keccak256(abi.encode(digest, baseSlot)), the Solidity mapping rule.
func QCBReleaseSlot(digest [32]byte) [32]byte {
	base := QCBReleaseBaseSlot()
	return Keccak256(digest[:], base[:])
}

// Release-state layout marker (pinned in spec revision
// 5 to what the vaults ship). A proof of "never released" must show the
// release mapping is really in use in the account: the vault's initialize
// writes QCBReleaseMarkerValue at QCBReleaseMarkerSlot (the namespace base
// slot plus one, the second word of the ERC-7201 struct; the first is the
// release mapping) and keeps it across upgrades, and a release-state proof
// carries a storage proof of that word too. Any other value there, or none,
// means the account does not use this layout, and nothing is proven.
var QCBReleaseMarkerValue = Keccak256([]byte("qorechain.qcb.vault.releases.layout.v1"))

// QCBReleaseMarkerSlot is QCBReleaseBaseSlot() + 1.
func QCBReleaseMarkerSlot() [32]byte {
	base := QCBReleaseBaseSlot()
	n := new(big.Int).SetBytes(base[:])
	n.Add(n, big.NewInt(1))
	var out [32]byte
	n.FillBytes(out[:])
	return out
}
