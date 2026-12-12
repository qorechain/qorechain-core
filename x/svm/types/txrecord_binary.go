package types

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// Compact binary encoding of a Solana transaction record (v3.2.9,
// svm-solana-tx-meta). A record with Meta (only ever written with that switch,
// for a MsgSolanaTransaction) is stored in this layout instead of
// encoding/json: every account key, the sender, the program and the indexed
// addresses as raw 32-byte keys or as indexes into the account keys, numbers
// as unsigned varints, and each account's lamports once, with a second value
// only for the accounts whose balance changed. Records without Meta (every
// record below the switch, MsgExecuteProgram) stay JSON, byte for byte as
// before. A JSON value starts with '{' (0x7B), so the version byte can never
// open an old record; readers accept both (DecodeTxRecord).
//
// The signature is not stored: it is the record's key, and the decoder takes
// it from the caller.
//
//	0xB2, flags (bit 0 success, 1 balances, 2 return data; others zero)
//	slot, seq, block_time (as uint64), compute_units, fee         uvarints
//	n keys                                                        uvarint, n x 32
//	sender      key index, or 0xFF + 32 bytes                     (always present)
//	program     key index, or 0xFE (none), or 0xFF + 32 bytes
//	balances    (flag 1) n x uvarint pre; m; m x (u8 index, uvarint post)
//	token balances pre, then post: count; each index u8, mint 32, owner 32,
//	            program u8 (0 SPL Token, 1 Token-2022, 2 + 32 bytes other),
//	            uvarint amount, decimals u8
//	inner       groups; each index u8, count; each program index u8,
//	            accounts (len + bytes), data (len + bytes), uvarint stack height
//	return data (flag 2) len + bytes, program as the program field
//	logs        count; each len + bytes
//	err         len + bytes
//	indexed_also count, count x 32
const TxRecordBinaryV1 byte = 0xB2

const (
	txRecFlagSuccess  byte = 1 << 0
	txRecFlagBalances byte = 1 << 1
	txRecFlagReturn   byte = 1 << 2
	txRecFlagsKnown        = txRecFlagSuccess | txRecFlagBalances | txRecFlagReturn

	txRecKeyNone   byte = 0xFE
	txRecKeyInline byte = 0xFF
)

// ErrTxRecordEncoding is returned for a malformed binary transaction record.
var ErrTxRecordEncoding = errors.New("malformed binary SVM transaction record")

// IsTxRecordBinary reports whether a stored record is in the binary layout.
func IsTxRecordBinary(bz []byte) bool { return len(bz) > 0 && bz[0] == TxRecordBinaryV1 }

var splTokenProgramKey = mustBase58Decode("TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA")
var splToken2022Key = mustBase58Decode("TokenzQdBNbLqP5VEhdkAS6EPFLC1PHnBqCXEpPxuEb")

