package v33

import (
	"context"
	"fmt"
	"time"

	upgradetypes "cosmossdk.io/x/upgrade/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"

	"github.com/osmosis-labs/osmosis/osmomath"
	"github.com/osmosis-labs/osmosis/v32/app/keepers"
	appparams "github.com/osmosis-labs/osmosis/v32/app/params"
	"github.com/osmosis-labs/osmosis/v32/app/upgrades"
	incentiveskeeper "github.com/osmosis-labs/osmosis/v32/x/incentives/keeper"
	lockuptypes "github.com/osmosis-labs/osmosis/v32/x/lockup/types"
	mintkeeper "github.com/osmosis-labs/osmosis/v32/x/mint/keeper"
	minttypes "github.com/osmosis-labs/osmosis/v32/x/mint/types"
)

// CreateUpgradeHandler returns the v33 upgrade handler. After the module migrations it:
//   - leaves staking and the community pool as the only mint recipients and clears the deprecated
//     developer rewards receivers (first, before anything else touches the mint parameters; see
//     simplifyMintDistribution),
//   - moves the OSMO balances of OsmoBurnSourceAddresses to the burn address on mainnet,
//   - recovers the HUAHUA held by gauges 1954-1959 (see HuahuaStuckGauges),
//   - finishes the stale gauges on mainnet and sends their undistributed coins to the community pool
//     (see pruneStaleGauges),
//   - raises every validator's commission to MinCommissionRate (see raiseMinCommission),
//   - exits every remaining superfluid position and deletes all superfluid state (see cleanupSuperfluid),
//   - converts clawback vesting accounts with nothing left to vest to base accounts,
//   - migrates native WBTC held by user accounts and IBC transfer escrows to allBTC on mainnet (see
//     MigrateWBTCToAllBTC).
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

		// Must run before any other step that reads or validates the mint parameters: the mint
		// parameters now require zero pool incentives and developer rewards proportions, so validating
		// them before this step fails on chains where either is non-zero (osmo-test-5). It changes the
		// mint schedule, so a failure halts the upgrade.
		if err := simplifyMintDistribution(sdkCtx, keepers.MintKeeper); err != nil {
			return nil, err
		}

		if sdkCtx.ChainID() == MainnetChainID {
			if err := moveOsmoToBurnAddress(sdkCtx, keepers); err != nil {
				return nil, err
			}
		} else {
			sdkCtx.Logger().Info("skipping v33 OSMO burn transfer on non-mainnet chain", "chain_id", sdkCtx.ChainID())
		}

		// The recovery is not critical to the chain, so a failure is logged instead of halting the upgrade.
		// It runs in a cache context so that it is applied either entirely or not at all.
		cacheCtx, write := sdkCtx.CacheContext()
		recovered, err := recoverHuahuaFromStuckGauges(cacheCtx, keepers.IncentivesKeeper)
		if err != nil {
			sdkCtx.Logger().Error("v33 upgrade: HUAHUA recovery skipped", "error", err)
		} else {
			write()
			sdkCtx.Logger().Info("v33 upgrade: HUAHUA recovered", "amount", recovered.String(), "recipient", HuahuaRecoveryAddress)
		}

		pruneStaleGaugesOnMainnet(sdkCtx, keepers.IncentivesKeeper)

		// Like the HUAHUA recovery, a failure is logged and the commission change is applied entirely or not at all.
		cacheCtx, write = sdkCtx.CacheContext()
		raised, err := raiseMinCommission(cacheCtx, keepers.StakingKeeper)
		if err != nil {
			sdkCtx.Logger().Error("v33 upgrade: minimum commission raise skipped", "error", err)
		} else {
			write()
			sdkCtx.Logger().Info("v33 upgrade: minimum commission raised", "min_commission_rate", MinCommissionRate.String(), "validators_modified", raised)
		}

		// A failure is logged and the cleanup is applied entirely or not at all: superfluid state is
		// either fully removed or left as it was, never half cleaned.
		cacheCtx, write = sdkCtx.CacheContext()
		cleaned, err := cleanupSuperfluid(cacheCtx, keepers)
		if err != nil {
			sdkCtx.Logger().Error("v33 upgrade: superfluid cleanup skipped", "error", err)
		} else {
			write()
			sdkCtx.Logger().Info("v33 upgrade: superfluid state removed",
				"intermediary_accounts_undelegated", cleaned.undelegatedAccounts,
				"delegations_skipped_missing_validator", cleaned.missingValidators,
				"burned_uosmo", cleaned.burned.String(),
				"locks_unlocked", cleaned.unlockedLocks,
				"store_keys_deleted", cleaned.deletedKeys)
		}

		// Clawback vesting account creation is disabled from v33. Accounts that have fully vested, that
		// have nothing left to vest, or whose vesting schedule is invalid, are converted to base
		// accounts. A failure is logged and nothing is changed.
		cacheCtx, write = sdkCtx.CacheContext()
		convertedAccounts, err := convertClawbackVestingAccounts(cacheCtx, keepers.AccountKeeper)
		if err != nil {
			sdkCtx.Logger().Error("v33 upgrade: clawback vesting account conversion skipped", "error", err)
		} else {
			write()
			sdkCtx.Logger().Info("v33 upgrade: clawback vesting accounts converted to base accounts", "count", len(convertedAccounts), "addresses", convertedAccounts)
		}

		cacheCtx, write = sdkCtx.CacheContext()
		resetLocks, err := resetBlockedRewardReceivers(cacheCtx, keepers)
		if err != nil {
			sdkCtx.Logger().Error("v33 upgrade: blocked reward receiver reset skipped", "error", err)
		} else {
			write()
			sdkCtx.Logger().Info("v33 upgrade: blocked reward receivers reset to lock owners", "count", len(resetLocks), "lock_ids", fmt.Sprint(resetLocks))
		}

		if sdkCtx.ChainID() == MainnetChainID {
			migrateWBTCAndLog(sdkCtx, keepers)
		} else {
			sdkCtx.Logger().Info("v33 upgrade: skipping WBTC to allBTC migration on non-mainnet chain", "chain_id", sdkCtx.ChainID())
		}

		return migrations, nil
	}
}

