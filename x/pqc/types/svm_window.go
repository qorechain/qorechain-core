package types

import (
	"fmt"

	"cosmossdk.io/errors"
	sdkmath "cosmossdk.io/math"

	svmtypes "github.com/qorechain/qorechain-core/x/svm/types"
)

// The post-quantum authorisation window for the SVM lane (v3.2.9,
// FeatureSVMPQCWindow).
//
// It is the EVM window (evm_window.go) for Solana clients, and works the same
// way. A Solana wallet signs ed25519 over a Solana message and cannot attach
// an ML-DSA signature, so the post-quantum authorisation travels ahead of the
// transactions: the account opens a window with a Cosmos-lane message, which
// needs its post-quantum signature, naming the ed25519 key it authorises.
// While the window is live, a Solana-format transaction (MsgSolanaTransaction)
// signed by that key acts for the account: the key is replaced by the
// account's canonical SVM address wherever the transaction names it, and the
// account is a verified signer. Outside a window that key is just a Solana
// account of its own and cannot touch the native account.
//
// The bounds are the EVM window's, for the same reasons:
//
//   - BLOCKS: the window expires;
//   - TRANSACTIONS: each admitted Solana transaction counts one, charged in
//     the ante handler, so a transaction that then fails has still used it;
//   - VALUE: every decrease of the account's native balance caused by the
//     admitted transactions counts, in uqor, fees included. Unlike an EVM
//     transaction a Solana transaction does not declare its value, so the fee
//     is charged in the ante handler and the rest is measured after execution
//     and refused (the transaction reverts) if it would exceed the bound.
//     Lamports the account controls by its signature outside its native
//     balance count too (v3.2.9): System accounts derived from it
//     with a seed, token accounts it may close, lookup tables it is the
//     authority of, loader accounts it is the authority of; spent or handed
//     over to anyone else they count, returned to the account they do not.
//     A window key can never take the account's own address out of the
//     wallet state (assign it to a program, allocate data in it);
//   - SCOPE (optional): allowed_programs lists the programs the transaction's
//     instructions may call. Token balances cannot be priced in uqor, so, as
//     for EVM tokens, the only bound for them is where the transaction goes.
//     The scope applies to the top-level instructions: an allowed program
//     that forwards invocations carries the account's signature to whatever
//     it invokes, so a scope names programs the holder trusts as a whole.

// MaxSVMWindowPrograms bounds a window's program allow-list.
const MaxSVMWindowPrograms = 16

// SVMAuthWindow is one account's authorisation for Solana-format
// transactions signed by one ed25519 key.
type SVMAuthWindow struct {
	// Pubkey is the authorised ed25519 key, base58.
	Pubkey       string      `json:"pubkey"`
	ExpiryHeight uint64      `json:"expiry_height"`
	MaxTxs       uint64      `json:"max_txs"`
	UsedTxs      uint64      `json:"used_txs"`
	MaxValue     sdkmath.Int `json:"max_value"`
	UsedValue    sdkmath.Int `json:"used_value"`
	OpenedHeight uint64      `json:"opened_height"`
	// AllowedPrograms are base58 program ids, canonical form, in the order
	// given. Empty admits any program.
	AllowedPrograms []string `json:"allowed_programs,omitempty"`
	// KeyProven records that the window was opened with svm_key_proof, the
	// Solana key's own signature (pqc-svm-window-key-proof). Omitted when
	// false, so a window opened before the switch is stored as it was.
	KeyProven bool `json:"key_proven,omitempty"`

	// The on-behalf budget (v3.2.9, svm-execute-on-behalf-window): what a
	// MsgExecuteProgram the account did not send itself (an authz grant of
	// MsgExecuteProgram) may use, separate from the ed25519 key's own
	// MaxTxs and MaxValue so neither can exhaust the other. Zero
	// OnBehalfMaxTxs admits no such execution. Same expiry and scope.
	OnBehalfMaxTxs    uint64       `json:"on_behalf_max_txs,omitempty"`
	OnBehalfUsedTxs   uint64       `json:"on_behalf_used_txs,omitempty"`
	OnBehalfMaxValue  *sdkmath.Int `json:"on_behalf_max_value,omitempty"`
	OnBehalfUsedValue *sdkmath.Int `json:"on_behalf_used_value,omitempty"`

	// The EVM bridge budget (v3.2.10, crossvm-bridge-svm): what calls into
	// the SVM through the 0x0901 precompile for this account may use. Those
	// calls are driven by the account's classical key, or by its EIP-7702
	// code, which anyone can invoke; neither is an authz grantee, so they
	// never spend the on-behalf budget. Zero BridgeMaxTxs (every window opened
	// before the switch) admits no such call. Same expiry and scope; set only
	// by MsgOpenSVMWindow (the account's own PQC-signed message).
	BridgeMaxTxs    uint64       `json:"bridge_max_txs,omitempty"`
	BridgeUsedTxs   uint64       `json:"bridge_used_txs,omitempty"`
	BridgeMaxValue  *sdkmath.Int `json:"bridge_max_value,omitempty"`
	BridgeUsedValue *sdkmath.Int `json:"bridge_used_value,omitempty"`
}

