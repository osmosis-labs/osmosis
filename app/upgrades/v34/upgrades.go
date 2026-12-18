package v34

import (
	"context"

	upgradetypes "cosmossdk.io/x/upgrade/types"
	"github.com/cosmos/cosmos-sdk/types/module"

	"github.com/osmosis-labs/osmosis/v33/app/keepers"
	"github.com/osmosis-labs/osmosis/v33/app/upgrades"
)

// CreateUpgradeHandler returns the v34 upgrade handler. It only runs the module migrations:
// x/superfluid is no longer in the module manager, so it drops out of the version map, and its store
// is deleted by the store loader (see Upgrade.StoreUpgrades).
func CreateUpgradeHandler(
	mm *module.Manager,
	configurator module.Configurator,
	_ upgrades.BaseAppParamManager,
	_ *keepers.AppKeepers,
) upgradetypes.UpgradeHandler {
	return func(ctx context.Context, plan upgradetypes.Plan, fromVM module.VersionMap) (module.VersionMap, error) {
		return mm.RunMigrations(ctx, configurator, fromVM)
	}
}
