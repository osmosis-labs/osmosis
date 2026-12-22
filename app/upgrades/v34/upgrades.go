package v34

import (
	"context"
	"maps"
	"slices"
	"time"

	upgradetypes "cosmossdk.io/x/upgrade/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"

	"github.com/osmosis-labs/osmosis/v33/app/keepers"
	"github.com/osmosis-labs/osmosis/v33/app/upgrades"
)

// CreateUpgradeHandler runs migrations for the remaining modules. The returned
// version map excludes superfluid because it is no longer in the module manager.
func CreateUpgradeHandler(
	mm *module.Manager,
	configurator module.Configurator,
	_ upgrades.BaseAppParamManager,
	_ *keepers.AppKeepers,
) upgradetypes.UpgradeHandler {
	return func(ctx context.Context, plan upgradetypes.Plan, fromVM module.VersionMap) (module.VersionMap, error) {
		logger := sdk.UnwrapSDKContext(ctx).Logger().With("upgrade", plan.Name, "height", plan.Height)
		targetVM := mm.GetVersionMap()
		for _, name := range slices.Sorted(maps.Keys(targetVM)) {
			if from, exists := fromVM[name]; !exists || from != targetVM[name] {
				logger.Info("Pending module migration", "module", name, "from", from, "to", targetVM[name])
			}
		}

		logger.Info("Starting module migrations")
		start := time.Now()
		vm, err := mm.RunMigrations(ctx, configurator, fromVM)
		if err != nil {
			logger.Error("Module migrations failed", "duration", time.Since(start), "error", err)
			return nil, err
		}
		logger.Info("Module migrations completed", "duration", time.Since(start))
		return vm, nil
	}
}
