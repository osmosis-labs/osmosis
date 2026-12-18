package v33_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"cosmossdk.io/core/appmodule"
	"cosmossdk.io/core/header"
	storetypes "cosmossdk.io/store/types"
	"cosmossdk.io/x/upgrade"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/auth/vesting"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/cosmos/gogoproto/proto"

	"github.com/osmosis-labs/osmosis/osmomath"
	"github.com/osmosis-labs/osmosis/v33/app/apptesting"
	v33 "github.com/osmosis-labs/osmosis/v33/app/upgrades/v33"
	gammtypes "github.com/osmosis-labs/osmosis/v33/x/gamm/types"
	incentivestypes "github.com/osmosis-labs/osmosis/v33/x/incentives/types"
	lockuptypes "github.com/osmosis-labs/osmosis/v33/x/lockup/types"
	minttypes "github.com/osmosis-labs/osmosis/v33/x/mint/types"
	superfluidtypes "github.com/osmosis-labs/osmosis/v33/x/superfluid/types"
)

const v33UpgradeHeight = int64(10)

var (
	// Mainnet state of the stuck gauges, as returned by /osmosis/incentives/v1beta1/gauge_by_id/{id}.
	// Every gauge started on 2022-01-15, is paid over 180 epochs and never distributed anything.
	huahuaGaugeStartTime = time.Date(2022, 1, 15, 0, 0, 0, 0, time.UTC)
	huahuaGaugeAmounts   = map[uint64]int64{
		1954: 353_000_000_000_000,
		1955: 882_500_000_000_000,
		1956: 1_764_500_000_000_000,
		1957: 353_000_000_000_000,
		1958: 882_500_000_000_000,
		1959: 1_764_500_000_000_000,
	}
	huahuaGaugeDurations = map[uint64]time.Duration{
		1954: 24 * time.Hour, 1955: 7 * 24 * time.Hour, 1956: 14 * 24 * time.Hour,
		1957: 24 * time.Hour, 1958: 7 * 24 * time.Hour, 1959: 14 * 24 * time.Hour,
	}
	// 6,000,000,000 HUAHUA (6 decimals).
	expectedRecoveredHuahua = osmomath.NewInt(6_000_000_000_000_000)
	// The incentives module on mainnet holds 14382 uhuahua more than the gauges; it must stay there.
	huahuaModuleDust = osmomath.NewInt(14_382)

	// Upgrade time on a date after the gauges' start time.
	upgradeBlockTime = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
)

type UpgradeTestSuite struct {
	apptesting.KeeperTestHelper
	preModule appmodule.HasPreBlocker
}

// TestUpgradeTestSuite runs the v33 upgrade test suite.
func TestUpgradeTestSuite(t *testing.T) {
	suite.Run(t, new(UpgradeTestSuite))
}

// SetupTest creates a fresh app and sets the block time after the gauges' start time.
func (s *UpgradeTestSuite) SetupTest() {
	s.Setup()
	s.preModule = upgrade.NewAppModule(s.App.UpgradeKeeper, addresscodec.NewBech32Codec("osmo"))
	s.Ctx = s.Ctx.WithBlockTime(upgradeBlockTime)
}

func (s *UpgradeTestSuite) TestOsmoBurnTransfer() {
	// The recipient must be the 20-byte null address, independently of the upgrade constant.
	s.Require().Equal(sdk.AccAddress(make([]byte, 20)).String(), v33.OsmoBurnAddress)

	for _, tc := range []struct {
		name    string
		chainID string
		amounts [2]int64
		move    bool
	}{
		{"mainnet balance", v33.MainnetChainID, [2]int64{123_456_789, 987_654_321}, true},
		{"empty mainnet balance", v33.MainnetChainID, [2]int64{}, true},
		{"empty first source", v33.MainnetChainID, [2]int64{0, 123_456_789}, true},
		{"empty second source", v33.MainnetChainID, [2]int64{123_456_789, 0}, true},
		{"other chain", "osmo-test-a", [2]int64{123_456_789, 987_654_321}, false},
	} {
		s.Run(tc.name, func() {
			s.SetupTest()
			s.Ctx = s.Ctx.WithChainID(tc.chainID)
			to := sdk.MustAccAddressFromBech32(v33.OsmoBurnAddress)
			for i, source := range v33.OsmoBurnSourceAddresses {
				from := sdk.MustAccAddressFromBech32(source)
				s.FundAcc(from, sdk.NewCoins(sdk.NewInt64Coin("uion", 42)))
				if tc.amounts[i] > 0 {
					s.FundAcc(from, sdk.NewCoins(sdk.NewInt64Coin("uosmo", tc.amounts[i])))
				}
			}
			s.FundAcc(to, sdk.NewCoins(sdk.NewInt64Coin("uosmo", 7)))
			supplyBefore := s.App.BankKeeper.GetSupply(s.Ctx, "uosmo")

			s.runUpgrade()

			totalMoved := int64(0)
			for i, source := range v33.OsmoBurnSourceAddresses {
				from := sdk.MustAccAddressFromBech32(source)
				moved := int64(0)
				if tc.move {
					moved = tc.amounts[i]
				}
				totalMoved += moved
				s.Require().Equal(osmomath.NewInt(tc.amounts[i]-moved), s.App.BankKeeper.GetBalance(s.Ctx, from, "uosmo").Amount)
				s.Require().Equal(osmomath.NewInt(42), s.App.BankKeeper.GetBalance(s.Ctx, from, "uion").Amount)
			}
			s.Require().Equal(osmomath.NewInt(7+totalMoved), s.App.BankKeeper.GetBalance(s.Ctx, to, "uosmo").Amount)
			// Sending to the null address preserves bank supply; it is not BurnCoins.
			s.Require().Equal(supplyBefore, s.App.BankKeeper.GetSupply(s.Ctx, "uosmo"))
		})
	}
}

