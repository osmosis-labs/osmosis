package v33

import (
	"bytes"
	"errors"
	"fmt"
	"slices"

	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/osmosis-labs/osmosis/osmomath"
	"github.com/osmosis-labs/osmosis/v32/app/keepers"
	superfluidtypes "github.com/osmosis-labs/osmosis/v32/x/superfluid/types"
)

// superfluidCleanupResult counts what cleanupSuperfluid changed, for the upgrade log.
type superfluidCleanupResult struct {
	undelegatedAccounts int
	// missingValidators counts delegations skipped because their validator does not exist (see
	// undelegateIntermediaryAccounts).
	missingValidators int
	burned            osmomath.Int
	unlockedLocks     int
	deletedKeys       int
}

// cleanupSuperfluid exits every remaining superfluid position and deletes all superfluid state.
// Superfluid has had no enabled assets since proposal 956 and every OSMO equivalent multiplier is 0,
// so no OSMO is staked through it any more, but the intermediary accounts, the lock connections
// and the synthetic locks are still in state. It runs in three steps:
//
//  1. Every intermediary account delegation is instantly undelegated and the OSMO, which superfluid
//     minted, is burned with a matching supply offset, as superfluid itself does when a delegation
//     shrinks. The amount burned must not exceed MaxSuperfluidBurnAmount.
//  2. Every lock with an intermediary account connection or a synthetic lock is force unlocked.
//     This deletes its synthetic lock and returns gamm shares to the owner; for a CL lock the shares
//     are burned and the position becomes withdrawable, as when a CL lock matures normally.
//  3. Every key of the superfluid store is deleted (assets, multipliers, intermediary accounts and
//     connections) except the unpool whitelist, which MsgUnPoolWhitelistedPool still uses to exit
//     ordinary locks of those pools. The module parameters live in the params store and stay.
//
// Any error aborts the cleanup. The caller runs it in a cache context, so it is applied entirely
// or not at all.
func cleanupSuperfluid(ctx sdk.Context, keepers *keepers.AppKeepers) (superfluidCleanupResult, error) {
	result := superfluidCleanupResult{}
	var err error

	result.undelegatedAccounts, result.missingValidators, result.burned, err = undelegateIntermediaryAccounts(ctx, keepers)
	if err != nil {
		return result, fmt.Errorf("undelegating intermediary accounts: %w", err)
	}

	result.unlockedLocks, err = forceUnlockSuperfluidLocks(ctx, keepers)
	if err != nil {
		return result, fmt.Errorf("force unlocking superfluid locks: %w", err)
	}

	result.deletedKeys, err = deleteSuperfluidStore(ctx, keepers)
	if err != nil {
		return result, fmt.Errorf("deleting the superfluid store: %w", err)
	}
	return result, nil
}

