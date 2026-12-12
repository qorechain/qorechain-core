package types

import (
	"encoding/binary"
	"fmt"
)

const (
	// ModuleName defines the module name for the SVM runtime
	ModuleName = "svm"

	// StoreKey defines the primary module store key
	StoreKey = ModuleName

	// RouterKey defines the module's message routing key
	RouterKey = ModuleName

	// MemStoreKey defines the in-memory store key
	MemStoreKey = "mem_svm"
)

// KVStore key prefixes for the SVM module
var (
	// AccountKeyPrefix stores SVM accounts: 0x01 | 32-byte-addr -> SVMAccount
	AccountKeyPrefix = []byte{0x01}

	// ProgramKeyPrefix stores program metadata: 0x02 | 32-byte-addr -> ProgramMeta
	ProgramKeyPrefix = []byte{0x02}

	// AddrMapKeyPrefix maps native addresses to SVM addresses: 0x03 | 20-byte-cosmos-addr -> [32]byte
	AddrMapKeyPrefix = []byte{0x03}

	// RentEpochKey stores the current rent epoch: single key -> uint64
	RentEpochKey = []byte{0x04}

	// ParamsKey stores module parameters: single key -> Params
	ParamsKey = []byte{0x05}

	// SlotKey stores the current SVM slot: single key -> uint64
	SlotKey = []byte{0x06}

	// RecentBlockhashPrefix stores recent blockhashes: 0x07 | height(8 bytes) -> [32]byte
	RecentBlockhashPrefix = []byte{0x07}

	// TxRecordPrefix stores SVM transaction records: 0x08 | signature -> SVMTxRecord
	TxRecordPrefix = []byte{0x08}

	// TxBySeqPrefix maps a monotonic sequence to a signature (for pruning):
	// 0x09 | seq(8 bytes) -> signature
	TxBySeqPrefix = []byte{0x09}

	// AddrTxPrefix indexes signatures by involved address, newest-first:
	// 0x0A | 32-byte-addr | invSeq(8 bytes) | signature -> {1}
	AddrTxPrefix = []byte{0x0A}

	// TxSeqCounterKey stores the next transaction sequence: single key -> uint64
	TxSeqCounterKey = []byte{0x0B}

	// DustKeyPrefix stores sub-uqor lamport dust per SVM address so no value is
	// lost when converting between the uqor (x/bank) and lamport (SVM) ledgers:
	// 0x0C | 32-byte-addr -> uint64 (big-endian, 0..LamportsPerUqor-1)
	DustKeyPrefix = []byte{0x0C}

	// ConsumedAuthPrefix records authenticator digests that have already been
	// executed, so the same signed authorisation cannot run twice:
	// 0x0D | 32-byte-digest -> slot(8 bytes, big-endian)
	//
	// WHY THIS EXISTS. A recent blockhash bounds how LONG an authorisation stays
	// valid; it does not bound how MANY times it can be used inside that window.
	// Solana closes that with a status cache of recent signatures, and without the
	// equivalent the freshness window is a replay window. See also
	// ConsumedAuthBySlotPrefix, which exists only so the set can be pruned.
	ConsumedAuthPrefix = []byte{0x0D}

	// ConsumedAuthBySlotPrefix indexes consumed digests by the slot they were
	// consumed at, so entries can be dropped once their blockhash leaves the
	// window: 0x0E | slot(8 bytes, big-endian) | 32-byte-digest -> {1}
	ConsumedAuthBySlotPrefix = []byte{0x0E}

	// CustodyLiabilityKey holds the running SVM liability above rent reserves
	// in lamports (svm-custody-liability-window): single key -> decimal string.
	CustodyLiabilityKey = []byte{0x20}

	// CustodyWindowKey holds the current custody window: single key ->
	// start height(8, big-endian) | net growth in lamports (decimal string).
	CustodyWindowKey = []byte{0x21}

	// CustodySummaryLiabilityKey holds the liability (decimal lamports) at the
	// previous block's svm_custody_summary (svm-custody-growth-signal).
	CustodySummaryLiabilityKey = []byte{0x22}
)

