package types

import (
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"fmt"
)

// Solana wire-format transactions (v3.2.9, svm-solana-wire-tx).
//
// A Solana client (solana-cli, Anchor, @solana/web3.js, a wallet) signs and
// submits exactly one byte string:
//
//	transaction = shortvec(signatures) || signatures (64 bytes each) || message
//	legacy msg  = header(3) || shortvec(keys) || keys (32 bytes each) ||
//	              recent_blockhash(32) || shortvec(instructions) || instructions
//	v0 msg      = 0x80 || legacy msg || shortvec(lookups) || lookups
//	instruction = program_id_index(u8) || shortvec(indexes) || indexes(u8 each) ||
//	              shortvec(data) || data
//
// The parser below is a direct reading of that format and of the checks
// Solana's sanitize step applies (counts, index bounds, duplicate keys, fee
// payer writable). Everything here is pure and deterministic: no maps, no
// floats, no time. It is used by the ante handler and the message handler
// inside consensus, and by the JSON-RPC gateway before it relays a
// transaction.

const (
	// SolanaPacketDataSize is Solana's limit on a serialised transaction.
	SolanaPacketDataSize = 1232
	// SolanaSignatureLen and SolanaPubkeyLen are the ed25519 sizes.
	SolanaSignatureLen = 64
	SolanaPubkeyLen    = 32
	// SolanaMaxTxAccounts bounds the account keys of one transaction (static
	// keys plus lookup-table keys), Solana's MAX_TX_ACCOUNT_LOCKS.
	SolanaMaxTxAccounts = 64
	// SolanaLamportsPerSignature is the base fee Solana charges per required
	// signature. 5000 lamports are 5 uqor (LamportsPerUqor = 1000), so the
	// fee converts to uqor without rounding.
	SolanaLamportsPerSignature uint64 = 5000
	// SolanaCarrierGasPerSignature is the carrier gas one signature's base fee
	// pays for under svm-solana-carrier-base-fee (v3.2.9): measured on the
	// real application (app/svm_relayer_gas_test.go) a relayed 1-signature
	// transfer uses 354,000 gas, 389,000 with ComputeBudget instructions and
	// 394,000 at the full 1,232-byte packet; a loader Write of that size adds
	// its store write. 450,000 covers them with a margin.
	SolanaCarrierGasPerSignature uint64 = 450_000
	// SolanaCarrierOverheadGas bounds the carrier gas outside the Solana
	// transaction itself (transaction size, the relayer's classical and
	// post-quantum signatures, fee deduction), measured 133,000 to 147,000:
	// the RPC gateway sizes a carrier as the simulated Solana part plus 10%
	// plus this (app/svm_relayer_gas_test.go checks it on the real ante chain).
	SolanaCarrierOverheadGas uint64 = 160_000
	// SolanaCarrierSurchargeOverheadGas is what a carrier above the base fee
	// (svm-solana-carrier-surcharge) spends on top of SolanaCarrierOverheadGas:
	// the fee payer's hold put up at admission and its settlement after
	// execution, measured 41,000 (loader Writes on the integration devnet) to
	// 54,000 (app TestSolanaCarrierSurchargeEndToEnd).
	SolanaCarrierSurchargeOverheadGas uint64 = 60_000
	// solanaVersionPrefix marks a versioned message.
	solanaVersionPrefix byte = 0x80
)

// ErrSolanaTx is wrapped by every parse or sanitize failure.
var ErrSolanaTx = errors.New("invalid solana transaction")

func solErr(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrSolanaTx, fmt.Sprintf(format, a...))
}

// SolanaMessageHeader is the 3-byte message header.
type SolanaMessageHeader struct {
	NumRequiredSignatures       uint8
	NumReadonlySignedAccounts   uint8
	NumReadonlyUnsignedAccounts uint8
}

// SolanaCompiledInstruction is one instruction as the message encodes it.
type SolanaCompiledInstruction struct {
	ProgramIDIndex uint8
	Accounts       []uint8
	Data           []byte
}

// SolanaAddressTableLookup is one v0 address lookup table reference.
type SolanaAddressTableLookup struct {
	AccountKey      [32]byte
	WritableIndexes []uint8
	ReadonlyIndexes []uint8
}

