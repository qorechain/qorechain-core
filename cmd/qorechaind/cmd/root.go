package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	autocliv1 "cosmossdk.io/api/cosmos/autocli/v1"
	"cosmossdk.io/client/v2/autocli"
	"cosmossdk.io/depinject"
	"cosmossdk.io/log"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/config"
	"github.com/cosmos/cosmos-sdk/client/flags"
	nodeservice "github.com/cosmos/cosmos-sdk/client/grpc/node"
	"github.com/cosmos/cosmos-sdk/codec"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/server"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	"github.com/cosmos/cosmos-sdk/x/auth/tx"
	authtxconfig "github.com/cosmos/cosmos-sdk/x/auth/tx/config"
	"github.com/cosmos/cosmos-sdk/x/auth/types"

	// IBC
	packetforward "github.com/cosmos/ibc-apps/middleware/packet-forward-middleware/v10/packetforward"
	ratelimit "github.com/cosmos/ibc-apps/modules/rate-limiting/v10"
	ibcwasm "github.com/cosmos/ibc-go/modules/light-clients/08-wasm/v10"
	ibctransfer "github.com/cosmos/ibc-go/v10/modules/apps/transfer"
	ibc "github.com/cosmos/ibc-go/v10/modules/core"
	ibctm "github.com/cosmos/ibc-go/v10/modules/light-clients/07-tendermint"

	// QoreChain EVM
	evmcryptocodec "github.com/cosmos/evm/crypto/codec"
	evmhd "github.com/cosmos/evm/crypto/hd"
	evmerc20 "github.com/cosmos/evm/x/erc20"
	evmfeemarket "github.com/cosmos/evm/x/feemarket"
	evmprecisebank "github.com/cosmos/evm/x/precisebank"
	evmvm "github.com/cosmos/evm/x/vm"

	// CosmWasm
	wasm "github.com/CosmWasm/wasmd/x/wasm"

	"github.com/qorechain/qorechain-core/app"
	qcamodule "github.com/qorechain/qorechain-core/x/qca"
	reputationmodule "github.com/qorechain/qorechain-core/x/reputation"
)

func init() {
	// Set bech32 prefixes before any depinject usage so that
	// module authority addresses are derived with the correct prefix.
	cfg := sdk.GetConfig()
	cfg.SetBech32PrefixForAccount("qor", "qorpub")
	cfg.SetBech32PrefixForValidator("qorvaloper", "qorvaloperpub")
	cfg.SetBech32PrefixForConsensusNode("qorvalcons", "qorvalconspub")
	cfg.Seal()

	// Native token defaults: staking/mint/gov denoms derive from
	// sdk.DefaultBondDenom, so set it before any DefaultGenesis is produced.
	sdk.DefaultBondDenom = app.BaseDenom // uqor
}

// registerSidecarCmd is set by build-tag-specific init() functions.
// With the "full" tag it wires in sidecar management commands;
// without it the stub leaves the root command unchanged.
var registerSidecarCmd func(*cobra.Command)

