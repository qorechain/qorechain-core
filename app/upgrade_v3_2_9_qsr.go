package app

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	protocolpooltypes "github.com/cosmos/cosmos-sdk/x/protocolpool/types"

	crossvmtypes "github.com/qorechain/qorechain-core/x/crossvm/types"
)

// EventTypeModuleAccountPlantedFundsMoved is emitted when the v3.2.9 step
// moves the coins planted at the cross-VM escrow address to the community
// pool.
const EventTypeModuleAccountPlantedFundsMoved = "module_account_planted_funds_moved"

// escrowSweepBank is the part of the bank keeper the v3.2.9 step uses.
type escrowSweepBank interface {
	GetAllBalances(ctx context.Context, addr sdk.AccAddress) sdk.Coins
	SendCoins(ctx context.Context, fromAddr, toAddr sdk.AccAddress, amt sdk.Coins) error
}

// escrowHeldReader is implemented by the full cross-VM keeper: what pending
// async calls hold in the escrow account.
type escrowHeldReader interface {
	EscrowHeld(ctx sdk.Context) sdk.Coins
}

// upgradeV3_2_9ModuleAccounts makes every module account in the permission
// table exist as a module account.
//
// The v3.2.2 step did this for the table as it was then. Module accounts
// added since are created lazily, the first time their module asks for one,
// and until then nothing is stored at the address. crossvm_async_escrow
// (v3.2.8) is one: on mainnet nothing is stored at its address, and before the
// v3.2.8 binary it was neither a blocked address nor covered by the EVM
// module-account guard, so anyone could plant an ordinary account there
// with a bank send or an EVM value transfer. The escrow keeps working with
// such an account (every move is an address-to-address send), but the auth
// module-account queries fail on it and any later step that asks the auth
// keeper for that module account would halt the chain. Running
// materialiseModuleAccounts again over today's table creates what is missing
// and converts a planted account in place (same account number; any key-less
// account, vesting included). Idempotent: on the public testnet, where every
// module account exists, it changes nothing.
//
// WHAT HAPPENS TO PLANTED COINS. Bank balances are keyed by address, so the
// conversion leaves them where they are, now held by the module, as v3.2.2
// did. Nobody holds a key for a module address, so no one can show they are
// owed them. For every module but the escrow they stay with the module. The
// escrow is different: its balance is meant to be exactly what pending async
// calls hold, and its conservation check compares the two, so whatever a
// converted escrow account holds above that is moved to the community pool,
// the destination the escrow already uses for coins with no owner (a forfeit),
// with a module_account_planted_funds_moved event. What pending calls hold is
// never touched. A module account that was already a module account is never
// swept.
func (app *QoreChainApp) upgradeV3_2_9ModuleAccounts(ctx sdk.Context) error {
	var held func(sdk.Context) sdk.Coins
	if r, ok := app.CrossVMKeeper.(escrowHeldReader); ok {
		held = r.EscrowHeld
	}
	return repairModuleAccountsV329(ctx, app.AccountKeeper, app.EVMKeeper, app.BankKeeper, held)
}

// repairModuleAccountsV329 is upgradeV3_2_9ModuleAccounts over its inputs.
// held may be nil (a build without the cross-VM keeper, where no async call
// can hold anything).
func repairModuleAccountsV329(ctx sdk.Context, ak moduleAccountStore, evm evmCodeHashStore,
	bank escrowSweepBank, held func(sdk.Context) sdk.Coins,
) error {
	escrow := authtypes.NewModuleAddress(crossvmtypes.EscrowAccountName)
	plantedEscrow := false
	if acc := ak.GetAccount(ctx, escrow); acc != nil {
		_, isModule := acc.(sdk.ModuleAccountI)
		plantedEscrow = !isModule
	}

	if err := materialiseModuleAccounts(ctx, ak, evm, moduleAccountNames(moduleAccPerms)); err != nil {
		return err
	}
	if !plantedEscrow {
		return nil
	}

	var owed sdk.Coins
	if held != nil {
		owed = held(ctx)
	}
	var excess sdk.Coins
	for _, c := range bank.GetAllBalances(ctx, escrow) {
		if amt := c.Amount.Sub(owed.AmountOf(c.Denom)); amt.IsPositive() {
			excess = excess.Add(sdk.NewCoin(c.Denom, amt))
		}
	}
	if excess.IsZero() {
		return nil
	}
	pool := authtypes.NewModuleAddress(protocolpooltypes.ModuleName)
	if err := bank.SendCoins(ctx, escrow, pool, excess); err != nil {
		return err
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent(EventTypeModuleAccountPlantedFundsMoved,
		sdk.NewAttribute("module", crossvmtypes.EscrowAccountName),
		sdk.NewAttribute("address", escrow.String()),
		sdk.NewAttribute("amount", excess.String()),
		sdk.NewAttribute("to", pool.String()),
	))
	return nil
}
