package keeper_test

import (
	"bytes"
	"errors"
	"time"

	"cosmossdk.io/core/appmodule"
	"cosmossdk.io/log"
	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/osmosis-labs/osmosis/osmomath"
	appparams "github.com/osmosis-labs/osmosis/v32/app/params"
	cltypes "github.com/osmosis-labs/osmosis/v32/x/concentrated-liquidity/types"
	gammtypes "github.com/osmosis-labs/osmosis/v32/x/gamm/types"
	incentivestypes "github.com/osmosis-labs/osmosis/v32/x/incentives/types"
	lockuptypes "github.com/osmosis-labs/osmosis/v32/x/lockup/types"
	"github.com/osmosis-labs/osmosis/v32/x/superfluid"
	"github.com/osmosis-labs/osmosis/v32/x/superfluid/keeper"
	"github.com/osmosis-labs/osmosis/v32/x/superfluid/types"
	epochtypes "github.com/osmosis-labs/osmosis/x/epochs/types"
)

func (s *KeeperTestSuite) TestUpdateOsmoEquivalentMultipliers() {
	testCases := []struct {
		name                  string
		asset                 types.SuperfluidAsset
		expectedMultiplier    osmomath.Dec
		removeStakingAsset    bool
		poolDoesNotExist      bool
		expectedError         error
		expectedZeroMultipler bool
	}{
		{
			name:               "update LP token Osmo equivalent successfully",
			asset:              types.SuperfluidAsset{Denom: DefaultGammAsset, AssetType: types.SuperfluidAssetTypeLPShare},
			expectedMultiplier: osmomath.MustNewDecFromStr("0.01"),
		},
		{
			name:             "update LP token Osmo equivalent with pool unexpectedly deleted",
			asset:            types.SuperfluidAsset{Denom: DefaultGammAsset, AssetType: types.SuperfluidAssetTypeLPShare},
			poolDoesNotExist: true,
			expectedError:    gammtypes.PoolDoesNotExistError{PoolId: 1},
		},
		{
			name:               "update LP token Osmo equivalent with pool unexpectedly removed Osmo",
			asset:              types.SuperfluidAsset{Denom: DefaultGammAsset, AssetType: types.SuperfluidAssetTypeLPShare},
			removeStakingAsset: true,
			expectedError:      errors.New("pool 1 has zero OSMO amount"),
		},
		{
			name:               "update concentrated share Osmo equivalent successfully",
			asset:              types.SuperfluidAsset{Denom: cltypes.GetConcentratedLockupDenomFromPoolId(1), AssetType: types.SuperfluidAssetTypeConcentratedShare},
			expectedMultiplier: osmomath.MustNewDecFromStr("1"),
		},
		{
			name:             "update concentrated share Osmo equivalent with pool unexpectedly deleted",
			asset:            types.SuperfluidAsset{Denom: cltypes.GetConcentratedLockupDenomFromPoolId(1), AssetType: types.SuperfluidAssetTypeConcentratedShare},
			poolDoesNotExist: true,
			// Note: this does not error since CL errors are surrounded in `ApplyFuncIfNoError`
			expectedZeroMultipler: true,
		},
		{
			name:               "update concentrated share Osmo equivalent with pool unexpectedly removed Osmo",
			asset:              types.SuperfluidAsset{Denom: cltypes.GetConcentratedLockupDenomFromPoolId(1), AssetType: types.SuperfluidAssetTypeConcentratedShare},
			removeStakingAsset: true,
			// Note: this does not error since CL errors are surrounded in `ApplyFuncIfNoError`
			expectedZeroMultipler: true,
		},
	}

	for _, tc := range testCases {
		s.Run(tc.name, func() {
			s.SetupTest()

			ctx := s.Ctx
			superfluidKeeper := s.App.SuperfluidKeeper

			// Switch the default staking denom to something else if the test case requires it
			stakeDenom, err := s.App.StakingKeeper.BondDenom(ctx)
			s.Require().NoError(err)
			if tc.removeStakingAsset {
				stakeDenom = "bar"
			}
			poolCoins := sdk.NewCoins(sdk.NewCoin(stakeDenom, osmomath.NewInt(1000000000000000000)), sdk.NewCoin("foo", osmomath.NewInt(1000000000000000000)))

			// Ensure that the multiplier is zero before the test
			multiplier := superfluidKeeper.GetOsmoEquivalentMultiplier(ctx, tc.asset.Denom)
			s.Require().Equal(multiplier, osmomath.ZeroDec())

			// Create the respective pool if the test case requires it
			if !tc.poolDoesNotExist {
				if tc.asset.AssetType == types.SuperfluidAssetTypeLPShare {
					s.PrepareBalancerPoolWithCoins(poolCoins...)
				} else if tc.asset.AssetType == types.SuperfluidAssetTypeConcentratedShare {
					s.PrepareConcentratedPoolWithCoinsAndLockedFullRangePosition(stakeDenom, "foo")
				}
			}

			// System under test
			err = superfluidKeeper.UpdateOsmoEquivalentMultipliers(ctx, tc.asset, 1)

			if tc.expectedError != nil {
				s.Require().Error(err)
				s.Require().ErrorContains(err, tc.expectedError.Error())

				// Ensure unwind superfluid asset is called
				// Check that multiplier was not set
				multiplier := superfluidKeeper.GetOsmoEquivalentMultiplier(ctx, tc.asset.Denom)
				s.Require().Equal(multiplier, osmomath.ZeroDec())
				// Check that the asset was deleted
				_, err := superfluidKeeper.GetSuperfluidAsset(ctx, tc.asset.Denom)
				s.Require().Error(err)
			} else {
				s.Require().NoError(err)

				// Check that multiplier was set correctly
				multiplier := superfluidKeeper.GetOsmoEquivalentMultiplier(ctx, tc.asset.Denom)

				if !tc.expectedZeroMultipler {
					s.Require().Equal(tc.expectedMultiplier, multiplier)
				} else {
					// Zero on success is expected on CL errors since those are surrounded with `ApplyFuncIfNoError`
					s.Require().Equal(multiplier, osmomath.ZeroDec())
				}
			}
		})
	}
}

