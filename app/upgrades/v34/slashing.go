package v34

import (
	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	slashingkeeper "github.com/cosmos/cosmos-sdk/x/slashing/keeper"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
)

// slashingReset counts what resetSlashingLiveness changed.
type slashingReset struct {
	deletedBitmapKeys       int
	deletedLegacyBitmapKeys int
	signingInfos            int
}

// resetSlashingLiveness starts every validator's downtime window afresh under upstream x/slashing.
//
// The fork and upstream track missed blocks differently:
//   - the fork stored the bitmaps under LegacyMissedBlockBitmapKeyPrefix (0x10) and indexed them by
//     (height - StartHeight) % SignedBlocksWindow, leaving ValidatorSigningInfo.IndexOffset unused;
//   - upstream stores them under slashingtypes.ValidatorMissedBlockBitmapKeyPrefix (0x02) and indexes
//     them by IndexOffset % SignedBlocksWindow, incrementing IndexOffset every block.
//
// Upstream would therefore read an empty bitmap while MissedBlocksCounter still counts the fork's
// misses: those misses would never be decremented and a validator would be jailed for downtime
// before missing enough blocks in the window. So both bitmap prefixes are deleted (0x02 only holds
// leftovers of the cosmos-sdk v0.47 bit arrays, if anything) and every signing info's
// MissedBlocksCounter and IndexOffset are set to 0, consistent with an empty bitmap. StartHeight,
// JailedUntil and Tombstoned are kept, so jailing, tombstoning and the grace period after bonding
// are unchanged. Misses before the upgrade no longer count towards downtime.
func resetSlashingLiveness(ctx sdk.Context, storeKey storetypes.StoreKey, k *slashingkeeper.Keeper) (slashingReset, error) {
	store := ctx.KVStore(storeKey)
	var reset slashingReset
	var err error
	if reset.deletedBitmapKeys, err = deletePrefix(store, slashingtypes.ValidatorMissedBlockBitmapKeyPrefix); err != nil {
		return slashingReset{}, err
	}
	if reset.deletedLegacyBitmapKeys, err = deletePrefix(store, LegacyMissedBlockBitmapKeyPrefix); err != nil {
		return slashingReset{}, err
	}

	type signingInfo struct {
		address sdk.ConsAddress
		info    slashingtypes.ValidatorSigningInfo
	}
	var infos []signingInfo
	err = k.IterateValidatorSigningInfos(ctx, func(address sdk.ConsAddress, info slashingtypes.ValidatorSigningInfo) bool {
		infos = append(infos, signingInfo{address: address, info: info})
		return false
	})
	if err != nil {
		return slashingReset{}, err
	}
	// Written after the iteration, which must not see its own writes.
	for _, si := range infos {
		si.info.MissedBlocksCounter = 0
		si.info.IndexOffset = 0
		if err := k.SetValidatorSigningInfo(ctx, si.address, si.info); err != nil {
			return slashingReset{}, err
		}
	}
	reset.signingInfos = len(infos)
	return reset, nil
}

// deletePrefix deletes every key under prefix and returns how many it deleted. The keys are
// collected first, as deleting while iterating is not safe on every store.
func deletePrefix(store storetypes.KVStore, prefix []byte) (int, error) {
	iter := storetypes.KVStorePrefixIterator(store, prefix)
	var keys [][]byte
	for ; iter.Valid(); iter.Next() {
		keys = append(keys, append([]byte(nil), iter.Key()...))
	}
	if err := iter.Close(); err != nil {
		return 0, err
	}
	for _, key := range keys {
		store.Delete(key)
	}
	return len(keys), nil
}
