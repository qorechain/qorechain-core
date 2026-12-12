package app

import "github.com/qorechain/qorechain-core/rpc/qorjsonrpc"

// qor_getLaneConfiguration answers with the lanes this binary is configured
// with (static, no chain state). The lanes are configuration only: the
// mempool does not order by them yet.
func init() {
	qorjsonrpc.LaneConfiguration = func() interface{} {
		if ConfigureLanes == nil {
			return []LaneConfig{}
		}
		return ConfigureLanes()
	}
}
