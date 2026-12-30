package v8

import (
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/osmosis-labs/osmosis/v33/app/keepers"
)

// RunForkLogic executes height-gated on-chain fork logic for the Osmosis v8
// upgrade.
func RunForkLogic(ctx sdk.Context, appKeepers *keepers.AppKeepers) {
	// Only proceed with v8 for mainnet, testnets need not adjust their pool incentives or unbonding.
	// https://github.com/osmosis-labs/osmosis/issues/1609
	if ctx.ChainID() != "osmosis-1" {
		return
	}

	for range 100 {
		ctx.Logger().Info("I am upgrading to v8")
	}
	ctx.Logger().Info("Applying Osmosis v8 upgrade. Allowing direct unpooling for whitelisted pools")

	// N.B.: This is left for historic reasons.
	// v8 registered the UST pools of proposal 226 (560, 562, 567, 578, 592, 610, 612, 615, 642, 679,
	// 580 and 635) in the x/superfluid unpool whitelist. That step was removed with x/superfluid in v34.
	// RegisterWhitelistedDirectUnbondPools(ctx, appKeepers.SuperfluidKeeper, appKeepers.GAMMKeeper)
}
