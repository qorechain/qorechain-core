package types

// v3.2.9 light node reward streaming (operator report of 2026-11-18, verified
// on mainnet: light nodes earned about 0.075 QOR a day instead of up to the
// 2,000 QOR a month bound). Below the v3.2.9 plan height it is off, so history
// replays byte-identically on mainnet and on the public testnet.
const (
	// FeatureLightnodeRewardStreaming keeps the light node rewards that a
	// settlement does not pay in the pool, up to a buffer of two epochs of the
	// module's expected inflow, instead of sweeping all of it into the
	// reserved pool. Each settlement offers the pool's released (payable)
	// part plus the expected inflow prorated over the blocks since the
	// previous settlement, split by stake times uptime and bounded per node
	// by the monthly cap prorated over the time since the previous
	// settlement (and since the node's registration). Only the part above
	// the buffer is swept into the reserve. Before it the emission, which
	// reaches the module once per inflation epoch, was bounded by about 320
	// seconds of the monthly cap at the first settlement after it arrived and
	// the rest (about 99.99%) was swept into the reserve at once.
	FeatureLightnodeRewardStreaming = "lightnode-reward-streaming"
)

// V329LightnodeRewardFeatures are the v3.2.9 switches of the light node
// reward streaming fix.
var V329LightnodeRewardFeatures = []string{
	FeatureLightnodeRewardStreaming,
}
