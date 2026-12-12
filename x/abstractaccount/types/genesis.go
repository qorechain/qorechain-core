package types

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"github.com/cosmos/cosmos-sdk/types/bech32"
)

// GenesisSchemaVersion is the genesis layout that carries the authenticator
// sequences and the daily-spend accumulators. A file without it (schema 0)
// came from an export that dropped them.
const GenesisSchemaVersion uint32 = 1

// GenesisState defines the abstractaccount module genesis state.
type GenesisState struct {
	// Schema is GenesisSchemaVersion for a file that carries AuthNonces and
	// SpendAccumulators, 0 for one written before they were exported.
	Schema   uint32                `json:"schema"`
	Config   AbstractAccountConfig `json:"config"`
	Accounts []AbstractAccount     `json:"accounts"`
	// AuthNonces is every stored authenticator sequence, including those of
	// revoked or no longer listed keys: a key relinked after an import must
	// resume from its old sequence, not from 0.
	AuthNonces []AuthNonceEntry `json:"auth_nonces"`
	// SpendAccumulators is every daily-spend bucket still able to bound a spend
	// (the export day and the day before it).
	SpendAccumulators []SpendAccumEntry `json:"spend_accumulators"`
	// SpendAccumulatorsInt is the same for the arbitrary-precision buckets of
	// denoms with their own per-denom limit (v3.2.2). Omitted when empty, so a
	// chain that never used per-denom limits exports the same file as before.
	SpendAccumulatorsInt []SpendAccumIntEntry `json:"spend_accumulators_int,omitempty"`
	// AcceptNonceReset lets a schema-0 file with authenticators load anyway.
	// Every authenticator then restarts at sequence 0, so any signature made on
	// the old chain with the same chain-id becomes valid again. Set it only for
	// a deliberate reset.
	AcceptNonceReset bool `json:"accept_nonce_reset,omitempty"`
}

// AuthNonceEntry is one stored authenticator sequence.
type AuthNonceEntry struct {
	Account   string `json:"account"`
	PubKey    []byte `json:"pubkey"`
	NextNonce uint64 `json:"next_nonce"`
}

// SpendAccumEntry is one daily-spend bucket. KeySuffix is the raw store key
// after SpendAccumPrefix, written back verbatim: its scope and denom parts may
// themselves contain '/', so it is never split into fields.
type SpendAccumEntry struct {
	KeySuffix []byte `json:"key_suffix"`
	Amount    uint64 `json:"amount"`
}

// SpendAccumIntEntry is one arbitrary-precision daily-spend bucket, stored
// under SpendAccumIntPrefix. Amount is a decimal integer.
type SpendAccumIntEntry struct {
	KeySuffix []byte `json:"key_suffix"`
	Amount    string `json:"amount"`
}

// DefaultGenesisState returns the default genesis state.
func DefaultGenesisState() *GenesisState {
	return &GenesisState{
		Schema:            GenesisSchemaVersion,
		Config:            DefaultAbstractAccountConfig(),
		Accounts:          []AbstractAccount{},
		AuthNonces:        []AuthNonceEntry{},
		SpendAccumulators: []SpendAccumEntry{},
	}
}

// SplitAuthNonceKey splits a stored authenticator-sequence key (without
// AuthNoncePrefix) into its account and pubkey. The account is bech32, which
// has no '/', so the first '/' is the separator and the pubkey is the rest.
func SplitAuthNonceKey(key []byte) (string, []byte, error) {
	i := bytes.IndexByte(key, '/')
	if i <= 0 || i == len(key)-1 {
		return "", nil, fmt.Errorf("malformed authenticator sequence key %x", key)
	}
	return string(key[:i]), append([]byte{}, key[i+1:]...), nil
}

// SpendAccumKeyDay returns the UTC day of a daily-spend key suffix (the key
// without SpendAccumPrefix): the trailing eight bytes, as SpendAccumKey writes
// them.
func SpendAccumKeyDay(suffix []byte) int64 {
	var d int64
	for _, b := range suffix[len(suffix)-8:] {
		d = d<<8 | int64(b)
	}
	return d
}

