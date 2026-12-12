package types

import (
	"fmt"
	"math/big"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/ethereum/go-ethereum/common"
)

// Validate is the stateless part of the ExecuteCosmos handler's checks, in
// the same terms: a valid, strictly positive amount, a bech32 recipient that
// differs from the account. It is NOT ValidateBasic, which runs in block
// execution and would change how history replays; the CheckTx-only mempool
// decorator calls it, so a message the handler is certain to
// refuse does not cost its sender a fee.
func (m MsgExecuteCosmos) Validate() error {
	amount := sdk.Coins(m.Amount)
	if err := amount.Validate(); err != nil {
		return fmt.Errorf("invalid amount: %w", err)
	}
	if !amount.IsAllPositive() {
		return fmt.Errorf("amount must be positive")
	}
	if _, err := sdk.AccAddressFromBech32(m.To); err != nil {
		return fmt.Errorf("invalid recipient address")
	}
	if m.To == m.Account {
		return fmt.Errorf("recipient must differ from the account")
	}
	return nil
}

// Validate is the stateless part of the ExecuteEVM handler's checks (both
// lanes): a non-negative decimal value and, when set, a hex destination.
// CheckTx only, see MsgExecuteCosmos.Validate.
func (m MsgExecuteEVM) Validate() error {
	if m.Value != "" {
		v, ok := new(big.Int).SetString(m.Value, 10)
		if !ok || v.Sign() < 0 {
			return fmt.Errorf("invalid value")
		}
	}
	if m.To != "" && !common.IsHexAddress(m.To) {
		return fmt.Errorf("invalid destination address")
	}
	return nil
}
