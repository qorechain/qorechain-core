package types

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

func TestQCBDefaultsValidate(t *testing.T) {
	for _, chain := range []string{QCBMainnetChainID, QCBTestnetChainID} {
		if err := ValidateQCBParams(DefaultQCBParams(chain)); err != nil {
			t.Fatalf("%s params: %v", chain, err)
		}
		for _, r := range DefaultQCBRoutes(chain) {
			if err := ValidateQCBRoute(r); err != nil {
				t.Fatalf("%s route %s: %v", chain, r.Route, err)
			}
			if r.Status != QCBStatusPending || r.DepositsOpen || r.WithdrawalsOpen {
				t.Fatalf("default route %s is not closed", r.Route)
			}
		}
	}
	if QCBCounterpartyChainID(QCBRouteEthereum, QCBMainnetChainID) != 1 ||
		QCBCounterpartyChainID(QCBRouteEthereum, QCBTestnetChainID) != 11155111 ||
		QCBCounterpartyChainID(QCBRouteSolana, QCBMainnetChainID) != QCBSolanaMainnetChainID {
		t.Fatal("counterparty chain ids")
	}
}

func TestQCBMainnetDepositsFirst(t *testing.T) {
	p := DefaultQCBParams(QCBMainnetChainID)
	if p.OutboundEnabled || p.WqorEnabled {
		t.Fatal("mainnet default opens outbound or wQOR")
	}
	p.OutboundEnabled = true
	if err := ValidateQCBParamsFor(QCBMainnetChainID, p); err == nil {
		t.Fatal("mainnet outbound accepted in v3.2.9")
	}
	p = DefaultQCBParams(QCBMainnetChainID)
	p.WqorEnabled = true
	if err := ValidateQCBParamsFor(QCBMainnetChainID, p); err == nil {
		t.Fatal("mainnet wQOR accepted in v3.2.9")
	}
	d := DefaultQCBParams(QCBTestnetChainID)
	if !d.OutboundEnabled || !d.WqorEnabled || ValidateQCBParamsFor(QCBTestnetChainID, d) != nil {
		t.Fatal("diana defaults")
	}
}

func TestQCBBetaTemplatesValidate(t *testing.T) {
	for _, tpl := range QCBBetaAssetTemplates() {
		a := tpl.Asset
		a.Token = ZeroHex32
		if err := ValidateQCBAsset(a); err != nil {
			t.Fatalf("%s/%s: %v", tpl.Route, tpl.Symbol, err)
		}
	}
}