// TestHuahuaRecovery runs the v33 upgrade on the mainnet gauge state and checks the recovered amounts,
// the finished gauges and that unrelated gauges are untouched.
func (s *UpgradeTestSuite) TestHuahuaRecovery() {
	s.prepareMainnetHuahuaGauges()
	controlGaugeID := s.createControlGauge()

	recipient := sdk.MustAccAddressFromBech32(v33.HuahuaRecoveryAddress)
	moduleAddr := s.App.AccountKeeper.GetModuleAddress(incentivestypes.ModuleName)
	recipientBefore := s.App.BankKeeper.GetBalance(s.Ctx, recipient, v33.HuahuaDenom)
	activeBefore := len(s.App.IncentivesKeeper.GetActiveGauges(s.Ctx))
	controlBefore, err := s.App.IncentivesKeeper.GetGaugeByID(s.Ctx, controlGaugeID)
	s.Require().NoError(err)

	s.runUpgrade()

	// 6B HUAHUA moved to the recovery address; the dust and the control gauge's HUAHUA stay in the module.
	s.Require().Equal(recipientBefore.Amount.Add(expectedRecoveredHuahua), s.App.BankKeeper.GetBalance(s.Ctx, recipient, v33.HuahuaDenom).Amount)
	s.Require().Equal(huahuaModuleDust.Add(controlBefore.Coins.AmountOf(v33.HuahuaDenom)), s.App.BankKeeper.GetBalance(s.Ctx, moduleAddr, v33.HuahuaDenom).Amount)

	// All six gauges are finished and fully accounted as distributed.
	finished := gaugeIDSet(s.App.IncentivesKeeper.GetFinishedGauges(s.Ctx))
	active := gaugeIDSet(s.App.IncentivesKeeper.GetActiveGauges(s.Ctx))
	for _, stuck := range v33.HuahuaStuckGauges {
		gauge, err := s.App.IncentivesKeeper.GetGaugeByID(s.Ctx, stuck.GaugeID)
		s.Require().NoError(err)
		s.Require().Equal(gauge.Coins, gauge.DistributedCoins, "gauge %d", stuck.GaugeID)
		s.Require().Equal(uint64(180), gauge.FilledEpochs, "gauge %d", stuck.GaugeID)
		s.Require().True(gauge.IsFinishedGauge(s.Ctx.BlockTime()), "gauge %d", stuck.GaugeID)
		s.Require().Contains(finished, stuck.GaugeID)
		s.Require().NotContains(active, stuck.GaugeID)
	}
	s.Require().Len(active, activeBefore-len(v33.HuahuaStuckGauges))
	s.Require().Empty(s.denomRefs("GAMM605"))
	s.Require().Empty(s.denomRefs("GAMM606"))
	// Only the control gauge's HUAHUA is left to distribute.
	s.Require().Equal(controlBefore.Coins.AmountOf(v33.HuahuaDenom), s.App.IncentivesKeeper.GetModuleToDistributeCoins(s.Ctx).AmountOf(v33.HuahuaDenom))

	// Unrelated gauges are untouched.
	controlAfter, err := s.App.IncentivesKeeper.GetGaugeByID(s.Ctx, controlGaugeID)
	s.Require().NoError(err)
	s.Require().Equal(controlBefore, controlAfter)
	s.Require().Contains(active, controlGaugeID)

	// The next epoch distribution runs fine and doesn't see the recovered gauges.
	s.Require().NotPanics(func() {
		_, err := s.App.IncentivesKeeper.Distribute(s.Ctx, s.App.IncentivesKeeper.GetActiveGauges(s.Ctx))
		s.Require().NoError(err)
	})

	// Nobody can add rewards to the recovered gauges anymore.
	s.App.ProtoRevKeeper.SetPoolForDenomPair(s.Ctx, "uosmo", v33.HuahuaDenom, 605)
	s.FundAcc(s.TestAccs[0], sdk.NewCoins(sdk.NewInt64Coin(v33.HuahuaDenom, 1)))
	err = s.App.IncentivesKeeper.AddToGaugeRewards(s.Ctx, s.TestAccs[0], sdk.NewCoins(sdk.NewInt64Coin(v33.HuahuaDenom, 1)), 1954)
	s.Require().ErrorIs(err, incentivestypes.UnexpectedFinishedGaugeError{GaugeId: 1954})
}

// TestHuahuaRecoveryWithExtraCoinsAdded checks that coins added to a gauge before the upgrade are
// recovered too: anyone can add to an active gauge, and that must not block the recovery.
func (s *UpgradeTestSuite) TestHuahuaRecoveryWithExtraCoinsAdded() {
	s.prepareMainnetHuahuaGauges()

	extra := sdk.NewCoins(sdk.NewInt64Coin(v33.HuahuaDenom, 1_000), sdk.NewInt64Coin("uosmo", 5))
	s.FundModuleAcc(incentivestypes.ModuleName, extra)
	gauge, err := s.App.IncentivesKeeper.GetGaugeByID(s.Ctx, 1957)
	s.Require().NoError(err)
	gauge.Coins = gauge.Coins.Add(extra...)
	s.setGaugeRaw(gauge)

	s.runUpgrade()

	recipient := sdk.MustAccAddressFromBech32(v33.HuahuaRecoveryAddress)
	s.Require().Equal(expectedRecoveredHuahua.AddRaw(1_000), s.App.BankKeeper.GetBalance(s.Ctx, recipient, v33.HuahuaDenom).Amount)
	s.Require().Equal(osmomath.NewInt(5), s.App.BankKeeper.GetBalance(s.Ctx, recipient, "uosmo").Amount)
}

