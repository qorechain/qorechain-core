package types

import (
	"context"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// Native-QOR ↔ lamport unification.
//
// QoreChain has a single native asset (QOR / uqor, 6 decimals). The SVM surface
// presents balances in lamports (Solana's 9-decimal convention). We fix an exact
// ratio so a wallet's SVM balance and its x/bank balance are the SAME value:
//
//	1 QOR   = 1_000_000 uqor            (chain base, 6 decimals)
//	1 QOR   = 1_000_000_000 lamports    (SVM convention, 9 decimals)
//	1 uqor  = 1_000 lamports            (LamportsPerUqor)
//
// Sub-uqor "dust" (0..999 lamports that do not fill a whole uqor) is tracked in
// the SVM store's dust ledger and reconciled up to whole uqor on settlement, so
// no value is lost when moving between the ledgers.
const (
	// NativeDenom is the chain base denom that backs SVM lamports.
	NativeDenom = "uqor"
	// LamportsPerUqor is the fixed conversion ratio (10^9 / 10^6).
	LamportsPerUqor = 1000
)

// BankKeeper defines the x/bank methods the SVM module uses to back native
// (wallet) account balances with real QOR, so one account holds a single
// balance usable from Cosmos, EVM and SVM alike. The concrete
// bankkeeper.BaseKeeper satisfies this interface.
type BankKeeper interface {
	GetBalance(ctx context.Context, addr sdk.AccAddress, denom string) sdk.Coin
	SendCoins(ctx context.Context, from, to sdk.AccAddress, amt sdk.Coins) error
	SendCoinsFromAccountToModule(ctx context.Context, from sdk.AccAddress, module string, amt sdk.Coins) error
	SendCoinsFromModuleToAccount(ctx context.Context, module string, to sdk.AccAddress, amt sdk.Coins) error
}

// LamportsToUqorCeil is lamports in whole uqor, rounded up (v3.2.9,
// svm-solana-fee-round-up): a charge is never less than the lamports it
// stands for.
func LamportsToUqorCeil(lamports uint64) uint64 {
	q := lamports / LamportsPerUqor
	if lamports%LamportsPerUqor != 0 {
		q++
	}
	return q
}

// SolanaLamportsPerSignatureAt is the Solana base fee per signature under
// svm-solana-carrier-base-fee: the price of SolanaCarrierGasPerSignature gas
// at gasPrice (uqor per gas), in lamports, rounded up, and never below
// Solana's SolanaLamportsPerSignature. A nil, negative or zero price gives
// Solana's value.
func SolanaLamportsPerSignatureAt(gasPrice sdkmath.LegacyDec) uint64 {
	if gasPrice.IsNil() || !gasPrice.IsPositive() {
		return SolanaLamportsPerSignature
	}
	l := gasPrice.MulInt64(int64(SolanaCarrierGasPerSignature)).MulInt64(LamportsPerUqor).Ceil().TruncateInt()
	if !l.IsUint64() {
		return ^uint64(0)
	}
	if v := l.Uint64(); v > SolanaLamportsPerSignature {
		return v
	}
	return SolanaLamportsPerSignature
}

// CarrierGasPriceFunc reads the chain's fee rate (uqor per gas) at ctx: the
// larger of the fee market's min gas price and base fee, what the fee
// checker asks of a Cosmos transaction.
type CarrierGasPriceFunc func(ctx sdk.Context) sdkmath.LegacyDec