// SolanaTransaction is a parsed wire-format transaction.
type SolanaTransaction struct {
	Signatures [][SolanaSignatureLen]byte
	// MessageBytes are the exact signed bytes.
	MessageBytes []byte
	// Versioned is true for a v0 message (Version then holds 0).
	Versioned bool
	Version   uint8

	Header              SolanaMessageHeader
	AccountKeys         [][32]byte
	RecentBlockhash     [32]byte
	Instructions        []SolanaCompiledInstruction
	AddressTableLookups []SolanaAddressTableLookup
}

// solReader is a bounds-checked cursor.
type solReader struct {
	b   []byte
	off int
}

func (r *solReader) byte1() (byte, error) {
	if r.off >= len(r.b) {
		return 0, solErr("truncated at byte %d", r.off)
	}
	v := r.b[r.off]
	r.off++
	return v, nil
}

func (r *solReader) take(n int) ([]byte, error) {
	if n < 0 || len(r.b)-r.off < n {
		return nil, solErr("truncated: need %d bytes at %d", n, r.off)
	}
	v := r.b[r.off : r.off+n]
	r.off += n
	return v, nil
}

// capFor is the capacity to reserve for n items of at least minSize bytes
// each: no more than the unread bytes can hold.
func (r *solReader) capFor(n, minSize int) int {
	if most := (len(r.b) - r.off) / minSize; n > most {
		return most
	}
	return n
}

// shortvec reads Solana's compact-u16. Like Solana it refuses an encoding
// longer than necessary (an alias) and a value above u16.
func (r *solReader) shortvec() (int, error) {
	var val uint32
	for i := 0; i < 3; i++ {
		b, err := r.byte1()
		if err != nil {
			return 0, err
		}
		val |= uint32(b&0x7f) << (7 * i)
		if b&0x80 == 0 {
			if i > 0 && b == 0 {
				return 0, solErr("non-minimal compact-u16")
			}
			if i == 2 && b > 0x03 {
				return 0, solErr("compact-u16 overflow")
			}
			return int(val), nil
		}
	}
	return 0, solErr("compact-u16 longer than 3 bytes")
}

// AppendShortvec encodes n as compact-u16 (for building transactions in
// tests and in the RPC gateway's simulations).
func AppendShortvec(b []byte, n int) []byte {
	v := uint32(n)
	for {
		c := byte(v & 0x7f)
		v >>= 7
		if v == 0 {
			return append(b, c)
		}
		b = append(b, c|0x80)
	}
}

// ParseSolanaTransaction decodes and sanitises a wire-format transaction. It
// does not verify signatures (VerifySignatures does) and does not consult
// state. It refuses an account index named twice in one instruction (the
// rule before svm-solana-duplicate-accounts); ParseSolanaTransactionDup
// admits it.
func ParseSolanaTransaction(raw []byte) (*SolanaTransaction, error) {
	return parseSolanaTransaction(raw, false)
}

// ParseSolanaTransactionDup is ParseSolanaTransaction with Solana's rule for
// instruction accounts (v3.2.9, svm-solana-duplicate-accounts): one
// instruction may name the same account key index more than once. Every
// other sanitize rule is unchanged; in particular the transaction's keys stay
// unique, so each position of a repeated account carries that one key's
// signer and writable flags. The keeper uses it only with the switch on (see
// its parseSolanaTx); ValidateBasic, being stateless, uses it so the switch
// can take effect, and the keeper's admission decides.
func ParseSolanaTransactionDup(raw []byte) (*SolanaTransaction, error) {
	return parseSolanaTransaction(raw, true)
}

