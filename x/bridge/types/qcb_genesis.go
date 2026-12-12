package types

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// QCBGenesis is every QCB record, so a chain exported after v3.2.9 restarts
// with its routes, assets, accounting, deposits, withdrawals, queued admin
// changes, end-block queue and Ethereum light client intact. The duplicate
// attestation index is not exported: it is rebuilt from the attestations the
// deposit and withdrawal records carry.
type QCBGenesis struct {
	Params         QCBParams            `json:"params"`
	Routes         []QCBRoute           `json:"routes"`
	Assets         []QCBAsset           `json:"assets"`
	AssetStates    []QCBAssetStateEntry `json:"asset_states"`
	Deposits       []QCBDeposit         `json:"deposits"`
	Withdrawals    []QCBWithdrawal      `json:"withdrawals"`
	PendingChanges []QCBPendingChange   `json:"pending_changes"`
	ChangeCounter  uint64               `json:"change_counter"`
	Queue          []QCBQueueEntry      `json:"queue"`
	// EthLightClient is every key of the Ethereum light client (header
	// record, committees, ring of finalized headers, checkpoint co-signing)
	// as stored, so the export follows the light client's own layout.
	EthLightClient []QCBRawKV `json:"eth_light_client,omitempty"`
	// Votes of deposits that have not reached a quorum yet, and
	// the fields light-client proofs established (ethereum).
	DepositVotes  []QCBDepositVoteEntry  `json:"deposit_votes,omitempty"`
	DepositProofs []QCBDepositProofEntry `json:"deposit_proofs,omitempty"`
	// Committee configurations replaced by a later change, and release signatures replaced by a re-signature after a key
	// rotation on records that are not final.
	CommitteeEpochs     []QCBCommitteeEpoch          `json:"committee_epochs,omitempty"`
	PreviousReleaseSigs []QCBPreviousReleaseSigEntry `json:"previous_release_sigs,omitempty"`
}

// QCBPreviousReleaseSigEntry is one replaced release signature of a
// withdrawal, full (with its SLH-DSA signature and committee_epoch).
type QCBPreviousReleaseSigEntry struct {
	WithdrawalID string        `json:"withdrawal_id"`
	Sig          QCBReleaseSig `json:"sig"`
}

// QCBAssetStateEntry is one asset's accounting, keyed by route and token.
type QCBAssetStateEntry struct {
	Route string        `json:"route"`
	Token string        `json:"token"`
	State QCBAssetState `json:"state"`
}

// QCBQueueEntry is one end-block queue entry: a deposit to mint (id = deposit
// id) or an admin change to apply (id = change id, decimal).
type QCBQueueEntry struct {
	At   int64  `json:"at"`
	Kind string `json:"kind"` // "deposit" | "vote_ttl" | "change" | "refund"
	ID   string `json:"id"`
}

