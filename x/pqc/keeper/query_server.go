package keeper

import (
	"context"
	"strings"

	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/qorechain/qorechain-core/x/pqc/types"
	svmtypes "github.com/qorechain/qorechain-core/x/svm/types"
)

// QueryServer implements the generated types.QueryServer gRPC interface,
// exposing registered PQC key information for an account.
type QueryServer struct {
	keeper Keeper
}

// NewQueryServer creates a PQC gRPC query server.
func NewQueryServer(k Keeper) types.QueryServer {
	return &QueryServer{keeper: k}
}

// Account returns the registered PQC key information for a bech32 address.
func (q QueryServer) Account(goCtx context.Context, req *types.QueryAccountRequest) (*types.QueryAccountResponse, error) {
	if req == nil || req.Address == "" {
		return nil, status.Error(codes.InvalidArgument, "address cannot be empty")
	}
	if _, err := sdk.AccAddressFromBech32(req.Address); err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid bech32 address: %s", err)
	}

	ctx := sdk.UnwrapSDKContext(goCtx)
	info, found := q.keeper.GetPQCAccount(ctx, req.Address)
	if !found {
		return &types.QueryAccountResponse{Found: false}, nil
	}

	classical, source := q.classicalKey(ctx, req.Address, info.ECDSAPubkey)
	return &types.QueryAccountResponse{
		Found: true,
		Account: &types.PQCAccountView{
			Address:              info.Address,
			PublicKey:            info.PublicKey,
			AlgorithmId:          uint32(info.AlgorithmID),
			AlgorithmName:        info.AlgorithmID.String(),
			EcdsaPubkey:          classical,
			KeyType:              info.KeyType,
			CreatedAtHeight:      info.CreatedAtHeight,
			MigrationPublicKey:   info.MigrationPublicKey,
			MigrationAlgorithmId: uint32(info.MigrationAlgorithmID),
			ClassicalKeySource:   source,
			PossessionProven:     info.PossessionProven,
		},
	}, nil
}

// Values of PQCAccountView.classical_key_source.
const (
	ClassicalKeySourceStored      = "stored"
	ClassicalKeySourceAuthAccount = "auth_account"
	ClassicalKeySourceNone        = "none"
)

// classicalKey answers ecdsa_pubkey for the account query.
// Most registrations store no classical key (the SDK sends an empty one), and
// the record then read as a hybrid key with no classical half. When nothing is
// stored, the auth account's own secp256k1 key is the classical key that
// actually signs for the account, so it is shown instead, labelled as such.
// Query path only: nothing on chain reads this.
func (q QueryServer) classicalKey(ctx sdk.Context, address string, stored []byte) ([]byte, string) {
	if len(stored) > 0 {
		return stored, ClassicalKeySourceStored
	}
	if q.keeper.accounts == nil {
		return nil, ClassicalKeySourceNone
	}
	addr, err := sdk.AccAddressFromBech32(address)
	if err != nil {
		return nil, ClassicalKeySourceNone
	}
	acc := q.keeper.accounts.GetAccount(ctx, addr)
	if acc == nil {
		return nil, ClassicalKeySourceNone
	}
	pk := acc.GetPubKey()
	if pk == nil || len(pk.Bytes()) != types.CompressedSecp256k1Size {
		return nil, ClassicalKeySourceNone
	}
	return pk.Bytes(), ClassicalKeySourceAuthAccount
}

// EVMWindow returns an address's EVM-lane authorisation window and what remains of
// it. A wallet uses this to show the user what they have authorised, and a caller
// who was refused uses it to see which bound stopped them.
func (q QueryServer) EVMWindow(goCtx context.Context, req *types.QueryEVMWindowRequest) (*types.QueryEVMWindowResponse, error) {
	if req == nil || req.Address == "" {
		return nil, status.Error(codes.InvalidArgument, "address cannot be empty")
	}
	addr, err := sdk.AccAddressFromBech32(req.Address)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid bech32 address: %s", err)
	}

	ctx := sdk.UnwrapSDKContext(goCtx)
	w, found := q.keeper.GetEVMWindow(ctx, addr)
	if !found {
		return &types.QueryEVMWindowResponse{Found: false}, nil
	}

	height := uint64(ctx.BlockHeight())
	blocks, txs, value := w.Remaining(height)
	return &types.QueryEVMWindowResponse{
		Found:           true,
		Live:            w.IsLive(height, sdkmath.ZeroInt()),
		OpenedHeight:    w.OpenedHeight,
		ExpiryHeight:    w.ExpiryHeight,
		MaxTxs:          w.MaxTxs,
		UsedTxs:         w.UsedTxs,
		MaxValue:        w.MaxValue.String(),
		UsedValue:       w.UsedValue.String(),
		RemainingBlocks: blocks,
		RemainingTxs:    txs,
		RemainingValue:  value.String(),
		NativeOnly:      w.NativeOnly,
		AllowedTargets:  w.AllowedTargets,
		// The rest of the scope the window was opened with.
		Validators:        w.Validators,
		StakingValidators: w.StakingValidators,
		IbcReceivers:      w.IBCReceivers,
	}, nil
}

