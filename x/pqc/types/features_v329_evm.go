package types

// v3.2.9: EVM execution accounting. Below the v3.2.9 plan height both are
// off, so history replays byte-identically.
const (
	// FeatureEVMMessageLogBounds bounds the logs one EVM message keeps at
	// 65,536 entries and 4 MiB of log data (cosmos-evm patch 0095). A
	// message past either bound fails: its state changes are reverted, it
	// keeps no log and it uses its whole gas limit. eth_call and
	// eth_estimateGas follow the same rule. Below it a message keeps every
	// log it emits.
	FeatureEVMMessageLogBounds = "evm-message-log-bounds"

	// FeatureEVMInternalRunRefundDeferred makes a module's internal EVM run
	// (an ERC-20 conversion, a cross-VM call into the EVM) take no gas
	// refund from the StateDB's refund counter (cosmos-evm patch 0096): the
	// refunds it earns stay with the outer transaction, which applies them
	// once under the EIP-3529 cap. Below it an internal run is refunded the
	// whole counter, uncapped.
	FeatureEVMInternalRunRefundDeferred = "evm-internal-run-refund-deferred"
)

// V329EVMFeatures are the v3.2.9 switches for EVM execution accounting.
var V329EVMFeatures = []string{
	FeatureEVMMessageLogBounds,
	FeatureEVMInternalRunRefundDeferred,
}