// TestHuahuaRecoverySkippedOnUnexpectedState checks that, when the gauges are not in the expected
// state, the upgrade neither halts the chain nor applies a partial recovery.
func (s *UpgradeTestSuite) TestHuahuaRecoverySkippedOnUnexpectedState() {
	tests := map[string]func(){
		"gauge distributes to an unexpected denom": func() {
			gauge, err := s.App.IncentivesKeeper.GetGaugeByID(s.Ctx, 1959)
			s.Require().NoError(err)
			gauge.DistributeTo.Denom = "gamm/pool/606"
			s.setGaugeRaw(gauge)
		},
		"gauge holds no HUAHUA": func() {
			gauge, err := s.App.IncentivesKeeper.GetGaugeByID(s.Ctx, 1959)
			s.Require().NoError(err)
			gauge.Coins = sdk.NewCoins(sdk.NewInt64Coin("uosmo", 1))
			s.setGaugeRaw(gauge)
		},
		"gauge is already finished": func() {
			gauge, err := s.App.IncentivesKeeper.GetGaugeByID(s.Ctx, 1959)
			s.Require().NoError(err)
			gauge.FilledEpochs = gauge.NumEpochsPaidOver
			s.setGaugeRaw(gauge)
		},
	}

	for name, corrupt := range tests {
		s.Run(name, func() {
			s.SetupTest()
			s.prepareMainnetHuahuaGauges()
			corrupt()

			moduleAddr := s.App.AccountKeeper.GetModuleAddress(incentivestypes.ModuleName)
			moduleBefore := s.App.BankKeeper.GetAllBalances(s.Ctx, moduleAddr)
			gaugesBefore, err := s.App.IncentivesKeeper.GetGaugeFromIDs(s.Ctx, []uint64{1954, 1955, 1956, 1957, 1958})
			s.Require().NoError(err)
			activeBefore := s.App.IncentivesKeeper.GetActiveGauges(s.Ctx)

			s.runUpgrade()

			// Nothing moved, including the gauges processed before the failing one.
			recipient := sdk.MustAccAddressFromBech32(v33.HuahuaRecoveryAddress)
			s.Require().True(s.App.BankKeeper.GetAllBalances(s.Ctx, recipient).IsZero())
			s.Require().Equal(moduleBefore, s.App.BankKeeper.GetAllBalances(s.Ctx, moduleAddr))
			gaugesAfter, err := s.App.IncentivesKeeper.GetGaugeFromIDs(s.Ctx, []uint64{1954, 1955, 1956, 1957, 1958})
			s.Require().NoError(err)
			s.Require().Equal(gaugesBefore, gaugesAfter)
			s.Require().Equal(activeBefore, s.App.IncentivesKeeper.GetActiveGauges(s.Ctx))
		})
	}
}

// TestPruneStaleGauges checks that only the stale gauges are finished, that their undistributed coins
// go to the community pool, and that the HUAHUA gauges are never pruned, even when their recovery fails.
func (s *UpgradeTestSuite) TestPruneStaleGauges() {
	s.Ctx = s.Ctx.WithChainID(v33.MainnetChainID)
	s.prepareMainnetHuahuaGauges()
	// Make the HUAHUA recovery fail, so that its gauges stay active and stale-looking.
	huahuaGauge, err := s.App.IncentivesKeeper.GetGaugeByID(s.Ctx, 1959)
	s.Require().NoError(err)
	huahuaGauge.DistributeTo.Denom = "gamm/pool/606"
	s.setGaugeRaw(huahuaGauge)

	staleCoins := sdk.NewCoins(sdk.NewInt64Coin("uion", 700), sdk.NewInt64Coin("gamm/pool/637", 3))
	staleTime := time.Date(2022, 7, 22, 6, 50, 19, 0, time.UTC)
	stale := []incentivestypes.Gauge{
		s.createGauge(3000, false, 0, staleTime, staleCoins),
		s.createGauge(3001, false, 0, staleTime, sdk.NewCoins()),
		// The zero start time of some mainnet gauges is before the cutoff too.
		s.createGauge(3002, false, 0, time.Unix(0, 0).UTC(), sdk.NewCoins(sdk.NewInt64Coin("uion", 300))),
		// The last audited gauge.
		s.createGauge(v33.StaleGaugeMaxID, false, 0, staleTime, sdk.NewCoins()),
	}
	kept := []incentivestypes.Gauge{
		// Created after the audited gauges with the default, zero start time and not yet distributing,
		// like mainnet gauge 36983.
		s.createGauge(v33.StaleGaugeMaxID+1, false, 0, time.Unix(0, 0).UTC(), sdk.NewCoins(sdk.NewInt64Coin("uion", 1))),
		// Has distributed.
		s.createGauge(3100, false, 1, staleTime, sdk.NewCoins(sdk.NewInt64Coin("uion", 1))),
		// Started after the cutoff.
		s.createGauge(3101, false, 0, v33.StaleGaugeStartCutoff, sdk.NewCoins(sdk.NewInt64Coin("uion", 1))),
		// Perpetual.
		s.createGauge(3102, true, 0, staleTime, sdk.NewCoins(sdk.NewInt64Coin("uion", 1))),
	}

	moduleAddr := s.App.AccountKeeper.GetModuleAddress(incentivestypes.ModuleName)
	moduleBefore := s.App.BankKeeper.GetAllBalances(s.Ctx, moduleAddr)
	communityPoolBefore := s.communityPool()
	activeBefore := len(s.App.IncentivesKeeper.GetActiveGauges(s.Ctx))

	s.runUpgrade()

	expectedSwept := sdk.NewCoins(sdk.NewInt64Coin("uion", 1_000), sdk.NewInt64Coin("gamm/pool/637", 3))
	s.Require().Equal(moduleBefore.Sub(expectedSwept...), s.App.BankKeeper.GetAllBalances(s.Ctx, moduleAddr))
	s.Require().Equal(communityPoolBefore.Add(sdk.NewDecCoinsFromCoins(expectedSwept...)...), s.communityPool())

	active := gaugeIDSet(s.App.IncentivesKeeper.GetActiveGauges(s.Ctx))
	finished := gaugeIDSet(s.App.IncentivesKeeper.GetFinishedGauges(s.Ctx))
	s.Require().Len(active, activeBefore-len(stale))
	for _, gauge := range stale {
		after, err := s.App.IncentivesKeeper.GetGaugeByID(s.Ctx, gauge.Id)
		s.Require().NoError(err)
		s.Require().Equal(after.Coins, after.DistributedCoins, "gauge %d", gauge.Id)
		s.Require().Equal(after.NumEpochsPaidOver, after.FilledEpochs, "gauge %d", gauge.Id)
		s.Require().Contains(finished, gauge.Id)
		s.Require().NotContains(active, gauge.Id)
		s.Require().NotContains(s.denomRefs(gauge.DistributeTo.Denom), gauge.Id)
	}
	for _, gauge := range kept {
		after, err := s.App.IncentivesKeeper.GetGaugeByID(s.Ctx, gauge.Id)
		s.Require().NoError(err)
		s.Require().Equal(gauge, *after)
		s.Require().Contains(active, gauge.Id)
	}
	for _, stuck := range v33.HuahuaStuckGauges {
		s.Require().Contains(active, stuck.GaugeID)
	}
	s.AssertEventEmitted(s.Ctx, incentivestypes.TypeEvtForceFinishGauge, len(stale))
}

