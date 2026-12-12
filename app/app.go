package app

import (
	"fmt"
	"io"
	"time"

	"github.com/spf13/cast"

	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"

	dbm "github.com/cosmos/cosmos-db"

	clienthelpers "cosmossdk.io/client/v2/helpers"
	"cosmossdk.io/depinject"
	"cosmossdk.io/log"
	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	circuitkeeper "cosmossdk.io/x/circuit/keeper"
	evidencekeeper "cosmossdk.io/x/evidence/keeper"
	feegrantkeeper "cosmossdk.io/x/feegrant/keeper"
	nftkeeper "cosmossdk.io/x/nft/keeper"
	upgradekeeper "cosmossdk.io/x/upgrade/keeper"

	"github.com/ethereum/go-ethereum/common"

	sdkmempool "github.com/cosmos/cosmos-sdk/types/mempool"

	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/runtime"
	"github.com/cosmos/cosmos-sdk/server"
	"github.com/cosmos/cosmos-sdk/server/api"
	"github.com/cosmos/cosmos-sdk/server/config"
	servertypes "github.com/cosmos/cosmos-sdk/server/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	"github.com/cosmos/cosmos-sdk/x/auth"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
	authkeeper "github.com/cosmos/cosmos-sdk/x/auth/keeper"
	authsims "github.com/cosmos/cosmos-sdk/x/auth/simulation"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	authzkeeper "github.com/cosmos/cosmos-sdk/x/authz/keeper"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	consensuskeeper "github.com/cosmos/cosmos-sdk/x/consensus/keeper"
	distrkeeper "github.com/cosmos/cosmos-sdk/x/distribution/keeper"
	epochskeeper "github.com/cosmos/cosmos-sdk/x/epochs/keeper"
	govkeeper "github.com/cosmos/cosmos-sdk/x/gov/keeper"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	groupkeeper "github.com/cosmos/cosmos-sdk/x/group/keeper"
	mintkeeper "github.com/cosmos/cosmos-sdk/x/mint/keeper"
	protocolpoolkeeper "github.com/cosmos/cosmos-sdk/x/protocolpool/keeper"
	slashingkeeper "github.com/cosmos/cosmos-sdk/x/slashing/keeper"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"

	// IBC
	ibctransfertypes "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	ibc "github.com/cosmos/ibc-go/v10/modules/core"
	porttypes "github.com/cosmos/ibc-go/v10/modules/core/05-port/types"
	ibcapi "github.com/cosmos/ibc-go/v10/modules/core/api"
	ibcexported "github.com/cosmos/ibc-go/v10/modules/core/exported"
	ibckeeper "github.com/cosmos/ibc-go/v10/modules/core/keeper"
	ibctm "github.com/cosmos/ibc-go/v10/modules/light-clients/07-tendermint"

	// IBC applications (v3.2.6, see ibc_apps.go)
	packetforward "github.com/cosmos/ibc-apps/middleware/packet-forward-middleware/v10/packetforward"
	packetforwardkeeper "github.com/cosmos/ibc-apps/middleware/packet-forward-middleware/v10/packetforward/keeper"
	ratelimit "github.com/cosmos/ibc-apps/modules/rate-limiting/v10"
	ratelimitkeeper "github.com/cosmos/ibc-apps/modules/rate-limiting/v10/keeper"
	ratelimitv2 "github.com/cosmos/ibc-apps/modules/rate-limiting/v10/v2"
	ibcwasm "github.com/cosmos/ibc-go/modules/light-clients/08-wasm/v10"
	ibcwasmkeeper "github.com/cosmos/ibc-go/modules/light-clients/08-wasm/v10/keeper"
	ibcwasmtypes "github.com/cosmos/ibc-go/modules/light-clients/08-wasm/v10/types"

	// QoreChain EVM
	evmante "github.com/cosmos/evm/ante/evm"
	evmcryptocodec "github.com/cosmos/evm/crypto/codec"
	evmmempool "github.com/cosmos/evm/mempool"
	srvflags "github.com/cosmos/evm/server/flags"
	evmerc20 "github.com/cosmos/evm/x/erc20"
	erc20keeper "github.com/cosmos/evm/x/erc20/keeper"
	erc20types "github.com/cosmos/evm/x/erc20/types"
	erc20v2 "github.com/cosmos/evm/x/erc20/v2"
	evmfeemarket "github.com/cosmos/evm/x/feemarket"
	feemarketkeeper "github.com/cosmos/evm/x/feemarket/keeper"
	feemarkettypes "github.com/cosmos/evm/x/feemarket/types"
	evmprecisebank "github.com/cosmos/evm/x/precisebank"
	precisebankkeeper "github.com/cosmos/evm/x/precisebank/keeper"
	precisebanktypes "github.com/cosmos/evm/x/precisebank/types"
	evmvm "github.com/cosmos/evm/x/vm"
	evmkeeper "github.com/cosmos/evm/x/vm/keeper"
	evmtypes "github.com/cosmos/evm/x/vm/types"

	// IBC transfer (standard ibc-go — EVM transfer wrapper removed in v0.6.0)
	ibctransfer "github.com/cosmos/ibc-go/v10/modules/apps/transfer"
	ibctransferkeeper "github.com/cosmos/ibc-go/v10/modules/apps/transfer/keeper"
	ibctransferv2 "github.com/cosmos/ibc-go/v10/modules/apps/transfer/v2"

	// CosmWasm
	wasm "github.com/CosmWasm/wasmd/x/wasm"
	wasmkeeper "github.com/CosmWasm/wasmd/x/wasm/keeper"
	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"

	// Params (for legacy IBC subspace compatibility)
	paramstypes "github.com/cosmos/cosmos-sdk/x/params/types"

	// geth tracers (required side-effect imports for EVM)
	_ "github.com/ethereum/go-ethereum/eth/tracers/js"
	_ "github.com/ethereum/go-ethereum/eth/tracers/native"

	// QoreChain custom modules
	abstractaccountmod "github.com/qorechain/qorechain-core/x/abstractaccount"
	abstractaccounttypes "github.com/qorechain/qorechain-core/x/abstractaccount/types"

	aimod "github.com/qorechain/qorechain-core/x/ai"
	aitypes "github.com/qorechain/qorechain-core/x/ai/types"

	babylonmod "github.com/qorechain/qorechain-core/x/babylon"
	babylontypes "github.com/qorechain/qorechain-core/x/babylon/types"

	bridgemod "github.com/qorechain/qorechain-core/x/bridge"
	bridgetypes "github.com/qorechain/qorechain-core/x/bridge/types"

	burnmod "github.com/qorechain/qorechain-core/x/burn"
	burntypes "github.com/qorechain/qorechain-core/x/burn/types"

	crossvmmod "github.com/qorechain/qorechain-core/x/crossvm"
	crossvmtypes "github.com/qorechain/qorechain-core/x/crossvm/types"

	fairblockmod "github.com/qorechain/qorechain-core/x/fairblock"
	fairblocktypes "github.com/qorechain/qorechain-core/x/fairblock/types"

	gasabstractionmod "github.com/qorechain/qorechain-core/x/gasabstraction"
	gasabstractiontypes "github.com/qorechain/qorechain-core/x/gasabstraction/types"

	ammmod "github.com/qorechain/qorechain-core/x/amm"
	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"

	licensemod "github.com/qorechain/qorechain-core/x/license"
	licensetypes "github.com/qorechain/qorechain-core/x/license/types"

	lightnodemod "github.com/qorechain/qorechain-core/x/lightnode"
	lightnodetypes "github.com/qorechain/qorechain-core/x/lightnode/types"

	rdkmod "github.com/qorechain/qorechain-core/x/rdk"
	rdktypes "github.com/qorechain/qorechain-core/x/rdk/types"

	inflationmod "github.com/qorechain/qorechain-core/x/inflation"
	inflationtypes "github.com/qorechain/qorechain-core/x/inflation/types"

	multilayermod "github.com/qorechain/qorechain-core/x/multilayer"
	multilayertypes "github.com/qorechain/qorechain-core/x/multilayer/types"

	pqcmod "github.com/qorechain/qorechain-core/x/pqc"
	pqctypes "github.com/qorechain/qorechain-core/x/pqc/types"
	"github.com/qorechain/qorechain-core/x/wasmfilter"

	rlconsensusmod "github.com/qorechain/qorechain-core/x/rlconsensus"
	rlconsensustypes "github.com/qorechain/qorechain-core/x/rlconsensus/types"

	stakingtiermod "github.com/qorechain/qorechain-core/x/stakingtier"

	svmmod "github.com/qorechain/qorechain-core/x/svm"
	svmtypes "github.com/qorechain/qorechain-core/x/svm/types"

	xqoremod "github.com/qorechain/qorechain-core/x/xqore"
	xqoretypes "github.com/qorechain/qorechain-core/x/xqore/types"

	reputationmodule "github.com/qorechain/qorechain-core/x/reputation"
	reputationkeeper "github.com/qorechain/qorechain-core/x/reputation/keeper"
	reputationtypes "github.com/qorechain/qorechain-core/x/reputation/types"

	qcamodule "github.com/qorechain/qorechain-core/x/qca"
	qcakeeper "github.com/qorechain/qorechain-core/x/qca/keeper"
	qcatypes "github.com/qorechain/qorechain-core/x/qca/types"
)

