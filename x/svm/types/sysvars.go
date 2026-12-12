package types

import (
	"encoding/binary"
	"fmt"
)

// v3.2.9 phase 4a (svm-sysvar-accounts, svm-sysvar-syscalls): Solana's sysvar
// accounts and the values behind sol_get_sysvar, in Solana's bincode
// serialization. The keeper builds one SysvarValues per execution from chain
// state; the same bytes back the accounts it serves and the runtime's sysvar
// syscalls (RuntimeExt), so a program sees one value whichever way it reads it.

var (
	// SysvarOwnerAddress owns every sysvar account (Sysvar1111...).
	SysvarOwnerAddress = mustBase58Decode("Sysvar1111111111111111111111111111111111111")
	// SysvarClockAddress is the Clock sysvar.
	SysvarClockAddress = mustBase58Decode("SysvarC1ock11111111111111111111111111111111")
	// SysvarRentAddress is the Rent sysvar.
	SysvarRentAddress = mustBase58Decode("SysvarRent111111111111111111111111111111111")
	// SysvarEpochScheduleAddress is the EpochSchedule sysvar.
	SysvarEpochScheduleAddress = mustBase58Decode("SysvarEpochSchedu1e111111111111111111111111")
	// SysvarSlotHashesAddress is the SlotHashes sysvar.
	SysvarSlotHashesAddress = mustBase58Decode("SysvarS1otHashes111111111111111111111111111")
	// SysvarEpochRewardsAddress is the EpochRewards sysvar.
	SysvarEpochRewardsAddress = mustBase58Decode("SysvarEpochRewards1111111111111111111111111")
	// SysvarLastRestartSlotAddress is the LastRestartSlot sysvar.
	SysvarLastRestartSlotAddress = mustBase58Decode("SysvarLastRestartS1ot1111111111111111111111")
	// SysvarFeesAddress is the (deprecated) Fees sysvar: an account only.
	SysvarFeesAddress = mustBase58Decode("SysvarFees111111111111111111111111111111111")
	// SysvarInstructionsAddress is the Instructions sysvar.
	SysvarInstructionsAddress = mustBase58Decode("Sysvar1nstructions1111111111111111111111111")
)

// SysvarEpochStartKey holds the Clock's epoch start (svm-sysvar-accounts or
// svm-sysvar-syscalls): single key -> epoch (8, big-endian) | unix timestamp
// (8, big-endian) of the first block of that epoch that ran with the switch.
// Kept here, clear of the prefixes of keys.go and of parallel v3.2.9 work.
var SysvarEpochStartKey = []byte{0x40}

const (
	// ClockSysvarLen, RentSysvarLen and EpochScheduleSysvarLen are the
	// bincode sizes of Clock, Rent and EpochSchedule.
	ClockSysvarLen         = 40
	RentSysvarLen          = 17
	EpochScheduleSysvarLen = 33
	// EpochRewardsSysvarLen, LastRestartSlotSysvarLen and FeesSysvarLen are
	// the bincode sizes of EpochRewards, LastRestartSlot and Fees.
	EpochRewardsSysvarLen    = 81
	LastRestartSlotSysvarLen = 8
	FeesSysvarLen            = 8
	// SlotHashesSysvarLen is the size of Solana's SlotHashes account
	// (8 + 512 x 40); the bytes after the entries are zero.
	SlotHashesSysvarLen = 20_488
	// MaxSlotHashes is how many entries SlotHashes holds: Solana's
	// MAX_ENTRIES. The chain keeps 512 block hashes while a sysvar switch is
	// on (keeper SlotHashes).
	MaxSlotHashes = 512
	// sysvarExtFixed is the fixed part of RuntimeExt.
	sysvarExtFixed = ClockSysvarLen + RentSysvarLen + EpochScheduleSysvarLen +
		EpochRewardsSysvarLen + LastRestartSlotSysvarLen + 2
)

// IsServedSysvar reports whether addr is one of the sysvar accounts the chain
// serves with svm-sysvar-accounts.
func IsServedSysvar(addr [32]byte) bool {
	switch addr {
	case SysvarClockAddress, SysvarRentAddress, SysvarEpochScheduleAddress,
		SysvarSlotHashesAddress, SysvarInstructionsAddress, SysvarEpochRewardsAddress,
		SysvarLastRestartSlotAddress, SysvarFeesAddress:
		return true
	}
	return false
}

// ClockSysvar is solana_clock::Clock.
type ClockSysvar struct {
	Slot                uint64
	EpochStartTimestamp int64
	Epoch               uint64
	LeaderScheduleEpoch uint64
	UnixTimestamp       int64
}

