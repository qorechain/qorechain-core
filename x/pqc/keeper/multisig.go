package keeper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	storetypes "cosmossdk.io/store/types"
	"github.com/cosmos/cosmos-sdk/crypto/types/multisig"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// The post-quantum multisig registry (v3.2.7, FeaturePQCMultisig). See
// x/pqc/types/multisig.go for the record and the bytes members sign, and
// x/pqc/ante_multisig.go for the verification of the account's transactions.
//
// Authentication is inherited, like the KEM registry's: the first
// registration is the bootstrap and passes the ante on the classical
// multisig signature alone (the same exemption a single key's first
// registration has); a re-registration passes only with k-of-n signatures of
// the current set, which the ante requires of every transaction of an account
// that holds a set. The handler itself requires the sender to be a classical
// multisig account, which also refuses every dispatch path that does not
// pass through that ante (a group policy, an interchain account and the
// governance account hold no multisig public key).
//
// The set is tied to the classical multisig: n and k are
// the classical member count and threshold, and member i is represented by
// the single-signer key registered to classical member i's own account. That
// registration already bound the key to the member: it was sent by the
// member's account under its classical key, and from pqc-possession-flag a
// registration with a proof, a rotation and a migration each record that the
// key was proven. A proven member needs no second proof here; a member whose
// key was registered without one (possession_proven false) must prove it in
// this registration. A member who did not sign the registration is enrolled
// with its own key, which only lets it sign; it consented to membership when
// the classical multisig was formed.

// GetPQCMultisig returns an account's member set and whether one is stored.
func (k Keeper) GetPQCMultisig(ctx sdk.Context, addr sdk.AccAddress) (types.PQCMultisigInfo, bool) {
	bz := ctx.KVStore(k.storeKey).Get(types.MultisigKey(addr))
	if bz == nil {
		return types.PQCMultisigInfo{}, false
	}
	var info types.PQCMultisigInfo
	if err := json.Unmarshal(bz, &info); err != nil {
		// A record that does not decode is not treated as absent: absence
		// would hand the account back to the classical-only bootstrap path.
		k.logger.Error("undecodable PQC multisig record", "address", addr.String(), "error", err)
		return types.PQCMultisigInfo{Address: addr.String()}, true
	}
	return info, true
}

// HasPQCMultisig reports whether an account holds a member set.
func (k Keeper) HasPQCMultisig(ctx sdk.Context, addr sdk.AccAddress) bool {
	return ctx.KVStore(k.storeKey).Has(types.MultisigKey(addr))
}

// SetPQCMultisig stores an account's member set.
func (k Keeper) SetPQCMultisig(ctx sdk.Context, info types.PQCMultisigInfo) error {
	addr, err := sdk.AccAddressFromBech32(info.Address)
	if err != nil {
		return err
	}
	bz, err := json.Marshal(info)
	if err != nil {
		return fmt.Errorf("marshal PQC multisig: %w", err)
	}
	ctx.KVStore(k.storeKey).Set(types.MultisigKey(addr), bz)
	return nil
}

func (k Keeper) getAllMultisigs(ctx sdk.Context) []types.PQCMultisigInfo {
	iter := storetypes.KVStorePrefixIterator(ctx.KVStore(k.storeKey), types.MultisigPrefix)
	defer iter.Close()
	var out []types.PQCMultisigInfo
	for ; iter.Valid(); iter.Next() {
		var info types.PQCMultisigInfo
		if err := json.Unmarshal(iter.Value(), &info); err != nil {
			continue
		}
		out = append(out, info)
	}
	return out
}

// AccountNumberSequence returns the auth account's number and sequence, the
// two values the multisig sign-bytes bind. It reads through the account
// reader the application wires (SetAccountReader), on ctx's gas meter.
func (k Keeper) AccountNumberSequence(ctx sdk.Context, addr sdk.AccAddress) (uint64, uint64, error) {
	if k.accounts == nil {
		return 0, 0, fmt.Errorf("no account reader wired")
	}
	acc := k.accounts.GetAccount(ctx, addr)
	if acc == nil {
		return 0, 0, fmt.Errorf("account %s does not exist", addr)
	}
	return acc.GetAccountNumber(), acc.GetSequence(), nil
}

// multisigMsgServer implements the MultisigMsg service.
type multisigMsgServer struct {
	keeper Keeper
}

// NewMultisigMsgServer returns the MultisigMsg service implementation.
func NewMultisigMsgServer(k Keeper) types.MultisigMsgServer {
	return &multisigMsgServer{keeper: k}
}

