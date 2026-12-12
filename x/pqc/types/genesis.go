package types

import (
	"fmt"

	"cosmossdk.io/errors"
	sdk "github.com/cosmos/cosmos-sdk/types"

	svmtypes "github.com/qorechain/qorechain-core/x/svm/types"
)

// GenesisState defines the pqc module's genesis state.
type GenesisState struct {
	Params   Params           `json:"params"`
	Accounts []PQCAccountInfo `json:"accounts"`
	Stats    PQCStats         `json:"stats"`

	// Algorithm agility genesis (v0.6.0)
	Algorithms []AlgorithmInfo `json:"algorithms"`
	Migrations []MigrationInfo `json:"migrations,omitempty"`

	// ProtocolFeatures are the behaviour switches enabled from the first
	// block. A chain born on this binary lists every released feature; the
	// genuine genesis of a network that upgrades into it lists none, so
	// InitGenesis writes no feature record at height 0 (a store key the
	// network's history never had) and the release upgrade handler enables
	// them at the plan height instead.
	ProtocolFeatures []string `json:"protocol_features,omitempty"`

	// EVMWindows and EVMDelegationConsents are the live EVM-lane
	// authorisations. They are short-lived, but an export taken while one is
	// open must not silently revoke it on import.
	EVMWindows            []GenesisEVMWindow            `json:"evm_windows,omitempty"`
	EVMDelegationConsents []GenesisEVMDelegationConsent `json:"evm_delegation_consents,omitempty"`

	// KEMKeys are the published KEM keys (v3.2.5). Omitted when there are
	// none, so an export from before the registry existed is unchanged.
	KEMKeys []KEMKeyInfo `json:"kem_keys,omitempty"`

	// Multisigs are the registered post-quantum multisig member sets
	// (v3.2.7). Omitted when there are none, so an export from before the
	// registry existed is unchanged.
	Multisigs []PQCMultisigInfo `json:"multisigs,omitempty"`

	// EVMLimits are the EVM execution limits governance set (v3.2.8).
	// Omitted when none were set (the defaults apply), so an export from
	// before they existed is unchanged.
	EVMLimits *EVMLimits `json:"evm_limits,omitempty"`

	// SVMWindows are the live SVM-lane authorisations (v3.2.9). Omitted when
	// there are none, so an export from before them is unchanged.
	SVMWindows []GenesisSVMWindow `json:"svm_windows,omitempty"`

	// SVMWindowKeyNonces are the Solana keys' window-proof counts (v3.2.9,
	// SVMWindowKeyNonceKey). Omitted when there are none.
	SVMWindowKeyNonces []GenesisSVMWindowKeyNonce `json:"svm_window_key_nonces,omitempty"`
}

// GenesisSVMWindowKeyNonce is one Solana key's window-proof count.
type GenesisSVMWindowKeyNonce struct {
	Pubkey string `json:"pubkey"` // base58
	Nonce  uint64 `json:"nonce"`
}

// GenesisSVMWindow is one account's SVM window in a genesis file.
type GenesisSVMWindow struct {
	Address string        `json:"address"`
	Window  SVMAuthWindow `json:"window"`
}

// GenesisEVMWindow is one account's window in a genesis file.
type GenesisEVMWindow struct {
	Address string        `json:"address"`
	Window  EVMAuthWindow `json:"window"`
}

// GenesisEVMDelegationConsent is one account's delegation consent in a
// genesis file.
type GenesisEVMDelegationConsent struct {
	Address string               `json:"address"`
	Consent EVMDelegationConsent `json:"consent"`
}

// DefaultGenesisState returns the default genesis state.
// Registers Dilithium-5 and ML-KEM-1024 as the default active algorithms.
func DefaultGenesisState() *GenesisState {
	return &GenesisState{
		Params:   DefaultParams(),
		Accounts: []PQCAccountInfo{},
		Stats:    PQCStats{},
		Algorithms: []AlgorithmInfo{
			DefaultDilithium5Info(),
			DefaultMLKEM1024Info(),
		},
		Migrations: []MigrationInfo{},
		// Copied, so a caller mutating the genesis cannot edit the release list.
		ProtocolFeatures: append([]string(nil), AllProtocolFeatures...),
	}
}