// BridgeAdmits reports whether the bridge budget admits another call at
// height.
func (w SVMAuthWindow) BridgeAdmits(height uint64) bool {
	return height <= w.ExpiryHeight && w.BridgeUsedTxs < w.BridgeMaxTxs
}

// BridgeCanSpend reports whether outflow (uqor) fits what the bridge budget
// has left.
func (w SVMAuthWindow) BridgeCanSpend(height uint64, outflow sdkmath.Int) bool {
	if height > w.ExpiryHeight {
		return false
	}
	return w.BridgeUsed().Add(outflow).LTE(w.BridgeMax())
}

// BridgeMax is the bridge value bound (zero when unset).
func (w SVMAuthWindow) BridgeMax() sdkmath.Int {
	if w.BridgeMaxValue == nil || w.BridgeMaxValue.IsNil() {
		return sdkmath.ZeroInt()
	}
	return *w.BridgeMaxValue
}

// BridgeUsed is the bridge value used (zero when unset).
func (w SVMAuthWindow) BridgeUsed() sdkmath.Int {
	if w.BridgeUsedValue == nil || w.BridgeUsedValue.IsNil() {
		return sdkmath.ZeroInt()
	}
	return *w.BridgeUsedValue
}

// OnBehalfAdmits reports whether the on-behalf budget admits another
// execution at height.
func (w SVMAuthWindow) OnBehalfAdmits(height uint64) bool {
	return height <= w.ExpiryHeight && w.OnBehalfUsedTxs < w.OnBehalfMaxTxs
}

// OnBehalfCanSpend reports whether outflow (uqor) fits what the on-behalf
// budget has left.
func (w SVMAuthWindow) OnBehalfCanSpend(height uint64, outflow sdkmath.Int) bool {
	if height > w.ExpiryHeight {
		return false
	}
	return w.OnBehalfUsed().Add(outflow).LTE(w.OnBehalfMax())
}

// OnBehalfMax is the on-behalf value bound (zero when unset).
func (w SVMAuthWindow) OnBehalfMax() sdkmath.Int {
	if w.OnBehalfMaxValue == nil || w.OnBehalfMaxValue.IsNil() {
		return sdkmath.ZeroInt()
	}
	return *w.OnBehalfMaxValue
}

// OnBehalfUsed is the on-behalf value used (zero when unset).
func (w SVMAuthWindow) OnBehalfUsed() sdkmath.Int {
	if w.OnBehalfUsedValue == nil || w.OnBehalfUsedValue.IsNil() {
		return sdkmath.ZeroInt()
	}
	return *w.OnBehalfUsedValue
}

// ExplicitlyAllowsProgram reports whether the scope names program itself
// (an empty scope does not count). Token accounts may change in an on-behalf
// window execution only when the scope names the token program explicitly
// (svm-window-gross-outflow); a window-signed Solana transaction also when
// the scope is empty, the token changes then counted by the loader and
// controlled-account rule (x/svm window settlement).
func (w SVMAuthWindow) ExplicitlyAllowsProgram(program [32]byte) bool {
	p := svmtypes.Base58Encode(program)
	for _, a := range w.AllowedPrograms {
		if a == p {
			return true
		}
	}
	return false
}