// Bytes is the bincode serialization (40 bytes, little-endian fields).
func (c ClockSysvar) Bytes() []byte {
	b := make([]byte, ClockSysvarLen)
	binary.LittleEndian.PutUint64(b[0:], c.Slot)
	binary.LittleEndian.PutUint64(b[8:], uint64(c.EpochStartTimestamp))
	binary.LittleEndian.PutUint64(b[16:], c.Epoch)
	binary.LittleEndian.PutUint64(b[24:], c.LeaderScheduleEpoch)
	binary.LittleEndian.PutUint64(b[32:], uint64(c.UnixTimestamp))
	return b
}

// RentSysvar is solana_rent::Rent. The exemption threshold travels as the
// IEEE 754 bits the keeper computed once (a correctly rounded parse of the
// decimal param), so no node does float arithmetic here.
type RentSysvar struct {
	LamportsPerByteYear    uint64
	ExemptionThresholdBits uint64
	BurnPercent            uint8
}

// Bytes is the bincode serialization (17 bytes).
func (r RentSysvar) Bytes() []byte {
	b := make([]byte, RentSysvarLen)
	binary.LittleEndian.PutUint64(b[0:], r.LamportsPerByteYear)
	binary.LittleEndian.PutUint64(b[8:], r.ExemptionThresholdBits)
	b[16] = r.BurnPercent
	return b
}

// EpochScheduleSysvar is solana_epoch_schedule::EpochSchedule.
type EpochScheduleSysvar struct {
	SlotsPerEpoch            uint64
	LeaderScheduleSlotOffset uint64
	Warmup                   bool
	FirstNormalEpoch         uint64
	FirstNormalSlot          uint64
}

// ChainEpochSchedule is the schedule the chain's Clock follows: fixed
// SlotsPerEpoch-slot epochs from slot 0, no warmup.
func ChainEpochSchedule() EpochScheduleSysvar {
	return EpochScheduleSysvar{
		SlotsPerEpoch:            SlotsPerEpoch,
		LeaderScheduleSlotOffset: SlotsPerEpoch,
	}
}

// Bytes is the bincode serialization (33 bytes).
func (e EpochScheduleSysvar) Bytes() []byte {
	b := make([]byte, EpochScheduleSysvarLen)
	binary.LittleEndian.PutUint64(b[0:], e.SlotsPerEpoch)
	binary.LittleEndian.PutUint64(b[8:], e.LeaderScheduleSlotOffset)
	if e.Warmup {
		b[16] = 1
	}
	binary.LittleEndian.PutUint64(b[17:], e.FirstNormalEpoch)
	binary.LittleEndian.PutUint64(b[25:], e.FirstNormalSlot)
	return b
}

// EpochRewardsSysvar is solana_epoch_rewards::EpochRewards.
type EpochRewardsSysvar struct {
	DistributionStartingBlockHeight uint64
	NumPartitions                   uint64
	ParentBlockhash                 [32]byte
	// TotalPoints is a u128: low and high 64 bits.
	TotalPointsLo, TotalPointsHi uint64
	TotalRewards                 uint64
	DistributedRewards           uint64
	Active                       bool
}

// Bytes is the bincode serialization (81 bytes).
func (e EpochRewardsSysvar) Bytes() []byte {
	b := make([]byte, EpochRewardsSysvarLen)
	binary.LittleEndian.PutUint64(b[0:], e.DistributionStartingBlockHeight)
	binary.LittleEndian.PutUint64(b[8:], e.NumPartitions)
	copy(b[16:48], e.ParentBlockhash[:])
	binary.LittleEndian.PutUint64(b[48:], e.TotalPointsLo)
	binary.LittleEndian.PutUint64(b[56:], e.TotalPointsHi)
	binary.LittleEndian.PutUint64(b[64:], e.TotalRewards)
	binary.LittleEndian.PutUint64(b[72:], e.DistributedRewards)
	if e.Active {
		b[80] = 1
	}
	return b
}

// SlotHash is one SlotHashes entry.
type SlotHash struct {
	Slot uint64
	Hash [32]byte
}

// SysvarValues are the sysvars of one execution.
type SysvarValues struct {
	Clock         ClockSysvar
	Rent          RentSysvar
	EpochSchedule EpochScheduleSysvar
	// EpochRewards: the chain has no partitioned epoch rewards, so it is
	// always the zero value (no distribution, active false).
	EpochRewards EpochRewardsSysvar
	// LastRestartSlot: 0, the chain has no Solana-style cluster restart.
	LastRestartSlot uint64
	// LamportsPerSignature is the Fees sysvar (SolanaLamportsPerSignature).
	LamportsPerSignature uint64
	// SlotHashes, newest first, at most MaxSlotHashes.
	SlotHashes []SlotHash
}

// SlotHashesData is the SlotHashes account data: the entry count (u64), the
// entries, zeros to SlotHashesSysvarLen.
func (v SysvarValues) SlotHashesData() []byte {
	b := make([]byte, SlotHashesSysvarLen)
	n := len(v.SlotHashes)
	if n > MaxSlotHashes {
		n = MaxSlotHashes
	}
	binary.LittleEndian.PutUint64(b[0:], uint64(n))
	for i := 0; i < n; i++ {
		off := 8 + i*40
		binary.LittleEndian.PutUint64(b[off:], v.SlotHashes[i].Slot)
		copy(b[off+8:off+40], v.SlotHashes[i].Hash[:])
	}
	return b
}

