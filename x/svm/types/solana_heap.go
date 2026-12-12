package types

// Heap frames (v3.2.9, svm-solana-heap-frame).
//
// The heap a BPF program runs with travels to the runtime inside the v3 flags
// word, as a field rather than a single bit: bits 48..56 hold the heap size
// in KiB (32..256), and 0 means the runtime's default 32 KiB. Putting it in
// the flags word needs no new entry point and no change to the sysvars
// buffer, and a library that does not know the field refuses it as an
// unknown flag (svm-library-flags-checked), so a node can never silently run
// a program with a smaller heap than the chain granted.
const (
	// RuntimeFlagLookupTables (bit 47, clear of the low bits other v3.2.9
	// work adds and of the heap field) makes the address lookup table program
	// a runtime built-in, at the top level and through invocations
	// (svm-address-lookup-tables).
	RuntimeFlagLookupTables uint64 = 1 << 47
	// RuntimeHeapFrameShift is the first bit of the heap field.
	RuntimeHeapFrameShift = 48
	// RuntimeHeapFrameMask covers the 9 bits of the heap field (KiB).
	RuntimeHeapFrameMask uint64 = 0x1FF << RuntimeHeapFrameShift
)

// RuntimeHeapFrameField is the flags-word field for a heap of heapBytes: 0
// for the default frame (so a transaction that asks for nothing passes the
// runtime exactly the flags it passed before), otherwise the size in KiB.
// heapBytes must already be a valid frame (ComputeBudgetWith checks it).
func RuntimeHeapFrameField(heapBytes uint32) uint64 {
	if heapBytes <= SolanaDefaultHeapFrameBytes || heapBytes > SolanaMaxHeapFrameBytes ||
		heapBytes%SolanaHeapFrameGranule != 0 {
		return 0
	}
	return (uint64(heapBytes/SolanaHeapFrameGranule) << RuntimeHeapFrameShift) & RuntimeHeapFrameMask
}
