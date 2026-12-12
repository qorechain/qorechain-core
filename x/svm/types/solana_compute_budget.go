package types

import (
	"encoding/binary"
	"math/bits"
)

// ComputeBudget program instructions in a Solana transaction (v3.2.9,
// svm-solana-compute-budget). This is a direct reading of Agave's
// process_compute_budget_instructions: the instructions are borsh enums,
// each kind may appear once, and the values give the transaction's compute
// unit limit and its prioritization fee. Pure and deterministic.

// ComputeBudgetProgramAddress is ComputeBudget111111111111111111111111111111.
var ComputeBudgetProgramAddress = mustBase58Decode("ComputeBudget111111111111111111111111111111")

const (
	// SolanaDefaultInstructionComputeUnits is the limit each instruction
	// adds when the transaction sets none (Agave's
	// DEFAULT_INSTRUCTION_COMPUTE_UNIT_LIMIT).
	SolanaDefaultInstructionComputeUnits uint64 = 200_000
	// SolanaMaxComputeUnitLimit caps any transaction's limit.
	SolanaMaxComputeUnitLimit uint64 = 1_400_000
	// SolanaMicroLamportsPerLamport converts the unit price.
	SolanaMicroLamportsPerLamport uint64 = 1_000_000
	// SolanaDefaultHeapFrameBytes is the only heap frame the runtime has
	// (Solana's MIN_HEAP_FRAME_BYTES); a larger request is refused instead
	// of being granted silently smaller. With svm-solana-heap-frame
	// (ComputeBudgetWith(true)) any frame Solana accepts is granted.
	SolanaDefaultHeapFrameBytes uint32 = 32 * 1024
	// SolanaMaxHeapFrameBytes is Solana's MAX_HEAP_FRAME_BYTES.
	SolanaMaxHeapFrameBytes uint32 = 256 * 1024
	// SolanaHeapFrameGranule: a requested frame is a whole number of KiB.
	SolanaHeapFrameGranule uint32 = 1024
	// SolanaHeapPageBytes and SolanaHeapCostPerPage are Agave's heap cost:
	// 8 compute units for every 32 KiB page beyond the first.
	SolanaHeapPageBytes   uint64 = 32 * 1024
	SolanaHeapCostPerPage uint64 = 8
)

// SolanaHeapCost is Agave's calculate_heap_cost: the units charged to an
// invocation that runs with a heap of heapBytes.
func SolanaHeapCost(heapBytes uint32) uint64 {
	pages := (uint64(heapBytes) + SolanaHeapPageBytes - 1) / SolanaHeapPageBytes
	if pages == 0 {
		return 0
	}
	return (pages - 1) * SolanaHeapCostPerPage
}

// SolanaComputeBudget is what a transaction's ComputeBudget instructions say.
type SolanaComputeBudget struct {
	// UnitLimit is the transaction's compute unit limit (requested or
	// default, capped).
	UnitLimit uint64
	// UnitPrice is the price in micro-lamports per unit (0 if not set).
	UnitPrice uint64
	// PriorityFee is ceil(UnitPrice x UnitLimit / 1,000,000) lamports.
	PriorityFee uint64
	// Instructions counts the ComputeBudget instructions (never executed).
	Instructions int
	// HeapBytes is the heap frame every program of the transaction gets
	// (SolanaDefaultHeapFrameBytes unless RequestHeapFrame asked for more).
	HeapBytes uint32
}

// IsComputeBudgetInstruction reports whether compiled instruction n calls
// the ComputeBudget program.
func (tx *SolanaTransaction) IsComputeBudgetInstruction(n int) bool {
	ix := tx.Instructions[n]
	return int(ix.ProgramIDIndex) < len(tx.AccountKeys) &&
		tx.AccountKeys[ix.ProgramIDIndex] == ComputeBudgetProgramAddress
}

// ComputeBudget parses the transaction's ComputeBudget instructions. An
// error names the instruction, as Solana's InstructionError does. A heap
// frame other than the default 32 KiB is refused (ComputeBudgetWith(false)).
func (tx *SolanaTransaction) ComputeBudget() (SolanaComputeBudget, error) {
	return tx.ComputeBudgetWith(false)
}

