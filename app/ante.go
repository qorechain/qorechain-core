package app

import (
	"errors"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"

	corestoretypes "cosmossdk.io/core/store"
	errorsmod "cosmossdk.io/errors"
	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	circuitante "cosmossdk.io/x/circuit/ante"

	wasmkeeper "github.com/CosmWasm/wasmd/x/wasm/keeper"
	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
	errortypes "github.com/cosmos/cosmos-sdk/types/errors"
	signing "github.com/cosmos/cosmos-sdk/types/tx/signing"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
	authkeeper "github.com/cosmos/cosmos-sdk/x/auth/keeper"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	sdkvesting "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"

	cosmosevmante "github.com/cosmos/evm/ante"
	cosmosante "github.com/cosmos/evm/ante/cosmos"
	evmante "github.com/cosmos/evm/ante/evm"
	feemarkettypes "github.com/cosmos/evm/x/feemarket/types"
	evmtypes "github.com/cosmos/evm/x/vm/types"

	ibcante "github.com/cosmos/ibc-go/v10/modules/core/ante"
	ibckeeper "github.com/cosmos/ibc-go/v10/modules/core/keeper"

	feemarketkeeper "github.com/cosmos/evm/x/feemarket/keeper"
	evmkeeper "github.com/cosmos/evm/x/vm/keeper"

	aimod "github.com/qorechain/qorechain-core/x/ai"
	ammmod "github.com/qorechain/qorechain-core/x/amm"
	burnmod "github.com/qorechain/qorechain-core/x/burn"
	fairblockmod "github.com/qorechain/qorechain-core/x/fairblock"
	gasabstractionmod "github.com/qorechain/qorechain-core/x/gasabstraction"
	licensemod "github.com/qorechain/qorechain-core/x/license"
	pqcmod "github.com/qorechain/qorechain-core/x/pqc"
	pqctypes "github.com/qorechain/qorechain-core/x/pqc/types"
	svmmod "github.com/qorechain/qorechain-core/x/svm"
)

// HandlerOptions are the options required for constructing the QoreChain AnteHandler.
type HandlerOptions struct {
	ante.HandlerOptions

	// QoreChain keepers
	CircuitKeeper        circuitante.CircuitBreaker
	PQCKeeper            pqcmod.PQCKeeper
	PQCClient            pqcmod.PQCClient
	AIKeeper             aimod.AIKeeper
	SVMKeeper            svmmod.SVMKeeper
	SVMBankKeeper        svmmod.SVMBankKeeper
	FairBlockKeeper      fairblockmod.FairBlockKeeper
	GasAbstractionKeeper gasabstractionmod.GasAbstractionKeeper
	AMMKeeper            ammmod.AMMKeeper
	BurnKeeper           burnmod.BurnKeeper
	LicenseKeeper        licensemod.LicenseKeeper
	StakingKeeper        *stakingkeeper.Keeper
	// StakingLockMempoolCheck refuses, in CheckTx only, an undelegation or
	// redelegation of locked stake (StakingLockMempoolDecorator). Nil is off.
	StakingLockMempoolCheck func(sdk.Context, sdk.Msg) error
	// RDKMempoolCheck refuses, in CheckTx only, a zk rollup batch that
	// execution refuses after the fee (RDKZKBatchMempoolDecorator). Nil is off.
	RDKMempoolCheck func(sdk.Context, sdk.Msg) error
	// QCBEthUpdateCount counts light-client updates per block in the ante
	// (QCBEthUpdateCapDecorator, from qcb-routes). Nil is off.
	QCBEthUpdateCount func(sdk.Context, int) error
	// CrossVMMaxPayload is the crossvm max_message_size that
	// CrossVMPayloadMempoolDecorator applies in CheckTx only. Nil is off.
	CrossVMMaxPayload func(sdk.Context) uint64
	// CosmosTxGasCap reports the per-transaction gas bound of the Cosmos lane
	// and whether cosmos-tx-gas-cap is on (CosmosTxGasCapDecorator). Nil is
	// off.
	CosmosTxGasCap func(sdk.Context) (uint64, bool)
	// WasmTxToken numbers the block's transactions for the per-transaction
	// share of the block wasm budget (WasmTxTokenDecorator). Nil is off.
	WasmTxToken func(sdk.Context, sdk.Tx) sdk.Context
	// WasmUploadAllowed reports whether wasmd's upload access allows a
	// sender; the mempool guard admits that sender's upload messages
	// (WasmMempoolGuardDecorator.WithUploadPolicy). Nil keeps them refused.
	WasmUploadAllowed func(ctx sdk.Context, sender string) bool
	// ExecutingGenesis reports InitChain, where gentxs run (validator admission
	// and the min-gas-price floor exempt them). Nil falls back to height 0.
	ExecutingGenesis func(sdk.Context) bool

	// EVM keepers — the concrete AccountKeeper is needed because the EVM ante
	// interfaces require GetSequence which the SDK ante.AccountKeeper interface lacks.
	EVMAccountKeeper authkeeper.AccountKeeper
	FeeMarketKeeper  feemarketkeeper.Keeper
	EvmKeeper        *evmkeeper.Keeper
	IBCKeeper        *ibckeeper.Keeper
	MaxTxGasWanted   uint64

	// CosmWasm
	WasmKeeper            *wasmkeeper.Keeper
	WasmConfig            *wasmtypes.NodeConfig
	TXCounterStoreService corestoretypes.KVStoreService
}

