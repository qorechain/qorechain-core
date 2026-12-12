package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// Ensure msgServer satisfies the proto-generated MsgServer interface.
var _ types.MsgServer = (*msgServer)(nil)

// These thin wrappers adapt the keeper's error-returning handlers to the
// proto-generated MsgServer signatures (returning a response message).

func (s *msgServer) RegisterPQCKey(ctx context.Context, msg *types.MsgRegisterPQCKey) (*types.MsgRegisterPQCKeyResponse, error) {
	if err := s.requireOwnKeyMessage(sdk.UnwrapSDKContext(ctx), msg.Sender, msg); err != nil {
		return nil, err
	}
	if c := s.keeper.canonicalAcc(sdk.UnwrapSDKContext(ctx), msg.Sender); c != msg.Sender {
		m := *msg
		m.Sender = c
		msg = &m
	}
	if err := s.registerPQCKeyImpl(ctx, msg); err != nil {
		return nil, err
	}
	return &types.MsgRegisterPQCKeyResponse{}, nil
}

func (s *msgServer) RegisterPQCKeyV2(ctx context.Context, msg *types.MsgRegisterPQCKeyV2) (*types.MsgRegisterPQCKeyV2Response, error) {
	if err := s.requireOwnKeyMessage(sdk.UnwrapSDKContext(ctx), msg.Sender, msg); err != nil {
		return nil, err
	}
	if c := s.keeper.canonicalAcc(sdk.UnwrapSDKContext(ctx), msg.Sender); c != msg.Sender {
		m := *msg
		m.Sender = c
		msg = &m
	}
	if err := s.registerPQCKeyV2Impl(ctx, msg); err != nil {
		return nil, err
	}
	return &types.MsgRegisterPQCKeyV2Response{}, nil
}

func (s *msgServer) MigratePQCKey(ctx context.Context, msg *types.MsgMigratePQCKey) (*types.MsgMigratePQCKeyResponse, error) {
	if err := s.requireOwnKeyMessage(sdk.UnwrapSDKContext(ctx), msg.Sender, msg); err != nil {
		return nil, err
	}
	if c := s.keeper.canonicalAcc(sdk.UnwrapSDKContext(ctx), msg.Sender); c != msg.Sender {
		m := *msg
		m.Sender = c
		msg = &m
	}
	if err := s.migratePQCKeyImpl(ctx, msg); err != nil {
		return nil, err
	}
	return &types.MsgMigratePQCKeyResponse{}, nil
}

func (s *msgServer) RotatePQCKey(ctx context.Context, msg *types.MsgRotatePQCKey) (*types.MsgRotatePQCKeyResponse, error) {
	if err := s.requireOwnKeyMessage(sdk.UnwrapSDKContext(ctx), msg.Sender, msg); err != nil {
		return nil, err
	}
	if c := s.keeper.canonicalAcc(sdk.UnwrapSDKContext(ctx), msg.Sender); c != msg.Sender {
		m := *msg
		m.Sender = c
		msg = &m
	}
	if err := s.rotatePQCKeyImpl(ctx, msg); err != nil {
		return nil, err
	}
	return &types.MsgRotatePQCKeyResponse{}, nil
}

func (s *msgServer) DeprecateAlgorithm(ctx context.Context, msg *types.MsgDeprecateAlgorithm) (*types.MsgDeprecateAlgorithmResponse, error) {
	if err := s.deprecateAlgorithmImpl(ctx, msg); err != nil {
		return nil, err
	}
	return &types.MsgDeprecateAlgorithmResponse{}, nil
}

func (s *msgServer) DisableAlgorithm(ctx context.Context, msg *types.MsgDisableAlgorithm) (*types.MsgDisableAlgorithmResponse, error) {
	if err := s.disableAlgorithmImpl(ctx, msg); err != nil {
		return nil, err
	}
	return &types.MsgDisableAlgorithmResponse{}, nil
}

// requireOwnKeyMessage refuses, from FeaturePQCKeyRegistrationOwnMessage, a
// key registration or management message that is not one of the
// transaction's own top-level messages. A top-level message is signed by
// every account it names as its signer, so the key an account authenticates
// with is chosen by that account's own signature; a copy dispatched by an
// x/group proposal, authz, a contract or another module is a different value
// and never matches. It is checked on the message the router handed over,
// before any canonical copy is made. Below the switch it reads nothing.
func (s *msgServer) requireOwnKeyMessage(ctx sdk.Context, sender string, msg sdk.Msg) error {
	if !s.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCKeyRegistrationOwnMessage) {
		return nil
	}
	if !types.IsTopLevelMessage(ctx, msg) {
		return types.ErrSignerNotPQCVerified.Wrapf(
			"%s did not send this key message itself: it must be one of the account's own transaction messages, "+
				"not dispatched through a group proposal, authz, a contract or another module", sender)
	}
	return nil
}
