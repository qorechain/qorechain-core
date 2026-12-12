package pqc

import (
	"testing"

	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/holiman/uint256"

	evmtypes "github.com/cosmos/evm/x/vm/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// From evm-window-usable-key the window decorator refuses a sender
// whose record holds no usable key (here classical_only), although its window
// is live; below the switch the stored record is enough, as before.
func TestEVMWindowDecoratorRequiresAUsableKey(t *testing.T) {
	for _, on := range []bool{false, true} {
		feats := append([]string{}, allOn...)
		if on {
			feats = append(feats, types.FeatureEVMWindowUsableKey)
		}
		e := newEnv7702(t, feats...)
		acc := accOf(e.sponsor)
		if err := e.k.SetPQCAccount(e.ctx, types.PQCAccountInfo{Address: acc.String(), KeyType: types.KeyTypeClassicalOnly}); err != nil {
			t.Fatal(err)
		}
		to := common.HexToAddress("0x00000000000000000000000000000000000000ee")
		tx, err := ethtypes.SignNewTx(e.sponsor, e.signer, &ethtypes.DynamicFeeTx{
			ChainID: uint256.NewInt(testEVMChainID).ToBig(), GasTipCap: uint256.NewInt(0).ToBig(), GasFeeCap: uint256.NewInt(1).ToBig(),
			Gas: 21000, To: &to,
		})
		if err != nil {
			t.Fatal(err)
		}
		msg := &evmtypes.MsgEthereumTx{}
		if err := msg.FromSignedEthereumTx(tx, e.signer); err != nil {
			t.Fatal(err)
		}
		err, _ = e.run(msg, false)
		if on && err == nil {
			t.Fatal("switch on: a classical_only record admitted an EVM transaction")
		}
		if !on && err != nil {
			t.Fatalf("switch off: refused as it was not before: %v", err)
		}
	}
}
