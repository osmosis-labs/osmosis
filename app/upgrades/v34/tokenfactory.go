package v34

import (
	"errors"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authkeeper "github.com/cosmos/cosmos-sdk/x/auth/keeper"

	tokenfactorytypes "github.com/osmosis-labs/osmosis/v33/x/tokenfactory/types"
)

// renumberTokenFactoryModuleAccount gives the x/tokenfactory module account its own account number
// and returns whether it changed.
//
// The account was first created without drawing an account number, so it holds number 0, which
// belongs to a user account that the by-number index serves. Writing the module account with a new
// number removes the index entry of its old number, whichever account it points to, so the user
// account is written back, unchanged, to restore its entry.
func renumberTokenFactoryModuleAccount(ctx sdk.Context, ak *authkeeper.AccountKeeper) (bool, error) {
	moduleAcc := ak.GetModuleAccount(ctx, tokenfactorytypes.ModuleName)

	indexed, err := ak.Accounts.Indexes.Number.MatchExact(ctx, moduleAcc.GetAccountNumber())
	if err != nil && !errors.Is(err, collections.ErrNotFound) {
		return false, err
	}
	if moduleAcc.GetAddress().Equals(indexed) {
		return false, nil
	}

	if err := moduleAcc.SetAccountNumber(ak.NextAccountNumber(ctx)); err != nil {
		return false, err
	}
	ak.SetModuleAccount(ctx, moduleAcc)

	if owner := ak.GetAccount(ctx, indexed); owner != nil {
		ak.SetAccount(ctx, owner)
	}
	return true, nil
}