// NewAnteHandler returns an AnteHandler with dual routing:
//   - EVM path: for transactions with ExtensionOptionsEthereumTx
//   - Cosmos SDK path: for standard Cosmos SDK transactions
//
// The Cosmos SDK path includes PQC verification and AI anomaly detection.
// The EVM path uses the EVMMonoDecorator which handles all EVM-specific checks.
func NewAnteHandler(options HandlerOptions) (sdk.AnteHandler, error) {
	if options.AccountKeeper == nil {
		return nil, errors.New("account keeper is required for ante builder")
	}
	if options.BankKeeper == nil {
		return nil, errors.New("bank keeper is required for ante builder")
	}
	if options.SignModeHandler == nil {
		return nil, errors.New("sign mode handler is required for ante builder")
	}
	if options.EvmKeeper == nil {
		return nil, errors.New("evm keeper is required for ante builder")
	}
	if options.IBCKeeper == nil {
		return nil, errors.New("ibc keeper is required for ante builder")
	}

	// PARAMS ARE READ PER INVOCATION, INTO LOCALS, AND NEVER SHARED.
	//
	// This used to pre-build both handler chains once and hand the decorators
	// POINTERS to two param structs that the returned handler then overwrote on
	// every call. The intent was sound, namely that governance-updated params take
	// effect immediately instead of being stale for the process lifetime, but the
	// implementation made those structs shared mutable state.
	//
	// The same ante handler instance serves the SIMULATE path, and simulation is
	// served from the gRPC, REST and JSON-RPC goroutines, which run concurrently
	// with consensus. Our validators run with the API and JSON-RPC enabled, and the
	// public endpoint answers simulation requests. So an unauthenticated
	// eth_estimateGas wrote these structs from a query context while FinalizeBlock
	// decorators read them: an unsynchronised read and write of a multi-field
	// struct, and block execution capable of validating a transaction against
	// fee-market params fetched for a different context. Divergence that depends on
	// timing and on external query traffic is the worst property a consensus bug can
	// have.
	//
	// Locals inside the closure cost an allocation per transaction and remove the
	// sharing entirely. That is the right trade: the previous version was optimising
	// away an allocation at the cost of a consensus hazard.
	return func(ctx sdk.Context, tx sdk.Tx, sim bool) (sdk.Context, error) {
		// A tx without a Fee panics on the Cosmos lane; refuse it cleanly on the
		// mempool and simulate paths, for both lanes. Block execution is unchanged.
		if err := refuseFeelessTx(ctx, tx, sim); err != nil {
			return ctx, err
		}

		evmParams := options.EvmKeeper.GetParams(ctx)
		fmParams := options.FeeMarketKeeper.GetParams(ctx)
		evmHandler := newMonoEVMAnteHandler(options, &evmParams, &fmParams)
		cosmosHandler := newCosmosAnteHandler(options, &fmParams)

		// Check for EVM extension options to route appropriately.
		txWithExtensions, ok := tx.(ante.HasExtensionOptionsTx)
		if ok {
			opts := txWithExtensions.GetExtensionOptions()
			if len(opts) > 0 {
				// There is no case for the EVM dynamic-fee option
				// (/cosmos.evm.ante.v1.ExtensionOptionDynamicFeeTx): the type is
				// not registered as a TxExtensionOptionI in this app, so the tx
				// decoder refuses it before ante runs, and a route for it was
				// dead code.
				switch typeURL := opts[0].GetTypeUrl(); typeURL {
				case "/cosmos.evm.vm.v1.ExtensionOptionsEthereumTx":
					// EVM transaction — route to mono decorator
					return evmHandler(ctx, tx, sim)
				case pqctypes.HybridSigTypeURL:
					// Cosmos SDK tx carrying a PQC hybrid signature — route to the
					// Cosmos SDK path (the hybrid verify decorator runs there).
					return cosmosHandler(ctx, tx, sim)
				case pqctypes.MultisigSigTypeURL:
					// The post-quantum multisig extension (v3.2.7) routes to
					// the Cosmos SDK path from its switch; below it, it is
					// refused exactly as any unsupported first option was.
					if multisigExtensionEnabled(ctx, options.PQCKeeper) {
						return cosmosHandler(ctx, tx, sim)
					}
					return ctx, errorsmod.Wrapf(
						errortypes.ErrUnknownExtensionOptions,
						"rejecting tx with unsupported extension option: %s", typeURL,
					)
				default:
					return ctx, errorsmod.Wrapf(
						errortypes.ErrUnknownExtensionOptions,
						"rejecting tx with unsupported extension option: %s", typeURL,
					)
				}
			}
		}

		// Standard Cosmos SDK transaction — route to Cosmos SDK path.
		switch tx.(type) {
		case sdk.Tx:
			return cosmosHandler(ctx, tx, sim)
		default:
			return ctx, errorsmod.Wrapf(errortypes.ErrUnknownRequest, "invalid transaction type: %T", tx)
		}
	}, nil
}

