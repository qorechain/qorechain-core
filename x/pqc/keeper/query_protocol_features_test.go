package keeper

import (
	"testing"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// The protocol features query lists every known feature with its state, and
// an enabled feature this binary does not know.
func TestQueryProtocolFeatures(t *testing.T) {
	ctx, k := setupKeeper(t)
	if err := k.EnableProtocolFeature(ctx, types.FeaturePQCPossessionFlag); err != nil {
		t.Fatal(err)
	}
	if err := k.EnableProtocolFeature(ctx, "from-a-newer-release"); err != nil {
		t.Fatal(err)
	}
	res, err := NewQueryServer(k).ProtocolFeatures(ctx, &types.QueryProtocolFeaturesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*types.ProtocolFeatureStatus{}
	for _, f := range res.Features {
		byName[f.Name] = f
	}
	if len(res.Features) != len(types.AllProtocolFeatures)+len(types.StagedProtocolFeatures)+len(types.ChainScopedProtocolFeatures)+1 {
		t.Fatalf("%d features listed", len(res.Features))
	}
	for _, f := range types.AllProtocolFeatures {
		s, ok := byName[f]
		if !ok || !s.Known || s.Enabled != (f == types.FeaturePQCPossessionFlag) {
			t.Fatalf("%s: %+v", f, s)
		}
	}
	// A chain-scoped feature is known and, until its handler runs on its
	// chain, off.
	for _, f := range types.ChainScopedProtocolFeatures {
		if s := byName[f]; s == nil || !s.Known || s.Enabled || s.Staged {
			t.Fatalf("chain-scoped %s: %+v", f, s)
		}
	}
	if s := byName["from-a-newer-release"]; s == nil || s.Known || !s.Enabled {
		t.Fatalf("unknown enabled feature: %+v", s)
	}
}
