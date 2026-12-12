package types

import (
	"context"
	"fmt"
	"strings"

	"cosmossdk.io/errors"
	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// QCB (v3.2.9) state types, defaults and stateless rules. The keeper is in the
// proprietary repo; everything a client or the off-chain services need to
// build a valid message is here.

// QCB errors.
var (
	ErrQCBNotEnabled         = errors.Register(ModuleName, 40, "QCB is not enabled at this height")
	ErrQCBInvalidRoute       = errors.Register(ModuleName, 41, "invalid QCB route")
	ErrQCBInvalidAsset       = errors.Register(ModuleName, 42, "invalid QCB asset")
	ErrQCBRouteClosed        = errors.Register(ModuleName, 43, "QCB route is not open for this direction")
	ErrQCBDepositMismatch    = errors.Register(ModuleName, 44, "QCB attestation does not match the stored deposit")
	ErrQCBDuplicate          = errors.Register(ModuleName, 45, "QCB duplicate attestation or record")
	ErrQCBBadState           = errors.Register(ModuleName, 46, "QCB record is not in a state that allows this")
	ErrQCBLimit              = errors.Register(ModuleName, 47, "QCB limit exceeded")
	ErrQCBNotAttestor        = errors.Register(ModuleName, 48, "signer is not an authorised QCB attestor for this route")
	ErrQCBNotCommittee       = errors.Register(ModuleName, 49, "signer is not a committee member of this route")
	ErrQCBBadSignature       = errors.Register(ModuleName, 50, "invalid QCB signature")
	ErrQCBUnauthorized       = errors.Register(ModuleName, 51, "unauthorised QCB change")
	ErrQCBNotPQCSigner       = errors.Register(ModuleName, 52, "bridge messages need the signer's verified post-quantum signature")
	ErrQCBVerifierRefused    = errors.Register(ModuleName, 53, "verifier cannot be used from v3.2.9 until its fixes are in")
	ErrQCBLegacyPathClosed   = errors.Register(ModuleName, 54, "the legacy bridge path is closed from v3.2.9; use the QCB messages")
	ErrQCBRefundNotYet       = errors.Register(ModuleName, 55, "QCB refund is not allowed yet")
	ErrQCBInvalidMsg         = errors.Register(ModuleName, 56, "invalid QCB message")
	ErrQCBNotFound           = errors.Register(ModuleName, 57, "QCB record not found")
	ErrQCBActivationRefused  = errors.Register(ModuleName, 58, "QCB route cannot be activated")
	ErrQCBInvariantViolation = errors.Register(ModuleName, 59, "QCB accounting invariant violated")
)

// QCB store prefixes. All under the bridge store, all new in v3.2.9.
var (
	QCBParamsKey           = []byte("qcb/params")
	QCBRoutePrefix         = []byte("qcb/route/")
	QCBAssetPrefix         = []byte("qcb/asset/")       // route/tokenhex
	QCBAssetStatePrefix    = []byte("qcb/asset-state/") // route/tokenhex
	QCBDepositPrefix       = []byte("qcb/deposit/")     // id hex
	QCBWithdrawalPrefix    = []byte("qcb/withdrawal/")  // digest hex
	QCBPendingChangePrefix = []byte("qcb/change/")      // BE64 id
	QCBChangeCounterKey    = []byte("qcb/change-counter")
	QCBQueuePrefix         = []byte("qcb/queue/")  // BE64 unix ‖ kind byte ‖ id
	QCBAttestorSeenPrefix  = []byte("qcb/seen/")   // subject ‖ kind ‖ attestor
	QCBWithdrawalByRoute   = []byte("qcb/wroute/") // route ‖ '/' ‖ BE64 nonce -> withdrawal id
	QCBRatePrefix          = []byte("qcb/rate/")   // kind ‖ '/' ‖ account -> BE64 height ‖ BE32 count
	// Deposit votes before a quorum: one candidate payload per
	// (id, digest), one vote per (id, digest, attestor).
	QCBDepositCandPrefix = []byte("qcb/dcand/")   // id ‖ '/' ‖ digest -> QCBDepositData
	QCBDepositVotePrefix = []byte("qcb/dvote/")   // id ‖ '/' ‖ digest ‖ '/' ‖ attestor -> QCBAttestationRecord
	QCBDepositProvenPfx  = []byte("qcb/dproven/") // id -> keccak of the light-client-proven fields
)

// QCB route status, verifier and record states.
const (
	QCBStatusPending = "pending"
	QCBStatusActive  = "active"
	QCBStatusPaused  = "paused"

	QCBVerifierPQCCommittee = "pqc_committee"

	QCBDepositPending    = "pending"
	QCBDepositAttested   = "attested"
	QCBDepositChallenged = "challenged"
	QCBDepositMinted     = "minted"
	QCBDepositRejected   = "rejected"
	// QCBDepositUndeliverable: the recipient cannot receive funds (a module
	// or blocked address); it is not retried.
	QCBDepositUndeliverable = "undeliverable"
	// QCBDepositInvalid: the stored record could not be processed (a
	// malformed field reached the end blocker); it is skipped, never panics
	// the chain, and governance rejects it to free the id.
	QCBDepositInvalid = "invalid"

	QCBWithdrawalPending    = "pending"
	QCBWithdrawalAuthorized = "authorized"
	QCBWithdrawalSigned     = "signed"
	QCBWithdrawalExecuted   = "executed"
	QCBWithdrawalRefunded   = "refunded"

	QCBChangeRoute = "route"
	QCBChangeAsset = "asset"

	QCBGuardianPause            = "pause"
	QCBGuardianCloseDeposits    = "close_deposits"
	QCBGuardianCloseWithdrawals = "close_withdrawals"
	QCBGuardianChallenge        = "challenge"
)

// QCB events.
const (
	EventQCBDepositAttested       = "qcb_deposit_attested"
	EventQCBDepositMinted         = "qcb_deposit_minted"
	EventQCBDepositChallengeStart = "qcb_deposit_challenge_started"
	EventQCBDepositChallenged     = "qcb_deposit_challenged"
	EventQCBDepositRejected       = "qcb_deposit_rejected"
	EventQCBWithdrawalRequested   = "qcb_withdrawal_requested"
	EventQCBWithdrawalAuthorized  = "qcb_withdrawal_authorized"
	EventQCBReleaseSignature      = "qcb_release_signature"
	EventQCBWithdrawalSigned      = "qcb_withdrawal_signed"
	EventQCBWithdrawalExecuted    = "qcb_withdrawal_executed"
	EventQCBWithdrawalRefunded    = "qcb_withdrawal_refunded"
	EventQCBChangeQueued          = "qcb_change_queued"
	EventQCBChangeApplied         = "qcb_change_applied"
	EventQCBChangeCancelled       = "qcb_change_cancelled"
	EventQCBGuardianAction        = "qcb_guardian_action"
	EventQCBAttestation           = "qcb_attestation"
	EventQCBDepositConflict       = "qcb_deposit_conflict"
	EventQCBDepositUndeliverable  = "qcb_deposit_undeliverable"
	EventQCBWithdrawalCancelReq   = "qcb_withdrawal_cancel_requested"
)

// Network chain ids.
const (
	QCBMainnetChainID = "qorechain-vladi"
	QCBTestnetChainID = "qorechain-diana"
)

// QCB route names and counterparty chain ids (QCB-WIRE-SPEC 1.2).
const (
	QCBRouteEthereum = "ethereum"
	QCBRouteBase     = "base"
	QCBRouteBSC      = "bsc"
	QCBRouteSolana   = "solana"

	QCBSolanaMainnetChainID uint64 = 1399811149
	QCBSolanaDevnetChainID  uint64 = 1399811150
)

// QCBRouteNames are the routes v3.2.9 knows, in a fixed order.
func QCBRouteNames() []string {
	return []string{QCBRouteEthereum, QCBRouteBase, QCBRouteBSC, QCBRouteSolana}
}

// IsQCBRoute reports whether name is one of the QCB routes.
func IsQCBRoute(name string) bool {
	for _, r := range QCBRouteNames() {
		if r == name {
			return true
		}
	}
	return false
}

// QCBIsMainnet reports the public mainnet, where v3.2.9 refuses the outbound
// path and wQOR outright (deposits-first).
func QCBIsMainnet(chainID string) bool { return chainID == QCBMainnetChainID }

// QCBIsOpenTestnet reports the public testnet (diana), the one network whose
// defaults open everything. Every other chain id, devnets, forks and new
// chains included, gets the strict mainnet defaults: an unknown network must
// fail closed (release review). Governance may open them later there.
func QCBIsOpenTestnet(chainID string) bool { return chainID == QCBTestnetChainID }

// QCBIsStrict reports every network that is not the public testnet. Review
// Such a network uses the mainnet counterparty chain ids and
// can never open the outbound path or wQOR in v3.2.9, whatever governance
// sets, so a re-genesis or fork under a new chain id fails closed.
func QCBIsStrict(chainID string) bool { return !QCBIsOpenTestnet(chainID) }

// DefaultQCBParams are the params the v3.2.9 upgrade writes. Governance can
// change every value.
func DefaultQCBParams(chainID string) QCBParams {
	p := QCBParams{
		RequirePqcSubmitter: true,
		TimelockSecs:        48 * 3600,
		MaxQueuePerBlock:    50,
		FeeBurnBps:          2000,

		MaxWithdrawalsPerAccountPerBlock:  3,
		MaxNewDepositsPerAttestorPerBlock: 50,
		DepositVoteTtlSecs:                7 * 24 * 3600,
		MaxOpenVotesPerAttestor:           500,
	}
	if !QCBIsOpenTestnet(chainID) {
		p.ChallengePeriodSecs = 12 * 3600
		p.WithdrawExpirySecs = 7 * 24 * 3600
		p.RefundGraceSecs = 3600
	} else {
		p.ChallengePeriodSecs = 600
		p.WithdrawExpirySecs = 24 * 3600
		p.RefundGraceSecs = 600
		// diana runs both directions and wQOR. Only diana.
		p.OutboundEnabled = true
		p.WqorEnabled = true
	}
	return p
}

// ValidateQCBParamsFor adds the per-network rules: in v3.2.9 mainnet is
// deposits-first and has no wQOR; both open in a later release.
func ValidateQCBParamsFor(chainID string, p QCBParams) error {
	if err := ValidateQCBParams(p); err != nil {
		return err
	}
	if QCBIsStrict(chainID) && (p.OutboundEnabled || p.WqorEnabled) {
		return ErrQCBInvalidMsg.Wrap("outbound and wQOR are open only on qorechain-diana in v3.2.9 (mainnet and any other chain id are deposits-first)")
	}
	return nil
}

// ValidateQCBParams checks a params value.
func ValidateQCBParams(p QCBParams) error {
	// Decision 5, "no PQC exceptions anywhere" (review I5): the submitter
	// rule cannot be switched off by a param change.
	if !p.RequirePqcSubmitter {
		return ErrQCBInvalidMsg.Wrap("require_pqc_submitter must stay true")
	}
	if p.TimelockSecs < 3600 || p.TimelockSecs > 30*24*3600 {
		return ErrQCBInvalidMsg.Wrap("timelock_secs must be between 1 h and 30 days")
	}
	if p.ChallengePeriodSecs > 30*24*3600 {
		return ErrQCBInvalidMsg.Wrap("challenge_period_secs above 30 days")
	}
	if p.WithdrawExpirySecs < 3600 || p.WithdrawExpirySecs > 60*24*3600 {
		return ErrQCBInvalidMsg.Wrap("withdraw_expiry_secs must be between 1 h and 60 days")
	}
	if p.RefundGraceSecs > 7*24*3600 {
		return ErrQCBInvalidMsg.Wrap("refund_grace_secs above 7 days")
	}
	if p.MaxWithdrawalsPerAccountPerBlock < 1 || p.MaxWithdrawalsPerAccountPerBlock > 1000 ||
		p.MaxNewDepositsPerAttestorPerBlock < 1 || p.MaxNewDepositsPerAttestorPerBlock > 10000 {
		return ErrQCBInvalidMsg.Wrap("per-account rate limits must be at least 1 (withdrawals at most 1000, deposits at most 10000)")
	}
	if p.DepositVoteTtlSecs < 3600 || p.DepositVoteTtlSecs > 60*24*3600 {
		return ErrQCBInvalidMsg.Wrap("deposit_vote_ttl_secs must be between 1 h and 60 days")
	}
	if p.MaxOpenVotesPerAttestor < 1 || p.MaxOpenVotesPerAttestor > 100000 {
		return ErrQCBInvalidMsg.Wrap("max_open_votes_per_attestor must be between 1 and 100000")
	}
	if p.FeeBurnBps > 10000 {
		return ErrQCBInvalidMsg.Wrap("fee_burn_bps above 10000")
	}
	if p.MaxQueuePerBlock < 1 || p.MaxQueuePerBlock > 500 {
		return ErrQCBInvalidMsg.Wrap("max_queue_per_block must be between 1 and 500")
	}
	if p.FeeCollector != "" {
		if err := QCBCanonicalAccount(p.FeeCollector); err != nil {
			return ErrQCBInvalidMsg.Wrapf("fee_collector: %v", err)
		}
	}
	return nil
}

// QCBCounterpartyChainID is the numeric id of a route on a network.
func QCBCounterpartyChainID(route, chainID string) uint64 {
	main := QCBIsStrict(chainID)
	pick := func(m, t uint64) uint64 {
		if main {
			return m
		}
		return t
	}
	switch route {
	case QCBRouteEthereum:
		return pick(1, 11155111)
	case QCBRouteBase:
		return pick(8453, 84532)
	case QCBRouteBSC:
		return pick(56, 97)
	case QCBRouteSolana:
		return pick(QCBSolanaMainnetChainID, QCBSolanaDevnetChainID)
	}
	return 0
}

// QCBRouteKind is the counterparty family of a route.
func QCBRouteKind(route string) string {
	if route == QCBRouteSolana {
		return QCBKindSVM
	}
	return QCBKindEVM
}

// ZeroHex32 is the canonical all-zero value.
var ZeroHex32 = strings.Repeat("0", 64)

// DefaultQCBRoutes are the routes the v3.2.9 upgrade writes: all pending,
// both directions closed, no vault, no committee.
func DefaultQCBRoutes(chainID string) []QCBRoute {
	out := make([]QCBRoute, 0, 4)
	for _, r := range QCBRouteNames() {
		out = append(out, QCBRoute{
			Route:                r,
			Kind:                 QCBRouteKind(r),
			CounterpartyChainId:  QCBCounterpartyChainID(r, chainID),
			Vault:                ZeroHex32,
			Status:               QCBStatusPending,
			Verifier:             QCBVerifierPQCCommittee,
			AttestationThreshold: 5,
			MinAttestors:         7,
			CommitteeThreshold:   5,
			PqCommitteeThreshold: 2,
			NextWithdrawalNonce:  1,
		})
	}
	return out
}

// ValidateQCBRoute checks a route's own fields. Activation preconditions
// that need state (registered attestors, assets) are the keeper's.
func ValidateQCBRoute(r QCBRoute) error {
	if !IsQCBRoute(r.Route) {
		return ErrQCBInvalidRoute.Wrapf("unknown route %q", r.Route)
	}
	if r.Kind != QCBRouteKind(r.Route) {
		return ErrQCBInvalidRoute.Wrapf("route %s must be kind %s", r.Route, QCBRouteKind(r.Route))
	}
	if r.CounterpartyChainId == 0 {
		return ErrQCBInvalidRoute.Wrap("counterparty_chain_id is zero")
	}
	vault, err := ParseHex32(r.Vault)
	if err != nil {
		return ErrQCBInvalidRoute.Wrapf("vault: %v", err)
	}
	if r.Kind == QCBKindEVM {
		for _, b := range vault[:12] {
			if b != 0 {
				return ErrQCBInvalidRoute.Wrap("evm vault must be a left-padded 20-byte address")
			}
		}
	}
	switch r.Status {
	case QCBStatusPending, QCBStatusActive, QCBStatusPaused:
	default:
		return ErrQCBInvalidRoute.Wrapf("status %q", r.Status)
	}
	if r.Verifier != QCBVerifierPQCCommittee {
		return ErrQCBVerifierRefused.Wrapf("verifier %q; v3.2.9 accepts only %s", r.Verifier, QCBVerifierPQCCommittee)
	}
	if r.AttestationThreshold < 1 || r.AttestationThreshold > 100 {
		return ErrQCBInvalidRoute.Wrap("attestation_threshold must be 1..100")
	}
	if r.MinAttestors < r.AttestationThreshold {
		return ErrQCBInvalidRoute.Wrap("min_attestors below attestation_threshold")
	}
	// Review I3: a quorum is at least 2 and a majority of the attestor set
	// the route requires.
	if r.AttestationThreshold < 2 || 2*r.AttestationThreshold <= r.MinAttestors {
		return ErrQCBInvalidRoute.Wrap("attestation_threshold must be at least 2 and more than half of min_attestors")
	}
	// Contracts decision (2026-11-16): at most 8 members, the most a Solana
	// release carries in one v0 transaction with an address lookup table, and
	// the same bound on every route so the vaults and QoreChain agree.
	if len(r.Committee) > QCBMaxCommittee {
		return ErrQCBInvalidRoute.Wrapf("committee above %d members", QCBMaxCommittee)
	}
	keyLen := 20
	if r.Kind == QCBKindSVM {
		keyLen = 32
	}
	seenAcc := map[string]bool{}
	seenKey := map[string]bool{}
	seenPQ := map[string]bool{}
	for i, m := range r.Committee {
		if err := QCBCanonicalAccount(m.Account); err != nil {
			return ErrQCBInvalidRoute.Wrapf("committee %d account: %v", i, err)
		}
		k, err := ParseHexBytes(m.Key)
		if err != nil || len(k) != keyLen {
			return ErrQCBInvalidRoute.Wrapf("committee %d key must be %d bytes of hex", i, keyLen)
		}
		if pk, err := ParseHexBytes(m.PqKey); err != nil || len(pk) != SLHDSAPublicKeySize {
			return ErrQCBInvalidRoute.Wrapf("committee %d pq_key must be a %d-byte SLH-DSA-SHA2-128s key in hex", i, SLHDSAPublicKeySize)
		}
		ks := strings.ToLower(strings.TrimPrefix(m.Key, "0x"))
		pqs := strings.ToLower(strings.TrimPrefix(m.PqKey, "0x"))
		if seenAcc[m.Account] || seenKey[ks] || seenPQ[pqs] {
			return ErrQCBInvalidRoute.Wrapf("committee %d repeats an account, a classical key or an SLH-DSA key", i)
		}
		seenAcc[m.Account], seenKey[ks], seenPQ[pqs] = true, true, true
	}
	if len(r.Committee) > 0 && (r.CommitteeThreshold < 1 || int(r.CommitteeThreshold) > len(r.Committee)) {
		return ErrQCBInvalidRoute.Wrap("committee_threshold must be 1..len(committee)")
	}
	// At least two SLH-DSA signatures per release, as the vaults require
	// (spec 3.4: 2 to committee_threshold), on every route, with or without
	// a committee yet.
	if r.PqCommitteeThreshold < QCBMinPQCommitteeThreshold {
		return ErrQCBInvalidRoute.Wrapf("pq_committee_threshold must be at least %d", QCBMinPQCommitteeThreshold)
	}
	if len(r.Committee) > 0 && r.PqCommitteeThreshold > r.CommitteeThreshold {
		return ErrQCBInvalidRoute.Wrap("pq_committee_threshold must be 2..committee_threshold")
	}
	if len(r.Guardians) > 16 {
		return ErrQCBInvalidRoute.Wrap("more than 16 guardians")
	}
	// The vault's own accounts it refuses as a
	// release recipient, so QoreChain refuses them at request.
	if len(r.VaultReservedRecipients) > QCBMaxReservedRecipients {
		return ErrQCBInvalidRoute.Wrapf("more than %d vault_reserved_recipients", QCBMaxReservedRecipients)
	}
	seenR := map[string]bool{}
	for i, a := range r.VaultReservedRecipients {
		c, err := CanonicalHex32(a)
		if err != nil {
			return ErrQCBInvalidRoute.Wrapf("vault_reserved_recipients %d: %v", i, err)
		}
		if seenR[c] {
			return ErrQCBInvalidRoute.Wrapf("vault_reserved_recipients %d repeated", i)
		}
		seenR[c] = true
	}
	seenG := map[string]bool{}
	for i, g := range r.Guardians {
		if err := QCBCanonicalAccount(g); err != nil {
			return ErrQCBInvalidRoute.Wrapf("guardian %d: %v", i, err)
		}
		if seenG[g] {
			return ErrQCBInvalidRoute.Wrapf("guardian %d repeated", i)
		}
		seenG[g] = true
	}
	return nil
}

// ValidateQCBRouteFor adds the network rule: the
// counterparty chain id is the one pinned for the route on this network
// (QCB-WIRE-SPEC 1.2), so no change can point mainnet at a testnet or the
// other way round.
func ValidateQCBRouteFor(chainID string, r QCBRoute) error {
	if err := ValidateQCBRoute(r); err != nil {
		return err
	}
	if want := QCBCounterpartyChainID(r.Route, chainID); r.CounterpartyChainId != want {
		return ErrQCBInvalidRoute.Wrapf("route %s on %s must use counterparty chain id %d, not %d", r.Route, chainID, want, r.CounterpartyChainId)
	}
	return nil
}

// CanonicalQCBRoute returns r with its hex fields in canonical form.
func CanonicalQCBRoute(r QCBRoute) (QCBRoute, error) {
	if err := ValidateQCBRoute(r); err != nil {
		return r, err
	}
	v, _ := CanonicalHex32(r.Vault)
	r.Vault = v
	c := make([]QCBCommitteeMember, len(r.Committee))
	for i, m := range r.Committee {
		c[i] = QCBCommitteeMember{Account: m.Account, Key: strings.ToLower(strings.TrimPrefix(m.Key, "0x")),
			PqKey: strings.ToLower(strings.TrimPrefix(m.PqKey, "0x"))}
	}
	r.Committee = c
	if len(r.VaultReservedRecipients) > 0 {
		rr := make([]string, len(r.VaultReservedRecipients))
		for i, a := range r.VaultReservedRecipients {
			rr[i], _ = CanonicalHex32(a)
		}
		r.VaultReservedRecipients = rr
	}
	return r, nil
}

// QCBMaxReservedRecipients bounds a route's vault_reserved_recipients.
const QCBMaxReservedRecipients = 8

// QCBRecipientReserved reports whether recipient (canonical hex32) is the
// route's vault or one of its reserved accounts.
func QCBRecipientReserved(r QCBRoute, recipient string) bool {
	if v, err := CanonicalHex32(r.Vault); err == nil && v == recipient {
		return true
	}
	for _, a := range r.VaultReservedRecipients {
		if c, err := CanonicalHex32(a); err == nil && c == recipient {
			return true
		}
	}
	return false
}

// QCBAmountFields are the asset's amount fields by name, for validation.
func qcbAssetAmounts(a QCBAsset) [][2]string {
	return [][2]string{
		{"min_withdraw", a.MinWithdraw}, {"withdraw_fee", a.WithdrawFee},
		{"max_per_transfer_in", a.MaxPerTransferIn}, {"max_per_transfer_out", a.MaxPerTransferOut},
		{"daily_in", a.DailyIn}, {"daily_out", a.DailyOut}, {"max_minted", a.MaxMinted},
		{"large_deposit_threshold", a.LargeDepositThreshold},
	}
}

// ValidateQCBAsset checks an asset's own fields.
func ValidateQCBAsset(a QCBAsset) error {
	if !IsQCBRoute(a.Route) {
		return ErrQCBInvalidAsset.Wrapf("unknown route %q", a.Route)
	}
	tok, err := ParseHex32(a.Token)
	if err != nil {
		return ErrQCBInvalidAsset.Wrapf("token: %v", err)
	}
	if QCBRouteKind(a.Route) == QCBKindEVM {
		for _, b := range tok[:12] {
			if b != 0 {
				return ErrQCBInvalidAsset.Wrap("evm token must be a left-padded 20-byte address")
			}
		}
	}
	if err := ValidateAsset(a.Symbol); err != nil {
		return ErrQCBInvalidAsset.Wrap(err.Error())
	}
	if a.QorNative && (a.Symbol != "QOR" || a.Decimals != 6) {
		return ErrQCBInvalidAsset.Wrap("a qor_native asset is symbol QOR with 6 decimals (uqor)")
	}
	// A SOL release to a new wallet must leave it rent-exempt, or the
	// transfer fails on Solana: the minimum withdrawal of native SOL is at
	// least 890,880 lamports (contracts decision, 2026-11-16).
	if a.Route == QCBRouteSolana && tok == ([32]byte{}) && !a.QorNative {
		if mw, err := ParseStoredAmount(a.MinWithdraw); err != nil || mw.LT(sdkmath.NewInt(QCBSolanaRentExemptLamports)) {
			return ErrQCBInvalidAsset.Wrapf("native SOL min_withdraw must be at least %d lamports", QCBSolanaRentExemptLamports)
		}
	}
	if a.Decimals > 36 {
		return ErrQCBInvalidAsset.Wrap("decimals above 36")
	}
	for _, f := range qcbAssetAmounts(a) {
		if _, err := ParseStoredAmount(f[1]); err != nil {
			return ErrQCBInvalidAsset.Wrapf("%s: %v", f[0], err)
		}
	}
	mpi, _ := ParseStoredAmount(a.MaxPerTransferIn)
	mpo, _ := ParseStoredAmount(a.MaxPerTransferOut)
	di, _ := ParseStoredAmount(a.DailyIn)
	do, _ := ParseStoredAmount(a.DailyOut)
	if mpi.GT(di) || mpo.GT(do) {
		return ErrQCBInvalidAsset.Wrap("a per-transfer cap exceeds its daily cap")
	}
	// The vault's own minimum release, when declared, bounds
	// QoreChain's minimum withdrawal from below, so no withdrawal the vault
	// would refuse for its size can be made.
	if a.VaultMinRelease != "" {
		vmr, err := ParseStoredAmount(a.VaultMinRelease)
		if err != nil {
			return ErrQCBInvalidAsset.Wrapf("vault_min_release: %v", err)
		}
		if mw, _ := ParseStoredAmount(a.MinWithdraw); mw.LT(vmr) {
			return ErrQCBInvalidAsset.Wrapf("min_withdraw %s is below the vault's minimum release %s", a.MinWithdraw, a.VaultMinRelease)
		}
	}
	// The vault's own per-release and daily release caps,
	// when declared, bound QoreChain's from above, so no withdrawal the vault
	// would refuse for its size (or for its daily cap) can be requested.
	for _, c := range [][3]string{
		{"vault_max_per_transfer_out", a.VaultMaxPerTransferOut, a.MaxPerTransferOut},
		{"vault_daily_out", a.VaultDailyOut, a.DailyOut},
	} {
		if c[1] == "" {
			continue
		}
		vcap, err := ParseStoredAmount(c[1])
		if err != nil {
			return ErrQCBInvalidAsset.Wrapf("%s: %v", c[0], err)
		}
		if own, _ := ParseStoredAmount(c[2]); own.GT(vcap) {
			return ErrQCBInvalidAsset.Wrapf("QoreChain's cap %s is above the vault's %s %s", c[2], c[0], c[1])
		}
	}
	return nil
}

// CanonicalQCBAsset returns a with its token in canonical form.
func CanonicalQCBAsset(a QCBAsset) (QCBAsset, error) {
	if err := ValidateQCBAsset(a); err != nil {
		return a, err
	}
	t, _ := CanonicalHex32(a.Token)
	a.Token = t
	return a, nil
}

// QCBMaxCommittee bounds every route's committee (QCB-WIRE-SPEC 3.4, rev 4).
const QCBMaxCommittee = 8

// QCBRefundDecisionDelaySecs is how long after expiry plus refund_grace_secs
// a withdrawal that was not cancelled is refunded (QCB-WIRE-SPEC 3.1, rev 9). The refund and its fee are decided once, at that
// point, on every not-executed attestation recorded by then, so the outcome
// does not depend on the order in which the attestations arrived. A quorum
// reached only later refunds when it is reached.
const QCBRefundDecisionDelaySecs = 600

// QCBMaxPreviousReleaseSigs bounds the replaced release signatures a
// withdrawal keeps; the oldest epoch goes first.
const QCBMaxPreviousReleaseSigs = 2 * QCBMaxCommittee

// QCBSolanaRentExemptLamports is the rent-exempt minimum of a new system
// account on Solana (0 data bytes): a SOL release below it to a new wallet
// fails, so native SOL withdrawals start there.
const QCBSolanaRentExemptLamports = 890_880

// SLH-DSA-SHA2-128s sizes (FIPS 205).
const (
	SLHDSAPublicKeySize = 32
	SLHDSASignatureSize = 7856
)

// QCBNativeQORDenom is the native QOR base denom escrowed for wQOR.
const QCBNativeQORDenom = "uqor"

// QCBAssetDenom is the QoreChain denom of an asset: native QOR for a
// qor_native asset, the wrapped denom otherwise.
func QCBAssetDenom(a QCBAsset) string {
	if a.QorNative {
		return QCBNativeQORDenom
	}
	return QCBDenom(a.Route, a.Symbol)
}

// QCBDenom is the wrapped denom of an asset: qcb/<route>/<symbol>. It has its
// own namespace, never the legacy bridge/<chain>/<asset> one, so no coin the
// legacy bridge minted can ever count as, or be burned against, QCB escrow.
func QCBDenom(route, symbol string) string { return QCBDenomPrefix + route + "/" + symbol }

// QCBMinPQCommitteeThreshold is the least number of SLH-DSA release
// signatures a route may require; the vaults refuse fewer.
const QCBMinPQCommitteeThreshold = 2

// QCBDenomPrefix is the namespace of every QCB wrapped denom.
const QCBDenomPrefix = "qcb/"

// QCBRecipientAccount turns a 32-byte recipient into a QoreChain account. In
// v3.2.9 only 20-byte accounts, left-padded, are accepted.
func QCBRecipientAccount(recipient [32]byte) (sdk.AccAddress, error) {
	for _, b := range recipient[:12] {
		if b != 0 {
			return nil, ErrInvalidDestination.Wrap("recipient must be a 20-byte account left-padded to 32 bytes")
		}
	}
	allZero := true
	for _, b := range recipient[12:] {
		if b != 0 {
			allZero = false
		}
	}
	if allZero {
		return nil, ErrInvalidDestination.Wrap("recipient is zero")
	}
	return sdk.AccAddress(append([]byte{}, recipient[12:]...)), nil
}

// QCBValidateDestination checks a withdrawal recipient for a route kind.
func QCBValidateDestination(kind string, recipient [32]byte) error {
	allZero := true
	for _, b := range recipient {
		if b != 0 {
			allZero = false
		}
	}
	if allZero {
		return ErrInvalidDestination.Wrap("recipient is zero")
	}
	if kind == QCBKindEVM {
		for _, b := range recipient[:12] {
			if b != 0 {
				return ErrInvalidDestination.Wrap("evm recipient must be a left-padded 20-byte address")
			}
		}
	}
	return nil
}

// ValidateQCBDepositData checks the attested deposit fields statelessly.
func ValidateQCBDepositData(kind string, d QCBDepositData) error {
	if d.Nonce == 0 {
		return ErrQCBInvalidMsg.Wrap("deposit nonce starts at 1")
	}
	if _, err := ParseHex32(d.Token); err != nil {
		return ErrQCBInvalidMsg.Wrapf("deposit token: %v", err)
	}
	rec, err := ParseHex32(d.Recipient)
	if err != nil {
		return ErrQCBInvalidMsg.Wrapf("deposit recipient: %v", err)
	}
	if _, err := QCBRecipientAccount(rec); err != nil {
		return err
	}
	amt, err := ParseAmount(d.Amount)
	if err != nil {
		return err
	}
	if _, err := wordUint256(amt); err != nil {
		return ErrQCBInvalidMsg.Wrap(err.Error())
	}
	ref, err := ParseHexBytes(d.SrcTxRef)
	if err != nil {
		return ErrQCBInvalidMsg.Wrapf("src_tx_ref: %v", err)
	}
	want := 32
	if kind == QCBKindSVM {
		want = 64
	}
	if len(ref) != want {
		return ErrQCBInvalidMsg.Wrapf("src_tx_ref must be %d bytes for %s", want, kind)
	}
	return nil
}

// CanonicalQCBDepositData returns d with canonical hex and amount.
func CanonicalQCBDepositData(d QCBDepositData) QCBDepositData {
	t, _ := CanonicalHex32(d.Token)
	r, _ := CanonicalHex32(d.Recipient)
	ref, _ := ParseHexBytes(d.SrcTxRef)
	amt, _ := ParseAmount(d.Amount)
	return QCBDepositData{Nonce: d.Nonce, Token: t, Recipient: r, Amount: amt.String(), SrcTxRef: fmt.Sprintf("%x", ref)}
}

// QCBU64Max bounds svm amounts.
var QCBU64Max = sdkmath.NewIntFromUint64(^uint64(0))

// QCBCanonicalAccount parses a bech32 account address and requires its
// canonical spelling. Bech32 accepts the all-upper-case
// form of the same account, and QCB keys rate limits, open votes, committee
// and guardian membership by the address string: an alias would be a second
// identity for one account. Every QCB message and route field is new in
// v3.2.9, so the refusal needs no switch.
func QCBCanonicalAccount(s string) error {
	addr, err := sdk.AccAddressFromBech32(s)
	if err != nil {
		return err
	}
	if addr.String() != s {
		return fmt.Errorf("address %q is not in its canonical form %q", s, addr.String())
	}
	return nil
}

// ---- message ValidateBasic ----

func (m MsgQCBAttest) ValidateBasic() error {
	if err := QCBCanonicalAccount(m.Attestor); err != nil {
		return ErrQCBInvalidMsg.Wrapf("attestor: %v", err)
	}
	if !IsQCBRoute(m.Route) {
		return ErrQCBInvalidRoute.Wrapf("unknown route %q", m.Route)
	}
	if _, err := ParseHex32(m.Subject); err != nil {
		return ErrQCBInvalidMsg.Wrapf("subject: %v", err)
	}
	if len(m.PQCSignature) != 4627 {
		return ErrInvalidPQCSignature.Wrapf("expected 4627-byte ML-DSA-87 signature, got %d", len(m.PQCSignature))
	}
	switch m.Kind {
	case QCBAttestDeposit:
		if m.Deposit == nil {
			return ErrQCBInvalidMsg.Wrap("deposit attestation without deposit")
		}
		return ValidateQCBDepositData(QCBRouteKind(m.Route), *m.Deposit)
	case QCBAttestWithdrawalAuthorize:
	case QCBAttestWithdrawalExecuted:
		ref, err := ParseHexBytes(m.DstTxRef)
		if err != nil || (len(ref) != 32 && len(ref) != 64) {
			return ErrQCBInvalidMsg.Wrap("dst_tx_ref must be 32 or 64 bytes of hex")
		}
	case QCBAttestWithdrawalNotExecuted:
		if m.Reason != QCBReasonExpired && m.Reason != QCBReasonCancelled && m.Reason != QCBReasonVaultStopped {
			return ErrQCBInvalidMsg.Wrap("reason must be 1 (expired), 2 (cancelled) or 3 (vault stopped)")
		}
	case QCBAttestEthCheckpoint:
		if m.Route != QCBRouteEthereum {
			return ErrQCBInvalidMsg.Wrap("checkpoint attestations are for the ethereum route only")
		}
		if m.DstTxRef != "" || m.Reason != 0 {
			return ErrQCBInvalidMsg.Wrap("a checkpoint attestation carries only its subject")
		}
	default:
		return ErrQCBInvalidMsg.Wrapf("unknown attestation kind %d", m.Kind)
	}
	if m.Kind != QCBAttestDeposit && m.Deposit != nil {
		return ErrQCBInvalidMsg.Wrap("deposit data on a withdrawal attestation")
	}
	return nil
}

func (m MsgQCBWithdraw) ValidateBasic() error {
	if err := QCBCanonicalAccount(m.Sender); err != nil {
		return ErrQCBInvalidMsg.Wrapf("sender: %v", err)
	}
	if !IsQCBRoute(m.Route) {
		return ErrQCBInvalidRoute.Wrapf("unknown route %q", m.Route)
	}
	if _, err := ParseHex32(m.Token); err != nil {
		return ErrQCBInvalidMsg.Wrapf("token: %v", err)
	}
	rec, err := ParseHex32(m.Recipient)
	if err != nil {
		return ErrQCBInvalidMsg.Wrapf("recipient: %v", err)
	}
	if err := QCBValidateDestination(QCBRouteKind(m.Route), rec); err != nil {
		return err
	}
	_, err = ParseAmount(m.Amount)
	return err
}

func (m MsgQCBReleaseSignature) ValidateBasic() error {
	if err := QCBCanonicalAccount(m.Signer); err != nil {
		return ErrQCBInvalidMsg.Wrapf("signer: %v", err)
	}
	if _, err := ParseHex32(m.Subject); err != nil {
		return ErrQCBInvalidMsg.Wrapf("subject: %v", err)
	}
	if len(m.Signature) != 65 && len(m.Signature) != 64 {
		return ErrQCBBadSignature.Wrap("signature must be 65 (secp256k1) or 64 (ed25519) bytes")
	}
	if len(m.PQSignature) != SLHDSASignatureSize {
		return ErrQCBBadSignature.Wrapf("pq_signature must be a %d-byte SLH-DSA-SHA2-128s signature", SLHDSASignatureSize)
	}
	return nil
}

func (m MsgQCBSetRoute) ValidateBasic() error {
	if err := QCBCanonicalAccount(m.Authority); err != nil {
		return ErrQCBInvalidMsg.Wrapf("authority: %v", err)
	}
	return ValidateQCBRoute(m.Route)
}

func (m MsgQCBSetAsset) ValidateBasic() error {
	if err := QCBCanonicalAccount(m.Authority); err != nil {
		return ErrQCBInvalidMsg.Wrapf("authority: %v", err)
	}
	return ValidateQCBAsset(m.Asset)
}

func (m MsgQCBSetParams) ValidateBasic() error {
	if err := QCBCanonicalAccount(m.Authority); err != nil {
		return ErrQCBInvalidMsg.Wrapf("authority: %v", err)
	}
	return ValidateQCBParams(m.Params)
}

func (m MsgQCBCancelPendingChange) ValidateBasic() error {
	if err := QCBCanonicalAccount(m.Signer); err != nil {
		return ErrQCBInvalidMsg.Wrapf("signer: %v", err)
	}
	if m.ChangeId == 0 {
		return ErrQCBInvalidMsg.Wrap("change_id is zero")
	}
	return nil
}

func (m MsgQCBGuardianAction) ValidateBasic() error {
	if err := QCBCanonicalAccount(m.Guardian); err != nil {
		return ErrQCBInvalidMsg.Wrapf("guardian: %v", err)
	}
	if !IsQCBRoute(m.Route) {
		return ErrQCBInvalidRoute.Wrapf("unknown route %q", m.Route)
	}
	switch m.Action {
	case QCBGuardianPause, QCBGuardianCloseDeposits, QCBGuardianCloseWithdrawals:
	case QCBGuardianChallenge:
		if _, err := ParseHex32(m.Subject); err != nil {
			return ErrQCBInvalidMsg.Wrapf("subject: %v", err)
		}
	default:
		return ErrQCBInvalidMsg.Wrapf("unknown guardian action %q", m.Action)
	}
	return nil
}

func (m MsgQCBResolveChallenge) ValidateBasic() error {
	if err := QCBCanonicalAccount(m.Authority); err != nil {
		return ErrQCBInvalidMsg.Wrapf("authority: %v", err)
	}
	if _, err := ParseHex32(m.Subject); err != nil {
		return ErrQCBInvalidMsg.Wrapf("subject: %v", err)
	}
	if m.NewRecipient != "" {
		r, err := ParseHex32(m.NewRecipient)
		if err != nil {
			return ErrQCBInvalidMsg.Wrapf("new_recipient: %v", err)
		}
		if _, err := QCBRecipientAccount(r); err != nil {
			return err
		}
		if !m.Approve {
			return ErrQCBInvalidMsg.Wrap("new_recipient only with approve")
		}
	}
	return nil
}

// QCB fee sweep destinations (MsgQCBSweepFees).
const (
	QCBSweepToFeeCollector  = "fee_collector"
	QCBSweepToCommunityPool = "community_pool"
)

func (m MsgQCBSweepFees) ValidateBasic() error {
	if err := QCBCanonicalAccount(m.Authority); err != nil {
		return ErrQCBInvalidMsg.Wrapf("authority: %v", err)
	}
	if !IsQCBRoute(m.Route) {
		return ErrQCBInvalidRoute.Wrapf("unknown route %q", m.Route)
	}
	if _, err := ParseHex32(m.Token); err != nil {
		return ErrQCBInvalidMsg.Wrapf("token: %v", err)
	}
	if m.Destination != QCBSweepToFeeCollector && m.Destination != QCBSweepToCommunityPool {
		return ErrQCBInvalidMsg.Wrapf("destination must be %q or %q", QCBSweepToFeeCollector, QCBSweepToCommunityPool)
	}
	return nil
}

func (m MsgQCBFinaliseDeposit) ValidateBasic() error {
	if err := QCBCanonicalAccount(m.Submitter); err != nil {
		return ErrQCBInvalidMsg.Wrapf("submitter: %v", err)
	}
	if !IsQCBRoute(m.Route) {
		return ErrQCBInvalidRoute.Wrapf("unknown route %q", m.Route)
	}
	if _, err := ParseHex32(m.Subject); err != nil {
		return ErrQCBInvalidMsg.Wrapf("subject: %v", err)
	}
	if _, err := ParseHex32(m.Digest); err != nil {
		return ErrQCBInvalidMsg.Wrapf("digest: %v", err)
	}
	return nil
}

// IsCanonicalHex32 reports the stored form: 64 lower-case hex characters.
func IsCanonicalHex32(s string) bool {
	c, err := CanonicalHex32(s)
	return err == nil && c == s
}

// QCBMaxProofBytes bounds a light-client deposit proof.
const QCBMaxProofBytes = 64 * 1024

func (m MsgQCBProveDeposit) ValidateBasic() error {
	if err := QCBCanonicalAccount(m.Submitter); err != nil {
		return ErrQCBInvalidMsg.Wrapf("submitter: %v", err)
	}
	if m.Route != QCBRouteEthereum {
		return ErrQCBInvalidRoute.Wrap("only the ethereum route has a light-client proof in v3.2.9")
	}
	if _, err := ParseHex32(m.Subject); err != nil {
		return ErrQCBInvalidMsg.Wrapf("subject: %v", err)
	}
	if len(m.Proof) == 0 || len(m.Proof) > QCBMaxProofBytes {
		return ErrQCBInvalidMsg.Wrapf("proof must be 1..%d bytes", QCBMaxProofBytes)
	}
	return nil
}

// QCBMaxBootstrapBytes bounds a light-client bootstrap (512 keys plus branch).
const QCBMaxBootstrapBytes = 256 * 1024

func (m MsgQCBEthBootstrap) ValidateBasic() error {
	if err := QCBCanonicalAccount(m.Authority); err != nil {
		return ErrQCBInvalidMsg.Wrapf("authority: %v", err)
	}
	if len(m.Bootstrap) == 0 || len(m.Bootstrap) > QCBMaxBootstrapBytes {
		return ErrQCBInvalidMsg.Wrapf("bootstrap must be 1..%d bytes", QCBMaxBootstrapBytes)
	}
	return nil
}

func (m MsgQCBCancelWithdrawal) ValidateBasic() error {
	if err := QCBCanonicalAccount(m.Signer); err != nil {
		return ErrQCBInvalidMsg.Wrapf("signer: %v", err)
	}
	if _, err := ParseHex32(m.Subject); err != nil {
		return ErrQCBInvalidMsg.Wrapf("subject: %v", err)
	}
	return nil
}

func (m MsgQCBProveNotReleased) ValidateBasic() error {
	if err := QCBCanonicalAccount(m.Submitter); err != nil {
		return ErrQCBInvalidMsg.Wrapf("submitter: %v", err)
	}
	if m.Route != QCBRouteEthereum {
		return ErrQCBInvalidRoute.Wrap("only the ethereum route has a light-client release proof in v3.2.9")
	}
	if _, err := ParseHex32(m.Subject); err != nil {
		return ErrQCBInvalidMsg.Wrapf("subject: %v", err)
	}
	if len(m.Proof) == 0 || len(m.Proof) > QCBMaxProofBytes {
		return ErrQCBInvalidMsg.Wrapf("proof must be 1..%d bytes", QCBMaxProofBytes)
	}
	return nil
}

// QCBDepositFieldsHash is what a light-client proof establishes about a
// deposit: keccak256(abi.encode(nonce, token, recipient, amount)). The
// source transaction is not in the receipt, so it is not part of it.
func QCBDepositFieldsHash(nonce uint64, token, recipient [32]byte, amount sdkmath.Int) ([32]byte, error) {
	amt, err := wordUint256(amount)
	if err != nil {
		return [32]byte{}, err
	}
	return Keccak256(wordUint64(nonce), token[:], recipient[:], amt), nil
}

// CommunityPoolFunder is the distribution keeper method MsgQCBSweepFees uses
// to move accrued fees to the community pool.
type CommunityPoolFunder interface {
	FundCommunityPool(ctx context.Context, amount sdk.Coins, sender sdk.AccAddress) error
}