const AppName = "QoreChain"

// emptySubspace implements ibc-go ParamSubspace interface as a no-op.
// IBC v10 only uses this for legacy migration reads; fresh chains don't need it.
type emptySubspace struct{}

func (emptySubspace) GetParamSet(_ sdk.Context, _ paramstypes.ParamSet) {}

// DefaultNodeHome is the default home directory for the QoreChain daemon.
var DefaultNodeHome string

var (
	_ runtime.AppI            = (*QoreChainApp)(nil)
	_ servertypes.Application = (*QoreChainApp)(nil)
)

// QoreChainApp extends an ABCI application with all standard modules
// plus custom QoreChain modules (pqc, ai, reputation, qca, bridge).
type QoreChainApp struct {
	*runtime.App

	// inInitChain is true only while InitChain runs (set by
	// initChainerFlaggingGenesis). Validator admission exempts gentxs by it.
	inInitChain bool

	// simulateTimeout is the wall-clock limit of one tx simulation
	// (simulate_limits.go, [qorechain] simulate-timeout).
	simulateTimeout time.Duration

	legacyAmino       *codec.LegacyAmino
	appCodec          codec.Codec
	txConfig          client.TxConfig
	interfaceRegistry codectypes.InterfaceRegistry

	// EVM JSON-RPC integration
	pendingTxListener func(common.Hash)
	clientCtx         client.Context

	// Standard keepers
	AccountKeeper         authkeeper.AccountKeeper
	BankKeeper            bankkeeper.BaseKeeper
	StakingKeeper         *stakingkeeper.Keeper
	SlashingKeeper        slashingkeeper.Keeper
	MintKeeper            mintkeeper.Keeper
	DistrKeeper           distrkeeper.Keeper
	GovKeeper             *govkeeper.Keeper
	UpgradeKeeper         *upgradekeeper.Keeper
	EvidenceKeeper        evidencekeeper.Keeper
	ConsensusParamsKeeper consensuskeeper.Keeper
	CircuitKeeper         circuitkeeper.Keeper
	FeeGrantKeeper        feegrantkeeper.Keeper
	GroupKeeper           groupkeeper.Keeper
	AuthzKeeper           authzkeeper.Keeper
	NFTKeeper             nftkeeper.Keeper
	EpochsKeeper          epochskeeper.Keeper
	ProtocolPoolKeeper    protocolpoolkeeper.Keeper

	// IBC keepers
	IBCKeeper      *ibckeeper.Keeper
	TransferKeeper ibctransferkeeper.Keeper
	// v3.2.6 IBC applications. Their state lives in the transfer store (see
	// ibc_apps.go); each is switched on by its own protocol feature.
	RateLimitKeeper     *ratelimitkeeper.Keeper
	PacketForwardKeeper *packetforwardkeeper.Keeper
	WasmClientKeeper    ibcwasmkeeper.Keeper
	rateLimitStore      hostedStoreService
	codeFilter          *wasmfilter.Filter     // see wasm_code_filter.go
	gasRegister         *calibratedGasRegister // see wasm_gas_register.go
	blockBudget         *blockWasmBudget       // see wasm_block_budget.go
	wasmStoreKey        *storetypes.KVStoreKey // x/wasm store, for the pinned-code index

	// EVM keepers (QoreChain EVM)
	FeeMarketKeeper   feemarketkeeper.Keeper
	EVMKeeper         *evmkeeper.Keeper
	Erc20Keeper       erc20keeper.Keeper
	PreciseBankKeeper precisebankkeeper.Keeper

	// EVMMempool is the experimental unified EVM+Cosmos mempool. It is wired
	// only when the EVM chain config is installed (always, in practice) and
	// powers the EVM JSON-RPC server's transaction pool.
	EVMMempool *evmmempool.ExperimentalEVMMempool
	// evmBroadcaster gossips the transactions EVMMempool promotes.
	evmBroadcaster *evmTxBroadcaster

	// CosmWasm keeper
	WasmKeeper wasmkeeper.Keeper

	// Custom QoreChain keepers (interface types for open-core architecture)
	PQCKeeper             pqcmod.PQCKeeper
	AIKeeper              aimod.AIKeeper
	ReputationKeeper      reputationkeeper.Keeper
	QCAKeeper             qcakeeper.Keeper
	BridgeKeeper          bridgemod.BridgeKeeper
	CrossVMKeeper         crossvmmod.CrossVMKeeper
	MultilayerKeeper      multilayermod.MultilayerKeeper
	SVMKeeper             svmmod.SVMKeeper
	RLConsensusKeeper     rlconsensusmod.RLConsensusKeeper
	BurnKeeper            burnmod.BurnKeeper
	XQOREKeeper           xqoremod.XQOREKeeper
	InflationKeeper       inflationmod.InflationKeeper
	BabylonKeeper         babylonmod.BabylonKeeper
	AbstractAccountKeeper abstractaccountmod.AbstractAccountKeeper
	FairBlockKeeper       fairblockmod.FairBlockKeeper
	GasAbstractionKeeper  gasabstractionmod.GasAbstractionKeeper
	RDKKeeper             rdkmod.RDKKeeper             // v1.3.0 — Rollup Development Kit
	LightNodeKeeper       lightnodemod.LightNodeKeeper // v1.15.0 — Light node registration + rewards
	LicenseKeeper         licensemod.LicenseKeeper     // v1.4.0 — License-gated sidecar features
	AMMKeeper             ammmod.AMMKeeper             // v3.0.0 — Native automated market maker
	// StakingTierKeeper: v3.2.4 delegation locks with a bonus yield.
	StakingTierKeeper stakingtiermod.StakingTierKeeper

	// PQC client (interface type)
	pqcClient pqcmod.PQCClient

	// evmChainID is the EIP-155 chain ID the EVM keeper runs with, resolved
	// for evmCosmosChainID (see mustResolveEVMChainID).
	evmChainID       uint64
	evmCosmosChainID string

	// simulation manager
	sm *module.SimulationManager
}

func init() {
	var err error
	DefaultNodeHome, err = clienthelpers.GetNodeHomeDirectory(".qorechaind")
	if err != nil {
		panic(err)
	}
}