// EncodeTxRecordBinary is the binary layout of rec. Every key must be a valid
// base58 address and every balance list as long as the keys; anything else is
// refused (the caller keeps the JSON form).
func EncodeTxRecordBinary(rec *SVMTxRecord) ([]byte, error) {
	keys := make([][32]byte, len(rec.Accounts))
	pos := make(map[[32]byte]int, len(keys))
	for i, s := range rec.Accounts {
		a, err := Base58Decode(s)
		if err != nil {
			return nil, err
		}
		keys[i] = a
		if _, dup := pos[a]; !dup && i < 0xFE {
			pos[a] = i
		}
	}
	if len(keys) > 255 {
		return nil, ErrTxRecordEncoding
	}
	out := []byte{TxRecordBinaryV1, 0}
	var flags byte
	if rec.Success {
		flags |= txRecFlagSuccess
	}
	balances := len(rec.PreBalances) > 0 || len(rec.PostBalances) > 0
	if balances {
		if len(rec.PreBalances) != len(keys) || len(rec.PostBalances) != len(keys) {
			return nil, ErrTxRecordEncoding
		}
		flags |= txRecFlagBalances
	}
	if len(rec.ReturnData) > 0 || rec.ReturnProgram != "" {
		flags |= txRecFlagReturn
	}
	out[1] = flags
	for _, v := range []uint64{rec.Slot, rec.Seq, uint64(rec.BlockTime), rec.ComputeUnits, rec.Fee} {
		out = binary.AppendUvarint(out, v)
	}
	out = binary.AppendUvarint(out, uint64(len(keys)))
	for _, k := range keys {
		out = append(out, k[:]...)
	}
	appendKey := func(s string, allowNone bool) error {
		if s == "" {
			if !allowNone {
				return ErrTxRecordEncoding
			}
			out = append(out, txRecKeyNone)
			return nil
		}
		a, err := Base58Decode(s)
		if err != nil {
			return err
		}
		if i, ok := pos[a]; ok {
			out = append(out, byte(i))
			return nil
		}
		out = append(append(out, txRecKeyInline), a[:]...)
		return nil
	}
	if err := appendKey(rec.Sender, false); err != nil {
		return nil, err
	}
	if err := appendKey(rec.ProgramID, true); err != nil {
		return nil, err
	}
	if balances {
		for _, v := range rec.PreBalances {
			out = binary.AppendUvarint(out, v)
		}
		var changed []int
		for i := range rec.PostBalances {
			if rec.PostBalances[i] != rec.PreBalances[i] {
				changed = append(changed, i)
			}
		}
		out = binary.AppendUvarint(out, uint64(len(changed)))
		for _, i := range changed {
			out = append(out, byte(i))
			out = binary.AppendUvarint(out, rec.PostBalances[i])
		}
	}
	for _, list := range [][]SVMTokenBalance{rec.PreTokenBalances, rec.PostTokenBalances} {
		out = binary.AppendUvarint(out, uint64(len(list)))
		for _, tb := range list {
			mint, err := Base58Decode(tb.Mint)
			if err != nil {
				return nil, err
			}
			owner, err := Base58Decode(tb.Owner)
			if err != nil {
				return nil, err
			}
			prog, err := Base58Decode(tb.ProgramID)
			if err != nil {
				return nil, err
			}
			out = append(out, tb.AccountIndex)
			out = append(append(out, mint[:]...), owner[:]...)
			switch prog {
			case splTokenProgramKey:
				out = append(out, 0)
			case splToken2022Key:
				out = append(out, 1)
			default:
				out = append(append(out, 2), prog[:]...)
			}
			out = binary.AppendUvarint(out, tb.Amount)
			out = append(out, tb.Decimals)
		}
	}
	out = binary.AppendUvarint(out, uint64(len(rec.InnerInstructions)))
	for _, g := range rec.InnerInstructions {
		out = append(out, g.Index)
		out = binary.AppendUvarint(out, uint64(len(g.Instructions)))
		for _, ix := range g.Instructions {
			out = append(out, ix.ProgramIDIndex)
			out = binary.AppendUvarint(out, uint64(len(ix.Accounts)))
			out = append(out, ix.Accounts...)
			out = binary.AppendUvarint(out, uint64(len(ix.Data)))
			out = append(out, ix.Data...)
			out = binary.AppendUvarint(out, uint64(ix.StackHeight))
		}
	}
	if flags&txRecFlagReturn != 0 {
		out = binary.AppendUvarint(out, uint64(len(rec.ReturnData)))
		out = append(out, rec.ReturnData...)
		if err := appendKey(rec.ReturnProgram, true); err != nil {
			return nil, err
		}
	}
	out = binary.AppendUvarint(out, uint64(len(rec.Logs)))
	for _, l := range rec.Logs {
		out = binary.AppendUvarint(out, uint64(len(l)))
		out = append(out, l...)
	}
	out = binary.AppendUvarint(out, uint64(len(rec.Err)))
	out = append(out, rec.Err...)
	out = binary.AppendUvarint(out, uint64(len(rec.IndexedAlso)))
	for _, s := range rec.IndexedAlso {
		a, err := Base58Decode(s)
		if err != nil {
			return nil, err
		}
		out = append(out, a[:]...)
	}
	return out, nil
}

type txRecReader struct {
	b   []byte
	err error
}

func (r *txRecReader) fail() { r.err = ErrTxRecordEncoding }

func (r *txRecReader) uvarint() uint64 {
	if r.err != nil {
		return 0
	}
	v, n := binary.Uvarint(r.b)
	if n <= 0 {
		r.fail()
		return 0
	}
	r.b = r.b[n:]
	return v
}

func (r *txRecReader) bytes(n uint64) []byte {
	if r.err != nil {
		return nil
	}
	if n > uint64(len(r.b)) {
		r.fail()
		return nil
	}
	out := append([]byte{}, r.b[:n]...)
	r.b = r.b[n:]
	return out
}

func (r *txRecReader) byte1() byte {
	b := r.bytes(1)
	if len(b) == 0 {
		return 0
	}
	return b[0]
}

func (r *txRecReader) key() (k [32]byte) {
	copy(k[:], r.bytes(32))
	return k
}

// count is a length prefix, bounded by what is left (each item takes at
// least one byte), so a forged count cannot size an allocation.
func (r *txRecReader) count() int {
	n := r.uvarint()
	if n > uint64(len(r.b)) {
		r.fail()
		return 0
	}
	return int(n)
}