// moveOsmoToBurnAddress sends each source account's entire uosmo balance at upgrade
// time. Other denoms remain in the source accounts. Empty balances are skipped.
func moveOsmoToBurnAddress(ctx sdk.Context, keepers *keepers.AppKeepers) error {
	to, err := sdk.AccAddressFromBech32(OsmoBurnAddress)
	if err != nil {
		return fmt.Errorf("v33 OSMO burn recipient: %w", err)
	}
	for _, source := range OsmoBurnSourceAddresses {
		from, err := sdk.AccAddressFromBech32(source)
		if err != nil {
			return fmt.Errorf("v33 OSMO burn source %s: %w", source, err)
		}
		balance := keepers.BankKeeper.GetBalance(ctx, from, appparams.BaseCoinUnit)
		if balance.IsZero() {
			continue
		}
		if err := keepers.BankKeeper.SendCoins(ctx, from, to, sdk.NewCoins(balance)); err != nil {
			return fmt.Errorf("v33 moving OSMO from %s to burn address: %w", source, err)
		}
		ctx.Logger().Info("v33 upgrade: OSMO moved to burn address", "from", source, "to", OsmoBurnAddress, "amount", balance.String())
	}
	return nil
}

// recoverHuahuaFromStuckGauges finishes the stuck HUAHUA gauges and sends their undistributed coins
// to the recovery address. See HuahuaStuckGauges.
//
// All undistributed coins of each gauge are sent, not only HUAHUA. On mainnet these gauges hold only
// HUAHUA, but MsgAddToGauge can add other denoms before the upgrade; once the gauge is finished those
// coins could never be distributed or withdrawn, so they are sent along with the HUAHUA.
func recoverHuahuaFromStuckGauges(ctx sdk.Context, incentivesKeeper *incentiveskeeper.Keeper) (sdk.Coins, error) {
	recipient, err := sdk.AccAddressFromBech32(HuahuaRecoveryAddress)
	if err != nil {
		return nil, err
	}

	recovered := sdk.NewCoins()
	for _, stuck := range HuahuaStuckGauges {
		gauge, err := incentivesKeeper.GetGaugeByID(ctx, stuck.GaugeID)
		if err != nil {
			return nil, err
		}
		// Guard against the IDs pointing to anything other than the expected gauges.
		if gauge.DistributeTo.Denom != stuck.Denom {
			return nil, fmt.Errorf("gauge %d distributes to %q, expected %q", stuck.GaugeID, gauge.DistributeTo.Denom, stuck.Denom)
		}
		if gauge.Coins.AmountOf(HuahuaDenom).IsZero() {
			return nil, fmt.Errorf("gauge %d holds no HUAHUA", stuck.GaugeID)
		}

		coins, err := incentivesKeeper.ForceFinishGaugeAndSendUndistributed(ctx, stuck.GaugeID, recipient)
		if err != nil {
			return nil, err
		}
		recovered = recovered.Add(coins...)
	}
	return recovered, nil
}