// NewQoreChainApp returns a reference to an initialized QoreChainApp.
func NewQoreChainApp(
	logger log.Logger,
	db dbm.DB,
	traceStore io.Writer,
	loadLatest bool,
	appOpts servertypes.AppOptions,
	baseAppOptions ...func(*baseapp.BaseApp),
) *QoreChainApp {
	var (
		app        = &QoreChainApp{}
		appBuilder *runtime.AppBuilder

		appConfig = depinject.Configs(
			AppConfig,
			depinject.Supply(
				appOpts,
				logger,
				// For ProvideReputationHooks: the field the reputation keeper
				// is assigned to after Build.
				&app.ReputationKeeper,
			),
			// Install the governance proposal-reward hook via depinject (one per
			// module). The gov module's InvokeSetHooks runs during Build and sets
			// the keeper's hooks, so a manual GovKeeper.SetHooks after Build would
			// panic ("cannot set governance hooks twice").
			depinject.ProvideInModule("gov_reward", ProvideGovHooks),
			// Reputation scoring's gov and staking hooks; see
			// ProvideReputationHooks.
			depinject.ProvideInModule("reputation_hooks", ProvideReputationHooks),
		)
	)

	if err := depinject.Inject(appConfig,
		&appBuilder,
		&app.appCodec,
		&app.legacyAmino,
		&app.txConfig,
		&app.interfaceRegistry,
		&app.AccountKeeper,
		&app.BankKeeper,
		&app.StakingKeeper,
		&app.SlashingKeeper,
		&app.MintKeeper,
		&app.DistrKeeper,
		&app.GovKeeper,
		&app.UpgradeKeeper,
		&app.AuthzKeeper,
		&app.EvidenceKeeper,
		&app.FeeGrantKeeper,
		&app.GroupKeeper,
		&app.NFTKeeper,
		&app.ConsensusParamsKeeper,
		&app.CircuitKeeper,
		&app.EpochsKeeper,
		&app.ProtocolPoolKeeper,
	); err != nil {
		panic(err)
	}

	// Register the cosmos/evm eth_secp256k1 key types on the app's
	// InterfaceRegistry. depinject only registers interfaces for wired modules,
	// and the EVM key types are crypto primitives (not a module), so without this
	// the node's tx decoder cannot resolve a Cosmos-lane tx whose signer pubkey is
	// `/cosmos.evm.crypto.v1.ethsecp256k1.PubKey` ("unable to resolve type URL …
	// tx parse error"). This is what lets a single eth-native account (address =
	// keccak(pubkey)[12:]) sign on BOTH the Cosmos and EVM lanes — the basis for
	// QoreChain's unified qor1/0x/svm identity. Safe/consensus-neutral: it only
	// teaches the codec a type; no state-machine or genesis change.
	evmcryptocodec.RegisterInterfaces(app.interfaceRegistry)
	// The same key types on the legacy amino codecs, which gas simulation and
	// key export use. Node-local; see RegisterEthKeysOnLegacyAmino.
	RegisterEthKeysOnLegacyAmino(app.legacyAmino)

	app.App = appBuilder.Build(db, traceStore, baseAppOptions...)

	// Keep panic stack traces in the node log instead of the tx response.
	app.AddRunTxRecoveryHandler(newQuietPanicRecoveryHandler(logger))
	// svm-execution-thread-node-fault: a node-local SVM fault during block
	// execution leaves the transaction instead of becoming its result, so the
	// node halts before committing a block other nodes computed differently.
	// Added last, so it runs before the handler above; every other panic is
	// passed on unchanged.
	app.AddRunTxRecoveryHandler(svmtypes.NodeFaultRecoveryHandler)

	// Governance hooks (ProposalRewardHook) are installed via depinject —
	// see ProvideGovHooks. They must NOT be set manually here: the gov module's
	// InvokeSetHooks already ran during Build, so a second SetHooks would panic.

	// Governance authority address (used as keeper authority for IBC/EVM/Wasm modules)
	authAddr := authtypes.NewModuleAddress(govtypes.ModuleName).String()

	// ==========================================================================
	// IBC Core + Transfer
	// ==========================================================================
	ibcStoreKey := storetypes.NewKVStoreKey(ibcexported.StoreKey)
	transferStoreKey := storetypes.NewKVStoreKey(ibctransfertypes.StoreKey)
	app.MountStores(ibcStoreKey, transferStoreKey)

	app.IBCKeeper = ibckeeper.NewKeeper(
		app.appCodec,
		runtime.NewKVStoreService(ibcStoreKey),
		emptySubspace{}, // legacy param subspace (only used for migration, not needed for fresh chains)
		app.UpgradeKeeper,
		authAddr,
	)

	// ==========================================================================
	// QoreChain EVM: FeeMarket → PreciseBank → EVM → ERC20 (init order matters)
	// ==========================================================================
	feeMarketStoreKey := storetypes.NewKVStoreKey(feemarkettypes.StoreKey)
	feeMarketTransientKey := storetypes.NewTransientStoreKey(feemarkettypes.TransientKey)
	preciseBankStoreKey := storetypes.NewKVStoreKey(precisebanktypes.StoreKey)
	evmStoreKey := storetypes.NewKVStoreKey(evmtypes.StoreKey)
	evmTransientKey := storetypes.NewTransientStoreKey(evmtypes.TransientKey)
	erc20StoreKey := storetypes.NewKVStoreKey(erc20types.StoreKey)
	app.MountStores(
		feeMarketStoreKey, feeMarketTransientKey,
		preciseBankStoreKey,
		evmStoreKey, evmTransientKey,
		erc20StoreKey,
	)

	// Step 1: FeeMarketKeeper (no EVM deps)
	app.FeeMarketKeeper = feemarketkeeper.NewKeeper(
		app.appCodec,
		authtypes.NewModuleAddress(govtypes.ModuleName),
		feeMarketStoreKey,
		feeMarketTransientKey,
	)

	// Step 2: PreciseBankKeeper (wraps BankKeeper for 18-decimal EVM operations)
	app.PreciseBankKeeper = precisebankkeeper.NewKeeper(
		app.appCodec,
		preciseBankStoreKey,
		app.BankKeeper,
		app.AccountKeeper,
	)

	// Step 3: EVMKeeper (depends on FeeMarket, PreciseBank; forward-ref to Erc20Keeper)
	app.evmChainID, app.evmCosmosChainID = mustResolveEVMChainID(appOpts)
	allKeys := app.kvStoreKeys()
	app.EVMKeeper = evmkeeper.NewKeeper(
		app.appCodec,
		evmStoreKey,
		evmTransientKey,
		allKeys,
		authtypes.NewModuleAddress(govtypes.ModuleName),
		app.AccountKeeper,
		app.PreciseBankKeeper,
		app.StakingKeeper,
		app.FeeMarketKeeper,
		&app.ConsensusParamsKeeper,
		&app.Erc20Keeper, // forward reference — assigned below
		app.evmChainID,   // per-network EVM chain ID (diana=9800, vladi=9801)
		"",               // tracer (empty = default)
	)

	// Step 4: Erc20Keeper (depends on EVMKeeper; forward-ref to TransferKeeper)
	app.Erc20Keeper = erc20keeper.NewKeeper(
		erc20StoreKey,
		app.appCodec,
		authtypes.NewModuleAddress(govtypes.ModuleName),
		app.AccountKeeper,
		app.PreciseBankKeeper,
		app.EVMKeeper,
		app.StakingKeeper,
		&app.TransferKeeper, // forward reference — assigned below
	)

	// v3.2.6: the rate limiter and Packet Forward Middleware sit below the
	// transfer keeper on the send side. Outgoing ICS-20 packets go
	//   transfer -> PFM -> rate limiter -> channel
	// each hop behind its own switch, so a forwarded hop is charged to the
	// outgoing channel's quota like any other send. The keepers keep their
	// records in the transfer store (see ibc_apps.go).
	rateLimitOn := app.featureSwitch(pqctypes.FeatureIBCRateLimit)
	packetForwardOn := app.featureSwitch(pqctypes.FeatureIBCPacketForward)
	app.rateLimitStore = hostedStoreService{key: transferStoreKey, prefix: rateLimitHostPrefix}
	app.RateLimitKeeper = ratelimitkeeper.NewKeeper(
		app.appCodec,
		app.rateLimitStore,
		paramstypes.Subspace{}, // never written: see rateLimitAppModule.InitGenesis
		authAddr,               // limits are managed by governance only
		app.BankKeeper,
		app.IBCKeeper.ChannelKeeper,
		app.IBCKeeper.ClientKeeper,
		app.IBCKeeper.ChannelKeeper, // ics4Wrapper
	)
	rateLimitICS4 := gatedICS4Wrapper{on: rateLimitOn, with: app.RateLimitKeeper, without: app.IBCKeeper.ChannelKeeper}
	app.PacketForwardKeeper = packetforwardkeeper.NewKeeper(
		app.appCodec,
		hostedStoreService{key: transferStoreKey, prefix: packetForwardHostPrefix},
		nil, // transfer keeper, set below once it exists
		app.IBCKeeper.ChannelKeeper,
		app.BankKeeper,
		rateLimitICS4,
		authAddr,
	)

	// Step 5: Standard IBC TransferKeeper (EVM transfer wrapper removed in v0.6.0)
	app.TransferKeeper = ibctransferkeeper.NewKeeper(
		app.appCodec,
		runtime.NewKVStoreService(transferStoreKey),
		paramstypes.Subspace{},      // legacy param subspace (not needed for fresh chains)
		app.IBCKeeper.ChannelKeeper, // ics4Wrapper, replaced just below
		app.IBCKeeper.ChannelKeeper, // channelKeeper
		app.MsgServiceRouter(),
		app.AccountKeeper,
		app.BankKeeper,
		authAddr,
	)
	// Before any copy of the keeper is taken (the transfer modules, PFM).
	app.TransferKeeper.WithICS4Wrapper(gatedICS4Wrapper{on: packetForwardOn, with: app.PacketForwardKeeper, without: rateLimitICS4})
	app.PacketForwardKeeper.SetTransferKeeper(app.TransferKeeper)

	// ==========================================================================
	// CosmWasm (x/wasm)
	// ==========================================================================
	wasmStoreKey := storetypes.NewKVStoreKey(wasmtypes.StoreKey)
	app.MountStores(wasmStoreKey)
	app.wasmStoreKey = wasmStoreKey

	// The node's [wasm] app.toml settings and --home (wasm_node_config.go).
	// Node-local: the VM directory, cache size, smart query and simulation
	// gas limits change no consensus result.
	wasmDir := wasmDataDir(appOpts)
	wasmNodeConfig := readWasmNodeConfig(appOpts)
	// Node-local: queries of codes this node loaded lately (within its
	// memory cache) load nothing.
	app.wasmBlockBudget().setRecentLoadCapacity(uint64(wasmNodeConfig.MemoryCacheSize) << 20)

	app.WasmKeeper = wasmkeeper.NewKeeper(
		app.appCodec,
		runtime.NewKVStoreService(wasmStoreKey),
		app.AccountKeeper,
		app.BankKeeper,
		app.StakingKeeper,
		distrkeeper.NewQuerier(app.DistrKeeper),
		app.IBCKeeper.ChannelKeeper, // ics4Wrapper
		app.IBCKeeper.ChannelKeeper, // channelKeeper
		app.TransferKeeper,          // ICS20TransferPortSource
		app.MsgServiceRouter(),
		app.GRPCQueryRouter(),
		wasmDir,
		wasmNodeConfig,
		wasmtypes.VMConfig{},
		wasmkeeper.BuiltInCapabilities(),
		authAddr,
		// The code filter sits between the keeper and the VM (see
		// wasm_code_filter.go); it refuses nothing below its protocol feature.
		wasmkeeper.WithWasmEngineDecorator(app.wasmCodeFilter().DecorateEngine),
		// The SDK-to-VM gas conversion follows wasm-gas-calibrated, set per
		// block (wasm_gas_register.go).
		wasmkeeper.WithGasRegister(app.wasmGasRegister()),
	)

	// ==========================================================================
	// QoreChain custom modules
	// ==========================================================================

	// --- Initialize PQC module (via factory) ---
	pqcStoreKey := storetypes.NewKVStoreKey(pqctypes.StoreKey)
	app.MountStores(pqcStoreKey)

	app.pqcClient = NewPQCClient()
	app.PQCKeeper = NewPQCKeeper(
		app.appCodec,
		pqcStoreKey,
		app.pqcClient,
		logger,
	)

	// --- Initialize AI module (via factory) ---
	aiStoreKey := storetypes.NewKVStoreKey(aitypes.StoreKey)
	app.MountStores(aiStoreKey)

	app.AIKeeper = NewAIKeeper(
		app.appCodec,
		aiStoreKey,
		logger,
	)

	// --- Initialize Reputation module (manual, not depinject) ---
	reputationStoreKey := storetypes.NewKVStoreKey(reputationtypes.StoreKey)
	app.MountStores(reputationStoreKey)

	app.ReputationKeeper = reputationkeeper.NewKeeper(
		app.appCodec,
		reputationStoreKey,
		app.StakingKeeper,
		logger,
	)
	// Before the keeper is copied into QCA and the module below: the copies
	// carry the gate with them.
	app.ReputationKeeper.SetFeatureGate(func(ctx sdk.Context) bool {
		return app.PQCKeeper.ProtocolFeatureEnabled(ctx, pqctypes.FeatureReputationScoring)
	})
	// From reputation-gov-participation-complete (v3.2.9) the
	// participation and slashes of a validator with no record yet are kept.
	app.ReputationKeeper.SetGovParticipationCompleteGate(func(ctx sdk.Context) bool {
		return app.PQCKeeper.ProtocolFeatureEnabled(ctx, pqctypes.FeatureReputationGovParticipationComplete)
	})
	// Scoring v2 reads the windowed signing performance x/slashing keeps.
	app.ReputationKeeper.SetSlashingReader(app.SlashingKeeper)
	// Governance participation is settled when a proposal's voting really
	// ends, not when a failed expedited proposal is converted to a regular
	// one (x/gov runs the same hook for both).
	app.ReputationKeeper.SetProposalVotingReader(func(ctx sdk.Context, proposalID uint64) bool {
		p, err := app.GovKeeper.Proposals.Get(ctx, proposalID)
		return err == nil && p.Status == govv1.StatusVotingPeriod
	})
	// From reputation-gov-participation-quorum only proposals
	// that reached quorum count in the participation windows.
	app.ReputationKeeper.SetGovParticipationQuorumGate(func(ctx sdk.Context) bool {
		return app.PQCKeeper.ProtocolFeatureEnabled(ctx, pqctypes.FeatureReputationGovParticipationQuorum)
	}, app.proposalReachedQuorum)

	// --- Initialize QCA module (manual, not depinject) ---
	qcaStoreKey := storetypes.NewKVStoreKey(qcatypes.StoreKey)
	app.MountStores(qcaStoreKey)

	qcaSelector := qcakeeper.NewHeuristicSelector()
	app.QCAKeeper = qcakeeper.NewKeeper(
		app.appCodec,
		qcaStoreKey,
		app.ReputationKeeper,
		qcaSelector,
		logger,
	)

	// --- Initialize Burn module (via factory — must precede bridge for fee integration) ---
	burnStoreKey := storetypes.NewKVStoreKey(burntypes.StoreKey)
	app.MountStores(burnStoreKey)

	app.BurnKeeper = NewBurnKeeper(
		app.appCodec,
		burnStoreKey,
		app.BankKeeper,
		distributionLiability{k: app.DistrKeeper},
		authAddr,
		logger,
	)

	// --- Initialize Bridge module (via factory) ---
	bridgeStoreKey := storetypes.NewKVStoreKey(bridgetypes.StoreKey)
	app.MountStores(bridgeStoreKey)

	app.BridgeKeeper = NewBridgeKeeper(
		app.appCodec,
		bridgeStoreKey,
		app.PQCKeeper,
		app.BurnKeeper,
		logger,
		authAddr,
	)

	// --- Initialize CrossVM module (via factory) ---
	crossvmStoreKey := storetypes.NewKVStoreKey(crossvmtypes.StoreKey)
	app.MountStores(crossvmStoreKey)

	app.CrossVMKeeper = NewCrossVMKeeper(
		app.appCodec,
		crossvmStoreKey,
		app.EVMKeeper,
		&app.WasmKeeper,
		logger,
	)

	// --- Initialize Multilayer module (via factory) ---
	multilayerStoreKey := storetypes.NewKVStoreKey(multilayertypes.StoreKey)
	app.MountStores(multilayerStoreKey)

	app.MultilayerKeeper = NewMultilayerKeeper(
		app.appCodec,
		multilayerStoreKey,
		logger,
	)
	// Authenticate state anchors against the layer creator's registered
	// Dilithium key (PQCKeeper is created earlier above).
	app.MultilayerKeeper.SetAnchorVerifier(pqcAnchorVerifier{pqc: app.PQCKeeper})
	// Registration locks the creator's stake in the module account and
	// decommissioning returns it.
	app.MultilayerKeeper.SetBankKeeper(app.BankKeeper)

	// --- Initialize SVM module (via factory) ---
	svmStoreKey := storetypes.NewKVStoreKey(svmtypes.StoreKey)
	app.MountStores(svmStoreKey)

	app.SVMKeeper = NewSVMKeeper(
		app.appCodec,
		svmStoreKey,
		app.PQCKeeper,
		app.AIKeeper,
		app.CrossVMKeeper,
		logger,
	)
	// NOTE: The BPF executor is wired inside NewSVMKeeper (via the full build keeper
	// in full builds, which calls ffi.NewFFIExecutor + keeper.SetExecutor).
	// In stub/community builds the executor remains nil and SVM ops return ErrSVMDisabled.

	// Back wallet-account SVM balances with native QOR so an account holds ONE
	// balance across Cosmos/EVM/SVM (unified identity + balance). No-op in stub.
	app.SVMKeeper.SetBankKeeper(app.BankKeeper)
	// svm-solana-carrier-base-fee (v3.2.9): the Solana base fee pays the
	// carrier at the fee rate the fee checker asks of it, the larger of the
	// fee market's min gas price and base fee (params read without charging
	// the transaction's gas, so the fee is the same wherever it is asked).
	app.SVMKeeper.SetCarrierGasPrice(func(ctx sdk.Context) math.LegacyDec {
		p := app.FeeMarketKeeper.GetParams(ctx.WithGasMeter(storetypes.NewInfiniteGasMeter()))
		price := p.MinGasPrice
		if price.IsNil() {
			price = math.LegacyZeroDec()
		}
		if !p.BaseFee.IsNil() && p.BaseFee.GT(price) {
			price = p.BaseFee
		}
		return price
	})

	// SVM custody cap (svm-lane-governed, v3.2.8). Every transfer into the svm
	// module account, whatever its route (an SVM debit, a plain bank send, an
	// EVM transfer through precisebank), passes bank's send restriction, so the
	// cap is enforced at that one point. The restriction is a no-op for any
	// other recipient and, until the feature is on, for the svm account too: it
	// reads nothing metered and refuses nothing, so history replays unchanged.
	// Resolved once here: the public build's stub keeper adds nothing; the
	// full build panics if its keeper cannot give the restriction (no silent
	// fail-open), and if it lacks any SVM method a release handler needs
	// (svm_keeper_capabilities.go).
	requireSVMKeeperCapabilities(app.SVMKeeper, FullBuild)
	if r := svmCustodyRestrictionFor(app.SVMKeeper, FullBuild); r != nil {
		app.BankKeeper.AppendSendRestriction(r)
	}

	// Wire SVM into CrossVM routing so cross-VM messages can target SVM programs.
	//
	// The sender is passed through rather than dropped. It used to be discarded, and
	// the call was made with no accounts and no signers, which left a program nothing
	// to act on and nobody to act for. x/crossvm derives the caller from the calling
	// lane's execution context, so what arrives here is the chain's conclusion about
	// who is calling; the keeper decodes the account list from the payload and permits
	// a signer flag only on the caller's own address.
	crossvmmod.SetSVMCallHandler(func(ctx sdk.Context, targetContract string, payload []byte, sender string) ([]byte, error) {
		programAddr, err := decodeCrossVMProgramAddress(targetContract,
			app.PQCKeeper.ProtocolFeatureEnabled(ctx, pqctypes.FeatureSVMBase58Canonical))
		if err != nil {
			return nil, err
		}
		caller, err := sdk.AccAddressFromBech32(sender)
		if err != nil {
			return nil, fmt.Errorf("invalid cross-VM caller address: %w", err)
		}
		return app.SVMKeeper.ExecuteCrossVMCall(ctx, programAddr, payload, caller)
	})

	// --- Initialize RL Consensus module (via factory) ---
	rlconsensusStoreKey := storetypes.NewKVStoreKey(rlconsensustypes.StoreKey)
	app.MountStores(rlconsensusStoreKey)

	app.RLConsensusKeeper = NewRLConsensusKeeper(
		app.appCodec,
		rlconsensusStoreKey,
		logger,
	)

	// --- Initialize xQORE module (via factory) ---
	xqoreStoreKey := storetypes.NewKVStoreKey(xqoretypes.StoreKey)
	app.MountStores(xqoreStoreKey)

	app.XQOREKeeper = NewXQOREKeeper(
		app.appCodec,
		xqoreStoreKey,
		app.BankKeeper,
		logger,
	)

	// Wire the xQORE module as the QCA QDRW voting-power xQORE source so
	// quadratic-reputation voting power reflects real xQORE balances (the
	// XQOREKeeper satisfies rlconsensus.TokenomicsKeeper via GetXQOREBalance).
	app.QCAKeeper.SetTokenomicsKeeper(app.XQOREKeeper)

	// --- Initialize Inflation module (via factory) ---
	inflationStoreKey := storetypes.NewKVStoreKey(inflationtypes.StoreKey)
	app.MountStores(inflationStoreKey)

	app.InflationKeeper = NewInflationKeeper(
		app.appCodec,
		inflationStoreKey,
		app.BankKeeper,
		logger,
	)

	// --- Initialize Babylon module (via factory, v1.2.0 — BTC restaking) ---
	babylonStoreKey := storetypes.NewKVStoreKey(babylontypes.StoreKey)
	app.MountStores(babylonStoreKey)

	app.BabylonKeeper = NewBabylonKeeper(
		app.appCodec,
		babylonStoreKey,
		logger,
	)

	// --- Initialize AbstractAccount module (via factory, v1.2.0 — account abstraction) ---
	abstractaccountStoreKey := storetypes.NewKVStoreKey(abstractaccounttypes.StoreKey)
	app.MountStores(abstractaccountStoreKey)

	app.AbstractAccountKeeper = NewAbstractAccountKeeper(
		app.appCodec,
		abstractaccountStoreKey,
		logger,
	)

	// Let the SVM surface resolve foreign-scheme wallet keys (e.g. Phantom
	// ed25519) to the canonical account they authenticate, so any wallet drives
	// the user's single unified account. No-op in stub builds.
	app.SVMKeeper.SetAuthenticatorResolver(app.AbstractAccountKeeper)

	// Wire the EVM keeper so MsgExecuteEVM can execute an authenticator-authorized
	// EVM call from the canonical account (v3.1.85). No-op in stub builds.
	app.AbstractAccountKeeper.SetEVMKeeper(app.EVMKeeper)

	// Wire the x/bank keeper so MsgExecuteCosmos can move native QOR from the
	// canonical account on the Native lane (v3.1.85). No-op in stub builds.
	app.AbstractAccountKeeper.SetBankKeeper(app.BankKeeper)

	// Register the v3.1.85 coordinated governance upgrade handler (mainnet).
	app.registerUpgradeHandlers()

	// Fixes carried in patched dependencies read their on/off state through
	// the protocol-feature record; no-op in the community build.
	app.wireModuleSwitches()
	app.wireDependencyGates()
	app.wireModuleGates()

	// --- Initialize FairBlock module (via factory, v1.2.0 — threshold IBE) ---
	fairblockStoreKey := storetypes.NewKVStoreKey(fairblocktypes.StoreKey)
	app.MountStores(fairblockStoreKey)

	app.FairBlockKeeper = NewFairBlockKeeper(
		app.appCodec,
		fairblockStoreKey,
		logger,
	)

	// --- Initialize GasAbstraction module (via factory, v1.2.0 — IBC token fees) ---
	gasabstractionStoreKey := storetypes.NewKVStoreKey(gasabstractiontypes.StoreKey)
	app.MountStores(gasabstractionStoreKey)

	app.GasAbstractionKeeper = NewGasAbstractionKeeper(
		app.appCodec,
		gasabstractionStoreKey,
		logger,
	)

	// --- Initialize RDK module (via factory, v1.3.0 — Rollup Development Kit) ---
	rdkStoreKey := storetypes.NewKVStoreKey(rdktypes.StoreKey)
	app.MountStores(rdkStoreKey)

	app.RDKKeeper = NewRDKKeeper(
		app.appCodec,
		rdkStoreKey,
		app.BurnKeeper,
		app.MultilayerKeeper,
		app.RLConsensusKeeper,
		app.BankKeeper,
		logger,
	)

	// --- Initialize License module (via factory, v1.4.0 — validator bridge & multi-chain) ---
	// Constructed BEFORE LightNode so the lightnode keeper can gate registration
	// behind an authority-granted operator license.
	licenseStoreKey := storetypes.NewKVStoreKey(licensetypes.StoreKey)
	app.MountStores(licenseStoreKey)

	app.LicenseKeeper = NewLicenseKeeper(
		app.appCodec,
		licenseStoreKey,
		authAddr,
		logger,
	)

	// Gate bridge-validator registration on per-chain validator licenses.
	app.BridgeKeeper.SetLicenseChecker(app.LicenseKeeper)
	// Wire the bank keeper so the bridge actually mints/burns bridged tokens.
	app.BridgeKeeper.SetBankKeeper(app.BankKeeper)
	// QCB fee sweep to the community pool (v3.2.9), resolved
	// here once: the full build panics if its keeper cannot take it.
	wireQCBCommunityPool(app.BridgeKeeper, app.DistrKeeper, FullBuild)
	// QCB fee collector rule: no module account may be it.
	wireQCBModuleAccounts(app.BridgeKeeper, moduleAccountNames(moduleAccPerms), FullBuild)

	// --- Initialize LightNode module (via factory, v1.15.0 — light node registration + rewards) ---
	lightnodeStoreKey := storetypes.NewKVStoreKey(lightnodetypes.StoreKey)
	app.MountStores(lightnodeStoreKey)

	app.LightNodeKeeper = NewLightNodeKeeper(
		app.appCodec,
		lightnodeStoreKey,
		app.BankKeeper,
		app.StakingKeeper,
		app.LicenseKeeper,
		logger,
	)

	// --- Initialize AMM module (via factory, v3.0.0 — native automated market maker) ---
	ammStoreKey := storetypes.NewKVStoreKey(ammtypes.StoreKey)
	app.MountStores(ammStoreKey)

	app.AMMKeeper = NewAMMKeeper(
		app.appCodec,
		ammStoreKey,
		app.BankKeeper,
		logger,
	)

	// --- Initialize StakingTier module (via factory, v3.2.4: delegation locks
	// with a bonus yield). No store of its own: it keeps its records in the
	// x/inflation store under the "stakingtier/" prefix, because a store
	// mounted by this binary would change the app hash of every block it
	// replays below the v3.2.4 plan height (see stakingtiertypes.HostStoreKey).
	app.StakingTierKeeper = NewStakingTierKeeper(
		inflationStoreKey,
		app.BankKeeper,
		app.StakingKeeper,
		app.LightNodeKeeper,
		app.LicenseKeeper,
		app.BurnKeeper,
		logger,
	)

	// Fee conversion's float refill and float query read the bank and swap
	// through x/amm (v3.2.2). Shared by every copy of the keeper.
	app.GasAbstractionKeeper.SetConversionDeps(gasabstractiontypes.ConversionDeps{
		Bank: app.BankKeeper,
		AMM:  app.AMMKeeper,
	})

	// ==========================================================================
	// IBC Router Setup (transfer stack with ERC-20 middleware)
	// ==========================================================================

	// IBC v1 transfer stack, from the channel down:
	//   channel -> rate limiter -> PFM -> erc20 middleware -> transfer
	// The rate limiter is outermost so every packet, forwarded or not, is
	// charged against its channel's quota before anything else runs, and an
	// acknowledgement or timeout is settled against the quota first. PFM wraps
	// the erc20 middleware, never the reverse: a forwarded packet answers with
	// no acknowledgement until its next hop does, which the erc20 middleware
	// cannot take, and every packet PFM hands down (its own intermediate
	// receive included) still goes through the erc20 conversion. Refunds of
	// packets sent from here reach the erc20 middleware too, which converts a
	// refunded native ERC-20 back; a forwarded hop that fails is settled by PFM
	// against escrow and answered to the previous chain, which refunds there.
	// Below each layer's switch the packet skips that layer, which leaves the
	// v3.2.5 stack (erc20 -> transfer) exactly.
	var transferStack porttypes.IBCModule
	transferStack = ibctransfer.NewIBCModule(app.TransferKeeper)
	transferStack = evmerc20.NewIBCMiddleware(app.Erc20Keeper, transferStack)
	transferStack = gatedIBCModule{
		on:      packetForwardOn,
		with:    packetforward.NewIBCMiddleware(transferStack, app.PacketForwardKeeper, 0, packetForwardTimeout),
		without: transferStack,
	}
	transferStack = gatedIBCModule{
		on:      rateLimitOn,
		with:    ratelimit.NewIBCMiddleware(*app.RateLimitKeeper, transferStack),
		without: transferStack,
	}

	// IBC v2 transfer stack: channel -> rate limiter -> erc20 middleware ->
	// transfer. PFM has no IBC v2 middleware in this release line, so a v2
	// packet is never forwarded; limits on v2 paths are keyed by client ID.
	var transferStackV2 ibcapi.IBCModule
	transferStackV2 = ibctransferv2.NewIBCModule(app.TransferKeeper)
	transferStackV2 = erc20v2.NewIBCMiddleware(transferStackV2, app.Erc20Keeper)
	transferStackV2 = gatedIBCModuleV2{
		on: rateLimitOn,
		with: ratelimitv2.NewIBCMiddlewareWithAsyncAcknowledgements(*app.RateLimitKeeper, transferStackV2,
			app.IBCKeeper.ChannelKeeperV2, app.IBCKeeper.ChannelKeeperV2),
		without: transferStackV2,
	}

	// Create IBC routers, add transfer route, set and seal
	ibcRouter := porttypes.NewRouter()
	ibcRouter.AddRoute(ibctransfertypes.ModuleName, transferStack)
	ibcRouterV2 := ibcapi.NewRouter()
	ibcRouterV2.AddRoute(ibctransfertypes.ModuleName, transferStackV2)

	app.IBCKeeper.SetRouter(ibcRouter)
	app.IBCKeeper.SetRouterV2(ibcRouterV2)

	// Register IBC light client module
	storeProvider := app.IBCKeeper.ClientKeeper.GetStoreProvider()
	tmLightClientModule := ibctm.NewLightClientModule(app.appCodec, storeProvider)
	app.IBCKeeper.ClientKeeper.AddRoute(ibctm.ModuleName, &tmLightClientModule)

	// v3.2.6: the 08-wasm light client, for light clients shipped as wasm code
	// (the Ethereum one, for example). The route is there, but no wasm client
	// can be created until governance stores its code and adds "08-wasm" to the
	// allowed_clients parameter; neither happens by itself.
	app.WasmClientKeeper = app.newWasmClientKeeper(appOpts, transferStoreKey, authAddr)
	wasmLightClientModule := ibcwasm.NewLightClientModule(app.WasmClientKeeper, storeProvider)
	app.IBCKeeper.ClientKeeper.AddRoute(ibcwasmtypes.ModuleName, &wasmLightClientModule)

	// ==========================================================================
	// Module Registration
	// ==========================================================================

	// Register all non-depinject modules with the ModuleManager.
	if err := app.RegisterModules(
		// IBC modules
		ibc.NewAppModule(app.IBCKeeper),
		ibctransfer.NewAppModule(app.TransferKeeper),
		ibctm.NewAppModule(tmLightClientModule),
		newRateLimitAppModule(app.appCodec, *app.RateLimitKeeper, app.rateLimitStore, rateLimitOn),
		packetForwardAppModule{AppModule: packetforward.NewAppModule(app.PacketForwardKeeper, nil)},
		wasmClientAppModule{AppModule: ibcwasm.NewAppModule(app.WasmClientKeeper), on: app.featureSwitch(pqctypes.FeatureIBCWasmLightClient),
			codeChecked: app.featureSwitch(pqctypes.FeatureIBCWasmLightClientCodeChecked), authority: app.WasmClientKeeper.GetAuthority},
		// EVM modules
		evmvm.NewAppModule(app.EVMKeeper, app.AccountKeeper, app.BankKeeper, app.AccountKeeper.AddressCodec()),
		evmfeemarket.NewAppModule(app.FeeMarketKeeper),
		evmerc20.NewAppModule(app.Erc20Keeper, app.AccountKeeper),
		evmprecisebank.NewAppModule(app.PreciseBankKeeper, app.BankKeeper, app.AccountKeeper),
		// CosmWasm module
		wasmCodeFilterAppModule{AppModule: wasm.NewAppModule(app.appCodec, &app.WasmKeeper, app.StakingKeeper, app.AccountKeeper, app.BankKeeper, app.MsgServiceRouter(), nil), filter: app.wasmCodeFilter()},
		// QoreChain custom modules
		NewPQCAppModule(app.PQCKeeper),
		NewAIAppModule(app.AIKeeper),
		reputationmodule.NewAppModule(app.ReputationKeeper),
		qcamodule.NewAppModule(app.QCAKeeper),
		NewBridgeAppModule(app.BridgeKeeper),
		NewCrossVMAppModule(app.CrossVMKeeper),
		NewMultilayerAppModule(app.MultilayerKeeper),
		NewSVMAppModule(app.SVMKeeper),
		NewRLConsensusAppModule(app.RLConsensusKeeper),
		NewBurnAppModule(app.BurnKeeper),
		NewXQOREAppModule(app.XQOREKeeper),
		NewInflationAppModule(app.InflationKeeper),
		NewBabylonAppModule(app.BabylonKeeper),
		NewAbstractAccountAppModule(app.AbstractAccountKeeper),
		NewFairBlockAppModule(app.FairBlockKeeper),
		NewGasAbstractionAppModule(app.GasAbstractionKeeper),
		NewRDKAppModule(app.RDKKeeper),
		NewLightNodeAppModule(app.LightNodeKeeper),
		NewLicenseAppModule(app.LicenseKeeper),
		NewAMMAppModule(app.AMMKeeper),
		NewStakingTierAppModule(app.StakingTierKeeper),
	); err != nil {
		panic(err)
	}
	// The bridge module's keeper copy must carry the bank keeper (V8).
	app.assertBridgeBankWired()
	// Every keeper step of the v3.2.9 release handler reached by assertion
	// (upgrade_v3_2_9_capabilities.go).
	requireV329HandlerCapabilities(app.PQCKeeper, app.StakingTierKeeper, app.LicenseKeeper, app.BridgeKeeper,
		app.CrossVMKeeper, UpgradeV329CanonicalPrecompiles != nil, FullBuild)
	requireLightnodeRewardStreamingCapability(app.LightNodeKeeper, FullBuild)

	// Every module's Msg response types, so simulate and tx results render
	// through the gateway (node-local; see RegisterMsgResponseTypes).
	RegisterMsgResponseTypes(app.interfaceRegistry)

	// The upgrade module took its initial version map from the modules the
	// dependency-injection container knew about, which is none of the ones
	// registered just above. RunMigrations treats a module missing from the
	// map as brand new and calls InitGenesis with default state on it, so a
	// future upgrade that migrates would have reset feemarket, evm, erc20,
	// wasm and every QoreChain module. Rebuild the map from the final module
	// set; the release upgrade handler repairs it on chains already running.
	app.UpgradeKeeper.SetInitVersionMap(app.ModuleManager.GetVersionMap())

	if err := app.RegisterStreamingServices(appOpts, app.kvStoreKeys()); err != nil {
		panic(err)
	}
	// Node-local listeners (the x/ai node insights): appended after any
	// configured streaming plugin. They observe finalized blocks and never
	// change state; an error from one is logged, never fatal.
	if len(nodeLocalABCIListeners) > 0 {
		sm := app.StreamingManager()
		sm.ABCIListeners = append(sm.ABCIListeners, nodeLocalABCIListeners...)
		app.SetStreamingManager(sm)
	}

	app.RegisterUpgradeHandlers()

	overrideModules := map[string]module.AppModuleSimulation{
		authtypes.ModuleName: auth.NewAppModule(app.appCodec, app.AccountKeeper, authsims.RandomGenesisAccounts, nil),
	}
	app.sm = module.NewSimulationManagerFromAppModules(app.ModuleManager.Modules, overrideModules)
	app.sm.RegisterStoreDecoders()

	app.registerEVMPrecompiles()

	// Read max gas wanted from server flags (evm.max-tx-gas-wanted).
	// Default is 0 (unlimited) if not configured.
	maxGasWanted := cast.ToUint64(appOpts.Get(srvflags.EVMMaxTxGasWanted))

	// The same CosmWasm node config the keeper was built with: the simulation
	// gas limit is always bounded (boundedSimulationGasLimit).
	app.setAnteHandler(app.txConfig, maxGasWanted, wasmNodeConfig, wasmStoreKey)

	// SIGN_MODE_TEXTUAL sign documents for wallets without a renderer
	// (textual_query.go). A node-local query.
	pqctypes.RegisterTextualServer(app.GRPCQueryRouter(), newTextualQueryServer(app))

	// Wire the experimental EVM mempool after the ante handler is set. This
	// enables the EVM JSON-RPC transaction pool (and nonce-gap support). It is
	// guarded by the EVM chain config, which x/vm's keeper installs at
	// construction, so in practice it always runs.
	app.setupEVMMempool(logger, ReadMempoolConfig(appOpts))
	app.simulateTimeout = ReadSimulateTimeout(appOpts)
	setSimulateDeadline(app.simulateTimeout)

	// Mark InitChain so validator admission can exempt the genesis transactions
	// whatever the chain's initial height (see executingGenesis).
	app.SetInitChainer(app.initChainerFlaggingGenesis)

	// Every store is mounted by now: give the EVM keeper all of them, and
	// refuse to start if one is missing.
	app.completeEVMStoreKeys()

	// State-sync snapshots carry the contract code (see registerWasmSnapshotter).
	if err := app.registerWasmSnapshotter(app.SnapshotManager()); err != nil {
		panic(err)
	}
	if err := app.registerWasmClientSnapshotter(app.SnapshotManager()); err != nil {
		panic(err)
	}

	// Before Load, so the runtime keeps it: the module PreBlockers, then the
	// wasm gas multiplier for the block (wasm_gas_register.go).
	app.SetPreBlocker(app.preBlockerSyncingWasmGas)
	// A transaction aborted by the block wasm budget fails like any other
	// (wasm_block_budget.go).
	app.AddRunTxRecoveryHandler(budgetAbortRecovery)
	// After every commit, CheckTx and simulations price contract execution
	// at the congestion factor the next block will use (it was stored by
	// this block's end), not the one this block used.
	assertRuntimeKeepsWasmHooks()
	app.SetPrepareCheckStater(app.prepareCheckStateSync)

	if err := app.Load(loadLatest); err != nil {
		panic(err)
	}

	// Load the light client code governance has stored into the 08-wasm VM's
	// pinned cache (node-local; nothing is stored before v3.2.6).
	if loadLatest {
		ctx := app.NewUncachedContext(true, cmtproto.Header{})
		if err := app.WasmClientKeeper.InitializePinnedCodes(ctx); err != nil {
			panic(fmt.Sprintf("08-wasm: initialize pinned codes: %s", err))
		}
		// Node-local: a VM directory without the chain's contract code would
		// make this node diverge at its first contract call.
		if err := app.checkWasmCodePresent(ctx, wasmDir); err != nil {
			panic("x/wasm: " + err.Error())
		}
		// Node-local: load the codes governance pinned into the VM's pinned
		// cache, as the state says (the load price exempts pinned codes, so
		// they must really be in memory after a restart).
		if err := app.WasmKeeper.InitializePinnedCodes(ctx); err != nil {
			panic("x/wasm: initialize pinned codes: " + err.Error())
		}
		// Queries and simulations before the first block use the price of
		// the latest state.
		app.syncWasmGasMultiplier(ctx)
		// And MsgUpdateParams' stateless check (CheckTx, ProcessProposal)
		// follows crossvm-bridge-svm in the latest state, as on a node that
		// has run a block: a restarted node verdicts proposals like every
		// other node.
		app.syncSVMBridgeShapes(ctx)
	}

	return app
}

