package types

// QCBBetaAssetTemplate is the mainnet beta cap proposal of design section 4.1
// for one asset, in its base units. It is not written to state: an asset is
// registered by its own MsgQCBSetAsset, with the counterparty token address,
// after the vault is deployed. The figures assume ETH $3,000, BNB $600,
// SOL $150, BTC $100,000 and stablecoins at $1 (per transfer about $5k, daily
// in $50k, daily out $25k, minted cap $250k, challenge above about $2.5k,
// minimum withdrawal about $10). Recompute with live prices before use.
type QCBBetaAssetTemplate struct {
	Route  string
	Symbol string
	// Decimals of the source token. USDC and USDT on BSC have 18.
	Decimals uint32
	Asset    QCBAsset // Route, Symbol, Decimals and the caps; Token left empty
}

func qcbTemplate(route, symbol string, dec uint32, perTransfer, dailyIn, dailyOut, maxMinted, large, minW, fee string) QCBBetaAssetTemplate {
	return QCBBetaAssetTemplate{Route: route, Symbol: symbol, Decimals: dec, Asset: QCBAsset{
		Route: route, Symbol: symbol, Decimals: dec, Enabled: true,
		MinWithdraw: minW, WithdrawFee: fee,
		MaxPerTransferIn: perTransfer, MaxPerTransferOut: perTransfer,
		DailyIn: dailyIn, DailyOut: dailyOut, MaxMinted: maxMinted, LargeDepositThreshold: large,
	}}
}

// QCBBetaAssetTemplates lists the proposed v3.2.9 assets with the mainnet
// beta caps. Diana uses the same structure with test amounts.
func QCBBetaAssetTemplates() []QCBBetaAssetTemplate {
	const (
		e18 = "000000000000000000"
		e6  = "000000"
	)
	return []QCBBetaAssetTemplate{
		// Ethereum: fee covers about $3 of L1 release gas.
		qcbTemplate(QCBRouteEthereum, "ETH", 18, "1600000000000000000", "16"+e18, "8"+e18, "80"+e18, "800000000000000000", "3000000000000000", "1000000000000000"),
		qcbTemplate(QCBRouteEthereum, "USDC", 6, "5000"+e6, "50000"+e6, "25000"+e6, "250000"+e6, "2500"+e6, "10"+e6, "3"+e6),
		qcbTemplate(QCBRouteEthereum, "USDT", 6, "5000"+e6, "50000"+e6, "25000"+e6, "250000"+e6, "2500"+e6, "10"+e6, "3"+e6),
		qcbTemplate(QCBRouteEthereum, "WBTC", 8, "5000000", "50000000", "25000000", "250000000", "2500000", "10000", "3000"),
		// Base: fee about $0.10.
		qcbTemplate(QCBRouteBase, "ETH", 18, "1600000000000000000", "16"+e18, "8"+e18, "80"+e18, "800000000000000000", "3000000000000000", "30000000000000"),
		qcbTemplate(QCBRouteBase, "USDC", 6, "5000"+e6, "50000"+e6, "25000"+e6, "250000"+e6, "2500"+e6, "10"+e6, "100000"),
		// BSC: 18-decimal stablecoins; fee about $0.10.
		qcbTemplate(QCBRouteBSC, "BNB", 18, "8"+e18, "80"+e18, "40"+e18, "400"+e18, "4"+e18, "20000000000000000", "200000000000000"),
		qcbTemplate(QCBRouteBSC, "USDC", 18, "5000"+e18, "50000"+e18, "25000"+e18, "250000"+e18, "2500"+e18, "10"+e18, "100000000000000000"),
		qcbTemplate(QCBRouteBSC, "USDT", 18, "5000"+e18, "50000"+e18, "25000"+e18, "250000"+e18, "2500"+e18, "10"+e18, "100000000000000000"),
		// Solana: fee about $0.05.
		qcbTemplate(QCBRouteSolana, "SOL", 9, "33000000000", "330000000000", "165000000000", "1650000000000", "16000000000", "70000000", "300000"),
		qcbTemplate(QCBRouteSolana, "USDC", 6, "5000"+e6, "50000"+e6, "25000"+e6, "250000"+e6, "2500"+e6, "10"+e6, "50000"),
	}
}
