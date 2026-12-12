package app

import (
	"cosmossdk.io/log"
	storetypes "cosmossdk.io/store/types"

	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"

	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"

	ammmod "github.com/qorechain/qorechain-core/x/amm"
	burnmod "github.com/qorechain/qorechain-core/x/burn"
	gasabstractionmod "github.com/qorechain/qorechain-core/x/gasabstraction"
	inflationmod "github.com/qorechain/qorechain-core/x/inflation"
	licensemod "github.com/qorechain/qorechain-core/x/license"
	lightnodemod "github.com/qorechain/qorechain-core/x/lightnode"
	pqcmod "github.com/qorechain/qorechain-core/x/pqc"
	stakingtiermod "github.com/qorechain/qorechain-core/x/stakingtier"
)

// The modules whose implementation is part of this repository are the same in
// every build.
func init() {
	// PQC factories — use real FFI-backed implementations
	NewPQCClient = func() pqcmod.PQCClient {
		return pqcmod.RealNewPQCClient()
	}
	PQCLibraryInfo = pqcmod.RealPQCLibraryInfo
	NativeLibraryChecks = func() []NativeLibCheck {
		c := NativeLibCheck{Name: "libqorepqc"}
		c.Path, c.Version, c.Loaded, c.Expected, c.Commit, c.Err = pqcmod.LibraryCheck()
		return []NativeLibCheck{c}
	}
	NewPQCKeeper = func(cdc codec.Codec, storeKey storetypes.StoreKey, client pqcmod.PQCClient, logger log.Logger) pqcmod.PQCKeeper {
		return pqcmod.RealNewPQCKeeper(cdc, storeKey, client, logger)
	}
	NewPQCAppModule = func(keeper pqcmod.PQCKeeper) module.AppModule {
		return pqcmod.RealNewAppModule(keeper)
	}
	NewPQCModuleBasic = func() module.AppModuleBasic {
		return pqcmod.AppModuleBasic{}
	}
	NewPQCVerifyDecorator = func(keeper pqcmod.PQCKeeper, client pqcmod.PQCClient) sdk.AnteDecorator {
		return pqcmod.RealNewPQCVerifyDecorator(keeper, client)
	}
	NewPQCHybridVerifyDecorator = func(keeper pqcmod.PQCKeeper, client pqcmod.PQCClient) sdk.AnteDecorator {
		return pqcmod.RealNewPQCHybridVerifyDecorator(keeper, client)
	}
	NewPQCReplayGuardDecorator = func() sdk.AnteDecorator {
		return pqcmod.DefaultPQCReplayGuard()
	}

	// Burn factories — use real burn keeper
	NewBurnKeeper = func(cdc codec.Codec, storeKey storetypes.StoreKey, bk bankkeeper.BaseKeeper, dl burnmod.DistributionLiability, authority string, logger log.Logger) burnmod.BurnKeeper {
		return burnmod.RealNewBurnKeeper(cdc, storeKey, bk, dl, authority, logger)
	}
	NewBurnAppModule = func(keeper burnmod.BurnKeeper) module.AppModule {
		return burnmod.RealNewAppModule(keeper)
	}
	NewBurnModuleBasic = func() module.AppModuleBasic {
		return burnmod.AppModuleBasic{}
	}
	NewBurnTxCountDecorator = func(keeper burnmod.BurnKeeper) sdk.AnteDecorator {
		return burnmod.NewBurnTxCountDecorator(keeper)
	}

	// Inflation factories — use real inflation keeper
	NewInflationKeeper = func(cdc codec.Codec, storeKey storetypes.StoreKey, bk bankkeeper.BaseKeeper, logger log.Logger) inflationmod.InflationKeeper {
		return inflationmod.RealNewInflationKeeper(cdc, storeKey, bk, logger)
	}
	NewInflationAppModule = func(keeper inflationmod.InflationKeeper) module.AppModule {
		return inflationmod.RealNewAppModule(keeper)
	}
	NewInflationModuleBasic = func() module.AppModuleBasic {
		return inflationmod.AppModuleBasic{}
	}

	// GasAbstraction factories — use real IBC token fee keeper
	NewGasAbstractionKeeper = func(cdc codec.Codec, storeKey storetypes.StoreKey, logger log.Logger) gasabstractionmod.GasAbstractionKeeper {
		return gasabstractionmod.RealNewGasAbstractionKeeper(cdc, storeKey, logger)
	}
	NewGasAbstractionAppModule = func(keeper gasabstractionmod.GasAbstractionKeeper) module.AppModule {
		return gasabstractionmod.RealNewAppModule(keeper)
	}
	NewGasAbstractionModuleBasic = func() module.AppModuleBasic {
		return gasabstractionmod.AppModuleBasic{}
	}
	NewGasAbstractionDecorator = func(keeper gasabstractionmod.GasAbstractionKeeper) sdk.AnteDecorator {
		return gasabstractionmod.NewGasAbstractionDecorator(keeper)
	}

	// LightNode factories — use real light node keeper (v2.0.0)
	NewLightNodeKeeper = func(cdc codec.Codec, storeKey storetypes.StoreKey, bankKeeper bankkeeper.BaseKeeper, stakingKeeper *stakingkeeper.Keeper, licenseKeeper licensemod.LicenseKeeper, logger log.Logger) lightnodemod.LightNodeKeeper {
		return lightnodemod.RealNewLightNodeKeeper(cdc, storeKey, bankKeeper, stakingKeeper, licenseKeeper, logger)
	}
	NewLightNodeAppModule = func(keeper lightnodemod.LightNodeKeeper) module.AppModule {
		return lightnodemod.RealNewAppModule(keeper)
	}
	NewLightNodeModuleBasic = func() module.AppModuleBasic {
		return lightnodemod.AppModuleBasic{}
	}

	// AMM factories — use real AMM keeper (v3.0.0)
	NewAMMKeeper = func(cdc codec.Codec, storeKey storetypes.StoreKey, bankKeeper bankkeeper.BaseKeeper, logger log.Logger) ammmod.AMMKeeper {
		return ammmod.RealNewAMMKeeper(cdc, storeKey, bankKeeper, logger)
	}
	NewAMMAppModule = func(keeper ammmod.AMMKeeper) module.AppModule {
		return ammmod.RealNewAMMAppModule(keeper)
	}
	NewAMMModuleBasic = func() module.AppModuleBasic {
		return ammmod.AppModuleBasic{}
	}

	// StakingTier factories: the real keeper (v3.2.4), over the x/inflation
	// store it shares under the "stakingtier/" prefix.
	NewStakingTierKeeper = func(storeKey storetypes.StoreKey, bankKeeper bankkeeper.BaseKeeper, stakingKeeper *stakingkeeper.Keeper,
		lightNodeKeeper lightnodemod.LightNodeKeeper, licenseKeeper licensemod.LicenseKeeper, burnKeeper burnmod.BurnKeeper,
		logger log.Logger) stakingtiermod.StakingTierKeeper {
		return stakingtiermod.RealNewStakingTierKeeper(storeKey, bankKeeper, stakingKeeper, lightNodeKeeper, licenseKeeper, burnKeeper, logger)
	}
	NewStakingTierAppModule = func(keeper stakingtiermod.StakingTierKeeper) module.AppModule {
		return stakingtiermod.RealNewAppModule(keeper)
	}
	NewStakingTierModuleBasic = func() module.AppModuleBasic {
		return stakingtiermod.AppModuleBasic{}
	}
}
