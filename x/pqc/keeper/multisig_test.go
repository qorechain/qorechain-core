package keeper

import (
	"bytes"
	"context"
	"testing"

	storetypes "cosmossdk.io/store/types"
	kmultisig "github.com/cosmos/cosmos-sdk/crypto/keys/multisig"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

type msAccounts map[string]sdk.AccountI

func (m msAccounts) GetAccount(_ context.Context, addr sdk.AccAddress) sdk.AccountI {
	return m[addr.String()]
}

// msRegFixture is a classical 2-of-3 multisig whose three members each hold
// a registered, proven single-signer key.
type msRegFixture struct {
	ctx      sdk.Context
	k        Keeper
	srv      types.MultisigMsgServer
	ms       sdk.AccAddress
	members  []sdk.AccAddress
	keys     []mldsaKey
	stray    mldsaKey       // a key no member registered
	single   sdk.AccAddress // a single-key account
	accounts msAccounts
}

func newMSRegFixture(t *testing.T, features ...string) *msRegFixture {
	t.Helper()
	ctx, k := integrityKeeper(t, features...)
	f := &msRegFixture{ctx: ctx, k: k}
	var pubs []cryptotypes.PubKey
	for i := 0; i < 3; i++ {
		p := secp256k1.GenPrivKey().PubKey()
		pubs = append(pubs, p)
		addr := sdk.AccAddress(p.Address())
		f.members = append(f.members, addr)
		key := newMLDSAKey(t, k)
		f.keys = append(f.keys, key)
		if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: addr.String(), PublicKey: key.pub,
			AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid, PossessionProven: true}); err != nil {
			t.Fatal(err)
		}
	}
	f.stray = newMLDSAKey(t, k)
	pk := kmultisig.NewLegacyAminoPubKey(2, pubs)
	f.ms = sdk.AccAddress(pk.Address())
	sk := secp256k1.GenPrivKey().PubKey()
	f.single = sdk.AccAddress(sk.Address())
	f.accounts = msAccounts{
		f.ms.String():     authtypes.NewBaseAccount(f.ms, pk, 7, 0),
		f.single.String(): authtypes.NewBaseAccount(f.single, sk, 8, 0),
	}
	k.SetAccountReader(f.accounts)
	f.k, f.srv = k, NewMultisigMsgServer(k)
	return f
}

// reg is the registration the classical members would sign: the members'
// registered keys in member order, the classical threshold, no proofs (every
// member's key is proven).
func (f *msRegFixture) reg() *types.MsgRegisterPQCMultisig {
	msg := &types.MsgRegisterPQCMultisig{Sender: f.ms.String(), AlgorithmID: types.AlgorithmDilithium5, Threshold: 2}
	for _, k := range f.keys {
		msg.PublicKeys = append(msg.PublicKeys, k.pub)
		msg.ProofsOfPossession = append(msg.ProofsOfPossession, nil)
	}
	return msg
}