// TestPruneStaleGaugesSkipped checks that, when the stale gauges cannot be pruned, the upgrade neither
// halts the chain nor prunes some of them, and still applies its other changes.
func (s *UpgradeTestSuite) TestPruneStaleGaugesSkipped() {
	staleTime := time.Date(2022, 7, 22, 6, 50, 19, 0, time.UTC)
	tests := map[string]struct {
		chainID string
		// corrupt alters the second of the two stale gauges.
		corrupt func(gauge *incentivestypes.Gauge)
	}{
		"not mainnet": {
			chainID: "osmo-test-5",
			corrupt: func(*incentivestypes.Gauge) {},
		},
		"incentives module cannot cover the undistributed coins": {
			chainID: v33.MainnetChainID,
			corrupt: func(gauge *incentivestypes.Gauge) {
				gauge.Coins = sdk.NewCoins(sdk.NewInt64Coin("uion", 1_000_000))
			},
		},
		"gauge distributed more than its coins": {
			chainID: v33.MainnetChainID,
			corrupt: func(gauge *incentivestypes.Gauge) {
				gauge.DistributedCoins = gauge.Coins.Add(sdk.NewInt64Coin("uion", 1))
			},
		},
	}

	for name, tc := range tests {
		s.Run(name, func() {
			s.SetupTest()
			s.Ctx = s.Ctx.WithChainID(tc.chainID)
			s.App.MintKeeper.SetParam(s.Ctx, minttypes.KeyPoolAllocationRatio, minttypes.DistributionProportions{
				Staking:          osmomath.MustNewDecFromStr("0.25"),
				PoolIncentives:   osmomath.MustNewDecFromStr("0.45"),
				DeveloperRewards: osmomath.MustNewDecFromStr("0.25"),
				CommunityPool:    osmomath.MustNewDecFromStr("0.05"),
			})

			// The first gauge is valid, so a partial prune would finish it.
			s.createGauge(3000, false, 0, staleTime, sdk.NewCoins(sdk.NewInt64Coin("uion", 700)))
			second := s.createGauge(3001, false, 0, staleTime.Add(time.Hour), sdk.NewCoins(sdk.NewInt64Coin("uion", 300)))
			tc.corrupt(&second)
			s.setGaugeRaw(&second)

			moduleAddr := s.App.AccountKeeper.GetModuleAddress(incentivestypes.ModuleName)
			moduleBefore := s.App.BankKeeper.GetAllBalances(s.Ctx, moduleAddr)
			communityPoolBefore := s.communityPool()
			activeBefore := s.App.IncentivesKeeper.GetActiveGauges(s.Ctx)
			finishedBefore := s.App.IncentivesKeeper.GetFinishedGauges(s.Ctx)

			s.runUpgrade()

			// Nothing was pruned, including the gauge processed before the failing one.
			s.Require().Equal(moduleBefore, s.App.BankKeeper.GetAllBalances(s.Ctx, moduleAddr))
			s.Require().Equal(communityPoolBefore, s.communityPool())
			s.Require().Equal(activeBefore, s.App.IncentivesKeeper.GetActiveGauges(s.Ctx))
			s.Require().Equal(finishedBefore, s.App.IncentivesKeeper.GetFinishedGauges(s.Ctx))
			s.AssertEventEmitted(s.Ctx, incentivestypes.TypeEvtForceFinishGauge, 0)

			// The rest of the upgrade was applied.
			proportions := s.App.MintKeeper.GetParams(s.Ctx).DistributionProportions
			s.Require().True(proportions.PoolIncentives.IsZero())
			s.Require().True(proportions.DeveloperRewards.IsZero())
			s.Require().Equal(osmomath.MustNewDecFromStr("0.333333333333333333"), proportions.Staking)
			s.Require().Equal(osmomath.MustNewDecFromStr("0.666666666666666667"), proportions.CommunityPool)
		})
	}
}

