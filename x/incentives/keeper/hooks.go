package keeper

import (
	"fmt"

	"github.com/osmosis-labs/osmosis/v32/x/incentives/types"
	lockuptypes "github.com/osmosis-labs/osmosis/v32/x/lockup/types"
	epochstypes "github.com/osmosis-labs/osmosis/x/epochs/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// BeforeEpochStart is the epoch start hook.
func (k Keeper) BeforeEpochStart(ctx sdk.Context, epochIdentifier string, epochNumber int64) error {
	return nil
}

// AfterEpochEnd is the epoch end hook.
func (k Keeper) AfterEpochEnd(ctx sdk.Context, epochIdentifier string, epochNumber int64) error {
	params := k.GetParams(ctx)

	if epochIdentifier == params.DistrEpochIdentifier {
		groups, err := k.GetAllGroups(ctx)
		if err != nil {
			return err
		}

		ctx.Logger().Info(fmt.Sprintf("x/incentives AfterEpochEnd, num groups %d, %d", len(groups), ctx.BlockHeight()))
		err = k.AllocateAcrossGauges(ctx, groups)
		if err != nil {
			return err
		}

		// begin distribution for upcoming gauges whose start time <= block time
		gauges := k.getGaugesFromIterator(ctx, k.UpcomingGaugesIteratorBeforeTime(ctx, ctx.BlockTime()))
		ctx.Logger().Info(fmt.Sprintf("x/incentives AfterEpochEnd, num upcoming gauges starting %d, %d", len(gauges), ctx.BlockHeight()))
		for _, gauge := range gauges {
			if !ctx.BlockTime().Before(gauge.StartTime) {
				if err := k.moveUpcomingGaugeToActiveGauge(ctx, gauge); err != nil {
					return err
				}
			}
		}

		// UNFORKINGTODO OQ: do we upstream this method?
		// if len(gauges) > 10 {
		// 	ctx.EventManager().IncreaseCapacity(2e6)
		// }

		// distribute due to epoch event
		gauges = k.GetActiveGauges(ctx)
		// only distribute to active gauges that are for native denoms
		// or non-perpetual and for synthetic denoms.
		// We distribute to perpetual synthetic denoms elsewhere in superfluid.
		// Perpetual gauges with nothing worth distributing are skipped.
		distrGauges := []types.Gauge{}
		for _, gauge := range gauges {
			isSynthetic := lockuptypes.IsSyntheticDenom(gauge.DistributeTo.Denom)
			if !(isSynthetic && gauge.IsPerpetual) && !isIdlePerpetualGauge(gauge) {
				distrGauges = append(distrGauges, gauge)
			}
		}

		ctx.Logger().Info("x/incentives AfterEpochEnd: distributing to gauges", "module", types.ModuleName, "numGauges", len(distrGauges), "height", ctx.BlockHeight())
		_, err = k.Distribute(ctx, distrGauges)
		if err != nil {
			return err
		}
		ctx.Logger().Info("x/incentives AfterEpochEnd finished distribution")
	}
	return nil
}

// ___________________________________________________________________________________________________

// Hooks is the wrapper struct for the incentives keeper.
type Hooks struct {
	k Keeper
}

var _ epochstypes.EpochHooks = Hooks{}

// Hooks returns the hook wrapper struct.
func (k Keeper) Hooks() Hooks {
	return Hooks{k}
}

// GetModuleName implements types.EpochHooks.
func (Hooks) GetModuleName() string {
	return types.ModuleName
}

// BeforeEpochStart is the epoch start hook.
func (h Hooks) BeforeEpochStart(ctx sdk.Context, epochIdentifier string, epochNumber int64) error {
	return h.k.BeforeEpochStart(ctx, epochIdentifier, epochNumber)
}

// AfterEpochEnd is the epoch end hook.
func (h Hooks) AfterEpochEnd(ctx sdk.Context, epochIdentifier string, epochNumber int64) error {
	return h.k.AfterEpochEnd(ctx, epochIdentifier, epochNumber)
}