func parseSolanaTransaction(raw []byte, repeatedInstructionAccounts bool) (*SolanaTransaction, error) {
	if len(raw) == 0 {
		return nil, solErr("empty")
	}
	if len(raw) > SolanaPacketDataSize {
		return nil, solErr("%d bytes exceeds the %d-byte packet limit", len(raw), SolanaPacketDataSize)
	}
	r := &solReader{b: raw}
	nsig, err := r.shortvec()
	if err != nil {
		return nil, err
	}
	if nsig == 0 {
		return nil, solErr("no signatures")
	}
	// Counts are compact-u16 (up to 65535) but each item takes bytes the
	// packet must hold, so the slices grow with what was read, never sized
	// from the claimed count up front: a 1232-byte packet claiming 65535
	// signatures used to allocate 4 MiB before failing. Same result, same
	// error, bounded memory (node-local).
	tx := &SolanaTransaction{Signatures: make([][SolanaSignatureLen]byte, 0, r.capFor(nsig, SolanaSignatureLen))}
	for i := 0; i < nsig; i++ {
		s, err := r.take(SolanaSignatureLen)
		if err != nil {
			return nil, err
		}
		var sig [SolanaSignatureLen]byte
		copy(sig[:], s)
		tx.Signatures = append(tx.Signatures, sig)
	}
	tx.MessageBytes = raw[r.off:]
	if err := tx.parseMessage(&solReader{b: tx.MessageBytes}); err != nil {
		return nil, err
	}
	if err := tx.sanitize(repeatedInstructionAccounts); err != nil {
		return nil, err
	}
	return tx, nil
}

func (tx *SolanaTransaction) parseMessage(r *solReader) error {
	first, err := r.byte1()
	if err != nil {
		return err
	}
	if first&solanaVersionPrefix != 0 {
		tx.Versioned = true
		tx.Version = first &^ solanaVersionPrefix
		if tx.Version != 0 {
			return solErr("message version %d is not supported", tx.Version)
		}
		if first, err = r.byte1(); err != nil {
			return err
		}
	}
	tx.Header.NumRequiredSignatures = first
	b, err := r.take(2)
	if err != nil {
		return err
	}
	tx.Header.NumReadonlySignedAccounts = b[0]
	tx.Header.NumReadonlyUnsignedAccounts = b[1]

	nkeys, err := r.shortvec()
	if err != nil {
		return err
	}
	if nkeys > SolanaMaxTxAccounts {
		return solErr("%d account keys exceeds %d", nkeys, SolanaMaxTxAccounts)
	}
	tx.AccountKeys = make([][32]byte, nkeys)
	for i := 0; i < nkeys; i++ {
		k, err := r.take(SolanaPubkeyLen)
		if err != nil {
			return err
		}
		copy(tx.AccountKeys[i][:], k)
	}
	bh, err := r.take(32)
	if err != nil {
		return err
	}
	copy(tx.RecentBlockhash[:], bh)

	nix, err := r.shortvec()
	if err != nil {
		return err
	}
	// An instruction takes at least 3 bytes (program index, two counts).
	tx.Instructions = make([]SolanaCompiledInstruction, 0, r.capFor(nix, 3))
	for i := 0; i < nix; i++ {
		pid, err := r.byte1()
		if err != nil {
			return err
		}
		na, err := r.shortvec()
		if err != nil {
			return err
		}
		accts, err := r.take(na)
		if err != nil {
			return err
		}
		nd, err := r.shortvec()
		if err != nil {
			return err
		}
		data, err := r.take(nd)
		if err != nil {
			return err
		}
		tx.Instructions = append(tx.Instructions, SolanaCompiledInstruction{
			ProgramIDIndex: pid,
			Accounts:       append([]uint8(nil), accts...),
			Data:           append([]byte(nil), data...),
		})
	}
	if tx.Versioned {
		nl, err := r.shortvec()
		if err != nil {
			return err
		}
		// A lookup takes at least 34 bytes (table key, two counts).
		tx.AddressTableLookups = make([]SolanaAddressTableLookup, 0, r.capFor(nl, 34))
		for i := 0; i < nl; i++ {
			k, err := r.take(32)
			if err != nil {
				return err
			}
			var l SolanaAddressTableLookup
			copy(l.AccountKey[:], k)
			nw, err := r.shortvec()
			if err != nil {
				return err
			}
			w, err := r.take(nw)
			if err != nil {
				return err
			}
			nr, err := r.shortvec()
			if err != nil {
				return err
			}
			ro, err := r.take(nr)
			if err != nil {
				return err
			}
			l.WritableIndexes = append([]uint8(nil), w...)
			l.ReadonlyIndexes = append([]uint8(nil), ro...)
			tx.AddressTableLookups = append(tx.AddressTableLookups, l)
		}
	}
	if r.off != len(r.b) {
		return solErr("%d trailing bytes after the message", len(r.b)-r.off)
	}
	return nil
}

