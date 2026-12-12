package keeper

import (
	"encoding/binary"
	"strings"

	storetypes "cosmossdk.io/store/types"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/reputation/types"
)

// Genesis export and import of the scoring v2 governance bookkeeping. The windows and the open vote marks are plain store
// entries next to the records; an export used to carry only the records and
// params, so a chain restarted from it began every window empty.

// exportGovParticipation lists every participation window, in store (operator
// address byte) order.
func (k Keeper) exportGovParticipation(ctx sdk.Context) []types.GovParticipationWindow {
	store := ctx.KVStore(k.storeKey)
	iter := storetypes.KVStorePrefixIterator(store, GovParticipationPrefix)
	defer iter.Close()
	var out []types.GovParticipationWindow
	for ; iter.Valid(); iter.Next() {
		val := sdk.ValAddress(iter.Key()[len(GovParticipationPrefix):])
		var marks strings.Builder
		for _, b := range iter.Value() {
			if b == 1 {
				marks.WriteByte('1')
			} else {
				marks.WriteByte('0')
			}
		}
		if marks.Len() == 0 {
			continue
		}
		out = append(out, types.GovParticipationWindow{Validator: val.String(), Marks: marks.String()})
	}
	return out
}

// exportGovVotes lists the vote marks of proposals not yet settled, in store
// (proposal, then operator address) order.
func (k Keeper) exportGovVotes(ctx sdk.Context) []types.GovVoteMark {
	store := ctx.KVStore(k.storeKey)
	iter := storetypes.KVStorePrefixIterator(store, GovVotePrefix)
	defer iter.Close()
	var out []types.GovVoteMark
	for ; iter.Valid(); iter.Next() {
		rest := iter.Key()[len(GovVotePrefix):]
		if len(rest) <= 8 {
			continue
		}
		out = append(out, types.GovVoteMark{
			ProposalID: binary.BigEndian.Uint64(rest[:8]),
			Validator:  sdk.ValAddress(rest[8:]).String(),
		})
	}
	return out
}

// importGovParticipation writes what exportGovParticipation and
// exportGovVotes produced. The genesis was validated; entries that do not
// parse are skipped.
func (k Keeper) importGovParticipation(ctx sdk.Context, windows []types.GovParticipationWindow, votes []types.GovVoteMark) {
	store := ctx.KVStore(k.storeKey)
	for _, w := range windows {
		val, err := sdk.ValAddressFromBech32(w.Validator)
		if err != nil || len(w.Marks) == 0 {
			continue
		}
		marks := w.Marks
		if len(marks) > GovParticipationWindow {
			marks = marks[len(marks)-GovParticipationWindow:]
		}
		window := make([]byte, len(marks))
		for i := range marks {
			if marks[i] == '1' {
				window[i] = 1
			}
		}
		store.Set(govParticipationKey(val), window)
	}
	for _, v := range votes {
		val, err := sdk.ValAddressFromBech32(v.Validator)
		if err != nil {
			continue
		}
		store.Set(govVoteKey(v.ProposalID, val), []byte{1})
	}
}
