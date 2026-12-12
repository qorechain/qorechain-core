package types

// v3.2.9 fixes from the 2026-11-16 incident-variant review. Below the v3.2.9
// plan height every switch here is off, so history replays byte-identically
// on mainnet and on the public testnet.
const (
	// FeatureSVMLaneCircuitBreaker makes the circuit breaker close the SVM
	// lane as a whole instead of one message type at a time. Before it the
	// breaker was consulted only for the URL of the routed message, so
	// tripping MsgExecuteProgram (and MsgDeployProgram, MsgCreateAccount,
	// MsgCrossVMCall) left MsgSolanaTransaction running programs through the
	// same execution engine. From the switch the SVM keeper itself refuses
	// every execution (ExecuteProgram: MsgExecuteProgram, a Solana
	// transaction, a cross-VM call, a queued cross-VM call) while
	// MsgExecuteProgram or MsgSolanaTransaction is tripped, every deploy while
	// MsgDeployProgram is also tripped, and MsgCreateAccount while it is. The
	// breaker is read off the gas meter, so gas is the same either way.
	FeatureSVMLaneCircuitBreaker = "svm-lane-circuit-breaker"
)

// V329IncidentFeatures are the v3.2.9 switches of the incident-variant fixes.
var V329IncidentFeatures = []string{
	FeatureSVMLaneCircuitBreaker,
}
