package pqc

import (
	"fmt"

	"cosmossdk.io/log"
	sdkmath "cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"

	"github.com/qorechain/qorechain-core/x/pqc/ffi"
	"github.com/qorechain/qorechain-core/x/pqc/keeper"
	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// keeperAdapter wraps the concrete keeper.Keeper to satisfy the PQCKeeper interface.
type keeperAdapter struct {
	k keeper.Keeper
}

func (a *keeperAdapter) PQCClient() PQCClient                   { return a.k.PQCClient() }
func (a *keeperAdapter) Logger() log.Logger                     { return a.k.Logger() }
func (a *keeperAdapter) GetParams(ctx sdk.Context) types.Params { return a.k.GetParams(ctx) }
func (a *keeperAdapter) SetParams(ctx sdk.Context, p types.Params) error {
	return a.k.SetParams(ctx, p)
}
func (a *keeperAdapter) GetPQCAccount(ctx sdk.Context, addr string) (types.PQCAccountInfo, bool) {
	return a.k.GetPQCAccount(ctx, addr)
}
func (a *keeperAdapter) HasPQCAccount(ctx sdk.Context, addr string) bool {
	return a.k.HasPQCAccount(ctx, addr)
}

// GetEVMLimits is the EVM window decorator's gas cap source (evmLimitsKeeper).
func (a *keeperAdapter) GetEVMLimits(ctx sdk.Context) types.EVMLimits {
	return a.k.GetEVMLimits(ctx)
}

// EVMLaneKey is the EVM window decorator's key check (evmLaneKeyKeeper).
func (a *keeperAdapter) EVMLaneKey(ctx sdk.Context, addr string) bool {
	return a.k.EVMLaneKey(ctx, addr)
}
func (a *keeperAdapter) SetPQCAccount(ctx sdk.Context, info types.PQCAccountInfo) error {
	return a.k.SetPQCAccount(ctx, info)
}

func (a *keeperAdapter) EnableProtocolFeature(ctx sdk.Context, name string) error {
	return a.k.EnableProtocolFeature(ctx, name)
}
func (a *keeperAdapter) ProtocolFeatureEnabled(ctx sdk.Context, name string) bool {
	return a.k.ProtocolFeatureEnabled(ctx, name)
}
func (a *keeperAdapter) GetEVMWindow(ctx sdk.Context, addr sdk.AccAddress) (types.EVMAuthWindow, bool) {
	return a.k.GetEVMWindow(ctx, addr)
}
func (a *keeperAdapter) SetEVMWindow(ctx sdk.Context, addr sdk.AccAddress, w types.EVMAuthWindow) error {
	return a.k.SetEVMWindow(ctx, addr, w)
}
func (a *keeperAdapter) DeleteEVMWindow(ctx sdk.Context, addr sdk.AccAddress) {
	a.k.DeleteEVMWindow(ctx, addr)
}
func (a *keeperAdapter) ConsumeEVMWindow(ctx sdk.Context, addr sdk.AccAddress, outflow sdkmath.Int) error {
	return a.k.ConsumeEVMWindow(ctx, addr, outflow)
}
func (a *keeperAdapter) GetEVMDelegationConsent(ctx sdk.Context, addr sdk.AccAddress) (types.EVMDelegationConsent, bool) {
	return a.k.GetEVMDelegationConsent(ctx, addr)
}
func (a *keeperAdapter) SetEVMDelegationConsent(ctx sdk.Context, addr sdk.AccAddress, c types.EVMDelegationConsent) error {
	return a.k.SetEVMDelegationConsent(ctx, addr, c)
}
func (a *keeperAdapter) DeleteEVMDelegationConsent(ctx sdk.Context, addr sdk.AccAddress) {
	a.k.DeleteEVMDelegationConsent(ctx, addr)
}
func (a *keeperAdapter) ConsumeEVMDelegationConsent(ctx sdk.Context, addr sdk.AccAddress, delegate common.Address) error {
	return a.k.ConsumeEVMDelegationConsent(ctx, addr, delegate)
}
func (a *keeperAdapter) IncrementPQCVerifications(ctx sdk.Context) {
	a.k.IncrementPQCVerifications(ctx)
}
func (a *keeperAdapter) IncrementClassicalFallbacks(ctx sdk.Context) {
	a.k.IncrementClassicalFallbacks(ctx)
}
func (a *keeperAdapter) IncrementMLKEMOperations(ctx sdk.Context)   { a.k.IncrementMLKEMOperations(ctx) }
func (a *keeperAdapter) GetStats(ctx sdk.Context) types.PQCStats    { return a.k.GetStats(ctx) }
func (a *keeperAdapter) SetStats(ctx sdk.Context, s types.PQCStats) { a.k.SetStats(ctx, s) }

// Hybrid signature methods (v1.1.0)
func (a *keeperAdapter) GetHybridSignatureMode(ctx sdk.Context) types.HybridSignatureMode {
	return a.k.GetHybridSignatureMode(ctx)
}
func (a *keeperAdapter) IncrementHybridVerifications(ctx sdk.Context) {
	a.k.IncrementHybridVerifications(ctx)
}

// Algorithm registry (v0.6.0)
func (a *keeperAdapter) RegisterAlgorithm(ctx sdk.Context, algo types.AlgorithmInfo) error {
	return a.k.RegisterAlgorithm(ctx, algo)
}
func (a *keeperAdapter) GetAlgorithm(ctx sdk.Context, id types.AlgorithmID) (types.AlgorithmInfo, error) {
	return a.k.GetAlgorithm(ctx, id)
}
func (a *keeperAdapter) ListAlgorithms(ctx sdk.Context) []types.AlgorithmInfo {
	return a.k.ListAlgorithms(ctx)
}
func (a *keeperAdapter) UpdateAlgorithmStatus(ctx sdk.Context, id types.AlgorithmID, status types.AlgorithmStatus) error {
	return a.k.UpdateAlgorithmStatus(ctx, id, status)
}
func (a *keeperAdapter) GetActiveSignatureAlgorithms(ctx sdk.Context) []types.AlgorithmInfo {
	return a.k.GetActiveSignatureAlgorithms(ctx)
}
func (a *keeperAdapter) GetActiveKEMAlgorithms(ctx sdk.Context) []types.AlgorithmInfo {
	return a.k.GetActiveKEMAlgorithms(ctx)
}

// Migration (v0.6.0)
func (a *keeperAdapter) GetMigration(ctx sdk.Context, fromID types.AlgorithmID) (types.MigrationInfo, bool) {
	return a.k.GetMigration(ctx, fromID)
}
func (a *keeperAdapter) SetMigration(ctx sdk.Context, migration types.MigrationInfo) error {
	return a.k.SetMigration(ctx, migration)
}
func (a *keeperAdapter) DeleteMigration(ctx sdk.Context, fromID types.AlgorithmID) {
	a.k.DeleteMigration(ctx, fromID)
}

// Genesis
func (a *keeperAdapter) InitGenesis(ctx sdk.Context, gs types.GenesisState) { a.k.InitGenesis(ctx, gs) }
func (a *keeperAdapter) ExportGenesis(ctx sdk.Context) *types.GenesisState {
	return a.k.ExportGenesis(ctx)
}

// RealNewPQCClient creates the real FFI client after checking, once per
// process, that the dynamically loaded libqorepqc is a standards-conformant
// build. A node with a stale or substituted library stops here, naming the
// file it loaded, instead of verifying signatures with it.
func RealNewPQCClient() PQCClient {
	c := ffi.NewFFIClient()
	// v3.2.9: the library must be built from the
	// source this binary was built for, not only pass the known-answer test.
	if err := ffi.CheckSourceFingerprint(); err != nil {
		panic(fmt.Sprintf("refusing to start: %v (loaded %q)", err, ffi.LibraryPath()))
	}
	if err := ffi.StartupSelfTest(); err != nil {
		panic(fmt.Sprintf("libqorepqc self-test failed: %v (loaded %q, version %q); install the libqorepqc shipped with this qorechaind release",
			err, ffi.LibraryPath(), c.Version()))
	}
	return c
}

// RealPQCLibraryInfo reports the libqorepqc the process loaded (path and
// version string) for the start-up log.
func RealPQCLibraryInfo() (string, string) {
	return ffi.LibraryPath(), ffi.NewFFIClient().Version()
}

// RealNewPQCKeeper creates the real PQC keeper wrapped in the adapter.
// SVM-lane authorisation window (v3.2.9). The SVM keeper finds these by a
// type assertion on the PQC keeper it holds; without them on the adapter no
// window would ever resolve (closed, but the feature would not work).
func (a *keeperAdapter) GetSVMWindowByPubkey(ctx sdk.Context, pubkey [32]byte) (sdk.AccAddress, types.SVMAuthWindow, bool) {
	return a.k.GetSVMWindowByPubkey(ctx, pubkey)
}

func (a *keeperAdapter) CanonicalizeStoredAddresses(ctx sdk.Context) int {
	return a.k.CanonicalizeStoredAddresses(ctx)
}

func (a *keeperAdapter) QuarantineKEMSigningRecords(ctx sdk.Context) (int, error) {
	return a.k.QuarantineKEMSigningRecords(ctx)
}

func (a *keeperAdapter) SVMWindowKeyUsable(ctx sdk.Context, addr sdk.AccAddress) bool {
	return a.k.SVMWindowKeyUsable(ctx, addr)
}

func (a *keeperAdapter) ChargeSVMWindowTx(ctx sdk.Context, addr sdk.AccAddress, fee sdkmath.Int, solanaSig string) error {
	return a.k.ChargeSVMWindowTx(ctx, addr, fee, solanaSig)
}

// GetSVMWindow is the window of an account (v3.2.9 svm-execute-on-behalf-window:
// a MsgExecuteProgram on the account's behalf acts within it).
func (a *keeperAdapter) GetSVMWindow(ctx sdk.Context, addr sdk.AccAddress) (types.SVMAuthWindow, bool) {
	return a.k.GetSVMWindow(ctx, addr)
}

// ChargeSVMWindowOnBehalfTx and ChargeSVMWindowOnBehalfValue charge a
// window's on-behalf budget (svm-execute-on-behalf-window).
func (a *keeperAdapter) ChargeSVMWindowOnBehalfTx(ctx sdk.Context, addr sdk.AccAddress) error {
	return a.k.ChargeSVMWindowOnBehalfTx(ctx, addr)
}

func (a *keeperAdapter) ChargeSVMWindowOnBehalfValue(ctx sdk.Context, addr sdk.AccAddress, outflow sdkmath.Int) error {
	return a.k.ChargeSVMWindowOnBehalfValue(ctx, addr, outflow)
}

// ChargeSVMWindowBridgeTx and ChargeSVMWindowBridgeValue charge a window's
// EVM bridge budget (crossvm-bridge-svm, v3.2.10).
func (a *keeperAdapter) ChargeSVMWindowBridgeTx(ctx sdk.Context, addr sdk.AccAddress) error {
	return a.k.ChargeSVMWindowBridgeTx(ctx, addr)
}

func (a *keeperAdapter) ChargeSVMWindowBridgeValue(ctx sdk.Context, addr sdk.AccAddress, outflow sdkmath.Int) error {
	return a.k.ChargeSVMWindowBridgeValue(ctx, addr, outflow)
}

func (a *keeperAdapter) ChargeSVMWindowValue(ctx sdk.Context, addr sdk.AccAddress, outflow sdkmath.Int, solanaSig string) error {
	return a.k.ChargeSVMWindowValue(ctx, addr, outflow, solanaSig)
}

func RealNewPQCKeeper(cdc codec.Codec, storeKey storetypes.StoreKey, client PQCClient, logger log.Logger) PQCKeeper {
	ffiClient, ok := client.(ffi.PQCClient)
	if !ok {
		panic("PQCClient must implement ffi.PQCClient")
	}
	k := keeper.NewKeeper(cdc, storeKey, ffiClient, logger)
	return &keeperAdapter{k: k}
}

// RealNewAppModule creates the real PQC AppModule.
func RealNewAppModule(k PQCKeeper) AppModule {
	adapter, ok := k.(*keeperAdapter)
	if !ok {
		panic("PQCKeeper must be a keeperAdapter")
	}
	return NewAppModule(adapter.k)
}

// RealNewPQCVerifyDecorator creates the real PQC ante decorator.
func RealNewPQCVerifyDecorator(k PQCKeeper, client PQCClient) PQCVerifyDecorator {
	adapter, ok := k.(*keeperAdapter)
	if !ok {
		panic("PQCKeeper must be a keeperAdapter")
	}
	return NewPQCVerifyDecorator(adapter.k, client.(ffi.PQCClient))
}

// RealNewPQCHybridVerifyDecorator creates the real hybrid PQC ante decorator.
func RealNewPQCHybridVerifyDecorator(k PQCKeeper, client PQCClient) PQCHybridVerifyDecorator {
	adapter, ok := k.(*keeperAdapter)
	if !ok {
		panic("PQCKeeper must be a keeperAdapter")
	}
	return NewPQCHybridVerifyDecorator(adapter.k, client.(ffi.PQCClient))
}

// ExtractConcreteKeeper returns the underlying concrete keeper.Keeper from
// a PQCKeeper interface. Used by x/bridge to get the concrete type it needs.
func ExtractConcreteKeeper(k PQCKeeper) keeper.Keeper {
	adapter, ok := k.(*keeperAdapter)
	if !ok {
		panic("PQCKeeper must be a keeperAdapter")
	}
	return adapter.k
}

// SetAccountReader wires x/auth into the keeper for the account query's
// classical-key fallback. Reached by the application through an interface
// assertion, so the community build's keeper needs no counterpart.
func (a *keeperAdapter) SetAccountReader(r keeper.AccountPubKeyReader) { a.k.SetAccountReader(r) }

// GetKEMKey reads an account's published KEM key (the v3.2.5 registry). The
// rdk private-rollup check (v3.2.8) reads member keys through it; it is not
// part of the PQCKeeper interface, which the core build also implements.
func (a *keeperAdapter) GetKEMKey(ctx sdk.Context, addr sdk.AccAddress) (types.KEMKeyInfo, bool) {
	return a.k.GetKEMKey(ctx, addr)
}
