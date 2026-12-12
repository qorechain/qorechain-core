package keeper

import (
	"testing"

	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// v3.2.7 pqc-verify-gas-calibrated in the message handlers: the proof of
// possession of a single-key registration, the two signatures of a rotation
// and of a migration, and each member proof of a multisig registration.
// Below the switch the handlers charge for none of these (the multisig
// proofs PQCHybridVerifyGas), so history replays with the same gas.

// handlerGas runs fn on a fresh keeper with the given features and returns
// the gas it used and its error. setup prepares state identically for both
// sides of the switch.
func handlerGas(t *testing.T, features []string, setup func(sdk.Context, Keeper), fn func(sdk.Context, *msgServer) error) (uint64, error) {
	t.Helper()
	ctx, k := integrityKeeper(t, features...)
	setup(ctx, k)
	c := ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	err := fn(c, NewMsgServer(k))
	return c.GasMeter().GasConsumed(), err
}

func TestHandlerVerifyGasCalibrated(t *testing.T) {
	cal := types.FeaturePQCVerifyGasCalibrated
	price := types.PQCVerifyGasCalibrated
	_, k0 := integrityKeeper(t)
	a, b := newMLDSAKey(t, k0), newMLDSAKey(t, k0)
	sender := integrityAddr(0x31)
	const chain = "qorechain-test"
	hasA := func(ctx sdk.Context, k Keeper) {
		if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: sender, PublicKey: a.pub,
			AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
			t.Fatal(err)
		}
	}
	none := func(sdk.Context, Keeper) {}

	pop := a.sign(t, k0, types.ProofOfPossessionSignBytes(chain, uint32(types.AlgorithmDilithium5), sender, a.pub))
	register := func(proof []byte) func(sdk.Context, *msgServer) error {
		return func(ctx sdk.Context, s *msgServer) error {
			return s.registerPQCKeyV2Impl(ctx, &types.MsgRegisterPQCKeyV2{Sender: sender, PublicKey: a.pub,
				AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid, ProofOfPossession: proof})
		}
	}
	rotBz := types.RotationSignBytes(chain, uint32(types.AlgorithmDilithium5), sender, a.pub, b.pub)
	rotate := func(oldSig []byte) func(sdk.Context, *msgServer) error {
		return func(ctx sdk.Context, s *msgServer) error {
			return s.rotatePQCKeyImpl(ctx, &types.MsgRotatePQCKey{Sender: sender, OldPublicKey: a.pub, NewPublicKey: b.pub,
				OldSignature: oldSig, NewSignature: b.sign(t, k0, rotBz)})
		}
	}
	migSetup := func(ctx sdk.Context, k Keeper) {
		hasA(ctx, k)
		if err := k.SetMigration(ctx, types.MigrationInfo{FromAlgorithmID: types.AlgorithmDilithium5, ToAlgorithmID: types.AlgorithmDilithium5}); err != nil {
			t.Fatal(err)
		}
	}
	migrate := func(ctx sdk.Context, s *msgServer) error {
		bz := types.MigrationSignBytes(chain, sender, uint32(types.AlgorithmDilithium5), uint32(types.AlgorithmDilithium5),
			ctx.BlockHeight(), a.pub, b.pub)
		return s.migratePQCKeyImpl(ctx, &types.MsgMigratePQCKey{Sender: sender, OldPublicKey: a.pub, NewPublicKey: b.pub,
			NewAlgorithmID: types.AlgorithmDilithium5, OldSignature: a.sign(t, k0, bz), NewSignature: b.sign(t, k0, bz)})
	}
	badOld := make([]byte, len(pop))

	base := []string{types.FeaturePQCRegistrationIntegrity, types.FeaturePQCSignBytesV2}
	for _, c := range []struct {
		name    string
		setup   func(sdk.Context, Keeper)
		fn      func(sdk.Context, *msgServer) error
		ok      bool
		charged uint64 // verifications paid for from the switch
	}{
		{"registration with a proof of possession", none, register(pop), true, 1},
		{"registration without a proof", none, register(nil), true, 0},
		{"rotation", hasA, rotate(a.sign(t, k0, rotBz)), true, 2},
		// The old signature fails: only the verification that ran was paid.
		{"rotation, old signature wrong", hasA, rotate(badOld), false, 1},
		{"migration", migSetup, migrate, true, 2},
	} {
		off, errOff := handlerGas(t, base, c.setup, c.fn)
		on, errOn := handlerGas(t, append(base, cal), c.setup, c.fn)
		if (errOff == nil) != c.ok || (errOn == nil) != c.ok {
			t.Fatalf("%s: err off %v, on %v, want ok=%v", c.name, errOff, errOn, c.ok)
		}
		if d := on - off; d != c.charged*price {
			t.Fatalf("%s: the switch added %d gas, want %d verifications (%d)", c.name, d, c.charged, c.charged*price)
		}
		t.Logf("%s: %d gas below the switch, %d from it", c.name, off, on)
	}
}

// From the switch a multisig member's proof of possession costs the
// calibrated price; below it PQCHybridVerifyGas, as the v3.2.7 multisig
// shipped (TestRegisterPQCMultisigRefusals).
func TestMultisigProofVerifyGasCalibrated(t *testing.T) {
	feats := []string{types.FeaturePQCMultisig, types.FeaturePQCVerifyGasCalibrated}
	proven := newMSRegFixture(t, feats...)
	pctx := proven.ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	if _, err := proven.srv.RegisterPQCMultisig(pctx, proven.reg()); err != nil {
		t.Fatal(err)
	}
	f := newMSRegFixture(t, feats...)
	for i := range f.members {
		_ = f.k.SetPQCAccount(f.ctx, types.PQCAccountInfo{Address: f.members[i].String(), PublicKey: f.keys[i].pub,
			AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid})
	}
	m := f.reg()
	for i, k := range f.keys {
		m.ProofsOfPossession[i] = k.sign(t, f.k, types.MultisigMemberPossessionSignBytes(
			f.ctx.ChainID(), uint32(types.AlgorithmDilithium5), f.ms.String(), k.pub))
	}
	uctx := f.ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	if _, err := f.srv.RegisterPQCMultisig(uctx, m); err != nil {
		t.Fatal(err)
	}
	r := readGas(t, proven.ctx, proven.k, proven.members[0].String()) - readGas(t, f.ctx, f.k, f.members[0].String())
	if d := uctx.GasMeter().GasConsumed() + 3*r - pctx.GasMeter().GasConsumed(); d != 3*types.PQCVerifyGasCalibrated {
		t.Fatalf("three proofs cost %d gas, want three calibrated verifications (%d)", d, 3*types.PQCVerifyGasCalibrated)
	}
}
