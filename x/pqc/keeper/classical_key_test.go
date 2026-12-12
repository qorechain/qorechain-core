package keeper

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/cosmos/evm/crypto/ethsecp256k1"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// FeaturePQCECDSAPubkeyValidation.

type registration struct {
	sender string
	ecdsa  []byte
}

func registerBoth(t *testing.T, ctx sdk.Context, k Keeper, r registration) (legacy, v2 error) {
	t.Helper()
	s := NewMsgServer(k)
	legacy = s.registerPQCKeyImpl(ctx, &types.MsgRegisterPQCKey{
		Sender: r.sender, DilithiumPubkey: bytes.Repeat([]byte{1}, 2592), ECDSAPubkey: r.ecdsa, KeyType: types.KeyTypeHybrid,
	})
	// V2 runs the same registration on a separate store with the same switch
	// state, so the two message types are judged independently.
	ctx2, k2 := setupKeeper(t)
	if k.ProtocolFeatureEnabled(ctx, types.FeaturePQCECDSAPubkeyValidation) {
		if err := k2.EnableProtocolFeature(ctx2, types.FeaturePQCECDSAPubkeyValidation); err != nil {
			t.Fatal(err)
		}
	}
	if err := k2.RegisterAlgorithm(ctx2, types.DefaultDilithium5Info()); err != nil {
		t.Fatal(err)
	}
	v2 = NewMsgServer(k2).registerPQCKeyV2Impl(ctx2, &types.MsgRegisterPQCKeyV2{
		Sender: r.sender, PublicKey: bytes.Repeat([]byte{1}, 2592), AlgorithmID: types.AlgorithmDilithium5,
		ECDSAPubkey: r.ecdsa, KeyType: types.KeyTypeHybrid,
	})
	return legacy, v2
}

func TestRegistrationClassicalKeyBinding(t *testing.T) {
	eth, err := ethsecp256k1.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	signer := sdk.AccAddress(eth.PubKey().Address()).String()
	otherKey := secp256k1.GenPrivKey().PubKey().Bytes()

	cases := []struct {
		name  string
		ecdsa []byte
		okOn  bool
	}{
		{"empty (SDK default)", nil, true},
		{"signer's own compressed key (chain-bridge)", eth.PubKey().Bytes(), true},
		{"another account's key", otherKey, false},
		{"32 bytes of junk", make([]byte, 32), false},
		{"uncompressed form", append([]byte{4}, make([]byte, 64)...), false},
	}
	for _, c := range cases {
		for _, on := range []bool{false, true} {
			ctx, k := setupKeeper(t)
			if on {
				if err := k.EnableProtocolFeature(ctx, types.FeaturePQCECDSAPubkeyValidation); err != nil {
					t.Fatal(err)
				}
			}
			legacy, v2 := registerBoth(t, ctx, k, registration{sender: signer, ecdsa: c.ecdsa})
			want := !on || c.okOn
			for name, err := range map[string]error{"legacy": legacy, "v2": v2} {
				if (err == nil) != want {
					t.Errorf("%s %s switch=%v: err=%v, want ok=%v", c.name, name, on, err, want)
				}
				if err != nil && !errors.Is(err, types.ErrInvalidClassicalKey) {
					t.Errorf("%s %s: %v is not ErrInvalidClassicalKey", c.name, name, err)
				}
			}
			if want {
				info, found := k.GetPQCAccount(ctx, signer)
				if !found || !bytes.Equal(info.ECDSAPubkey, c.ecdsa) {
					t.Errorf("%s switch=%v: stored %x, want %x", c.name, on, info.ECDSAPubkey, c.ecdsa)
				}
			}
		}
	}
}

// A refused registration keeps the historical order of refusals: an account
// that is already registered still gets ErrAccountAlreadyExists.
func TestExistingRefusalsKeepTheirError(t *testing.T) {
	ctx, k := setupKeeper(t)
	if err := k.EnableProtocolFeature(ctx, types.FeaturePQCECDSAPubkeyValidation); err != nil {
		t.Fatal(err)
	}
	addr := sdk.AccAddress(bytes.Repeat([]byte{5}, 20)).String()
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: addr, PublicKey: []byte{1}}); err != nil {
		t.Fatal(err)
	}
	err := NewMsgServer(k).registerPQCKeyImpl(ctx, &types.MsgRegisterPQCKey{Sender: addr, ECDSAPubkey: make([]byte, 32)})
	if !errors.Is(err, types.ErrAccountAlreadyExists) {
		t.Fatalf("got %v, want ErrAccountAlreadyExists", err)
	}
}

type accountsStub map[string]sdk.AccountI

func (a accountsStub) GetAccount(_ context.Context, addr sdk.AccAddress) sdk.AccountI {
	return a[addr.String()]
}

// The account query labels where ecdsa_pubkey comes from and, when nothing was
// stored, shows the auth account's own key.
func TestAccountQueryClassicalKeySource(t *testing.T) {
	eth, err := ethsecp256k1.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	withKey := sdk.AccAddress(eth.PubKey().Address())
	noKey := sdk.AccAddress(bytes.Repeat([]byte{6}, 20))
	stored := sdk.AccAddress(bytes.Repeat([]byte{7}, 20))

	ctx, k := setupKeeper(t)
	acc := authtypes.NewBaseAccountWithAddress(withKey)
	if err := acc.SetPubKey(eth.PubKey()); err != nil {
		t.Fatal(err)
	}
	k.SetAccountReader(accountsStub{withKey.String(): acc, noKey.String(): authtypes.NewBaseAccountWithAddress(noKey)})
	for _, a := range []sdk.AccAddress{withKey, noKey} {
		if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: a.String(), PublicKey: []byte{1}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: stored.String(), PublicKey: []byte{1}, ECDSAPubkey: []byte{2, 3}}); err != nil {
		t.Fatal(err)
	}

	q := NewQueryServer(k)
	for _, c := range []struct {
		addr   sdk.AccAddress
		source string
		key    []byte
	}{
		{withKey, ClassicalKeySourceAuthAccount, eth.PubKey().Bytes()},
		{noKey, ClassicalKeySourceNone, nil},
		{stored, ClassicalKeySourceStored, []byte{2, 3}},
	} {
		res, err := q.Account(ctx, &types.QueryAccountRequest{Address: c.addr.String()})
		if err != nil {
			t.Fatal(err)
		}
		if res.Account.ClassicalKeySource != c.source || !bytes.Equal(res.Account.EcdsaPubkey, c.key) {
			t.Errorf("%s: source %q key %x, want %q %x", c.addr, res.Account.ClassicalKeySource, res.Account.EcdsaPubkey, c.source, c.key)
		}
	}
}
