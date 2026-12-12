//go:build full

package app

// Every interface assertion on a keeper
// that falls back silently when the method is missing, checked against the
// keepers the real application builds. Each must hold, or the security
// behaviour behind it is silently absent. Kept as a permanent regression test
// ; the four bridge bank
// probes are also resolved at startup (the bridge adapter panics without
// them) and the wiring setters panic in the full build.

import (
	"context"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	rlkeeper "github.com/qorechain/qorechain-core/x/rlconsensus/keeper"

	bridgetypes "github.com/qorechain/qorechain-core/x/bridge/types"
	pqckeeper "github.com/qorechain/qorechain-core/x/pqc/keeper"
	pqctypes "github.com/qorechain/qorechain-core/x/pqc/types"
	svmtypes "github.com/qorechain/qorechain-core/x/svm/types"
	wasmfilter "github.com/qorechain/qorechain-core/x/wasmfilter"
)

func TestKeeperAssertionInventory(t *testing.T) {
	app, _ := newAdmissionTestApp(t)
	type row struct {
		site string
		ok   bool
	}
	var bank any = app.BankKeeper
	var pqcK any = app.PQCKeeper
	var svmK any = app.SVMKeeper
	var burnK any = app.BurnKeeper
	var rdkK any = app.RDKKeeper
	var xvmK any = app.CrossVMKeeper
	var rlK any = app.RLConsensusKeeper
	var bridgeK any = app.BridgeKeeper
	var budget any = app.wasmBlockBudget()
	is := func(v any, f func(any) bool) bool { return f(v) }
	rows := []row{
		// app/
		{"app/ante_qcb_ethlc.go:53 BridgeKeeper.(qcbEthUpdateCounter)", is(bridgeK, func(v any) bool { _, ok := v.(qcbEthUpdateCounter); return ok })},
		{"app/app.go:880 BridgeKeeper.SetCommunityPoolFunder", is(bridgeK, func(v any) bool {
			_, ok := v.(interface {
				SetCommunityPoolFunder(bridgetypes.CommunityPoolFunder)
			})
			return ok
		})},
		{"app/ante_rdk_mempool.go:81 RDKKeeper.(rdkMempoolChecker)", is(rdkK, func(v any) bool { _, ok := v.(rdkMempoolChecker); return ok })},
		{"app/qcb_wiring.go wireQCBModuleAccounts BridgeKeeper.SetModuleAccounts", is(bridgeK, func(v any) bool { _, ok := v.(qcbModuleAccountsSetter); return ok })},
		{"app/app.go:722 SVMKeeper.CustodyInflowRestriction", is(svmK, func(v any) bool {
			_, ok := v.(interface {
				CustodyInflowRestriction() banktypes.SendRestrictionFn
			})
			return ok
		})},
		{"app/deps_gates.go:97 BurnKeeper.RecordAMMProtocolFee", is(burnK, func(v any) bool {
			_, ok := v.(interface {
				RecordAMMProtocolFee(ctx sdk.Context, amount sdkmath.Int) error
			})
			return ok
		})},
		{"app/deps_gates_modules.go:33 PQCKeeper.SetAccountReader", is(pqcK, func(v any) bool {
			_, ok := v.(interface {
				SetAccountReader(pqckeeper.AccountPubKeyReader)
			})
			return ok
		})},
		{"app/deps_gates_rdk_v328modes.go:31 PQCKeeper.(kemKeyReader)", is(pqcK, func(v any) bool { _, ok := v.(kemKeyReader); return ok })},
		{"app/deps_gates_v328_ammrlai.go:41 RLConsensusKeeper.Inner", is(rlK, func(v any) bool { _, ok := v.(interface{ Inner() *rlkeeper.Keeper }); return ok })},
		{"app/upgrade_v3_2_9_qsr.go:61 CrossVMKeeper.(escrowHeldReader)", is(xvmK, func(v any) bool { _, ok := v.(escrowHeldReader); return ok })},
		{"app/upgrade_v3_2_8_xvmauthz.go:18 CrossVMKeeper.(crossvmQueueOnBehalfMarker)", is(xvmK, func(v any) bool { _, ok := v.(crossvmQueueOnBehalfMarker); return ok })},
		{"app/upgrade_v3_2_3_econ.go:26 BurnKeeper.(strandedReserveCorrector)", is(burnK, func(v any) bool { _, ok := v.(strandedReserveCorrector); return ok })},
		{"app/upgrade_v3_2_3_rdk.go:23 RDKKeeper.(rdkEscrowBackfiller)", is(rdkK, func(v any) bool { _, ok := v.(rdkEscrowBackfiller); return ok })},
		{"app/upgrade_v3_2_5_rdk.go:21 RDKKeeper.(rdkFinalizeCursorSeeder)", is(rdkK, func(v any) bool { _, ok := v.(rdkFinalizeCursorSeeder); return ok })},
		{"app/upgrade_v3_2_8.go:69 RDKKeeper.(rdkRetentionClamper)", is(rdkK, func(v any) bool { _, ok := v.(rdkRetentionClamper); return ok })},
		{"app/upgrade_v3_2_8.go:94 SVMKeeper.(svmBytecodeMigrator)", is(svmK, func(v any) bool { _, ok := v.(svmBytecodeMigrator); return ok })},
		{"app/upgrade_v3_2_8.go:119 SVMKeeper.(svmZeroLamportReporter)", is(svmK, func(v any) bool { _, ok := v.(svmZeroLamportReporter); return ok })},
		{"app/upgrade_v3_2_8.go:224 SVMKeeper.(svmCustodyLiabilityInit)", is(svmK, func(v any) bool { _, ok := v.(svmCustodyLiabilityInit); return ok })},
		// x/ (the dynamic value each keeper holds is the app keeper named)
		{"x/pqc/ante_evm_window.go:174 PQCKeeper.GetEVMLimits (EVM gas cap)", is(pqcK, func(v any) bool {
			_, ok := v.(interface {
				GetEVMLimits(ctx sdk.Context) pqctypes.EVMLimits
			})
			return ok
		})},
		{"x/pqc/ante_evm_window.go:204 PQCKeeper.EVMLaneKey", is(pqcK, func(v any) bool {
			_, ok := v.(interface {
				EVMLaneKey(ctx sdk.Context, address string) bool
			})
			return ok
		})},
		{"x/svm/ante.go:102 SVMKeeper.ProtocolFeatureEnabled", is(svmK, func(v any) bool {
			_, ok := v.(interface {
				ProtocolFeatureEnabled(ctx sdk.Context, name string) bool
			})
			return ok
		})},
		{"x/svm/ante.go:211 SVMKeeper.(solanaAdmitter)", is(svmK, func(v any) bool {
			_, ok := v.(interface {
				AdmitSolanaTxFee(ctx sdk.Context, relayer sdk.AccAddress, raw []byte) (sdkmath.Int, error)
				CheckSolanaCarrierFee(ctx sdk.Context, carrierFee sdk.Coins, solanaPaid sdkmath.Int) error
			})
			return ok
		})},
		{"x/svm/keeper/solana_tx.go:70 PQCKeeper.(solanaWindowKeeper)", is(pqcK, func(v any) bool {
			_, ok := v.(interface {
				GetSVMWindowByPubkey(ctx sdk.Context, pubkey [32]byte) (sdk.AccAddress, pqctypes.SVMAuthWindow, bool)
				ChargeSVMWindowTx(ctx sdk.Context, addr sdk.AccAddress, fee sdkmath.Int, solanaSig string) error
				ChargeSVMWindowValue(ctx sdk.Context, addr sdk.AccAddress, outflow sdkmath.Int, solanaSig string) error
			})
			return ok
		})},
		{"x/amm/keeper/gates.go:82 BankKeeper.IsSendEnabledCoins", is(bank, func(v any) bool {
			_, ok := v.(interface {
				IsSendEnabledCoins(ctx context.Context, coins ...sdk.Coin) error
			})
			return ok
		})},
		{"x/bridge/keeper/qcb_inbound.go:481 BankKeeper.BlockedAddr", is(bank, func(v any) bool { _, ok := v.(interface{ BlockedAddr(sdk.AccAddress) bool }); return ok })},
		{"x/bridge/keeper/qcb_inbound.go:458 BankKeeper.SetDenomMetaData", is(bank, func(v any) bool {
			_, ok := v.(interface {
				SetDenomMetaData(ctx context.Context, md banktypes.Metadata)
			})
			return ok
		})},
		{"x/bridge/keeper/qcb_admin.go:162, qcb_store.go:401 BankKeeper.GetSupply", is(bank, func(v any) bool {
			_, ok := v.(interface {
				GetSupply(ctx context.Context, denom string) sdk.Coin
			})
			return ok
		})},
		{"x/bridge/keeper/qcb_outbound.go:419 BankKeeper.SendCoinsFromModuleToModule", is(bank, func(v any) bool {
			_, ok := v.(interface {
				SendCoinsFromModuleToModule(ctx context.Context, a, b string, amt sdk.Coins) error
			})
			return ok
		})},
		// node-local SVM RPC (cmd/qorechaind/cmd/start_svmrpc_full.go:87 hands it app.SVMKeeper)
		{"x/svm/rpc/handlers_tx.go:91 SVMKeeper.(relayedValueGuardKeeper)", is(svmK, func(v any) bool {
			_, ok := v.(interface {
				RelayedValueGuard(ctx sdk.Context, canonical [32]byte, metas []svmtypes.AccountMeta) func(scheme string, pubkey []byte) error
			})
			return ok
		})},
		{"x/svm/rpc/handlers_tx.go:111 SVMKeeper.(relayedSeedLockKeeper)", is(svmK, func(v any) bool {
			_, ok := v.(interface {
				RelayedSeedLock(ctx sdk.Context, programID [32]byte, ix []byte, metas []svmtypes.AccountMeta, canonical [32]byte, result *svmtypes.ExecutionResult) error
			})
			return ok
		})},
		{"x/svm/rpc/handlers_tx.go:327 SVMKeeper.(relayedSignBytesKeeper)", is(svmK, func(v any) bool {
			_, ok := v.(interface {
				RelayedSignBytes(ctx sdk.Context, programID [32]byte, accounts []svmtypes.AccountMeta, data, recentBlockhash []byte) []byte
			})
			return ok
		})},
		{"x/svm/rpc/handlers_tx.go:67 SVMKeeper.(authReplayKeeper)", is(svmK, func(v any) bool {
			_, ok := v.(interface {
				IsAuthDigestConsumed(ctx sdk.Context, digest []byte) bool
				ConsumeAuthDigest(ctx sdk.Context, digest []byte)
			})
			return ok
		})},
		{"x/svm/rpc/handlers.go:97,165 SVMKeeper.SolanaKeyActsAs", is(svmK, func(v any) bool {
			_, ok := v.(interface {
				SolanaKeyActsAs(ctx sdk.Context, key [32]byte) ([32]byte, bool)
			})
			return ok
		})},
		{"x/wasmfilter/msg_server.go:126 budget.(UploadFitter)", is(budget, func(v any) bool { _, ok := v.(wasmfilter.UploadFitter); return ok })},
		{"x/wasmfilter/msg_server.go:138 budget.(UploadCharger)", is(budget, func(v any) bool { _, ok := v.(wasmfilter.UploadCharger); return ok })},
	}
	for _, r := range rows {
		if r.ok {
			t.Logf("SATISFIED  %s (%T / %T / %T)", r.site, pqcK, svmK, bridgeK)
		} else {
			t.Errorf("MISSING    %s", r.site)
		}
	}
	// The concrete keeper the bridge took from x/pqc at construction is a
	// copy; check that nothing the bridge needs is set on the PQC adapter
	// after that copy (only SetAccountReader is, query path only).
	t.Logf("pqc %T svm %T burn %T rdk %T xvm %T rl %T bridge %T bank %T", pqcK, svmK, burnK, rdkK, xvmK, rlK, bridgeK, bank)
}