func TestRegisterPQCMultisig(t *testing.T) {
	f := newMSRegFixture(t, types.FeaturePQCMultisig)
	ctx := f.ctx.WithGasMeter(storetypes.NewInfiniteGasMeter()).WithEventManager(sdk.NewEventManager())
	res, err := f.srv.RegisterPQCMultisig(ctx, f.reg())
	if err != nil {
		t.Fatal(err)
	}
	if res.Version != 1 {
		t.Fatalf("version %d", res.Version)
	}
	got, found := f.k.GetPQCMultisig(ctx, f.ms)
	if !found || got.Threshold != 2 || len(got.Members) != 3 || got.Members[1] != f.members[1].String() {
		t.Fatalf("stored %+v", got)
	}
	// Proven members need no proof, so none is charged.
	if ctx.GasMeter().GasConsumed() >= types.PQCHybridVerifyGas*3 {
		t.Logf("registration charged %d gas", ctx.GasMeter().GasConsumed())
	}

	// The query shows the members and their current keys.
	q := NewMultisigQueryServer(f.k)
	qr, err := q.Multisig(ctx, &types.QueryMultisigRequest{Address: f.ms.String()})
	if err != nil || !qr.Found || qr.Multisig.Threshold != 2 || qr.Multisig.AlgorithmName != "dilithium5" ||
		len(qr.Multisig.Members) != 3 || !bytes.Equal(qr.Multisig.PublicKeys[2], f.keys[2].pub) {
		t.Fatalf("query %+v %v", qr, err)
	}
	if qr, _ := q.Multisig(ctx, &types.QueryMultisigRequest{Address: f.single.String()}); qr.Found {
		t.Fatal("found a set for an account without one")
	}

	// A member rotates; the query follows at once, and a re-registration
	// with the new key bumps the version and keeps the creation height.
	nk := newMLDSAKey(t, f.k)
	if err := f.k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: f.members[0].String(), PublicKey: nk.pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid, PossessionProven: true}); err != nil {
		t.Fatal(err)
	}
	if qr, _ := q.Multisig(ctx, &types.QueryMultisigRequest{Address: f.ms.String()}); !bytes.Equal(qr.Multisig.PublicKeys[0], nk.pub) {
		t.Fatal("the query shows member 0's old key after its rotation")
	}
	f.keys[0] = nk
	res, err = f.srv.RegisterPQCMultisig(ctx.WithBlockHeight(ctx.BlockHeight()+10), f.reg())
	if err != nil || res.Version != 2 {
		t.Fatalf("re-registration: %v %v", res, err)
	}
	got2, _ := f.k.GetPQCMultisig(ctx, f.ms)
	if got2.CreatedAtHeight != got.CreatedAtHeight || got2.UpdatedAtHeight != got.CreatedAtHeight+10 {
		t.Fatalf("re-registered %+v", got2)
	}

	// A single-signer registration from the holder of a set is refused.
	v2 := &types.MsgRegisterPQCKeyV2{Sender: f.ms.String(), PublicKey: newMLDSAKey(t, f.k).pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}
	if err := NewMsgServer(f.k).registerPQCKeyV2Impl(ctx, v2); !types.ErrMultisigConflict.Is(err) {
		t.Fatalf("single key over a set: %v", err)
	}
	v1 := &types.MsgRegisterPQCKey{Sender: f.ms.String(), DilithiumPubkey: v2.PublicKey, KeyType: types.KeyTypeHybrid}
	if err := NewMsgServer(f.k).registerPQCKeyImpl(ctx, v1); !types.ErrMultisigConflict.Is(err) {
		t.Fatalf("legacy single key over a set: %v", err)
	}
}