type gaugeChecker struct {
	intermediaryAccIndex     uint64
	valIndex                 int64
	lockIndexes              []int64
	lpIndex                  int64
	rewarded                 bool
	expectedDistributedCoins sdk.Coins
}
type distributionTestCase struct {
	name             string
	validatorStats   []stakingtypes.BondStatus
	superDelegations []superfluidDelegation
	rewardedVals     []int64
	gaugeChecks      []gaugeChecker
}

var (
	// distributed coin when there is one account receiving from one gauge
	// since val tokens is 11000000 and reward is 20000, we get 18181stake
	defaultSingleLockDistributedCoins = sdk.NewCoins(sdk.NewInt64Coin(STAKE, 18181))
	// distributed coins when there is two account receiving from one gauge
	// since val tokens is 2100000 and reward is 20000, we get 9523stake
	defaultTwoLockDistributedCoins = sdk.NewCoins(sdk.NewInt64Coin(STAKE, 9523))
	// distributed coins when there is one account receiving from two gauge
	// two lock distribution * 2
	defaultTwoGaugeDistributedCoins = sdk.NewCoins(sdk.NewInt64Coin(STAKE, 19046))
	distributionTestCases           = []distributionTestCase{
		{
			"happy path with single validator and delegator",
			[]stakingtypes.BondStatus{stakingtypes.Bonded},
			[]superfluidDelegation{{0, 0, 0, 1000000}},
			[]int64{0},
			[]gaugeChecker{{0, 0, []int64{0}, 0, true, defaultSingleLockDistributedCoins}},
		},
		{
			"two LP tokens delegation to a single validator",
			[]stakingtypes.BondStatus{stakingtypes.Bonded},
			[]superfluidDelegation{{0, 0, 0, 1000000}, {0, 0, 1, 1000000}},
			[]int64{0},
			[]gaugeChecker{{0, 0, []int64{0}, 0, true, defaultTwoLockDistributedCoins}, {1, 0, []int64{0}, 1, true, defaultTwoLockDistributedCoins}},
		},
		{
			"one LP token with two locks to a single validator",
			[]stakingtypes.BondStatus{stakingtypes.Bonded},
			[]superfluidDelegation{{0, 0, 0, 1000000}, {1, 0, 0, 1000000}},
			[]int64{0},
			[]gaugeChecker{{0, 0, []int64{0, 1}, 0, true, defaultTwoGaugeDistributedCoins}},
		},
		// In this case, allocate reward to validators with different stat.
		// There is no difference between Bonded, Unbonding, Unbonded
		{
			"add unbonded, unbonding validator case",
			[]stakingtypes.BondStatus{stakingtypes.Bonded, stakingtypes.Unbonded, stakingtypes.Unbonding},
			[]superfluidDelegation{{0, 0, 0, 1000000}, {1, 1, 0, 1000000}, {2, 2, 0, 1000000}},
			[]int64{0, 1, 2},
			[]gaugeChecker{
				{0, 0, []int64{0}, 0, true, defaultSingleLockDistributedCoins},
				{1, 1, []int64{1}, 0, true, defaultSingleLockDistributedCoins},
				{2, 2, []int64{2}, 0, true, defaultSingleLockDistributedCoins},
			},
		},
		// Do not allocate rewards to the Unbonded validator. Therefore gauges are not distributed
		{
			"Unallocate to Unbonded validator",
			[]stakingtypes.BondStatus{stakingtypes.Bonded, stakingtypes.Unbonded},
			[]superfluidDelegation{{0, 0, 0, 1000000}, {1, 1, 0, 1000000}},
			[]int64{0},
			[]gaugeChecker{{0, 0, []int64{0}, 0, true, defaultSingleLockDistributedCoins}, {1, 1, []int64{1}, 0, false, defaultSingleLockDistributedCoins}},
		},
	}
)

