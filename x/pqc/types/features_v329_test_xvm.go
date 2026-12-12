package types

// v3.2.9 fixes from the cross-VM test rounds (EVM <-> CosmWasm <-> SVM <->
// native). Below the v3.2.9 plan height every switch is off, so history
// replays byte-identically on mainnet and on the public testnet.
const (
	// FeatureCrossVMOnBehalfSVMRefused refuses a MsgCrossVMCall into the SVM
	// that its sender did not send itself (an authz grant exercised by a
	// person or a contract, directly or in a nested self-exec). A call into
	// the SVM runs a program with the sender's canonical SVM address as a
	// signer, so under a grant of MsgCrossVMCall the grantee could move the
	// granter's whole native balance with a System transfer, bounded by
	// nothing: the v3.2.8 rule (crossvm-on-behalf-evm-window) holds such a
	// grant to the granter's EVM window for EVM targets only. The account's
	// own top-level call, and a grant of MsgExecuteProgram (which names the
	// SVM explicitly), are unchanged; the refusal is decided before an async
	// call is queued or prepaid.
	FeatureCrossVMOnBehalfSVMRefused = "crossvm-on-behalf-svm-refused"

	// FeatureCrossVMSVMReturnOwnProgram returns, from a cross-VM call into
	// the SVM, only return data the called program set itself. A program that
	// set none, after invoking another program that did, used to hand the
	// caller the inner program's data as if it were its own answer.
	FeatureCrossVMSVMReturnOwnProgram = "crossvm-svm-return-own-program"

	// FeatureQCBPQCSubmitterOwnMessage strengthens qcb-pqc-submitter (C6):
	// a bridge message, legacy or QCB, must be one of the transaction's own
	// top-level messages, signed by the account it names with its
	// post-quantum key. "The account is a verified outer signer of the
	// transaction" alone let a contract holding the account's authz grant
	// (reached directly or by a cross-VM call in that transaction) dispatch
	// a withdrawal in its name while the account signed only a call to the
	// contract. The top-level rule holds on its own, whatever
	// qcb-pqc-submitter and the require_pqc_submitter param say. Messages
	// governance executes stay exempt.
	FeatureQCBPQCSubmitterOwnMessage = "qcb-pqc-submitter-own-message"

	// FeatureQCBLegacyAttestationLockdown extends qcb-legacy-lockdown to the
	// legacy attestation and execution path: under the lockdown no legacy
	// operation is attested or executed, so nothing is minted into a
	// bridge/<chain>/<asset> denom (which is also the QCB denom of the same
	// route and asset) outside the QCB mint accounting.
	FeatureQCBLegacyAttestationLockdown = "qcb-legacy-attestation-lockdown"

	// FeatureSVMWindowOwnMessage checks the signer of MsgOpenSVMWindow and
	// MsgCloseSVMWindow exactly as the EVM window messages are checked
	// (the consent-signer path: from pqc-consent-own-message the message
	// must be one of the transaction's own top-level messages, signed by the
	// account with its post-quantum key). Before it the SVM window messages
	// required only that the account signed the transaction.
	FeatureSVMWindowOwnMessage = "svm-window-own-message"

	// FeatureSVMSolanaTxTopLevelOnly refuses a MsgSolanaTransaction that is
	// not one of its carrier transaction's own top-level messages, at
	// dispatch: under an authz grant (the dispatch gate) and from a contract
	// or any other nested dispatch (the handler, before it reads anything).
	// Before it a nested copy placed ahead of the top-level one passed the
	// carrier check and ran, and the transaction was then reverted when the
	// top-level copy found its signature already executed.
	FeatureSVMSolanaTxTopLevelOnly = "svm-solana-tx-top-level-only"

	// FeatureCrossVMSVMStableError stores, for a failed cross-VM call into the
	// SVM, a stable error (the chain's registered error code and its fixed
	// description, bounded) in the call's record and response, never the
	// SVM runtime's own text. A queued call's record is consensus state, and
	// the runtime's text belongs to how the runtime library was built.
	FeatureCrossVMSVMStableError = "crossvm-svm-stable-error"

	// FeatureSVMExecuteOnBehalfWindow holds a MsgExecuteProgram that its
	// sender did not send itself (an authz grant exercised by a person or a
	// contract, or a nested self-exec) to the sender's SVM authorisation
	// window, as crossvm-on-behalf-evm-window holds such a call into the EVM
	// to the EVM window, with a budget of its own: the window must be live,
	// admit the program, and have an on-behalf transaction left
	// (on_behalf_max_txs, separate from the ed25519 key's max_txs); the
	// execution uses one of them, and the gross outflow it causes, the
	// identity lock and the token rule of svm-window-gross-outflow apply,
	// charged to on_behalf_max_value together with the SVM flat fee the
	// account pays for the message (svm-nested-flat-fee)
	// (above it the message reverts). Without a window, or with a zero
	// on-behalf budget, the message is refused. A nested MsgCreateAccount (its lamports), MsgDeployProgram (rent and
	// flat fee) and relayed MsgExecuteProgram (flat fee) are admitted the
	// same way, one on-behalf transaction each, their value counted against
	// on_behalf_max_value (which must therefore cover on_behalf_max_txs x
	// the flat fee). The account's own top-level message, a relayer's own
	// top-level relayed message and governance are unchanged.
	FeatureSVMExecuteOnBehalfWindow = "svm-execute-on-behalf-window"

	// FeatureSVMWindowGrossOutflow settles a window-authorised Solana
	// transaction (MsgSolanaTransaction signed by a window key) with the
	// relayed path's rules beside the loader / controlled-account rule, in
	// one pass, and charges the window the larger of the two: the gross
	// lamports that left every account the transaction names, less what
	// came back to the window's own account , and the account's native decrease plus what the accounts it
	// controls sent or handed to others. The account itself, and every
	// account it owns, keep their owner, data and executable flag (the
	// identity lock, checked during the run as well); an account of a user
	// program that changes needs the scope to admit that program. Token
	// accounts: under an explicit allowed_programs list a token account may
	// change only when the list names its token program; under the empty
	// (default) scope transfers, burns, freezes, thaws and closes run and
	// are counted in lamports only (token amounts are not counted in
	// max_value), while lasting grants (delegates, token account owner or
	// close authority, mint or freeze authority) are refused. On-behalf executions (svm-execute-on-behalf-window) use the
	// gross rule alone, which refuses token account changes unless the scope
	// names the token program and never offsets a credit.
	FeatureSVMWindowGrossOutflow = "svm-window-gross-outflow"
)

// V329TestXVMFeatures are the v3.2.9 switches of the cross-VM test rounds.
var V329TestXVMFeatures = []string{
	FeatureCrossVMOnBehalfSVMRefused,
	FeatureCrossVMSVMReturnOwnProgram,
	FeatureQCBPQCSubmitterOwnMessage,
	FeatureQCBLegacyAttestationLockdown,
	FeatureSVMWindowOwnMessage,
	FeatureSVMSolanaTxTopLevelOnly,
	FeatureCrossVMSVMStableError,
	FeatureSVMExecuteOnBehalfWindow,
	FeatureSVMWindowGrossOutflow,
}
