package pqc

import (
	"crypto/ecdsa"
	"math/big"
	"testing"

	sdkmath "cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"

	evmtypes "github.com/cosmos/evm/x/vm/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

var (
	scopeToken = common.HexToAddress("0x2222222222222222222222222222222222222222")
	scopeEOA   = common.HexToAddress("0x3333333333333333333333333333333333333333")
	scopeOther = common.HexToAddress("0x4444444444444444444444444444444444444444")
	// transfer(address,uint256) with an arbitrary recipient and amount.
	erc20Transfer = common.FromHex("0xa9059cbb" +
		"0000000000000000000000004444444444444444444444444444444444444444" +
		"00000000000000000000000000000000000000000000d3c21bcecceda1000000")
)

// dynTx builds a signed EIP-1559 MsgEthereumTx; to nil is contract creation.
func (e *env7702) dynTx(from *ecdsa.PrivateKey, to *common.Address, data []byte) *evmtypes.MsgEthereumTx {
	e.t.Helper()
	tx, err := ethtypes.SignNewTx(from, e.signer, &ethtypes.DynamicFeeTx{
		ChainID: big.NewInt(testEVMChainID), Nonce: 0, GasTipCap: big.NewInt(0), GasFeeCap: big.NewInt(1),
		Gas: 100000, To: to, Value: big.NewInt(0), Data: data,
	})
	if err != nil {
		e.t.Fatal(err)
	}
	msg := &evmtypes.MsgEthereumTx{}
	if err := msg.FromSignedEthereumTx(tx, e.signer); err != nil {
		e.t.Fatal(err)
	}
	return msg
}

func (e *env7702) scopeWindow(key *ecdsa.PrivateKey, native bool, targets ...string) {
	e.t.Helper()
	if err := e.k.SetEVMWindow(e.ctx, accOf(key), types.EVMAuthWindow{
		ExpiryHeight: 1000, MaxTxs: 100, MaxValue: sdkmath.NewInt(1_000_000_000_000), UsedValue: sdkmath.ZeroInt(),
		NativeOnly: native, AllowedTargets: types.NormalizeEVMWindowTargets(targets),
	}); err != nil {
		e.t.Fatal(err)
	}
}

func addrPtr(a common.Address) *common.Address { return &a }

// The value bound counts native QOR only, so inside a
// live window an ERC-20 transfer or approval carries value zero and used to
// pass on its fee alone. A native_only window refuses it, and refuses it before
// the window is charged.
func TestNativeOnlyWindowRefusesTokenMovement(t *testing.T) {
	e := newEnv7702(t, types.FeatureEVMPQCAuthorisationWindow, types.FeatureEVMPQCWindowTargets)
	e.evm.code[scopeToken] = []byte{0x60, 0x00}
	e.scopeWindow(e.sponsor, true)

	approve := append(common.FromHex("0x095ea7b3"), erc20Transfer[4:]...)
	for name, msg := range map[string]*evmtypes.MsgEthereumTx{
		"erc20 transfer":         e.dynTx(e.sponsor, addrPtr(scopeToken), erc20Transfer),
		"erc20 approve":          e.dynTx(e.sponsor, addrPtr(scopeToken), approve),
		"calldata to an EOA":     e.dynTx(e.sponsor, addrPtr(scopeEOA), []byte{1}),
		"plain call to contract": e.dynTx(e.sponsor, addrPtr(scopeToken), nil),
		"contract creation":      e.dynTx(e.sponsor, nil, []byte{0x60, 0x00}),
	} {
		if err, _ := e.run(msg, false); err == nil || !types.ErrEVMWindowExhausted.Is(err) {
			t.Fatalf("%s: native_only window admitted it: %v", name, err)
		}
	}
	other, _ := crypto.GenerateKey()
	if err, _ := e.run(e.type4(e.sponsor, e.tuple(other, testEVMChainID, delegateA, 0)), false); err == nil ||
		!types.ErrEVMWindowExhausted.Is(err) {
		t.Fatal("a type-4 transaction was admitted by a native_only window")
	}
	if w, _ := e.k.GetEVMWindow(e.ctx, accOf(e.sponsor)); w.UsedTxs != 0 {
		t.Fatalf("refused transactions charged the window: %+v", w)
	}

	if err, _ := e.run(e.dynTx(e.sponsor, addrPtr(scopeEOA), nil), false); err != nil {
		t.Fatalf("a plain QOR transfer to an EOA was refused: %v", err)
	}
	if w, _ := e.k.GetEVMWindow(e.ctx, accOf(e.sponsor)); w.UsedTxs != 1 {
		t.Fatalf("the admitted transfer was not charged: %+v", w)
	}
}

// allowed_targets admits only listed recipients, and never contract creation.
func TestAllowedTargetsWindowRefusesOtherRecipients(t *testing.T) {
	e := newEnv7702(t, types.FeatureEVMPQCAuthorisationWindow, types.FeatureEVMPQCWindowTargets)
	e.scopeWindow(e.sponsor, false, scopeToken.Hex())

	if err, _ := e.run(e.dynTx(e.sponsor, addrPtr(scopeToken), erc20Transfer), false); err != nil {
		t.Fatalf("a call to a listed target was refused: %v", err)
	}
	if err, _ := e.run(e.dynTx(e.sponsor, addrPtr(scopeOther), erc20Transfer), false); err == nil {
		t.Fatal("a call to an unlisted target was admitted")
	}
	if err, _ := e.run(e.dynTx(e.sponsor, nil, []byte{0x60, 0x00}), false); err == nil {
		t.Fatal("contract creation was admitted by an allow-list window")
	}
}

// Gate off: the scope is not looked at, whatever the stored window says, so
// blocks below the v3.2.3 height replay as they were produced.
func TestWindowScopeIgnoredBelowTheFeature(t *testing.T) {
	e := newEnv7702(t, types.FeatureEVMPQCAuthorisationWindow)
	e.evm.code[scopeToken] = []byte{0x60, 0x00}
	e.scopeWindow(e.sponsor, true, scopeOther.Hex())
	if err, _ := e.run(e.dynTx(e.sponsor, addrPtr(scopeToken), erc20Transfer), false); err != nil {
		t.Fatalf("feature off: the window scope was enforced: %v", err)
	}
}

// A window without a scope admits what it always did and costs the same gas
// with the feature on as with it off.
func TestUnscopedWindowUnchangedByTheFeature(t *testing.T) {
	gasWith := func(features ...string) storetypes.Gas {
		e := newEnv7702(t, features...)
		e.evm.code[scopeToken] = []byte{0x60, 0x00}
		e.ctx = e.ctx.WithGasMeter(storetypes.NewGasMeter(10_000_000))
		if err, _ := e.run(e.dynTx(e.sponsor, addrPtr(scopeToken), erc20Transfer), false); err != nil {
			t.Fatalf("features %v: unscoped window refused a token transfer: %v", features, err)
		}
		return e.ctx.GasMeter().GasConsumed()
	}
	off := gasWith(types.FeatureEVMPQCAuthorisationWindow)
	on := gasWith(types.FeatureEVMPQCAuthorisationWindow, types.FeatureEVMPQCWindowTargets)
	if off == 0 || on != off {
		t.Fatalf("the scope check charged gas to an unscoped window: off=%d on=%d", off, on)
	}
}
