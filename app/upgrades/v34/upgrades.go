package v34

import (
	"context"
	"fmt"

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
		// Run migrations before applying any other state changes.
		// NOTE: DO NOT PUT ANY STATE CHANGES BEFORE RunMigrations().
		migrations, err := mm.RunMigrations(ctx, configurator, fromVM)
		if err != nil {
			return nil, err
		}

		sdkCtx := sdk.UnwrapSDKContext(ctx)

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
		sdkCtx.Logger().Info("v34 upgrade: slashing liveness reset",
			"bitmap_keys_deleted", reset.deletedBitmapKeys,
			"legacy_bitmap_keys_deleted", reset.deletedLegacyBitmapKeys,
			"signing_infos_reset", reset.signingInfos)

		return migrations, nil
	}
}
