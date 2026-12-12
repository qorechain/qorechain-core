package types

// v3.2.9 CosmWasm test rounds. Below the
// v3.2.9 plan height every switch here is off, so history replays
// byte-identically on mainnet and on the public testnet. (Not named
// *_wasm.go: Go reads that suffix as GOARCH=wasm and leaves the file out of
// every real build.)
const (
	// FeatureWasmInstantiateConfigNarrowOnly lets a code's creator only
	// narrow its instantiate permission (MsgUpdateInstantiateConfig with a
	// permission that is a subset of the code's current one); widening it is
	// the governance authority's. Before it wasmd let the creator set any
	// permission within the chain's instantiate default, so on a chain whose
	// default is Everybody (the public testnet) the creator of a code the
	// v3.2.5 step closed (unreviewed code uploaded while upload was
	// permissionless) could reopen it to Everybody and undo the step. With
	// upload governance-only, creators other than governance exist only for
	// such old codes.
	FeatureWasmInstantiateConfigNarrowOnly = "wasm-instantiate-config-narrow-only"

	// FeatureCrossVMReentryBytes keys a cross-VM call frame by its lane and
	// the address bytes its target names (EVM 20 bytes, CosmWasm bech32
	// data whatever the prefix, SVM the decoded 32 bytes). Below it frames
	// compare as crossvm-reentry-canonical made them: case folded, but the
	// bech32 prefix kept and SVM targets as written.
	FeatureCrossVMReentryBytes = "crossvm-reentry-bytes"

	// FeatureIBCWasmLightClientCodeChecked holds 08-wasm light client code to
	// the x/wasm code filter's upload checks when governance stores it
	// (ibc.lightclients.wasm.v1.MsgStoreCode): the bytecode check, float
	// operators refused, the module shape bounds, custom sections, function
	// count and conservative compiled size. Below it 08-wasm code is checked
	// only by wasmvm's own analysis.
	FeatureIBCWasmLightClientCodeChecked = "ibc-wasm-light-client-code-checked"
)

// V329TestWasmFeatures are the v3.2.9 switches of the CosmWasm test rounds.
var V329TestWasmFeatures = []string{
	FeatureWasmInstantiateConfigNarrowOnly,
	FeatureCrossVMReentryBytes,
	FeatureIBCWasmLightClientCodeChecked,
}
