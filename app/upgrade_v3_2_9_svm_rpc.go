package app

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// svmOwnerIndexer is implemented by the full SVM keeper.
type svmOwnerIndexer interface {
	EnsureOwnerIndex(ctx sdk.Context) (int, error)
}

// upgradeV3_2_9SVMOwnerIndex builds the owner -> account index of the SVM
// account store for the accounts that exist at the plan height
// (svm-account-owner-index, enabled just before by the same handler). From
// then on every account write keeps it. A build without SVM has no keeper
// that indexes and writes nothing.
func (app *QoreChainApp) upgradeV3_2_9SVMOwnerIndex(ctx sdk.Context) error {
	ix, ok := app.SVMKeeper.(svmOwnerIndexer)
	if !ok {
		return nil
	}
	n, err := ix.EnsureOwnerIndex(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		app.Logger().Info("v3.2.9: SVM owner index built", "accounts", n)
	}
	return nil
}
