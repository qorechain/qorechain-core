package types

// v3.2.9: Solana compatibility of the SVM lane. Below the v3.2.9 plan height
// all of these are off, so history replays byte-identically: the new
// messages are refused by their handlers and the ante handler, and no state
// they would write exists.
//
// None of them opens the SVM lane. It stays closed by the compile-time switch
// in the SVM keeper and by params.Enabled (governed on the public testnet
// only, svm-lane-governed), and every path below checks Enabled.
const (
	// FeatureSVMSolanaWireTx accepts MsgSolanaTransaction: a Solana
	// wire-format transaction (legacy or v0 without lookup tables) carried by
	// a relayer and executed through consensus. Every required ed25519
	// signature is verified in the ante handler, the recent blockhash must be
	// one of the last 150 block hashes the SVM recorded (base58 of the block's
	// app hash, which getLatestBlockhash serves), and the first signature is
	// remembered while its blockhash is valid, so a transaction runs at most
	// once. The fee (5000 lamports per signature) is taken from the fee payer
	// in the ante handler and paid to the relayer, so it is charged, and the
	// signature consumed, whether execution then succeeds or fails, as on
	// Solana. The instructions run in order and atomically.
	//
	// The post-quantum boundary: a plain ed25519 signature authorises only
	// accounts whose address is that key (non-canonical, store-backed SVM
	// accounts). A canonical, bank-backed account can act through a Solana
	// signature only inside an SVM window it opened with its post-quantum
	// key (FeatureSVMPQCWindow).
	FeatureSVMSolanaWireTx = "svm-solana-wire-tx"

	// FeatureSVMPQCWindow accepts MsgOpenSVMWindow and MsgCloseSVMWindow, the
	// SVM counterpart of the EVM window: an account authorises one ed25519
	// key, with its post-quantum signature, to sign Solana transactions for
	// it, bounded by blocks, transaction count and total outflow (fees
	// included), optionally only towards listed programs. Each admitted
	// transaction emits pqc_svm_window_used. A key rotation or migration ends
	// the window, as it ends the EVM window. The window messages are consent
	// messages: authz cannot carry them and the handler requires the account
	// to be an outer post-quantum signer of the transaction.
	FeatureSVMPQCWindow = "svm-pqc-authorisation-window"
)

// V329SVMFeatures are the v3.2.9 switches for Solana compatibility of the SVM
// lane.
var V329SVMFeatures = []string{
	FeatureSVMSolanaWireTx,
	FeatureSVMPQCWindow,
}
