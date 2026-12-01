package v33

import (
	"cosmossdk.io/store/prefix"
	"github.com/cosmos/gogoproto/proto"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/osmosis-labs/osmosis/v32/app/keepers"
	lockuptypes "github.com/osmosis-labs/osmosis/v32/x/lockup/types"
)

// resetBlockedRewardReceivers resets the reward receiver of every lock whose reward receiver is a blocked
// address (such as a module account) or not a valid address, so that the lock's rewards go to its owner again.
// It returns the IDs of the locks reset.
//
// MsgSetRewardReceiverAddress now rejects blocked addresses, and incentives pays such locks to their owner,
// so this only cleans up receivers set before the upgrade.
//
// Locks are read directly from the lock store rather than through the lock indexes, since every lock has to be
// checked and only the few with a reward receiver set need decoding.
func resetBlockedRewardReceivers(ctx sdk.Context, keepers *keepers.AppKeepers) ([]uint64, error) {
	lockStore := prefix.NewStore(ctx.KVStore(keepers.GetKey(lockuptypes.StoreKey)), lockuptypes.KeyPrefixPeriodLock)

	type lockToReset struct {
		id    uint64
		owner sdk.AccAddress
	}
	toReset := []lockToReset{}

	iterator := lockStore.Iterator(nil, nil)
	for ; iterator.Valid(); iterator.Next() {
		var lock lockuptypes.PeriodLock
		if err := proto.Unmarshal(iterator.Value(), &lock); err != nil {
			iterator.Close()
			return nil, err
		}
		if lock.RewardReceiverAddress == "" || lock.RewardReceiverAddress == lock.Owner {
			continue
		}
		receiver, err := sdk.AccAddressFromBech32(lock.RewardReceiverAddress)
		if err == nil && !keepers.BankKeeper.BlockedAddr(receiver) {
			continue
		}
		owner, err := sdk.AccAddressFromBech32(lock.Owner)
		if err != nil {
			iterator.Close()
			return nil, err
		}
		toReset = append(toReset, lockToReset{id: lock.ID, owner: owner})
	}
	iterator.Close()

	// The locks are written after the iteration, as writing while iterating is not supported.
	resetIDs := make([]uint64, 0, len(toReset))
	for _, lock := range toReset {
		if err := keepers.LockupKeeper.SetLockRewardReceiverAddress(ctx, lock.id, lock.owner, lockuptypes.DefaultOwnerReceiverPlaceholder); err != nil {
			return nil, err
		}
		resetIDs = append(resetIDs, lock.id)
	}
	return resetIDs, nil
}
