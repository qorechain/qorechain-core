package types

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"math"
	"testing"
)

// The expected bytes below were produced by the agave crates themselves
// (bincode 1.3.3 over solana-clock / solana-rent / solana-epoch-schedule /
// solana-slot-hashes 3.x, and solana-instructions-sysvar 3.0.1
// construct_instructions_data + store_current_index_checked), so these tests
// pin our serialization to Solana's.

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func sampleValues() SysvarValues {
	var h1, h2 [32]byte
	for i := range h1 {
		h1[i], h2[i] = 0x11, 0x22
	}
	return SysvarValues{
		Clock:         ClockSysvar{Slot: 1000, EpochStartTimestamp: 1_700_000_000, Epoch: 0, LeaderScheduleEpoch: 1, UnixTimestamp: 1_700_000_123},
		Rent:          RentSysvar{LamportsPerByteYear: 3480, ExemptionThresholdBits: math.Float64bits(2.0)},
		EpochSchedule: ChainEpochSchedule(),
		SlotHashes:    []SlotHash{{999, h1}, {998, h2}},
		EpochRewards: EpochRewardsSysvar{DistributionStartingBlockHeight: 1, NumPartitions: 2, ParentBlockhash: [32]byte{3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3},
			TotalPointsLo: 4, TotalRewards: 5, DistributedRewards: 6, Active: true},
		LastRestartSlot:      7,
		LamportsPerSignature: SolanaLamportsPerSignature,
	}
}

func TestSysvarBincodeMatchesAgave(t *testing.T) {
	v := sampleValues()
	cases := []struct {
		name string
		got  []byte
		want string
	}{
		{"clock", v.Clock.Bytes(), "e80300000000000000f1536500000000000000000000000001000000000000007bf1536500000000"},
		{"rent", v.Rent.Bytes(), "980d000000000000000000000000004000"},
		{"epoch_schedule", v.EpochSchedule.Bytes(), "809706000000000080970600000000000000000000000000000000000000000000"},
		{"epoch_rewards", v.EpochRewards.Bytes(), "010000000000000002000000000000000303030303030303030303030303030303030303030303030303030303030303040000000000000000000000000000000500000000000000060000000000000001"},
		{"epoch_rewards_default", EpochRewardsSysvar{}.Bytes(), "000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000"},
		{"last_restart_slot", v.AccountData(SysvarLastRestartSlotAddress), "0700000000000000"},
		{"fees", v.AccountData(SysvarFeesAddress), "8813000000000000"},
	}
	for _, c := range cases {
		if !bytes.Equal(c.got, mustHex(t, c.want)) {
			t.Fatalf("%s: got %x want %s", c.name, c.got, c.want)
		}
	}
	sh := v.SlotHashesData()
	if len(sh) != SlotHashesSysvarLen {
		t.Fatalf("slot hashes len %d", len(sh))
	}
	prefix := mustHex(t, "0200000000000000e7030000000000001111111111111111111111111111111111111111111111111111111111111111e6030000000000002222222222222222222222222222222222222222222222222222222222222222")
	if !bytes.Equal(sh[:len(prefix)], prefix) {
		t.Fatalf("slot hashes prefix %x", sh[:len(prefix)])
	}
	for _, b := range sh[len(prefix):] {
		if b != 0 {
			t.Fatal("slot hashes tail not zero")
		}
	}
	if !bytes.Equal(v.AccountData(SysvarSlotHashesAddress), sh) || !bytes.Equal(v.AccountData(SysvarClockAddress), v.Clock.Bytes()) {
		t.Fatal("account data differs from the serialization")
	}
	if v.AccountData(SysvarInstructionsAddress) != nil || v.AccountData(SystemProgramAddress) != nil {
		t.Fatal("Instructions and non-sysvars have no fixed data")
	}
	// 512 entries fill Solana's account exactly up to its zero tail.
	v.SlotHashes = make([]SlotHash, MaxSlotHashes)
	for i := range v.SlotHashes {
		v.SlotHashes[i].Slot = uint64(10_000 - i)
	}
	full := v.SlotHashesData()
	if binary.LittleEndian.Uint64(full) != 512 || binary.LittleEndian.Uint64(full[8+511*40:]) != 10_000-511 ||
		len(full) != 8+512*40 {
		t.Fatal("512 entries")
	}
}