// DecodeTxRecordBinary is the inverse of EncodeTxRecordBinary; signature is
// the record's key. Strict: unknown flags, a bad index or trailing bytes
// refuse the record.
func DecodeTxRecordBinary(bz []byte, signature string) (SVMTxRecord, error) {
	rec := SVMTxRecord{Signature: signature, Meta: true}
	if !IsTxRecordBinary(bz) || len(bz) < 2 {
		return rec, ErrTxRecordEncoding
	}
	flags := bz[1]
	if flags&^txRecFlagsKnown != 0 {
		return rec, ErrTxRecordEncoding
	}
	r := &txRecReader{b: bz[2:]}
	rec.Success = flags&txRecFlagSuccess != 0
	rec.Slot = r.uvarint()
	rec.Seq = r.uvarint()
	rec.BlockTime = int64(r.uvarint())
	rec.ComputeUnits = r.uvarint()
	rec.Fee = r.uvarint()
	n := r.count()
	keys := make([][32]byte, n)
	rec.Accounts = make([]string, n)
	for i := range keys {
		keys[i] = r.key()
		rec.Accounts[i] = Base58Encode(keys[i])
	}
	readKey := func(allowNone bool) string {
		b := r.byte1()
		switch {
		case r.err != nil:
			return ""
		case b == txRecKeyInline:
			return Base58Encode(r.key())
		case b == txRecKeyNone && allowNone:
			return ""
		case int(b) < n:
			return rec.Accounts[b]
		}
		r.fail()
		return ""
	}
	rec.Sender = readKey(false)
	rec.ProgramID = readKey(true)
	if flags&txRecFlagBalances != 0 {
		rec.PreBalances = make([]uint64, n)
		for i := range rec.PreBalances {
			rec.PreBalances[i] = r.uvarint()
		}
		rec.PostBalances = append([]uint64(nil), rec.PreBalances...)
		m := r.count()
		last := -1
		for j := 0; j < m && r.err == nil; j++ {
			i := int(r.byte1())
			if i >= n || i <= last {
				r.fail()
				break
			}
			last = i
			rec.PostBalances[i] = r.uvarint()
			if rec.PostBalances[i] == rec.PreBalances[i] {
				r.fail() // an unchanged balance is never listed: one encoding per record
			}
		}
	}
	for t := 0; t < 2 && r.err == nil; t++ {
		c := r.count()
		var list []SVMTokenBalance
		for j := 0; j < c && r.err == nil; j++ {
			tb := SVMTokenBalance{AccountIndex: r.byte1()}
			tb.Mint = Base58Encode(r.key())
			tb.Owner = Base58Encode(r.key())
			switch r.byte1() {
			case 0:
				tb.ProgramID = Base58Encode(splTokenProgramKey)
			case 1:
				tb.ProgramID = Base58Encode(splToken2022Key)
			case 2:
				tb.ProgramID = Base58Encode(r.key())
			default:
				r.fail()
			}
			tb.Amount = r.uvarint()
			tb.Decimals = r.byte1()
			list = append(list, tb)
		}
		if t == 0 {
			rec.PreTokenBalances = list
		} else {
			rec.PostTokenBalances = list
		}
	}
	g := r.count()
	for j := 0; j < g && r.err == nil; j++ {
		grp := SVMInnerInstructions{Index: r.byte1()}
		c := r.count()
		for x := 0; x < c && r.err == nil; x++ {
			ix := SVMCompiledInnerInstruction{ProgramIDIndex: r.byte1()}
			ix.Accounts = r.bytes(uint64(r.count()))
			ix.Data = r.bytes(uint64(r.count()))
			sh := r.uvarint()
			if sh > 1<<32-1 {
				r.fail()
			}
			ix.StackHeight = uint32(sh)
			grp.Instructions = append(grp.Instructions, ix)
		}
		rec.InnerInstructions = append(rec.InnerInstructions, grp)
	}
	if flags&txRecFlagReturn != 0 {
		rec.ReturnData = r.bytes(uint64(r.count()))
		rec.ReturnProgram = readKey(true)
	}
	l := r.count()
	for j := 0; j < l && r.err == nil; j++ {
		rec.Logs = append(rec.Logs, string(r.bytes(uint64(r.count()))))
	}
	rec.Err = string(r.bytes(uint64(r.count())))
	a := r.count()
	for j := 0; j < a && r.err == nil; j++ {
		rec.IndexedAlso = append(rec.IndexedAlso, Base58Encode(r.key()))
	}
	if r.err != nil || len(r.b) != 0 {
		return rec, ErrTxRecordEncoding
	}
	if len(rec.ReturnData) == 0 {
		rec.ReturnData = nil
	}
	// One record, one encoding: an accepted value is exactly what the
	// encoder writes for it (non-minimal uvarints, inline keys that are in
	// the key list, more than 255 keys, empty flagged sections refused).
	if re, err := EncodeTxRecordBinary(&rec); err != nil || !bytes.Equal(re, bz) {
		return rec, ErrTxRecordEncoding
	}
	return rec, nil
}