// simplifyMintDistribution leaves staking and the community pool as the only mint recipients, since
// minted coins are no longer allocated to pool incentives or developer rewards. It always clears the
// deprecated developer rewards receivers.
//
// Developer rewards used to be paid by over-minting the full epoch provisions, burning the developer
// share and paying the same amount out of the developer vesting module account, so only
// (1 - developer_rewards) of the provisions was new supply. If that share is non-zero (osmo-test-5),
// the epoch provisions are scaled by that factor and the staking proportion is rescaled by its inverse,
// so the amount of newly minted OSMO and the staking amount per epoch are unchanged. Circulating
// supply (supply with offset) grows by the developer share less per epoch, because that share is no
// longer paid out of the offset-excluded developer vesting module account. The community pool takes
// the remainder, which absorbs the pool incentives share, so the proportions sum to exactly one.
//
// On mainnet, where proposal 1053 already set the proportions to 0 / 0 / 0 / 1, only the receivers
// change. The developer vesting module account and its balance are left untouched.
func simplifyMintDistribution(ctx sdk.Context, mintKeeper *mintkeeper.Keeper) error {
	params := mintKeeper.GetParams(ctx)
	old := params.DistributionProportions
	oldReceivers := len(params.WeightedDeveloperRewardsReceivers)

	inflationFactor := osmomath.OneDec().Sub(old.DeveloperRewards)
	if !inflationFactor.IsPositive() {
		return fmt.Errorf("developer rewards proportion %s leaves no inflation to rescale", old.DeveloperRewards)
	}

	staking := old.Staking.Quo(inflationFactor)
	params.DistributionProportions = minttypes.DistributionProportions{
		Staking:          staking,
		PoolIncentives:   osmomath.ZeroDec(),
		DeveloperRewards: osmomath.ZeroDec(),
		CommunityPool:    osmomath.OneDec().Sub(staking),
	}
	params.WeightedDeveloperRewardsReceivers = []minttypes.WeightedAddress{}
	if err := params.Validate(); err != nil {
		return fmt.Errorf("v33 mint params are invalid: %w", err)
	}

	minter := mintKeeper.GetMinter(ctx)
	oldEpochProvisions := minter.EpochProvisions
	if !old.DeveloperRewards.IsZero() {
		minter.EpochProvisions = oldEpochProvisions.Mul(inflationFactor)
		if err := minter.Validate(); err != nil {
			return fmt.Errorf("rescaled minter is invalid: %w", err)
		}
		mintKeeper.SetMinter(ctx, minter)
	}
	mintKeeper.SetParams(ctx, params)

	ctx.Logger().Info("v33 upgrade: simplified mint distribution",
		"old_proportions", old.String(), "new_proportions", params.DistributionProportions.String(),
		"cleared_developer_rewards_receivers", oldReceivers,
		"old_epoch_provisions", oldEpochProvisions.String(), "new_epoch_provisions", minter.EpochProvisions.String())
	return nil
}

// pruneStaleGaugesOnMainnet runs pruneStaleGauges on mainnet only: the stale gauge set, and
// StaleGaugeMaxID in particular, was audited against mainnet state and means nothing on other chains.
//
// Like the HUAHUA recovery, pruning is not critical to the chain, so a failure is logged instead of
// halting the upgrade, and it runs in a cache context so that it is applied entirely or not at all.
// It must run after the recovery, so that the HUAHUA gauges are never pruned, even if the recovery failed.
func pruneStaleGaugesOnMainnet(ctx sdk.Context, incentivesKeeper *incentiveskeeper.Keeper) {
	if ctx.ChainID() != MainnetChainID {
		ctx.Logger().Info("skipping v33 stale gauge pruning on non-mainnet chain", "chain_id", ctx.ChainID())
		return
	}

	cacheCtx, write := ctx.CacheContext()
	pruned, prunedCoins, err := pruneStaleGauges(cacheCtx, incentivesKeeper)
	if err != nil {
		ctx.Logger().Error("v33 upgrade: stale gauge pruning skipped", "error", err)
		return
	}
	write()
	ctx.Logger().Info("v33 upgrade: stale gauges pruned", "count", pruned, "community_pool_amount", prunedCoins.String())
}