// Validate checks the exported records with the rules the messages apply.
func (g QCBGenesis) Validate() error {
	if err := ValidateQCBParams(g.Params); err != nil {
		return err
	}
	routes := map[string]bool{}
	for _, r := range g.Routes {
		if err := ValidateQCBRoute(r); err != nil {
			return err
		}
		if routes[r.Route] {
			return fmt.Errorf("route %s appears twice", r.Route)
		}
		routes[r.Route] = true
	}
	assets := map[string]bool{}
	for _, a := range g.Assets {
		if err := ValidateQCBAsset(a); err != nil {
			return err
		}
		if !routes[a.Route] {
			return fmt.Errorf("asset %s/%s has no route", a.Route, a.Token)
		}
		key := a.Route + "/" + a.Token
		if assets[key] {
			return fmt.Errorf("asset %s appears twice", key)
		}
		assets[key] = true
	}
	for _, s := range g.AssetStates {
		if !assets[s.Route+"/"+s.Token] {
			return fmt.Errorf("asset state %s/%s has no asset", s.Route, s.Token)
		}
		for _, v := range []string{s.State.Minted, s.State.EscrowedOut, s.State.FeesAccrued, s.State.DayIn, s.State.DayOut} {
			if _, err := ParseStoredAmount(v); err != nil {
				return fmt.Errorf("asset state %s/%s: %w", s.Route, s.Token, err)
			}
		}
	}
	// Every stored id and hex field must be in its
	// canonical form (64 lower-case hex characters, no 0x), so no record can
	// sit under a key the lookups never find, and every field the end blocker
	// reads must be well formed.
	seen := map[string]bool{}
	depositStatus := map[string]bool{QCBDepositAttested: true, QCBDepositChallenged: true, QCBDepositMinted: true,
		QCBDepositUndeliverable: true, QCBDepositInvalid: true}
	for _, d := range g.Deposits {
		if !IsCanonicalHex32(d.Id) || seen["d"+d.Id] || !routes[d.Route] {
			return fmt.Errorf("deposit %q not canonical, repeated or of an unknown route", d.Id)
		}
		seen["d"+d.Id] = true
		if !depositStatus[d.Status] {
			return fmt.Errorf("deposit %s status %q", d.Id, d.Status)
		}
		if err := ValidateQCBDepositData(QCBRouteKind(d.Route), d.Data); err != nil {
			return fmt.Errorf("deposit %s: %w", d.Id, err)
		}
		if CanonicalQCBDepositData(d.Data) != d.Data || !IsCanonicalHex32(d.Digest) || !IsCanonicalHex32(d.Vault) {
			return fmt.Errorf("deposit %s fields not canonical", d.Id)
		}
		if err := qcbUniqueAttestations(d.Attestations); err != nil {
			return fmt.Errorf("deposit %s: %w", d.Id, err)
		}
	}
	withdrawalStatus := map[string]bool{QCBWithdrawalPending: true, QCBWithdrawalAuthorized: true, QCBWithdrawalSigned: true,
		QCBWithdrawalExecuted: true, QCBWithdrawalRefunded: true}
	for _, w := range g.Withdrawals {
		if !IsCanonicalHex32(w.Id) || seen["w"+w.Id] || !routes[w.Route] {
			return fmt.Errorf("withdrawal %q not canonical, repeated or of an unknown route", w.Id)
		}
		seen["w"+w.Id] = true
		if !withdrawalStatus[w.Status] || !IsCanonicalHex32(w.Token) || !IsCanonicalHex32(w.Recipient) || !IsCanonicalHex32(w.Vault) {
			return fmt.Errorf("withdrawal %s fields not canonical", w.Id)
		}
		if _, err := ParseAmount(w.Amount); err != nil {
			return fmt.Errorf("withdrawal %s amount: %w", w.Id, err)
		}
		if _, err := ParseStoredAmount(w.Fee); err != nil {
			return fmt.Errorf("withdrawal %s fee: %w", w.Id, err)
		}
		if _, err := sdk.AccAddressFromBech32(w.Sender); err != nil {
			return fmt.Errorf("withdrawal %s sender: %w", w.Id, err)
		}
		// One attestation per (kind, attestor) and one
		// release signature per signer, as the live chain enforces.
		if err := qcbUniqueAttestations(w.Attestations); err != nil {
			return fmt.Errorf("withdrawal %s: %w", w.Id, err)
		}
		signers := map[string]bool{}
		for _, rs := range w.ReleaseSigs {
			if signers[rs.Signer] {
				return fmt.Errorf("withdrawal %s: %s signed twice", w.Id, rs.Signer)
			}
			signers[rs.Signer] = true
		}
		// Every attestation of a withdrawal is one the live
		// chain could have recorded: kind 2 with no body, kind 3 with the
		// 32-byte hash of the release reference, kind 4 with one reason byte.
		if err := qcbWithdrawalAttestationsValid(w.Attestations); err != nil {
			return fmt.Errorf("withdrawal %s: %w", w.Id, err)
		}
	}
	routeOf := map[string]QCBRoute{}
	for _, r := range g.Routes {
		routeOf[r.Route] = r
	}
	epochs := map[string]bool{}
	for _, e := range g.CommitteeEpochs {
		r, ok := routeOf[e.Route]
		if !ok || e.Epoch >= r.CommitteeEpoch || epochs[fmt.Sprintf("%s/%d", e.Route, e.Epoch)] {
			return fmt.Errorf("committee epoch %s/%d unknown, repeated or not older than the route's", e.Route, e.Epoch)
		}
		epochs[fmt.Sprintf("%s/%d", e.Route, e.Epoch)] = true
		if len(e.Committee) > QCBMaxCommittee || e.Until <= 0 {
			return fmt.Errorf("committee epoch %s/%d malformed", e.Route, e.Epoch)
		}
	}
	for _, p := range g.PreviousReleaseSigs {
		if !seen["w"+p.WithdrawalID] {
			return fmt.Errorf("previous release signature of unknown withdrawal %q", p.WithdrawalID)
		}
		if len(p.Sig.PQSignature) == 0 || p.Sig.Signer == "" {
			return fmt.Errorf("previous release signature of %s incomplete", p.WithdrawalID)
		}
	}
	// One candidate per (id, digest), and one vote
	// per attestor per deposit id across all its candidates.
	voted := map[string]bool{}
	for _, e := range g.DepositVotes {
		if !IsCanonicalHex32(e.ID) || !IsCanonicalHex32(e.Digest) || !routes[e.Route] {
			return fmt.Errorf("deposit vote %q not canonical", e.ID)
		}
		if seen["v"+e.ID+"/"+e.Digest] {
			return fmt.Errorf("deposit vote %s/%s repeated", e.ID, e.Digest)
		}
		seen["v"+e.ID+"/"+e.Digest] = true
		for _, a := range e.Attestations {
			if voted[e.ID+"/"+a.Attestor] {
				return fmt.Errorf("deposit vote %s: %s voted twice", e.ID, a.Attestor)
			}
			voted[e.ID+"/"+a.Attestor] = true
		}
		if err := ValidateQCBDepositData(QCBRouteKind(e.Route), e.Data); err != nil {
			return fmt.Errorf("deposit vote %s: %w", e.ID, err)
		}
	}
	for _, e := range g.DepositProofs {
		if !IsCanonicalHex32(e.ID) || !IsCanonicalHex32(e.FieldsHash) {
			return fmt.Errorf("deposit proof %q not canonical", e.ID)
		}
	}
	for _, c := range g.PendingChanges {
		if c.Id == 0 || c.Id > g.ChangeCounter || (c.Route == nil) == (c.Asset == nil) {
			return fmt.Errorf("pending change %d invalid", c.Id)
		}
	}
	for _, q := range g.Queue {
		switch q.Kind {
		case "deposit", "vote_ttl", "refund":
			if !IsCanonicalHex32(q.ID) {
				return fmt.Errorf("queue entry id %q not canonical", q.ID)
			}
		case "change":
		default:
			return fmt.Errorf("queue entry kind %q", q.Kind)
		}
	}
	return nil
}