// RuntimeExt is the sysvar extension of the runtime's sysvars buffer
// (RuntimeFlagSysvarSyscalls): Clock (40), Rent (17), EpochSchedule (33),
// EpochRewards (81), LastRestartSlot (8), the SlotHashes entry count (u16
// LE) and the entries (slot u64 LE, hash).
// The runtime refuses any other length.
func (v SysvarValues) RuntimeExt() []byte {
	n := len(v.SlotHashes)
	if n > MaxSlotHashes {
		n = MaxSlotHashes
	}
	b := make([]byte, 0, sysvarExtFixed+n*40)
	b = append(b, v.Clock.Bytes()...)
	b = append(b, v.Rent.Bytes()...)
	b = append(b, v.EpochSchedule.Bytes()...)
	b = append(b, v.EpochRewards.Bytes()...)
	b = binary.LittleEndian.AppendUint64(b, v.LastRestartSlot)
	b = binary.LittleEndian.AppendUint16(b, uint16(n))
	for i := 0; i < n; i++ {
		b = binary.LittleEndian.AppendUint64(b, v.SlotHashes[i].Slot)
		b = append(b, v.SlotHashes[i].Hash[:]...)
	}
	return b
}

// AccountData is the data of the served sysvar account addr, other than
// Instructions (which depends on the transaction); nil for any other address.
func (v SysvarValues) AccountData(addr [32]byte) []byte {
	switch addr {
	case SysvarClockAddress:
		return v.Clock.Bytes()
	case SysvarRentAddress:
		return v.Rent.Bytes()
	case SysvarEpochScheduleAddress:
		return v.EpochSchedule.Bytes()
	case SysvarSlotHashesAddress:
		return v.SlotHashesData()
	case SysvarEpochRewardsAddress:
		return v.EpochRewards.Bytes()
	case SysvarLastRestartSlotAddress:
		return binary.LittleEndian.AppendUint64(nil, v.LastRestartSlot)
	case SysvarFeesAddress:
		return binary.LittleEndian.AppendUint64(nil, v.LamportsPerSignature)
	}
	return nil
}

// InstructionsSysvarData is Solana's Instructions sysvar data
// (solana_instructions_sysvar::construct_instructions_data followed by
// store_current_index_checked): the instruction count, the u16 offset of
// each instruction, each instruction (account count; per account a flags
// byte, bit 0 signer and bit 1 writable, and the key; program id; data
// length; data) and the index of the running instruction in the last two
// bytes. Solana writes the offsets and lengths as u16; a list that does not
// fit is refused here instead of being cut.
func InstructionsSysvarData(ixs []SolanaInstruction, current int) ([]byte, error) {
	if len(ixs) == 0 || len(ixs) > 0xFFFF || current < 0 || current >= len(ixs) {
		return nil, fmt.Errorf("instructions sysvar: %d instructions, current %d", len(ixs), current)
	}
	b := make([]byte, 2+2*len(ixs))
	binary.LittleEndian.PutUint16(b, uint16(len(ixs)))
	for i, ix := range ixs {
		if len(b) > 0xFFFF {
			return nil, fmt.Errorf("instructions sysvar: instruction %d starts past 65535", i)
		}
		if len(ix.Accounts) > 0xFFFF || len(ix.Data) > 0xFFFF {
			return nil, fmt.Errorf("instructions sysvar: instruction %d too large", i)
		}
		binary.LittleEndian.PutUint16(b[2+2*i:], uint16(len(b)))
		b = binary.LittleEndian.AppendUint16(b, uint16(len(ix.Accounts)))
		for _, a := range ix.Accounts {
			var f byte
			if a.IsSigner {
				f |= 1
			}
			if a.IsWritable {
				f |= 2
			}
			b = append(b, f)
			b = append(b, a.Address[:]...)
		}
		b = append(b, ix.ProgramID[:]...)
		b = binary.LittleEndian.AppendUint16(b, uint16(len(ix.Data)))
		b = append(b, ix.Data...)
	}
	b = binary.LittleEndian.AppendUint16(b, uint16(current))
	return b, nil
}

// DemoteSysvarMetas returns metas with every served sysvar read-only, as
// Solana demotes a sysvar in a message. The input is not modified.
func DemoteSysvarMetas(metas []AccountMeta) []AccountMeta {
	var out []AccountMeta
	for i, m := range metas {
		if m.IsWritable && IsServedSysvar(m.Address) {
			if out == nil {
				out = append([]AccountMeta(nil), metas...)
			}
			out[i].IsWritable = false
		}
	}
	if out == nil {
		return metas
	}
	return out
}
