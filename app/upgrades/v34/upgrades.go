package v34

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	upgradetypes "cosmossdk.io/x/upgrade/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"

	"github.com/osmosis-labs/osmosis/v33/app/keepers"
	"github.com/osmosis-labs/osmosis/v33/app/upgrades"
)

// CreateUpgradeHandler returns the v34 upgrade handler, the first to run on upstream cosmos-sdk
// instead of the osmosis-labs fork. After the module migrations it resets the x/slashing liveness
// tracking, whose state layout differs between the fork and upstream (see resetSlashingLiveness).
func CreateUpgradeHandler(
	mm *module.Manager,
	configurator module.Configurator,
	bpm upgrades.BaseAppParamManager,
	keepers *keepers.AppKeepers,
) upgradetypes.UpgradeHandler {
	return func(ctx context.Context, plan upgradetypes.Plan, fromVM module.VersionMap) (module.VersionMap, error) {
		sdkCtx := sdk.UnwrapSDKContext(ctx)
		logger := sdkCtx.Logger().With("upgrade", plan.Name, "height", plan.Height)
		logger.Info("v34 upgrade: starting module migrations")
		toVM := mm.GetVersionMap()
		for _, name := range slices.Sorted(maps.Keys(toVM)) {
			if from, ok := fromVM[name]; !ok || from != toVM[name] {
				logger.Info("v34 upgrade: planned module migration", "module_name", name, "from", from, "to", toVM[name])
			}
		}

		// Run migrations before applying any other state changes.
		// NOTE: DO NOT PUT ANY STATE CHANGES BEFORE RunMigrations().
		start := time.Now()
		migrations, err := mm.RunMigrations(ctx, configurator, fromVM)
		if err != nil {
			logger.Error("v34 upgrade: module migrations failed", "elapsed", time.Since(start).String(), "error", err)
			return nil, err
		}

		logger.Info("v34 upgrade: module migrations complete", "elapsed", time.Since(start).String())

		// Bonded synthetic locks never expire and v34 has no undelegation handler.
		for _, lock := range keepers.LockupKeeper.GetAllSyntheticLockups(sdkCtx) {
			if !lock.IsUnlocking() {
				return nil, fmt.Errorf("v34 upgrade: bonded synthetic lock %d (%s) must be unwound before removing superfluid", lock.UnderlyingLockId, lock.SynthDenom)
			}
		}
		swept, err := keepers.IncentivesKeeper.SweepPerpetualSyntheticGauges(sdkCtx)
		if err != nil {
			return nil, fmt.Errorf("v34 upgrade: sweeping perpetual synthetic gauges: %w", err)
		}
		logger.Info("v34 upgrade: swept perpetual synthetic gauges to community pool", "amount", swept.String())

		// Upstream x/slashing would otherwise run on the fork's counters with an empty bitmap and
		// never decrement them, so downtime would be slashed too early. A failure halts the upgrade.
		storeKey := keepers.GetKey(slashingtypes.StoreKey)
		if storeKey == nil {
			return nil, fmt.Errorf("v34 upgrade: no %s store key", slashingtypes.StoreKey)
		}
		reset, err := resetSlashingLiveness(sdkCtx, storeKey, keepers.SlashingKeeper)
		if err != nil {
			return nil, fmt.Errorf("v34 upgrade: resetting slashing liveness: %w", err)
		}
		logger.Info("v34 upgrade: slashing liveness reset",
			"bitmap_keys_deleted", reset.deletedBitmapKeys,
			"legacy_bitmap_keys_deleted", reset.deletedLegacyBitmapKeys,
			"signing_infos_reset", reset.signingInfos)

		return migrations, nil
	}
}