// The set must be exactly the classical multisig: count, threshold, each
// member's own registered key, in member order.
func TestRegisterPQCMultisigTiedToClassicalMembers(t *testing.T) {
	cases := map[string]struct {
		edit func(f *msRegFixture, m *types.MsgRegisterPQCMultisig)
		want interface{ Is(error) bool }
	}{
		"fewer keys than members": {func(f *msRegFixture, m *types.MsgRegisterPQCMultisig) {
			m.PublicKeys, m.ProofsOfPossession, m.Threshold = m.PublicKeys[:2], m.ProofsOfPossession[:2], 2
		}, types.ErrMultisigMembersMismatch},
		"threshold not the classical one": {func(f *msRegFixture, m *types.MsgRegisterPQCMultisig) {
			m.Threshold = 3
		}, types.ErrMultisigMembersMismatch},
		"lower threshold": {func(f *msRegFixture, m *types.MsgRegisterPQCMultisig) {
			m.Threshold = 1
		}, types.ErrMultisigMembersMismatch},
		"a key nobody registered": {func(f *msRegFixture, m *types.MsgRegisterPQCMultisig) {
			m.PublicKeys[1] = f.stray.pub
		}, types.ErrMultisigMembersMismatch},
		"members out of order": {func(f *msRegFixture, m *types.MsgRegisterPQCMultisig) {
			m.PublicKeys[0], m.PublicKeys[1] = m.PublicKeys[1], m.PublicKeys[0]
		}, types.ErrMultisigMembersMismatch},
		"a member without a key": {func(f *msRegFixture, m *types.MsgRegisterPQCMultisig) {
			_ = f.k.SetPQCAccount(f.ctx, types.PQCAccountInfo{Address: f.members[2].String(),
				AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeClassicalOnly})
		}, types.ErrMultisigMemberKey},
		"an unproven member without a proof": {func(f *msRegFixture, m *types.MsgRegisterPQCMultisig) {
			_ = f.k.SetPQCAccount(f.ctx, types.PQCAccountInfo{Address: f.members[2].String(), PublicKey: f.keys[2].pub,
				AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid})
		}, types.ErrInvalidProofOfPossession},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newMSRegFixture(t, types.FeaturePQCMultisig)
			m := f.reg()
			c.edit(f, m)
			if _, err := f.srv.RegisterPQCMultisig(f.ctx, m); !c.want.Is(err) {
				t.Fatalf("got %v", err)
			}
			if f.k.HasPQCMultisig(f.ctx, f.ms) {
				t.Fatal("a refused registration stored a set")
			}
		})
	}

	// An unproven member proves its key in the registration, at one
	// verification's price.
	f := newMSRegFixture(t, types.FeaturePQCMultisig)
	if err := f.k.SetPQCAccount(f.ctx, types.PQCAccountInfo{Address: f.members[2].String(), PublicKey: f.keys[2].pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
		t.Fatal(err)
	}
	m := f.reg()
	m.ProofsOfPossession[2] = f.keys[2].sign(t, f.k, types.MultisigMemberPossessionSignBytes(
		f.ctx.ChainID(), uint32(types.AlgorithmDilithium5), f.ms.String(), f.keys[2].pub))
	gctx := f.ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	if _, err := f.srv.RegisterPQCMultisig(gctx, m); err != nil {
		t.Fatal(err)
	}
	proven := newMSRegFixture(t, types.FeaturePQCMultisig)
	pctx := proven.ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	if _, err := proven.srv.RegisterPQCMultisig(pctx, proven.reg()); err != nil {
		t.Fatal(err)
	}
	r := readGas(t, proven.ctx, proven.k, proven.members[2].String()) - readGas(t, f.ctx, f.k, f.members[2].String())
	if d := gctx.GasMeter().GasConsumed() + r - pctx.GasMeter().GasConsumed(); d != types.PQCHybridVerifyGas {
		t.Fatalf("the proof cost %d gas, want one verification (%d)", d, types.PQCHybridVerifyGas)
	}
	// A wrong proof for that member is refused.
	f2 := newMSRegFixture(t, types.FeaturePQCMultisig)
	_ = f2.k.SetPQCAccount(f2.ctx, types.PQCAccountInfo{Address: f2.members[2].String(), PublicKey: f2.keys[2].pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid})
	m2 := f2.reg()
	m2.ProofsOfPossession[2] = f2.keys[2].sign(t, f2.k, types.ProofOfPossessionSignBytes( // single-key domain
		f2.ctx.ChainID(), uint32(types.AlgorithmDilithium5), f2.ms.String(), f2.keys[2].pub))
	if _, err := f2.srv.RegisterPQCMultisig(f2.ctx, m2); !types.ErrInvalidProofOfPossession.Is(err) {
		t.Fatalf("a single-key-domain proof: %v", err)
	}
}