// ConsumedAuthKey returns the store key recording that an authenticator digest
// has been used.
func ConsumedAuthKey(digest []byte) []byte {
	key := make([]byte, 0, 1+len(digest))
	key = append(key, ConsumedAuthPrefix...)
	return append(key, digest...)
}

// ConsumedAuthBySlotKey returns the pruning-index key for a consumed digest.
func ConsumedAuthBySlotKey(slot uint64, digest []byte) []byte {
	key := make([]byte, 0, 1+8+len(digest))
	key = append(key, ConsumedAuthBySlotPrefix...)
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], slot)
	key = append(key, b[:]...)
	return append(key, digest...)
}

// ConsumedAuthSlotPrefixKey returns the prefix covering every consumed digest
// recorded at a given slot.
func ConsumedAuthSlotPrefixKey(slot uint64) []byte {
	key := make([]byte, 0, 1+8)
	key = append(key, ConsumedAuthBySlotPrefix...)
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], slot)
	return append(key, b[:]...)
}

// DustKey returns the store key for an SVM address's sub-uqor lamport dust.
func DustKey(addr [32]byte) []byte {
	key := make([]byte, 1, 1+32)
	key[0] = DustKeyPrefix[0]
	return append(key, addr[:]...)
}

// TxRecordKey returns the store key for an SVM transaction record by signature.
func TxRecordKey(signature []byte) []byte {
	key := make([]byte, 1, 1+len(signature))
	key[0] = TxRecordPrefix[0]
	return append(key, signature...)
}

// TxBySeqKey returns the store key mapping a sequence number to a signature.
func TxBySeqKey(seq uint64) []byte {
	key := make([]byte, 1, 1+8)
	key[0] = TxBySeqPrefix[0]
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, seq)
	return append(key, b...)
}

// AddrTxIterPrefix returns the iteration prefix for an address's tx index.
func AddrTxIterPrefix(addr [32]byte) []byte {
	key := make([]byte, 1, 1+32)
	key[0] = AddrTxPrefix[0]
	return append(key, addr[:]...)
}

// AddrTxKey returns the per-address tx-index key. invSeq = MaxUint64 - seq so
// that ascending iteration yields newest-first ordering.
func AddrTxKey(addr [32]byte, invSeq uint64, signature []byte) []byte {
	prefix := AddrTxIterPrefix(addr)
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, invSeq)
	key := append(prefix, b...)
	return append(key, signature...)
}

// AccountKey returns the store key for an SVM account
func AccountKey(addr [32]byte) []byte {
	key := make([]byte, 1, 1+32)
	key[0] = AccountKeyPrefix[0]
	return append(key, addr[:]...)
}

// ProgramKey returns the store key for a program's metadata
func ProgramKey(addr [32]byte) []byte {
	key := make([]byte, 1, 1+32)
	key[0] = ProgramKeyPrefix[0]
	return append(key, addr[:]...)
}

// AddrMapKey returns the store key for a native-to-SVM address mapping.
// cosmosAddr must be exactly 20 bytes.
func AddrMapKey(cosmosAddr []byte) []byte {
	if len(cosmosAddr) != 20 {
		panic(fmt.Sprintf("AddrMapKey expects 20-byte address, got %d", len(cosmosAddr)))
	}
	key := make([]byte, 1, 1+20)
	key[0] = AddrMapKeyPrefix[0]
	return append(key, cosmosAddr...)
}

// RecentBlockhashKey returns the store key for a recent blockhash at a given height
func RecentBlockhashKey(height uint64) []byte {
	key := make([]byte, 1, 1+8)
	key[0] = RecentBlockhashPrefix[0]
	heightBytes := make([]byte, 8)
	binary.BigEndian.PutUint64(heightBytes, height)
	return append(key, heightBytes...)
}