func (s *KeeperTestSuite) TestMoveSuperfluidDelegationRewardToGauges() {
	for _, tc := range distributionTestCases {
		s.Run(tc.name, func() {
			s.SetupTest()

			// Since this test creates or adds to a gauge, we need to ensure a route exists in protorev hot routes.
			// The pool doesn't need to actually exist for this test, so we can just ensure the denom pair has some entry.
			s.App.ProtoRevKeeper.SetPoolForDenomPair(s.Ctx, appparams.BaseCoinUnit, STAKE, 9999)

			// setup validators
			valAddrs := s.SetupValidators(tc.validatorStats)

			denoms, _ := s.SetupGammPoolsAndSuperfluidAssets([]osmomath.Dec{osmomath.NewDec(20), osmomath.NewDec(20)})

			// setup superfluid delegations
			_, intermediaryAccs, _ := s.setupSuperfluidDelegations(valAddrs, tc.superDelegations, denoms)
			stakingParams, err := s.App.StakingKeeper.GetParams(s.Ctx)
			s.Require().NoError(err)
			unbondingDuration := stakingParams.UnbondingTime

			// allocate rewards to designated validators
			for _, valIndex := range tc.rewardedVals {
				s.AllocateRewardsToValidator(valAddrs[valIndex], osmomath.NewInt(20000))
			}

			// move intermediary account delegation rewards to gauges
			accs := s.App.SuperfluidKeeper.GetAllIntermediaryAccounts(s.Ctx)
			s.App.SuperfluidKeeper.MoveSuperfluidDelegationRewardToGauges(s.Ctx, accs)

			// check invariant is fine
			reason, broken := keeper.AllInvariants(*s.App.SuperfluidKeeper)(s.Ctx)
			s.Require().False(broken, reason)

			// check gauge balance
			for _, gaugeCheck := range tc.gaugeChecks {
				gaugeId := intermediaryAccs[gaugeCheck.intermediaryAccIndex].GaugeId
				gauge, err := s.App.IncentivesKeeper.GetGaugeByID(s.Ctx, gaugeId)
				s.Require().NoError(err)
				s.Require().Equal(gauge.Id, gaugeId)
				s.Require().Equal(gauge.IsPerpetual, true)
				s.Require().Equal(lockuptypes.QueryCondition{
					LockQueryType: lockuptypes.ByDuration,
					Denom:         keeper.StakingSyntheticDenom(denoms[gaugeCheck.lpIndex], valAddrs[gaugeCheck.valIndex].String()),
					Duration:      unbondingDuration,
				}, gauge.DistributeTo)
				if gaugeCheck.rewarded {
					s.Require().True(gauge.Coins.AmountOf(sdk.DefaultBondDenom).IsPositive())
				} else {
					s.Require().True(gauge.Coins.AmountOf(sdk.DefaultBondDenom).IsZero())
				}
				s.Require().Equal(gauge.StartTime, s.Ctx.BlockTime())
				s.Require().Equal(gauge.NumEpochsPaidOver, uint64(1))
				s.Require().Equal(gauge.FilledEpochs, uint64(0))
				s.Require().Equal(gauge.DistributedCoins, sdk.Coins(nil))
			}
		})
	}
}

