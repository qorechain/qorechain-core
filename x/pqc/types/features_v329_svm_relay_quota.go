package types

// v3.2.9, final functional retest (R-1). The x/ai screen runs in block execution as well as in the mempool, so
// changing whom it counts a transaction against changes a consensus result.
// Below the v3.2.9 plan height the switch is off and the screen counts every
// transaction against its first signer, byte for byte as before.
const (
	// FeatureAISolanaPayerRateLimit counts a relayed Solana transaction (a
	// carrier whose only message is one MsgSolanaTransaction) against the
	// Solana fee payer that signed it, not against the relayer account that
	// signed the carrier. Before it every Solana transaction a gateway relayed
	// was counted against that gateway's single relayer account, so one wallet
	// could spend the relayer's whole per-sender quota (max_tx_per_minute per
	// 30 blocks) and every other wallet on that gateway was refused until the
	// window passed.
	//
	// With the switch, for such a carrier:
	//   - the fee payer has the per-sender quota and the anomaly history any
	//     sender has (keyed by the payer's base58 key, so it never shares a
	//     budget with a native account);
	//   - the relayer is still bounded, by an aggregate cap of
	//     x/ai SolanaRelayerAggregateFactor times max_tx_per_minute per 30
	//     blocks over all the Solana transactions it carries, kept apart from
	//     its own (non-carrier) transactions, so a relayer key can never flood
	//     the chain however many payers it carries for.
	// Everything else (the limit, the window, the scoring, the gas: screening
	// runs off the gas meter) is unchanged.
	FeatureAISolanaPayerRateLimit = "ai-solana-payer-rate-limit"
)

// V329SVMRelayQuotaFeatures are the switches of this file, enabled by the
// v3.2.9 release handler.
var V329SVMRelayQuotaFeatures = []string{
	FeatureAISolanaPayerRateLimit,
}