// Solana wire-format transaction status cache (v3.2.9, svm-solana-wire-tx).
var (
	// SolanaSigPrefix records every Solana transaction the ante handler
	// admitted while its blockhash can still be accepted:
	// 0x5A | signature(64) -> SolanaSigRecord (binary, see EncodeSolanaSigRecord).
	//
	// Not 0x20/0x21: those are CustodyLiabilityKey and CustodyWindowKey
	// (v3.2.8, live state), and a prefix iteration over a byte shared by two
	// kinds of keys would read both. Nothing below the v3.2.9 plan height
	// writes these keys (svm-solana-wire-tx), so no state moves.
	SolanaSigPrefix = []byte{0x5A}
	// SolanaSigBySlotPrefix indexes the records by admission slot for pruning:
	// 0x5B | slot(8, big-endian) | signature(64) -> {1}
	SolanaSigBySlotPrefix = []byte{0x5B}
)

// SolanaSigKey is the status cache key of a Solana signature.
func SolanaSigKey(sig [64]byte) []byte {
	return append(append(make([]byte, 0, 65), SolanaSigPrefix...), sig[:]...)
}

// SolanaSigBySlotKey is the pruning index key.
func SolanaSigBySlotKey(slot uint64, sig [64]byte) []byte {
	return append(SolanaSigSlotPrefixKey(slot), sig[:]...)
}

// SolanaSigSlotPrefixKey is the pruning prefix of one slot.
func SolanaSigSlotPrefixKey(slot uint64) []byte {
	key := make([]byte, 0, 1+8+64)
	key = append(key, SolanaSigBySlotPrefix...)
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], slot)
	return append(key, b[:]...)
}

// SolanaMsgPrefix records the message of every Solana transaction the ante
// handler admitted while its blockhash can still be accepted, as Agave's
// status cache does (a message is processed once, whatever signature it
// carries): 0x5D | sha256(message)(32) -> signature(64). Pruned with the
// signature record. Nothing below the v3.2.9 plan height writes these keys
// (svm-solana-wire-tx).
var SolanaMsgPrefix = []byte{0x5D}

// SolanaMsgKey is the status cache key of a Solana message.
func SolanaMsgKey(msgHash [32]byte) []byte {
	return append(append(make([]byte, 0, 33), SolanaMsgPrefix...), msgHash[:]...)
}

// Solana transaction statuses in the cache.
const (
	SolanaSigStatusAdmitted byte = 0 // fee charged; not (yet) executed successfully
	SolanaSigStatusExecuted byte = 1 // executed successfully
)

// SolanaSigRecord is what the status cache holds for one signature.
type SolanaSigRecord struct {
	Slot        uint64
	MessageHash [32]byte
	// CarrierTxHash is sha256 of the Cosmos transaction whose ante handler
	// admitted it; only that transaction may execute it.
	CarrierTxHash [32]byte
	Status        byte
}

// EncodeSolanaSigRecord is slot(8) | message hash(32) | carrier hash(32) | status(1).
func EncodeSolanaSigRecord(r SolanaSigRecord) []byte {
	b := make([]byte, 0, 73)
	b = binary.BigEndian.AppendUint64(b, r.Slot)
	b = append(b, r.MessageHash[:]...)
	b = append(b, r.CarrierTxHash[:]...)
	return append(b, r.Status)
}

// DecodeSolanaSigRecord reverses EncodeSolanaSigRecord.
func DecodeSolanaSigRecord(b []byte) (SolanaSigRecord, bool) {
	var r SolanaSigRecord
	if len(b) != 73 {
		return r, false
	}
	r.Slot = binary.BigEndian.Uint64(b[:8])
	copy(r.MessageHash[:], b[8:40])
	copy(r.CarrierTxHash[:], b[40:72])
	r.Status = b[72]
	return r, true
}

// BPF Upgradeable Loader (v3.2.9, svm-upgradeable-loader).
var (
	// LoaderProgramOfDataPrefix maps a ProgramData account to its program, so
	// SetAuthority and Close of a ProgramData can keep ProgramMeta current:
	// 0x30 | programdata(32) -> program(32).
	LoaderProgramOfDataPrefix = []byte{0x30}
)

// LoaderProgramOfDataKey is the ProgramData -> program index key.
func LoaderProgramOfDataKey(programData [32]byte) []byte {
	return append(append(make([]byte, 0, 33), LoaderProgramOfDataPrefix...), programData[:]...)
}

