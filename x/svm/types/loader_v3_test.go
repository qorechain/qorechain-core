package types

import (
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"
)

// Vectors from an unmodified solana-cli 4.0.2:
// solana find-program-derived-address BPFLoaderUpgradeab1e11111111111111111111111 pubkey:<program>
func TestLoaderProgramDataAddressMatchesSolana(t *testing.T) {
	for prog, want := range map[string]string{
		"TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA": "3gvYRKWyXRR9xKWe1ZjPhLY5ZJRN7KDB4rFZFGoJfFk2",
		"11111111111111111111111111111111":            "5ReXsszTZPmCZuH7wHPoEkxqRq3Bb1xWWcim13zDH6LX",
	} {
		p, err := Base58Decode(prog)
		if err != nil {
			t.Fatal(err)
		}
		if got := Base58Encode(LoaderProgramDataAddress(p)); got != want {
			t.Fatalf("programdata of %s: %s, want %s", prog, got, want)
		}
	}
}

func TestLoaderStateRoundTrip(t *testing.T) {
	var auth [32]byte
	auth[0], auth[31] = 7, 9
	buf := make([]byte, LoaderBufferMetadataSize+10)
	PutLoaderBufferState(buf, true, auth)
	s, err := DecodeLoaderState(buf)
	if err != nil || s.Tag != LoaderStateBuffer || !s.HasAuthority || s.Authority != auth {
		t.Fatalf("buffer: %+v %v", s, err)
	}
	PutLoaderBufferState(buf, false, auth)
	if s, err = DecodeLoaderState(buf); err != nil || s.HasAuthority || buf[5] != 0 {
		t.Fatalf("buffer none: %+v %v", s, err)
	}
	pd := make([]byte, LoaderProgramDataMetadataSize)
	PutLoaderProgramDataState(pd, 77, true, auth)
	if s, err = DecodeLoaderState(pd); err != nil || s.Tag != LoaderStateProgramData || s.Slot != 77 || s.Authority != auth {
		t.Fatalf("programdata: %+v %v", s, err)
	}
	if s, err = DecodeLoaderState(LoaderProgramState(auth)); err != nil || s.ProgramData != auth {
		t.Fatalf("program: %+v %v", s, err)
	}
}