// TestSimplifyMintDistributionPoolIncentivesOnly checks that a non-zero mint pool incentives proportion
// is added to the community pool proportion when there is no developer rewards share to rescale, so the
// mint parameters stay valid and the epoch provisions are unchanged.
func (s *UpgradeTestSuite) TestSimplifyMintDistributionPoolIncentivesOnly() {
	// Set the proportions without validation, as they were stored before the validation existed.
	s.App.MintKeeper.SetParam(s.Ctx, minttypes.KeyPoolAllocationRatio, minttypes.DistributionProportions{
		Staking:          osmomath.MustNewDecFromStr("0.25"),
		PoolIncentives:   osmomath.MustNewDecFromStr("0.45"),
		DeveloperRewards: osmomath.ZeroDec(),
		CommunityPool:    osmomath.MustNewDecFromStr("0.30"),
	})
	minterBefore := s.App.MintKeeper.GetMinter(s.Ctx)

	s.runUpgrade()

	params := s.App.MintKeeper.GetParams(s.Ctx)
	s.Require().Equal(minttypes.DistributionProportions{
		Staking:          osmomath.MustNewDecFromStr("0.25"),
		PoolIncentives:   osmomath.ZeroDec(),
		DeveloperRewards: osmomath.ZeroDec(),
		CommunityPool:    osmomath.MustNewDecFromStr("0.75"),
	}, params.DistributionProportions)
	s.Require().NoError(params.Validate())
	s.Require().Equal(minterBefore, s.App.MintKeeper.GetMinter(s.Ctx))
}

// createGauge creates an active, non-group lock gauge with the given fields and funds the incentives module with its coins.
func (s *UpgradeTestSuite) createGauge(id uint64, isPerpetual bool, filledEpochs uint64, startTime time.Time, coins sdk.Coins) incentivestypes.Gauge {
	gauge := incentivestypes.Gauge{
		Id:                id,
		IsPerpetual:       isPerpetual,
		DistributeTo:      lockuptypes.QueryCondition{LockQueryType: lockuptypes.ByDuration, Denom: fmt.Sprintf("gamm/pool/%d", id), Duration: 24 * time.Hour, Timestamp: time.Unix(0, 0).UTC()},
		Coins:             coins,
		StartTime:         startTime,
		NumEpochsPaidOver: 2,
		FilledEpochs:      filledEpochs,
		DistributedCoins:  sdk.NewCoins(),
	}
	s.Require().NoError(s.App.IncentivesKeeper.SetGaugeWithRefKey(s.Ctx, &gauge))
	if !coins.IsZero() {
		s.FundModuleAcc(incentivestypes.ModuleName, coins)
	}
	stored, err := s.App.IncentivesKeeper.GetGaugeByID(s.Ctx, id)
	s.Require().NoError(err)
	return *stored
}

// communityPool returns the community pool balance.
func (s *UpgradeTestSuite) communityPool() sdk.DecCoins {
	feePool, err := s.App.DistrKeeper.FeePool.Get(s.Ctx)
	s.Require().NoError(err)
	return feePool.CommunityPool
}

// TestRaiseMinCommission checks that the upgrade sets the 10% minimum and raises every validator
// below it, bypassing the max_change_rate and 24h limits, while leaving the others untouched.
func (s *UpgradeTestSuite) TestRaiseMinCommission() {
	dec := osmomath.MustNewDecFromStr
	lastEdit := upgradeBlockTime.Add(-time.Hour)

	tests := []struct {
		name                         string
		status                       stakingtypes.BondStatus
		rate, maxRate, maxChangeRate string
		wantRate, wantMaxRate        string
		raised                       bool
	}{
		// Most mainnet validators: 5%, and a max_change_rate too small to reach 10% in one edit.
		{"below the floor", stakingtypes.Bonded, "0.05", "0.20", "0.01", "0.10", "0.20", true},
		// Mad Scientists on mainnet: max_rate 0.05, so max_rate must be raised too.
		{"max_rate below the floor", stakingtypes.Bonded, "0.05", "0.05", "0.01", "0.10", "0.10", true},
		{"unbonded below the floor", stakingtypes.Unbonded, "0", "0.01", "0.01", "0.10", "0.10", true},
		{"at the floor", stakingtypes.Bonded, "0.10", "0.20", "0.01", "0.10", "0.20", false},
		{"above the floor", stakingtypes.Unbonding, "0.15", "1", "0.10", "0.15", "1", false},
	}

	s.Ctx = s.Ctx.WithChainID("osmo-test-a")
	valAddrs := make([]sdk.ValAddress, len(tests))
	for i, tc := range tests {
		valAddrs[i] = s.SetupValidator(tc.status)
		val, err := s.App.StakingKeeper.GetValidator(s.Ctx, valAddrs[i])
		s.Require().NoError(err)
		val.Commission = stakingtypes.NewCommissionWithTime(dec(tc.rate), dec(tc.maxRate), dec(tc.maxChangeRate), lastEdit)
		s.Require().NoError(s.App.StakingKeeper.SetValidator(s.Ctx, val))
	}

	s.runUpgrade()

	params, err := s.App.StakingKeeper.GetParams(s.Ctx)
	s.Require().NoError(err)
	s.Require().Equal(v33.MinCommissionRate, params.MinCommissionRate)

	raisedEvents := map[string]bool{}
	for _, ev := range s.Ctx.EventManager().Events() {
		if ev.Type != v33.EventTypeMinCommissionRaised {
			continue
		}
		for _, attr := range ev.Attributes {
			if attr.Key == v33.AttributeKeyValidator {
				raisedEvents[attr.Value] = true
			}
		}
	}

	for i, tc := range tests {
		val, err := s.App.StakingKeeper.GetValidator(s.Ctx, valAddrs[i])
		s.Require().NoError(err, tc.name)
		s.Require().Equal(dec(tc.wantRate), val.Commission.Rate, tc.name)
		s.Require().Equal(dec(tc.wantMaxRate), val.Commission.MaxRate, tc.name)
		s.Require().Equal(dec(tc.maxChangeRate), val.Commission.MaxChangeRate, tc.name)
		s.Require().Equal(tc.status, val.Status, tc.name)
		s.Require().Equal(tc.raised, raisedEvents[val.OperatorAddress], tc.name)
		if tc.raised {
			s.Require().Equal(s.Ctx.BlockTime(), val.Commission.UpdateTime, tc.name)
		} else {
			s.Require().Equal(lastEdit, val.Commission.UpdateTime, tc.name)
		}
	}

	// No validator is left below the floor, including the genesis validator.
	vals, err := s.App.StakingKeeper.GetAllValidators(s.Ctx)
	s.Require().NoError(err)
	for _, val := range vals {
		s.Require().True(val.Commission.Rate.GTE(v33.MinCommissionRate), val.OperatorAddress)
	}
}

