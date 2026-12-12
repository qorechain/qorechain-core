package types

import "cosmossdk.io/math"

// RetroCreditExcluded lists the light node operators the
// lightnode-reward-streaming migration never credits retroactively, each with
// the reason. The list is explicit on purpose: whoever reads the release can
// see who is left out and why.
//
//   - qor13nrvxyp253nn99w62v9y0fjkw4wug80jgyrwmu: the Lightnodes session's own
//     mainnet test node (registered at 3,668,080, inactive since its last
//     heartbeat at 3,958,830). Not a third-party operator.
var RetroCreditExcluded = []string{
	"qor13nrvxyp253nn99w62v9y0fjkw4wug80jgyrwmu",
}

// RetroCreditNode is one node's line of the retroactive credit.
type RetroCreditNode struct {
	Address string
	// StartTime and EndTime bound the span credited (unix seconds): from the
	// later of the monthly cap going live and the node's registration, to the
	// block time of the migration.
	StartTime int64
	EndTime   int64
	// StartEstimated is true when the node's registration time is not in
	// state (registered before lightnode-registration-window) and was
	// interpolated from its registration height (see the keeper).
	StartEstimated bool
	// EndEstimated is true when the node stopped beating before the plan
	// block: its span ends at its last heartbeat plus the heartbeat interval
	// and grace period, a height placed in time by interpolation.
	EndEstimated bool
	// Stake is the node's bonded stake read at the plan block (state keeps
	// no stake history; see the keeper).
	Stake       math.Int
	Uptime      math.LegacyDec
	Entitlement math.Int
	Credited    math.Int
}

// RewardStreamingMigration is what the migration did.
type RewardStreamingMigration struct {
	Ran       bool
	Released  math.Int
	Available math.Int
	Credited  math.Int
	Nodes     []RetroCreditNode
	// Skipped names nodes left out, with the reason.
	Skipped map[string]string
}