// setupEVMMempool installs the experimental EVM+Cosmos unified mempool and the
// matching CheckTx / PrepareProposal handlers. Mirrors the cosmos/evm
// integration guide; must be called after SetAnteHandler.
func (app *QoreChainApp) setupEVMMempool(logger log.Logger, cfg MempoolConfig) {
	if evmtypes.GetChainConfig() == nil {
		return
	}

	// The broadcaster is set explicitly: the default one would capture
	// app.clientCtx as it is now, before the node exists (see evmTxBroadcaster).
	app.evmBroadcaster = newEVMTxBroadcaster(logger, app.txConfig)
	// The Cosmos pool is bounded. It used to be unbounded, and
	// the node's /check_tx RPC runs CheckTx without adding the tx to the
	// consensus engine's own mempool, so neither its size nor its byte limit
	// applied to what that route put here. The priority is the pool's default, spelled out so the
	// evicting wrapper below ranks entries the same way.
	cosmosPriority := cosmosTxPriority(func(ctx sdk.Context) string {
		return app.EVMKeeper.GetEvmCoinInfo(ctx).Denom
	})
	mempoolConfig := &evmmempool.EVMMempoolConfig{
		AnteHandler:      app.AnteHandler(),
		BlockGasLimit:    100_000_000,
		BroadCastTxFn:    app.evmBroadcaster.enqueue,
		CosmosPoolConfig: &sdkmempool.PriorityNonceMempoolConfig[math.Int]{TxPriority: cosmosPriority},
	}

	evmMempool := evmmempool.NewExperimentalEVMMempool(
		app.CreateQueryContext,
		logger,
		app.EVMKeeper,
		app.FeeMarketKeeper,
		app.txConfig,
		app.clientCtx,
		mempoolConfig,
		cfg.CosmosMempoolMaxTxs,
	)
	app.EVMMempool = evmMempool

	// baseapp inserts and removes through the wrapper, so a full Cosmos pool
	// makes room for a better-paying tx instead of refusing everyone.
	mp := newEvictingMempool(evmMempool, cosmosPriority, logger.With(log.ModuleKey, "mempool"))
	app.SetMempool(mp)
	// A recheck of a transaction the application mempool no longer holds is
	// refused, so the consensus engine's mempool drops it (node-local; see
	// recheckEvictsAbsent). Inside the panic recovery.
	app.SetCheckTxHandler(recoveringCheckTxHandler(
		recheckEvictsAbsent(evmmempool.NewCheckTxHandler(evmMempool), mp, app.txConfig.TxDecoder(),
			evmMempool.GetTxPool().Has, logger.With(log.ModuleKey, "mempool")),
		logger.With(log.ModuleKey, "mempool")))

	// PrepareProposal checks that a candidate fits before running the ante on
	// it and bounds how long it keeps looking. It is local to
	// the proposer: every tx it includes passed the same verification as
	// before, so the unchanged ProcessProposal below accepts its blocks, and
	// blocks from proposers still on the default handler are accepted too.
	signerAdapter := evmmempool.NewEthSignerExtractionAdapter(sdkmempool.NewDefaultSignerExtractionAdapter())
	app.SetPrepareProposal(prepareProposalHandler(
		mp, app, signerAdapter,
		proposalLimits{Budget: cfg.PrepareProposalBudget, MaxSkips: cfg.PrepareProposalMaxSkips},
		logger.With(log.ModuleKey, "prepare-proposal"),
	))

	proposalHandler := baseapp.NewDefaultProposalHandler(mp, app)
	proposalHandler.SetSignerExtractionAdapter(signerAdapter)
	// And ProcessProposal, which was missing: without it baseapp keeps the NoOp
	// handler that accepts every proposed block unread, so a proposer's
	// malformed or non-decodable bytes are only discovered during execution. Validators run the same handler, so this changes what a
	// block must look like to be accepted, and it ships with the coordinated
	// upgrade rather than as a rolling change.
	app.SetProcessProposal(proposalHandler.ProcessProposalHandler())
}