// TestSuperfluidCleanup exits a superfluid staked lock and a superfluid unbonding lock, burns the
// intermediary account's OSMO and deletes all superfluid state.
func (s *UpgradeTestSuite) TestSuperfluidCleanup() {
	s.Ctx = s.Ctx.WithChainID("osmo-test-a")
	// Separate owners, since locking the same denom and duration again adds to the existing lock.
	owner, unbondingOwner := s.TestAccs[0], s.TestAccs[1]
	bondDenom, err := s.App.StakingKeeper.BondDenom(s.Ctx)
	s.Require().NoError(err)
	poolID := s.PrepareBalancerPoolWithCoins(sdk.NewInt64Coin(bondDenom, 5_000_000), sdk.NewInt64Coin(apptesting.FOO, 5_000_000))
	shareDenom := gammtypes.GetPoolShareDenom(poolID)
	lockCoins := sdk.NewCoins(sdk.NewCoin(shareDenom, osmomath.NewInt(1_000_000_000_000_000_000)))
	stakingParams, err := s.App.StakingKeeper.GetParams(s.Ctx)
	s.Require().NoError(err)
	// The intermediary account's gauge distributes to locks of the unbonding duration.
	s.App.IncentivesKeeper.SetLockableDurations(s.Ctx, append(s.App.IncentivesKeeper.GetLockableDurations(s.Ctx), stakingParams.UnbondingTime))

	valAddr := s.SetupValidator(stakingtypes.Bonded)
	stakedLock := s.LockTokensNoFund(owner, lockCoins, stakingParams.UnbondingTime)
	s.Require().NoError(s.SuperfluidDelegateToVal(owner, poolID, stakedLock, valAddr.String()))
	// Superfluid undelegation deletes the connection and leaves a superfluid unbonding synthetic lock.
	s.Require().NoError(s.App.BankKeeper.SendCoins(s.Ctx, owner, unbondingOwner, lockCoins))
	unbondingLock := s.LockTokensNoFund(unbondingOwner, lockCoins, stakingParams.UnbondingTime)
	s.Require().NoError(s.App.SuperfluidKeeper.SuperfluidDelegate(s.Ctx, unbondingOwner.String(), unbondingLock, valAddr.String()))
	s.Require().NoError(s.App.SuperfluidKeeper.SuperfluidUndelegate(s.Ctx, unbondingOwner.String(), unbondingLock))
	s.Require().Len(s.App.LockupKeeper.GetAllSyntheticLockups(s.Ctx), 2)

	accs := s.App.SuperfluidKeeper.GetAllIntermediaryAccounts(s.Ctx)
	s.Require().Len(accs, 1)
	delegation, err := s.App.StakingKeeper.GetDelegation(s.Ctx, accs[0].GetAccAddress(), valAddr)
	s.Require().NoError(err)
	validator, err := s.App.StakingKeeper.GetValidator(s.Ctx, valAddr)
	s.Require().NoError(err)
	delegated := validator.TokensFromShares(delegation.Shares).TruncateInt()
	s.Require().True(delegated.IsPositive())

	s.App.SuperfluidKeeper.SetUnpoolAllowedPools(s.Ctx, []uint64{poolID})

	supplyBefore := s.App.BankKeeper.GetSupply(s.Ctx, bondDenom).Amount
	supplyWithOffsetBefore := s.App.SupplyOffsetKeeper.GetSupplyWithOffset(s.Ctx, bondDenom).Amount
	sharesBefore := s.App.BankKeeper.GetBalance(s.Ctx, owner, shareDenom).Amount
	s.Require().True(s.App.BankKeeper.GetBalance(s.Ctx, unbondingOwner, shareDenom).IsZero())

	s.runUpgrade()

	// Both owners have their locked shares back.
	s.Require().Equal(sharesBefore.Add(lockCoins.AmountOf(shareDenom)), s.App.BankKeeper.GetBalance(s.Ctx, owner, shareDenom).Amount)
	s.Require().Equal(lockCoins.AmountOf(shareDenom), s.App.BankKeeper.GetBalance(s.Ctx, unbondingOwner, shareDenom).Amount)
	for _, lockID := range []uint64{stakedLock, unbondingLock} {
		_, err := s.App.LockupKeeper.GetLockByID(s.Ctx, lockID)
		s.Require().Error(err)
	}
	s.Require().Empty(s.App.LockupKeeper.GetAllSyntheticLockups(s.Ctx))

	// The intermediary account's OSMO is burned, with the supply offset restored.
	_, err = s.App.StakingKeeper.GetDelegation(s.Ctx, accs[0].GetAccAddress(), valAddr)
	s.Require().ErrorIs(err, stakingtypes.ErrNoDelegation)
	s.Require().Equal(supplyBefore.Sub(delegated), s.App.BankKeeper.GetSupply(s.Ctx, bondDenom).Amount)
	s.Require().Equal(supplyWithOffsetBefore, s.App.SupplyOffsetKeeper.GetSupplyWithOffset(s.Ctx, bondDenom).Amount)

	// Only the unpool whitelist is left in the superfluid store.
	iterator := s.Ctx.KVStore(s.App.GetKey(superfluidtypes.StoreKey)).Iterator(nil, nil)
	keys := [][]byte{}
	for ; iterator.Valid(); iterator.Next() {
		keys = append(keys, iterator.Key())
	}
	s.Require().NoError(iterator.Close())
	s.Require().Equal([][]byte{superfluidtypes.KeyUnpoolAllowedPools}, keys)
	s.Require().Equal([]uint64{poolID}, s.App.SuperfluidKeeper.GetUnpoolAllowedPools(s.Ctx))

	// A new superfluid epoch starts on the emptied state, which runs the superfluid epoch work, including
	// distributing the intermediary account's perpetual gauge, which now has no locks to pay. The first
	// block starts epoch counting, the second starts epoch 2.
	s.SetEpochStartTime()
	s.Require().NotPanics(func() {
		s.BeginNewBlock(false)
		s.BeginNewBlock(true)
	})
	epochIdentifier := s.App.SuperfluidKeeper.GetEpochIdentifier(s.Ctx)
	s.Require().Equal(int64(2), s.App.EpochsKeeper.GetEpochInfo(s.Ctx, epochIdentifier).CurrentEpoch)
	s.Require().Empty(s.App.SuperfluidKeeper.GetAllIntermediaryAccounts(s.Ctx))
}