// SVMWindow returns an address's SVM-lane authorisation window and what remains
// of it, the key it binds, and whether the key was proven and is usable.
func (q QueryServer) SVMWindow(goCtx context.Context, req *types.QuerySVMWindowRequest) (*types.QuerySVMWindowResponse, error) {
	if req == nil || req.Address == "" {
		return nil, status.Error(codes.InvalidArgument, "address cannot be empty")
	}
	addr, err := sdk.AccAddressFromBech32(req.Address)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid bech32 address: %s", err)
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	w, found := q.keeper.GetSVMWindow(ctx, addr)
	if !found {
		return q.svmWindowResponse(ctx, nil, types.SVMAuthWindow{}, false), nil
	}
	return q.svmWindowResponse(ctx, addr, w, true), nil
}

// SVMWindowByKey returns the window that binds a Solana key, if any.
func (q QueryServer) SVMWindowByKey(goCtx context.Context, req *types.QuerySVMWindowByKeyRequest) (*types.QuerySVMWindowResponse, error) {
	if req == nil || req.SvmPubkey == "" {
		return nil, status.Error(codes.InvalidArgument, "svm_pubkey cannot be empty")
	}
	pk, err := svmtypes.Base58DecodeCanonical(req.SvmPubkey)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid svm_pubkey: %s", err)
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	addr, w, found := q.keeper.GetSVMWindowByPubkey(ctx, pk)
	return q.svmWindowResponse(ctx, addr, w, found), nil
}

// SVMWindowKeyProof returns the window-proof nonce of a Solana key and, with
// a sender, the exact text its svm_key_proof signs.
func (q QueryServer) SVMWindowKeyProof(goCtx context.Context, req *types.QuerySVMWindowKeyProofRequest) (*types.QuerySVMWindowKeyProofResponse, error) {
	if req == nil || req.SvmPubkey == "" {
		return nil, status.Error(codes.InvalidArgument, "svm_pubkey cannot be empty")
	}
	pk, err := svmtypes.Base58DecodeCanonical(req.SvmPubkey)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid svm_pubkey: %s", err)
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	nonce := q.keeper.SVMWindowKeyNonce(ctx, pk)
	res := &types.QuerySVMWindowKeyProofResponse{
		SvmPubkey:        svmtypes.Base58Encode(pk),
		Nonce:            nonce,
		KeyProofRequired: q.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCSVMWindowKeyProof),
		ChainId:          ctx.ChainID(),
	}
	if req.Sender != "" {
		if _, err := sdk.AccAddressFromBech32(req.Sender); err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid sender: %s", err)
		}
		// The sender as OpenSVMWindow verifies it (its
		// canonical form), so a client that queries with another form of the
		// same address signs the bytes the chain accepts.
		res.SignBytes = string(types.SVMWindowKeyProofSignBytes(ctx.ChainID(), q.keeper.canonicalAcc(ctx, req.Sender), pk, nonce))
	}
	return res, nil
}

func (q QueryServer) svmWindowResponse(ctx sdk.Context, addr sdk.AccAddress, w types.SVMAuthWindow, found bool) *types.QuerySVMWindowResponse {
	required := q.keeper.ProtocolFeatureEnabled(ctx, types.FeaturePQCSVMWindowKeyProof)
	if !found {
		return &types.QuerySVMWindowResponse{Found: false, KeyProofRequired: required}
	}
	height := uint64(ctx.BlockHeight())
	blocks, txs, value := w.Remaining(height)
	usable := q.keeper.SVMWindowKeyUsable(ctx, addr) && q.keeper.UsablePQCKey(ctx, addr.String())
	return &types.QuerySVMWindowResponse{
		Found:            true,
		Address:          addr.String(),
		SvmPubkey:        w.Pubkey,
		Live:             w.IsLive(height, sdkmath.ZeroInt()) && q.keeper.SVMWindowKeyUsable(ctx, addr),
		OpenedHeight:     w.OpenedHeight,
		ExpiryHeight:     w.ExpiryHeight,
		MaxTxs:           w.MaxTxs,
		UsedTxs:          w.UsedTxs,
		MaxValue:         w.MaxValue.String(),
		UsedValue:        w.UsedValue.String(),
		RemainingBlocks:  blocks,
		RemainingTxs:     txs,
		RemainingValue:   value.String(),
		AllowedPrograms:  w.AllowedPrograms,
		KeyProven:        w.KeyProven,
		KeyProofRequired: required,
		KeyUsable:        usable,
		KeyProofNonce:    q.svmKeyNonceOf(ctx, w.Pubkey),
		BridgeMaxTxs:     w.BridgeMaxTxs,
		BridgeUsedTxs:    w.BridgeUsedTxs,
		BridgeMaxValue:   w.BridgeMax().String(),
		BridgeUsedValue:  w.BridgeUsed().String(),
	}
}