// pruneStaleGauges finishes every stale gauge and sends their undistributed coins to the community pool.
// It returns the number of gauges finished and the coins sent.
//
// A gauge is stale if it is an active, non-perpetual lock gauge with an ID of at most StaleGaugeMaxID
// that started before StaleGaugeStartCutoff and never completed a single distribution. Such a gauge only
// progresses when locks qualify for it, so these gauges have been skipped every epoch for years while
// still being loaded and checked each epoch.
// On mainnet this matches 14,539 gauges, almost all created in 2022 and funded with LP shares.
func pruneStaleGauges(ctx sdk.Context, incentivesKeeper *incentiveskeeper.Keeper) (int, sdk.Coins, error) {
	excluded := make(map[uint64]struct{}, len(HuahuaStuckGauges))
	for _, stuck := range HuahuaStuckGauges {
		excluded[stuck.GaugeID] = struct{}{}
	}

	staleGaugeIDs := []uint64{}
	for _, gauge := range incentivesKeeper.GetActiveGauges(ctx) {
		if _, ok := excluded[gauge.Id]; ok {
			continue
		}
		if gauge.Id <= StaleGaugeMaxID &&
			isStaleGauge(gauge.IsPerpetual, gauge.DistributeTo.LockQueryType, gauge.FilledEpochs, gauge.StartTime) {
			staleGaugeIDs = append(staleGaugeIDs, gauge.Id)
		}
	}

	coins, err := incentivesKeeper.ForceFinishGaugesToCommunityPool(ctx, staleGaugeIDs)
	if err != nil {
		return 0, nil, err
	}
	return len(staleGaugeIDs), coins, nil
}

func isStaleGauge(isPerpetual bool, lockQueryType lockuptypes.LockQueryType, filledEpochs uint64, startTime time.Time) bool {
	return !isPerpetual &&
		lockQueryType == lockuptypes.ByDuration &&
		filledEpochs == 0 &&
		startTime.Before(StaleGaugeStartCutoff)
}

// raiseMinCommission sets the staking MinCommissionRate to the v33 minimum and raises every validator
// (of any status) below it, as approved by governance in proposal 1066. It returns the number of
// validators modified.
//
// MinCommissionRate is only enforced when a validator is created or edits its commission, so the
// parameter change alone would leave existing rates unchanged. The rates are therefore rewritten
// directly, skipping Commission.ValidateNewRate: its 24h and max_change_rate limits protect delegators
// from sudden increases by an operator, whereas this increase is mandated by governance.
// A validator's MaxRate below the minimum is raised to it as well. MaxChangeRate needs no change:
// it is at most the old MaxRate, so it stays within the new one.
func raiseMinCommission(ctx sdk.Context, stakingKeeper *stakingkeeper.Keeper) (int, error) {
	params, err := stakingKeeper.GetParams(ctx)
	if err != nil {
		return 0, err
	}
	params.MinCommissionRate = MinCommissionRate
	if err := stakingKeeper.SetParams(ctx, params); err != nil {
		return 0, err
	}

	validators, err := stakingKeeper.GetAllValidators(ctx)
	if err != nil {
		return 0, err
	}
	modified := 0
	for _, validator := range validators {
		oldCommission := validator.Commission
		if oldCommission.Rate.GTE(MinCommissionRate) && oldCommission.MaxRate.GTE(MinCommissionRate) {
			continue
		}

		newCommission := oldCommission
		if newCommission.MaxRate.LT(MinCommissionRate) {
			newCommission.MaxRate = MinCommissionRate
		}
		if newCommission.Rate.LT(MinCommissionRate) {
			newCommission.Rate = MinCommissionRate
			newCommission.UpdateTime = ctx.BlockTime()
		}
		if err := newCommission.Validate(); err != nil {
			return 0, fmt.Errorf("validator %s: %w", validator.OperatorAddress, err)
		}

		valAddr, err := sdk.ValAddressFromBech32(validator.OperatorAddress)
		if err != nil {
			return 0, err
		}
		// Same order as MsgEditValidator: the hook runs before the validator is written.
		if err := stakingKeeper.Hooks().BeforeValidatorModified(ctx, valAddr); err != nil {
			return 0, err
		}
		validator.Commission = newCommission
		if err := stakingKeeper.SetValidator(ctx, validator); err != nil {
			return 0, err
		}

		ctx.EventManager().EmitEvent(sdk.NewEvent(
			EventTypeMinCommissionRaised,
			sdk.NewAttribute(AttributeKeyValidator, validator.OperatorAddress),
			sdk.NewAttribute(AttributeKeyOldRate, oldCommission.Rate.String()),
			sdk.NewAttribute(AttributeKeyNewRate, newCommission.Rate.String()),
			sdk.NewAttribute(AttributeKeyOldMaxRate, oldCommission.MaxRate.String()),
			sdk.NewAttribute(AttributeKeyNewMaxRate, newCommission.MaxRate.String()),
		))
		modified++
	}
	return modified, nil
}