// prepareMainnetHuahuaGauges writes gauges 1954-1959 exactly as they are on mainnet, including the
// missing denom index for GAMM606, and funds the incentives module accordingly.
func (s *UpgradeTestSuite) prepareMainnetHuahuaGauges() {
	total := osmomath.ZeroInt()
	for _, stuck := range v33.HuahuaStuckGauges {
		amount := osmomath.NewInt(huahuaGaugeAmounts[stuck.GaugeID])
		gauge := incentivestypes.Gauge{
			Id:          stuck.GaugeID,
			IsPerpetual: false,
			DistributeTo: lockuptypes.QueryCondition{
				LockQueryType: lockuptypes.ByDuration,
				Denom:         stuck.Denom,
				Duration:      huahuaGaugeDurations[stuck.GaugeID],
				Timestamp:     time.Unix(0, 0).UTC(),
			},
			Coins:             sdk.NewCoins(sdk.NewCoin(v33.HuahuaDenom, amount)),
			StartTime:         huahuaGaugeStartTime,
			NumEpochsPaidOver: 180,
			FilledEpochs:      0,
			DistributedCoins:  sdk.NewCoins(),
		}
		s.Require().NoError(s.App.IncentivesKeeper.SetGaugeWithRefKey(s.Ctx, &gauge))
		total = total.Add(amount)
	}
	s.Require().Equal(expectedRecoveredHuahua, total)
	s.App.IncentivesKeeper.SetLastGaugeID(s.Ctx, 1959)

	// On mainnet GAMM605 still indexes 1954-1956, while GAMM606 indexes nothing.
	s.removeDenomRef("GAMM606")
	s.Require().Len(s.denomRefs("GAMM605"), 3)
	s.Require().Empty(s.denomRefs("GAMM606"))

	s.FundModuleAcc(incentivestypes.ModuleName, sdk.NewCoins(sdk.NewCoin(v33.HuahuaDenom, total.Add(huahuaModuleDust))))

	active := gaugeIDSet(s.App.IncentivesKeeper.GetActiveGauges(s.Ctx))
	for _, stuck := range v33.HuahuaStuckGauges {
		s.Require().Contains(active, stuck.GaugeID)
	}
}

// createControlGauge creates a regular active gauge that the upgrade must not touch. It has distributed
// once, so it is not stale.
func (s *UpgradeTestSuite) createControlGauge() uint64 {
	coins := sdk.NewCoins(sdk.NewInt64Coin(v33.HuahuaDenom, 1_000), sdk.NewInt64Coin("uion", 1_000))
	gauge := incentivestypes.Gauge{
		Id:                2000,
		DistributeTo:      lockuptypes.QueryCondition{LockQueryType: lockuptypes.ByDuration, Denom: "gamm/pool/605", Duration: 24 * time.Hour},
		Coins:             coins,
		StartTime:         huahuaGaugeStartTime,
		NumEpochsPaidOver: 10_000,
		FilledEpochs:      1,
		DistributedCoins:  sdk.NewCoins(),
	}
	s.Require().NoError(s.App.IncentivesKeeper.SetGaugeWithRefKey(s.Ctx, &gauge))
	s.FundModuleAcc(incentivestypes.ModuleName, coins)
	return gauge.Id
}

// The helpers below access the incentives store directly, mirroring the unexported keys of x/incentives/keeper.

// incentivesStore returns the incentives module KV store.
func (s *UpgradeTestSuite) incentivesStore() storetypes.KVStore {
	return s.Ctx.KVStore(s.App.GetKey(incentivestypes.StoreKey))
}

// combineKeys joins two keys with the incentives key separator.
func combineKeys(a, b []byte) []byte {
	key := append(append([]byte{}, a...), incentivestypes.KeyIndexSeparator...)
	return append(key, b...)
}

// gaugeStoreKey returns the store key of the gauge with the given ID.
func gaugeStoreKey(id uint64) []byte {
	return combineKeys(incentivestypes.KeyPrefixPeriodGauge, sdk.Uint64ToBigEndian(id))
}

// gaugeDenomStoreKey returns the store key of the gauge index for the given lock denom.
func gaugeDenomStoreKey(denom string) []byte {
	return combineKeys(incentivestypes.KeyPrefixGaugesByDenom, []byte(denom))
}

