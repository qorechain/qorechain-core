package types

// v0 lookup resolution and Solana's writable demotion (v3.2.9,
// svm-solana-v0-lookups and svm-solana-writable-demotion). Pure and
// deterministic: the keeper loads the tables and hands their addresses in.

// SolanaLoadedAddresses are the keys a v0 message's lookups load, in
// Solana's order: every lookup's writable indexes (lookups in message order),
// then every lookup's read-only indexes.
type SolanaLoadedAddresses struct {
	Writable [][32]byte
	Readonly [][32]byte
}

// Len is the number of loaded keys.
func (l *SolanaLoadedAddresses) Len() int {
	if l == nil {
		return 0
	}
	return len(l.Writable) + len(l.Readonly)
}

// reservedAccountKeys is Agave's ReservedAccountKeys (the active set and the
// feature-gated ones): built-in programs and sysvars. Under
// svm-solana-writable-demotion none of them is ever writable in a Solana
// transaction.
var reservedAccountKeys = func() map[[32]byte]bool {
	m := make(map[[32]byte]bool)
	for _, s := range []string{
		"AddressLookupTab1e1111111111111111111111111",
		"BPFLoader1111111111111111111111111111111111",
		"BPFLoader2111111111111111111111111111111111",
		"BPFLoaderUpgradeab1e11111111111111111111111",
		"ComputeBudget111111111111111111111111111111",
		"Config1111111111111111111111111111111111111",
		"Ed25519SigVerify111111111111111111111111111",
		"Feature111111111111111111111111111111111111",
		"LoaderV411111111111111111111111111111111111",
		"NativeLoader1111111111111111111111111111111",
		"KeccakSecp256k11111111111111111111111111111",
		"Secp256r1SigVerify1111111111111111111111111",
		"StakeConfig11111111111111111111111111111111",
		"Stake11111111111111111111111111111111111111",
		"11111111111111111111111111111111", // System
		"Vote111111111111111111111111111111111111111",
		"ZkE1Gama1Proof11111111111111111111111111111",
		"ZkTokenProof1111111111111111111111111111111",
		"SysvarC1ock11111111111111111111111111111111",
		"SysvarEpochRewards1111111111111111111111111",
		"SysvarEpochSchedu1e111111111111111111111111",
		"SysvarFees111111111111111111111111111111111",
		"Sysvar1nstructions1111111111111111111111111",
		"SysvarLastRestartS1ot1111111111111111111111",
		"SysvarRecentB1ockHashes11111111111111111111",
		"SysvarRent111111111111111111111111111111111",
		"SysvarRewards111111111111111111111111111111",
		"SysvarS1otHashes111111111111111111111111111",
		"SysvarS1otHistory11111111111111111111111111",
		"SysvarStakeHistory1111111111111111111111111",
		"Sysvar1111111111111111111111111111111111111",
	} {
		m[mustBase58Decode(s)] = true
	}
	return m
}()

// IsReservedAccountKey reports whether key is one of Solana's reserved
// account keys (a built-in program or a sysvar).
func IsReservedAccountKey(key [32]byte) bool { return reservedAccountKeys[key] }

// AllAccountKeys is the static keys followed by the loaded ones.
func (tx *SolanaTransaction) AllAccountKeys(loaded *SolanaLoadedAddresses) [][32]byte {
	keys := make([][32]byte, 0, len(tx.AccountKeys)+loaded.Len())
	keys = append(keys, tx.AccountKeys...)
	if loaded != nil {
		keys = append(keys, loaded.Writable...)
		keys = append(keys, loaded.Readonly...)
	}
	return keys
}

// IsWritableV0 is Solana's LoadedMessage::is_writable for key i of keys
// (AllAccountKeys): the header's rule for a static key, the lookup's
// writable list for a loaded one. With demotion (svm-solana-writable-demotion)
// a reserved key is never writable and an invoked program id is demoted
// unless the upgradeable loader is one of the keys; without it an invoked
// program id is always demoted (the rule before v3.2.9's demotion switch).
func (tx *SolanaTransaction) IsWritableV0(keys [][32]byte, loaded *SolanaLoadedAddresses, i int, demotion bool) bool {
	n := len(tx.AccountKeys)
	var w bool
	if i < n {
		w = tx.isStaticWritable(i)
	} else {
		w = loaded != nil && i-n < len(loaded.Writable)
	}
	if !w {
		return false
	}
	if !demotion {
		return !tx.isInvokedProgram(i)
	}
	if IsReservedAccountKey(keys[i]) {
		return false
	}
	return !(tx.isInvokedProgram(i) && !hasUpgradeableLoader(keys))
}

func hasUpgradeableLoader(keys [][32]byte) bool {
	for _, k := range keys {
		if k == BPFLoaderAddress {
			return true
		}
	}
	return false
}

// ResolveInstructionsV0 resolves the instructions over the static keys and
// the loaded ones. loaded must hold exactly the keys the lookups name (nil
// for a message without lookups). The rules:
//   - only a static key within the header's signer count is a signer; a
//     loaded key never is;
//   - no key may appear twice among the static and loaded keys (Solana
//     refuses a duplicate account the same way); call it again after a window
//     key was replaced by its account, so the replacement cannot repeat a
//     loaded key either;
//   - writability as IsWritableV0.
func (tx *SolanaTransaction) ResolveInstructionsV0(loaded *SolanaLoadedAddresses, demotion bool) ([]SolanaInstruction, error) {
	if loaded.Len() != tx.numLookupKeys() {
		return nil, solErr("the lookups name %d keys, %d were loaded", tx.numLookupKeys(), loaded.Len())
	}
	keys := tx.AllAccountKeys(loaded)
	if len(keys) > SolanaMaxTxAccounts {
		return nil, solErr("%d accounts exceeds %d", len(keys), SolanaMaxTxAccounts)
	}
	n := len(tx.AccountKeys)
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[i] == keys[j] {
				if j >= n {
					return nil, solErr("loaded account %s repeats account key %d", Base58Encode(keys[j]), i)
				}
				return nil, solErr("account key %d repeats key %d", j, i)
			}
		}
	}
	return tx.resolve(keys, func(i int) bool { return tx.IsWritableV0(keys, loaded, i, demotion) })
}
