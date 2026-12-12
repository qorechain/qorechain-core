package app

import (
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	runtimev1alpha1 "cosmossdk.io/api/cosmos/app/runtime/v1alpha1"
	appv1alpha1 "cosmossdk.io/api/cosmos/app/v1alpha1"
	authmodulev1 "cosmossdk.io/api/cosmos/auth/module/v1"
	authzmodulev1 "cosmossdk.io/api/cosmos/authz/module/v1"
	bankmodulev1 "cosmossdk.io/api/cosmos/bank/module/v1"
	circuitmodulev1 "cosmossdk.io/api/cosmos/circuit/module/v1"
	consensusmodulev1 "cosmossdk.io/api/cosmos/consensus/module/v1"
	distrmodulev1 "cosmossdk.io/api/cosmos/distribution/module/v1"
	epochsmodulev1 "cosmossdk.io/api/cosmos/epochs/module/v1"
	evidencemodulev1 "cosmossdk.io/api/cosmos/evidence/module/v1"
	feegrantmodulev1 "cosmossdk.io/api/cosmos/feegrant/module/v1"
	genutilmodulev1 "cosmossdk.io/api/cosmos/genutil/module/v1"
	govmodulev1 "cosmossdk.io/api/cosmos/gov/module/v1"
	groupmodulev1 "cosmossdk.io/api/cosmos/group/module/v1"
	mintmodulev1 "cosmossdk.io/api/cosmos/mint/module/v1"
	nftmodulev1 "cosmossdk.io/api/cosmos/nft/module/v1"
	protocolpoolmodulev1 "cosmossdk.io/api/cosmos/protocolpool/module/v1"
	slashingmodulev1 "cosmossdk.io/api/cosmos/slashing/module/v1"
	stakingmodulev1 "cosmossdk.io/api/cosmos/staking/module/v1"
	txconfigv1 "cosmossdk.io/api/cosmos/tx/config/v1"
	upgrademodulev1 "cosmossdk.io/api/cosmos/upgrade/module/v1"
	vestingmodulev1 "cosmossdk.io/api/cosmos/vesting/module/v1"
	"cosmossdk.io/core/appconfig"
	"cosmossdk.io/depinject"
	"cosmossdk.io/x/tx/signing"

	_ "cosmossdk.io/x/circuit"
	circuittypes "cosmossdk.io/x/circuit/types"
	_ "cosmossdk.io/x/evidence"
	evidencetypes "cosmossdk.io/x/evidence/types"
	"cosmossdk.io/x/feegrant"
	_ "cosmossdk.io/x/feegrant/module"
	"cosmossdk.io/x/nft"
	_ "cosmossdk.io/x/nft/module"
	_ "cosmossdk.io/x/upgrade"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	evmvmtypes "github.com/cosmos/evm/x/vm/types"

	"github.com/cosmos/cosmos-sdk/runtime"
	"github.com/cosmos/cosmos-sdk/types/module"
	_ "github.com/cosmos/cosmos-sdk/x/auth/tx/config"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	_ "github.com/cosmos/cosmos-sdk/x/auth/vesting"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	_ "github.com/cosmos/cosmos-sdk/x/authz/module"
	_ "github.com/cosmos/cosmos-sdk/x/bank"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	_ "github.com/cosmos/cosmos-sdk/x/consensus"
	consensustypes "github.com/cosmos/cosmos-sdk/x/consensus/types"
	_ "github.com/cosmos/cosmos-sdk/x/distribution"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	_ "github.com/cosmos/cosmos-sdk/x/epochs"
	epochstypes "github.com/cosmos/cosmos-sdk/x/epochs/types"
	"github.com/cosmos/cosmos-sdk/x/genutil"
	genutiltypes "github.com/cosmos/cosmos-sdk/x/genutil/types"
	"github.com/cosmos/cosmos-sdk/x/gov"
	govclient "github.com/cosmos/cosmos-sdk/x/gov/client"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	"github.com/cosmos/cosmos-sdk/x/group"
	_ "github.com/cosmos/cosmos-sdk/x/group/module"
	_ "github.com/cosmos/cosmos-sdk/x/mint"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	_ "github.com/cosmos/cosmos-sdk/x/protocolpool"
	protocolpooltypes "github.com/cosmos/cosmos-sdk/x/protocolpool/types"
	_ "github.com/cosmos/cosmos-sdk/x/slashing"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	_ "github.com/cosmos/cosmos-sdk/x/staking"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

var (
	// moduleAccPerms defines module account permissions for QoreChain.
	moduleAccPerms = []*authmodulev1.ModuleAccountPermission{
		{Account: authtypes.FeeCollectorName},
		{Account: distrtypes.ModuleName},
		{Account: minttypes.ModuleName, Permissions: []string{authtypes.Minter}},
		{Account: stakingtypes.BondedPoolName, Permissions: []string{authtypes.Burner, stakingtypes.ModuleName}},
		{Account: stakingtypes.NotBondedPoolName, Permissions: []string{authtypes.Burner, stakingtypes.ModuleName}},
		{Account: govtypes.ModuleName, Permissions: []string{authtypes.Burner}},
		{Account: nft.ModuleName},
		{Account: protocolpooltypes.ModuleName},
		{Account: protocolpooltypes.ProtocolPoolEscrowAccount},
		// IBC transfer needs mint/burn for IBC vouchers
		{Account: "transfer", Permissions: []string{authtypes.Minter, authtypes.Burner}},
		// EVM modules need mint/burn for gas and token operations
		{Account: "evm", Permissions: []string{authtypes.Minter, authtypes.Burner}},
		{Account: "erc20", Permissions: []string{authtypes.Minter, authtypes.Burner}},
		// PreciseBank wraps bank operations for EVM 18-decimal precision
		{Account: "precisebank", Permissions: []string{authtypes.Minter, authtypes.Burner}},
		// CosmWasm wasm module
		{Account: "wasm", Permissions: []string{authtypes.Burner}},
		// Tokenomics modules
		{Account: "burn", Permissions: []string{authtypes.Burner}},
		// xqore only burns (the exit penalty). Minter was dropped from the
		// stored account by the v3.2.3 handler and from this
		// table in v3.2.9, whose replay range starts far above v3.2.3, so a
		// new chain starts with the same grants.
		{Account: "xqore", Permissions: []string{authtypes.Burner}},
		{Account: "inflation", Permissions: []string{authtypes.Minter}},
		// multilayer holds layer creators' registration stakes until the layer
		// is decommissioned; no mint or burn.
		// The bridge module MINTS the QoreChain side of an inbound deposit and
		// BURNS on withdrawal, but had no account here at all, so the first
		// deposit on an activated route would have failed at MintCoins with
		// "module account bridge does not exist" and left the operation stuck
		// pending with the counterparty funds locked. Nothing
		// has ever reached that path: zero routes are active and the derived
		// address qor1zlefkpe3g0vvm9a4h0jf9000lmqutlh90ut59e has never existed
		// or held a coin on either network, so adding it changes no history.
		{Account: "bridge", Permissions: []string{authtypes.Minter, authtypes.Burner}},
		{Account: "multilayer"},
		// crossvm_async_escrow holds what pending async cross-VM calls
		// prepaid until they finish (crossvm-async-escrow); no mint or burn.
		{Account: "crossvm_async_escrow"},
		// lightnode receives the 3% light-node share of the fee split (burn
		// DistributeFees) and pays it out to registered light nodes.
		{Account: "lightnode"},
		// v1.2.0 modules
		{Account: "babylon"},
		{Account: "abstractaccount"},
		{Account: "fairblock"},
		{Account: "gasabstraction"},
		// v1.3.0 modules
		// rdk neither mints nor burns (v3.2.3 ; table since v3.2.9).
		{Account: "rdk"},
		// v3.0.0 modules
		// amm only burns (the pool creation fee) (v3.2.3 ; table
		// since v3.2.9).
		{Account: "amm", Permissions: []string{authtypes.Burner}},
		// SVM custodies PDA/program lamports as native QOR; NO mint/burn — the
		// module account only holds coins debited from wallet accounts, so the
		// total supply invariant is preserved (lamports are never minted).
		{Account: "svm"},
		// stakingtier (v3.2.4) holds the staking tier bonus x/inflation mints
		// into it until holders claim it, and burns the early-unlock penalty
		// itself when x/burn refuses it. The derived address has never held a
		// coin on either network, so adding it, and blocking plain sends to
		// it, changes no history.
		{Account: "stakingtier", Permissions: []string{authtypes.Burner}},
	}

	// blockAccAddrs defines the module accounts that may NOT receive an ordinary
	// bank send.
	//
	// EVERY MODULE ACCOUNT, WITH ONE NAMED EXCEPTION. This used to be an explicit
	// six-entry list, and because the list was non-empty the SDK never fell through
	// to its default of blocking every module account. Each of the eighteen custom
	// module accounts, and the remaining standard ones, could therefore receive a
	// plain MsgSend. Two consequences: coins sent there by mistake are unrecoverable,
	// turning a typo into permanent loss; and an unsolicited deposit breaks any
	// module invariant that assumes the module balance equals what the module itself
	// recorded, which is exactly the precisebank export failure that was reported
	// alongside this.
	//
	// The list is computed from the permission table so a module added later is
	// blocked by default rather than by someone remembering to add it here.
	// Module-to-module transfers are unaffected: the fee split, staking pools and
	// reward flows use SendCoinsFromModuleToModule, which does not consult this list.
	//
	// The exception: "svm" is designed to be pre-funded by a plain send. It custodies
	// PDA and program lamports as native QOR and the testnet faucet credits from it,
	// with an explicit invariant that it never mints. Blocking it would break that
	// funding path, so it is left receivable, deliberately and alone.
	blockAccAddrs = blockedModuleAccountsExcept("svm")

	// ModuleConfig defines the standard Cosmos SDK module configuration for QoreChain.
	// Custom modules (x/pqc, x/ai, x/reputation, x/qca) will be registered manually
	// after the depinject phase since they require special initialization.
	ModuleConfig = []*appv1alpha1.ModuleConfig{
		{
			Name: runtime.ModuleName,
			Config: appconfig.WrapAny(&runtimev1alpha1.Module{
				AppName: "QoreChain",
				PreBlockers: []string{
					upgradetypes.ModuleName,
					authtypes.ModuleName,
					// cosmos/evm x/vm implements PreBlock (sets the EVM block
					// context); the runtime requires every PreBlock module to be
					// listed here.
					"evm",
				},
				BeginBlockers: []string{
					minttypes.ModuleName,
					distrtypes.ModuleName,
					protocolpooltypes.ModuleName,
					slashingtypes.ModuleName,
					evidencetypes.ModuleName,
					stakingtypes.ModuleName,
					authz.ModuleName,
					epochstypes.ModuleName,
					// IBC core implements BeginBlock (client/connection upkeep).
					"ibc",
					// ICS-20 rate limiter: hour epoch and quota resets (a no-op
					// below the v3.2.6 ibc-rate-limit switch).
					"ratelimit",
					// EVM: feemarket MUST come before evm
					"feemarket",
					"evm",
					"burn",
					"xqore",
					"inflation",
					"rlconsensus",
					"babylon",
					"rdk",
					"lightnode",
					// SVM: advance slot + record block hash for replay protection
					"svm",
				},
				EndBlockers: []string{
					govtypes.ModuleName,
					stakingtypes.ModuleName,
					feegrant.ModuleName,
					group.ModuleName,
					protocolpooltypes.ModuleName,
					"crossvm",    // Process cross-VM message queue
					"amm",        // Recompute weighted-average pool prices
					"reputation", // Update validator reputation from last commit
					"burn",
					"xqore",
					"inflation",
					"rlconsensus",
					"babylon",
					"rdk",
					"lightnode",
					"license",
					// QCB queue: deposits past their challenge window and admin
					// changes past their timelock (a no-op below the v3.2.9
					// qcb-routes switch).
					"bridge",
					// Release the delegation locks whose end has come (a
					// no-op below the v3.2.4 staking-tiers switch).
					"stakingtier",
					// Refill the fee conversion float at the prices x/amm has just
					// recomputed (a no-op below the v3.2.2 fee conversion switch).
					"gasabstraction",
					// EVM post-block processing
					"evm",
					"feemarket",
				},
				OverrideStoreKeys: []*runtimev1alpha1.StoreKeyConfig{
					{
						ModuleName: authtypes.ModuleName,
						KvStoreKey: "acc",
					},
				},
				SkipStoreKeys: []string{
					"tx",
				},
				InitGenesis: []string{
					authtypes.ModuleName,
					banktypes.ModuleName,
					distrtypes.ModuleName,
					stakingtypes.ModuleName,
					slashingtypes.ModuleName,
					govtypes.ModuleName,
					minttypes.ModuleName,
					evidencetypes.ModuleName,
					authz.ModuleName,
					feegrant.ModuleName,
					nft.ModuleName,
					group.ModuleName,
					upgradetypes.ModuleName,
					vestingtypes.ModuleName,
					circuittypes.ModuleName,
					epochstypes.ModuleName,
					protocolpooltypes.ModuleName,
					// IBC modules (before EVM — transfer needs IBC core)
					"ibc",
					"transfer",
					// v3.2.6 IBC applications. A genesis without their
					// sections (every chain started before v3.2.6) skips them.
					"ratelimit",
					"packetfowardmiddleware", // sic: PFM's module name
					"08-wasm",
					// EVM modules. feemarket first (base-fee params). evm MUST
					// init before precisebank: evm InitGenesis installs the global
					// EVM coin info (denom/decimals) that precisebank reads when
					// computing its conversion factor.
					"feemarket",
					"evm",
					"precisebank",
					"erc20",
					// CosmWasm (after IBC modules)
					"wasm",
					// QoreChain custom modules
					"pqc",
					"ai",
					"reputation",
					"qca",
					"bridge",
					"crossvm",
					"multilayer",
					"svm",
					"amm",
					"burn",
					"xqore",
					"inflation",
					"rlconsensus",
					"babylon",
					"abstractaccount",
					"fairblock",
					"gasabstraction",
					"rdk",
					"lightnode",
					"license",
					// After staking, distribution, bank, lightnode and license,
					// whose state the lock records refer to.
					"stakingtier",
					// genutil runs LAST: DeliverGenTxs executes the validator
					// gentxs through the ante handler, which reads feemarket/evm
					// params — so every module that initialises those params
					// (feemarket, evm, …) must run before genutil.
					genutiltypes.ModuleName,
				},
				ExportGenesis: []string{
					consensustypes.ModuleName,
					authtypes.ModuleName,
					protocolpooltypes.ModuleName,
					banktypes.ModuleName,
					distrtypes.ModuleName,
					stakingtypes.ModuleName,
					slashingtypes.ModuleName,
					govtypes.ModuleName,
					minttypes.ModuleName,
					genutiltypes.ModuleName,
					evidencetypes.ModuleName,
					authz.ModuleName,
					feegrant.ModuleName,
					nft.ModuleName,
					group.ModuleName,
					upgradetypes.ModuleName,
					vestingtypes.ModuleName,
					circuittypes.ModuleName,
					epochstypes.ModuleName,
					// IBC modules
					"ibc",
					"transfer",
					"ratelimit",
					"packetfowardmiddleware",
					"08-wasm",
					// EVM modules
					"feemarket",
					"precisebank",
					"evm",
					"erc20",
					// CosmWasm
					"wasm",
					// QoreChain custom modules
					"pqc",
					"ai",
					"reputation",
					"qca",
					"bridge",
					"crossvm",
					"multilayer",
					"svm",
					"amm",
					"burn",
					"xqore",
					"inflation",
					"rlconsensus",
					"babylon",
					"abstractaccount",
					"fairblock",
					"gasabstraction",
					"rdk",
					"lightnode",
					"license",
					"stakingtier",
				},
			}),
		},
		{
			Name: authtypes.ModuleName,
			Config: appconfig.WrapAny(&authmodulev1.Module{
				Bech32Prefix:             "qor",
				ModuleAccountPermissions: moduleAccPerms,
			}),
		},
		{
			Name:   vestingtypes.ModuleName,
			Config: appconfig.WrapAny(&vestingmodulev1.Module{}),
		},
		{
			Name: banktypes.ModuleName,
			Config: appconfig.WrapAny(&bankmodulev1.Module{
				BlockedModuleAccountsOverride: blockAccAddrs,
			}),
		},
		{
			Name: stakingtypes.ModuleName,
			Config: appconfig.WrapAny(&stakingmodulev1.Module{
				Bech32PrefixValidator: "qorvaloper",
				Bech32PrefixConsensus: "qorvalcons",
			}),
		},
		{
			Name:   slashingtypes.ModuleName,
			Config: appconfig.WrapAny(&slashingmodulev1.Module{}),
		},
		{
			Name: "tx",
			Config: appconfig.WrapAny(&txconfigv1.Config{
				SkipAnteHandler: true,
			}),
		},
		{
			Name:   genutiltypes.ModuleName,
			Config: appconfig.WrapAny(&genutilmodulev1.Module{}),
		},
		{
			Name:   authz.ModuleName,
			Config: appconfig.WrapAny(&authzmodulev1.Module{}),
		},
		{
			Name:   upgradetypes.ModuleName,
			Config: appconfig.WrapAny(&upgrademodulev1.Module{}),
		},
		{
			Name:   distrtypes.ModuleName,
			Config: appconfig.WrapAny(&distrmodulev1.Module{}),
		},
		{
			Name:   evidencetypes.ModuleName,
			Config: appconfig.WrapAny(&evidencemodulev1.Module{}),
		},
		{
			Name:   minttypes.ModuleName,
			Config: appconfig.WrapAny(&mintmodulev1.Module{}),
		},
		{
			Name: group.ModuleName,
			Config: appconfig.WrapAny(&groupmodulev1.Module{
				MaxExecutionPeriod: durationpb.New(time.Second * 1209600),
				MaxMetadataLen:     255,
			}),
		},
		{
			Name:   nft.ModuleName,
			Config: appconfig.WrapAny(&nftmodulev1.Module{}),
		},
		{
			Name:   feegrant.ModuleName,
			Config: appconfig.WrapAny(&feegrantmodulev1.Module{}),
		},
		{
			Name:   govtypes.ModuleName,
			Config: appconfig.WrapAny(&govmodulev1.Module{}),
		},
		{
			Name:   consensustypes.ModuleName,
			Config: appconfig.WrapAny(&consensusmodulev1.Module{}),
		},
		{
			Name:   circuittypes.ModuleName,
			Config: appconfig.WrapAny(&circuitmodulev1.Module{}),
		},
		{
			Name:   epochstypes.ModuleName,
			Config: appconfig.WrapAny(&epochsmodulev1.Module{}),
		},
		{
			Name:   protocolpooltypes.ModuleName,
			Config: appconfig.WrapAny(&protocolpoolmodulev1.Module{}),
		},
	}

	// AppConfig is the full application configuration including module wiring
	// and dependency injection supplies.
	AppConfig = depinject.Configs(appconfig.Compose(&appv1alpha1.Config{
		Modules: ModuleConfig,
	}),
		depinject.Supply(
			map[string]module.AppModuleBasic{
				genutiltypes.ModuleName: genutil.NewAppModuleBasic(genutiltypes.DefaultMessageValidator),
				govtypes.ModuleName: gov.NewAppModuleBasic(
					[]govclient.ProposalHandler{},
				),
			},
		),
		// EVM custom signer. MsgEthereumTx carries its sender as a hex address
		// and its proto declares no signer field, so the SDK signing context
		// needs the custom resolver the module ships.
		//
		// MsgConvertERC20 must NOT get one, although the module ships one too:
		// its proto DOES declare a signer field, and a depinject application
		// validates the signing context at startup (runtime.ProvideInterfaceRegistry),
		// which refuses a custom resolver for a message that already has a
		// signer field. Registering it made every binary panic at startup,
		// caught by the release build of v3.1.98 before it left the build host.
		// The conversion message is made usable the other way round: the
		// module is patched at build time to accept a bech32 sender (see
		// deps/patches/cosmos-evm/0003), which the default resolver reads.
		depinject.Provide(
			ProvideEVMCustomGetSigner,
		),
	)
)

func ProvideEVMCustomGetSigner() signing.CustomGetSigner {
	return evmvmtypes.MsgEthereumTxCustomGetSigner
}

// blockedModuleAccountsExcept returns every module account in the permission table
// except the named ones. Written as a function of the table so the blocklist can
// never again silently omit a module that exists.
func blockedModuleAccountsExcept(allow ...string) []string {
	allowed := map[string]bool{}
	for _, a := range allow {
		allowed[a] = true
	}
	out := make([]string, 0, len(moduleAccPerms))
	for _, p := range moduleAccPerms {
		if !allowed[p.Account] {
			out = append(out, p.Account)
		}
	}
	return out
}
