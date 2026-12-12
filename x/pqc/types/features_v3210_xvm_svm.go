package types

// v3.2.10: SVM programs as a cross-VM target of the EVM bridge, and lamports
// to a Solana key from every SVM execution path. Off below the v3.2.10 plan
// height (history replays byte-identically); each switch is read off the gas
// meter, so gas below the plan height is unchanged.
const (
	// FeatureCrossVMBridgeSVM opens the 0x0901 bridge to target VM 2 (SVM),
	// synchronously, for programs governance listed in the bridge allowlist as
	// "svm:<program base58>". Each entry is bound to the program as it is now
	// (pinned to its code hash and last deploy slot) or, unpinned, admitted
	// only while nobody but governance can upgrade the program. The caller is
	// the EVM frame's caller: a contract acts as its own canonical SVM
	// address; an EVM-lane account (no code, or an EIP-7702 designator) acts
	// only within both its EVM window (which must list 0x0901) and its SVM
	// window's on-behalf budget, settled as an on-behalf MsgExecuteProgram.
	// Below the switch target VM 2 is refused as before, and governance
	// cannot list an svm: entry.
	FeatureCrossVMBridgeSVM = "crossvm-bridge-svm"

	// FeatureSVMSolanaKeyCreditAnyPath admits lamports sent to a blank
	// System-owned account whose address is a Solana signer key (an ed25519
	// point) on every SVM execution path: MsgExecuteProgram, a cross-VM call
	// (MsgCrossVMCall or the EVM bridge) and the relayed path, as v3.2.9
	// admitted it inside a MsgSolanaTransaction only. The key spends with its
	// own signature through a Solana transaction, so the credit is not
	// stranded on any path. It changes where value may be sent only: no
	// signer, debit, owner or data rule.
	FeatureSVMSolanaKeyCreditAnyPath = "svm-solana-key-credit-any-path"

	// FeatureSVMDeployPrefundedAddress lets MsgDeployProgram take over a blank
	// record at the program address it derives (and, for the pre-loader
	// layout, at its data address): System-owned, not executable, no data,
	// no program. The record's lamports stay, added to the new account's. A
	// derived address is public and may be on the curve, so anyone could
	// credit it ahead (svm-solana-key-credit-any-path admits that on every
	// path) and block that deploy for ever; as svm-ata-prefunded-create does
	// for ATAs, the prefunded address no longer blocks it.
	FeatureSVMDeployPrefundedAddress = "svm-deploy-prefunded-address"
)

// V3210XVMSVMFeatures are the v3.2.10 switches of the EVM to SVM bridge.
var V3210XVMSVMFeatures = []string{
	FeatureCrossVMBridgeSVM,
	FeatureSVMSolanaKeyCreditAnyPath,
	FeatureSVMDeployPrefundedAddress,
}