// newMonoEVMAnteHandler returns an AnteHandler for Ethereum transactions.
//
// This lane used to contain exactly ONE decorator, the cosmos/evm mono decorator, so
// every QoreChain gate was skipped on it. Two of those absences were not acceptable:
//
//   - THE CIRCUIT BREAKER. It is the chain's emergency brake, the thing that closed
//     the vesting door in minutes without a release. It did not cover the EVM lane at
//     all, so an exploit arriving there could not have been stopped without shipping
//     a binary. An emergency tool with a blind spot on one of three lanes is not an
//     emergency tool.
//
//   - THE POST-QUANTUM REQUIREMENT. The chain states that every account must hold an
//     ML-DSA-87 key before transacting. On this lane that was not enforced, and the
//     consequence was measured, not theoretical: an account that never registered a
//     key moved 1,940 QOR on mainnet. Since a post-quantum signature cannot travel
//     with an Ethereum transaction, the authorisation travels ahead of it as a
//     bounded window opened on the Cosmos lane. See x/pqc/ante_evm_window.go.
//
// ORDER. The window decorator runs AFTER the mono decorator, because the mono
// decorator is what verifies the Ethereum signature and establishes the sender.
// Checking a window against an unverified sender would let anyone consume someone
// else's authorisation. The circuit breaker runs FIRST, because a message type that
// has been switched off should cost nothing to reject. The replay guard follows it:
// a mempool-only check below the v3.2.2 plan height, and a refusal in block
// execution too from it (FeatureEVMUnprotectedTxRefusal).
//
// PARITY (v3.2.2). The per-sender rate limit, the
// anomaly screening and the milestone-burn transaction counter ran only on the
// Cosmos lane, so moving traffic to this lane escaped the limit and none of it
// counted toward the burn schedule. From the EVM ante parity switch they run
// here too, last, after the window decorator: the sender is verified by then and
// only a transaction that is actually admitted is screened and counted, the same
// rule as on the Cosmos lane. Their bookkeeping is off the gas meter or under the
// mono decorator's unlimited one, which the EVM resets to its own gas used, so
// receipts and gas estimates do not change. Below the switch the lane is exactly
// what it was.
func newMonoEVMAnteHandler(options HandlerOptions, evmParams *evmtypes.Params, fmParams *feemarkettypes.Params) sdk.AnteHandler {
	return sdk.ChainAnteDecorators(
		// Simulation only: EVM deadline and gas bound (simulate_limits.go).
		simulateLimitsDecorator{},
		// A contract reached through the EVM bridge counts against this
		// transaction's share of the block wasm budget.
		NewWasmTxTokenDecorator(options.WasmTxToken),
		circuitante.NewCircuitBreakerDecorator(options.CircuitKeeper),
		NewEVMReplayGuardDecorator(options.PQCKeeper),
		evmante.NewEVMMonoDecorator(
			options.EVMAccountKeeper,
			options.FeeMarketKeeper,
			options.EvmKeeper,
			options.MaxTxGasWanted,
			evmParams,
			fmParams,
		),
		// The EVM keeper lets the window decorator tell which EIP-7702
		// authorizations will take effect, so it asks for the consent of
		// exactly those authorities (v3.2.2).
		pqcmod.NewEVMWindowDecorator(options.PQCKeeper, options.EvmKeeper),
		featureGatedDecorators{
			pqc:     options.PQCKeeper,
			feature: pqctypes.FeatureEVMAnteParity,
			inner: []sdk.AnteDecorator{
				NewAIEVMAnomalyDecorator(options.AIKeeper),
				NewBurnTxCountDecorator(options.BurnKeeper),
			},
		},
	)
}

