package types

import sdk "github.com/cosmos/cosmos-sdk/types"

const (
	ModuleName = "lightnode"
	StoreKey   = ModuleName
	RouterKey  = ModuleName
)

var (
	ParamsKey       = []byte("lightnode/params")
	LightNodePrefix = []byte("lightnode/nodes/")
	RewardPoolKey   = []byte("lightnode/reward-pool")
	StatsKey        = []byte("lightnode/stats")

	// HeartbeatCursorKey holds, from lightnode-heartbeat-cursor, the node key
	// the bounded heartbeat grace check resumes from. It is outside
	// LightNodePrefix, so no node walk ever sees it.
	HeartbeatCursorKey = []byte("lightnode/heartbeat-cursor")

	// RewardStreamingMigratedKey marks that the one-off
	// lightnode-reward-streaming migration (reserve release, retroactive
	// credit) has run, so the step is a no-op if it is reached again. Its own
	// key, so the reward pool record keeps its shape and every read of it
	// (a claim's gas included) is unchanged. Outside LightNodePrefix.
	RewardStreamingMigratedKey = []byte("lightnode/reward-streaming-migrated")
)

// LightNodeKey returns the store key for a specific light node by operator address.
func LightNodeKey(address sdk.AccAddress) []byte {
	return append(LightNodePrefix, address.Bytes()...)
}