// undelegateIntermediaryAccounts instantly undelegates the whole delegation of every intermediary
// account and burns the returned OSMO. It returns the number of accounts undelegated, the number of
// delegations skipped because their validator does not exist, and the amount burned. Accounts without
// a delegation are skipped.
//
// On mainnet a validator with delegations always exists. A testnet made with in-place-testnet deletes
// every validator but its own while keeping their delegations, which cannot be undelegated; they are
// skipped there so that the rest of the cleanup can still be tested.
func undelegateIntermediaryAccounts(ctx sdk.Context, keepers *keepers.AppKeepers) (int, int, osmomath.Int, error) {
	bondDenom, err := keepers.StakingKeeper.BondDenom(ctx)
	if err != nil {
		return 0, 0, osmomath.Int{}, err
	}

	undelegated, missingValidators := 0, 0
	burned := osmomath.ZeroInt()
	for _, acc := range keepers.SuperfluidKeeper.GetAllIntermediaryAccounts(ctx) {
		accAddr := acc.GetAccAddress()
		valAddr, err := sdk.ValAddressFromBech32(acc.ValAddr)
		if err != nil {
			return 0, 0, osmomath.Int{}, fmt.Errorf("intermediary account %s: %w", accAddr, err)
		}

		delegation, err := keepers.StakingKeeper.GetDelegation(ctx, accAddr, valAddr)
		if errors.Is(err, stakingtypes.ErrNoDelegation) {
			continue
		}
		if err != nil {
			return 0, 0, osmomath.Int{}, fmt.Errorf("intermediary account %s: %w", accAddr, err)
		}

		if _, err := keepers.StakingKeeper.GetValidator(ctx, valAddr); errors.Is(err, stakingtypes.ErrNoValidatorFound) {
			missingValidators++
			continue
		} else if err != nil {
			return 0, 0, osmomath.Int{}, fmt.Errorf("intermediary account %s: %w", accAddr, err)
		}

		// Undelegating all shares, rather than an amount of tokens, leaves no dust delegation behind.
		coins, err := keepers.StakingKeeper.InstantUndelegate(ctx, accAddr, valAddr, delegation.Shares)
		if err != nil {
			return 0, 0, osmomath.Int{}, fmt.Errorf("intermediary account %s: %w", accAddr, err)
		}
		undelegated++
		if coins.IsZero() {
			continue
		}
		if len(coins) != 1 || coins[0].Denom != bondDenom {
			return 0, 0, osmomath.Int{}, fmt.Errorf("intermediary account %s undelegated %s, expected only %s", accAddr, coins, bondDenom)
		}

		if err := keepers.BankKeeper.SendCoinsFromAccountToModule(ctx, accAddr, superfluidtypes.ModuleName, coins); err != nil {
			return 0, 0, osmomath.Int{}, fmt.Errorf("intermediary account %s: %w", accAddr, err)
		}
		if err := keepers.BankKeeper.BurnCoins(ctx, superfluidtypes.ModuleName, coins); err != nil {
			return 0, 0, osmomath.Int{}, fmt.Errorf("intermediary account %s: %w", accAddr, err)
		}
		// Superfluid lowered the supply offset when it minted this OSMO, so total supply with offsets
		// is unchanged by the burn.
		keepers.BankKeeper.AddSupplyOffset(ctx, bondDenom, coins[0].Amount)
		burned = burned.Add(coins[0].Amount)
	}

	if burned.GT(MaxSuperfluidBurnAmount) {
		return 0, 0, osmomath.Int{}, fmt.Errorf("burned %s%s, more than the expected maximum of %s", burned, bondDenom, MaxSuperfluidBurnAmount)
	}
	return undelegated, missingValidators, burned, nil
}

// forceUnlockSuperfluidLocks force unlocks every lock that has an intermediary account connection
// (superfluid staked) or a synthetic lock (superfluid staked or unbonding). A superfluid undelegation
// deletes the connection but leaves a superfluid unbonding synthetic lock, so both sets are needed.
// Only superfluid creates synthetic locks. It returns the number of locks unlocked.
func forceUnlockSuperfluidLocks(ctx sdk.Context, keepers *keepers.AppKeepers) (int, error) {
	lockIDs := []uint64{}
	for _, connection := range keepers.SuperfluidKeeper.GetAllLockIdIntermediaryAccountConnections(ctx) {
		lockIDs = append(lockIDs, connection.LockId)
	}
	for _, synthLock := range keepers.LockupKeeper.GetAllSyntheticLockups(ctx) {
		lockIDs = append(lockIDs, synthLock.UnderlyingLockId)
	}
	slices.Sort(lockIDs)
	lockIDs = slices.Compact(lockIDs)

	for _, lockID := range lockIDs {
		lock, err := keepers.LockupKeeper.GetLockByID(ctx, lockID)
		if err != nil {
			return 0, fmt.Errorf("lock %d: %w", lockID, err)
		}
		if err := keepers.LockupKeeper.ForceUnlock(ctx, *lock); err != nil {
			return 0, fmt.Errorf("lock %d: %w", lockID, err)
		}
	}

	if remaining := len(keepers.LockupKeeper.GetAllSyntheticLockups(ctx)); remaining != 0 {
		return 0, fmt.Errorf("%d synthetic locks remain after force unlocking", remaining)
	}
	return len(lockIDs), nil
}

// deleteSuperfluidStore deletes every key in the superfluid store except the unpool whitelist and
// returns the number deleted.
func deleteSuperfluidStore(ctx sdk.Context, keepers *keepers.AppKeepers) (int, error) {
	store := ctx.KVStore(keepers.GetKey(superfluidtypes.StoreKey))

	keys := [][]byte{}
	iterator := store.Iterator(nil, nil)
	for ; iterator.Valid(); iterator.Next() {
		if bytes.Equal(iterator.Key(), superfluidtypes.KeyUnpoolAllowedPools) {
			continue
		}
		// The iterator may reuse its key buffer, so each key is copied.
		keys = append(keys, bytes.Clone(iterator.Key()))
	}
	// Closed before deleting, so that the store is not written to while it is being iterated.
	if err := iterator.Close(); err != nil {
		return 0, err
	}

	for _, key := range keys {
		store.Delete(key)
	}
	return len(keys), nil
}