// IsLive reports whether the window admits another transaction at height
// with this much further outflow.
func (w SVMAuthWindow) IsLive(height uint64, outflow sdkmath.Int) bool {
	if height > w.ExpiryHeight || w.UsedTxs >= w.MaxTxs {
		return false
	}
	if w.MaxValue.IsNil() || w.UsedValue.IsNil() {
		return false
	}
	return w.UsedValue.Add(outflow).LTE(w.MaxValue)
}

// CanSpend reports whether outflow fits the value bound, whatever the
// transaction count (the count was charged when the transaction was
// admitted).
func (w SVMAuthWindow) CanSpend(height uint64, outflow sdkmath.Int) bool {
	if height > w.ExpiryHeight || w.MaxValue.IsNil() || w.UsedValue.IsNil() {
		return false
	}
	return w.UsedValue.Add(outflow).LTE(w.MaxValue)
}

// Remaining reports what is left, for errors and queries.
func (w SVMAuthWindow) Remaining(height uint64) (blocks, txs uint64, value sdkmath.Int) {
	if height <= w.ExpiryHeight {
		blocks = w.ExpiryHeight - height
	}
	if w.MaxTxs > w.UsedTxs {
		txs = w.MaxTxs - w.UsedTxs
	}
	value = sdkmath.ZeroInt()
	if !w.MaxValue.IsNil() && !w.UsedValue.IsNil() && w.MaxValue.GT(w.UsedValue) {
		value = w.MaxValue.Sub(w.UsedValue)
	}
	return blocks, txs, value
}

// AllowsProgram reports whether the scope admits a call to program.
func (w SVMAuthWindow) AllowsProgram(program [32]byte) bool {
	if len(w.AllowedPrograms) == 0 {
		return true
	}
	p := svmtypes.Base58Encode(program)
	for _, a := range w.AllowedPrograms {
		if a == p {
			return true
		}
	}
	return false
}

// SVMWindowPrefix keys windows by account; SVMWindowKeyPrefix indexes them by
// the authorised ed25519 key.
var (
	SVMWindowPrefix    = []byte("pqc/svmwindow/")
	SVMWindowKeyPrefix = []byte("pqc/svmwindowkey/")
)

// SVMWindowKey is the store key of an account's window.
func SVMWindowKey(addr []byte) []byte {
	return append(append([]byte{}, SVMWindowPrefix...), addr...)
}

// SVMWindowKeyNoncePrefix counts, per ed25519 key, the windows ever opened
// with that key's proof (pqc-svm-window-key-proof): the next proof signs the
// count (SVMWindowKeyProofSignBytes), so a proof opens one window only. Big-endian uint64; absent = 0.
var SVMWindowKeyNoncePrefix = []byte("pqc/svmwindowkeynonce/")

// SVMWindowKeyNonceKey is the store key of a Solana key's proof nonce.
func SVMWindowKeyNonceKey(pubkey [32]byte) []byte {
	return append(append([]byte{}, SVMWindowKeyNoncePrefix...), pubkey[:]...)
}

// SVMWindowByPubkeyKey is the index key from an ed25519 key to the account.
func SVMWindowByPubkeyKey(pubkey [32]byte) []byte {
	return append(append([]byte{}, SVMWindowKeyPrefix...), pubkey[:]...)
}

var (
	ErrNoSVMWindow        = errors.Register(ModuleName, 341, "no open SVM authorisation window")
	ErrSVMWindowExhausted = errors.Register(ModuleName, 342, "SVM authorisation window exhausted")
	ErrInvalidSVMWindow   = errors.Register(ModuleName, 343, "invalid SVM authorisation window")
)

