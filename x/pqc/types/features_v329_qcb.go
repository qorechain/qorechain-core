package types

// v3.2.9: the QoreChain Bridge (QCB) for Ethereum, Base, BSC and Solana.
// Below the v3.2.9 plan height all of these are off, so history replays
// byte-identically: the QCB messages are refused by their handlers, the
// bridge end blocker does nothing, and no QCB state exists.
//
// None of them opens a route. The upgrade handler writes the four routes
// "pending", and each is opened later, one at a time, by governance or by the
// bridge admin after the timelock, once its vault is deployed and audited.
// The wire formats are.
const (
	// FeatureQCBRoutes accepts the QCB route, asset and params messages, the
	// inbound deposit attestations (ML-DSA-87 quorum over the canonical
	// deposit: recipient, token, amount, nonce, vault and source chain bound,
	// replay keyed on the canonical deposit id), the guardian actions and the
	// bridge end blocker that mints deposits whose challenge window ended and
	// applies admin changes whose 48 h timelock passed.
	FeatureQCBRoutes = "qcb-routes"

	// FeatureQCBWithdrawals accepts MsgQCBWithdraw and the outbound
	// attestations and release signatures (Option C): the wrapped tokens are
	// escrowed, a canonical withdrawal digest is authorised by the ML-DSA-87
	// quorum, the classical committee publishes its signatures over it, and
	// the escrow is burned on an attested release or refunded on an attested
	// expiry or cancellation.
	FeatureQCBWithdrawals = "qcb-withdrawals"

	// FeatureQCBLegacyLockdown closes the pre-QCB bridge paths: no new
	// MsgBridgeDeposit or MsgBridgeWithdraw operation, the wormhole,
	// l2_anchored and light_client verifiers cannot be activated or used,
	// MsgUpdateChainConfig and MsgSetVerifierBootstrap are governance only,
	// and the bridge admin may only lower circuit breaker limits.
	FeatureQCBLegacyLockdown = "qcb-legacy-lockdown"

	// FeatureQCBPQCSubmitter refuses every bridge message whose signer is not
	// a verified post-quantum outer signer of the transaction (a registered
	// key and the hybrid signature), on every network, while the governance
	// param require_pqc_submitter is true (the default).
	FeatureQCBPQCSubmitter = "qcb-pqc-submitter"
)

// V329QCBFeatures are the v3.2.9 QCB switches.
var V329QCBFeatures = []string{
	FeatureQCBRoutes,
	FeatureQCBWithdrawals,
	FeatureQCBLegacyLockdown,
	FeatureQCBPQCSubmitter,
}
