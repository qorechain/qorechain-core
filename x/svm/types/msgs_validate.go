package types

import (
	errorsmod "cosmossdk.io/errors"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// ValidateBasic implementations for the proto-generated SVM messages.

func (m *MsgDeployProgram) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Sender); err != nil {
		return errorsmod.Wrapf(ErrInvalidAddress, "invalid sender: %s", err)
	}
	if len(m.Bytecode) == 0 {
		return errorsmod.Wrap(ErrInvalidBytecode, "bytecode cannot be empty")
	}
	return nil
}

func (m *MsgExecuteProgram) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Sender); err != nil {
		return errorsmod.Wrapf(ErrInvalidAddress, "invalid sender: %s", err)
	}
	// NOTE: a zero program ID is VALID — it is the System Program's address
	// (32 zero bytes, standard Solana convention), used for native transfers /
	// account creation. So we do not reject it here.
	if m.Auth != nil {
		if m.Auth.Scheme == "" || len(m.Auth.Pubkey) == 0 || len(m.Auth.Signature) == 0 {
			return errorsmod.Wrap(ErrInvalidInstruction, "auth requires scheme, pubkey and signature")
		}
	}
	return nil
}

func (m *MsgCreateAccount) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Sender); err != nil {
		return errorsmod.Wrapf(ErrInvalidAddress, "invalid sender: %s", err)
	}
	if m.Owner == (Bytes32{}) {
		return errorsmod.Wrap(ErrInvalidAccountOwner, "owner cannot be zero")
	}
	return nil
}

func (m *MsgRegisterSVMPQCKey) ValidateBasic() error {
	if _, err := sdk.AccAddressFromBech32(m.Sender); err != nil {
		return errorsmod.Wrapf(ErrInvalidAddress, "invalid sender: %s", err)
	}
	if m.SVMAddr == (Bytes32{}) {
		return errorsmod.Wrap(ErrInvalidAddress, "SVM address cannot be zero")
	}
	if len(m.PQCPubKey) == 0 {
		return errorsmod.Wrap(ErrInvalidSignature, "PQC public key cannot be empty")
	}
	return nil
}

// ValidateBasic checks the relayer address and that the carried bytes parse
// as a Solana transaction. Signatures are verified in the ante handler and
// again in the message handler, never here, so a node does not spend ed25519
// work on a transaction that fails cheaper checks first.
func (m *MsgSolanaTransaction) ValidateBasic() error {
	relayer, err := sdk.AccAddressFromBech32(m.Relayer)
	if err != nil {
		return errorsmod.Wrapf(ErrInvalidAddress, "invalid relayer: %s", err)
	}
	// The canonical spelling only. MsgSolanaTransaction
	// is new in v3.2.9, so no transaction before it is affected.
	if relayer.String() != m.Relayer {
		return errorsmod.Wrapf(ErrInvalidAddress, "relayer %q is not in its canonical form %q", m.Relayer, relayer.String())
	}
	// Stateless: Solana's instruction-account rule (a repeated account index
	// in one instruction) is admitted here; the keeper refuses it while
	// svm-solana-duplicate-accounts is off.
	if _, err := ParseSolanaTransactionDup(m.Transaction); err != nil {
		return errorsmod.Wrap(ErrInvalidSolanaTx, err.Error())
	}
	return nil
}
