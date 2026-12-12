package keeper

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	gateway "github.com/cosmos/gogogateway"
	"github.com/grpc-ecosystem/grpc-gateway/runtime"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// paramsCtxServer hands Params an sdk.Context, the way the node's gRPC router
// does, so the gateway route can be exercised in-process.
type paramsCtxServer struct {
	types.QueryServer
	ctx sdk.Context
}

func (s paramsCtxServer) Params(_ context.Context, r *types.QueryParamsRequest) (*types.QueryParamsResponse, error) {
	return s.QueryServer.Params(s.ctx, r)
}

// GET /qorechain/pqc/v1/params answered 501: the query did not exist. It
// serves the stored parameters, the hybrid mode spelled out.
func TestQueryParamsREST(t *testing.T) {
	ctx, k := setupKeeper(t)
	p := types.DefaultParams()
	p.HybridSignatureMode = types.HybridOptional
	p.AllowClassicalFallback = true
	if err := k.SetParams(ctx, p); err != nil {
		t.Fatal(err)
	}

	res, err := NewQueryServer(k).Params(ctx, &types.QueryParamsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	v := res.Params
	if v.HybridSignatureMode != 1 || v.HybridSignatureModeName != "optional" || !v.AllowClassicalFallback ||
		!v.PqcPrimary || v.MinSecurityLevel != p.MinSecurityLevel || v.DefaultMigrationBlocks != p.DefaultMigrationBlocks ||
		v.DefaultSignatureAlgo != uint32(p.DefaultSignatureAlgo) || v.DefaultSignatureAlgoName != p.DefaultSignatureAlgo.String() {
		t.Fatalf("params view: %+v", v)
	}

	mux := runtime.NewServeMux(runtime.WithMarshalerOption(runtime.MIMEWildcard,
		&gateway.JSONPb{EmitDefaults: true, OrigName: true}))
	if err := types.RegisterQueryHandlerServer(context.Background(), mux,
		paramsCtxServer{QueryServer: NewQueryServer(k), ctx: ctx}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/qorechain/pqc/v1/params", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /qorechain/pqc/v1/params = %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Params struct {
			HybridSignatureMode     int64  `json:"hybrid_signature_mode"`
			HybridSignatureModeName string `json:"hybrid_signature_mode_name"`
			PqcPrimary              bool   `json:"pqc_primary"`
		} `json:"params"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Params.HybridSignatureMode != 1 || body.Params.HybridSignatureModeName != "optional" || !body.Params.PqcPrimary {
		t.Fatalf("REST body: %s", rec.Body.String())
	}
}
