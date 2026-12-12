package app

import (
	"context"

	gogogrpc "github.com/cosmos/gogoproto/grpc"
	"google.golang.org/grpc"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"

	ibcwasmtypes "github.com/cosmos/ibc-go/modules/light-clients/08-wasm/v10/types"

	"github.com/qorechain/qorechain-core/x/wasmfilter"
)

// The 08-wasm light client VM is a wasmvm instance of its own, apart from
// x/wasm's, so the CosmWasm code filter's engine decorator never sees it. Its
// code enters through one door, ibc.lightclients.wasm.v1.MsgStoreCode, which
// the 08-wasm keeper accepts from the governance authority alone and only
// from ibc-wasm-light-client (gatedConfigurator). From
// ibc-wasm-light-client-code-checked that door also applies the filter's
// upload checks (wasmfilter.CheckLightClientCode) before the keeper stores
// the code: governance cannot, by mistake or through a compromised proposal,
// install a module the chain refuses to run as a contract (floats, oversized
// set-up, huge compiled size). MigrateContract and RemoveChecksum only point
// clients at, or drop, code already stored, so they need no check.
//
// Why it is safe on the governance-only path: the check runs after the
// signer is found to be the authority, so an account's message is refused by
// the keeper exactly as before and costs no inspection; the work is bounded
// by the light client VM's own size limit (ibcwasmtypes.MaxWasmSize, 3 MiB,
// larger than wasmd's), so a light client wasmd would think too large is not
// refused for size alone; the check is pure (no state, no gas, the same
// verdict on every node and architecture); and below the switch the message
// goes to the keeper untouched, so history replays byte-identically. Today no
// 08-wasm code is stored on the public testnet (checksums query empty on
// 2026-11-16), so nothing stored escapes the check.

// wasmClientMsgService is the 08-wasm Msg service's name (its descriptor is
// unexported upstream).
const wasmClientMsgService = "ibc.lightclients.wasm.v1.Msg"

// wasmClientCheckedConfigurator decorates the 08-wasm message server.
type wasmClientCheckedConfigurator struct {
	module.Configurator
	on        func(sdk.Context) bool
	authority func() string
}

func (c wasmClientCheckedConfigurator) MsgServer() gogogrpc.Server {
	return wasmClientCheckedRegistrar{inner: c.Configurator.MsgServer(), on: c.on, authority: c.authority}
}

type wasmClientCheckedRegistrar struct {
	inner     gogogrpc.Server
	on        func(sdk.Context) bool
	authority func() string
}

func (r wasmClientCheckedRegistrar) RegisterService(sd *grpc.ServiceDesc, ss any) {
	if impl, ok := ss.(ibcwasmtypes.MsgServer); ok && sd.ServiceName == wasmClientMsgService {
		ss = wasmClientCheckedMsgServer{MsgServer: impl, on: r.on, authority: r.authority}
	}
	r.inner.RegisterService(sd, ss)
}

type wasmClientCheckedMsgServer struct {
	ibcwasmtypes.MsgServer
	on        func(sdk.Context) bool
	authority func() string
}

func (s wasmClientCheckedMsgServer) StoreCode(goCtx context.Context, msg *ibcwasmtypes.MsgStoreCode) (*ibcwasmtypes.MsgStoreCodeResponse, error) {
	if msg != nil && msg.Signer == s.authority() && s.on(sdk.UnwrapSDKContext(goCtx)) {
		if err := wasmfilter.CheckLightClientCode(msg.WasmByteCode, ibcwasmtypes.MaxWasmSize); err != nil {
			return nil, err
		}
	}
	return s.MsgServer.StoreCode(goCtx, msg)
}
