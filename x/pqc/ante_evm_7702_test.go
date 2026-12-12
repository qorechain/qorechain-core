package pqc

import (
	"crypto/ecdsa"
	"math/big"
	"strings"
	"testing"

	"cosmossdk.io/log"
	sdkmath "cosmossdk.io/math"
	"cosmossdk.io/store"
	storemetrics "cosmossdk.io/store/metrics"
	storetypes "cosmossdk.io/store/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/holiman/uint256"

	evmtypes "github.com/cosmos/evm/x/vm/types"

	"github.com/qorechain/qorechain-core/x/pqc/keeper"
	"github.com/qorechain/qorechain-core/x/pqc/types"
)

const testEVMChainID = 9800

func init() {
	// The decorator reads the chain id from the EVM module's chain config.
	_ = evmtypes.SetChainConfig(evmtypes.DefaultChainConfig(testEVMChainID))
}

// fakeEVM is the EVM state the decorator reads: nonces and code.
type fakeEVM struct {
	nonce map[common.Address]uint64
	code  map[common.Address][]byte
}

func newFakeEVM() *fakeEVM {
	return &fakeEVM{nonce: map[common.Address]uint64{}, code: map[common.Address][]byte{}}
}

func (f *fakeEVM) GetNonce(_ sdk.Context, a common.Address) uint64 { return f.nonce[a] }
func (f *fakeEVM) GetCodeHash(_ sdk.Context, a common.Address) common.Hash {
	if c := f.code[a]; len(c) > 0 {
		return common.BytesToHash(a.Bytes()) // an address-keyed stand-in is enough here
	}
	return common.Hash{}
}
func (f *fakeEVM) GetCode(_ sdk.Context, h common.Hash) []byte {
	return f.code[common.BytesToAddress(h.Bytes())]
}

type env7702 struct {
	t       *testing.T
	ctx     sdk.Context
	k       keeper.Keeper
	evm     *fakeEVM
	signer  ethtypes.Signer
	sponsor *ecdsa.PrivateKey
}