// QCBDepositVoteEntry is one candidate payload of a deposit id and its votes.
type QCBDepositVoteEntry struct {
	ID           string                 `json:"id"`
	Route        string                 `json:"route"`
	ExpiresAt    int64                  `json:"expires_at"`
	Digest       string                 `json:"digest"`
	Data         QCBDepositData         `json:"data"`
	Attestations []QCBAttestationRecord `json:"attestations"`
}

// QCBDepositProofEntry is the proven fields hash of a deposit id.
type QCBDepositProofEntry struct {
	ID         string `json:"id"`
	FieldsHash string `json:"fields_hash"`
}

// QCBRawKV is one store entry, hex.
type QCBRawKV struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// qcbWithdrawalAttestationsValid checks the kinds and bodies of a
// withdrawal's attestations.
func qcbWithdrawalAttestationsValid(atts []QCBAttestationRecord) error {
	for _, a := range atts {
		switch a.Kind {
		case QCBAttestWithdrawalAuthorize:
			if len(a.Body) != 0 {
				return fmt.Errorf("authorisation of %s carries a body", a.Attestor)
			}
		case QCBAttestWithdrawalExecuted:
			if len(a.Body) != 32 {
				return fmt.Errorf("release confirmation of %s: body of %d bytes", a.Attestor, len(a.Body))
			}
		case QCBAttestWithdrawalNotExecuted:
			if len(a.Body) != 1 || (uint32(a.Body[0]) != QCBReasonExpired && uint32(a.Body[0]) != QCBReasonCancelled &&
				uint32(a.Body[0]) != QCBReasonVaultStopped) {
				return fmt.Errorf("not-executed attestation of %s: reason body %x", a.Attestor, a.Body)
			}
		default:
			return fmt.Errorf("attestation kind %d of %s on a withdrawal", a.Kind, a.Attestor)
		}
	}
	return nil
}

// qcbUniqueAttestations refuses a record listing one attestor twice for the
// same kind.
func qcbUniqueAttestations(atts []QCBAttestationRecord) error {
	seen := map[string]bool{}
	for _, a := range atts {
		k := fmt.Sprintf("%d/%s", a.Kind, a.Attestor)
		if seen[k] {
			return fmt.Errorf("%s attested kind %d twice", a.Attestor, a.Kind)
		}
		seen[k] = true
	}
	return nil
}
