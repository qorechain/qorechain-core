package keeper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// The native KEM key registry (v3.2.5, FeaturePQCKEMRegistry). See
// x/pqc/types/kem.go for what the key is and is not.
//
// Authentication is inherited, like the EVM window's: the Cosmos ante requires
// the account's verified hybrid signature for a transaction carrying either
// KEM message (ante_hybrid.go), and the handler below additionally requires
// that the sender holds a usable signature key, which covers the dispatch
// paths that do not pass through that ante (governance, groups).

// GetKEMKey returns an account's published KEM key and whether one is stored.
func (k Keeper) GetKEMKey(ctx sdk.Context, addr sdk.AccAddress) (types.KEMKeyInfo, bool) {
	bz := ctx.KVStore(k.storeKey).Get(types.KEMKeyKey(addr))
	if bz == nil {
		return types.KEMKeyInfo{}, false
	}
	var info types.KEMKeyInfo
	if err := json.Unmarshal(bz, &info); err != nil {
		k.logger.Error("undecodable KEM key, treating as absent", "address", addr.String(), "error", err)
		return types.KEMKeyInfo{}, false
	}
	return info, true
}

// SetKEMKey stores an account's KEM key.
func (k Keeper) SetKEMKey(ctx sdk.Context, addr sdk.AccAddress, info types.KEMKeyInfo) error {
	bz, err := json.Marshal(info)
	if err != nil {
		return fmt.Errorf("marshal KEM key: %w", err)
	}
	ctx.KVStore(k.storeKey).Set(types.KEMKeyKey(addr), bz)
	return nil
}

// DeleteKEMKey removes an account's KEM key.
func (k Keeper) DeleteKEMKey(ctx sdk.Context, addr sdk.AccAddress) {
	ctx.KVStore(k.storeKey).Delete(types.KEMKeyKey(addr))
}

func (k Keeper) getAllKEMKeys(ctx sdk.Context) []types.KEMKeyInfo {
	iter := storetypes.KVStorePrefixIterator(ctx.KVStore(k.storeKey), types.KEMKeyPrefix)
	defer iter.Close()
	var out []types.KEMKeyInfo
	for ; iter.Valid(); iter.Next() {
		var info types.KEMKeyInfo
		if err := json.Unmarshal(iter.Value(), &info); err != nil {
			continue
		}
		out = append(out, info)
	}
	return out
}

// kemRegistryEnabled reports whether the KEM key messages are honoured.
func (s *msgServer) kemRegistryEnabled(ctx sdk.Context) error {
	if !s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCKEMRegistry) {
		return types.ErrKEMRegistryNotEnabled.Wrapf("it is enabled by the %s protocol feature", types.FeaturePQCKEMRegistry)
	}
	return nil
}

// requireSignatureKey refuses a sender that holds no usable post-quantum
// signature key. The KEM key is published under the authority of that key; an
// account without one (or with a record that holds no key) has nothing the
// registration could be authenticated by.
func (s *msgServer) requireSignatureKey(ctx sdk.Context, sender string) error {
	acct, found := s.keeper.GetPQCAccount(ctx, sender)
	if !found || types.IsRepairableRecord(acct) {
		return types.ErrKEMNeedsSignatureKey.Wrapf(
			"%s has no registered post-quantum signature key; register one with register-key-v2 first", sender)
	}
	return nil
}

