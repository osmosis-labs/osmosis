package v33

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
	authkeeper "github.com/cosmos/cosmos-sdk/x/auth/keeper"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
)

// convertInvalidClawbackVestingAccounts converts every clawback vesting account whose vesting schedule
// is invalid to a base account with the same address, account number, sequence and public key.
// Balances are not moved. Valid clawback vesting accounts are left unchanged.
// It returns the addresses of the converted accounts.
func convertInvalidClawbackVestingAccounts(ctx sdk.Context, accountKeeper *authkeeper.AccountKeeper) ([]string, error) {
	var invalid []*vestingtypes.ClawbackVestingAccount
	err := accountKeeper.Accounts.Walk(ctx, nil, func(_ sdk.AccAddress, acc sdk.AccountI) (bool, error) {
		if clawbackAcc, ok := acc.(*vestingtypes.ClawbackVestingAccount); ok && hasInvalidVestingSchedule(clawbackAcc) {
			invalid = append(invalid, clawbackAcc)
		}
		return false, nil
	})
	if err != nil {
		return nil, err
	}

	converted := make([]string, 0, len(invalid))
	for _, clawbackAcc := range invalid {
		accountKeeper.SetAccount(ctx, clawbackAcc.BaseAccount)
		converted = append(converted, clawbackAcc.Address)
	}
	return converted, nil
}

// hasInvalidVestingSchedule reports whether the account's lockup or vesting schedule is invalid.
func hasInvalidVestingSchedule(acc *vestingtypes.ClawbackVestingAccount) bool {
	for _, periods := range [][]vestingtypes.Period{acc.LockupPeriods, acc.VestingPeriods} {
		for _, period := range periods {
			for _, coin := range period.Amount {
				if coin.Amount.IsNil() || coin.Amount.IsNegative() {
					return true
				}
			}
		}
	}
	return false
}