// validateSpendAccumSuffix checks the only parts of a daily-spend key suffix
// that can be read back unambiguously: a bech32 account, then '/', and at the
// end '/' followed by the eight-byte day. Scope and denom sit in between and
// may contain any byte.
func validateSpendAccumSuffix(suffix []byte) error {
	if len(suffix) > 0 && suffix[0] == SpendAccumFramedTag {
		return validateSpendAccumFramedSuffix(suffix)
	}
	i := bytes.IndexByte(suffix, '/')
	if i <= 0 {
		return fmt.Errorf("no account part")
	}
	if _, _, err := bech32.DecodeAndConvert(string(suffix[:i])); err != nil {
		return fmt.Errorf("account %q: %w", suffix[:i], err)
	}
	// account '/' scope '/' denom '/' day(8): at least two separators and the
	// day after the account's own separator.
	rest := suffix[i+1:]
	if len(rest) < 2+8 || rest[len(rest)-9] != '/' {
		return fmt.Errorf("no scope/denom/day part")
	}
	return nil
}

// validateSpendAccumFramedSuffix checks a suffix written by
// SpendAccumKeyFramed: the tag, three length-prefixed parts (a bech32 account,
// the scope, the denom) and the eight-byte day, with nothing left over.
func validateSpendAccumFramedSuffix(suffix []byte) error {
	rest := suffix[1:]
	var parts [3][]byte
	for i := range parts {
		n, w := binary.Uvarint(rest)
		if w <= 0 || n > uint64(len(rest)-w) {
			return fmt.Errorf("framed key: bad length of part %d", i)
		}
		parts[i] = rest[w : w+int(n)]
		rest = rest[w+int(n):]
	}
	if len(rest) != 8 {
		return fmt.Errorf("framed key: %d bytes after the denom, want the 8-byte day", len(rest))
	}
	if _, _, err := bech32.DecodeAndConvert(string(parts[0])); err != nil {
		return fmt.Errorf("account %q: %w", parts[0], err)
	}
	return nil
}

// Validate validates the genesis state.
func (gs GenesisState) Validate() error {
	if gs.Config.MaxSessionKeys <= 0 {
		return fmt.Errorf("max session keys must be positive")
	}
	if gs.Config.MaxSpendingRules <= 0 {
		return fmt.Errorf("max spending rules must be positive")
	}
	if gs.Config.DefaultSessionTTL <= 0 {
		return fmt.Errorf("default session TTL must be positive")
	}
	if gs.Schema > GenesisSchemaVersion {
		return fmt.Errorf("genesis schema %d is newer than this binary understands (%d)", gs.Schema, GenesisSchemaVersion)
	}

	if gs.Schema == 0 && !gs.AcceptNonceReset {
		for _, acc := range gs.Accounts {
			if len(acc.Authenticators) > 0 {
				return fmt.Errorf("genesis schema 0 has authenticators (account %s) but no authenticator sequences: "+
					"the export that wrote it dropped them, and importing it would make every past authenticator "+
					"signature valid again; re-export with a current binary, or set accept_nonce_reset to reset them deliberately",
					acc.Address)
			}
		}
	}

	// A schema-1 file came from an export of this module's own records, so
	// every account must be one the message server could have written: bech32 addresses, no duplicate account (the store keys
	// accounts by address, so the second would overwrite the first), every
	// authenticator well formed, and no public key indexed by two accounts
	// (InitGenesis builds the reverse index, the later account would take the
	// key over). Schema 0 files predate the export of these records and are
	// only held to the nonce rule above.
	if gs.Schema >= GenesisSchemaVersion {
		if err := validateGenesisAccounts(gs.Accounts); err != nil {
			return err
		}
	}

	seenNonce := make(map[string]struct{}, len(gs.AuthNonces))
	for i, n := range gs.AuthNonces {
		if _, _, err := bech32.DecodeAndConvert(n.Account); err != nil {
			return fmt.Errorf("auth_nonces[%d]: account %q: %w", i, n.Account, err)
		}
		if len(n.PubKey) == 0 {
			return fmt.Errorf("auth_nonces[%d]: empty pubkey", i)
		}
		k := string(AuthNonceKey(n.Account, n.PubKey))
		if _, dup := seenNonce[k]; dup {
			return fmt.Errorf("auth_nonces[%d]: duplicate entry for %s", i, n.Account)
		}
		seenNonce[k] = struct{}{}
	}

	seenSpend := make(map[string]struct{}, len(gs.SpendAccumulators))
	for i, s := range gs.SpendAccumulators {
		if err := validateSpendAccumSuffix(s.KeySuffix); err != nil {
			return fmt.Errorf("spend_accumulators[%d]: %w", i, err)
		}
		if _, dup := seenSpend[string(s.KeySuffix)]; dup {
			return fmt.Errorf("spend_accumulators[%d]: duplicate key", i)
		}
		seenSpend[string(s.KeySuffix)] = struct{}{}
	}

	seenSpendInt := make(map[string]struct{}, len(gs.SpendAccumulatorsInt))
	for i, s := range gs.SpendAccumulatorsInt {
		if err := validateSpendAccumSuffix(s.KeySuffix); err != nil {
			return fmt.Errorf("spend_accumulators_int[%d]: %w", i, err)
		}
		if v, err := ParseLimitAmount(s.Amount); err != nil || s.Amount == "" {
			return fmt.Errorf("spend_accumulators_int[%d]: amount %q is not a non-negative integer", i, s.Amount)
		} else if v.IsZero() {
			return fmt.Errorf("spend_accumulators_int[%d]: zero amount", i)
		}
		if _, dup := seenSpendInt[string(s.KeySuffix)]; dup {
			return fmt.Errorf("spend_accumulators_int[%d]: duplicate key", i)
		}
		seenSpendInt[string(s.KeySuffix)] = struct{}{}
	}
	return nil
}