// Validate checks a window request; every bound must be given and within
// the EVM window's maxima.
func (m MsgOpenSVMWindow) Validate() error {
	if len(m.SVMPubkey) != 32 {
		return fmt.Errorf("svm_pubkey must be 32 bytes, got %d", len(m.SVMPubkey))
	}
	var pk [32]byte
	copy(pk[:], m.SVMPubkey)
	if pk == ([32]byte{}) {
		return fmt.Errorf("svm_pubkey is the zero key")
	}
	if svmtypes.IsCanonicalWalletAddress(pk) {
		// A canonical address is a native account's image, not an ed25519 key
		// anyone holds; authorising it would make the window meaningless.
		return fmt.Errorf("svm_pubkey %s is a native account address, not an ed25519 key", svmtypes.Base58Encode(pk))
	}
	if !svmtypes.IsSolanaSignerKey(pk) {
		// Off the curve (a PDA), small order (anyone can forge its
		// signatures) or not canonically encoded: no one controls it alone.
		return fmt.Errorf("svm_pubkey %s is not a valid ed25519 public key", svmtypes.Base58Encode(pk))
	}
	if m.Blocks == 0 || m.Blocks > MaxEVMWindowBlocks {
		return fmt.Errorf("blocks must be between 1 and %d", MaxEVMWindowBlocks)
	}
	if m.MaxTxs == 0 || m.MaxTxs > MaxEVMWindowTxs {
		return fmt.Errorf("max_txs must be between 1 and %d", MaxEVMWindowTxs)
	}
	if m.MaxValue.IsNil() || !m.MaxValue.IsPositive() {
		return fmt.Errorf("max_value must be positive")
	}
	if m.OnBehalfMaxTxs > MaxEVMWindowTxs {
		return fmt.Errorf("on_behalf_max_txs must be at most %d", MaxEVMWindowTxs)
	}
	if v := m.OnBehalfMaxValue; v != nil && !v.IsNil() && v.IsNegative() {
		return fmt.Errorf("on_behalf_max_value must not be negative")
	}
	if v := m.OnBehalfMaxValue; m.OnBehalfMaxTxs == 0 && v != nil && !v.IsNil() && v.IsPositive() {
		return fmt.Errorf("on_behalf_max_value needs on_behalf_max_txs")
	}
	if m.BridgeMaxTxs > MaxEVMWindowTxs {
		return fmt.Errorf("bridge_max_txs must be at most %d", MaxEVMWindowTxs)
	}
	if v := m.BridgeMaxValue; v != nil && !v.IsNil() && v.IsNegative() {
		return fmt.Errorf("bridge_max_value must not be negative")
	}
	if v := m.BridgeMaxValue; m.BridgeMaxTxs == 0 && v != nil && !v.IsNil() && v.IsPositive() {
		return fmt.Errorf("bridge_max_value needs bridge_max_txs")
	}
	if len(m.AllowedPrograms) > MaxSVMWindowPrograms {
		return fmt.Errorf("allowed_programs lists %d programs, the maximum is %d",
			len(m.AllowedPrograms), MaxSVMWindowPrograms)
	}
	for i, p := range m.AllowedPrograms {
		if _, err := svmtypes.Base58DecodeCanonical(p); err != nil {
			return fmt.Errorf("allowed_programs: %w", err)
		}
		for _, q := range m.AllowedPrograms[:i] {
			if q == p {
				return fmt.Errorf("allowed_programs lists %s more than once", p)
			}
		}
	}
	return nil
}

// HasBridgeBudget reports whether the request sets the EVM bridge budget
// (crossvm-bridge-svm only).
func (m MsgOpenSVMWindow) HasBridgeBudget() bool {
	// Any value given counts, zero included: below the switch a request that
	// carries the field at all is refused, as before the field existed.
	return m.BridgeMaxTxs > 0 || m.BridgeMaxValue != nil
}

// Pubkey32 returns the authorised key as an array. Call after Validate.
func (m MsgOpenSVMWindow) Pubkey32() (pk [32]byte) {
	copy(pk[:], m.SVMPubkey)
	return pk
}

// Event types of the SVM window.
const (
	EventTypeSVMWindowOpened = "pqc_svm_window_opened"
	EventTypeSVMWindowClosed = "pqc_svm_window_closed"
	// EventTypeSVMWindowUsed is emitted for each charge to an SVM window,
	// like pqc_evm_window_used: source "ante" when the ante handler admits a
	// Solana transaction (one transaction and its fee), "settlement" when the
	// executed transaction's further outflow is charged. The explorer marks a
	// Solana transaction as window-authorised by it.
	EventTypeSVMWindowUsed = "pqc_svm_window_used"

	// AttributeKeySVMPubkey is the authorised ed25519 key, base58.
	AttributeKeySVMPubkey = "svm_pubkey"
	// AttributeKeySolanaSignature is the Solana transaction id, base58.
	AttributeKeySolanaSignature = "solana_signature"
)