// Validate performs basic genesis state validation.
func (gs GenesisState) Validate() error {
	if gs.EVMLimits != nil {
		if err := gs.EVMLimits.Validate(); err != nil {
			return fmt.Errorf("evm_limits: %w", err)
		}
	}
	seenFeature := map[string]bool{}
	for _, f := range gs.ProtocolFeatures {
		if !KnownProtocolFeature(f) {
			return fmt.Errorf("unknown protocol feature %q in genesis", f)
		}
		if seenFeature[f] {
			return fmt.Errorf("duplicate protocol feature %q in genesis", f)
		}
		seenFeature[f] = true
	}
	if gs.Params.MinSecurityLevel < 1 || gs.Params.MinSecurityLevel > 5 {
		return ErrInvalidKeyLength.Wrap("min_security_level must be between 1 and 5")
	}

	// Validate hybrid signature mode (v1.1.0)
	if !gs.Params.HybridSignatureMode.IsValid() {
		return ErrInvalidHybridSig.Wrapf(
			"invalid hybrid_signature_mode %d in genesis params (must be 0, 1, or 2)",
			gs.Params.HybridSignatureMode,
		)
	}

	// Validate algorithms
	seenIDs := make(map[AlgorithmID]bool)
	for _, algo := range gs.Algorithms {
		if err := algo.Validate(); err != nil {
			return err
		}
		if seenIDs[algo.ID] {
			return ErrAlgorithmAlreadyExists.Wrapf("duplicate algorithm ID %d in genesis", algo.ID)
		}
		seenIDs[algo.ID] = true
	}

	// Validate migration references
	for _, mig := range gs.Migrations {
		if !seenIDs[mig.FromAlgorithmID] {
			return ErrInvalidAlgorithm.Wrapf("migration references unknown source algorithm %d", mig.FromAlgorithmID)
		}
		if !seenIDs[mig.ToAlgorithmID] {
			return ErrInvalidAlgorithm.Wrapf("migration references unknown target algorithm %d", mig.ToAlgorithmID)
		}
	}

	if err := validateGenesisAccounts(gs.Accounts); err != nil {
		return err
	}

	seenWindow := map[string]bool{}
	for _, w := range gs.EVMWindows {
		if _, err := sdk.AccAddressFromBech32(w.Address); err != nil {
			return ErrInvalidEVMWindow.Wrapf("genesis window address %q: %v", w.Address, err)
		}
		if seenWindow[canonicalAddrKey(w.Address)] {
			return ErrInvalidEVMWindow.Wrapf("duplicate genesis window for %s", w.Address)
		}
		seenWindow[canonicalAddrKey(w.Address)] = true
		if w.Window.MaxValue.IsNil() || w.Window.UsedValue.IsNil() {
			return ErrInvalidEVMWindow.Wrapf("genesis window for %s lacks its value bounds", w.Address)
		}
		if err := validateGenesisEVMWindowBounds(w); err != nil {
			return err
		}
	}
	seenSVMWindow := map[string]bool{}
	seenSVMKey := map[[32]byte]bool{}
	for _, w := range gs.SVMWindows {
		if err := validateGenesisSVMWindow(w); err != nil {
			return err
		}
		if seenSVMWindow[canonicalAddrKey(w.Address)] {
			return ErrInvalidSVMWindow.Wrapf("duplicate genesis SVM window for %s", w.Address)
		}
		seenSVMWindow[canonicalAddrKey(w.Address)] = true
		pk, _ := svmtypes.Base58DecodeCanonical(w.Window.Pubkey)
		if seenSVMKey[pk] {
			return ErrInvalidSVMWindow.Wrapf("two genesis SVM windows authorise %s", w.Window.Pubkey)
		}
		seenSVMKey[pk] = true
	}
	seenNonce := map[[32]byte]bool{}
	for _, n := range gs.SVMWindowKeyNonces {
		pk, err := svmtypes.Base58DecodeCanonical(n.Pubkey)
		if err != nil || n.Nonce == 0 {
			return ErrInvalidSVMWindow.Wrapf("genesis SVM window key nonce %q: invalid key or zero count", n.Pubkey)
		}
		if seenNonce[pk] {
			return ErrInvalidSVMWindow.Wrapf("duplicate genesis SVM window key nonce for %s", n.Pubkey)
		}
		seenNonce[pk] = true
	}
	seenConsent := map[string]bool{}
	for _, c := range gs.EVMDelegationConsents {
		if _, err := sdk.AccAddressFromBech32(c.Address); err != nil {
			return ErrInvalidEVMDelegation.Wrapf("genesis consent address %q: %v", c.Address, err)
		}
		if seenConsent[canonicalAddrKey(c.Address)] {
			return ErrInvalidEVMDelegation.Wrapf("duplicate genesis consent for %s", c.Address)
		}
		seenConsent[canonicalAddrKey(c.Address)] = true
		if _, err := ParseDelegate(c.Consent.Delegate); err != nil {
			return ErrInvalidEVMDelegation.Wrapf("genesis consent for %s: %v", c.Address, err)
		}
		// A consent lasts at most as long as MsgAuthorizeEVMDelegation
		// allows, counted from the height it was granted.
		if c.Consent.ExpiryHeight < c.Consent.GrantedHeight ||
			c.Consent.ExpiryHeight-c.Consent.GrantedHeight > MaxEVMDelegationConsentBlocks {
			return ErrInvalidEVMDelegation.Wrapf("genesis consent for %s: granted %d, expires %d; a consent lasts at most %d blocks",
				c.Address, c.Consent.GrantedHeight, c.Consent.ExpiryHeight, MaxEVMDelegationConsentBlocks)
		}
	}

	if err := validateGenesisKEMKeys(gs.KEMKeys, gs.Algorithms); err != nil {
		return err
	}
	return validateGenesisMultisigs(gs.Multisigs, gs.Accounts)
}