// numLookupKeys is how many keys the lookup tables contribute.
func (tx *SolanaTransaction) numLookupKeys() int {
	n := 0
	for _, l := range tx.AddressTableLookups {
		n += len(l.WritableIndexes) + len(l.ReadonlyIndexes)
	}
	return n
}

// sanitize applies Solana's message sanitize rules. repeatedInstructionAccounts
// admits an account index named more than once in one instruction, as Solana
// does (svm-solana-duplicate-accounts).
func (tx *SolanaTransaction) sanitize(repeatedInstructionAccounts bool) error {
	h := tx.Header
	nkeys := len(tx.AccountKeys)
	if int(h.NumRequiredSignatures) != len(tx.Signatures) {
		return solErr("%d signatures for %d required signers", len(tx.Signatures), h.NumRequiredSignatures)
	}
	if h.NumRequiredSignatures == 0 {
		return solErr("no required signers")
	}
	if int(h.NumRequiredSignatures) > nkeys {
		return solErr("more required signers than account keys")
	}
	// The fee payer (key 0) must be a writable signer.
	if h.NumReadonlySignedAccounts >= h.NumRequiredSignatures {
		return solErr("the fee payer must be writable")
	}
	if int(h.NumRequiredSignatures)+int(h.NumReadonlyUnsignedAccounts) > nkeys {
		return solErr("header counts exceed the account keys")
	}
	total := nkeys + tx.numLookupKeys()
	if total > SolanaMaxTxAccounts {
		return solErr("%d accounts exceeds %d", total, SolanaMaxTxAccounts)
	}
	for _, l := range tx.AddressTableLookups {
		if len(l.WritableIndexes)+len(l.ReadonlyIndexes) == 0 {
			return solErr("an address table lookup loads no keys")
		}
	}
	for i, ix := range tx.Instructions {
		// A program id is a static key and never the fee payer.
		if ix.ProgramIDIndex == 0 || int(ix.ProgramIDIndex) >= nkeys {
			return solErr("instruction %d: program id index %d out of range", i, ix.ProgramIDIndex)
		}
		for j, a := range ix.Accounts {
			if int(a) >= total {
				return solErr("instruction %d: account index %d out of range", i, a)
			}
			// One account twice in one instruction is valid on Solana. It is
			// accepted only when the caller allows repeats
			// (svm-solana-duplicate-accounts, MsgSolanaTransaction only);
			// otherwise the keeper's per-entry accounting must never see a
			// repeated address. This general rule also covers the upgradeable
			// loader (payer == authority), which needs no exception of its own.
			if repeatedInstructionAccounts {
				continue
			}
			for _, b := range ix.Accounts[:j] {
				if a == b {
					return solErr("instruction %d names account index %d twice; duplicate accounts are not supported yet", i, a)
				}
			}
		}
	}
	// Duplicate static keys are refused (O(n^2) over at most 64 keys; no map
	// iteration is involved in any decision).
	for i := 0; i < nkeys; i++ {
		for j := i + 1; j < nkeys; j++ {
			if tx.AccountKeys[i] == tx.AccountKeys[j] {
				return solErr("account key %d repeats key %d", j, i)
			}
		}
	}
	return nil
}

// VerifySignatures checks every required ed25519 signature over the message
// bytes. Go's ed25519.Verify refuses a non-canonical S, like Solana's strict
// verification; it accepts a small-order or non-canonically encoded public
// key, for which anyone can forge a signature, so every signer key must first
// pass IsSolanaSignerKey (Solana's verify_strict refuses the same keys).
func (tx *SolanaTransaction) VerifySignatures() error {
	for i := range tx.Signatures {
		if !IsSolanaSignerKey(tx.AccountKeys[i]) {
			return solErr("signer %d (%s) is not a valid ed25519 public key: off the curve, small order or not canonically encoded",
				i, Base58Encode(tx.AccountKeys[i]))
		}
		pub := ed25519.PublicKey(tx.AccountKeys[i][:])
		if !ed25519.Verify(pub, tx.MessageBytes, tx.Signatures[i][:]) {
			return solErr("signature %d does not verify for %s", i, Base58Encode(tx.AccountKeys[i]))
		}
	}
	return nil
}