func TestQCBRouteValidationNegative(t *testing.T) {
	acc := sdk.AccAddress(make([]byte, 20)).String()
	good := DefaultQCBRoutes(QCBMainnetChainID)[0]
	acc2 := sdk.AccAddress(bytesOf(1, 20)).String()
	good.Committee = []QCBCommitteeMember{{Account: acc, Key: strings.Repeat("ab", 20), PqKey: strings.Repeat("cd", 32)},
		{Account: acc2, Key: strings.Repeat("ac", 20), PqKey: strings.Repeat("ce", 32)}}
	good.PqCommitteeThreshold = 2
	good.CommitteeThreshold = 2
	if err := ValidateQCBRoute(good); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*QCBRoute){
		"wormhole verifier":     func(r *QCBRoute) { r.Verifier = "wormhole" },
		"light client verifier": func(r *QCBRoute) { r.Verifier = "light_client" },
		"l2 anchored":           func(r *QCBRoute) { r.Verifier = "l2_anchored" },
		"wide evm vault":        func(r *QCBRoute) { r.Vault = strings.Repeat("ff", 32) },
		"wrong kind":            func(r *QCBRoute) { r.Kind = QCBKindSVM },
		"svm key on evm":        func(r *QCBRoute) { r.Committee[0].Key = strings.Repeat("ab", 32) },
		"threshold > committee": func(r *QCBRoute) { r.CommitteeThreshold = 3 },
		"min below threshold":   func(r *QCBRoute) { r.MinAttestors = 1; r.AttestationThreshold = 2 },
		"unknown route":         func(r *QCBRoute) { r.Route = "avalanche" },
		"zero chain id":         func(r *QCBRoute) { r.CounterpartyChainId = 0 },
		"bad status":            func(r *QCBRoute) { r.Status = "ACTIVE" },
		"missing pq key":        func(r *QCBRoute) { r.Committee[0].PqKey = "" },
		"pq threshold zero":     func(r *QCBRoute) { r.PqCommitteeThreshold = 0 },
		"pq threshold one":      func(r *QCBRoute) { r.PqCommitteeThreshold = 1 },
		"pq above classical":    func(r *QCBRoute) { r.CommitteeThreshold = 1; r.PqCommitteeThreshold = 2 },
		"no committee, pq one":  func(r *QCBRoute) { r.Committee = nil; r.PqCommitteeThreshold = 1 },
		"duplicate guardian":    func(r *QCBRoute) { r.Guardians = []string{acc, acc} },
		// An upper-case alias is the same account.
		"guardian alias":      func(r *QCBRoute) { r.Guardians = []string{acc, strings.ToUpper(acc)} },
		"committee alias":     func(r *QCBRoute) { r.Committee[1].Account = strings.ToUpper(acc) },
		"upper-case guardian": func(r *QCBRoute) { r.Guardians = []string{strings.ToUpper(acc2)} },
	}
	for name, mut := range cases {
		r := good
		r.Committee = append([]QCBCommitteeMember{}, good.Committee...)
		mut(&r)
		if err := ValidateQCBRoute(r); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestQCBRecipientAccount(t *testing.T) {
	var r [32]byte
	if _, err := QCBRecipientAccount(r); err == nil {
		t.Fatal("zero recipient accepted")
	}
	r[31] = 1
	if a, err := QCBRecipientAccount(r); err != nil || len(a) != 20 {
		t.Fatal("20-byte recipient refused")
	}
	r[0] = 1
	if _, err := QCBRecipientAccount(r); err == nil {
		t.Fatal("32-byte recipient accepted")
	}
}

// Release review: only diana opens by default; mainnet and any other chain
// id get the strict values; only mainnet refuses opening them in v3.2.9.
func TestQCBNetworkDefaultsFailClosed(t *testing.T) {
	strict := DefaultQCBParams(QCBMainnetChainID)
	for _, chain := range []string{QCBMainnetChainID, "qorechain-devqcb", "some-fork-1", ""} {
		p := DefaultQCBParams(chain)
		if p.OutboundEnabled || p.WqorEnabled || p.ChallengePeriodSecs != strict.ChallengePeriodSecs ||
			p.WithdrawExpirySecs != strict.WithdrawExpirySecs || p.RefundGraceSecs != strict.RefundGraceSecs {
			t.Fatalf("%q defaults are not the strict mainnet values: %+v", chain, p)
		}
		if err := ValidateQCBParamsFor(chain, p); err != nil {
			t.Fatalf("%q: %v", chain, err)
		}
	}
	d := DefaultQCBParams(QCBTestnetChainID)
	if !d.OutboundEnabled || !d.WqorEnabled || d.ChallengePeriodSecs != 600 {
		t.Fatalf("diana defaults: %+v", d)
	}
	// Only diana can open outbound and wQOR; mainnet and
	// every other chain id (a re-genesis, a fork, a devnet) cannot.
	open := strict
	open.OutboundEnabled, open.WqorEnabled = true, true
	for _, chain := range []string{QCBMainnetChainID, "qorechain-vladi-2", "qorechain-devqcb"} {
		if err := ValidateQCBParamsFor(chain, open); err == nil {
			t.Fatalf("%s opened outbound", chain)
		}
	}
	if err := ValidateQCBParamsFor(QCBTestnetChainID, open); err != nil {
		t.Fatal(err)
	}
	// Counterparty ids are pinned: mainnet ids everywhere but diana.
	for _, chain := range []string{QCBMainnetChainID, "qorechain-vladi-2"} {
		r := DefaultQCBRoutes(chain)[0]
		if r.CounterpartyChainId != 1 || ValidateQCBRouteFor(chain, r) != nil {
			t.Fatalf("%s ethereum id %d", chain, r.CounterpartyChainId)
		}
		r.CounterpartyChainId = 11155111
		if ValidateQCBRouteFor(chain, r) == nil {
			t.Fatalf("%s accepted Sepolia", chain)
		}
	}
	dr := DefaultQCBRoutes(QCBTestnetChainID)[0]
	if dr.CounterpartyChainId != 11155111 || ValidateQCBRouteFor(QCBTestnetChainID, dr) != nil {
		t.Fatal("diana ethereum is Sepolia")
	}
	dr.CounterpartyChainId = 1
	if ValidateQCBRouteFor(QCBTestnetChainID, dr) == nil {
		t.Fatal("diana accepted mainnet Ethereum")
	}
}

// Contracts decisions 2026-11-16: committee at most 8; native SOL withdrawals
// at least the rent-exempt minimum.
func TestQCBCommitteeCapAndSolMinimum(t *testing.T) {
	r := DefaultQCBRoutes(QCBTestnetChainID)[1]
	r.Committee = nil
	for i := 0; i < 9; i++ {
		r.Committee = append(r.Committee, QCBCommitteeMember{
			Account: sdk.AccAddress(bytes.Repeat([]byte{byte(i + 1)}, 20)).String(),
			Key:     strings.Repeat(fmt.Sprintf("%02x", i+1), 20),
			PqKey:   strings.Repeat(fmt.Sprintf("%02x", i+101), 32),
		})
	}
	r.CommitteeThreshold, r.PqCommitteeThreshold = 5, 2
	if err := ValidateQCBRoute(r); err == nil {
		t.Fatal("9-member committee accepted")
	}
	r.Committee = r.Committee[:8]
	if err := ValidateQCBRoute(r); err != nil {
		t.Fatalf("8-member committee refused: %v", err)
	}
	sol := QCBAsset{Route: QCBRouteSolana, Token: ZeroHex32, Symbol: "SOL", Decimals: 9, Enabled: true,
		MinWithdraw: "890879", WithdrawFee: "0", MaxPerTransferIn: "1", MaxPerTransferOut: "1",
		DailyIn: "1", DailyOut: "1", MaxMinted: "1", LargeDepositThreshold: "1"}
	if ValidateQCBAsset(sol) == nil {
		t.Fatal("SOL minimum below rent-exempt accepted")
	}
	sol.MinWithdraw = "890880"
	if err := ValidateQCBAsset(sol); err != nil {
		t.Fatalf("SOL at the rent-exempt minimum refused: %v", err)
	}
	usdc := sol
	usdc.Token, usdc.Symbol, usdc.Decimals, usdc.MinWithdraw = strings.Repeat("ab", 32), "USDC", 6, "10"
	if err := ValidateQCBAsset(usdc); err != nil {
		t.Fatalf("SPL asset needs no SOL minimum: %v", err)
	}
}

func bytesOf(b byte, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}