// NewRootCmd creates a new root command for qorechaind.
func NewRootCmd() *cobra.Command {
	var (
		autoCliOpts        autocli.AppOptions
		moduleBasicManager module.BasicManager
		clientCtx          client.Context
		txConfigOpts       tx.ConfigOptions
	)

	if err := depinject.Inject(
		depinject.Configs(app.AppConfig,
			depinject.Supply(
				log.NewNopLogger(),
			),
			depinject.Provide(
				ProvideClientContext,
			),
		),
		&autoCliOpts,
		&moduleBasicManager,
		&clientCtx,
		&txConfigOpts,
	); err != nil {
		panic(err)
	}

	// Register non-depinject module basics so they participate in genesis init/export.

	// IBC modules
	moduleBasicManager[ibc.AppModule{}.Name()] = ibc.AppModule{}
	moduleBasicManager[ibctransfer.AppModule{}.Name()] = ibctransfer.AppModule{}
	moduleBasicManager[ibctm.AppModuleBasic{}.Name()] = ibctm.AppModuleBasic{}
	// The IBC applications the app registers next to them (app/ibc_apps.go):
	// the ICS-20 rate limiter (/ratelimit.v1.Msg*), Packet Forward Middleware
	// and the 08-wasm light client (/ibc.lightclients.wasm.v1.Msg*). Without
	// them the client registry, which the node's REST gateway also renders
	// with, cannot resolve their messages: a governance proposal carrying one
	// broke every gov proposal query, and the CLI could not build the tx.
	// They are registered for their types only (registryOnlyBasic): a node's
	// genesis keeps no section for them unless one is written, as before
	// (genesisOrDefault in app/ibc_apps.go), so `init` and the genesis
	// commands produce the same file they did.
	for _, b := range []module.AppModuleBasic{ratelimit.AppModuleBasic{}, packetforward.AppModuleBasic{}, ibcwasm.AppModuleBasic{}} {
		moduleBasicManager[b.Name()] = registryOnlyBasic{b}
	}

	// EVM modules
	// The EVM basic carries the address codec its tx commands use; a zero value
	// leaves it nil and `tx evm send` panics. The constructor only stores its
	// arguments, so nil keepers are fine for the CLI.
	evmBasic := evmvm.NewAppModule(nil, nil, nil,
		addresscodec.NewBech32Codec(sdk.GetConfig().GetBech32AccountAddrPrefix())).AppModuleBasic
	moduleBasicManager[evmBasic.Name()] = evmBasic
	moduleBasicManager[evmfeemarket.AppModuleBasic{}.Name()] = evmfeemarket.AppModuleBasic{}
	moduleBasicManager[evmerc20.AppModuleBasic{}.Name()] = evmerc20.AppModuleBasic{}
	moduleBasicManager[evmprecisebank.AppModuleBasic{}.Name()] = evmprecisebank.AppModuleBasic{}

	// CosmWasm module
	moduleBasicManager[wasm.AppModuleBasic{}.Name()] = wasm.AppModuleBasic{}

	// QoreChain custom modules (full use factory pattern)
	pqcBasic := app.NewPQCModuleBasic()
	aiBasic := app.NewAIModuleBasic()
	bridgeBasic := app.NewBridgeModuleBasic()
	moduleBasicManager[pqcBasic.Name()] = pqcBasic
	moduleBasicManager[aiBasic.Name()] = aiBasic
	moduleBasicManager[reputationmodule.AppModuleBasic{}.Name()] = reputationmodule.AppModuleBasic{}
	moduleBasicManager[qcamodule.AppModuleBasic{}.Name()] = qcamodule.AppModuleBasic{}
	moduleBasicManager[bridgeBasic.Name()] = bridgeBasic
	crossvmBasic := app.NewCrossVMModuleBasic()
	moduleBasicManager[crossvmBasic.Name()] = crossvmBasic
	multilayerBasic := app.NewMultilayerModuleBasic()
	moduleBasicManager[multilayerBasic.Name()] = multilayerBasic
	svmBasic := app.NewSVMModuleBasic()
	moduleBasicManager[svmBasic.Name()] = svmBasic
	rlBasic := app.NewRLConsensusModuleBasic()
	moduleBasicManager[rlBasic.Name()] = rlBasic
	burnBasic := app.NewBurnModuleBasic()
	moduleBasicManager[burnBasic.Name()] = burnBasic
	xqoreBasic := app.NewXQOREModuleBasic()
	moduleBasicManager[xqoreBasic.Name()] = xqoreBasic
	inflationBasic := app.NewInflationModuleBasic()
	moduleBasicManager[inflationBasic.Name()] = inflationBasic
	babylonBasic := app.NewBabylonModuleBasic()
	moduleBasicManager[babylonBasic.Name()] = babylonBasic
	abstractaccountBasic := app.NewAbstractAccountModuleBasic()
	moduleBasicManager[abstractaccountBasic.Name()] = abstractaccountBasic
	fairblockBasic := app.NewFairBlockModuleBasic()
	moduleBasicManager[fairblockBasic.Name()] = fairblockBasic
	gasabstractionBasic := app.NewGasAbstractionModuleBasic()
	moduleBasicManager[gasabstractionBasic.Name()] = gasabstractionBasic
	rdkBasic := app.NewRDKModuleBasic()
	moduleBasicManager[rdkBasic.Name()] = rdkBasic
	lightnodeBasic := app.NewLightNodeModuleBasic()
	moduleBasicManager[lightnodeBasic.Name()] = lightnodeBasic
	licenseBasic := app.NewLicenseModuleBasic()
	moduleBasicManager[licenseBasic.Name()] = licenseBasic
	ammBasic := app.NewAMMModuleBasic()
	moduleBasicManager[ammBasic.Name()] = ammBasic
	stakingtierBasic := app.NewStakingTierModuleBasic()
	moduleBasicManager[stakingtierBasic.Name()] = stakingtierBasic

	// The client context's InterfaceRegistry and amino codec are built by
	// depinject from AppConfig, which only covers depinject-wired modules. The
	// custom modules above are registered manually, so their Msg/interface types
	// are otherwise absent from the CLI codec — Any type-URL resolution then
	// fails (e.g. `--generate-only -o json`, and any JSON rendering of their
	// txs). Register every basic's interfaces onto the client InterfaceRegistry
	// so offline encoding and proto-JSON output resolve for all modules. (The
	// legacy amino codec is intentionally not re-registered here: go-amino
	// rejects the re-registration of concretes already supplied by depinject,
	// and the proto-JSON path used by the CLI relies only on the registry.)
	moduleBasicManager.RegisterInterfaces(clientCtx.InterfaceRegistry)
	// The REST gateway renders simulate and tx results with this registry; the
	// custom modules' Msg response types must resolve on it too.
	app.RegisterMsgResponseTypes(clientCtx.InterfaceRegistry)

	// Register the cosmos/evm eth_secp256k1 key types on the client codec too, so
	// the CLI can encode/decode Cosmos-lane txs signed by an eth-native account
	// (`--key-type eth_secp256k1`) — mirrors the app-side registration in app.go.
	evmcryptocodec.RegisterInterfaces(clientCtx.InterfaceRegistry)
	// And on the legacy amino codecs, so simulate and keys export work for an
	// eth_secp256k1 key.
	app.RegisterEthKeysOnLegacyAmino(clientCtx.LegacyAmino)

	rootCmd := &cobra.Command{
		Use:           "qorechaind",
		Short:         "QoreChain — Quantum-Safe AI-Native Blockchain",
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SetOut(cmd.OutOrStdout())
			cmd.SetErr(cmd.ErrOrStderr())

			clientCtx = clientCtx.WithCmdContext(cmd.Context()).WithViper("")
			clientCtx, err := client.ReadPersistentCommandFlags(clientCtx, cmd.Flags())
			if err != nil {
				return err
			}

			clientCtx, err = config.ReadFromClientConfig(clientCtx)
			if err != nil {
				return err
			}

			clientCtx, err = withTextualMetadataFromNode(clientCtx, cmd, txConfigOpts)
			if err != nil {
				return err
			}

			if err := client.SetCmdClientContextHandler(clientCtx, cmd); err != nil {
				return err
			}

			// Only commands that define --chain-id (such as init) have one here.
			chainID, _ := cmd.Flags().GetString(flags.FlagChainID)
			customAppTemplate, customAppConfig := initAppConfig(chainID)
			customCMTConfig := initConsensusConfig()

			return server.InterceptConfigsPreRunHandler(cmd, customAppTemplate, customAppConfig, customCMTConfig)
		},
	}

	initRootCmd(rootCmd, clientCtx.TxConfig, moduleBasicManager)

	nodeCmds := nodeservice.NewNodeCommands()
	autoCliOpts.ModuleOptions = make(map[string]*autocliv1.ModuleOptions)
	autoCliOpts.ModuleOptions[nodeCmds.Name()] = nodeCmds.AutoCLIOptions()

	if err := autoCliOpts.EnhanceRootCommand(rootCmd); err != nil {
		panic(err)
	}

	// Register sidecar CLI commands (no-op in public builds).
	if registerSidecarCmd != nil {
		registerSidecarCmd(rootCmd)
	}

	return rootCmd
}

