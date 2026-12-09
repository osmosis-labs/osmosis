package v33

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
	authkeeper "github.com/cosmos/cosmos-sdk/x/auth/keeper"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
)

// convertClawbackVestingAccounts converts every clawback vesting account that has fully vested, or
// whose vesting schedule is invalid, to a base account with the same address, account number,
// sequence and public key. Balances are not moved. A fully vested account has no unvested coins left,
// so the funder has nothing to claw back. Clawback vesting accounts still vesting are left unchanged.
// It returns the addresses of the converted accounts.
func convertClawbackVestingAccounts(ctx sdk.Context, accountKeeper *authkeeper.AccountKeeper) ([]string, error) {
	blockTime := ctx.BlockTime().Unix()
	var toConvert []*vestingtypes.ClawbackVestingAccount
	err := accountKeeper.Accounts.Walk(ctx, nil, func(_ sdk.AccAddress, acc sdk.AccountI) (bool, error) {
		clawbackAcc, ok := acc.(*vestingtypes.ClawbackVestingAccount)
		if ok && (isFullyVested(clawbackAcc, blockTime) || hasInvalidVestingSchedule(clawbackAcc)) {
			toConvert = append(toConvert, clawbackAcc)
		}
		return false, nil
	})
	if err != nil {
		return nil, err
	}

	converted := make([]string, 0, len(toConvert))
	for _, clawbackAcc := range toConvert {
		accountKeeper.SetAccount(ctx, clawbackAcc.BaseAccount)
		converted = append(converted, clawbackAcc.Address)
	}
	return converted, nil
}

// isFullyVested reports whether both the lockup and the vesting schedule have ended at blockTime.
// EndTime is the later of the two schedules' ends, and the SDK fork reads every coin as unlocked
// and vested from EndTime on.
func isFullyVested(acc *vestingtypes.ClawbackVestingAccount, blockTime int64) bool {
	return blockTime >= acc.EndTime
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
