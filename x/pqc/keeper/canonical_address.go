package keeper

import (
	"encoding/json"

	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// canonicalAcc is the canonical form of a bech32 account address taken from
// a message (AccAddress.String(), lower case), from
// canonical-message-addresses. Below the switch, or for a string that does not
// parse (the handler refuses it later, as before), it is s itself. Bech32 also
// accepts the all-upper-case form of an address, and every PQC record is keyed
// by the address string, so without it a message naming the upper-case form
// read and wrote a second record for the same account. The switch is read off
// the gas meter, so the gas is the same either side of it.
func (k Keeper) canonicalAcc(ctx sdk.Context, s string) string {
	if !k.ProtocolFeatureEnabled(ctx, types.FeatureCanonicalMessageAddresses) {
		return s
	}
	a, err := sdk.AccAddressFromBech32(s)
	if err != nil {
		return s
	}
	return a.String()
}

// EventTypeNonCanonicalRecord is emitted for every PQC record the v3.2.9 step
// rewrites to its canonical address.
const EventTypeNonCanonicalRecord = "pqc_non_canonical_record"

// CanonicalizeStoredAddresses is the v3.2.9 upgrade step of
// canonical-message-addresses for x/pqc. Before it a registration under the
// upper-case form of an address stored a record under that string. In store
// order, every account record whose key is not the canonical address:
//   - is dropped when a record under the canonical address exists (the
//     canonical record is the one the ante handler and every other lookup
//     has always used; the other authorised nothing);
//   - is otherwise moved to the canonical key, its Address field set to it.
//
// The Address field of every account, multisig and KEM record is set to the
// canonical form (multisig and KEM records are keyed by the address bytes, so
// there is nothing to merge). An address that does not parse is left as it is.
// Idempotent; never fails. Returns how many records were rewritten.
func (k Keeper) CanonicalizeStoredAddresses(ctx sdk.Context) int {
	store := ctx.KVStore(k.storeKey)
	type entry struct {
		key  []byte
		info types.PQCAccountInfo
	}
	var accounts []entry
	it := storetypes.KVStorePrefixIterator(store, types.AccountPrefix)
	for ; it.Valid(); it.Next() {
		var info types.PQCAccountInfo
		if err := json.Unmarshal(it.Value(), &info); err != nil {
			continue
		}
		accounts = append(accounts, entry{key: append([]byte(nil), it.Key()...), info: info})
	}
	it.Close()
	n := 0
	emit := func(kind, from, to, action string) {
		ctx.EventManager().EmitEvent(sdk.NewEvent(EventTypeNonCanonicalRecord,
			sdk.NewAttribute("record", kind), sdk.NewAttribute("from", from),
			sdk.NewAttribute("to", to), sdk.NewAttribute("action", action)))
	}
	for _, e := range accounts {
		keyAddr := string(e.key[len(types.AccountPrefix):])
		a, err := sdk.AccAddressFromBech32(keyAddr)
		if err != nil {
			continue
		}
		canon := a.String()
		switch {
		case keyAddr != canon && store.Has(accountKey(canon)):
			store.Delete(e.key)
			emit("account", keyAddr, canon, "dropped")
			n++
		case keyAddr != canon:
			e.info.Address = canon
			if err := k.SetPQCAccount(ctx, e.info); err != nil {
				continue
			}
			store.Delete(e.key)
			emit("account", keyAddr, canon, "moved")
			n++
		case e.info.Address != canon:
			e.info.Address = canon
			if err := k.SetPQCAccount(ctx, e.info); err == nil {
				emit("account", keyAddr, canon, "address_field")
				n++
			}
		}
	}
	for _, m := range k.getAllMultisigs(ctx) {
		a, err := sdk.AccAddressFromBech32(m.Address)
		if err != nil || a.String() == m.Address {
			continue
		}
		from := m.Address
		m.Address = a.String()
		if err := k.SetPQCMultisig(ctx, m); err == nil {
			emit("multisig", from, m.Address, "address_field")
			n++
		}
	}
	for _, kk := range k.getAllKEMKeys(ctx) {
		a, err := sdk.AccAddressFromBech32(kk.Address)
		if err != nil || a.String() == kk.Address {
			continue
		}
		from := kk.Address
		kk.Address = a.String()
		if err := k.SetKEMKey(ctx, a, kk); err == nil {
			emit("kem", from, kk.Address, "address_field")
			n++
		}
	}
	return n
}
