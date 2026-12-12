package keeper

import (
	"math/big"
	"strings"
	"testing"

	sdkmath "cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// fakeCode is the EVM module as the keeper sees it.
type fakeCode struct {
	code    map[common.Address][]byte
	nonce   map[common.Address]uint64
	deleted []common.Address
}

func newFakeCode() *fakeCode {
	return &fakeCode{code: map[common.Address][]byte{}, nonce: map[common.Address]uint64{}}
}
func (f *fakeCode) GetCodeHash(_ sdk.Context, a common.Address) common.Hash {
	if len(f.code[a]) == 0 {
		return common.Hash{}
	}
	return common.BytesToHash(a.Bytes())
}
func (f *fakeCode) GetCode(_ sdk.Context, h common.Hash) []byte {
	return f.code[common.BytesToAddress(h.Bytes())]
}
func (f *fakeCode) DeleteCodeHash(_ sdk.Context, a common.Address) {
	delete(f.code, a)
	f.deleted = append(f.deleted, a)
}
func (f *fakeCode) GetNonce(_ sdk.Context, a common.Address) uint64 { return f.nonce[a] }

func enable(t *testing.T, ctx sdk.Context, k Keeper, names ...string) {
	t.Helper()
	for _, n := range names {
		if err := k.EnableProtocolFeature(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
}

func register(t *testing.T, ctx sdk.Context, k Keeper, addr sdk.AccAddress) {
	t.Helper()
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: addr.String(), PublicKey: []byte{1}}); err != nil {
		t.Fatal(err)
	}
}

const delegateHex = "0x63c0c19a282a1B52b07dD5a65b58948A07DAE32B"

// Below the plan height the new messages do nothing and refuse: a block below
// it must execute as the binary that produced it did.
func TestAuthorizeEVMDelegationWaitsForTheFeature(t *testing.T) {
	ctx, k := setupKeeper(t)
	addr := windowAddr()
	register(t, ctx, k, addr)
	s := NewMsgServer(k)

	if _, err := s.AuthorizeEVMDelegation(ctx, &types.MsgAuthorizeEVMDelegation{Sender: addr.String(), Delegate: delegateHex, Blocks: 10}); err == nil {
		t.Fatal("consent recorded below the feature")
	}
	if _, err := s.ClearEVMDelegation(ctx, &types.MsgClearEVMDelegation{Sender: addr.String()}); err == nil {
		t.Fatal("clear executed below the feature")
	}
	if _, found := k.GetEVMDelegationConsent(ctx, addr); found {
		t.Fatal("a consent was stored")
	}
}

func TestAuthorizeEVMDelegationRecordsAndReplaces(t *testing.T) {
	ctx, k := setupKeeper(t)
	enable(t, ctx, k, types.FeatureEVM7702AuthorityConsent)
	addr := windowAddr()
	s := NewMsgServer(k)

	msg := &types.MsgAuthorizeEVMDelegation{Sender: addr.String(), Delegate: delegateHex, Blocks: 10}
	if _, err := s.AuthorizeEVMDelegation(ctx, msg); err == nil || !strings.Contains(err.Error(), "post-quantum key") {
		t.Fatalf("account without a post-quantum key: %v", err)
	}
	register(t, ctx, k, addr)

	for _, bad := range []*types.MsgAuthorizeEVMDelegation{
		{Sender: addr.String(), Delegate: "63c0c19a282a1B52b07dD5a65b58948A07DAE32B", Blocks: 10},
		{Sender: addr.String(), Delegate: "0x1234", Blocks: 10},
		{Sender: addr.String(), Delegate: delegateHex, Blocks: 0},
		{Sender: addr.String(), Delegate: delegateHex, Blocks: types.MaxEVMDelegationConsentBlocks + 1},
	} {
		if _, err := s.AuthorizeEVMDelegation(ctx, bad); err == nil {
			t.Fatalf("invalid request admitted: %+v", bad)
		}
	}

	res, err := s.AuthorizeEVMDelegation(ctx, msg)
	if err != nil || res.ExpiryHeight != 11 {
		t.Fatalf("consent: res=%+v err=%v", res, err)
	}
	c, _ := k.GetEVMDelegationConsent(ctx, addr)
	if c.Delegate != strings.ToLower(delegateHex) || c.GrantedHeight != 1 || c.ExpiryHeight != 11 {
		t.Fatalf("stored consent %+v", c)
	}

	// A new consent replaces the old one.
	if _, err := s.AuthorizeEVMDelegation(ctx, &types.MsgAuthorizeEVMDelegation{
		Sender: addr.String(), Delegate: "0x0000000000000000000000000000000000000000", Blocks: 5,
	}); err != nil {
		t.Fatal(err)
	}
	c, _ = k.GetEVMDelegationConsent(ctx, addr)
	if !c.Matches(common.Address{}) || c.ExpiryHeight != 6 {
		t.Fatalf("replaced consent %+v", c)
	}
}

func TestConsumeEVMDelegationConsent(t *testing.T) {
	ctx, k := setupKeeper(t)
	addr := windowAddr()
	delegate := common.HexToAddress(delegateHex)
	set := func(expiry uint64) {
		if err := k.SetEVMDelegationConsent(ctx, addr, types.EVMDelegationConsent{Delegate: strings.ToLower(delegateHex), ExpiryHeight: expiry}); err != nil {
			t.Fatal(err)
		}
	}

	if err := k.ConsumeEVMDelegationConsent(ctx, addr, delegate); !types.ErrNoEVMDelegationConsent.Is(err) {
		t.Fatalf("no consent: %v", err)
	}
	set(0) // the block is 1
	if err := k.ConsumeEVMDelegationConsent(ctx, addr, delegate); err == nil {
		t.Fatal("expired consent accepted")
	}
	set(1)
	if err := k.ConsumeEVMDelegationConsent(ctx, addr, common.Address{}); err == nil {
		t.Fatal("consent to another delegate accepted")
	}
	if err := k.ConsumeEVMDelegationConsent(ctx, addr, delegate); err != nil {
		t.Fatalf("matching consent refused: %v", err)
	}
	if err := k.ConsumeEVMDelegationConsent(ctx, addr, delegate); err == nil {
		t.Fatal("a consent was used twice")
	}
}

// One revocation ends both authorisations, from the plan height. Below it a
// close must cost exactly what it did: the consent delete is not executed.
func TestCloseEVMWindowRevokesConsentFromTheFeature(t *testing.T) {
	addr := windowAddr()
	closeGas := func(featureOn bool) (uint64, bool) {
		ctx, k := setupKeeper(t)
		register(t, ctx, k, addr)
		if featureOn {
			enable(t, ctx, k, types.FeatureEVM7702AuthorityConsent)
		}
		if err := k.SetEVMDelegationConsent(ctx, addr, types.EVMDelegationConsent{Delegate: strings.ToLower(delegateHex), ExpiryHeight: 9}); err != nil {
			t.Fatal(err)
		}
		gctx := ctx.WithGasMeter(storetypes.NewGasMeter(1_000_000))
		if _, err := NewMsgServer(k).CloseEVMWindow(gctx, &types.MsgCloseEVMWindow{Sender: addr.String()}); err != nil {
			t.Fatal(err)
		}
		_, left := k.GetEVMDelegationConsent(ctx, addr)
		return gctx.GasMeter().GasConsumed(), left
	}
	historical := func() uint64 {
		ctx, k := setupKeeper(t)
		gctx := ctx.WithGasMeter(storetypes.NewGasMeter(1_000_000))
		k.DeleteEVMWindow(gctx, addr) // what the handler did before v3.2.2
		return gctx.GasMeter().GasConsumed()
	}()

	offGas, offLeft := closeGas(false)
	if !offLeft || offGas != historical {
		t.Fatalf("feature off: consent left=%v gas=%d want %d", offLeft, offGas, historical)
	}
	onGas, onLeft := closeGas(true)
	if onLeft || onGas <= offGas {
		t.Fatalf("feature on: consent left=%v gas=%d", onLeft, onGas)
	}
}

func TestClearEVMDelegation(t *testing.T) {
	ctx, k := setupKeeper(t)
	enable(t, ctx, k, types.FeatureEVM7702AuthorityConsent)
	addr := windowAddr()
	evmAddr := common.BytesToAddress(addr)
	s := NewMsgServer(k)
	msg := &types.MsgClearEVMDelegation{Sender: addr.String()}

	register(t, ctx, k, addr)
	if _, err := s.ClearEVMDelegation(ctx, msg); err == nil {
		t.Fatal("clear without the EVM module wired")
	}
	code := newFakeCode()
	k.SetEVMCodeKeeper(code)
	if _, err := s.ClearEVMDelegation(ctx, msg); err == nil {
		t.Fatal("clear of an account without a delegation")
	}
	code.code[evmAddr] = ethtypes.AddressToDelegation(common.HexToAddress(delegateHex))
	if err := k.SetEVMDelegationConsent(ctx, addr, types.EVMDelegationConsent{Delegate: strings.ToLower(delegateHex), ExpiryHeight: 9}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClearEVMDelegation(ctx, msg); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if len(code.deleted) != 1 || code.deleted[0] != evmAddr {
		t.Fatalf("designator not removed: %v", code.deleted)
	}
	if _, found := k.GetEVMDelegationConsent(ctx, addr); found {
		t.Fatal("the pending consent survived the clear")
	}

	// A contract's code is not a delegation and is never removed.
	code.code[evmAddr] = []byte{0x60, 0x00}
	if _, err := s.ClearEVMDelegation(ctx, msg); err == nil {
		t.Fatal("contract code cleared")
	}

	other := sdk.AccAddress([]byte("an-account-without-k"))
	code.code[common.BytesToAddress(other)] = ethtypes.AddressToDelegation(common.HexToAddress(delegateHex))
	if _, err := s.ClearEVMDelegation(ctx, &types.MsgClearEVMDelegation{Sender: other.String()}); err == nil {
		t.Fatal("clear from an account without a post-quantum key")
	}
}

func TestQueryEVMDelegationConsent(t *testing.T) {
	ctx, k := setupKeeper(t)
	addr := windowAddr()
	evmAddr := common.BytesToAddress(addr)
	code := newFakeCode()
	code.code[evmAddr] = ethtypes.AddressToDelegation(common.HexToAddress(delegateHex))
	code.nonce[evmAddr] = 12
	k.SetEVMCodeKeeper(code)
	if err := k.SetEVMDelegationConsent(ctx, addr, types.EVMDelegationConsent{Delegate: "0x0000000000000000000000000000000000000000", GrantedHeight: 1, ExpiryHeight: 5}); err != nil {
		t.Fatal(err)
	}
	q := NewQueryServer(k)
	for _, a := range []string{addr.String(), evmAddr.Hex()} {
		res, err := q.EVMDelegationConsent(ctx, &types.QueryEVMDelegationConsentRequest{Address: a})
		if err != nil || !res.Found || !res.Live || res.ExpiryHeight != 5 || res.Nonce != 12 ||
			res.CurrentDelegate != strings.ToLower(delegateHex) {
			t.Fatalf("query %s: %+v %v", a, res, err)
		}
	}
	if _, err := q.EVMDelegationConsent(ctx, &types.QueryEVMDelegationConsentRequest{Address: "nope"}); err == nil {
		t.Fatal("invalid address accepted")
	}
}

// Live authorisations survive an export and import.
func TestGenesisCarriesEVMAuthorisations(t *testing.T) {
	ctx, k := setupKeeper(t)
	addr := windowAddr()
	openWindow(t, ctx, k, addr, 50, 3, 100)
	c := types.EVMDelegationConsent{Delegate: strings.ToLower(delegateHex), GrantedHeight: 1, ExpiryHeight: 9}
	if err := k.SetEVMDelegationConsent(ctx, addr, c); err != nil {
		t.Fatal(err)
	}
	gs := k.ExportGenesis(ctx)
	if len(gs.EVMWindows) != 1 || len(gs.EVMDelegationConsents) != 1 {
		t.Fatalf("export: %d windows, %d consents", len(gs.EVMWindows), len(gs.EVMDelegationConsents))
	}
	if err := gs.Validate(); err != nil {
		t.Fatal(err)
	}

	ctx2, k2 := setupKeeper(t)
	k2.InitGenesis(ctx2, *gs)
	w, found := k2.GetEVMWindow(ctx2, addr)
	c2, cfound := k2.GetEVMDelegationConsent(ctx2, addr)
	if !found || w.MaxTxs != 3 || !cfound || c2 != c {
		t.Fatalf("import: window %+v (%v), consent %+v (%v)", w, found, c2, cfound)
	}

	// A genesis without any keeps the field absent, as before.
	ctx3, k3 := setupKeeper(t)
	if gs3 := k3.ExportGenesis(ctx3); gs3.EVMWindows != nil || gs3.EVMDelegationConsents != nil {
		t.Fatal("an empty store exported authorisations")
	}
}

// ---- Delegated-actor settlement ----

func wei(uqor int64) *big.Int {
	return new(big.Int).Mul(big.NewInt(uqor), big.NewInt(1_000_000_000_000))
}

func TestSettleDelegatedActorAgainstItsOwnWindow(t *testing.T) {
	ctx, k := setupKeeper(t)
	sender := sdk.AccAddress([]byte("the-relayer-account0"))
	victim := windowAddr()

	actor := EVMActor{Address: victim, Delegated: true, Acted: true, StartWei: wei(100), EndWei: wei(70)}
	if _, err := k.SettleEVMActors(ctx, sender, false, big.NewInt(0), []EVMActor{actor}); err == nil ||
		!strings.Contains(err.Error(), "no registered post-quantum key") {
		t.Fatalf("actor without a key: %v", err)
	}
	register(t, ctx, k, victim)
	if _, err := k.SettleEVMActors(ctx, sender, false, big.NewInt(0), []EVMActor{actor}); err == nil ||
		!strings.Contains(err.Error(), "has no window covering") {
		t.Fatalf("actor without a window: %v", err)
	}
	openWindow(t, ctx, k, victim, 100, 2, 29)
	if _, err := k.SettleEVMActors(ctx, sender, false, big.NewInt(0), []EVMActor{actor}); err == nil {
		t.Fatal("a window too small for the outflow admitted it")
	}
	openWindow(t, ctx, k, victim, 100, 2, 30)
	apply, err := k.SettleEVMActors(ctx, sender, false, big.NewInt(0), []EVMActor{actor})
	if err != nil {
		t.Fatalf("covered action refused: %v", err)
	}
	if w, _ := k.GetEVMWindow(ctx, victim); w.UsedTxs != 0 {
		t.Fatal("the settlement wrote before it was applied")
	}
	gctx := ctx.WithGasMeter(storetypes.NewGasMeter(1_000_000))
	if err := apply(gctx); err != nil {
		t.Fatal(err)
	}
	if gctx.GasMeter().GasConsumed() != 0 {
		t.Fatal("the settlement charged gas")
	}
	if w, _ := k.GetEVMWindow(ctx, victim); w.UsedTxs != 1 || !w.UsedValue.Equal(sdkmath.NewInt(30)) {
		t.Fatalf("window after settlement %+v", w)
	}

	// An action with no value still takes a transaction; a receive-only
	// touch takes nothing; an account that is not delegated is not settled.
	apply, err = k.SettleEVMActors(ctx, sender, false, big.NewInt(0), []EVMActor{
		{Address: victim, Delegated: true, Acted: true, StartWei: wei(70), EndWei: wei(70)},
		{Address: sdk.AccAddress([]byte("another-delegated-ac")), Delegated: true, Acted: false, StartWei: wei(1), EndWei: wei(5)},
		{Address: sdk.AccAddress([]byte("a-plain-account-xxxx")), Delegated: false, Acted: false, StartWei: wei(9), EndWei: wei(1)},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = apply(ctx)
	if w, _ := k.GetEVMWindow(ctx, victim); w.UsedTxs != 2 || !w.UsedValue.Equal(sdkmath.NewInt(30)) {
		t.Fatalf("value-free action: %+v", w)
	}
	// The window is now out of transactions.
	if _, err := k.SettleEVMActors(ctx, sender, false, big.NewInt(0), []EVMActor{
		{Address: victim, Delegated: true, Acted: true, StartWei: wei(70), EndWei: wei(70)},
	}); err == nil {
		t.Fatal("an exhausted window admitted an action")
	}
}

// The sender's extra outflow is checked against value only: the ante handler
// already counted the transaction, so a one-transaction window must still admit
// it, and the count is not touched.
func TestSettleSenderExtraOutflowIsValueOnly(t *testing.T) {
	ctx, k := setupKeeper(t)
	sender := windowAddr()
	register(t, ctx, k, sender)
	openWindow(t, ctx, k, sender, 100, 1, 50)
	w, _ := k.GetEVMWindow(ctx, sender)
	w.UsedTxs = 1 // the ante handler's charge
	w.UsedValue = sdkmath.NewInt(10)
	_ = k.SetEVMWindow(ctx, sender, w)

	self := EVMActor{Address: sender, Delegated: true, Acted: true, StartWei: wei(100), EndWei: wei(55)}
	// Declared 5; lost 45: 40 extra, 10 used of 50.
	apply, err := k.SettleEVMActors(ctx, sender, false, wei(5), []EVMActor{self})
	if err != nil {
		t.Fatalf("extra outflow within the window refused: %v", err)
	}
	_ = apply(ctx)
	if w, _ := k.GetEVMWindow(ctx, sender); w.UsedTxs != 1 || !w.UsedValue.Equal(sdkmath.NewInt(50)) {
		t.Fatalf("sender window %+v", w)
	}
	if _, err := k.SettleEVMActors(ctx, sender, false, wei(5), []EVMActor{self}); err == nil ||
		!strings.Contains(err.Error(), "beyond the value it declared") {
		t.Fatalf("extra outflow beyond the window: %v", err)
	}
	// A preauthorised (module-internal) sender is not settled at all, and a
	// sender that lost exactly what it declared is not charged.
	if _, err := k.SettleEVMActors(ctx, sender, true, big.NewInt(0), []EVMActor{self}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.SettleEVMActors(ctx, sender, false, wei(45), []EVMActor{self}); err != nil {
		t.Fatal(err)
	}
	// Rounding is upward: one wei beyond the declared value is one uqor.
	openWindow(t, ctx, k, sender, 100, 1, 0)
	w, _ = k.GetEVMWindow(ctx, sender)
	w.MaxValue = sdkmath.ZeroInt()
	_ = k.SetEVMWindow(ctx, sender, w)
	if _, err := k.SettleEVMActors(ctx, sender, false, big.NewInt(0), []EVMActor{
		{Address: sender, StartWei: big.NewInt(1), EndWei: big.NewInt(0)},
	}); err == nil {
		t.Fatal("a sub-uqor extra outflow was not charged")
	}
}