// ComputeBudgetWith is ComputeBudget; with heapFrames (svm-solana-heap-frame)
// RequestHeapFrame is checked as Solana checks it (32 KiB to 256 KiB, a
// multiple of 1 KiB) and the frame is returned in HeapBytes.
func (tx *SolanaTransaction) ComputeBudgetWith(heapFrames bool) (SolanaComputeBudget, error) {
	cb := SolanaComputeBudget{HeapBytes: SolanaDefaultHeapFrameBytes}
	var haveLimit, havePrice, haveHeap, haveLoaded bool
	var limit uint64
	others := uint64(0)
	for n, ix := range tx.Instructions {
		if !tx.IsComputeBudgetInstruction(n) {
			others++
			continue
		}
		cb.Instructions++
		d := ix.Data
		if len(d) == 0 {
			return cb, solErr("instruction %d: invalid ComputeBudget instruction data", n)
		}
		dup := func(seen *bool) error {
			if *seen {
				return solErr("instruction %d: duplicate ComputeBudget instruction", n)
			}
			*seen = true
			return nil
		}
		switch d[0] {
		case 1: // RequestHeapFrame(u32)
			if len(d) != 5 {
				return cb, solErr("instruction %d: invalid ComputeBudget instruction data", n)
			}
			if err := dup(&haveHeap); err != nil {
				return cb, err
			}
			if heapFrames {
				h := binary.LittleEndian.Uint32(d[1:])
				if h < SolanaDefaultHeapFrameBytes || h > SolanaMaxHeapFrameBytes || h%SolanaHeapFrameGranule != 0 {
					return cb, solErr("instruction %d: invalid heap frame of %d bytes", n, h)
				}
				cb.HeapBytes = h
			} else if binary.LittleEndian.Uint32(d[1:]) != SolanaDefaultHeapFrameBytes {
				return cb, solErr("instruction %d: heap frames other than %d bytes are not supported",
					n, SolanaDefaultHeapFrameBytes)
			}
		case 2: // SetComputeUnitLimit(u32)
			if len(d) != 5 {
				return cb, solErr("instruction %d: invalid ComputeBudget instruction data", n)
			}
			if err := dup(&haveLimit); err != nil {
				return cb, err
			}
			limit = uint64(binary.LittleEndian.Uint32(d[1:]))
		case 3: // SetComputeUnitPrice(u64)
			if len(d) != 9 {
				return cb, solErr("instruction %d: invalid ComputeBudget instruction data", n)
			}
			if err := dup(&havePrice); err != nil {
				return cb, err
			}
			cb.UnitPrice = binary.LittleEndian.Uint64(d[1:])
		case 4: // SetLoadedAccountsDataSizeLimit(u32)
			if len(d) != 5 {
				return cb, solErr("instruction %d: invalid ComputeBudget instruction data", n)
			}
			if err := dup(&haveLoaded); err != nil {
				return cb, err
			}
			if binary.LittleEndian.Uint32(d[1:]) == 0 {
				return cb, solErr("instruction %d: loaded accounts data size limit of zero", n)
			}
		default: // 0 (deprecated RequestUnits) and anything unknown
			return cb, solErr("instruction %d: invalid ComputeBudget instruction data", n)
		}
	}
	if !haveLimit {
		limit = others * SolanaDefaultInstructionComputeUnits
	}
	if limit > SolanaMaxComputeUnitLimit {
		limit = SolanaMaxComputeUnitLimit
	}
	cb.UnitLimit = limit
	cb.PriorityFee = SolanaPrioritizationFee(cb.UnitPrice, cb.UnitLimit)
	return cb, nil
}

// SolanaPrioritizationFee is ceil(price x limit / 1,000,000) lamports,
// computed in 128 bits and saturated to 64 as Agave does.
func SolanaPrioritizationFee(price, limit uint64) uint64 {
	hi, lo := bits.Mul64(price, limit)
	lo, carry := bits.Add64(lo, SolanaMicroLamportsPerLamport-1, 0)
	hi += carry
	if hi >= SolanaMicroLamportsPerLamport {
		return ^uint64(0) // the quotient does not fit in 64 bits
	}
	q, _ := bits.Div64(hi, lo, SolanaMicroLamportsPerLamport)
	return q
}

// TotalFee is the base fee plus the prioritization fee, in lamports,
// saturating.
func (tx *SolanaTransaction) TotalFee(cb SolanaComputeBudget) uint64 {
	return tx.TotalFeeWithBase(tx.Fee(), cb)
}

// FeeAt is the base fee at lamportsPerSignature (svm-solana-carrier-base-fee).
func (tx *SolanaTransaction) FeeAt(lamportsPerSignature uint64) uint64 {
	hi, lo := bits.Mul64(uint64(len(tx.Signatures)), lamportsPerSignature)
	if hi != 0 {
		return ^uint64(0)
	}
	return lo
}

// TotalFeeWithBase is TotalFee with the given base fee, saturated.
func (tx *SolanaTransaction) TotalFeeWithBase(base uint64, cb SolanaComputeBudget) uint64 {
	f, carry := bits.Add64(base, cb.PriorityFee, 0)
	if carry != 0 {
		return ^uint64(0)
	}
	return f
}
