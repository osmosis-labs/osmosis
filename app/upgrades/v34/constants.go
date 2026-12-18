package v34

import (
	"github.com/osmosis-labs/osmosis/v33/app/upgrades"

	store "cosmossdk.io/store/types"
)

// UpgradeName defines the on-chain upgrade name for the Osmosis v34 upgrade.
const UpgradeName = "v34"

// SuperfluidStoreKey is the store key of the removed x/superfluid module. It is spelled out rather
// than imported so that the upgrade does not depend on the removed module.
const SuperfluidStoreKey = "superfluid"

var Upgrade = upgrades.Upgrade{
	UpgradeName:          UpgradeName,
	CreateUpgradeHandler: CreateUpgradeHandler,
	StoreUpgrades: store.StoreUpgrades{
		Added: []string{},
		// x/superfluid is removed. The v33 upgrade exited every superfluid position and deleted all
		// superfluid state except the unpool whitelist (#9854), which goes with the store.
		Deleted: []string{SuperfluidStoreKey},
	},
}