// withTextualMetadataFromNode rebuilds the client TxConfig so that
// SIGN_MODE_TEXTUAL reads the denom metadata its screens are rendered with
// from the node this command talks to: --node, or the node in the client.toml
// of the --home in use. The TxConfig made in ProvideClientContext is built
// before any flag is read, so its metadata source is the node of the default
// home's client config, and a textual signature rendered from that node (or
// failing on it) does not match the chain the transaction is for.
//
// Only the metadata source changes: the options are the depinject ones the
// first TxConfig was built from (sign modes, custom signers, resolvers), so
// every other sign mode produces the same bytes. Offline commands keep the
// first TxConfig, as before.
func withTextualMetadataFromNode(clientCtx client.Context, cmd *cobra.Command, opts tx.ConfigOptions) (client.Context, error) {
	if clientCtx.Offline || clientCtx.Codec == nil {
		return clientCtx, nil
	}
	// The client config was read after the flags and put its own node in
	// place of --node (the SDK applies --node again when the tx command
	// reads its flags, after this point). Resolve the node the command will
	// use, for the metadata queries only; the context handed on is unchanged
	// apart from its TxConfig.
	nodeCtx, err := client.ReadPersistentCommandFlags(clientCtx, cmd.Flags())
	if err != nil {
		return clientCtx, err
	}
	opts.TextualCoinMetadataQueryFn = authtxconfig.NewGRPCCoinMetadataQueryFn(nodeCtx)
	txConfig, err := tx.NewTxConfigWithOptions(clientCtx.Codec, opts)
	if err != nil {
		return clientCtx, err
	}
	return clientCtx.WithTxConfig(txConfig), nil
}

