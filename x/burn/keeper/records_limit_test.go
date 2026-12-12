package keeper

import (
	"testing"

	"cosmossdk.io/math"
	"github.com/stretchr/testify/require"

	"github.com/qorechain/qorechain-core/x/burn/types"
)

// Records serves the default page for no limit, the requested
// count up to MaxRecordsLimit, and MaxRecordsLimit for anything larger.
func TestRecordsLimitIsClamped(t *testing.T) {
	k, ctx, _ := setupBurnKeeperWithLiability(t, math.ZeroInt())
	for h := int64(1); h <= MaxRecordsLimit+5; h++ {
		require.NoError(t, k.addBurnRecord(ctx, types.BurnRecord{
			Source: types.BurnSourceGasFee, Amount: math.NewInt(h), Height: h,
		}))
	}
	q := NewGRPCQueryServer(k)

	for _, tc := range []struct {
		limit uint64
		want  int
	}{
		{0, DefaultRecordsLimit},
		{2, 2},
		{MaxRecordsLimit, MaxRecordsLimit},
		{MaxRecordsLimit + 1, MaxRecordsLimit},
		{1 << 62, MaxRecordsLimit},
	} {
		res, err := q.Records(ctx, &types.QueryRecordsRequest{Limit: tc.limit})
		require.NoError(t, err)
		require.Len(t, res.Records, tc.want, "limit %d", tc.limit)
		require.Equal(t, int64(MaxRecordsLimit+5), res.Records[0].Height, "newest first")
	}
	res, err := q.Records(ctx, nil)
	require.NoError(t, err)
	require.Len(t, res.Records, DefaultRecordsLimit)
}