// Signature is the transaction id Solana clients use: the first signature.
func (tx *SolanaTransaction) Signature() [SolanaSignatureLen]byte { return tx.Signatures[0] }

// SignatureBase58 is Signature in base58.
func (tx *SolanaTransaction) SignatureBase58() string {
	s := tx.Signatures[0]
	return Base58EncodeBytes(s[:])
}

// MessageHash is sha256 of the signed message bytes.
func (tx *SolanaTransaction) MessageHash() [32]byte { return sha256.Sum256(tx.MessageBytes) }

// FeePayer is account key 0.
func (tx *SolanaTransaction) FeePayer() [32]byte { return tx.AccountKeys[0] }

// Fee is the base fee in lamports: SolanaLamportsPerSignature per required
// signature.
func (tx *SolanaTransaction) Fee() uint64 {
	return uint64(len(tx.Signatures)) * SolanaLamportsPerSignature
}

// IsSigner reports whether static key i signs.
func (tx *SolanaTransaction) IsSigner(i int) bool { return i < int(tx.Header.NumRequiredSignatures) }

// isStaticWritable applies the header's writable rule to static key i.
func (tx *SolanaTransaction) isStaticWritable(i int) bool {
	h := tx.Header
	if i < int(h.NumRequiredSignatures) {
		return i < int(h.NumRequiredSignatures)-int(h.NumReadonlySignedAccounts)
	}
	return i < len(tx.AccountKeys)-int(h.NumReadonlyUnsignedAccounts)
}

// isInvokedProgram reports whether static key i is the program of any
// instruction. Solana demotes such a key to read-only.
func (tx *SolanaTransaction) isInvokedProgram(i int) bool {
	for _, ix := range tx.Instructions {
		if int(ix.ProgramIDIndex) == i {
			return true
		}
	}
	return false
}

// IsWritable reports the effective writability of static key i, after
// Solana's demotion of invoked program ids.
func (tx *SolanaTransaction) IsWritable(i int) bool {
	return tx.isStaticWritable(i) && !tx.isInvokedProgram(i)
}

// SolanaInstruction is an instruction with its account metas resolved.
type SolanaInstruction struct {
	ProgramID [32]byte
	Accounts  []AccountMeta
	Data      []byte
}

// ResolveInstructions turns the compiled instructions into account metas
// over the static keys. A v0 message with lookup tables needs the tables'
// contents from state and is refused here; ResolveInstructionsWithLookups
// takes them.
func (tx *SolanaTransaction) ResolveInstructions() ([]SolanaInstruction, error) {
	if len(tx.AddressTableLookups) > 0 {
		return nil, solErr("address lookup tables are not supported yet")
	}
	return tx.resolve(tx.AccountKeys, func(i int) bool { return tx.IsWritable(i) })
}

func (tx *SolanaTransaction) resolve(keys [][32]byte, writable func(int) bool) ([]SolanaInstruction, error) {
	out := make([]SolanaInstruction, len(tx.Instructions))
	for n, ix := range tx.Instructions {
		metas := make([]AccountMeta, len(ix.Accounts))
		for j, a := range ix.Accounts {
			if int(a) >= len(keys) {
				return nil, solErr("instruction %d: account index %d out of range", n, a)
			}
			// Only the SAME key index may repeat (svm-solana-duplicate-accounts):
			// two different indices naming one address (a static key and a
			// looked-up one) are refused, as Solana refuses duplicate keys, so a
			// repeat can never carry flags its key does not have and a
			// looked-up key never becomes a signer.
			for _, b := range ix.Accounts[:j] {
				if b != a && int(b) < len(keys) && keys[b] == keys[a] {
					return nil, solErr("instruction %d: account indexes %d and %d name the same key", n, b, a)
				}
			}
			metas[j] = AccountMeta{
				Address:    keys[a],
				IsSigner:   tx.IsSigner(int(a)),
				IsWritable: writable(int(a)),
			}
		}
		out[n] = SolanaInstruction{
			ProgramID: keys[ix.ProgramIDIndex],
			Accounts:  metas,
			Data:      ix.Data,
		}
	}
	return out, nil
}