func (app *QoreChainApp) setAnteHandler(
	txConfig client.TxConfig,
	maxTxGasWanted uint64,
	wasmNodeConfig wasmtypes.NodeConfig,
	wasmStoreKey *storetypes.KVStoreKey,
) {
	fmDefaults := feemarkettypes.DefaultParams()
	anteHandler, err := NewAnteHandler(
		HandlerOptions{
			HandlerOptions: ante.HandlerOptions{
				AccountKeeper:   app.AccountKeeper,
				BankKeeper:      app.BankKeeper,
				SignModeHandler: txConfig.SignModeHandler(),
				FeegrantKeeper:  app.FeeGrantKeeper,
				SigGasConsumer:  sigVerificationGasConsumerWithPQC,
				// Allow the PQC hybrid signature extension
				// (/qorechain.pqc.v1.PQCHybridSignature). Without this the
				// ExtensionOptionsDecorator would reject every PQC-signed tx
				// before it reaches the hybrid verify decorator. The EVM
				// dynamic-fee extension used to be allowed here too, but its
				// type is not registered in this app, so no tx carrying it
				// decodes; allowing it was dead code.
				// The multisig extension (v3.2.7) is admitted here too; the
				// ante refuses it below its switch (ante_pqc_multisig.go).
				ExtensionOptionChecker: func(o *codectypes.Any) bool {
					return o.GetTypeUrl() == pqctypes.HybridSigTypeURL || o.GetTypeUrl() == pqctypes.MultisigSigTypeURL
				},
				TxFeeChecker: evmante.NewDynamicFeeChecker(&fmDefaults),
			},
			CircuitKeeper:           &app.CircuitKeeper,
			PQCKeeper:               app.PQCKeeper,
			StakingKeeper:           app.StakingKeeper,
			StakingLockMempoolCheck: app.stakingTierMempoolGate,
			RDKMempoolCheck:         app.rdkMempoolGate,
			QCBEthUpdateCount:       qcbEthUpdateCounterFor(app.BridgeKeeper, FullBuild),
			CrossVMMaxPayload:       app.crossVMMaxPayload,
			CosmosTxGasCap:          app.cosmosTxGasCap,
			WasmTxToken:             app.wasmTxToken,
			WasmUploadAllowed:       app.wasmUploadPermitted,
			PQCClient:               app.pqcClient,
			AIKeeper:                app.AIKeeper,
			SVMKeeper:               app.SVMKeeper,
			SVMBankKeeper:           app.BankKeeper,
			EVMAccountKeeper:        app.AccountKeeper,
			FeeMarketKeeper:         app.FeeMarketKeeper,
			EvmKeeper:               app.EVMKeeper,
			IBCKeeper:               app.IBCKeeper,
			MaxTxGasWanted:          maxTxGasWanted,
			WasmKeeper:              &app.WasmKeeper,
			WasmConfig:              &wasmNodeConfig,
			TXCounterStoreService:   runtime.NewKVStoreService(wasmStoreKey),
			FairBlockKeeper:         app.FairBlockKeeper,
			GasAbstractionKeeper:    app.GasAbstractionKeeper,
			AMMKeeper:               app.AMMKeeper,
			BurnKeeper:              app.BurnKeeper,
			LicenseKeeper:           app.LicenseKeeper,
			ExecutingGenesis:        app.executingGenesis,
		},
	)
	if err != nil {
		panic(err)
	}
	app.SetAnteHandler(anteHandler)

	// The post handler runs after every transaction's messages. Its only job is
	// the post half of the failed_tx burn channel (see x/burn/ante.go), which
	// does nothing before the channel's protocol feature is on; baseapp adds no
	// events or gas for a post handler that does nothing.
	app.SetPostHandler(sdk.ChainPostDecorators(burnmod.NewBurnFailedFeePostDecorator(app.BurnKeeper)))
}

