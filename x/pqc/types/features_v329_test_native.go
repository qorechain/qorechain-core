package types

import (
	"fmt"

	svmtypes "github.com/qorechain/qorechain-core/x/svm/types"
)

// v3.2.9 fixes from the native-module and PQC test rounds. Below the v3.2.9
// plan height they are off, so history replays byte-identically on mainnet
// and on the public testnet.
const (
	// FeaturePQCSVMWindowKeyProof makes MsgOpenSVMWindow carry the proof that
	// its sender holds the Solana key the window binds: svm_key_proof, the
	// ed25519 signature by svm_pubkey over SVMWindowKeyProofSignBytes (chain
	// id, sender, key). Before it a window named any ed25519 key: a Solana
	// public key is public, and one key binds one account, so any account
	// with a post-quantum key could bind someone else's Solana key to itself.
	// The key's owner could then open no window of their own, and every
	// transaction the owner signed with that key on the SVM lane resolved to
	// the squatter's account instead of the owner's own SVM account, for as
	// long as the squatter renewed the window. A proof made for another
	// sender, another key or another chain is refused.
	FeaturePQCSVMWindowKeyProof = "pqc-svm-window-key-proof"

	// FeaturePQCRegistrationEndsSVMWindow makes the repair of a replaceable
	// post-quantum record (MsgRegisterPQCKeyV2 over an empty, classical-only
	// or degenerate record) also end the account's SVM window, as it ends the
	// EVM window and consent (pqc-registration-ends-evm-consent) and as a
	// rotation or migration ends both. Before it the SVM window outlived the
	// record that authorised it.
	FeaturePQCRegistrationEndsSVMWindow = "pqc-registration-ends-svm-window"

	// FeatureSVMWindowKeyUsableEachUse makes the Solana signer resolution
	// check, on every use, that the account a window binds the key to still
	// holds a usable post-quantum key (a record that is not replaceable, under
	// an algorithm governance has not disabled), exactly as the EVM lane does
	// from evm-window-usable-key. Before it a window opened while the key was
	// usable kept admitting Solana transactions after governance disabled the
	// algorithm or the record became unusable; from it such a transaction is
	// refused (the key does not fall back to acting as itself).
	FeatureSVMWindowKeyUsableEachUse = "svm-window-key-usable-each-use"

	// FeatureGroupNilDecisionPolicyRefused makes x/group refuse, with an
	// error and before any other work, MsgCreateGroupPolicy,
	// MsgCreateGroupWithPolicy and MsgUpdateGroupPolicyDecisionPolicy that
	// carry no decision policy. Before it the handler dereferenced the missing
	// policy and panicked: a failed transaction under baseapp's recover (code
	// of a panic, gas up to the panic), and a panic for any other dispatcher
	// that does not recover.
	FeatureGroupNilDecisionPolicyRefused = "group-nil-decision-policy-refused"

	// FeatureReputationQuorumFromGovTally makes the governance participation
	// window (reputation-gov-participation-quorum) take whether a proposal
	// reached quorum from x/gov's own tally of that proposal, carried to the
	// hook by the end blocker, instead of recomputing it from the stored
	// tally counts. The two can never disagree, whatever tally function runs
	// (the QDRW tally weighs voting power, which the stored counts do not
	// show). Where the decision is not on the context the recomputation
	// still applies.
	FeatureReputationQuorumFromGovTally = "reputation-quorum-from-gov-tally"

	// FeatureCanonicalMessageAddresses makes the handlers that key state by an
	// address string taken from a message use the address's canonical form
	// (AccAddress / ValAddress .String(), lower case). Bech32 also accepts
	// the all-upper-case form of the same address, and before it:
	//   - x/pqc stored a second record for an account registered again under
	//     its upper-case address (the "already registered" check missed it),
	//     which then made the chain's export fail genesis validation;
	//   - x/stakingtier grouped locks by the validator string, so a delegator
	//     could lock the same stake twice (once per letter case) and earn the
	//     bonus twice, and could undelegate locked stake by naming the
	//     validator in the other case;
	//   - x/license keyed a grant by the grantee string, so a grant to the
	//     upper-case form was invisible to every check by the canonical one.
	// From it every such address is canonicalised before it is read, stored or
	// compared (PQC register, rotate, migrate, multisig, KEM, EVM and SVM
	// windows, EIP-7702 consent; stakingtier lock, early unlock and the locked
	// share of an undelegation or redelegation; license grant, revoke, suspend,
	// resume). The v3.2.9 handler rewrites any non-canonical record already
	// stored (CanonicalizeStoredAddresses).
	FeatureCanonicalMessageAddresses = "canonical-message-addresses"
)

// V329TestNativeFeatures are the v3.2.9 switches of the native-module and PQC
// test rounds.
var V329TestNativeFeatures = []string{
	FeaturePQCSVMWindowKeyProof,
	FeaturePQCRegistrationEndsSVMWindow,
	FeatureSVMWindowKeyUsableEachUse,
	FeatureGroupNilDecisionPolicyRefused,
	FeatureReputationQuorumFromGovTally,
	FeatureCanonicalMessageAddresses,
}

// SVMWindowKeyProofSignBytes is what the Solana key a window binds signs to
// prove its holder opens the window (FeaturePQCSVMWindowKeyProof). It names
// the chain, the sender and the key, so a proof made for one account, key or
// chain proves nothing for another. The text form lets a Solana wallet sign
// it as an off-chain message.
//
// nonce is how many windows the key's proofs have opened before (the chain's
// count, SVMWindowKeyNonceKey; query pqc svm-key-nonce): the key's first
// window signs the text above unchanged, every later one appends "|" and
// the count in decimal, so a proof opens exactly one window and the account
// it named cannot open another with it after the window ends. Neither a bech32 address nor a base58 key contains "|".
func SVMWindowKeyProofSignBytes(chainID, sender string, pubkey [32]byte, nonce uint64) []byte {
	s := fmt.Sprintf("qorechain-svm-window-key-v1|%s|%s|%s", chainID, sender, svmtypes.Base58Encode(pubkey))
	if nonce > 0 {
		s += fmt.Sprintf("|%d", nonce)
	}
	return []byte(s)
}

// The svm_key_proof test vector (pinned by TestSVMWindowKeyProofVector, and
// published for the SDKs in the v3.2.9 SVM e2e notes). Exported so the full
// build's acceptance test reads the same values.
const (
	VectorKeyProofChainIDForApp      = "qorechain-diana"
	VectorKeyProofSenderForApp       = "qor1zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg34kqp8d"
	VectorKeyProofPubkeyHexForApp    = "79b5562e8fe654f94078b112e8a98ba7901f853ae695bed7e0e3910bad049664"
	VectorKeyProofSignatureHexForApp = "786b449dcd4b85c2225819c9ac993fbe97a2cfdce7f9ffba07e6895fad0b9b8d3a0634aae5b21d28d366590b3858c7085c8c856a90770fd919ee1bff728b0801"
)
