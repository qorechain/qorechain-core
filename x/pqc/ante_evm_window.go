package pqc

import (
	"math/big"

	sdkmath "cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	errortypes "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"

	evmtypes "github.com/cosmos/evm/x/vm/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// The decorator that makes the post-quantum requirement true on the EVM lane.
//
// WHAT WAS WRONG. app/ante.go routes any transaction carrying
// ExtensionOptionsEthereumTx to a handler with exactly one decorator, the cosmos/evm
// mono decorator. Every QoreChain decorator is skipped on that lane, including both
// PQC decorators. The consequence was not theoretical: an account that had never
// registered a post-quantum key, and therefore could not sign a single Cosmos
// transaction, moved 1,940 QOR on mainnet in two transactions, in July and August.
// The chain's stated rule, that every account must hold an ML-DSA-87 key before
// transacting, was true of one lane out of three.
//
// WHY THE FIX LOOKS LIKE THIS. A post-quantum signature cannot travel with an EVM
// transaction. MetaMask signs secp256k1 over an Ethereum transaction, has no way to
// attach a second signature, and does not implement eth_signTransaction, so there is
// not even a moment between signing and broadcast in which one could be added. Any
// design that requires a per-transaction ML-DSA signature on this lane therefore
// does not restrict MetaMask, it excludes it.
//
// So the authorisation travels ahead of the transaction instead. The account opens a
// bounded window with a Cosmos-lane message, which carries the ordinary post-quantum
// requirement, and this decorator admits only transactions covered by a live window.
// The classical key alone is never sufficient to move value, and inside a window an
// unmodified MetaMask transaction works, because the check reads chain state rather
// than anything in the transaction.
//
// ORDERING MATTERS. This decorator must run AFTER the mono decorator, which is what
// verifies the Ethereum signature and establishes the sender. Before it, the From
// field is a decoded claim rather than a verified fact, and a check against an
// unverified sender would let anyone consume someone else's window.

// EVMWindowKeeper is what this decorator needs from x/pqc.
type EVMWindowKeeper interface {
	HasPQCAccount(ctx sdk.Context, address string) bool
	GetEVMWindow(ctx sdk.Context, addr sdk.AccAddress) (types.EVMAuthWindow, bool)
	ConsumeEVMWindow(ctx sdk.Context, addr sdk.AccAddress, outflow sdkmath.Int) error
	ConsumeEVMDelegationConsent(ctx sdk.Context, addr sdk.AccAddress, delegate common.Address) error
	ProtocolFeatureEnabled(ctx sdk.Context, name string) bool
}

// EVMStateReader is what the decorator reads from the EVM module to tell which
// EIP-7702 authorizations will take effect.
type EVMStateReader interface {
	GetNonce(ctx sdk.Context, addr common.Address) uint64
	GetCodeHash(ctx sdk.Context, addr common.Address) common.Hash
	GetCode(ctx sdk.Context, codeHash common.Hash) []byte
}

// EVMWindowDecorator enforces the post-quantum authorisation window on the EVM lane.
type EVMWindowDecorator struct {
	keeper EVMWindowKeeper
	evm    EVMStateReader
}

// NewEVMWindowDecorator returns the decorator.
func NewEVMWindowDecorator(k EVMWindowKeeper, evm EVMStateReader) EVMWindowDecorator {
	return EVMWindowDecorator{keeper: k, evm: evm}
}

// AnteHandle admits an EVM transaction only if its sender holds a registered
// post-quantum key and a live authorisation window that covers it.
func (d EVMWindowDecorator) AnteHandle(
	ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler,
) (sdk.Context, error) {
	// The mark says this context belongs to an EVM-lane transaction whose
	// signature has been verified; the MsgEthereumTx handler refuses any other
	// (see x/pqc/types/evm_lane.go). It is a fact, not a check, so it is set
	// whatever follows.
	ctx = types.WithEVMLaneAnte(ctx)
	// The MsgEthereumTx this transaction carries at top level, and so how many
	// executions of the handler it accounts for (evm-dispatch-top-level-only).
	// A fact like the mark, recorded whatever follows.
	ctx = types.WithEVMLaneDispatchBudget(ctx, countEthereumTxs(tx))

	// No single EVM transaction may ask for more gas than the transaction
	// gas cap (FeatureEVMTxGasCap), whatever the block allows: it bounds the
	// work one transaction can buy. Checked in simulation too, so a preview
	// fails where delivery would.
	if err := d.checkGasCap(ctx, tx); err != nil {
		return ctx, err
	}

	// Simulation estimates gas for a transaction that has not been authorised yet,
	// so refusing here would make it impossible to find out what a transaction costs
	// before opening a window for it. Simulation moves nothing.
	if simulate {
		return next(ctx, tx, simulate)
	}

	// The requirement is switched on by a release upgrade, at one height on
	// every node, and never before: this release ships the mechanism (window
	// messages, query, CLI) with the refusal staged for the next one, so the
	// lane reopens after the locked-balance fix without changing what wallets
	// must do. Below the switch this decorator admits everything.
	if !d.keeper.ProtocolFeatureEnabled(ctx, types.FeatureEVMPQCAuthorisationWindow) {
		return next(ctx, tx, simulate)
	}
	for _, msg := range tx.GetMsgs() {
		ethMsg, ok := msg.(*evmtypes.MsgEthereumTx)
		if !ok {
			continue
		}

		from := ethMsg.GetFrom()
		if from.Empty() {
			// The mono decorator sets this from the recovered signature. Empty here
			// means this decorator is running in the wrong order, and continuing
			// would check nothing at all.
			return ctx, types.ErrInvalidEVMWindow.Wrap(
				"EVM sender is not established; the window decorator must run after " +
					"signature verification")
		}

		if !d.hasLaneKey(ctx, from.String()) {
			return ctx, types.ErrNoEVMWindow.Wrapf(
				"account %s has no usable registered post-quantum key; the EVM lane requires "+
					"one, like every other lane", from.String())
		}

		// The window's scope, if its holder gave it one: the value bound counts
		// native QOR only, so a token transfer or any other contract call is
		// bounded by where it may go instead.
		if d.keeper.ProtocolFeatureEnabled(ctx, types.FeatureEVMPQCWindowTargets) {
			if err := d.checkScope(ctx, from, ethMsg); err != nil {
				return ctx, err
			}
		}

		if err := d.keeper.ConsumeEVMWindow(ctx, from, evmOutflow(ethMsg)); err != nil {
			return ctx, err
		}

		// EIP-7702: every authority whose delegation this transaction installs
		// or clears must have consented with its own post-quantum key. The
		// sender's window above pays for the transaction; it does not speak for
		// the authorities.
		if d.keeper.ProtocolFeatureEnabled(ctx, types.FeatureEVM7702AuthorityConsent) {
			if err := d.checkAuthorizations(ctx, ethMsg); err != nil {
				return ctx, err
			}
		}
	}

	return next(ctx, tx, simulate)
}

// evmLimitsKeeper is implemented by the module's keeper; a test double that
// does not implement it has no gas cap.
type evmLimitsKeeper interface {
	GetEVMLimits(ctx sdk.Context) types.EVMLimits
}

// checkGasCap refuses an EVM transaction asking for more gas than the cap,
// from FeatureEVMTxGasCap.
func (d EVMWindowDecorator) checkGasCap(ctx sdk.Context, tx sdk.Tx) error {
	lk, ok := d.keeper.(evmLimitsKeeper)
	if !ok || !d.keeper.ProtocolFeatureEnabled(ctx, types.FeatureEVMTxGasCap) {
		return nil
	}
	maxGas := lk.GetEVMLimits(ctx).TxMaxGasOrDefault()
	for _, msg := range tx.GetMsgs() {
		ethMsg, ok := msg.(*evmtypes.MsgEthereumTx)
		if !ok {
			continue
		}
		if gas := ethMsg.GetGas(); gas > maxGas {
			return errortypes.ErrInvalidRequest.Wrapf(
				"EVM transaction asks for %d gas; the most one transaction may ask for is %d", gas, maxGas)
		}
	}
	return nil
}

// evmLaneKeyKeeper is implemented by the module's keeper: from
// FeatureEVMWindowUsableKey it also requires the key to be usable (not
// replaceable, algorithm not disabled), so a window opened while the key was
// usable stops admitting anything once it is not.
type evmLaneKeyKeeper interface {
	EVMLaneKey(ctx sdk.Context, address string) bool
}

// hasLaneKey is the key the EVM lane requires of the sender. A keeper that
// does not implement evmLaneKeyKeeper (a test double) is asked for a stored
// record, as before the switch.
func (d EVMWindowDecorator) hasLaneKey(ctx sdk.Context, address string) bool {
	if kk, ok := d.keeper.(evmLaneKeyKeeper); ok {
		return kk.EVMLaneKey(ctx, address)
	}
	return d.keeper.HasPQCAccount(ctx, address)
}

// checkScope refuses a transaction outside the scope of the sender's window.
//
// The reads are off the gas meter: a window without a scope, which is every
// window opened before the feature, must cost exactly what it did, and the
// scope is the holder's protection, not something the sender buys. A missing
// window is left to ConsumeEVMWindow, which refuses it with the usual error.
//
// From evm-precompile-window-scope every window, scoped or not, also refuses
// a transaction addressed to a value-moving standard precompile it does not
// list (see x/pqc/types/evm_window_precompiles.go). The precompile itself
// applies the same rule to every caller it acts for; refusing here keeps a
// transaction that could only fail out of the block.
func (d EVMWindowDecorator) checkScope(ctx sdk.Context, from sdk.AccAddress, ethMsg *evmtypes.MsgEthereumTx) error {
	free := ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	w, found := d.keeper.GetEVMWindow(free, from)
	if !found {
		return nil
	}
	precompileRule := d.keeper.ProtocolFeatureEnabled(free, types.FeatureEVMPrecompileWindowScope)
	if !w.HasScope() && !precompileRule {
		return nil
	}
	tx := ethMsg.AsTransaction()
	if tx == nil {
		if !w.HasScope() {
			// Refused downstream, as before the rule: it never executes.
			return nil
		}
		return types.ErrEVMWindowExhausted.Wrap("the window has a scope and the transaction cannot be decoded")
	}
	if precompileRule {
		// From evm-window-crossvm-bridge the cross-VM bridge (0x0901) is one
		// of the precompiles the window must list.
		bridgeRule := d.keeper.ProtocolFeatureEnabled(free, types.FeatureEVMWindowCrossVMBridge)
		if err := w.CheckValueMovingPrecompileWith(tx.To(), bridgeRule); err != nil {
			return types.ErrEVMWindowExhausted.Wrapf("the EVM authorisation window for %s does not admit this transaction: %s",
				from.String(), err)
		}
		if !w.HasScope() {
			return nil
		}
	}
	call := types.EVMWindowCall{
		To:      tx.To(),
		DataLen: len(tx.Data()),
	}
	if tx.Type() == ethtypes.SetCodeTxType {
		call.Authorizations = len(tx.SetCodeAuthorizations())
	}
	if w.NativeOnly && call.To != nil {
		if d.evm == nil {
			return types.ErrEVMWindowExhausted.Wrap("EVM state is not available to check the window's scope")
		}
		call.ToHasCode = len(d.evm.GetCode(free, d.evm.GetCodeHash(free, *call.To))) > 0
	}
	if err := w.CheckScope(call); err != nil {
		return types.ErrEVMWindowExhausted.Wrapf("the EVM authorisation window for %s does not admit this transaction: %s",
			from.String(), err)
	}
	return nil
}

// checkAuthorizations requires, and uses up, the consent of every authority
// whose tuple execution will apply.
//
// ONLY THOSE. Execution skips a tuple whose signature does not recover, whose
// chain id is neither zero nor this chain's, whose nonce is not the
// authority's current nonce, or whose authority carries code other than a
// delegation. Such a tuple installs nothing, so it needs no consent and must
// not use one up: otherwise anyone holding a victim's classical key could burn
// the victim's consent with a deliberately bad tuple, and an honest client that
// mispredicted a nonce would lose its consent for nothing. The checks mirror
// validateAuthorization in the EVM module, against the state execution will
// see: the mono decorator has already moved the sender's nonce, which is why a
// self-sponsored tuple carries the sender's nonce plus one.
//
// Two tuples for one authority are refused outright: execution would apply
// them in sequence against a moving nonce, and a consent covers one delegation.
func (d EVMWindowDecorator) checkAuthorizations(ctx sdk.Context, ethMsg *evmtypes.MsgEthereumTx) error {
	tx := ethMsg.AsTransaction()
	if tx == nil || tx.Type() != ethtypes.SetCodeTxType {
		return nil
	}
	auths := tx.SetCodeAuthorizations()
	if len(auths) > types.MaxEVMAuthorizationsPerTx {
		return types.ErrNoEVMDelegationConsent.Wrapf(
			"a type-4 transaction may carry at most %d authorizations on this chain, this one carries %d",
			types.MaxEVMAuthorizationsPerTx, len(auths))
	}
	if d.evm == nil {
		return types.ErrNoEVMDelegationConsent.Wrap("EVM state is not available to check authorizations")
	}
	chainID := evmtypes.GetEthChainConfig().ChainID

	seen := make(map[common.Address]bool, len(auths))
	for i := range auths {
		auth := auths[i]
		authority, err := auth.Authority()
		if err != nil {
			continue
		}
		if seen[authority] {
			return types.ErrNoEVMDelegationConsent.Wrapf(
				"authority %s appears in more than one authorization of this transaction", authority.Hex())
		}
		seen[authority] = true

		if !auth.ChainID.IsZero() && auth.ChainID.CmpBig(chainID) != 0 {
			continue
		}
		if auth.Nonce+1 < auth.Nonce {
			continue
		}
		code := d.evm.GetCode(ctx, d.evm.GetCodeHash(ctx, authority))
		if _, isDelegation := ethtypes.ParseDelegation(code); len(code) != 0 && !isDelegation {
			continue
		}
		if d.evm.GetNonce(ctx, authority) != auth.Nonce {
			continue
		}

		// This tuple will take effect.
		acc := sdk.AccAddress(authority.Bytes())
		if !d.hasLaneKey(ctx, acc.String()) {
			return types.ErrNoEVMDelegationConsent.Wrapf(
				"authority %s has no registered post-quantum key; an EIP-7702 delegation "+
					"of its account needs its post-quantum consent", acc.String())
		}
		if err := d.keeper.ConsumeEVMDelegationConsent(ctx, acc, auth.Address); err != nil {
			return err
		}
	}
	return nil
}

// evmOutflow is what this transaction can take out of the account, in uqor: the
// value it transfers plus the largest fee it could pay.
//
// BOTH, not just value. An attacker holding the classical key sets the gas price,
// so a window that bounded value alone would leave the account drainable through
// fees inside it. The fee cap is gas limit times gas price, which is exactly what
// the account must be able to cover, so it is the right bound even though the
// transaction will usually pay less.
//
// Rounding is upward in the conversion from the 18-decimal EVM unit to the
// 6-decimal base, so a long series of sub-uqor transfers cannot drain an account
// through a window that never appears to be consumed.
func evmOutflow(msg *evmtypes.MsgEthereumTx) sdkmath.Int {
	tx := msg.AsTransaction()
	if tx == nil {
		// An undecodable transaction is refused downstream. Charging it nothing here
		// is safe precisely because it never executes.
		return sdkmath.ZeroInt()
	}

	total := new(big.Int)
	if v := tx.Value(); v != nil {
		total.Add(total, v)
	}
	// GasFeeCap is the most this transaction can pay per unit of gas: for a legacy
	// transaction it is the gas price, for a dynamic-fee one the cap. Either way it
	// is the ceiling the account has to be able to cover, which is the right bound
	// even though the transaction will usually pay less.
	if price := tx.GasFeeCap(); price != nil {
		fee := new(big.Int).Mul(price, new(big.Int).SetUint64(tx.Gas()))
		total.Add(total, fee)
	}
	return types.WeiToUqorRoundUp(sdkmath.NewIntFromBigInt(total))
}

// countEthereumTxs is how many MsgEthereumTx tx carries at top level.
func countEthereumTxs(tx sdk.Tx) int {
	n := 0
	for _, msg := range tx.GetMsgs() {
		if _, ok := msg.(*evmtypes.MsgEthereumTx); ok {
			n++
		}
	}
	return n
}