// ProvideClientContext provides a client.Context for dependency injection.
func ProvideClientContext(
	appCodec codec.Codec,
	interfaceRegistry codectypes.InterfaceRegistry,
	txConfigOpts tx.ConfigOptions,
	legacyAmino *codec.LegacyAmino,
) client.Context {
	clientCtx := client.Context{}.
		WithCodec(appCodec).
		WithInterfaceRegistry(interfaceRegistry).
		WithLegacyAmino(legacyAmino).
		WithInput(os.Stdin).
		WithAccountRetriever(types.AccountRetriever{}).
		WithHomeDir(app.DefaultNodeHome).
		// Register the eth_secp256k1 keyring algorithm so `keys add --key-type
		// eth_secp256k1` produces an EVM-native key whose 20-byte address is the
		// keccak derivation — i.e. its qor1 (bech32) and 0x (hex) forms are the
		// same account, spendable on both the Cosmos and EVM lanes. Client-side
		// only; no chain/consensus/genesis impact.
		WithKeyringOptions(evmhd.EthSecp256k1Option()).
		WithViper("")

	var cfgErr error
	clientCtx, cfgErr = config.ReadFromClientConfig(clientCtx)
	if cfgErr != nil {
		// Non-fatal: config file may not exist yet (e.g., first run).
		// Log via stderr since logger is not available here.
		_, _ = fmt.Fprintf(os.Stderr, "warning: failed to read client config: %v\n", cfgErr)
	}

	txConfigOpts.TextualCoinMetadataQueryFn = authtxconfig.NewGRPCCoinMetadataQueryFn(clientCtx)
	txConfig, err := tx.NewTxConfigWithOptions(clientCtx.Codec, txConfigOpts)
	if err != nil {
		panic(err)
	}
	clientCtx = clientCtx.WithTxConfig(txConfig)

	return clientCtx
}

// registryOnlyBasic carries a module basic's names, codec registration and
// gateway routes, and nothing of its genesis or commands: the embedded
// interface does not promote DefaultGenesis, ValidateGenesis or GetTxCmd.
type registryOnlyBasic struct{ module.AppModuleBasic }
