package v34

import (
	store "cosmossdk.io/store/types"

	"github.com/osmosis-labs/osmosis/v33/app/upgrades"
)

// UpgradeName defines the on-chain upgrade name for the Osmosis v34 upgrade.
const UpgradeName = "v34"

// LegacyMissedBlockBitmapKeyPrefix is the x/slashing key prefix of the missed block bitmaps written by
// the osmosis-labs cosmos-sdk fork. Upstream cosmos-sdk stores them under
// slashingtypes.ValidatorMissedBlockBitmapKeyPrefix (0x02), which the fork reserved for the bit
// arrays of cosmos-sdk v0.47 and earlier.
var LegacyMissedBlockBitmapKeyPrefix = []byte{0x10}

// SuperfluidStoreKey is the store key of the removed x/superfluid module. It is spelled out rather
// than imported so that the upgrade does not depend on the removed module.
const SuperfluidStoreKey = "superfluid"

var Upgrade = upgrades.Upgrade{
	UpgradeName:          UpgradeName,
	CreateUpgradeHandler: CreateUpgradeHandler,
	StoreUpgrades: store.StoreUpgrades{
		Added: []string{},
		// v34 no longer mounts this store. Marking it deleted does not erase
		// the remaining unpool whitelist from disk.
		Deleted: []string{SuperfluidStoreKey},
	},
}