func (s *KeeperTestSuite) TestDistributeSuperfluidGauges() {
	changeRewardReceiverTestCases := []bool{true, false}
	for _, tc := range distributionTestCases {
		// run distributionTestCases two times.
		// Once with lock reward receiver as owner,
		// Second time with lock reward receiver as a different account.
		for _, changeRewardReceiver := range changeRewardReceiverTestCases {
			tc := tc

			s.Run(tc.name, func() {
				s.SetupTest()

				// Since this test creates or adds to a gauge, we need to ensure a route exists in protorev hot routes.
				// The pool doesn't need to actually exist for this test, so we can just ensure the denom pair has some entry.
				s.App.ProtoRevKeeper.SetPoolForDenomPair(s.Ctx, appparams.BaseCoinUnit, STAKE, 9999)

				// create one more account to set reward receiver as arbitrary account
				thirdTestAcc := CreateRandomAccounts(1)
				s.TestAccs = append(s.TestAccs, thirdTestAcc...)
				// setup validators
				valAddrs := s.SetupValidators(tc.validatorStats)

				denoms, _ := s.SetupGammPoolsAndSuperfluidAssets([]osmomath.Dec{osmomath.NewDec(20), osmomath.NewDec(20)})

				// setup superfluid delegations
				delAddresses, intermediaryAccs, locks := s.setupSuperfluidDelegations(valAddrs, tc.superDelegations, denoms)

				// if test setting is changing reward receiver,
				// we iterate over all locks and change the reward receiver to owner with index of + 1
				if changeRewardReceiver {
					for _, lock := range locks {
						var newRewardReceiver string
						if lock.Owner == s.TestAccs[0].String() || lock.Owner == delAddresses[0].String() {
							newRewardReceiver = s.TestAccs[1].String()
						} else if lock.Owner == s.TestAccs[1].String() || lock.Owner == delAddresses[1].String() {
							newRewardReceiver = s.TestAccs[2].String()
						} else {
							newRewardReceiver = s.TestAccs[3].String()
						}
						err := s.App.LockupKeeper.SetLockRewardReceiverAddress(s.Ctx, lock.ID, lock.OwnerAddress(), newRewardReceiver)
						s.Require().NoError(err)
					}
				}

				// allocate rewards to designated validators
				for _, valIndex := range tc.rewardedVals {
					s.AllocateRewardsToValidator(valAddrs[valIndex], osmomath.NewInt(20000))
				}

				// move intermediary account delegation rewards to gauges
				accs := s.App.SuperfluidKeeper.GetAllIntermediaryAccounts(s.Ctx)
				s.App.SuperfluidKeeper.MoveSuperfluidDelegationRewardToGauges(s.Ctx, accs)

				// move gauges to active gauge by declaring epoch end
				s.Ctx = s.Ctx.WithBlockTime(s.Ctx.BlockTime().Add(time.Minute))
				epochId := s.App.IncentivesKeeper.GetEpochInfo(s.Ctx).Identifier
				err := s.App.IncentivesKeeper.AfterEpochEnd(s.Ctx, epochId, 1)
				s.Require().NoError(err)

				// create a map of delegator index -> number of locks eligible for distribution.
				// This is used to check amount of coins distributed for the delegator in future check.
				lockIndexDistributionNumMap := make(map[int64]int64)
				for _, gaugeCheck := range tc.gaugeChecks {
					for _, lockIndex := range gaugeCheck.lockIndexes {
						lockIndexDistributionNumMap[lockIndex]++
					}
				}

				// system under test
				s.App.SuperfluidKeeper.DistributeSuperfluidGauges(s.Ctx)

				for _, gaugeCheck := range tc.gaugeChecks {
					gaugeId := intermediaryAccs[gaugeCheck.intermediaryAccIndex].GaugeId
					gauge, err := s.App.IncentivesKeeper.GetGaugeByID(s.Ctx, gaugeId)
					s.Require().NoError(err)
					s.Require().Equal(gauge.Id, gaugeId)
					s.Require().Equal(gauge.IsPerpetual, true)
					s.Require().Equal(gauge.NumEpochsPaidOver, uint64(1))

					bondDenom, err := s.App.StakingKeeper.BondDenom(s.Ctx)
					s.Require().NoError(err)

					moduleAddress := s.App.AccountKeeper.GetModuleAddress(incentivestypes.ModuleName)
					moduleBalanceAfter := s.App.BankKeeper.GetBalance(s.Ctx, moduleAddress, bondDenom)

					if gaugeCheck.rewarded {
						s.Require().Equal(gauge.FilledEpochs, uint64(1))
						s.Require().Equal(gaugeCheck.expectedDistributedCoins.String(), gauge.DistributedCoins.String())
						s.Require().Equal(gauge.Coins.Sub(gauge.DistributedCoins...).AmountOf(bondDenom), moduleBalanceAfter.Amount)

						// iterate over delegator index that received incentive from this gauge and check balance
						for _, lockIndex := range gaugeCheck.lockIndexes {
							lock := locks[lockIndex]

							// get updated lock from state
							updatedLock, err := s.App.LockupKeeper.GetLockByID(s.Ctx, lock.ID)
							s.Require().NoError(err)

							// reward receiver is lock owner if lock owner is an empty string literal
							rewardReceiver := updatedLock.RewardReceiverAddress
							if rewardReceiver == "" {
								rewardReceiver = lock.Owner
							}

							// check balance of the reward receiver
							rewardReceiverBalance := s.App.BankKeeper.GetBalance(s.Ctx, sdk.MustAccAddressFromBech32(rewardReceiver), bondDenom)

							// reward receiver balance should be
							// gauge distributed coin / amount of locks for that gauge * num of gauges delegator is getting rewards from
							numOfDistribution := lockIndexDistributionNumMap[lockIndex]
							expectedDelegatorBalance := gauge.DistributedCoins.AmountOf(bondDenom).Int64() / int64(len(gaugeCheck.lockIndexes)) * numOfDistribution
							s.Require().Equal(expectedDelegatorBalance, rewardReceiverBalance.Amount.Int64())
						}
					} else {
						s.Require().Equal(gauge.FilledEpochs, uint64(0))
						s.Require().Equal(sdk.Coins(nil), gauge.DistributedCoins)
						for _, lockIndex := range gaugeCheck.lockIndexes {
							lock := locks[lockIndex]

							// get updated lock from state
							updatedLock, err := s.App.LockupKeeper.GetLockByID(s.Ctx, lock.ID)
							s.Require().NoError(err)

							rewardReceiver := updatedLock.RewardReceiverAddress
							if rewardReceiver == "" {
								rewardReceiver = lock.Owner
							}
							delegatorBalance := s.App.BankKeeper.GetBalance(s.Ctx, sdk.MustAccAddressFromBech32(rewardReceiver), bondDenom)
							s.Require().Equal(osmomath.ZeroInt(), delegatorBalance.Amount)
						}
					}
				}
			})
		}
	}
}