func newEnv7702(t *testing.T, features ...string) *env7702 {
	t.Helper()
	key := storetypes.NewKVStoreKey(types.StoreKey)
	db := dbm.NewMemDB()
	cms := store.NewCommitMultiStore(db, log.NewNopLogger(), storemetrics.NewNoOpMetrics())
	cms.MountStoreWithDB(key, storetypes.StoreTypeIAVL, db)
	if err := cms.LoadLatestVersion(); err != nil {
		t.Fatal(err)
	}
	ctx := sdk.NewContext(cms, cmtproto.Header{Height: 100}, false, log.NewNopLogger())
	k := keeper.NewKeeper(codec.NewProtoCodec(codectypes.NewInterfaceRegistry()), key, nil, log.NewNopLogger())
	for _, f := range features {
		if err := k.EnableProtocolFeature(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	sponsor, _ := crypto.GenerateKey()
	e := &env7702{t: t, ctx: ctx, k: k, evm: newFakeEVM(), signer: ethtypes.NewPragueSigner(big.NewInt(testEVMChainID)), sponsor: sponsor}
	e.enrol(sponsor, true)
	return e
}

func accOf(key *ecdsa.PrivateKey) sdk.AccAddress {
	return sdk.AccAddress(crypto.PubkeyToAddress(key.PublicKey).Bytes())
}

// enrol registers a post-quantum key for the account and, if asked, opens a
// generous window.
func (e *env7702) enrol(key *ecdsa.PrivateKey, window bool) {
	e.t.Helper()
	acc := accOf(key)
	if err := e.k.SetPQCAccount(e.ctx, types.PQCAccountInfo{Address: acc.String(), PublicKey: []byte{1}}); err != nil {
		e.t.Fatal(err)
	}
	if window {
		if err := e.k.SetEVMWindow(e.ctx, acc, types.EVMAuthWindow{
			ExpiryHeight: 1000, MaxTxs: 100, MaxValue: sdkmath.NewInt(1_000_000_000_000), UsedValue: sdkmath.ZeroInt(),
		}); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (e *env7702) consent(key *ecdsa.PrivateKey, delegate common.Address, expiry uint64) {
	e.t.Helper()
	if err := e.k.SetEVMDelegationConsent(e.ctx, accOf(key), types.EVMDelegationConsent{
		Delegate: strings.ToLower(delegate.Hex()), GrantedHeight: 90, ExpiryHeight: expiry,
	}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env7702) hasConsent(key *ecdsa.PrivateKey) bool {
	_, ok := e.k.GetEVMDelegationConsent(e.ctx, accOf(key))
	return ok
}

func (e *env7702) tuple(key *ecdsa.PrivateKey, chainID uint64, delegate common.Address, nonce uint64) ethtypes.SetCodeAuthorization {
	e.t.Helper()
	a, err := ethtypes.SignSetCode(key, ethtypes.SetCodeAuthorization{ChainID: *uint256.NewInt(chainID), Address: delegate, Nonce: nonce})
	if err != nil {
		e.t.Fatal(err)
	}
	return a
}

// type4 builds a signed type-4 MsgEthereumTx from the given sender.
func (e *env7702) type4(from *ecdsa.PrivateKey, auths ...ethtypes.SetCodeAuthorization) *evmtypes.MsgEthereumTx {
	e.t.Helper()
	to := common.HexToAddress("0x00000000000000000000000000000000000000ee")
	tx, err := ethtypes.SignNewTx(from, e.signer, &ethtypes.SetCodeTx{
		ChainID: uint256.NewInt(testEVMChainID), Nonce: 0, GasTipCap: uint256.NewInt(0), GasFeeCap: uint256.NewInt(1),
		Gas: 100000, To: to, Value: uint256.NewInt(0), AuthList: auths,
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

// run passes the message through the decorator and reports the error and
// whether the context handed on carries the EVM-lane mark.
func (e *env7702) run(msg *evmtypes.MsgEthereumTx, simulate bool) (error, bool) {
	marked := false
	cache, write := e.ctx.CacheContext()
	_, err := NewEVMWindowDecorator(e.k, e.evm).AnteHandle(cache, fakeTx{msgs: []sdk.Msg{msg}}, simulate,
		func(c sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) {
			marked = types.EVMLaneAnteRan(c)
			return c, nil
		})
	if err == nil {
		write()
	}
	return err, marked
}

var allOn = []string{types.FeatureEVMPQCAuthorisationWindow, types.FeatureEVM7702AuthorityConsent}

var delegateA = common.HexToAddress("0x63c0c19a282a1B52b07dD5a65b58948A07DAE32B")
var delegateB = common.HexToAddress("0x1111111111111111111111111111111111111111")

// The sponsor's window used to be all that was checked. An
// authority with no post-quantum key, or with one but no consent, or with a
// consent to something else or an expired one, is refused.
func TestEVM7702AuthorityNeedsItsOwnConsent(t *testing.T) {
	victim, _ := crypto.GenerateKey()

	e := newEnv7702(t, allOn...)
	if err, _ := e.run(e.type4(e.sponsor, e.tuple(victim, testEVMChainID, delegateA, 0)), false); err == nil ||
		!types.ErrNoEVMDelegationConsent.Is(err) || !strings.Contains(err.Error(), "post-quantum key") {
		t.Fatalf("authority without a post-quantum key: %v", err)
	}

	e.enrol(victim, false)
	if err, _ := e.run(e.type4(e.sponsor, e.tuple(victim, testEVMChainID, delegateA, 0)), false); err == nil {
		t.Fatal("authority without consent was admitted")
	}

	e.consent(victim, delegateB, 500)
	if err, _ := e.run(e.type4(e.sponsor, e.tuple(victim, testEVMChainID, delegateA, 0)), false); err == nil {
		t.Fatal("consent to another delegate was accepted")
	}

	e.consent(victim, delegateA, 99) // expired: the block is 100
	if err, _ := e.run(e.type4(e.sponsor, e.tuple(victim, testEVMChainID, delegateA, 0)), false); err == nil {
		t.Fatal("an expired consent was accepted")
	}
}

// The legitimate sponsored flow: the authority consents, a sponsor sends the
// type-4 transaction and pays from its own window. The consent is used up, so
// the same tuple cannot come back.
func TestEVM7702SponsoredDelegationWithConsent(t *testing.T) {
	e := newEnv7702(t, allOn...)
	victim, _ := crypto.GenerateKey()
	e.enrol(victim, false)
	e.consent(victim, delegateA, 500)

	msg := e.type4(e.sponsor, e.tuple(victim, testEVMChainID, delegateA, 0))
	err, marked := e.run(msg, false)
	if err != nil || !marked {
		t.Fatalf("consented sponsored delegation: err=%v marked=%v", err, marked)
	}
	if e.hasConsent(victim) {
		t.Fatal("the consent was not used up")
	}
	w, _ := e.k.GetEVMWindow(e.ctx, accOf(e.sponsor))
	if w.UsedTxs != 1 || !w.UsedValue.Equal(sdkmath.NewInt(1)) { // fee 100000 wei rounds up to 1 uqor
		t.Fatalf("the sponsor's window was not charged: %+v", w)
	}
	if _, found := e.k.GetEVMWindow(e.ctx, accOf(victim)); found {
		t.Fatal("the authority was given a window")
	}
	if err, _ := e.run(msg, false); err == nil {
		t.Fatal("the same tuple was admitted again without fresh consent")
	}
}

// Tuples that execution would skip install nothing: they need no consent and
// must not burn one (review hole 4). Wrong chain, wrong nonce, and an authority
// that carries contract code.
func TestEVM7702SkippedTuplesDoNotBurnConsent(t *testing.T) {
	e := newEnv7702(t, allOn...)
	victim, _ := crypto.GenerateKey()
	e.enrol(victim, false)
	e.consent(victim, delegateA, 500)
	e.evm.nonce[crypto.PubkeyToAddress(victim.PublicKey)] = 3

	for name, tup := range map[string]ethtypes.SetCodeAuthorization{
		"wrong chain": e.tuple(victim, testEVMChainID+1, delegateA, 3),
		"wrong nonce": e.tuple(victim, testEVMChainID, delegateA, 4),
	} {
		if err, _ := e.run(e.type4(e.sponsor, tup), false); err != nil {
			t.Fatalf("%s: a tuple execution skips was refused: %v", name, err)
		}
		if !e.hasConsent(victim) {
			t.Fatalf("%s: a tuple execution skips burned the consent", name)
		}
	}

	contract, _ := crypto.GenerateKey()
	e.evm.code[crypto.PubkeyToAddress(contract.PublicKey)] = []byte{0x60, 0x00}
	if err, _ := e.run(e.type4(e.sponsor, e.tuple(contract, testEVMChainID, delegateA, 0)), false); err != nil {
		t.Fatalf("authority with contract code: %v", err)
	}

	// Chain id zero is valid on every chain; it needs, and uses, the consent.
	if err, _ := e.run(e.type4(e.sponsor, e.tuple(victim, 0, delegateA, 3)), false); err != nil || e.hasConsent(victim) {
		t.Fatalf("chain-id-0 tuple: err=%v consent left=%v", err, e.hasConsent(victim))
	}
}

// Self-sponsored: the mono decorator has already moved the sender's nonce from N
// to N+1, so the tuple carries N+1, and it is recognised as taking effect.
func TestEVM7702SelfSponsoredTupleCarriesNoncePlusOne(t *testing.T) {
	e := newEnv7702(t, allOn...)
	self := e.sponsor
	e.consent(self, delegateA, 500)
	e.evm.nonce[crypto.PubkeyToAddress(self.PublicKey)] = 8 // N=7, after the ante's increment

	if err, _ := e.run(e.type4(self, e.tuple(self, testEVMChainID, delegateA, 7)), false); err != nil || !e.hasConsent(self) {
		t.Fatalf("tuple at N is skipped by execution and must leave the consent: err=%v", err)
	}
	if err, _ := e.run(e.type4(self, e.tuple(self, testEVMChainID, delegateA, 8)), false); err != nil || e.hasConsent(self) {
		t.Fatalf("tuple at N+1 takes effect and uses the consent: err=%v left=%v", err, e.hasConsent(self))
	}
}

// Clearing a delegation (the zero address) needs consent like installing one.
func TestEVM7702ClearingNeedsConsent(t *testing.T) {
	e := newEnv7702(t, allOn...)
	victim, _ := crypto.GenerateKey()
	e.enrol(victim, false)
	e.evm.code[crypto.PubkeyToAddress(victim.PublicKey)] = ethtypes.AddressToDelegation(delegateA)

	if err, _ := e.run(e.type4(e.sponsor, e.tuple(victim, testEVMChainID, common.Address{}, 0)), false); err == nil {
		t.Fatal("clearing without consent was admitted")
	}
	e.consent(victim, common.Address{}, 500)
	if err, _ := e.run(e.type4(e.sponsor, e.tuple(victim, testEVMChainID, common.Address{}, 0)), false); err != nil {
		t.Fatalf("consented clear: %v", err)
	}
}

// At most eight authorizations, and one per authority.
func TestEVM7702TupleCapAndDuplicates(t *testing.T) {
	e := newEnv7702(t, allOn...)
	var auths []ethtypes.SetCodeAuthorization
	for i := 0; i < types.MaxEVMAuthorizationsPerTx+1; i++ {
		k, _ := crypto.GenerateKey()
		auths = append(auths, e.tuple(k, testEVMChainID+1, delegateA, 0))
	}
	if err, _ := e.run(e.type4(e.sponsor, auths...), false); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Fatalf("nine authorizations: %v", err)
	}
	if err, _ := e.run(e.type4(e.sponsor, auths[:types.MaxEVMAuthorizationsPerTx]...), false); err != nil {
		t.Fatalf("eight authorizations: %v", err)
	}

	victim, _ := crypto.GenerateKey()
	e.enrol(victim, false)
	e.consent(victim, delegateA, 500)
	dup := []ethtypes.SetCodeAuthorization{e.tuple(victim, testEVMChainID, delegateA, 0), e.tuple(victim, testEVMChainID, delegateA, 1)}
	if err, _ := e.run(e.type4(e.sponsor, dup...), false); err == nil || !strings.Contains(err.Error(), "more than one") {
		t.Fatalf("duplicate authority: %v", err)
	}
	if !e.hasConsent(victim) {
		t.Fatal("a refused transaction used up the consent")
	}
}

// Below the plan height the decorator behaves as before: a type-4 transaction
// is admitted on the sender's window alone and no consent is consulted. And
// simulation is never refused.
func TestEVM7702ConsentWaitsForTheFeature(t *testing.T) {
	e := newEnv7702(t, types.FeatureEVMPQCAuthorisationWindow)
	victim, _ := crypto.GenerateKey()
	e.consent(victim, delegateA, 500)
	if err, marked := e.run(e.type4(e.sponsor, e.tuple(victim, testEVMChainID, delegateA, 0)), false); err != nil || !marked {
		t.Fatalf("feature off: err=%v marked=%v", err, marked)
	}
	if !e.hasConsent(victim) {
		t.Fatal("feature off: a consent was consulted and used")
	}

	on := newEnv7702(t, allOn...)
	if err, marked := on.run(on.type4(on.sponsor, on.tuple(victim, testEVMChainID, delegateA, 0)), true); err != nil || !marked {
		t.Fatalf("simulation: err=%v marked=%v", err, marked)
	}
}

// Non-7702 transactions are untouched by the consent rule.
func TestEVM7702OtherTxTypesUnchanged(t *testing.T) {
	e := newEnv7702(t, allOn...)
	to := common.HexToAddress("0x00000000000000000000000000000000000000ee")
	tx, err := ethtypes.SignNewTx(e.sponsor, e.signer, &ethtypes.DynamicFeeTx{
		ChainID: big.NewInt(testEVMChainID), GasTipCap: big.NewInt(0), GasFeeCap: big.NewInt(1), Gas: 21000, To: &to, Value: big.NewInt(0),
	})
	if err != nil {
		t.Fatal(err)
	}
	msg := &evmtypes.MsgEthereumTx{}
	if err := msg.FromSignedEthereumTx(tx, e.signer); err != nil {
		t.Fatal(err)
	}
	if err, _ := e.run(msg, false); err != nil {
		t.Fatalf("dynamic-fee transaction: %v", err)
	}
}

// MsgAuthorizeEVMDelegation and MsgClearEVMDelegation are not in any
// post-quantum exemption: they inherit the ML-DSA requirement, which is the
// whole point of the consent.
func TestEVM7702MessagesAreNotExempt(t *testing.T) {
	for _, m := range []sdk.Msg{&types.MsgAuthorizeEVMDelegation{}, &types.MsgClearEVMDelegation{}} {
		tx := fakeTx{msgs: []sdk.Msg{m}}
		if txIsKeyMaintenanceOnly(tx) || txIsRegistrationOnly(tx) {
			t.Fatalf("%T is exempt from the post-quantum signature", m)
		}
	}
}