// SignerKeys returns the required signers' keys in order.
func (tx *SolanaTransaction) SignerKeys() [][32]byte {
	return tx.AccountKeys[:tx.Header.NumRequiredSignatures]
}

// SubstituteKey replaces the static key from with to. It is how a
// window-authorised ed25519 key is mapped to the account that opened the
// window; signatures are verified before, over the original bytes, and
// MessageBytes is not touched. A transaction that already names to is
// refused: after the substitution one account would appear twice.
func (tx *SolanaTransaction) SubstituteKey(from, to [32]byte) error {
	for i := range tx.AccountKeys {
		if tx.AccountKeys[i] == to {
			return solErr("the transaction names %s both directly and through its window key", Base58Encode(to))
		}
	}
	for i := range tx.AccountKeys {
		if tx.AccountKeys[i] == from {
			tx.AccountKeys[i] = to
		}
	}
	return nil
}

// UniqueAccountMetas splits an instruction's account metas into one meta per
// address, in order of first appearance, and the position map (positions[i]
// is the unique index of meta i), as the runtime does for
// svm-solana-duplicate-accounts. A repeated address keeps the union of its
// positions' flags; flagsDiffer reports whether any repeat carried flags
// different from its first position (impossible for metas resolved from one
// Solana message key; the keeper refuses it).
func UniqueAccountMetas(metas []AccountMeta) (unique []AccountMeta, positions []int, flagsDiffer bool) {
	unique = make([]AccountMeta, 0, len(metas))
	positions = make([]int, len(metas))
	for i, m := range metas {
		found := -1
		for u := range unique {
			if unique[u].Address == m.Address {
				found = u
				break
			}
		}
		if found < 0 {
			positions[i] = len(unique)
			unique = append(unique, m)
			continue
		}
		positions[i] = found
		if unique[found].IsSigner != m.IsSigner || unique[found].IsWritable != m.IsWritable {
			flagsDiffer = true
		}
		unique[found].IsSigner = unique[found].IsSigner || m.IsSigner
		unique[found].IsWritable = unique[found].IsWritable || m.IsWritable
	}
	return unique, positions, flagsDiffer
}

// HasRepeatedAccount reports whether metas names one address twice.
func HasRepeatedAccount(metas []AccountMeta) bool {
	for i := range metas {
		for j := 0; j < i; j++ {
			if metas[i].Address == metas[j].Address {
				return true
			}
		}
	}
	return false
}

// SolanaPlannedCarrierGas is the carrier gas the RPC gateway plans for a
// transaction whose simulation used simulatedGas, with floor the least gas it
// sends (relayer-gas): the floor when SolanaCarrierGasFor fits in it (the base
// fee pays the carrier, no hold), otherwise SolanaCarrierGasFor plus the
// surcharge's own overhead (that carrier takes the hold path), saturated.
func SolanaPlannedCarrierGas(simulatedGas, floor uint64) uint64 {
	g := SolanaCarrierGasFor(simulatedGas)
	if g <= floor {
		return floor
	}
	if g+SolanaCarrierSurchargeOverheadGas < g {
		return ^uint64(0)
	}
	return g + SolanaCarrierSurchargeOverheadGas
}

// SolanaSignedBoundCarrierGas is the carrier gas the RPC gateway plans under
// svm-solana-signed-carrier-bound for a transaction whose simulation used
// simulatedGas: the floor when SolanaCarrierGasFor fits in it, otherwise
// SolanaCarrierGasFor (no hold and no settlement, so no surcharge overhead).
func SolanaSignedBoundCarrierGas(simulatedGas, floor uint64) uint64 {
	if g := SolanaCarrierGasFor(simulatedGas); g > floor {
		return g
	}
	return floor
}

// SolanaCarrierGasFor is the carrier gas the RPC gateway plans for a Solana
// transaction whose simulation used simulatedGas: 110% of it plus
// SolanaCarrierOverheadGas, saturated.
func SolanaCarrierGasFor(simulatedGas uint64) uint64 {
	g := simulatedGas + simulatedGas/10
	if g < simulatedGas {
		return ^uint64(0)
	}
	if g+SolanaCarrierOverheadGas < g {
		return ^uint64(0)
	}
	return g + SolanaCarrierOverheadGas
}