// svmKeyNonceOf is the window-proof nonce of a base58 key (0 when the key
// does not decode).
func (q QueryServer) svmKeyNonceOf(ctx sdk.Context, key string) uint64 {
	pk, err := svmtypes.Base58DecodeCanonical(key)
	if err != nil {
		return 0
	}
	return q.keeper.SVMWindowKeyNonce(ctx, pk)
}

// EVMDelegationConsent returns an address's EIP-7702 delegation consent and what
// a client needs to sign the matching tuple without guessing: the delegation
// installed now and the account's EVM nonce.
func (q QueryServer) EVMDelegationConsent(goCtx context.Context, req *types.QueryEVMDelegationConsentRequest) (*types.QueryEVMDelegationConsentResponse, error) {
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
	res := &types.QueryEVMDelegationConsentResponse{}
	evmAddr := common.BytesToAddress(addr)
	if target, ok := q.keeper.currentDelegation(ctx, evmAddr); ok {
		res.CurrentDelegate = strings.ToLower(target.Hex())
	}
	if q.keeper.evm != nil && q.keeper.evm.k != nil {
		res.Nonce = q.keeper.evm.k.GetNonce(ctx, evmAddr)
	}
	if c, found := q.keeper.GetEVMDelegationConsent(ctx, addr); found {
		res.Found = true
		res.Live = c.IsLive(uint64(ctx.BlockHeight()))
		res.Delegate = c.Delegate
		res.GrantedHeight = c.GrantedHeight
		res.ExpiryHeight = c.ExpiryHeight
	}
	return res, nil
}

// ProtocolFeatures lists every protocol feature this binary knows with whether
// it is enabled at the current height, then any enabled feature it does not
// know. Read-only: a client (or an operator before an upgrade) can see which
// switches are on without decoding the store.
func (q QueryServer) ProtocolFeatures(goCtx context.Context, _ *types.QueryProtocolFeaturesRequest) (*types.QueryProtocolFeaturesResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	res := &types.QueryProtocolFeaturesResponse{Height: ctx.BlockHeight()}
	seen := make(map[string]bool)
	add := func(name string, staged bool) {
		if seen[name] {
			return
		}
		seen[name] = true
		res.Features = append(res.Features, &types.ProtocolFeatureStatus{
			Name: name, Enabled: q.keeper.ProtocolFeatureEnabled(ctx, name), Known: true, Staged: staged,
		})
	}
	for _, f := range types.AllProtocolFeatures {
		add(f, false)
	}
	for _, f := range types.StagedProtocolFeatures {
		add(f, true)
	}
	// Chain-scoped features are known and released on the chain their handler
	// names; elsewhere they simply report enabled=false.
	for _, f := range types.ChainScopedProtocolFeatures {
		add(f, false)
	}
	for _, f := range q.keeper.EnabledProtocolFeatures(ctx) {
		if !seen[f] {
			seen[f] = true
			res.Features = append(res.Features, &types.ProtocolFeatureStatus{Name: f, Enabled: true})
		}
	}
	return res, nil
}

// Params returns the module parameters with the hybrid signature mode and the
// default algorithm spelled out. Read-only; served at /qorechain/pqc/v1/params,
// which answered 501 before (a relayer or wallet had to read the mode from
// genesis or guess it).
func (q QueryServer) Params(goCtx context.Context, _ *types.QueryParamsRequest) (*types.QueryParamsResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	p := q.keeper.GetParams(ctx)
	return &types.QueryParamsResponse{Params: &types.ParamsView{
		PqcPrimary:               p.PQCPrimary,
		AllowClassicalFallback:   p.AllowClassicalFallback,
		MinSecurityLevel:         p.MinSecurityLevel,
		DefaultMigrationBlocks:   p.DefaultMigrationBlocks,
		DefaultSignatureAlgo:     uint32(p.DefaultSignatureAlgo),
		DefaultSignatureAlgoName: p.DefaultSignatureAlgo.String(),
		HybridSignatureMode:      uint32(p.HybridSignatureMode),
		HybridSignatureModeName:  p.HybridSignatureMode.String(),
	}}, nil
}
