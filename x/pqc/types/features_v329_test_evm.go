package types

// v3.2.9 EVM lane test round. Below the v3.2.9 plan height it is
// off, so history replays byte-identically.
const (
	// FeatureEVMLogBoundsFrameScoped makes the refusal of a log past the
	// per-message log bounds (FeatureEVMMessageLogBounds) part of the frame
	// that emitted it: when that frame reverts (a REVERT its caller catches,
	// an out-of-gas callee) the refusal is undone with the frame's logs, and
	// only logs the message keeps can fail it (cosmos-evm patch 0100).
	// Without it a callee given enough gas could fail every caller that
	// caught its revert. The bounds stay absolute either way.
	FeatureEVMLogBoundsFrameScoped = "evm-message-log-bounds-frame-scoped"

	// FeatureEVMPrecompileAddressesCanonical makes MsgUpdateParams of the
	// EVM module store active_static_precompiles in the EIP-55 form the
	// keeper matches and refuse an invalid, duplicated or unknown address
	// (cosmos-evm patch 0103). Below it an address in another case was
	// accepted and stayed silently inactive. The v3.2.9 handler rewrites the
	// stored list in that form once.
	FeatureEVMPrecompileAddressesCanonical = "evm-precompile-addresses-canonical"
)

// V329TestEVMFeatures are the v3.2.9 switches from the EVM lane test round.
var V329TestEVMFeatures = []string{
	FeatureEVMLogBoundsFrameScoped,
	FeatureEVMPrecompileAddressesCanonical,
}