// TestBeginBlockerUnknownEpochIdentifier tests that BeginBlocker logs an error and returns, instead of panicking,
// when the x/incentives distribution epoch identifier does not match an epoch registered in x/epochs.
func (s *KeeperTestSuite) TestBeginBlockerUnknownEpochIdentifier() {
	const unknownEpochIdentifier = "unregistered_epoch"

	s.SetupTest()

	incentivesParams := s.App.IncentivesKeeper.GetParams(s.Ctx)
	incentivesParams.DistrEpochIdentifier = unknownEpochIdentifier
	// The param validation accepts any non empty identifier.
	s.Require().NoError(incentivesParams.Validate())
	s.App.IncentivesKeeper.SetParams(s.Ctx, incentivesParams)
	s.Require().Equal(unknownEpochIdentifier, s.App.SuperfluidKeeper.GetEpochIdentifier(s.Ctx))
	s.Require().Equal(epochtypes.EpochInfo{}, s.App.EpochsKeeper.GetEpochInfo(s.Ctx, unknownEpochIdentifier))

	logs := &bytes.Buffer{}
	ctx := s.Ctx.WithLogger(log.NewLogger(logs, log.OutputJSONOption()))

	s.Require().NotPanics(func() {
		superfluid.BeginBlocker(ctx, *s.App.SuperfluidKeeper, s.App.EpochsKeeper)
	})
	s.Require().Contains(logs.String(), `"level":"error"`)
	s.Require().Contains(logs.String(), `"epoch_identifier":"`+unknownEpochIdentifier+`"`)

	// The module registered in the app goes through the same code.
	beginBlocker, ok := s.App.ModuleManager().Modules[types.ModuleName].(appmodule.HasBeginBlocker)
	s.Require().True(ok)
	s.Require().NotPanics(func() {
		s.Require().NoError(beginBlocker.BeginBlock(ctx))
	})
}