// validateGenesisMultisigs checks each member set the way registration does,
// one per account, and that no account holds both a set and a single key.
func validateGenesisMultisigs(sets []PQCMultisigInfo, accounts []PQCAccountInfo) error {
	keyed := make(map[string]bool, len(accounts))
	for _, a := range accounts {
		keyed[canonicalAddrKey(a.Address)] = true
	}
	seen := map[string]bool{}
	for _, m := range sets {
		if err := m.Validate(); err != nil {
			return errors.Wrapf(err, "genesis multisig %s", m.Address)
		}
		if seen[canonicalAddrKey(m.Address)] {
			return ErrInvalidMultisig.Wrapf("duplicate genesis multisig for %s", m.Address)
		}
		seen[canonicalAddrKey(m.Address)] = true
		if keyed[canonicalAddrKey(m.Address)] {
			return ErrMultisigConflict.Wrapf("genesis account %s holds both a PQC key and a multisig member set", m.Address)
		}
	}
	return nil
}

// validateGenesisKEMKeys checks each published KEM key the way registration
// does: one per account, a key-encapsulation algorithm of the genesis
// registry, that algorithm's key size, and the stateless key rule.
func validateGenesisKEMKeys(keys []KEMKeyInfo, algos []AlgorithmInfo) error {
	byID := make(map[AlgorithmID]AlgorithmInfo, len(algos))
	for _, a := range algos {
		byID[a.ID] = a
	}
	seen := map[string]bool{}
	for _, k := range keys {
		if _, err := sdk.AccAddressFromBech32(k.Address); err != nil {
			return ErrInvalidKEMKey.Wrapf("genesis KEM key address %q: %v", k.Address, err)
		}
		if seen[canonicalAddrKey(k.Address)] {
			return ErrInvalidKEMKey.Wrapf("duplicate genesis KEM key for %s", k.Address)
		}
		seen[canonicalAddrKey(k.Address)] = true
		algo, ok := byID[k.AlgorithmID]
		if !ok || algo.Category != CategoryKEM {
			return ErrInvalidAlgorithm.Wrapf("genesis KEM key for %s names %s, not a key-encapsulation algorithm of the genesis registry", k.Address, k.AlgorithmID)
		}
		if uint32(len(k.PublicKey)) != algo.PublicKeySize {
			return ErrInvalidKEMKey.Wrapf("genesis KEM key for %s is %d bytes, %s uses %d", k.Address, len(k.PublicKey), algo.Name, algo.PublicKeySize)
		}
		if err := ValidateKEMPublicKey(k.AlgorithmID, k.PublicKey); err != nil {
			return errors.Wrapf(err, "genesis KEM key for %s", k.Address)
		}
	}
	return nil
}

// canonicalAddrKey is the key genesis duplicate checks compare: the address
// bytes, so the same account written in another letter case (bech32 accepts
// an all-upper-case string) is the same account. An address that does not
// parse keys by its text; the caller has refused it already.
func canonicalAddrKey(addr string) string {
	if a, err := sdk.AccAddressFromBech32(addr); err == nil {
		return string(a)
	}
	return addr
}