// RegisterPQCMultisig registers or replaces the sender's member set.
func (s *multisigMsgServer) RegisterPQCMultisig(goCtx context.Context, msg *types.MsgRegisterPQCMultisig) (*types.MsgRegisterPQCMultisigResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if c := s.keeper.canonicalAcc(ctx, msg.Sender); c != msg.Sender {
		m := *msg
		m.Sender = c
		msg = &m
	}
	if !s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCMultisig) {
		return nil, types.ErrMultisigNotEnabled.Wrapf("it is enabled by the %s protocol feature", types.FeaturePQCMultisig)
	}
	// Nested dispatch does not run ValidateBasic.
	if err := msg.ValidateBasic(); err != nil {
		return nil, err
	}
	addr, err := sdk.AccAddressFromBech32(msg.Sender)
	if err != nil {
		return nil, err
	}
	if s.keeper.HasPQCAccount(ctx, msg.Sender) {
		return nil, types.ErrMultisigConflict.Wrapf(
			"%s has a single-signer PQC key; an account holds either a key or a member set, not both", msg.Sender)
	}

	// The sender must be a classical multisig. Its public key is on the
	// account by now: the ante sets it before any message runs.
	if s.keeper.accounts == nil {
		return nil, types.ErrMultisigNotMultisigAcct.Wrap("no account reader wired")
	}
	acc := s.keeper.accounts.GetAccount(ctx, addr)
	if acc == nil {
		return nil, types.ErrMultisigNotMultisigAcct.Wrapf("account %s does not exist", msg.Sender)
	}
	classical, ok := acc.GetPubKey().(multisig.PubKey)
	if !ok {
		return nil, types.ErrMultisigNotMultisigAcct.Wrapf("%s is not a multisig account (public key %T)", msg.Sender, acc.GetPubKey())
	}

	algo, err := s.keeper.GetAlgorithm(ctx, msg.AlgorithmID)
	if err != nil {
		return nil, err
	}
	if algo.Status != types.StatusActive {
		return nil, types.ErrAlgorithmNotActive.Wrapf("algorithm %s is %s", algo.Name, algo.Status)
	}
	if err := assertSigningAlgorithm(algo); err != nil {
		return nil, err
	}

	members, unproven, err := s.keeper.tieToClassicalMembers(ctx, classical, msg)
	if err != nil {
		return nil, err
	}

	// A member whose registered key was never proven proves it here. Each
	// proof is paid for before it is verified; a proven member's empty entry
	// costs nothing.
	client := s.keeper.PQCClient()
	if len(unproven) > 0 && client == nil {
		return nil, types.ErrInvalidProofOfPossession.Wrap("no PQC verifier available")
	}
	ctx.GasMeter().ConsumeGas(s.keeper.PQCVerifyGas(ctx)*uint64(len(unproven)), "pqc multisig member proofs of possession")
	for _, i := range unproven {
		pub := msg.PublicKeys[i]
		bz := types.MultisigMemberPossessionSignBytes(ctx.ChainID(), uint32(msg.AlgorithmID), msg.Sender, pub)
		ok, err := client.Verify(msg.AlgorithmID, pub, bz, msg.ProofsOfPossession[i])
		if err != nil {
			return nil, types.ErrInvalidProofOfPossession.Wrapf("member %d: %v", i, err)
		}
		if !ok {
			return nil, types.ErrInvalidProofOfPossession.Wrapf("member %d (%s)", i, members[i])
		}
	}

	info := types.PQCMultisigInfo{
		Address:         msg.Sender,
		AlgorithmID:     msg.AlgorithmID,
		Threshold:       msg.Threshold,
		Members:         members,
		CreatedAtHeight: ctx.BlockHeight(),
		UpdatedAtHeight: ctx.BlockHeight(),
		Version:         1,
	}
	if existing, found := s.keeper.GetPQCMultisig(ctx, addr); found {
		info.CreatedAtHeight = existing.CreatedAtHeight
		info.Version = existing.Version + 1
	}
	if err := s.keeper.SetPQCMultisig(ctx, info); err != nil {
		return nil, err
	}

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"pqc_multisig_registered",
		sdk.NewAttribute("address", msg.Sender),
		sdk.NewAttribute("algorithm_id", msg.AlgorithmID.String()),
		sdk.NewAttribute("threshold", strconv.FormatUint(uint64(msg.Threshold), 10)),
		sdk.NewAttribute("members", strconv.Itoa(len(msg.PublicKeys))),
		sdk.NewAttribute("version", strconv.FormatUint(info.Version, 10)),
	))
	return &types.MsgRegisterPQCMultisigResponse{Version: info.Version}, nil
}