// validateGenesisAccounts checks the accounts of a schema-1 genesis.
func validateGenesisAccounts(accounts []AbstractAccount) error {
	seenAcc := make(map[string]struct{}, len(accounts))
	indexed := make(map[string]string)
	for i, acc := range accounts {
		if _, _, err := bech32.DecodeAndConvert(acc.Address); err != nil {
			return fmt.Errorf("accounts[%d]: address %q: %w", i, acc.Address, err)
		}
		if _, dup := seenAcc[acc.Address]; dup {
			return fmt.Errorf("accounts[%d]: duplicate account %s", i, acc.Address)
		}
		seenAcc[acc.Address] = struct{}{}
		if acc.Owner != "" {
			if _, _, err := bech32.DecodeAndConvert(acc.Owner); err != nil {
				return fmt.Errorf("accounts[%d]: owner %q: %w", i, acc.Owner, err)
			}
		}
		for j, rule := range acc.SpendingRules {
			if err := ValidateSpendingRuleBounds(rule); err != nil {
				return fmt.Errorf("accounts[%d] (%s): spending_rules[%d]: %w", i, acc.Address, j, err)
			}
			if err := ValidateAllowedDenomsCount(rule); err != nil {
				return fmt.Errorf("accounts[%d] (%s): spending_rules[%d]: %w", i, acc.Address, j, err)
			}
		}
		for j, a := range acc.Authenticators {
			if err := ValidateAuthenticatorStrictScopes(a); err != nil {
				return fmt.Errorf("accounts[%d] (%s): authenticators[%d]: %w", i, acc.Address, j, err)
			}
			if a.SpendRule != nil {
				if err := ValidateSpendingRuleBounds(*a.SpendRule); err != nil {
					return fmt.Errorf("accounts[%d] (%s): authenticators[%d] spend_rule: %w", i, acc.Address, j, err)
				}
				if err := ValidateAllowedDenomsCount(*a.SpendRule); err != nil {
					return fmt.Errorf("accounts[%d] (%s): authenticators[%d] spend_rule: %w", i, acc.Address, j, err)
				}
			}
			if a.Revoked {
				continue
			}
			k := string(AuthIndexKey(a.Scheme, a.PubKey))
			if prev, dup := indexed[k]; dup {
				return fmt.Errorf("accounts[%d] (%s): authenticators[%d]: %s key %x is already linked to %s",
					i, acc.Address, j, a.Scheme, a.PubKey, prev)
			}
			indexed[k] = acc.Address
		}
	}
	return nil
}