// validateGenesisSVMWindow checks one genesis SVM window the way opening and
// using one does: a 20-byte account, a strict ed25519 signer key that is not a
// native account's image, the block and transaction bounds of a window, a
// positive value bound with what is used within it, and a canonical program
// list without repeats.
func validateGenesisSVMWindow(w GenesisSVMWindow) error {
	addr, err := sdk.AccAddressFromBech32(w.Address)
	if err != nil {
		return ErrInvalidSVMWindow.Wrapf("genesis window address %q: %v", w.Address, err)
	}
	if len(addr) != 20 {
		return ErrInvalidSVMWindow.Wrapf("genesis SVM window for %s: an SVM window belongs to a 20-byte account, got %d bytes", w.Address, len(addr))
	}
	pk, err := svmtypes.Base58DecodeCanonical(w.Window.Pubkey)
	if err != nil {
		return ErrInvalidSVMWindow.Wrapf("genesis SVM window for %s: %v", w.Address, err)
	}
	if svmtypes.IsCanonicalWalletAddress(pk) || !svmtypes.IsSolanaSignerKey(pk) {
		return ErrInvalidSVMWindow.Wrapf("genesis SVM window for %s: %s is not an ed25519 signer key", w.Address, w.Window.Pubkey)
	}
	win := w.Window
	if win.ExpiryHeight < win.OpenedHeight || win.ExpiryHeight-win.OpenedHeight > MaxEVMWindowBlocks {
		return ErrInvalidSVMWindow.Wrapf("genesis SVM window for %s: opened %d, expires %d; a window lasts at most %d blocks",
			w.Address, win.OpenedHeight, win.ExpiryHeight, MaxEVMWindowBlocks)
	}
	if win.MaxTxs == 0 || win.MaxTxs > MaxEVMWindowTxs || win.UsedTxs > win.MaxTxs {
		return ErrInvalidSVMWindow.Wrapf("genesis SVM window for %s: %d of %d transactions (1 to %d)",
			w.Address, win.UsedTxs, win.MaxTxs, MaxEVMWindowTxs)
	}
	if win.MaxValue.IsNil() || win.UsedValue.IsNil() {
		return ErrInvalidSVMWindow.Wrapf("genesis SVM window for %s lacks its value bounds", w.Address)
	}
	if !win.MaxValue.IsPositive() || win.UsedValue.IsNegative() || win.UsedValue.GT(win.MaxValue) {
		return ErrInvalidSVMWindow.Wrapf("genesis SVM window for %s: used %s of %s", w.Address, win.UsedValue, win.MaxValue)
	}
	if len(win.AllowedPrograms) > MaxSVMWindowPrograms {
		return ErrInvalidSVMWindow.Wrapf("genesis SVM window for %s lists %d programs, the maximum is %d",
			w.Address, len(win.AllowedPrograms), MaxSVMWindowPrograms)
	}
	seen := map[[32]byte]bool{}
	for _, p := range win.AllowedPrograms {
		id, err := svmtypes.Base58DecodeCanonical(p)
		if err != nil {
			return ErrInvalidSVMWindow.Wrapf("genesis SVM window for %s: program %v", w.Address, err)
		}
		if seen[id] {
			return ErrInvalidSVMWindow.Wrapf("genesis SVM window for %s lists %s twice", w.Address, p)
		}
		seen[id] = true
	}
	return nil
}

// validateGenesisEVMWindowBounds checks one genesis EVM window against the
// bounds MsgOpenEVMWindow enforces, so a genesis file cannot install an
// authorisation no message could open: a lifetime of at most
// MaxEVMWindowBlocks from the height it was opened, 1 to MaxEVMWindowTxs
// transactions with no more used than allowed, a positive value bound with
// no more used than allowed, and at most MaxEVMWindowTargets targets.
func validateGenesisEVMWindowBounds(w GenesisEVMWindow) error {
	win := w.Window
	if win.ExpiryHeight < win.OpenedHeight || win.ExpiryHeight-win.OpenedHeight > MaxEVMWindowBlocks {
		return ErrInvalidEVMWindow.Wrapf("genesis window for %s: opened %d, expires %d; a window lasts at most %d blocks",
			w.Address, win.OpenedHeight, win.ExpiryHeight, MaxEVMWindowBlocks)
	}
	if win.MaxTxs == 0 || win.MaxTxs > MaxEVMWindowTxs || win.UsedTxs > win.MaxTxs {
		return ErrInvalidEVMWindow.Wrapf("genesis window for %s: %d of %d transactions (1 to %d)",
			w.Address, win.UsedTxs, win.MaxTxs, MaxEVMWindowTxs)
	}
	if !win.MaxValue.IsPositive() || win.UsedValue.IsNegative() || win.UsedValue.GT(win.MaxValue) {
		return ErrInvalidEVMWindow.Wrapf("genesis window for %s: used %s of %s", w.Address, win.UsedValue, win.MaxValue)
	}
	if len(win.AllowedTargets) > MaxEVMWindowTargets {
		return ErrInvalidEVMWindow.Wrapf("genesis window for %s lists %d targets, the maximum is %d",
			w.Address, len(win.AllowedTargets), MaxEVMWindowTargets)
	}
	return nil
}
