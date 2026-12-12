package app

import (
	"context"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	protocolpooltypes "github.com/cosmos/cosmos-sdk/x/protocolpool/types"

	crossvmtypes "github.com/qorechain/qorechain-core/x/crossvm/types"
)

// fakeSweepBank is an address-keyed balance map.
type fakeSweepBank struct{ bal map[string]sdk.Coins }

func (b *fakeSweepBank) GetAllBalances(_ context.Context, addr sdk.AccAddress) sdk.Coins {
	return b.bal[addr.String()]
}

func (b *fakeSweepBank) SendCoins(_ context.Context, from, to sdk.AccAddress, amt sdk.Coins) error {
	b.bal[from.String()] = b.bal[from.String()].Sub(amt...)
	b.bal[to.String()] = b.bal[to.String()].Add(amt...)
	return nil
}

func uqor(n int64) sdk.Coins { return sdk.NewCoins(sdk.NewInt64Coin("uqor", n)) }

var (
	escrowAddr = authtypes.NewModuleAddress(crossvmtypes.EscrowAccountName)
	poolAddr   = authtypes.NewModuleAddress(protocolpooltypes.ModuleName)
)

// An account planted at the cross-VM escrow address before
// v3.2.8 (mainnet has nothing stored there) is a module account after the
// v3.2.9 step, with its account number; the planted coins go to the
// community pool and what pending calls hold stays.
func TestPlantedEscrowConverted(t *testing.T) {
	ak, ctx := newUpgradeAccountKeeper(t)
	planted := ak.NewAccountWithAddress(ctx, escrowAddr)
	ak.SetAccount(ctx, planted)
	number := planted.GetAccountNumber()
	bank := &fakeSweepBank{bal: map[string]sdk.Coins{escrowAddr.String(): uqor(1_000_007)}}
	evm := &codeHashLog{}

	// 1,000,000 uqor of it is what pending async calls hold (escrow used
	// between v3.2.8 and v3.2.9 with the planted account in place).
	held := func(sdk.Context) sdk.Coins { return uqor(1_000_000) }
	if err := repairModuleAccountsV329(ctx, ak, evm, bank, held); err != nil {
		t.Fatal(err)
	}
	macc, ok := ak.GetAccount(ctx, escrowAddr).(sdk.ModuleAccountI)
	if !ok || macc.GetName() != crossvmtypes.EscrowAccountName || macc.GetAccountNumber() != number {
		t.Fatalf("escrow account after the step: %T %+v", ak.GetAccount(ctx, escrowAddr), ak.GetAccount(ctx, escrowAddr))
	}
	if ak.GetModuleAccount(ctx, crossvmtypes.EscrowAccountName) == nil {
		t.Fatal("module account lookup fails")
	}
	if got := bank.bal[escrowAddr.String()]; !got.Equal(uqor(1_000_000)) {
		t.Fatalf("escrow keeps %s, want what pending calls hold", got)
	}
	if got := bank.bal[poolAddr.String()]; !got.Equal(uqor(7)) {
		t.Fatalf("community pool got %s, want the planted 7 uqor", got)
	}
	if countEvents(ctx, EventTypeModuleAccountRepaired) != 1 || countEvents(ctx, EventTypeModuleAccountPlantedFundsMoved) != 1 {
		t.Fatal("events missing")
	}
	// Every other module account in the table exists too.
	for _, p := range moduleAccPerms {
		if _, ok := ak.GetAccount(ctx, authtypes.NewModuleAddress(p.Account)).(sdk.ModuleAccountI); !ok {
			t.Fatalf("%s is not a module account", p.Account)
		}
	}

	// A second run (or a chain where it is already a module account) moves
	// nothing.
	ctx = ctx.WithEventManager(sdk.NewEventManager())
	bank.bal[escrowAddr.String()] = bank.bal[escrowAddr.String()].Add(uqor(5)...)
	if err := repairModuleAccountsV329(ctx, ak, evm, bank, held); err != nil {
		t.Fatal(err)
	}
	if len(ctx.EventManager().Events()) != 0 || !bank.bal[poolAddr.String()].Equal(uqor(7)) {
		t.Fatalf("second run changed something: %v %s", ctx.EventManager().Events(), bank.bal[poolAddr.String()])
	}
}

// Nothing stored at the escrow address (mainnet today): the module account is
// created, no coins move.
func TestMissingEscrowCreated(t *testing.T) {
	ak, ctx := newUpgradeAccountKeeper(t)
	bank := &fakeSweepBank{bal: map[string]sdk.Coins{}}
	if err := repairModuleAccountsV329(ctx, ak, &codeHashLog{}, bank, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := ak.GetAccount(ctx, escrowAddr).(sdk.ModuleAccountI); !ok {
		t.Fatal("escrow module account not created")
	}
	if countEvents(ctx, EventTypeModuleAccountPlantedFundsMoved) != 0 || len(bank.bal) != 0 {
		t.Fatal("coins moved")
	}
}

// A planted account holding less than pending calls hold (cannot happen, the
// escrow only receives what it records) moves nothing; one holding nothing
// moves nothing.
func TestNoExcessNoMove(t *testing.T) {
	for _, bal := range []sdk.Coins{nil, uqor(3)} {
		ak, ctx := newUpgradeAccountKeeper(t)
		ak.SetAccount(ctx, ak.NewAccountWithAddress(ctx, escrowAddr))
		bank := &fakeSweepBank{bal: map[string]sdk.Coins{escrowAddr.String(): bal}}
		held := func(sdk.Context) sdk.Coins { return uqor(10) }
		if err := repairModuleAccountsV329(ctx, ak, &codeHashLog{}, bank, held); err != nil {
			t.Fatal(err)
		}
		if !bank.bal[poolAddr.String()].IsZero() {
			t.Fatalf("balance %s: moved %s", bal, bank.bal[poolAddr.String()])
		}
	}
}

// A planted account at another module address keeps its coins with the
// module (the v3.2.2 rule): only the escrow is swept.
func TestOtherModuleKeepsCoins(t *testing.T) {
	ak, ctx := newUpgradeAccountKeeper(t)
	lightnode := authtypes.NewModuleAddress("lightnode")
	ak.SetAccount(ctx, ak.NewAccountWithAddress(ctx, lightnode))
	bank := &fakeSweepBank{bal: map[string]sdk.Coins{lightnode.String(): uqor(9)}}
	if err := repairModuleAccountsV329(ctx, ak, &codeHashLog{}, bank, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := ak.GetAccount(ctx, lightnode).(sdk.ModuleAccountI); !ok {
		t.Fatal("lightnode not converted")
	}
	if !bank.bal[lightnode.String()].Equal(uqor(9)) || !bank.bal[poolAddr.String()].IsZero() {
		t.Fatalf("balances %v", bank.bal)
	}
}
