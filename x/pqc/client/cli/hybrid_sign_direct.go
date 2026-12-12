package cli

import (
	"fmt"

	"github.com/cosmos/cosmos-sdk/client"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	signing "github.com/cosmos/cosmos-sdk/types/tx/signing"

	qpqc "github.com/qorechain/qorechain-pqc/go"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// HybridSignDirect builds a fully signed transaction carrying msgs from one
// account held in clientCtx.Keyring under keyName, with the post-quantum
// hybrid extension (ML-DSA-87, pqcSk) and the classical DIRECT signature over
// the final body. It is the non-interactive core of `tx pqc cosign` for
// programs that submit transactions themselves (the SVM JSON-RPC relayer).
// signBytesVersion is 1 or 2 (see SignBytesVersionForApplied). Nothing is
// broadcast.
func HybridSignDirect(clientCtx client.Context, keyName string, msgs []sdk.Msg, fee sdk.Coins, gasLimit,
	accNum, seq uint64, signBytesVersion int, pqcSk []byte) ([]byte, error) {
	return HybridSignDirectMemo(clientCtx, keyName, msgs, "", fee, gasLimit, accNum, seq, signBytesVersion, pqcSk)
}

// HybridSignDirectMemo is HybridSignDirect with a memo in the body. An empty
// memo encodes exactly as HybridSignDirect always has. The relayer uses a
// short memo only to give a carrier it must place again different bytes from
// a copy the consensus engine's cache still remembers (both signatures are
// deterministic, so the same carrier at the same sequence would otherwise be
// refused as already seen).
func HybridSignDirectMemo(clientCtx client.Context, keyName string, msgs []sdk.Msg, memo string, fee sdk.Coins, gasLimit,
	accNum, seq uint64, signBytesVersion int, pqcSk []byte) ([]byte, error) {
	return HybridSignDirectTimeout(clientCtx, keyName, msgs, memo, 0, fee, gasLimit, accNum, seq, signBytesVersion, pqcSk)
}

// HybridSignDirectTimeout is HybridSignDirectMemo with the body's
// timeout_height (0: none; a zero timeout encodes exactly as
// HybridSignDirectMemo always has). The SDK's TxTimeoutHeightDecorator
// refuses the transaction in every block above timeoutHeight, before its fee
// is taken, and every mempool's recheck evicts it then. The SVM relayer
// bounds a measured carrier's life with it: the
// measurement's margin covers a bounded number of slots of blockhash age.
// timeout_height is part of B0, so both signatures cover it.
func HybridSignDirectTimeout(clientCtx client.Context, keyName string, msgs []sdk.Msg, memo string, timeoutHeight uint64,
	fee sdk.Coins, gasLimit, accNum, seq uint64, signBytesVersion int, pqcSk []byte) ([]byte, error) {
	rec, err := clientCtx.Keyring.Key(keyName)
	if err != nil {
		return nil, err
	}
	pub, err := rec.GetPubKey()
	if err != nil {
		return nil, err
	}
	anys := make([]*codectypes.Any, len(msgs))
	for i, m := range msgs {
		if anys[i], err = codectypes.NewAnyWithValue(m); err != nil {
			return nil, err
		}
	}
	pubAny, err := codectypes.NewAnyWithValue(pub)
	if err != nil {
		return nil, err
	}
	authInfo := &txtypes.AuthInfo{
		SignerInfos: []*txtypes.SignerInfo{{
			PublicKey: pubAny,
			ModeInfo:  &txtypes.ModeInfo{Sum: &txtypes.ModeInfo_Single_{Single: &txtypes.ModeInfo_Single{Mode: signing.SignMode_SIGN_MODE_DIRECT}}},
			Sequence:  seq,
		}},
		Fee: &txtypes.Fee{Amount: fee, GasLimit: gasLimit},
	}
	authInfoBytes, err := authInfo.Marshal()
	if err != nil {
		return nil, err
	}
	b0, err := (&txtypes.TxBody{Messages: anys, Memo: memo, TimeoutHeight: timeoutHeight}).Marshal()
	if err != nil {
		return nil, err
	}
	signBytes := types.HybridSignBytes(clientCtx.ChainID, b0, authInfoBytes)
	if signBytesVersion == 1 {
		signBytes = types.HybridSignBytesLegacy(b0, authInfoBytes)
	}
	pqcSig, err := qpqc.MLDSA87.Sign(pqcSk, signBytes)
	if err != nil {
		return nil, fmt.Errorf("post-quantum sign: %w", err)
	}
	extVal, err := (&types.PQCHybridSignature{AlgorithmID: types.AlgorithmDilithium5, PQCSignature: pqcSig}).Marshal()
	if err != nil {
		return nil, err
	}
	body, err := (&txtypes.TxBody{
		Messages:         anys,
		Memo:             memo,
		TimeoutHeight:    timeoutHeight,
		ExtensionOptions: []*codectypes.Any{{TypeUrl: types.HybridSigTypeURL, Value: extVal}},
	}).Marshal()
	if err != nil {
		return nil, err
	}
	doc, err := (&txtypes.SignDoc{BodyBytes: body, AuthInfoBytes: authInfoBytes, ChainId: clientCtx.ChainID, AccountNumber: accNum}).Marshal()
	if err != nil {
		return nil, err
	}
	sig, _, err := clientCtx.Keyring.Sign(keyName, doc, signing.SignMode_SIGN_MODE_DIRECT)
	if err != nil {
		return nil, fmt.Errorf("classical sign: %w", err)
	}
	return (&txtypes.TxRaw{BodyBytes: body, AuthInfoBytes: authInfoBytes, Signatures: [][]byte{sig}}).Marshal()
}

// LoadPQCPrivKey reads a key written by `tx pqc gen-key` or `recover-key`
// from <home>/pqc/<name>.dilithium.
func LoadPQCPrivKey(home, name string) ([]byte, error) { return loadPQCPrivKey(home, name) }