func TestInstructionsSysvarMatchesAgave(t *testing.T) {
	key := func(b byte) (k [32]byte) {
		for i := range k {
			k[i] = b
		}
		return
	}
	ixs := []SolanaInstruction{
		{ProgramID: key(3), Accounts: []AccountMeta{{Address: key(1), IsSigner: true, IsWritable: true}, {Address: key(2)}}, Data: []byte{9, 8, 7}},
		{ProgramID: key(4), Accounts: []AccountMeta{{Address: key(2), IsWritable: true}}},
	}
	const body = "020006006f00020003010101010101010101010101010101010101010101010101010101010101010100020202020202020202020202020202020202020202020202020202020202020203030303030303030303030303030303030303030303030303030303030303030300090807010002020202020202020202020202020202020202020202020202020202020202020204040404040404040404040404040404040404040404040404040404040404040000"
	for idx, tail := range []string{"0000", "0100"} {
		got, err := InstructionsSysvarData(ixs, idx)
		if err != nil {
			t.Fatal(err)
		}
		if want := mustHex(t, body+tail); !bytes.Equal(got, want) {
			t.Fatalf("index %d:\n got %x\nwant %x", idx, got, want)
		}
	}
	for _, bad := range []int{-1, 2} {
		if _, err := InstructionsSysvarData(ixs, bad); err == nil {
			t.Fatalf("index %d accepted", bad)
		}
	}
	if _, err := InstructionsSysvarData(nil, 0); err == nil {
		t.Fatal("empty list accepted")
	}
	big := []SolanaInstruction{{ProgramID: key(3), Data: make([]byte, 0x10000)}}
	if _, err := InstructionsSysvarData(big, 0); err == nil {
		t.Fatal("data longer than a u16 accepted")
	}
	// Past 65,535 bytes an offset no longer fits: refused, not cut.
	many := make([]SolanaInstruction, 4)
	for i := range many {
		many[i] = SolanaInstruction{ProgramID: key(3), Data: make([]byte, 30_000)}
	}
	if _, err := InstructionsSysvarData(many, 0); err == nil {
		t.Fatal("offset past 65535 accepted")
	}
}

func TestRuntimeExtLayout(t *testing.T) {
	v := sampleValues()
	ext := v.RuntimeExt()
	if len(ext) != sysvarExtFixed+2*40 || sysvarExtFixed != 181 {
		t.Fatalf("ext len %d", len(ext))
	}
	if !bytes.Equal(ext[:40], v.Clock.Bytes()) || !bytes.Equal(ext[40:57], v.Rent.Bytes()) ||
		!bytes.Equal(ext[57:90], v.EpochSchedule.Bytes()) || !bytes.Equal(ext[90:171], v.EpochRewards.Bytes()) ||
		binary.LittleEndian.Uint64(ext[171:]) != 7 || ext[179] != 2 || ext[180] != 0 {
		t.Fatalf("ext header %x", ext[:181])
	}
	// The entries are the SlotHashes data without the u64 count.
	if !bytes.Equal(ext[181:], v.SlotHashesData()[8:8+80]) {
		t.Fatal("ext entries differ from the account data")
	}
	// More than the window is cut to MaxSlotHashes in both forms.
	v.SlotHashes = make([]SlotHash, MaxSlotHashes+5)
	if got := len(v.RuntimeExt()); got != sysvarExtFixed+MaxSlotHashes*40 {
		t.Fatalf("ext len %d", got)
	}
}

func TestSysvarIDsAndDemotion(t *testing.T) {
	for _, a := range [][32]byte{SysvarClockAddress, SysvarRentAddress, SysvarEpochScheduleAddress, SysvarSlotHashesAddress,
		SysvarInstructionsAddress, SysvarEpochRewardsAddress, SysvarLastRestartSlotAddress, SysvarFeesAddress} {
		if !IsServedSysvar(a) || !IsNativeProgramID(a) {
			t.Fatalf("%s", Base58Encode(a))
		}
	}
	if IsServedSysvar(SysvarOwnerAddress) || IsServedSysvar(SystemProgramAddress) {
		t.Fatal("not a served sysvar")
	}
	if Base58Encode(SysvarInstructionsAddress) != "Sysvar1nstructions1111111111111111111111111" {
		t.Fatal("instructions id")
	}
	metas := []AccountMeta{{Address: SysvarClockAddress, IsWritable: true}, {Address: SystemProgramAddress, IsWritable: true}}
	out := DemoteSysvarMetas(metas)
	if out[0].IsWritable || !out[1].IsWritable {
		t.Fatalf("demotion %+v", out)
	}
	if !metas[0].IsWritable {
		t.Fatal("input modified")
	}
	same := []AccountMeta{{Address: SystemProgramAddress, IsWritable: true}}
	if &DemoteSysvarMetas(same)[0] != &same[0] {
		t.Fatal("nothing to demote must return the input")
	}
}