// TestDistributeSuperfluidGauges_SkipsIdlePerpetualGauges verifies that active perpetual
// synthetic gauges with no remaining coins are skipped rather than scanning locks and
// incrementing FilledEpochs every epoch, while funded perpetual synthetic gauges still distribute.
func (s *KeeperTestSuite) TestDistributeSuperfluidGauges_SkipsIdlePerpetualGauges() {
	s.SetupTest()

	s.App.ProtoRevKeeper.SetPoolForDenomPair(s.Ctx, appparams.BaseCoinUnit, STAKE, 9999)

	valAddrs := s.SetupValidators([]stakingtypes.BondStatus{stakingtypes.Bonded, stakingtypes.Bonded})
	denoms, _ := s.SetupGammPoolsAndSuperfluidAssets([]osmomath.Dec{osmomath.NewDec(20), osmomath.NewDec(20)})

	// Two superfluid delegations on two different validators create two perpetual synthetic gauges.
	_, intermediaryAccs, _ := s.setupSuperfluidDelegations(valAddrs, []superfluidDelegation{
		{0, 0, 0, 1000000},
		{1, 1, 0, 1000000},
	}, denoms)
	s.Require().Len(intermediaryAccs, 2)

	// Allocate rewards ONLY to validator 0 so validator 1's perpetual synthetic gauge remains idle (empty).
	s.AllocateRewardsToValidator(valAddrs[0], osmomath.NewInt(20000))
	accs := s.App.SuperfluidKeeper.GetAllIntermediaryAccounts(s.Ctx)
	s.App.SuperfluidKeeper.MoveSuperfluidDelegationRewardToGauges(s.Ctx, accs)

	// Move both synthetic gauges from upcoming to active.
	s.Ctx = s.Ctx.WithBlockTime(s.Ctx.BlockTime().Add(time.Minute))
	epochId := s.App.IncentivesKeeper.GetEpochInfo(s.Ctx).Identifier
	err := s.App.IncentivesKeeper.AfterEpochEnd(s.Ctx, epochId, 1)
	s.Require().NoError(err)

	// First distribution: funded gauge 0 distributes (FilledEpochs = 1), idle gauge 1 is skipped (FilledEpochs = 0).
	s.App.SuperfluidKeeper.DistributeSuperfluidGauges(s.Ctx)

	fundedGauge, err := s.App.IncentivesKeeper.GetGaugeByID(s.Ctx, intermediaryAccs[0].GaugeId)
	s.Require().NoError(err)
	s.Require().Equal(uint64(1), fundedGauge.FilledEpochs)
	s.Require().False(fundedGauge.DistributedCoins.Empty())

	idleGauge, err := s.App.IncentivesKeeper.GetGaugeByID(s.Ctx, intermediaryAccs[1].GaugeId)
	s.Require().NoError(err)
	s.Require().Equal(uint64(0), idleGauge.FilledEpochs)
	s.Require().True(idleGauge.DistributedCoins.Empty())

	// Second distribution with no new rewards added: both gauges are now idle and neither increments FilledEpochs.
	s.App.SuperfluidKeeper.DistributeSuperfluidGauges(s.Ctx)

	fundedGaugeAfter, err := s.App.IncentivesKeeper.GetGaugeByID(s.Ctx, intermediaryAccs[0].GaugeId)
	s.Require().NoError(err)
	s.Require().Equal(uint64(1), fundedGaugeAfter.FilledEpochs)

	idleGaugeAfter, err := s.App.IncentivesKeeper.GetGaugeByID(s.Ctx, intermediaryAccs[1].GaugeId)
	s.Require().NoError(err)
	s.Require().Equal(uint64(0), idleGaugeAfter.FilledEpochs)
}
