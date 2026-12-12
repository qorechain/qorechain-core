package pqc

import (
	"fmt"
	"strconv"

	sdk "github.com/cosmos/cosmos-sdk/types"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
	"github.com/cosmos/gogoproto/proto"
	gogoany "github.com/cosmos/gogoproto/types/any"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// The ante half of the post-quantum multisig (v3.2.7, FeaturePQCMultisig).
// Nothing in this file runs below the switch: the hybrid and verify
// decorators reach it only when the feature is on.
//
// The order is what keeps a transaction cheap to refuse:
//  1. extractMultisigSignature applies the stateless bound before any state
//     is read: one extension, at most MaxPQCMultisigMembers signatures of the
//     exact size, a bitmap no longer than the largest set needs, no
//     signature twice. An oversized or malformed extension costs a decode.
//  2. verifyMultisig checks the bitmap against the registered set and the
//     threshold, then charges keeper.PQCVerifyGas for every attached
//     signature, and only then reads the members' current keys and the
//     account and verifies. A transaction whose gas limit cannot pay for
//     its signatures runs out of gas before the first verification.

// multisigExt is the transaction's PQCMultisigSignature, if it carries one.
type multisigExt struct {
	sig     types.PQCMultisigSignature
	present bool
}

// extractMultisigSignature reads and bounds the multisig extension. Only the
// critical extension options are read: non-critical ones are not signed.
func extractMultisigSignature(tx sdk.Tx) (multisigExt, error) {
	extTx, ok := tx.(ante.HasExtensionOptionsTx)
	if !ok {
		return multisigExt{}, nil
	}
	var found *gogoany.Any
	for _, opt := range extTx.GetExtensionOptions() {
		if opt.GetTypeUrl() != types.MultisigSigTypeURL {
			continue
		}
		if found != nil {
			return multisigExt{}, types.ErrMalformedMultisigSig.Wrap("a transaction carries at most one PQC multisig extension")
		}
		found = opt
	}
	if found == nil {
		return multisigExt{}, nil
	}
	// The value is bounded by the transaction size, and the bound below is
	// applied before anything else looks at it.
	if len(found.GetValue()) > maxMultisigExtensionBytes {
		return multisigExt{}, types.ErrMalformedMultisigSig.Wrapf("extension is %d bytes, more than the %d the largest set needs",
			len(found.GetValue()), maxMultisigExtensionBytes)
	}
	var sig types.PQCMultisigSignature
	if err := sig.Unmarshal(found.GetValue()); err != nil {
		return multisigExt{}, types.ErrMalformedMultisigSig.Wrapf("decode: %v", err)
	}
	if err := sig.ValidateStateless(); err != nil {
		return multisigExt{}, err
	}
	return multisigExt{sig: sig, present: true}, nil
}

// maxMultisigExtensionBytes is the encoded size of the largest valid
// extension (16 signatures of 4,627 bytes, a 2-byte bitmap, the algorithm),
// rounded up. Anything longer is refused before it is decoded.
const maxMultisigExtensionBytes = types.MaxPQCMultisigMembers*(4627+4) + 64

// multisigSigner is the signer of a transaction that holds a member set.
type multisigSigner struct {
	addr sdk.AccAddress
	info types.PQCMultisigInfo
}

// lookupMultisig returns the signer's member set. It is consulted only for a
// signer without a single-signer key, so the gas of every keyed account's
// transaction is unchanged by the switch.
func (d PQCHybridVerifyDecorator) lookupMultisig(ctx sdk.Context, signer []byte) (multisigSigner, bool) {
	addr := sdk.AccAddress(signer)
	info, found := d.pqcKeeper.GetPQCMultisig(ctx, addr)
	return multisigSigner{addr: addr, info: info}, found
}

// verifyMultisig judges a multisig signer. In simulation the signatures are
// not verified (HI-07), but everything delivery charges is charged.
func (d PQCHybridVerifyDecorator) verifyMultisig(ctx sdk.Context, ms multisigSigner, ext multisigExt, simulate bool) error {
	addr := ms.addr.String()
	if !ext.present {
		return types.ErrMultisigSigRequired.Wrapf(
			"account %s holds a post-quantum multisig member set; every transaction it signs needs at least %d member signatures in a PQCMultisigSignature extension",
			addr, ms.info.Threshold)
	}
	if ext.sig.AlgorithmID != ms.info.AlgorithmID {
		return types.ErrMalformedMultisigSig.Wrapf("extension algorithm %s does not match the registered set's %s",
			ext.sig.AlgorithmID, ms.info.AlgorithmID)
	}
	members, err := ext.sig.Signers(len(ms.info.Members))
	if err != nil {
		return err
	}
	if len(members) < int(ms.info.Threshold) {
		return types.ErrMultisigThreshold.Wrapf("%d of %d members signed for %s, the threshold is %d",
			len(members), len(ms.info.Members), addr, ms.info.Threshold)
	}

	// Every verification is paid for before the first one runs, at the
	// price the single-signer path pays for its one (PQCHybridVerifyGas,
	// from the calibration switch PQCVerifyGasCalibrated).
	ctx.GasMeter().ConsumeGas(d.pqcKeeper.PQCVerifyGas(ctx)*uint64(len(members)), "pqc multisig member signature verification")

	// Each signing member is checked against the key its own account holds
	// now: a member that rotated signs with its new key, and its old key no
	// longer counts. The reads are on the meter, as the single-signer path's
	// read of its own key is.
	keys := make([][]byte, len(members))
	seenKey := make(map[string]int, len(members))
	for j, idx := range members {
		key, ok := d.pqcKeeper.MemberKey(ctx, ms.info.Members[idx])
		if !ok {
			return types.ErrMultisigMemberKey.Wrapf("member %d (%s) of %s holds no usable %s key",
				idx, ms.info.Members[idx], addr, types.MultisigAlgorithm)
		}
		if prev, dup := seenKey[string(key)]; dup {
			return types.ErrMultisigMembersMismatch.Wrapf("members %d and %d of %s hold the same key; one holder cannot count twice",
				prev, idx, addr)
		}
		seenKey[string(key)] = idx
		keys[j] = key
	}

	accNum, seq, err := d.pqcKeeper.AccountNumberSequence(ctx, ms.addr)
	if err != nil {
		return types.ErrMultisigSigInvalid.Wrapf("cannot read the account of %s: %v", addr, err)
	}

	if simulate {
		chargeAsDelivered(ctx, d.pqcKeeper.IncrementHybridVerifications)
		return nil
	}

	signBytes, err := multisigSignBytes(ctx, accNum, seq, ms.addr)
	if err != nil {
		return types.ErrMultisigSigInvalid.Wrapf("cannot derive the multisig sign bytes: %v", err)
	}
	for j, idx := range members {
		ok, err := d.ffiClient.Verify(ms.info.AlgorithmID, keys[j], signBytes, ext.sig.Signatures[j])
		if err != nil {
			return types.ErrMultisigSigInvalid.Wrapf("member %d of %s: %v", idx, addr, err)
		}
		if !ok {
			return types.ErrMultisigSigInvalid.Wrapf("member %d of %s: signature does not verify", idx, addr)
		}
	}

	d.pqcKeeper.IncrementHybridVerifications(ctx)
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"pqc_multisig_verify",
		sdk.NewAttribute("address", addr),
		sdk.NewAttribute("signers", strconv.Itoa(len(members))),
		sdk.NewAttribute("threshold", strconv.FormatUint(uint64(ms.info.Threshold), 10)),
		sdk.NewAttribute("version", strconv.FormatUint(ms.info.Version, 10)),
		sdk.NewAttribute("status", "verified"),
	))
	return nil
}