// RegisterUpgradeHandlers registers any on-chain upgrade handlers.
func (app *QoreChainApp) RegisterUpgradeHandlers() {
	// Upgrade handlers will be registered here as needed.
}

// LegacyAmino returns the app's legacy amino codec.
func (app *QoreChainApp) LegacyAmino() *codec.LegacyAmino {
	return app.legacyAmino
}

// AppCodec returns the app's codec.
func (app *QoreChainApp) AppCodec() codec.Codec {
	return app.appCodec
}

// InterfaceRegistry returns the app's InterfaceRegistry.
func (app *QoreChainApp) InterfaceRegistry() codectypes.InterfaceRegistry {
	return app.interfaceRegistry
}

// TxConfig returns the app's TxConfig.
func (app *QoreChainApp) TxConfig() client.TxConfig {
	return app.txConfig
}

// GetKey returns the KVStoreKey for the provided store key.
func (app *QoreChainApp) GetKey(storeKey string) *storetypes.KVStoreKey {
	sk := app.UnsafeFindStoreKey(storeKey)
	kvStoreKey, ok := sk.(*storetypes.KVStoreKey)
	if !ok {
		return nil
	}
	return kvStoreKey
}

func (app *QoreChainApp) kvStoreKeys() map[string]*storetypes.KVStoreKey {
	keys := make(map[string]*storetypes.KVStoreKey)
	for _, k := range app.GetStoreKeys() {
		if kv, ok := k.(*storetypes.KVStoreKey); ok {
			keys[kv.Name()] = kv
		}
	}
	return keys
}

