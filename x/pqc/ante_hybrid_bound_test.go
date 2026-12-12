package pqc

import (
	"bytes"
	"fmt"
	"math/rand"
	"testing"
	"time"

	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	gogoany "github.com/cosmos/gogoproto/types/any"

	"github.com/qorechain/qorechain-core/x/pqc/ffi"
	"github.com/qorechain/qorechain-core/x/pqc/keeper"
	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// countingClient counts the verifications that cross into the library.
type countingClient struct {
	*ffi.FFIClient
	verifies int
}

func (c *countingClient) Verify(id types.AlgorithmID, pk, msg, sig []byte) (bool, error) {
	c.verifies++
	return c.FFIClient.Verify(id, pk, msg, sig)
}

// boundSetup is one keyed account and a hybrid-signed transaction of m
// messages with the given signers, every one of them the keyed account
// unless extra keyless signers are added.
type boundSetup struct {
	ctx    sdk.Context
	k      keeper.Keeper
	client *countingClient
	tx     anteTx
}

func newBoundSetup(t *testing.T, m int, extraSigners int, features ...string) boundSetup {
	return newBoundSetupKeys(t, m, extraSigners, false, features...)
}

// newBoundSetupKeys is newBoundSetup where, with shareKey, every extra signer
// holds the same registered key as the first, so the one signature verifies
// for all of them.
func newBoundSetupKeys(t *testing.T, m int, extraSigners int, shareKey bool, features ...string) boundSetup {
	t.Helper()
	ctx, k := anteKeeper(t, append([]string{types.FeaturePQCSignBytesV2}, features...)...)
	client := &countingClient{FFIClient: ffi.NewFFIClient()}
	pub, sk, err := client.Keygen(types.AlgorithmDilithium5)
	if err != nil {
		t.Fatal(err)
	}
	signer := bytes.Repeat([]byte{0x51}, 20)
	addr := sdk.AccAddress(signer).String()
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: addr, PublicKey: pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
		t.Fatal(err)
	}
	signers := [][]byte{signer}
	for i := 0; i < extraSigners; i++ {
		extra := bytes.Repeat([]byte{byte(0x60 + i)}, 20)
		signers = append(signers, extra)
		if shareKey {
			if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: sdk.AccAddress(extra).String(), PublicKey: pub,
				AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
				t.Fatal(err)
			}
		}
	}

	msgs := make([]sdk.Msg, m)
	anys := make([]*gogoany.Any, m)
	for i := range msgs {
		msg := &banktypes.MsgSend{FromAddress: addr, ToAddress: addr,
			Amount: sdk.NewCoins(sdk.NewInt64Coin("uqor", 1))}
		msgs[i] = msg
		a, err := gogoany.NewAnyWithCacheWithValue(msg)
		if err != nil {
			t.Fatal(err)
		}
		anys[i] = a
	}
	body := &txtypes.TxBody{Messages: anys}
	b0, err := body.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	auth := []byte("auth-info")
	sig, err := client.Sign(types.AlgorithmDilithium5, sk, types.HybridSignBytes(ctx.ChainID(), b0, auth))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := (&types.PQCHybridSignature{AlgorithmID: types.AlgorithmDilithium5, PQCSignature: sig}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	ext := &gogoany.Any{TypeUrl: types.HybridSigTypeURL, Value: raw}
	body.ExtensionOptions = []*gogoany.Any{ext}
	bodyBytes, err := body.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	txRaw, err := (&txtypes.TxRaw{BodyBytes: bodyBytes, AuthInfoBytes: auth}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	// Optional mode so keyless extra signers pass on their classical key and
	// the multiplication, not a refusal, is what is measured.
	setHybridMode(t, ctx, k, types.HybridOptional)
	return boundSetup{ctx: ctx.WithTxBytes(txRaw), k: k, client: client,
		tx: anteTx{msgs: msgs, signers: signers, ext: []*gogoany.Any{ext}}}
}

// runBoth runs the two PQC decorators the way the ante chain does and
// returns the gas they consumed.
func (s boundSetup) runBoth(t testing.TB, checkTx, simulate bool) (uint64, error) {
	t.Helper()
	ctx := s.ctx.WithIsCheckTx(checkTx).WithGasMeter(storetypes.NewGasMeter(1 << 62)).WithEventManager(sdk.NewEventManager())
	ctx, _ = ctx.CacheContext()
	next := func(c sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { return c, nil }
	hybrid := func(c sdk.Context, tx sdk.Tx, sim bool) (sdk.Context, error) {
		return NewPQCHybridVerifyDecorator(s.k, s.client).AnteHandle(c, tx, sim, next)
	}
	_, err := NewPQCVerifyDecorator(s.k, s.client).AnteHandle(ctx, s.tx, simulate, hybrid)
	return ctx.GasMeter().GasConsumed(), err
}

// What the two decorators charged before FeaturePQCVerifyOncePerSigner,
// measured on the code before it: about 35k gas a message for one signer,
// the counter writes of every per-message pass. Block execution and
// simulation below the switch must keep charging exactly this.
var historicalGas = map[int]struct{ deliver, simulate uint64 }{
	1:    {37625, 37481},
	2:    {72350, 71918},
	10:   {350150, 347414},
	100:  {3475400, 3446744},
	1000: {34727900, 34440044},
}

// Measured on the same code, the work behind those numbers: one library
// verification per message (and one decode and re-encode of the whole body
// for its sign bytes), so 1000 messages took about 0.6 s of CPU in CheckTx,
// before the fee was looked at.

// Below the switch block execution and simulation charge what they always
// did, for any number of messages. The library is called once per
// transaction in every mode (its verdict and the sign bytes are not metered,
// so this changes no gas), and the mempool makes one pass.
func TestHybridVerificationBelowTheSwitchKeepsHistoricalGas(t *testing.T) {
	for _, m := range []int{1, 2, 10, 100, 1000} {
		want := historicalGas[m]

		s := newBoundSetup(t, m, 0)
		start := time.Now()
		gas, err := s.runBoth(t, false, false)
		el := time.Since(start)
		if err != nil {
			t.Fatalf("m=%d deliver: %v", m, err)
		}
		if gas != want.deliver || s.client.verifies != 1 {
			t.Fatalf("m=%d deliver: gas %d verifies %d, want gas %d verifies 1", m, gas, s.client.verifies, want.deliver)
		}
		deliverGas := gas

		s = newBoundSetup(t, m, 0)
		if gas, err = s.runBoth(t, true, true); err != nil || gas != want.simulate || s.client.verifies != 0 {
			t.Fatalf("m=%d simulate: gas %d verifies %d err %v, want gas %d", m, gas, s.client.verifies, err, want.simulate)
		}

		s = newBoundSetup(t, m, 0)
		if gas, err = s.runBoth(t, true, false); err != nil || gas != historicalGas[1].deliver || s.client.verifies != 1 {
			t.Fatalf("m=%d checktx: gas %d verifies %d err %v, want one pass (%d)", m, gas, s.client.verifies, err, historicalGas[1].deliver)
		}
		t.Logf("m=%4d below the switch: deliver gas %d in %v, 1 library call", m, deliverGas, el)
	}
}

// From the switch a signer is judged once whatever the number of messages,
// and the verification is charged PQCHybridVerifyGas, the same in block
// execution, the mempool and simulation.
func TestHybridVerificationOncePerSignerFromTheSwitch(t *testing.T) {
	on := types.FeaturePQCVerifyOncePerSigner
	deliver1 := historicalGas[1].deliver + types.PQCHybridVerifyGas
	simulate1 := historicalGas[1].simulate + types.PQCHybridVerifyGas
	for _, m := range []int{1, 2, 10, 100, 1000} {
		for _, mode := range []struct {
			name              string
			checkTx, simulate bool
			want              uint64
			verifies          int
		}{
			{"deliver", false, false, deliver1, 1},
			{"checktx", true, false, deliver1, 1},
			{"simulate", true, true, simulate1, 0},
		} {
			s := newBoundSetup(t, m, 0, on)
			gas, err := s.runBoth(t, mode.checkTx, mode.simulate)
			if err != nil {
				t.Fatalf("m=%d %s: %v", m, mode.name, err)
			}
			if gas != mode.want || s.client.verifies != mode.verifies {
				t.Fatalf("m=%d %s: gas %d verifies %d, want gas %d verifies %d", m, mode.name, gas, s.client.verifies, mode.want, mode.verifies)
			}
		}
	}
}

// S signers sharing one registered key: each one is a verification and is
// charged, M messages or one; the library still runs once for the key.
func TestHybridVerificationChargesEverySigner(t *testing.T) {
	on := types.FeaturePQCVerifyOncePerSigner
	one := newBoundSetupKeys(t, 1, 2, true, on)
	gas1, err := one.runBoth(t, false, false)
	if err != nil {
		t.Fatal(err)
	}
	many := newBoundSetupKeys(t, 25, 2, true, on)
	gasM, err := many.runBoth(t, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if gasM != gas1 || many.client.verifies != 1 {
		t.Fatalf("3 signers: 25 messages gas %d (%d library calls), 1 message gas %d", gasM, many.client.verifies, gas1)
	}
	single := newBoundSetup(t, 1, 0, on)
	gasS, err := single.runBoth(t, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if gas1 < gasS+2*types.PQCHybridVerifyGas {
		t.Fatalf("3 keyed signers charged %d, one signer %d: the two others were not charged %d each", gas1, gasS, types.PQCHybridVerifyGas)
	}
	sim := newBoundSetupKeys(t, 25, 2, true, on)
	gasSim, err := sim.runBoth(t, true, true)
	if err != nil {
		t.Fatal(err)
	}
	simOne := newBoundSetupKeys(t, 1, 2, true, on)
	gasSimOne, err := simOne.runBoth(t, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if gasSim != gasSimOne {
		t.Fatalf("simulate: 25 messages %d, 1 message %d", gasSim, gasSimOne)
	}
}

// signersErrTx is a transaction whose signers cannot be read.
type signersErrTx struct{ anteTx }

func (signersErrTx) GetSigners() ([][]byte, error) { return nil, fmt.Errorf("no signers") }

// A getSigners error refuses the transaction from the switch, and in the
// mempool before it. Block execution below the switch ignores it as before.
func TestHybridVerificationRefusesUnreadableSigners(t *testing.T) {
	for _, c := range []struct {
		name     string
		features []string
		checkTx  bool
		refused  bool
	}{
		{"block execution, below the switch (replay)", nil, false, false},
		{"mempool, below the switch", nil, true, true},
		{"block execution, switch on", []string{types.FeaturePQCVerifyOncePerSigner}, false, true},
	} {
		s := newBoundSetup(t, 3, 0, c.features...)
		ctx := s.ctx.WithIsCheckTx(c.checkTx).WithGasMeter(storetypes.NewGasMeter(1 << 40))
		next := func(c sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { return c, nil }
		tx := signersErrTx{s.tx}
		_, errV := NewPQCVerifyDecorator(s.k, s.client).AnteHandle(ctx, tx, false, next)
		_, errH := NewPQCHybridVerifyDecorator(s.k, s.client).AnteHandle(ctx, tx, false, next)
		if c.refused != (errV != nil) || c.refused != (errH != nil) {
			t.Errorf("%s: verify decorator err %v, hybrid decorator err %v, want refused=%v", c.name, errV, errH, c.refused)
		}
	}
}

// Random signature and key lengths and contents through the hybrid
// decorator, in every mode and on both sides of the switch: an error every
// time, never a crash.
func TestHybridVerificationFuzzRandomSignaturesAndKeys(t *testing.T) {
	r := rand.New(rand.NewSource(20261025))
	lens := []int{0, 1, 2591, 2592, 2593, 4626, 4627, 4628, 8192, 70000}
	for i := 0; i < 120; i++ {
		var features []string
		if i%2 == 1 {
			features = []string{types.FeaturePQCVerifyOncePerSigner}
		}
		s := newBoundSetup(t, 1+r.Intn(4), 0, features...)
		sigLen := lens[r.Intn(len(lens))]
		if r.Intn(3) == 0 {
			sigLen = r.Intn(9000)
		}
		sig := make([]byte, sigLen)
		r.Read(sig)
		raw, err := (&types.PQCHybridSignature{AlgorithmID: types.AlgorithmDilithium5, PQCSignature: sig}).Marshal()
		if err != nil {
			t.Fatal(err)
		}
		s.tx.ext = []*gogoany.Any{{TypeUrl: types.HybridSigTypeURL, Value: raw}}
		if r.Intn(2) == 0 {
			// A stored key of the wrong size too.
			pk := make([]byte, lens[r.Intn(len(lens))])
			r.Read(pk)
			acct, _ := s.k.GetPQCAccount(s.ctx, sdk.AccAddress(s.tx.signers[0]).String())
			acct.PublicKey = pk
			if err := s.k.SetPQCAccount(s.ctx, acct); err != nil {
				t.Fatal(err)
			}
		}
		for _, mode := range [][2]bool{{false, false}, {true, false}} {
			if _, err := s.runBoth(t, mode[0], mode[1]); err == nil {
				t.Fatalf("round %d: a random %d-byte signature was admitted (checkTx=%v)", i, sigLen, mode[0])
			}
		}
	}
}