// RegisterKEMKey handles MsgRegisterKEMKey: publish, or replace, the sender's
// KEM key.
func (s *msgServer) RegisterKEMKey(goCtx context.Context, msg *types.MsgRegisterKEMKey) (*types.MsgRegisterKEMKeyResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if err := s.requireOwnKeyMessage(ctx, msg.Sender, msg); err != nil {
		return nil, err
	}
	if c := s.keeper.canonicalAcc(ctx, msg.Sender); c != msg.Sender {
		m := *msg
		m.Sender = c
		msg = &m
	}
	if err := s.kemRegistryEnabled(ctx); err != nil {
		return nil, err
	}
	// Nested dispatch (governance, groups) does not run ValidateBasic.
	if err := msg.ValidateBasic(); err != nil {
		return nil, err
	}
	addr, err := sdk.AccAddressFromBech32(msg.Sender)
	if err != nil {
		return nil, err
	}
	if err := s.requireSignatureKey(ctx, msg.Sender); err != nil {
		return nil, err
	}

	// The registry, not the message, says what the algorithm is: it must be
	// a key-encapsulation scheme, active, and the key must have its size.
	algo, err := s.keeper.GetAlgorithm(ctx, msg.AlgorithmID)
	if err != nil {
		return nil, err
	}
	if algo.Category != types.CategoryKEM {
		return nil, types.ErrInvalidAlgorithm.Wrapf("%s is a %s algorithm, not a key-encapsulation mechanism", algo.Name, algo.Category)
	}
	if algo.Status != types.StatusActive {
		return nil, types.ErrAlgorithmNotActive.Wrapf("algorithm %s is %s", algo.Name, algo.Status)
	}
	if uint32(len(msg.PublicKey)) != algo.PublicKeySize {
		return nil, types.ErrInvalidKEMKey.Wrapf("expected %d bytes for a %s public key, got %d", algo.PublicKeySize, algo.Name, len(msg.PublicKey))
	}

	existing, replaced := s.keeper.GetKEMKey(ctx, addr)
	if replaced && existing.AlgorithmID == msg.AlgorithmID && bytes.Equal(existing.PublicKey, msg.PublicKey) {
		return nil, types.ErrKEMKeyUnchanged.Wrapf("%s already publishes exactly this key", msg.Sender)
	}

	info := types.KEMKeyInfo{
		Address:          msg.Sender,
		AlgorithmID:      msg.AlgorithmID,
		PublicKey:        msg.PublicKey,
		RegisteredHeight: ctx.BlockHeight(),
	}
	if err := s.keeper.SetKEMKey(ctx, addr, info); err != nil {
		return nil, err
	}

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"pqc_kem_key_registered",
		sdk.NewAttribute("address", msg.Sender),
		sdk.NewAttribute("algorithm_id", msg.AlgorithmID.String()),
		sdk.NewAttribute("replaced", strconv.FormatBool(replaced)),
	))
	return &types.MsgRegisterKEMKeyResponse{Replaced: replaced}, nil
}

// RemoveKEMKey handles MsgRemoveKEMKey: withdraw the sender's KEM key.
func (s *msgServer) RemoveKEMKey(goCtx context.Context, msg *types.MsgRemoveKEMKey) (*types.MsgRemoveKEMKeyResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if err := s.requireOwnKeyMessage(ctx, msg.Sender, msg); err != nil {
		return nil, err
	}
	if c := s.keeper.canonicalAcc(ctx, msg.Sender); c != msg.Sender {
		m := *msg
		m.Sender = c
		msg = &m
	}
	if err := s.kemRegistryEnabled(ctx); err != nil {
		return nil, err
	}
	addr, err := sdk.AccAddressFromBech32(msg.Sender)
	if err != nil {
		return nil, err
	}
	if err := s.requireSignatureKey(ctx, msg.Sender); err != nil {
		return nil, err
	}
	if _, found := s.keeper.GetKEMKey(ctx, addr); !found {
		return nil, types.ErrKEMKeyNotFound.Wrapf("%s has no KEM key to remove", msg.Sender)
	}
	s.keeper.DeleteKEMKey(ctx, addr)

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"pqc_kem_key_removed",
		sdk.NewAttribute("address", msg.Sender),
	))
	return &types.MsgRemoveKEMKeyResponse{}, nil
}

// KEMKey returns the KEM key an address published. Read-only; answers on
// every height, before the registry opens too (found is then false).
func (q QueryServer) KEMKey(goCtx context.Context, req *types.QueryKEMKeyRequest) (*types.QueryKEMKeyResponse, error) {
	if req == nil || req.Address == "" {
		return nil, status.Error(codes.InvalidArgument, "address cannot be empty")
	}
	var addr sdk.AccAddress
	if common.IsHexAddress(req.Address) {
		addr = sdk.AccAddress(common.HexToAddress(req.Address).Bytes())
	} else {
		a, err := sdk.AccAddressFromBech32(req.Address)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid address: %s", err)
		}
		addr = a
	}

	ctx := sdk.UnwrapSDKContext(goCtx)
	info, found := q.keeper.GetKEMKey(ctx, addr)
	if !found {
		return &types.QueryKEMKeyResponse{Found: false}, nil
	}
	name := info.AlgorithmID.String()
	if algo, err := q.keeper.GetAlgorithm(ctx, info.AlgorithmID); err == nil && algo.Name != "" {
		name = algo.Name
	}
	return &types.QueryKEMKeyResponse{
		Found: true,
		Key: &types.KEMKeyView{
			Address:          info.Address,
			AlgorithmId:      uint32(info.AlgorithmID),
			AlgorithmName:    name,
			PublicKey:        info.PublicKey,
			RegisteredHeight: info.RegisteredHeight,
		},
	}, nil
}
