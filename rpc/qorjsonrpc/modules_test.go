package qorjsonrpc

import (
	"bytes"
	"context"
	"sort"
	"strings"
	"testing"

	gogogrpc "github.com/cosmos/gogoproto/grpc"
	"github.com/ethereum/go-ethereum/rpc"
	"google.golang.org/grpc"

	babylontypes "github.com/qorechain/qorechain-core/x/babylon/types"
)

// recordingConn answers every gRPC query with an empty response and records
// the method it was asked.
type recordingConn struct{ methods []string }

func (c *recordingConn) Invoke(_ context.Context, method string, _, _ interface{}, _ ...grpc.CallOption) error {
	c.methods = append(c.methods, method)
	return nil
}

func (c *recordingConn) NewStream(context.Context, *grpc.StreamDesc, string, ...grpc.CallOption) (grpc.ClientStream, error) {
	panic("not used")
}

var _ gogogrpc.ClientConn = (*recordingConn)(nil)

// S1: every qor_ method the QoreChain SDK documents and the node can answer
// from a module query is served under the SDK's exact name, from that query.
func TestQorModulesServeTheSDKMethods(t *testing.T) {
	conn := &recordingConn{}
	srv := rpc.NewServer()
	if err := srv.RegisterName(Namespace, &ModulesAPI{conn: conn}); err != nil {
		t.Fatal(err)
	}
	c := rpc.DialInProc(srv)
	defer c.Close()
	calls := map[string][]interface{}{
		"qor_getPQCKeyStatus":         {"qor1x"},
		"qor_getHybridSignatureMode":  nil,
		"qor_getAIStats":              nil,
		"qor_getCrossVMMessage":       {"m1"},
		"qor_getReputationScore":      {"qorvaloper1x"},
		"qor_getLayerInfo":            {"l1"},
		"qor_getBridgeStatus":         {"ethereum"},
		"qor_getRLAgentStatus":        nil,
		"qor_getRLObservation":        nil,
		"qor_getRLReward":             nil,
		"qor_getBurnStats":            nil,
		"qor_getInflationRate":        nil,
		"qor_getTokenomicsOverview":   nil,
		"qor_getRollupStatus":         {"r1"},
		"qor_listRollups":             nil,
		"qor_getSettlementBatch":      {"r1", 3},
		"qor_getDABlobStatus":         {"r1", 2},
		"qor_getAbstractAccount":      {"qor1x"},
		"qor_getGasAbstractionConfig": nil,
		"qor_getXQOREPosition":        {"qor1x"},
		"qor_getPoolClassification":   {"qorvaloper1x"},
		"qor_suggestRollupProfile":    {"defi"},
		"qor_getBTCStakingPosition":   {"qor1x"},
		"qor_getFairBlockStatus":      nil,
	}
	names := make([]string, 0, len(calls))
	for m := range calls {
		names = append(names, m)
	}
	sort.Strings(names)
	for _, m := range names {
		var out interface{}
		before := len(conn.methods)
		if err := c.Call(&out, m, calls[m]...); err != nil {
			t.Fatalf("%s: %v", m, err)
		}
		if len(conn.methods) == before {
			t.Fatalf("%s asked no query", m)
		}
		for _, q := range conn.methods[before:] {
			if !strings.HasPrefix(q, "/qorechain.") {
				t.Fatalf("%s asked %s", m, q)
			}
		}
	}
	// qor_getLaneConfiguration is static (no query).
	prev := LaneConfiguration
	defer func() { LaneConfiguration = prev }()
	LaneConfiguration = func() interface{} { return []string{"lane"} }
	var lanes []string
	if err := c.Call(&lanes, "qor_getLaneConfiguration"); err != nil || len(lanes) != 1 {
		t.Fatalf("qor_getLaneConfiguration: %v %v", lanes, err)
	}
	// A missing argument is refused, not sent to the chain.
	var out interface{}
	if err := c.Call(&out, "qor_getPQCKeyStatus", ""); err == nil {
		t.Fatal("an empty address was accepted")
	}
}

// capturingConn records the last request it was sent.
type capturingConn struct{ req interface{} }

func (c *capturingConn) Invoke(_ context.Context, _ string, req, _ interface{}, _ ...grpc.CallOption) error {
	c.req = req
	return nil
}

func (c *capturingConn) NewStream(context.Context, *grpc.StreamDesc, string, ...grpc.CallOption) (grpc.ClientStream, error) {
	panic("not used")
}

// Qor_getBTCStakingPosition takes the page key of the previous
// answer (base64 next_key), so a caller can read past the first page.
func TestBTCStakingPositionPaged(t *testing.T) {
	conn := &capturingConn{}
	srv := rpc.NewServer()
	if err := srv.RegisterName(Namespace, &ModulesAPI{conn: conn}); err != nil {
		t.Fatal(err)
	}
	c := rpc.DialInProc(srv)
	defer c.Close()
	var out interface{}
	if err := c.Call(&out, "qor_getBTCStakingPosition", "qor1x"); err != nil {
		t.Fatal(err)
	}
	if r := conn.req.(*babylontypes.QueryStakingPositionsRequest); r.Address != "qor1x" || r.Pagination != nil {
		t.Fatalf("first page: %+v", r)
	}
	if err := c.Call(&out, "qor_getBTCStakingPosition", "qor1x", "AQID"); err != nil {
		t.Fatal(err)
	}
	if r := conn.req.(*babylontypes.QueryStakingPositionsRequest); r.Pagination == nil || !bytes.Equal(r.Pagination.Key, []byte{1, 2, 3}) {
		t.Fatalf("next page: %+v", r)
	}
	if err := c.Call(&out, "qor_getBTCStakingPosition", "qor1x", "not base64!"); err == nil {
		t.Fatal("a malformed page key was accepted")
	}
}