// multisigSignBytes derives types.MultisigSignBytes for the transaction on
// ctx: the body without either PQC extension, the auth info without its
// signer infos, and the account's number and sequence as the chain holds them.
func multisigSignBytes(ctx sdk.Context, accNum, seq uint64, addr sdk.AccAddress) ([]byte, error) {
	txBytes := ctx.TxBytes()
	if len(txBytes) == 0 {
		return nil, fmt.Errorf("no tx bytes on context")
	}
	var raw txtypes.TxRaw
	if err := raw.Unmarshal(txBytes); err != nil {
		return nil, fmt.Errorf("decode TxRaw: %w", err)
	}
	b0, err := BodyBytesWithoutPQCExts(raw.BodyBytes)
	if err != nil {
		return nil, err
	}
	a0, err := AuthInfoBytesWithoutSigners(raw.AuthInfoBytes)
	if err != nil {
		return nil, err
	}
	return types.MultisigSignBytes(ctx.ChainID(), accNum, seq, addr, b0, a0), nil
}

// BodyBytesWithoutPQCExts is the B0 of the multisig sign-bytes: the TxBody
// re-serialised with both PQC extension options removed and every other field
// kept in order. Exported for the client, which must build the same bytes.
func BodyBytesWithoutPQCExts(bodyBytes []byte) ([]byte, error) {
	var body txtypes.TxBody
	if err := proto.Unmarshal(bodyBytes, &body); err != nil {
		return nil, fmt.Errorf("cannot decode tx body: %w", err)
	}
	return types.MultisigBodyB0(&body)
}

// AuthInfoBytesWithoutSigners is the A0 of the multisig sign-bytes: the
// AuthInfo re-serialised without its signer infos.
func AuthInfoBytesWithoutSigners(authInfoBytes []byte) ([]byte, error) {
	var auth txtypes.AuthInfo
	if err := proto.Unmarshal(authInfoBytes, &auth); err != nil {
		return nil, fmt.Errorf("cannot decode auth info: %w", err)
	}
	return types.MultisigAuthInfoA0(&auth)
}

// txIsMultisigRegistrationOnly reports whether every message registers a
// member set: the bootstrap a keyless multisig account may send on its
// classical signature alone, as a single key's first registration may.
func txIsMultisigRegistrationOnly(tx sdk.Tx) bool {
	msgs := tx.GetMsgs()
	if len(msgs) == 0 {
		return false
	}
	for _, m := range msgs {
		if !types.IsMultisigRegistrationMsg(m) {
			return false
		}
	}
	return true
}
