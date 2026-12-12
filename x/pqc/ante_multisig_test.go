package pqc

import (
	"bytes"
	"context"
	"testing"

	errorsmod "cosmossdk.io/errors"
	storetypes "cosmossdk.io/store/types"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	kmultisig "github.com/cosmos/cosmos-sdk/crypto/keys/multisig"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	gogoany "github.com/cosmos/gogoproto/types/any"

	"github.com/qorechain/qorechain-core/x/pqc/ffi"
	"github.com/qorechain/qorechain-core/x/pqc/keeper"
	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// fakeAccounts is the auth account reader the multisig verification reads
// the account number and sequence from.
type fakeAccounts map[string]sdk.AccountI

func (f fakeAccounts) GetAccount(_ context.Context, addr sdk.AccAddress) sdk.AccountI {
	return f[addr.String()]
}

// classicalMultisig returns a 2-of-3 classical multisig public key.
func classicalMultisig() cryptotypes.PubKey {
	keys := []cryptotypes.PubKey{
		secp256k1.GenPrivKey().PubKey(), secp256k1.GenPrivKey().PubKey(), secp256k1.GenPrivKey().PubKey(),
	}
	return kmultisig.NewLegacyAminoPubKey(2, keys)
}

type msMember struct{ pub, sk []byte }

type msFixture struct {
	ctx     sdk.Context
	k       keeper.Keeper
	client  *countingClient
	members []msMember
	// memberAddrs are the classical members' accounts, in member order.
	memberAddrs []string
	addr        sdk.AccAddress
	acct        *authtypes.BaseAccount
	msgs        []sdk.Msg
	body        *txtypes.TxBody
	auth        *txtypes.AuthInfo
}

const msChain = "qorechain-test"

// newMSFixture registers a 2-of-3 member set for a classical multisig
// account (account number 7, sequence 3) and prepares a bank send from it.
func newMSFixture(t *testing.T, features ...string) *msFixture {
	t.Helper()
	ctx, k := anteKeeper(t, append([]string{types.FeaturePQCSignBytesV2, types.FeaturePQCVerifyOncePerSigner}, features...)...)
	ctx = ctx.WithChainID(msChain)
	client := &countingClient{FFIClient: ffi.NewFFIClient()}

	pk := classicalMultisig()
	addr := sdk.AccAddress(pk.Address())
	acct := authtypes.NewBaseAccount(addr, pk, 7, 3)
	k.SetAccountReader(fakeAccounts{addr.String(): acct})

	// Each classical member holds its own registered single-signer key.
	f := &msFixture{ctx: ctx, k: k, client: client, addr: addr, acct: acct}
	var memberAddrs []string
	for _, mpk := range pk.(*kmultisig.LegacyAminoPubKey).GetPubKeys() {
		pub, sk, err := client.Keygen(types.AlgorithmDilithium5)
		if err != nil {
			t.Fatal(err)
		}
		f.members = append(f.members, msMember{pub, sk})
		ma := sdk.AccAddress(mpk.Address()).String()
		memberAddrs = append(memberAddrs, ma)
		f.memberAddrs = append(f.memberAddrs, ma)
		if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: ma, PublicKey: pub, AlgorithmID: types.AlgorithmDilithium5,
			KeyType: types.KeyTypeHybrid, PossessionProven: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := k.SetPQCMultisig(ctx, types.PQCMultisigInfo{Address: addr.String(), AlgorithmID: types.AlgorithmDilithium5,
		Threshold: 2, Members: memberAddrs, Version: 1}); err != nil {
		t.Fatal(err)
	}

	msg := &banktypes.MsgSend{FromAddress: addr.String(), ToAddress: addr.String(),
		Amount: sdk.NewCoins(sdk.NewInt64Coin("uqor", 1))}
	a, err := gogoany.NewAnyWithCacheWithValue(msg)
	if err != nil {
		t.Fatal(err)
	}
	f.msgs = []sdk.Msg{msg}
	f.body = &txtypes.TxBody{Messages: []*gogoany.Any{a}, Memo: "pay"}
	pkAny, err := codectypes.NewAnyWithValue(pk)
	if err != nil {
		t.Fatal(err)
	}
	// The signer info is in the transaction, but members do not sign it.
	f.auth = &txtypes.AuthInfo{
		SignerInfos: []*txtypes.SignerInfo{{PublicKey: pkAny, Sequence: 3}},
		Fee:         &txtypes.Fee{Amount: sdk.NewCoins(sdk.NewInt64Coin("uqor", 5000)), GasLimit: 400000},
	}
	return f
}

// signBytes is what members sign for the fixture's transaction.
func (f *msFixture) signBytes(t testing.TB, chainID string, accNum, seq uint64) []byte {
	t.Helper()
	b0, err := types.MultisigBodyB0(f.body)
	if err != nil {
		t.Fatal(err)
	}
	a0, err := types.MultisigAuthInfoA0(f.auth)
	if err != nil {
		t.Fatal(err)
	}
	return types.MultisigSignBytes(chainID, accNum, seq, f.addr, b0, a0)
}

func (f *msFixture) sign(t testing.TB, member int, bz []byte) []byte {
	t.Helper()
	sig, err := f.client.FFIClient.Sign(types.AlgorithmDilithium5, f.members[member].sk, bz)
	if err != nil {
		t.Fatal(err)
	}
	return sig
}

// ext builds the extension for the given member indices and signatures.
func (f *msFixture) ext(t testing.TB, members []int, sigs [][]byte) *gogoany.Any {
	t.Helper()
	bm, err := types.MultisigBitmap(len(f.members), members)
	if err != nil {
		t.Fatal(err)
	}
	return f.rawExt(t, types.PQCMultisigSignature{AlgorithmID: types.AlgorithmDilithium5, Bitmap: bm, Signatures: sigs})
}

func (f *msFixture) rawExt(t testing.TB, s types.PQCMultisigSignature) *gogoany.Any {
	t.Helper()
	raw, err := s.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return &gogoany.Any{TypeUrl: types.MultisigSigTypeURL, Value: raw}
}

// tx returns the context carrying the transaction's bytes and the decoded
// transaction, with the given extensions in its body.
func (f *msFixture) tx(t testing.TB, exts ...*gogoany.Any) (sdk.Context, anteTx) {
	t.Helper()
	body := *f.body
	body.ExtensionOptions = exts
	bodyBytes, err := body.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	authBytes, err := f.auth.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := (&txtypes.TxRaw{BodyBytes: bodyBytes, AuthInfoBytes: authBytes, Signatures: [][]byte{{1}}}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return f.ctx.WithTxBytes(raw), anteTx{msgs: f.msgs, signers: [][]byte{f.addr}, ext: exts}
}

// signedExt is the extension of the given members' signatures over the
// right bytes.
func (f *msFixture) signedExt(t testing.TB, members ...int) *gogoany.Any {
	t.Helper()
	bz := f.signBytes(t, msChain, 7, 3)
	var sigs [][]byte
	for _, m := range members {
		sigs = append(sigs, f.sign(t, m, bz))
	}
	return f.ext(t, members, sigs)
}

// signed is a transaction signed by the given members over the right bytes.
func (f *msFixture) signed(t testing.TB, members ...int) (sdk.Context, anteTx) {
	t.Helper()
	return f.tx(t, f.signedExt(t, members...))
}

// run runs the two PQC decorators as the ante chain does. It returns the gas
// they consumed and whether the next decorator was reached.
func (f *msFixture) run(ctx sdk.Context, tx anteTx, checkTx, simulate bool) (uint64, bool, error) {
	ctx = ctx.WithIsCheckTx(checkTx).WithGasMeter(storetypes.NewGasMeter(1 << 62)).WithEventManager(sdk.NewEventManager())
	ctx, _ = ctx.CacheContext()
	reached := false
	next := func(c sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { reached = true; return c, nil }
	hybrid := func(c sdk.Context, tx sdk.Tx, sim bool) (sdk.Context, error) {
		return NewPQCHybridVerifyDecorator(f.k, f.client).AnteHandle(c, tx, sim, next)
	}
	_, err := NewPQCVerifyDecorator(f.k, f.client).AnteHandle(ctx, tx, simulate, hybrid)
	return ctx.GasMeter().GasConsumed(), reached, err
}

func wantErr(t *testing.T, err error, want *errorsmod.Error) {
	t.Helper()
	if !want.Is(err) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

func TestMultisig2of3Verifies(t *testing.T) {
	f := newMSFixture(t, types.FeaturePQCMultisig)
	for _, members := range [][]int{{0, 1}, {0, 2}, {1, 2}, {0, 1, 2}} {
		ctx, tx := f.signed(t, members...)
		f.client.verifies = 0
		for _, checkTx := range []bool{true, false} {
			_, reached, err := f.run(ctx, tx, checkTx, false)
			if err != nil || !reached {
				t.Fatalf("members %v (checkTx %v): %v", members, checkTx, err)
			}
		}
		if f.client.verifies != 2*len(members) {
			t.Fatalf("members %v: %d verifications, want one per member per run", members, f.client.verifies)
		}
	}
}

func TestMultisigBelowThresholdRefused(t *testing.T) {
	f := newMSFixture(t, types.FeaturePQCMultisig)
	okCtx, okTx := f.signed(t, 0, 1)
	okGas, _, err := f.run(okCtx, okTx, false, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []int{0, 1, 2} {
		ctx, tx := f.signed(t, m)
		f.client.verifies = 0
		gas, reached, err := f.run(ctx, tx, false, false)
		wantErr(t, err, types.ErrMultisigThreshold)
		if reached || f.client.verifies != 0 {
			t.Fatalf("a 1-of-3 must be refused before any verification (verifies %d)", f.client.verifies)
		}
		if gas+2*types.PQCHybridVerifyGas > okGas {
			t.Fatalf("a refusal before verification charged %d gas, a 2-of-3 that verifies %d: the verifications were charged", gas, okGas)
		}
	}
}

func TestMultisigDuplicateMemberSignatureRefused(t *testing.T) {
	f := newMSFixture(t, types.FeaturePQCMultisig)
	bz := f.signBytes(t, msChain, 7, 3)
	s0 := f.sign(t, 0, bz)

	// The same signature in two slots: refused by the stateless bound,
	// before any verification.
	ctx, tx := f.tx(t, f.ext(t, []int{0, 1}, [][]byte{s0, s0}))
	f.client.verifies = 0
	_, _, err := f.run(ctx, tx, true, false)
	wantErr(t, err, types.ErrMalformedMultisigSig)
	if f.client.verifies != 0 {
		t.Fatalf("%d verifications before the refusal", f.client.verifies)
	}

	// Member 0 signing twice, in member 1's slot too: the second signature
	// is checked against member 1's key and fails.
	s0b := f.sign(t, 0, bz)
	if bytes.Equal(s0, s0b) {
		t.Skip("signatures are deterministic; the case above covers it")
	}
	ctx, tx = f.tx(t, f.ext(t, []int{0, 1}, [][]byte{s0, s0b}))
	_, _, err = f.run(ctx, tx, false, false)
	wantErr(t, err, types.ErrMultisigSigInvalid)
}

func TestMultisigWrongChainAndReplayRefused(t *testing.T) {
	f := newMSFixture(t, types.FeaturePQCMultisig)
	cases := map[string][]byte{
		"other chain":          f.signBytes(t, "qorechain-other", 7, 3),
		"other account number": f.signBytes(t, msChain, 8, 3),
		"old sequence":         f.signBytes(t, msChain, 7, 2),
		"single-signer bytes": func() []byte {
			b0, _ := types.MultisigBodyB0(f.body)
			a, _ := f.auth.Marshal()
			return types.HybridSignBytes(msChain, b0, a)
		}(),
	}
	for name, bz := range cases {
		ctx, tx := f.tx(t, f.ext(t, []int{0, 2}, [][]byte{f.sign(t, 0, bz), f.sign(t, 2, bz)}))
		_, _, err := f.run(ctx, tx, false, false)
		if !types.ErrMultisigSigInvalid.Is(err) {
			t.Errorf("%s: got %v, want ErrMultisigSigInvalid", name, err)
		}
	}

	// A valid transaction is refused once the account's sequence moved on.
	ctx, tx := f.signed(t, 0, 1)
	if _, _, err := f.run(ctx, tx, false, false); err != nil {
		t.Fatal(err)
	}
	if err := f.acct.SetSequence(4); err != nil {
		t.Fatal(err)
	}
	_, _, err := f.run(ctx, tx, false, false)
	wantErr(t, err, types.ErrMultisigSigInvalid)

	// So is a body changed after signing.
	if err := f.acct.SetSequence(3); err != nil {
		t.Fatal(err)
	}
	bz := f.signBytes(t, msChain, 7, 3)
	ext := f.ext(t, []int{0, 1}, [][]byte{f.sign(t, 0, bz), f.sign(t, 1, bz)})
	f.body.Memo = "pay someone else"
	ctx, tx = f.tx(t, ext)
	_, _, err = f.run(ctx, tx, false, false)
	wantErr(t, err, types.ErrMultisigSigInvalid)
}

func TestMultisigOversizedExtensionRefusedBeforeVerify(t *testing.T) {
	f := newMSFixture(t, types.FeaturePQCMultisig)
	bz := f.signBytes(t, msChain, 7, 3)
	good := f.sign(t, 0, bz)
	many := make([][]byte, types.MaxPQCMultisigMembers+1)
	for i := range many {
		many[i] = bytes.Repeat([]byte{byte(i + 1)}, 4627)
	}
	huge := &gogoany.Any{TypeUrl: types.MultisigSigTypeURL, Value: bytes.Repeat([]byte{0x1a}, maxMultisigExtensionBytes+1)}
	cases := map[string][]*gogoany.Any{
		"17 signatures": {f.rawExt(t, types.PQCMultisigSignature{AlgorithmID: types.AlgorithmDilithium5,
			Bitmap: []byte{0xff, 0xff, 0x01}, Signatures: many})},
		"long signature": {f.rawExt(t, types.PQCMultisigSignature{AlgorithmID: types.AlgorithmDilithium5,
			Bitmap: []byte{0b11}, Signatures: [][]byte{good, append(bytes.Repeat([]byte{2}, 4627), 0)}})},
		"long bitmap": {f.rawExt(t, types.PQCMultisigSignature{AlgorithmID: types.AlgorithmDilithium5,
			Bitmap: []byte{0b11, 0, 0}, Signatures: [][]byte{good, bytes.Repeat([]byte{2}, 4627)}})},
		"oversized value": {huge},
		"two extensions":  {f.ext(t, []int{0, 1}, [][]byte{good, good[:4627]}), f.ext(t, []int{0, 1}, [][]byte{good, good})},
		"undecodable":     {{TypeUrl: types.MultisigSigTypeURL, Value: []byte{0xff, 0xff}}},
	}
	okCtx, okTx := f.signed(t, 0, 1)
	okGas, _, err := f.run(okCtx, okTx, true, false)
	if err != nil {
		t.Fatal(err)
	}
	for name, exts := range cases {
		ctx, tx := f.tx(t, exts...)
		for _, sim := range []bool{false, true} {
			f.client.verifies = 0
			gas, reached, err := f.run(ctx, tx, true, sim)
			if !types.ErrMalformedMultisigSig.Is(err) {
				t.Errorf("%s (simulate %v): got %v, want ErrMalformedMultisigSig", name, sim, err)
			}
			if reached || f.client.verifies != 0 || gas+2*types.PQCHybridVerifyGas > okGas {
				t.Errorf("%s (simulate %v): refused after %d verifications and %d gas", name, sim, f.client.verifies, gas)
			}
		}
	}
}

// Each attached signature is charged PQCHybridVerifyGas before it is
// verified, and a simulation is charged what delivery is.
func TestMultisigGasPerVerification(t *testing.T) {
	f := newMSFixture(t, types.FeaturePQCMultisig)
	ctx2, tx2 := f.signed(t, 0, 2)
	ctx3, tx3 := f.signed(t, 0, 1, 2)
	g2, _, err := f.run(ctx2, tx2, false, false)
	if err != nil {
		t.Fatal(err)
	}
	g3, _, err := f.run(ctx3, tx3, false, false)
	if err != nil {
		t.Fatal(err)
	}
	// What one verification costs on the single-signer path, measured, not
	// read from the constant: the hybrid charge is the only difference the
	// verify-once switch makes to a one-message, one-signer transaction.
	var single [2]uint64
	for i, feats := range [][]string{{types.FeaturePQCMultisig}, {types.FeaturePQCMultisig, types.FeaturePQCVerifyOncePerSigner}} {
		sg, err := newBoundSetup(t, 1, 0, feats...).runBoth(t, false, false)
		if err != nil {
			t.Fatal(err)
		}
		single[i] = sg
	}
	singleVerify := single[1] - single[0]
	if singleVerify == 0 {
		t.Fatal("the single-signer path charges nothing for its verification")
	}
	// Each further member also costs the read of that member's current key,
	// as the single-signer path pays the read of its own key.
	read := f.ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	if _, ok := f.k.MemberKey(read, f.memberAddrs[1]); !ok {
		t.Fatal("member 1 has no key")
	}
	memberRead := read.GasMeter().GasConsumed()
	if g3-g2 != singleVerify+memberRead {
		t.Fatalf("a third signature cost %d gas; one single-signer verification costs %d and the member key read %d",
			g3-g2, singleVerify, memberRead)
	}
	s2, _, err := f.run(ctx2, tx2, false, true)
	if err != nil {
		t.Fatal(err)
	}
	s3, _, err := f.run(ctx3, tx3, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if s3-s2 != g3-g2 {
		t.Fatalf("in simulation a third signature cost %d gas, in delivery %d", s3-s2, g3-g2)
	}
	// The two decorators' simulation differs from delivery by the same
	// amount for a single-signer transaction (the stats written twice in
	// delivery); the multisig path adds no difference of its own.
	one := newBoundSetup(t, 1, 0, types.FeaturePQCVerifyOncePerSigner, types.FeaturePQCMultisig)
	sd, err := one.runBoth(t, false, false)
	if err != nil {
		t.Fatal(err)
	}
	ss, err := one.runBoth(t, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if g2-s2 != sd-ss {
		t.Fatalf("multisig: delivery %d, simulation %d; single signer: delivery %d, simulation %d", g2, s2, sd, ss)
	}

	// Out of gas before the first verification: a limit that cannot pay for
	// the signatures never reaches the library.
	// pre is what the decorators charge up to the verification charge: a
	// 1-of-3 is refused right there.
	ctx1, tx1 := f.signed(t, 0)
	pre, _, err := f.run(ctx1, tx1, false, false)
	if !types.ErrMultisigThreshold.Is(err) {
		t.Fatal(err)
	}
	f.client.verifies = 0
	lim, _ := ctx3.WithGasMeter(storetypes.NewGasMeter(pre + 3*types.PQCHybridVerifyGas - 1)).CacheContext()
	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("expected out of gas")
			}
		}()
		next := func(c sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { return c, nil }
		hybrid := func(c sdk.Context, tx sdk.Tx, sim bool) (sdk.Context, error) {
			return NewPQCHybridVerifyDecorator(f.k, f.client).AnteHandle(c, tx, sim, next)
		}
		_, _ = NewPQCVerifyDecorator(f.k, f.client).AnteHandle(lim, tx3, false, hybrid)
	}()
	if f.client.verifies != 0 {
		t.Fatalf("%d verifications ran on gas that could not pay for them", f.client.verifies)
	}
}

// An account holding a set has no classical-only path: not for an ordinary
// transaction, and not for a replacement of the set.
func TestMultisigHolderNeedsExtension(t *testing.T) {
	f := newMSFixture(t, types.FeaturePQCMultisig)
	ctx, tx := f.tx(t)
	_, _, err := f.run(ctx, tx, false, false)
	wantErr(t, err, types.ErrMultisigSigRequired)
	_, _, err = f.run(ctx, tx, false, true)
	wantErr(t, err, types.ErrMultisigSigRequired)

	reg := &types.MsgRegisterPQCMultisig{Sender: f.addr.String(), AlgorithmID: types.AlgorithmDilithium5, Threshold: 1,
		PublicKeys: [][]byte{f.members[0].pub}, ProofsOfPossession: [][]byte{bytes.Repeat([]byte{1}, 4627)}}
	tx.msgs = []sdk.Msg{reg}
	_, _, err = f.run(ctx, tx, false, false)
	wantErr(t, err, types.ErrMultisigSigRequired)
}

// An extension that no signer's set verifies does not authorise anything.
func TestMultisigExtensionWithoutSetRefused(t *testing.T) {
	f := newMSFixture(t, types.FeaturePQCMultisig)
	ctx, tx := f.signed(t, 0, 1)
	other := sdk.AccAddress(bytes.Repeat([]byte{0x42}, 20))
	if err := f.k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: other.String(), PublicKey: f.members[0].pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
		t.Fatal(err)
	}
	tx.signers = [][]byte{other}
	_, _, err := f.run(ctx, tx, false, false)
	if err == nil {
		t.Fatal("a multisig extension on a transaction without a multisig signer must be refused")
	}
	// Keyless signer, optional mode with classical fallback: the extension
	// still authorises nothing.
	p := f.k.GetParams(ctx)
	p.HybridSignatureMode, p.AllowClassicalFallback = types.HybridOptional, true
	if err := f.k.SetParams(ctx, p); err != nil {
		t.Fatal(err)
	}
	tx.signers = [][]byte{bytes.Repeat([]byte{0x43}, 20)}
	_, _, err = f.run(ctx, tx, false, false)
	wantErr(t, err, types.ErrMalformedMultisigSig)
}

// The first registration of a set is the bootstrap: a keyless multisig may
// send it on its classical signature alone, from the switch only.
func TestMultisigBootstrapRegistration(t *testing.T) {
	for _, on := range []bool{false, true} {
		var feats []string
		if on {
			feats = []string{types.FeaturePQCMultisig}
		}
		f := newMSFixture(t, feats...)
		fresh := sdk.AccAddress(bytes.Repeat([]byte{0x44}, 20))
		reg := &types.MsgRegisterPQCMultisig{Sender: fresh.String(), AlgorithmID: types.AlgorithmDilithium5, Threshold: 1,
			PublicKeys: [][]byte{f.members[0].pub}, ProofsOfPossession: [][]byte{bytes.Repeat([]byte{1}, 4627)}}
		ctx, tx := f.tx(t)
		tx.msgs, tx.signers = []sdk.Msg{reg}, [][]byte{fresh}
		_, reached, err := f.run(ctx, tx, false, false)
		if on && (err != nil || !reached) {
			t.Fatalf("bootstrap registration refused: %v", err)
		}
		if !on && err == nil {
			t.Fatal("below the switch the registration has no exemption")
		}
		// Bundled with anything else it is not a bootstrap.
		tx.msgs = append(tx.msgs, f.msgs[0])
		if _, _, err := f.run(ctx, tx, false, false); err == nil {
			t.Fatalf("switch %v: a bootstrap bundled with a send must be refused", on)
		}
	}
}

// Below the switch the decorators behave as before: a multisig extension is
// never read, a stored set (which no chain can hold before the switch) is
// not consulted, and a keyed account's transaction costs the same gas on
// both sides of the switch.
func TestMultisigSwitchOffUnchanged(t *testing.T) {
	off := newMSFixture(t)
	bare, bareTx := off.tx(t)
	for _, sim := range []bool{false, true} {
		wantGas, _, wantErr := off.run(bare, bareTx, false, sim)
		if wantErr == nil && !sim {
			t.Fatal("a keyless account must be refused under HybridRequired")
		}
		errText := func(e error) string {
			if e == nil {
				return ""
			}
			return e.Error()
		}
		for name, exts := range map[string][]*gogoany.Any{
			"signed":      {off.signedExt(t, 0, 1)},
			"undecodable": {{TypeUrl: types.MultisigSigTypeURL, Value: []byte{0xff}}},
		} {
			ctx, tx := off.tx(t, exts...)
			off.client.verifies = 0
			gas, _, err := off.run(ctx, tx, false, sim)
			if errText(err) != errText(wantErr) || gas != wantGas {
				t.Fatalf("%s (simulate %v): %v / %d gas, want %v / %d gas as without the extension", name, sim, err, gas, wantErr, wantGas)
			}
			if off.client.verifies != 0 {
				t.Fatal("the extension was verified below the switch")
			}
		}
	}

	// Keyed single-signer gas is identical with the switch on and off.
	for _, sim := range []bool{false, true} {
		var gas [2]uint64
		for i, feats := range [][]string{nil, {types.FeaturePQCMultisig}} {
			s := newBoundSetup(t, 1, 0, append([]string{types.FeaturePQCVerifyOncePerSigner}, feats...)...)
			g, err := s.runBoth(t, false, sim)
			if err != nil {
				t.Fatal(err)
			}
			gas[i] = g
		}
		if gas[0] != gas[1] {
			t.Fatalf("simulate %v: a keyed transaction costs %d gas below the switch and %d above", sim, gas[0], gas[1])
		}
	}
}

// A replacement of the set signed by k-of-n of the current set passes the
// ante (the handler then replaces it).
func TestMultisigReplacementWithCurrentSet(t *testing.T) {
	f := newMSFixture(t, types.FeaturePQCMultisig)
	reg := &types.MsgRegisterPQCMultisig{Sender: f.addr.String(), AlgorithmID: types.AlgorithmDilithium5, Threshold: 1,
		PublicKeys: [][]byte{f.members[0].pub}, ProofsOfPossession: [][]byte{bytes.Repeat([]byte{1}, 4627)}}
	a, err := gogoany.NewAnyWithCacheWithValue(reg)
	if err != nil {
		t.Fatal(err)
	}
	f.msgs = []sdk.Msg{reg}
	f.body = &txtypes.TxBody{Messages: []*gogoany.Any{a}}
	ctx, tx := f.signed(t, 1, 2)
	if _, reached, err := f.run(ctx, tx, false, false); err != nil || !reached {
		t.Fatalf("replacement signed by the current set refused: %v", err)
	}
}

// A member's own rotation takes effect for the multisig at once, with no
// re-registration: its old key stops counting and its new key counts.
func TestMultisigMemberRotation(t *testing.T) {
	f := newMSFixture(t, types.FeaturePQCMultisig)
	oldCtx, oldTx := f.signed(t, 0, 1) // member 0 with its old key

	pub, sk, err := f.client.Keygen(types.AlgorithmDilithium5)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.k.SetPQCAccount(f.ctx, types.PQCAccountInfo{Address: f.memberAddrs[0], PublicKey: pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid, PossessionProven: true}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.run(oldCtx, oldTx, false, false); !types.ErrMultisigSigInvalid.Is(err) {
		t.Fatalf("member 0's old key after its rotation: got %v", err)
	}
	f.members[0] = msMember{pub, sk}
	newCtx, newTx := f.signed(t, 0, 1)
	if _, reached, err := f.run(newCtx, newTx, false, false); err != nil || !reached {
		t.Fatalf("member 0's new key: %v", err)
	}
	// Members 1 and 2, who did not rotate, are unaffected.
	ctx12, tx12 := f.signed(t, 1, 2)
	if _, _, err := f.run(ctx12, tx12, false, false); err != nil {
		t.Fatal(err)
	}
}

// A signing member without a usable key, or two members holding one key,
// are refused before verification.
func TestMultisigMemberKeyRefusals(t *testing.T) {
	f := newMSFixture(t, types.FeaturePQCMultisig)
	ctx, tx := f.signed(t, 0, 1)
	if err := f.k.SetPQCAccount(f.ctx, types.PQCAccountInfo{Address: f.memberAddrs[1],
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeClassicalOnly}); err != nil {
		t.Fatal(err)
	}
	f.client.verifies = 0
	_, _, err := f.run(ctx, tx, false, false)
	wantErr(t, err, types.ErrMultisigMemberKey)
	if f.client.verifies != 0 {
		t.Fatal("verified before refusing a keyless member")
	}

	// Member 1 now holds member 0's key: one holder may not count twice.
	if err := f.k.SetPQCAccount(f.ctx, types.PQCAccountInfo{Address: f.memberAddrs[1], PublicKey: f.members[0].pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid, PossessionProven: true}); err != nil {
		t.Fatal(err)
	}
	f.members[1] = f.members[0]
	ctx, tx = f.signed(t, 0, 1)
	_, _, err = f.run(ctx, tx, false, false)
	wantErr(t, err, types.ErrMultisigMembersMismatch)
}
