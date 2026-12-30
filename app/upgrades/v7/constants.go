package v7

import (
	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"

	"github.com/osmosis-labs/osmosis/v33/app/upgrades"

	store "cosmossdk.io/store/types"
)

// UpgradeName defines the on-chain upgrade name for the Osmosis v7 upgrade.
const UpgradeName = "v7"

// SuperfluidStoreKey is the store key of x/superfluid, which v7 added and v34 removed. It is
// spelled out so that this upgrade does not depend on the removed module.
const SuperfluidStoreKey = "superfluid"

var Upgrade = upgrades.Upgrade{
	UpgradeName:          UpgradeName,
	CreateUpgradeHandler: CreateUpgradeHandler,
	StoreUpgrades: store.StoreUpgrades{
		Added: []string{wasmtypes.ModuleName, SuperfluidStoreKey},
	},
}