// tieToClassicalMembers checks that msg describes exactly the classical
// multisig: as many keys as classical members, the classical threshold, and
// keys[i] the single-signer PQC key currently registered to the account of
// classical member i. It returns the member addresses in order and the
// indices whose registered key was never proven, which must carry a proof in
// the message.
func (k Keeper) tieToClassicalMembers(ctx sdk.Context, classical multisig.PubKey, msg *types.MsgRegisterPQCMultisig) ([]string, []int, error) {
	pubs := classical.GetPubKeys()
	if len(msg.PublicKeys) != len(pubs) {
		return nil, nil, types.ErrMultisigMembersMismatch.Wrapf(
			"the multisig has %d classical members; the member set must list one key for each, got %d", len(pubs), len(msg.PublicKeys))
	}
	if uint(msg.Threshold) != classical.GetThreshold() {
		return nil, nil, types.ErrMultisigMembersMismatch.Wrapf(
			"the multisig's classical threshold is %d; the post-quantum threshold must be the same, got %d", classical.GetThreshold(), msg.Threshold)
	}
	members := make([]string, len(pubs))
	accts := make([]types.PQCAccountInfo, len(pubs))
	has := make([]bool, len(pubs))
	current := make(map[string]int, len(pubs))
	for i, p := range pubs {
		if _, nested := p.(multisig.PubKey); nested {
			return nil, nil, types.ErrMultisigMembersMismatch.Wrapf("classical member %d is itself a multisig; nested post-quantum multisigs are not supported", i)
		}
		members[i] = sdk.AccAddress(p.Address()).String()
		if accts[i], has[i] = k.memberKey(ctx, members[i]); has[i] {
			current[string(accts[i].PublicKey)] = i
		}
	}
	var unproven []int
	for i, member := range members {
		acct, ok := accts[i], has[i]
		if !ok {
			return nil, nil, types.ErrMultisigMemberKey.Wrapf(
				"classical member %d (%s) has no registered %s key; each member registers its own key first (register-key-v2)",
				i, member, types.MultisigAlgorithm)
		}
		if !bytes.Equal(acct.PublicKey, msg.PublicKeys[i]) {
			if j, elsewhere := current[string(msg.PublicKeys[i])]; elsewhere {
				return nil, nil, types.ErrMultisigMembersMismatch.Wrapf(
					"key %d is the key of classical member %d (%s), not of member %d (%s); list the keys in the classical member order",
					i, j, members[j], i, member)
			}
			return nil, nil, types.ErrMultisigMembersMismatch.Wrapf(
				"key %d is not the key registered to classical member %d (%s)", i, i, member)
		}
		if !acct.PossessionProven {
			if len(msg.ProofsOfPossession[i]) == 0 {
				return nil, nil, types.ErrInvalidProofOfPossession.Wrapf(
					"classical member %d (%s) registered its key without a proof of possession; the registration must carry one for it", i, member)
			}
			unproven = append(unproven, i)
		}
	}
	return members, unproven, nil
}

// memberKey returns a member's usable single-signer key record: registered,
// holding a key, of the multisig algorithm.
func (k Keeper) memberKey(ctx sdk.Context, member string) (types.PQCAccountInfo, bool) {
	acct, ok := k.GetPQCAccount(ctx, member)
	// From the degenerate key switch a member whose stored key anyone can
	// forge for holds no usable key either.
	if !ok || types.IsReplaceableRecord(acct, k.ProtocolFeatureEnabled(ctx, types.FeaturePQCDegenerateKeyRefused)) ||
		acct.AlgorithmID != types.MultisigAlgorithm {
		return types.PQCAccountInfo{}, false
	}
	return acct, true
}

// MemberKey is memberKey for the ante: the key member's signature is checked
// against, read on ctx's gas meter.
func (k Keeper) MemberKey(ctx sdk.Context, member string) ([]byte, bool) {
	acct, ok := k.memberKey(ctx, member)
	return acct.PublicKey, ok
}

// multisigQueryServer implements the MultisigQuery service.
type multisigQueryServer struct {
	keeper Keeper
}

// NewMultisigQueryServer returns the MultisigQuery service implementation.
func NewMultisigQueryServer(k Keeper) types.MultisigQueryServer {
	return &multisigQueryServer{keeper: k}
}

// Multisig returns an account's member set. Read-only; answers on every
// height (found is false before the registry opens).
func (q *multisigQueryServer) Multisig(goCtx context.Context, req *types.QueryMultisigRequest) (*types.QueryMultisigResponse, error) {
	if req == nil || req.Address == "" {
		return nil, status.Error(codes.InvalidArgument, "address cannot be empty")
	}
	addr, err := sdk.AccAddressFromBech32(req.Address)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid bech32 address: %s", err)
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	info, found := q.keeper.GetPQCMultisig(ctx, addr)
	if !found {
		return &types.QueryMultisigResponse{Found: false}, nil
	}
	name := info.AlgorithmID.String()
	if algo, err := q.keeper.GetAlgorithm(ctx, info.AlgorithmID); err == nil && algo.Name != "" {
		name = algo.Name
	}
	currentKeys := make([][]byte, len(info.Members))
	for i, m := range info.Members {
		currentKeys[i], _ = q.keeper.MemberKey(ctx, m)
	}
	return &types.QueryMultisigResponse{
		Found: true,
		Multisig: &types.PQCMultisigView{
			Address:         info.Address,
			AlgorithmId:     uint32(info.AlgorithmID),
			AlgorithmName:   name,
			Threshold:       info.Threshold,
			PublicKeys:      currentKeys,
			Members:         info.Members,
			CreatedAtHeight: info.CreatedAtHeight,
			UpdatedAtHeight: info.UpdatedAtHeight,
			Version:         info.Version,
		},
	}, nil
}