// genesisExemptDecorator wraps an ante decorator and skips it during InitChain.
// Genesis transactions (gentxs) are delivered fee-free, so fee-floor
// decorators like the min-gas-price check must not run against them.
//
// InitChain is told by executingGenesis (the application's InitChain flag),
// not by height 0 alone: with initial_height above 1 the genesis context has
// that height, and the floor refused the chain's own gentxs. Only InitChain
// behaves differently, and a chain that is already running got through its
// InitChain with every gentx passing the floor, so skipping it there replays
// identically. A nil executingGenesis falls back to height 0.
type genesisExemptDecorator struct {
	inner            sdk.AnteDecorator
	executingGenesis func(sdk.Context) bool
}

func (d genesisExemptDecorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	if ctx.BlockHeight() == 0 || (d.executingGenesis != nil && d.executingGenesis(ctx)) {
		return next(ctx, tx, simulate)
	}
	return d.inner.AnteHandle(ctx, tx, simulate, next)
}

// newCosmosAnteHandler returns an AnteHandler for standard Cosmos SDK transactions.
// This path includes:
//   - EVM message rejection (MsgEthereumTx must use extension options)
//   - AuthZ limiter (prevents EVM msgs in authz)
//   - PQC signature verification (QoreChain custom)
//   - AI anomaly detection (QoreChain custom)
//   - Standard SDK decorators
//   - IBC redundant relay check
//   - EVM gas wanted tracking
func newCosmosAnteHandler(options HandlerOptions, fmParams *feemarkettypes.Params) sdk.AnteHandler {
	return sdk.ChainAnteDecorators(
		// Numbers the transaction for its share of the block wasm budget.
		NewWasmTxTokenDecorator(options.WasmTxToken),
		// Reject MsgEthereumTx on the Cosmos SDK path — must use ExtensionOptionsEthereumTx
		cosmosante.NewRejectMessagesDecorator(),
		// Refuse MsgEthereumTx and every vesting-creation message inside authz,
		// nested to any depth. All three vesting messages convert an address that
		// does not yet exist into a vesting account, at the sender's choice of
		// target, so any one of them is the griefing primitive; naming only the
		// first left the permanent-locked and periodic forms reachable through a
		// grant. The circuit breaker also checks nested messages at the router,
		// but this is the release-independent layer and must be complete on its
		// own.
		cosmosante.NewAuthzLimiterDecorator(
			sdk.MsgTypeURL(&evmtypes.MsgEthereumTx{}),
			sdk.MsgTypeURL(&sdkvesting.MsgCreateVestingAccount{}),
			sdk.MsgTypeURL(&sdkvesting.MsgCreatePermanentLockedAccount{}),
			sdk.MsgTypeURL(&sdkvesting.MsgCreatePeriodicVestingAccount{}),
		),
		// From v3.2.3 an account's own post-quantum key messages cannot be
		// sent on its behalf through authz either.
		pqcKeyAuthzLimiter(options.PQCKeeper),
		// From v3.2.8 neither can the EVM window and EIP-7702 consent
		// messages, the abstract account management messages, the staking
		// tier early unlock, nor MsgGrant itself.
		pqcConsentAuthzLimiter(options.PQCKeeper),
		ante.NewSetUpContextDecorator(),
		// From cosmos-tx-gas-cap: a declared gas limit above the bound is
		// refused before any fee is taken.
		NewCosmosTxGasCapDecorator(options.CosmosTxGasCap),
		// Mempool-only guard: refuse CosmWasm upload/instantiate into this
		// node's mempool. CheckTx only, so block validity is unchanged and
		// this can be rolled out per-node. From v3.2.5 instantiation is
		// admitted and only upload stays refused (FeatureWasmGovernedDeploy).
		NewWasmMempoolGuardDecorator(wasmGovernedDeployFeature(options.PQCKeeper)).WithUploadPolicy(options.WasmUploadAllowed),
		// Mempool-only: refuse an undelegation or redelegation of locked stake,
		// which execution refuses with stakingtier code 13 after the fee is
		// paid. CheckTx only, no consensus change.
		NewStakingLockMempoolDecorator(options.StakingLockMempoolCheck),
		// Mempool-only: from v3.2.7 refuse a zk rollup batch whose rollup has no
		// usable verification key, which execution refuses with rdk code 21
		// after the fee is paid. CheckTx only.
		NewRDKZKBatchMempoolDecorator(options.RDKMempoolCheck),
		// Mempool-only: refuse a cross-VM call whose payload is over
		// max_message_size, which execution refuses after the fee is paid.
		// CheckTx only.
		NewCrossVMPayloadMempoolDecorator(options.CrossVMMaxPayload),
		// Mempool-only: refuse a message whose own stateless Validate()
		// (EVM window, EIP-7702 consent, abstract account execution) fails,
		// which its handler refuses after the fee is paid.
		// CheckTx only.
		NewMsgValidateMempoolDecorator(),
		// Runs here, near the front, because the decorator that expands a multisig
		// signature into event bytes sits much further down (SetPubKey) and the
		// expansion is exponential in nesting depth. A guard placed after it would
		// be checking a node that had already run out of memory. Block execution
		// is covered from the v3.2.2 plan height (FeatureMultisigSignatureBound).
		NewMultisigDepthGuardDecorator(multisigBoundFeature(options.PQCKeeper)),
		// CosmWasm decorators — limit simulation gas and track tx position
		// The limit is never nil (boundedSimulationGasLimit), so a simulation
		// never runs on an infinite meter when the block max_gas is -1.
		wasmkeeper.NewLimitSimulationGasDecorator(boundedSimulationGasLimit(options.WasmConfig)),
		// Simulation only: the simulation deadline on the gas meter the
		// simulation runs with (set just above), the EVM deadline and gas bound
		// (simulate_limits.go).
		simulateLimitsDecorator{},
		// The counter is written in delivery only; a simulation is charged
		// its gas on a discarded branch (node-local, ante_simulate_gas.go).
		simulateChargedDecorator{wasmkeeper.NewCountTXDecorator(options.TXCounterStoreService)},
		wasmkeeper.NewGasRegisterDecorator(options.WasmKeeper.GetGasRegister()),
		wasmkeeper.NewTxContractsDecorator(),
		circuitante.NewCircuitBreakerDecorator(options.CircuitKeeper),
		// Cheap validators — reject malformed txs before expensive PQC/AI work
		// The checker admits the multisig extension; below FeaturePQCMultisig
		// the gate in front of it refuses that extension with the error the
		// checker gave it before (ante_pqc_multisig.go).
		multisigExtensionGateDecorator{keeper: options.PQCKeeper},
		ante.NewExtensionOptionsDecorator(options.ExtensionOptionChecker),
		ante.NewValidateBasicDecorator(),
		ante.NewTxTimeoutHeightDecorator(),
		ante.NewValidateMemoDecorator(options.AccountKeeper),
		// Validator licensing gate: MsgCreateValidator requires an active
		// validator_operator license + >=100,000 QOR self-bond, and an operator
		// keeps its self-bond at the floor (genesis exempt). From v3.2.2 the
		// staking message server enforces the same rule on every dispatch path;
		// this copy makes CheckTx fail fast.
		NewValidatorLicenseDecorator(options.LicenseKeeper, options.StakingKeeper, options.PQCKeeper, options.ExecutingGenesis),
		// PQC signature verification — runs before standard sig verify
		NewPQCVerifyDecorator(options.PQCKeeper, options.PQCClient),
		// PQC hybrid signature verification — checks TX extension for dual Ed25519 + ML-DSA-87
		NewPQCHybridVerifyDecorator(options.PQCKeeper, options.PQCClient),
		// PQC anti-replay guard — rejects PQC-signed txs with stale/future timestamps
		NewPQCReplayGuardDecorator(),
		// AI anomaly check — runs after PQC, before standard decorators
		NewAIAnomalyDecorator(options.AIKeeper),
		// FairBlock threshold IBE check — passthrough stub in v1.2.0
		NewFairBlockDecorator(options.FairBlockKeeper),
		// SVM compute budget check — validates SVM messages are within params
		NewSVMComputeBudgetDecorator(options.SVMKeeper),
		// SVM fee deduction — charges uqor per SVM execute/deploy message
		NewSVMDeductFeeDecorator(options.SVMKeeper, options.SVMBankKeeper),
		// The fee path. A fee in the native denom (or in several denoms) runs
		// the native decorators below exactly as they always ran. From the gas
		// abstraction fees switch, a fee in one accepted non-native denom is
		// converted instead: see x/gasabstraction/fee_decorator.go.
		newFeeRouter(options, fmParams),
		ante.NewSetPubKeyDecorator(options.AccountKeeper),
		ante.NewValidateSigCountDecorator(options.AccountKeeper),
		ante.NewSigGasConsumeDecorator(options.AccountKeeper, options.SigGasConsumer),
		ante.NewSigVerificationDecorator(options.AccountKeeper, options.SignModeHandler),
		ante.NewIncrementSequenceDecorator(options.AccountKeeper),
		// Solana wire-format transactions (v3.2.9): ed25519 signatures,
		// blockhash, replay, SVM windows and the Solana fee, after the
		// carrier's own signature, fee and sequence are settled.
		NewSVMSolanaTxDecorator(options.SVMKeeper),
		// Burn module TX counter — counts transactions for milestone burn tracking
		NewBurnTxCountDecorator(options.BurnKeeper),
		// From qcb-routes (v3.2.9): Ethereum light-client updates per block,
		// counted after fee and signatures so a failing update counts too.
		featureGatedDecorators{
			pqc:     options.PQCKeeper,
			feature: pqctypes.FeatureQCBRoutes,
			inner:   []sdk.AnteDecorator{NewQCBEthUpdateCapDecorator(options.QCBEthUpdateCount)},
		},
		// failed_tx burn channel, ante half (after DeductFee): records the fee;
		// the post handler takes it back out when the messages succeed.
		// It records what DeductFee charged, so it runs the same fee checker.
		// A converted fee is recorded as the uqor the conversion paid, from
		// the converted-fee switch.
		burnmod.NewBurnFailedFeeDecorator(options.BurnKeeper, evmante.NewDynamicFeeChecker(fmParams)).
			WithConvertedFee(gasabstractionmod.ConvertedFee, func(ctx sdk.Context) bool {
				return options.PQCKeeper.ProtocolFeatureEnabled(ctx, pqctypes.FeatureBurnFailedTxConvertedFee)
			}),
		// IBC redundant relay check — prevents relayers from wasting fees
		ibcante.NewRedundantRelayDecorator(options.IBCKeeper),
		// Track cumulative gas wanted for EIP-1559 base fee calculation
		evmante.NewGasWantedDecorator(options.EvmKeeper, options.FeeMarketKeeper, fmParams),
	)
}

