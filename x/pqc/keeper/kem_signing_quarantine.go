package keeper

import (
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// EventTypeKEMSigningRecordQuarantined is emitted for every record the v3.2.9
// step quarantines.
const EventTypeKEMSigningRecordQuarantined = "pqc_kem_signing_record_quarantined"

// QuarantineKEMSigningRecords is the v3.2.9 upgrade step for post-quantum
// account records that hold a key-encapsulation key (ML-KEM) as their SIGNING
// key. Registration has refused key-encapsulation algorithms for signing
// since the binary that added the check to MsgRegisterPQCKeyV2 and
// MsgMigratePQCKey (ValidateBasic), but a record written before it can still
// be on a chain (the public testnet has one). Such a record can sign nothing,
// so the account cannot send any transaction under the hybrid requirement, and
// genesis validation refuses it, so an export of the chain does not import.
//
// Each such record is replaced, in store order, by the repairable form: key
// type classical_only, no public key, algorithm Dilithium-5 (the default), the
// creation height kept and the old key's hash added to the retired keys. The
// account can then register a signing key with MsgRegisterPQCKeyV2 on its
// classical signature (the repair path), and genesis accepts the record.
//
// The KEM registry is left untouched. The old key was registered on a
// classical signature alone, with no proof of possession, while every way into
// the registry needs a usable post-quantum signature key and the hybrid
// signature; carrying it over would present it to senders as the account's
// encryption key with an authority it never had. After the repair the account
// publishes a KEM key with MsgRegisterKEMKey, as any account does. Idempotent:
// a second run finds nothing. Returns how many records were quarantined.
func (k Keeper) QuarantineKEMSigningRecords(ctx sdk.Context) (int, error) {
	n := 0
	for _, acct := range k.getAllAccounts(ctx) {
		if !acct.AlgorithmID.IsKEM() {
			continue
		}
		q := acct
		if len(acct.PublicKey) > 0 {
			q.RetireKey(acct.PublicKey)
		}
		q.PublicKey = nil
		q.KeyType = types.KeyTypeClassicalOnly
		q.AlgorithmID = types.AlgorithmDilithium5
		q.MigrationAlgorithmID = types.AlgorithmUnspecified
		if err := k.SetPQCAccount(ctx, q); err != nil {
			return n, err
		}
		ctx.EventManager().EmitEvent(sdk.NewEvent(EventTypeKEMSigningRecordQuarantined,
			sdk.NewAttribute("address", acct.Address),
			sdk.NewAttribute("algorithm_id", acct.AlgorithmID.String()),
		))
		n++
	}
	return n, nil
}