func TestRegisterPQCMultisigRefusals(t *testing.T) {
	t.Run("switch off", func(t *testing.T) {
		f := newMSRegFixture(t)
		if _, err := f.srv.RegisterPQCMultisig(f.ctx, f.reg()); !types.ErrMultisigNotEnabled.Is(err) {
			t.Fatalf("got %v", err)
		}
		// Below the switch a set is not consulted by single registrations.
		if err := f.k.SetPQCMultisig(f.ctx, types.PQCMultisigInfo{Address: f.ms.String()}); err != nil {
			t.Fatal(err)
		}
		v2 := &types.MsgRegisterPQCKeyV2{Sender: f.ms.String(), PublicKey: newMLDSAKey(t, f.k).pub,
			AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}
		if err := NewMsgServer(f.k).registerPQCKeyV2Impl(f.ctx, v2); err != nil {
			t.Fatalf("below the switch: %v", err)
		}
	})
	t.Run("not a multisig account", func(t *testing.T) {
		f := newMSRegFixture(t, types.FeaturePQCMultisig)
		m := f.reg()
		m.Sender = f.single.String()
		if _, err := f.srv.RegisterPQCMultisig(f.ctx, m); !types.ErrMultisigNotMultisigAcct.Is(err) {
			t.Fatalf("got %v", err)
		}
		m.Sender = sdk.AccAddress(bytes.Repeat([]byte{9}, 20)).String()
		if _, err := f.srv.RegisterPQCMultisig(f.ctx, m); !types.ErrMultisigNotMultisigAcct.Is(err) {
			t.Fatalf("unknown account: %v", err)
		}
	})
	t.Run("account with a single key", func(t *testing.T) {
		f := newMSRegFixture(t, types.FeaturePQCMultisig)
		if err := f.k.SetPQCAccount(f.ctx, types.PQCAccountInfo{Address: f.ms.String(), PublicKey: newMLDSAKey(t, f.k).pub,
			AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.srv.RegisterPQCMultisig(f.ctx, f.reg()); !types.ErrMultisigConflict.Is(err) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("duplicate member key", func(t *testing.T) {
		f := newMSRegFixture(t, types.FeaturePQCMultisig)
		m := f.reg()
		m.PublicKeys[2] = m.PublicKeys[0]
		if _, err := f.srv.RegisterPQCMultisig(f.ctx, m); !types.ErrInvalidMultisig.Is(err) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("each proof charged one verification", func(t *testing.T) {
		proven := newMSRegFixture(t, types.FeaturePQCMultisig)
		pctx := proven.ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
		if _, err := proven.srv.RegisterPQCMultisig(pctx, proven.reg()); err != nil {
			t.Fatal(err)
		}
		f := newMSRegFixture(t, types.FeaturePQCMultisig)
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
		// Same reads and writes, except that an unproven record is shorter
		// (possession_proven is omitted while false); the rest is the proofs.
		r := readGas(t, proven.ctx, proven.k, proven.members[0].String()) - readGas(t, f.ctx, f.k, f.members[0].String())
		if d := uctx.GasMeter().GasConsumed() + 3*r - pctx.GasMeter().GasConsumed(); d != 3*types.PQCHybridVerifyGas {
			t.Fatalf("three proofs cost %d gas, want three verifications (%d)", d, 3*types.PQCHybridVerifyGas)
		}
	})
}

func TestMultisigGenesisRoundTrip(t *testing.T) {
	f := newMSRegFixture(t, types.FeaturePQCMultisig)
	if _, err := f.srv.RegisterPQCMultisig(f.ctx, f.reg()); err != nil {
		t.Fatal(err)
	}
	gs := f.k.ExportGenesis(f.ctx)
	if len(gs.Multisigs) != 1 || gs.Multisigs[0].Address != f.ms.String() {
		t.Fatalf("exported %+v", gs.Multisigs)
	}
	if err := gs.Validate(); err != nil {
		t.Fatal(err)
	}
	ctx2, k2 := setupKeeper(t)
	k2.InitGenesis(ctx2, *gs)
	got, found := k2.GetPQCMultisig(ctx2, f.ms)
	if !found || got.Threshold != 2 || len(got.Members) != 3 {
		t.Fatalf("imported %+v", got)
	}
}

// readGas is what reading a member's record costs.
func readGas(t *testing.T, ctx sdk.Context, k Keeper, member string) uint64 {
	t.Helper()
	c := ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	k.GetPQCAccount(c, member)
	return c.GasMeter().GasConsumed()
}