// SimulationManager implements the SimulationApp interface.
func (app *QoreChainApp) SimulationManager() *module.SimulationManager {
	return app.sm
}

// RegisterAPIRoutes registers all application module routes with the provided API server.
func (app *QoreChainApp) RegisterAPIRoutes(apiSvr *api.Server, apiConfig config.APIConfig) {
	app.App.RegisterAPIRoutes(apiSvr, apiConfig)
	apiSvr.Router.Use(dropBinaryTrailers)
	apiSvr.Router.Use(rateLimitRESTAlias)
	apiSvr.Router.Use(moduleRESTAlias)
	registerIBCClientV2Gateway(apiSvr.ClientCtx, apiSvr.GRPCGatewayRouter)
	registerTextualGateway(apiSvr.ClientCtx, apiSvr.GRPCGatewayRouter)
	if err := server.RegisterSwaggerAPI(apiSvr.ClientCtx, apiSvr.Router, apiConfig.Swagger); err != nil {
		panic(err)
	}
}

// RegisterPendingTxListener implements cosmosevmserver.AppWithPendingTxStream.
// It registers a listener that is notified for each pending EVM transaction hash.
func (app *QoreChainApp) RegisterPendingTxListener(listener func(common.Hash)) {
	app.pendingTxListener = listener
}

