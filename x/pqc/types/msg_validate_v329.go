package types

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// Validate checks the sender, as the CloseEVMWindow handler does first. It is
// NOT ValidateBasic (block execution would replay differently); the CheckTx-only
// mempool decorator calls it.
func (m MsgCloseEVMWindow) Validate() error {
	if _, err := sdk.AccAddressFromBech32(m.Sender); err != nil {
		return fmt.Errorf("invalid sender: %w", err)
	}
	return nil
}

// Validate checks the sender, as the ClearEVMDelegation handler does. CheckTx
// only, see MsgCloseEVMWindow.Validate.
func (m MsgClearEVMDelegation) Validate() error {
	if _, err := sdk.AccAddressFromBech32(m.Sender); err != nil {
		return fmt.Errorf("invalid sender: %w", err)
	}
	return nil
}