// setGaugeRaw overwrites a gauge in the store without touching its reference keys.
func (s *UpgradeTestSuite) setGaugeRaw(gauge *incentivestypes.Gauge) {
	bz, err := proto.Marshal(gauge)
	s.Require().NoError(err)
	s.incentivesStore().Set(gaugeStoreKey(gauge.Id), bz)
}

// removeDenomRef deletes the gauge index for the given lock denom.
func (s *UpgradeTestSuite) removeDenomRef(denom string) {
	s.incentivesStore().Delete(gaugeDenomStoreKey(denom))
}

// denomRefs returns the gauge IDs indexed under the given lock denom.
func (s *UpgradeTestSuite) denomRefs(denom string) []uint64 {
	ids := []uint64{}
	if bz := s.incentivesStore().Get(gaugeDenomStoreKey(denom)); bz != nil {
		s.Require().NoError(json.Unmarshal(bz, &ids))
	}
	return ids
}

// runUpgrade schedules the v33 plan and runs it through the upgrade module's PreBlock.
func (s *UpgradeTestSuite) runUpgrade() {
	s.Ctx = s.Ctx.WithBlockHeight(v33UpgradeHeight - 1)
	plan := upgradetypes.Plan{Name: v33.UpgradeName, Height: v33UpgradeHeight}
	s.Require().NoError(s.App.UpgradeKeeper.ScheduleUpgrade(s.Ctx, plan))
	_, err := s.App.UpgradeKeeper.GetUpgradePlan(s.Ctx)
	s.Require().NoError(err)

	s.Ctx = s.Ctx.WithHeaderInfo(header.Info{Height: v33UpgradeHeight, Time: s.Ctx.BlockTime().Add(time.Second)}).WithBlockHeight(v33UpgradeHeight)
	s.Require().NotPanics(func() {
		_, err := s.preModule.PreBlock(s.Ctx)
		s.Require().NoError(err)
	})
}

// gaugeIDSet returns the IDs of the given gauges.
func gaugeIDSet(gauges []incentivestypes.Gauge) []uint64 {
	ids := make([]uint64, len(gauges))
	for i, g := range gauges {
		ids[i] = g.Id
	}
	return ids
}

// TestUpgradeClawbackVestingAccounts checks that the upgrade converts fully vested and clawed-back
// clawback vesting accounts to base accounts, keeping their balances, and leaves accounts still
// vesting unchanged.
func (s *UpgradeTestSuite) TestUpgradeClawbackVestingAccounts() {
	funder := s.TestAccs[0]
	s.FundAcc(funder, sdk.NewCoins(sdk.NewInt64Coin("uosmo", 10_000)))

	// Created with the vesting msg server directly, as the app no longer routes this message.
	msgServer := vesting.NewMsgServerImpl(*s.App.AccountKeeper, s.App.BankKeeper)
	now := s.Ctx.BlockTime().Unix()
	grant := sdk.NewCoins(sdk.NewInt64Coin("uosmo", 1_000))
	schedules := []struct {
		addr          sdk.AccAddress
		start         int64
		periods       []vestingtypes.Period
		clawBack      bool
		wantConverted bool
	}{
		{sdk.AccAddress([]byte("valid_schedule______")), now - 10, []vestingtypes.Period{
			{Length: 1_000_000_000, Amount: grant},
		}, false, false},
		{sdk.AccAddress([]byte("zero_period_________")), now - 10, []vestingtypes.Period{
			{Length: 1, Amount: sdk.Coins{sdk.NewInt64Coin("uosmo", 0)}},
			{Length: 1_000_000_000, Amount: grant},
		}, false, false},
		{sdk.AccAddress([]byte("fully_vested________")), now - 1_000, []vestingtypes.Period{
			{Length: 100, Amount: grant},
		}, false, true},
		// The funder clawed back everything: no periods or original vesting coins are left, but
		// EndTime is still in the future. This is the shape of the clawback accounts on mainnet.
		{sdk.AccAddress([]byte("clawed_back_________")), now - 10, []vestingtypes.Period{
			{Length: 1_000_000_000, Amount: grant},
		}, true, true},
	}
	before := map[string]sdk.AccountI{}
	balances := map[string]sdk.Coins{}
	for _, sc := range schedules {
		_, err := msgServer.CreateClawbackVestingAccount(s.Ctx, &vestingtypes.MsgCreateClawbackVestingAccount{
			FromAddress: funder.String(), ToAddress: sc.addr.String(), StartTime: sc.start, LockupPeriods: sc.periods, VestingPeriods: sc.periods,
		})
		s.Require().NoError(err)
		if sc.clawBack {
			_, err = msgServer.Clawback(s.Ctx, &vestingtypes.MsgClawback{FunderAddress: funder.String(), Address: sc.addr.String()})
			s.Require().NoError(err)
		}
		acc := s.App.AccountKeeper.GetAccount(s.Ctx, sc.addr)
		s.Require().IsType(&vestingtypes.ClawbackVestingAccount{}, acc)
		before[sc.addr.String()] = acc
		balances[sc.addr.String()] = s.App.BankKeeper.GetAllBalances(s.Ctx, sc.addr)
	}

	s.runUpgrade()

	for _, sc := range schedules {
		after := s.App.AccountKeeper.GetAccount(s.Ctx, sc.addr)
		if sc.wantConverted {
			s.Require().Equal(before[sc.addr.String()].(*vestingtypes.ClawbackVestingAccount).BaseAccount, after, sc.addr.String())
			spendable := s.App.BankKeeper.SpendableCoins(s.Ctx, sc.addr)
			s.Require().True(balances[sc.addr.String()].Equal(spendable), "%s: spendable %s", sc.addr, spendable)
		} else {
			s.Require().Equal(before[sc.addr.String()], after, sc.addr.String())
		}
	}
}
