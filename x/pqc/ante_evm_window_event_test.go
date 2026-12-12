package pqc

import (
	"math/big"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"

	evmtypes "github.com/cosmos/evm/x/vm/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// valueTx builds a signed dynamic-fee MsgEthereumTx from the env's sponsor
// moving valueWei, with a fee cap of 1 wei over 100,000 gas.
func (e *env7702) valueTx(valueWei *big.Int) *evmtypes.MsgEthereumTx {
	e.t.Helper()
	to := common.HexToAddress("0x00000000000000000000000000000000000000ee")
	tx, err := ethtypes.SignNewTx(e.sponsor, e.signer, &ethtypes.DynamicFeeTx{
		ChainID: big.NewInt(testEVMChainID), Nonce: 0, GasTipCap: big.NewInt(0), GasFeeCap: big.NewInt(1),
		Gas: 100000, To: &to, Value: valueWei,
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

// THE EVENT REACHES THE TRANSACTION RESULT. Baseapp runs the ante handler on
// a cached context with a fresh event manager and keeps the events of the
// context the handler RETURNS; they are prepended to the result of a
// delivered transaction whether its execution then succeeds or fails. This
// runs the real keeper through the decorator the same way and reads the
// event from the returned context.
func TestEVMWindowUsedEventSurvivesTheAnteHandler(t *testing.T) {
	for _, on := range []bool{false, true} {
		features := []string{types.FeatureEVMPQCAuthorisationWindow}
		if on {
			features = append(features, types.FeatureEVMWindowUsedEvent)
		}
		e := newEnv7702(t, features...)

		// 3 uqor of value (3e12 wei) plus a fee cap of 100,000 wei, which
		// rounds up to 1 uqor: the window counts 4.
		msg := e.valueTx(big.NewInt(3_000_000_000_000))
		anteCtx, write := e.ctx.CacheContext()
		anteCtx = anteCtx.WithEventManager(sdk.NewEventManager())
		newCtx, err := NewEVMWindowDecorator(e.k, e.evm).AnteHandle(anteCtx, fakeTx{msgs: []sdk.Msg{msg}}, false,
			func(c sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { return c, nil })
		if err != nil {
			t.Fatalf("feature=%v: admitted transaction refused: %v", on, err)
		}
		write()

		var evs []sdk.Event
		for _, ev := range newCtx.EventManager().Events() {
			if ev.Type == types.EventTypeEVMWindowUsed {
				evs = append(evs, ev)
			}
		}
		if !on {
			if len(newCtx.EventManager().Events()) != 0 {
				t.Fatalf("feature off: the ante handler emitted events: %v", newCtx.EventManager().Events())
			}
			continue
		}
		if len(evs) != 1 {
			t.Fatalf("feature on: want one %s event on the returned context, got %d", types.EventTypeEVMWindowUsed, len(evs))
		}
		got := map[string]string{}
		for _, a := range evs[0].Attributes {
			got[a.Key] = a.Value
		}
		acc := accOf(e.sponsor)
		want := map[string]string{
			types.AttributeKeyAddress:          acc.String(),
			types.AttributeKeyEVMAddress:       crypto.PubkeyToAddress(e.sponsor.PublicKey).Hex(),
			types.AttributeKeyWindowOpenHeight: "0",
			types.AttributeKeyUsedTxs:          "1",
			types.AttributeKeyUsedValue:        "4",
			types.AttributeKeyTxValue:          "4",
			types.AttributeKeySource:           types.EVMWindowUsedSourceAnte,
		}
		for key, v := range want {
			if got[key] != v {
				t.Fatalf("%s = %q, want %q (event %v)", key, got[key], v, got)
			}
		}
	}
}