func TestLoaderStateRefusals(t *testing.T) {
	elf := []byte{0x7f, 'E', 'L', 'F', 2, 1, 1, 0}
	for name, d := range map[string][]byte{
		"raw v3.2.8 ELF":        elf,
		"short":                 {1, 0},
		"buffer truncated":      {1, 0, 0, 0, 1, 2},
		"bad option byte":       append([]byte{1, 0, 0, 0, 2}, make([]byte, 32)...),
		"program truncated":     {2, 0, 0, 0, 1},
		"programdata truncated": append([]byte{3, 0, 0, 0}, make([]byte, 8)...),
		"unknown tag":           {9, 0, 0, 0},
	} {
		if _, err := DecodeLoaderState(d); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}

func TestLoaderInstructionDecode(t *testing.T) {
	w := make([]byte, 16, 19)
	binary.LittleEndian.PutUint32(w[0:], LoaderIxWrite)
	binary.LittleEndian.PutUint32(w[4:], 5)
	binary.LittleEndian.PutUint64(w[8:], 3)
	w = append(w, 1, 2, 3)
	ix, err := DecodeLoaderInstruction(w)
	if err != nil || ix.Offset != 5 || len(ix.Bytes) != 3 {
		t.Fatalf("write: %+v %v", ix, err)
	}
	if _, err := DecodeLoaderInstruction(w[:len(w)-1]); err == nil {
		t.Fatal("write with a wrong length accepted")
	}
	d := make([]byte, 12)
	binary.LittleEndian.PutUint32(d, LoaderIxDeployWithMaxDataLen)
	binary.LittleEndian.PutUint64(d[4:], 1000)
	if ix, err = DecodeLoaderInstruction(d); err != nil || ix.MaxDataLen != 1000 {
		t.Fatalf("deploy: %+v %v", ix, err)
	}
	for name, b := range map[string][]byte{
		"trailing byte":   append(append([]byte{}, d...), 0),
		"unknown":         {10, 0, 0, 0},
		"close with data": {5, 0, 0, 0, 1},
		"empty":           {},
	} {
		if _, err := DecodeLoaderInstruction(b); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}

// One account twice in one instruction: the loader has no parser exception of
// its own (the general rule covers it). Without duplicate
// accounts a repeat is refused for every program, the loader included; with
// them (ParseSolanaTransactionDup, svm-solana-duplicate-accounts) the loader
// instruction solana program deploy sends (fee payer = payer = authority)
// parses like any other.
func TestSolanaTx_RepeatedIndexFollowsTheGeneralRule(t *testing.T) {
	build := func(program [32]byte) []byte {
		var payer, other [32]byte
		payer[0], other[0] = 1, 2
		msg := []byte{1, 0, 2}
		msg = AppendShortvec(msg, 3)
		msg = append(append(append(msg, payer[:]...), other[:]...), program[:]...)
		msg = append(msg, make([]byte, 32)...) // blockhash
		msg = AppendShortvec(msg, 1)
		msg = append(msg, 2)
		msg = AppendShortvec(msg, 2)
		msg = append(msg, 0, 0) // payer twice
		msg = AppendShortvec(msg, 0)
		out := AppendShortvec(nil, 1)
		out = append(out, make([]byte, 64)...)
		return append(out, msg...)
	}
	for _, p := range [][32]byte{LoaderV3ProgramID, SPLTokenAddress} {
		if _, err := ParseSolanaTransaction(build(p)); err == nil {
			t.Fatalf("repeated account accepted without duplicate accounts (program %x)", p[:4])
		}
		if _, err := ParseSolanaTransactionDup(build(p)); err != nil {
			t.Fatalf("repeated account refused with duplicate accounts (program %x): %v", p[:4], err)
		}
	}
}

// Every x/svm store key family starts with its own byte, so no prefix
// iteration can read another family's keys (the Solana signature cache used
// to share 0x20/0x21 with the custody liability keys).
func TestStoreKeyPrefixesDistinct(t *testing.T) {
	all := map[string][]byte{
		"account": AccountKeyPrefix, "program": ProgramKeyPrefix, "addrmap": AddrMapKeyPrefix,
		"rentepoch": RentEpochKey, "params": ParamsKey, "slot": SlotKey, "blockhash": RecentBlockhashPrefix,
		"txrecord": TxRecordPrefix, "txbyseq": TxBySeqPrefix, "addrtx": AddrTxPrefix, "txseq": TxSeqCounterKey,
		"dust": DustKeyPrefix, "consumedauth": ConsumedAuthPrefix, "consumedbyslot": ConsumedAuthBySlotPrefix,
		"liability": CustodyLiabilityKey, "window": CustodyWindowKey, "summary": CustodySummaryLiabilityKey,
		"solsig": SolanaSigPrefix, "solsigslot": SolanaSigBySlotPrefix, "solmsg": SolanaMsgPrefix,
		"loaderdata": LoaderProgramOfDataPrefix, "loaderchunk": LoaderBufferChunkPrefix,
		"loaderchunkset": LoaderChunkSetPrefix, "loaderchunkseq": LoaderChunkSetSeqKey, "loaderchunkgc": LoaderChunkGCPrefix, "loaderinstall": LoaderInstallPrefix,
		"holds": SolanaHoldPrefix, "sysvarepoch": SysvarEpochStartKey, "ownerindex": OwnerIndexPrefix, "ownerindexbuilt": OwnerIndexBuiltKey,
	}
	seen := map[byte]string{}
	for name, p := range all {
		if len(p) != 1 {
			t.Fatalf("%s prefix is %d bytes", name, len(p))
		}
		if o, ok := seen[p[0]]; ok {
			t.Fatalf("%s and %s share prefix 0x%02x", name, o, p[0])
		}
		seen[p[0]] = name
	}
	// The v3.2.8 custody keys did not move (live state).
	if CustodyLiabilityKey[0] != 0x20 || CustodyWindowKey[0] != 0x21 {
		t.Fatal("v3.2.8 custody keys moved")
	}
}

// Records of every account but a chunked loader buffer encode exactly as
// before v3.2.9 (the new fields are omitted when zero).
func TestNewFieldsOmittedWhenZero(t *testing.T) {
	bz, _ := json.Marshal(SVMAccount{Lamports: 1})
	if strings.Contains(string(bz), "chunked") {
		t.Fatalf("account record carries the chunked field: %s", bz)
	}
	bz, _ = json.Marshal(ProgramMeta{DeploySlot: 1})
	if strings.Contains(string(bz), "visible_from_slot") {
		t.Fatalf("program meta carries visible_from_slot: %s", bz)
	}
}