// newFeeRouter builds the fee path. Native lists the historical decorators in
// their historical order; it is what every transaction runs below the switch.
func newFeeRouter(options HandlerOptions, fmParams *feemarkettypes.Params) sdk.AnteDecorator {
	// The native fee checker is built from the live, per-block-refreshed
	// feemarket params (fmParams) rather than options.TxFeeChecker, which is
	// bound to stale DefaultParams (base_fee 1e9) and would ignore the
	// calibrated base_fee for cosmos-path txs.
	feeChecker := evmante.NewDynamicFeeChecker(fmParams)
	minGasPrice := cosmosante.NewMinGasPriceDecorator(fmParams)
	txSizeGas := ante.NewConsumeGasForTxSizeDecorator(options.AccountKeeper)
	return gasabstractionmod.NewFeeRouterDecorator(gasabstractionmod.FeeRouterOptions{
		Enabled: func(ctx sdk.Context) bool {
			return options.PQCKeeper.ProtocolFeatureEnabled(ctx, pqctypes.FeatureGasAbstractionFees)
		},
		Native: []sdk.AnteDecorator{
			// Use EVM fee market min gas price instead of standard min gas price.
			// Exempt during InitChain: gentxs are delivered fee-free, but the
			// min-gas-price floor would otherwise reject them.
			genesisExemptDecorator{inner: minGasPrice, executingGenesis: options.ExecutingGenesis},
			txSizeGas,
			// Gas abstraction: refuses a non-native fee this path cannot take.
			NewGasAbstractionDecorator(options.GasAbstractionKeeper),
			ante.NewDeductFeeDecorator(options.AccountKeeper, options.BankKeeper, options.FeegrantKeeper, feeChecker),
			// Simulation only: a fee-less estimate pays for the fee transfer
			// (node-local, ante_simulate_gas.go).
			simulatedFeeDeduction{accountKeeper: options.AccountKeeper, bankKeeper: options.BankKeeper, denom: BaseDenom},
		},
		Keeper:         options.GasAbstractionKeeper,
		BankKeeper:     options.BankKeeper.(gasabstractionmod.ConversionBankKeeper),
		AccountKeeper:  options.AccountKeeper,
		FeegrantKeeper: feegrantForConversion(options.FeegrantKeeper),
		Pools:          options.AMMKeeper,
		TxSizeGas:      txSizeGas,
		MinGasPrice:    minGasPrice,
		FeeChecker:     feeChecker,
		MinFeePerGas: func(ctx sdk.Context) math.LegacyDec {
			fee := fmParams.MinGasPrice
			if fee.IsNil() {
				fee = math.LegacyZeroDec()
			}
			if base := fmParams.BaseFee; !base.IsNil() && base.GT(fee) {
				fee = base
			}
			return fee
		},
		// Pool fee pricing only from constant_product pools,
		// valued at no more than the pool's quote, and a per-transaction
		// bound that fails closed.
		PoolTypePricing: func(ctx sdk.Context) bool {
			return options.PQCKeeper.ProtocolFeatureEnabled(ctx, pqctypes.FeatureGasAbstractionPoolTypePricing)
		},
	})
}

// feegrantForConversion adapts the ante's fee-grant keeper; nil stays nil.
func feegrantForConversion(k ante.FeegrantKeeper) gasabstractionmod.ConversionFeegrantKeeper {
	if k == nil {
		return nil
	}
	return k
}

// sigVerificationGasConsumerWithPQC is the signature gas consumer that handles
// both standard key types and PQC keys. It delegates to the EVM gas consumer
// for standard types (eth_secp256k1, multisig).
// PQC keys are verified separately by the PQCVerifyDecorator before this point,
// and the PQC decorator handles its own gas consumption.
func sigVerificationGasConsumerWithPQC(
	meter storetypes.GasMeter, sig signing.SignatureV2, params authtypes.Params,
) error {
	return cosmosevmante.SigVerificationGasConsumer(meter, sig, params)
}