// GetMempool returns the application's mempool as an ExtMempool.
// The cosmos/evm start command type-asserts it to *ExperimentalEVMMempool to
// wire the event bus and the JSON-RPC txpool, so the unified pool itself is
// returned rather than the evicting wrapper baseapp holds.
func (app *QoreChainApp) GetMempool() sdkmempool.ExtMempool {
	if app.EVMMempool != nil {
		return app.EVMMempool
	}
	mp := app.Mempool()
	if ext, ok := mp.(sdkmempool.ExtMempool); ok {
		return ext
	}
	return nil
}

// SetClientCtx sets the client context on the application (used by the EVM JSON-RPC server).
func (app *QoreChainApp) SetClientCtx(clientCtx client.Context) {
	app.clientCtx = clientCtx
}

// RegisterTxService registers the tx service and hands the EVM mempool's
// broadcaster the client context, which from here on carries the in-process
// node client (the server calls this after starting the node).
//
// The tx service is the SDK's, with Simulate wrapped so a refused simulation
// keeps its codespace and code (simulate_refusal.go).
func (app *QoreChainApp) RegisterTxService(clientCtx client.Context) {
	txtypes.RegisterServiceServer(app.GRPCQueryRouter(), simulateRefusalServer{
		ServiceServer: authtx.NewTxServer(clientCtx, simulateWithin(app.simulateTimeout, app.Simulate), app.interfaceRegistry),
		clientCtx:     clientCtx,
		simulate:      simulateWithin(app.simulateTimeout, app.Simulate),
		registry:      app.interfaceRegistry,
	})
	if app.evmBroadcaster != nil {
		app.evmBroadcaster.setClientCtx(clientCtx)
	}
}

// GetMaccPerms returns a copy of the module account permissions.
func GetMaccPerms() map[string][]string {
	dup := make(map[string][]string)
	for _, perms := range moduleAccPerms {
		dup[perms.Account] = perms.Permissions
	}
	return dup
}

// BlockedAddresses returns all the app's blocked account addresses.
func BlockedAddresses() map[string]bool {
	result := make(map[string]bool)
	if len(blockAccAddrs) > 0 {
		for _, addr := range blockAccAddrs {
			result[addr] = true
		}
	} else {
		for addr := range GetMaccPerms() {
			result[addr] = true
		}
	}
	return result
}