// Chunked loader accounts (v3.2.9, svm-upgradeable-loader): a Buffer and a
// ProgramData keep only their metadata (37 or 45 bytes) in the account record
// (Data the metadata, DataLen the full length, Chunked set); the payload after
// it lives in a chunk set, fixed-size chunks under a set id (an absent chunk
// is zeros). An account names its set through LoaderChunkSetPrefix; a set id
// is allocated once (LoaderChunkSetSeqKey) and never reused, so an account
// re-created at the same address never sees an earlier payload. A Deploy or
// Upgrade hands the buffer's set to the ProgramData (no copy); a set nobody
// names any more is queued (LoaderChunkGCPrefix) and its chunks are deleted a
// bounded number per block.
//
//	0x31 | set id(8) | chunk index(4)  -> chunk bytes (LoaderBufferChunkSize, the last one shorter)
//	0x32 | account(32)                 -> set id(8) | content digest(32) | paid bytes(8)
//	0x34                               -> the next set id(8)
//	0x35 | set id(8)                   -> {1}: a set to delete
//	0x36 | set id(8)                   -> install admissions(8) | Solana signature of the last(64)
//
// 0x36: a Deploy or Upgrade reads and verifies its buffer's
// payload without a per-byte charge only in the first transaction admitted to
// install that set; the admission (ante, kept when execution fails) counts
// them. It is deleted with the set.
var (
	LoaderBufferChunkPrefix = []byte{0x31}
	LoaderChunkSetPrefix    = []byte{0x32}
	LoaderChunkSetSeqKey    = []byte{0x34}
	LoaderChunkGCPrefix     = []byte{0x35}
	LoaderInstallPrefix     = []byte{0x36}
)

// LoaderInstallKey is the install-admission record of a set.
func LoaderInstallKey(set uint64) []byte {
	return binary.BigEndian.AppendUint64(append(make([]byte, 0, 9), LoaderInstallPrefix...), set)
}

// LoaderBufferChunkSize is the size of one stored chunk.
const LoaderBufferChunkSize = 1024

// LoaderChunksPrefixOf is the chunk prefix of one set.
func LoaderChunksPrefixOf(set uint64) []byte {
	return binary.BigEndian.AppendUint64(append(make([]byte, 0, 9), LoaderBufferChunkPrefix...), set)
}

// LoaderBufferChunkKey is the key of one chunk of a set.
func LoaderBufferChunkKey(set uint64, index uint32) []byte {
	return binary.BigEndian.AppendUint32(LoaderChunksPrefixOf(set), index)
}

// LoaderChunkSetKey is the key naming an account's chunk set.
func LoaderChunkSetKey(account [32]byte) []byte {
	return append(append(make([]byte, 0, 33), LoaderChunkSetPrefix...), account[:]...)
}

// LoaderChunkGCKey queues a set for deletion.
func LoaderChunkGCKey(set uint64) []byte {
	return binary.BigEndian.AppendUint64(append(make([]byte, 0, 9), LoaderChunkGCPrefix...), set)
}

// OwnerIndexPrefix indexes the account store by owner (v3.2.9,
// svm-account-owner-index): 0x60 | owner(32) | address(32) -> {1}.
var OwnerIndexPrefix = []byte{0x60}

// OwnerIndexBuiltKey marks that the owner index was built for the accounts
// stored before the switch (svm-account-owner-index).
var OwnerIndexBuiltKey = []byte{0x61}

// OwnerIndexKey is the index entry of an account.
func OwnerIndexKey(owner, addr [32]byte) []byte {
	key := make([]byte, 0, 65)
	key = append(key, OwnerIndexPrefix...)
	key = append(key, owner[:]...)
	return append(key, addr[:]...)
}

// OwnerIndexOwnerPrefix covers every account of one owner.
func OwnerIndexOwnerPrefix(owner [32]byte) []byte {
	return append(append(make([]byte, 0, 33), OwnerIndexPrefix...), owner[:]...)
}
