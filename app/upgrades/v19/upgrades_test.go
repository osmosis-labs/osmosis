package v19_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"cosmossdk.io/core/appmodule"
	"cosmossdk.io/core/header"
	"cosmossdk.io/x/upgrade"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/osmosis-labs/osmosis/osmomath"
	"github.com/osmosis-labs/osmosis/v33/app/apptesting"
	gammtypes "github.com/osmosis-labs/osmosis/v33/x/gamm/types"

	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"

	lockuptypes "github.com/osmosis-labs/osmosis/v33/x/lockup/types"
)

const (
	v18UpgradeHeight = 5
	v19UpgradeHeight = 10
)

var stakeAmt = osmomath.NewInt(100000000)

type UpgradeTestSuite struct {
	apptesting.KeeperTestHelper
	preModule appmodule.HasPreBlocker
}

func (s *UpgradeTestSuite) SetupTest() {
	s.Setup()
	s.preModule = upgrade.NewAppModule(s.App.UpgradeKeeper, addresscodec.NewBech32Codec("osmo"))
}

func TestUpgradeTestSuite(t *testing.T) {
	suite.Run(t, new(UpgradeTestSuite))
}

// TestUpgrade checks that v18 clears the accumulation store of a superfluid synthetic lock and that
// v19 rebuilds it. x/superfluid was removed in v34, so the synthetic lock that superfluid delegation
// created is created directly in x/lockup.
func (s *UpgradeTestSuite) TestUpgrade() {
	s.SetupTest()

	synthDenom := s.setupSyntheticLock()

	// run an epoch
	s.Ctx = s.Ctx.WithBlockTime(s.Ctx.BlockTime().Add(time.Hour * 24))
	s.Require().NotPanics(func() {
		_, err := s.App.BeginBlocker(s.Ctx)
		s.Require().NoError(err)
	})

	synthLockedPreV18 := s.totalSyntheticAssetsLocked(synthDenom)
	s.Require().True(synthLockedPreV18.Equal(stakeAmt))

	// run v18 upgrade
	// by doing this, we should be having incorrect state of superfluid staking accumulator
	s.runv18Upgrade()
	s.Ctx = s.Ctx.WithBlockTime(s.Ctx.BlockTime().Add(time.Hour * 24 * 7))
	s.Require().NotPanics(func() {
		_, err := s.preModule.PreBlock(s.Ctx)
		s.Require().NoError(err)
		_, err = s.App.BeginBlocker(s.Ctx)
		s.Require().NoError(err)
	})

	// broken states (current status):
	// synth lock accumulator is set to 0
	s.Require().True(s.totalSyntheticAssetsLocked(synthDenom).Equal(osmomath.ZeroInt()))

	// run v19 upgrade
	// this fix should set superfluid accumulators to the correct values
	s.runv19Upgrade()
	s.Ctx = s.Ctx.WithBlockTime(s.Ctx.BlockTime().Add(time.Hour * 24 * 7))
	s.Require().NotPanics(func() {
		_, err := s.preModule.PreBlock(s.Ctx)
		s.Require().NoError(err)
		_, err = s.App.BeginBlocker(s.Ctx)
		s.Require().NoError(err)
	})

	// synth lock accumulator should have been fixed after v19 upgrade,
	// and went back to normal state(pre-v18)
	s.Require().True(s.totalSyntheticAssetsLocked(synthDenom).Equal(synthLockedPreV18))
}

// setupSyntheticLock locks LP shares of a new pool and adds the superfluid staking synthetic lock
// that a superfluid delegation of the lock created. It returns the synthetic denom.
func (s *UpgradeTestSuite) setupSyntheticLock() string {
	val := s.SetupValidator(stakingtypes.Bonded)

	// create single pool with bond denom
	pools := s.SetupGammPoolsWithBondDenomMultiplier([]osmomath.Dec{osmomath.NewDec(20)})
	denom := gammtypes.GetPoolShareDenom(pools[0].GetId())

	unbondingDuration := s.unbondingTime()

	// set lockable duration so that we don't have errors upon creating gauge
	s.App.IncentivesKeeper.SetLockableDurations(s.Ctx, []time.Duration{
		time.Hour * 24 * 14,
		time.Hour,
		time.Hour * 3,
		time.Hour * 7,
		unbondingDuration,
	})

	// lock the tokens
	lockId := s.LockTokens(s.TestAccs[0], sdk.NewCoins(sdk.NewCoin(denom, stakeAmt)), unbondingDuration)

	synthDenom := stakingSyntheticDenom(denom, val.String())
	s.Require().NoError(s.App.LockupKeeper.CreateSyntheticLockup(s.Ctx, lockId, synthDenom, unbondingDuration, false))
	return synthDenom
}

func (s *UpgradeTestSuite) unbondingTime() time.Duration {
	stakingParams, err := s.App.StakingKeeper.GetParams(s.Ctx)
	s.Require().NoError(err)
	return stakingParams.UnbondingTime
}

// totalSyntheticAssetsLocked returns the accumulated amount locked under the synthetic denom for
// the unbonding duration, as superfluid staking read it.
func (s *UpgradeTestSuite) totalSyntheticAssetsLocked(synthDenom string) osmomath.Int {
	return s.App.LockupKeeper.GetPeriodLocksAccumulation(s.Ctx, lockuptypes.QueryCondition{
		LockQueryType: lockuptypes.ByDuration,
		Denom:         synthDenom,
		Duration:      s.unbondingTime(),
	})
}

func (s *UpgradeTestSuite) runv18Upgrade() {
	s.Ctx = s.Ctx.WithBlockHeight(v18UpgradeHeight - 1)
	plan := upgradetypes.Plan{Name: "v18", Height: v18UpgradeHeight}
	err := s.App.UpgradeKeeper.ScheduleUpgrade(s.Ctx, plan)
	s.Require().NoError(err)
	_, err = s.App.UpgradeKeeper.GetUpgradePlan(s.Ctx)
	s.Require().NoError(err)

	s.Ctx = s.Ctx.WithHeaderInfo(header.Info{Height: v18UpgradeHeight, Time: s.Ctx.BlockTime().Add(time.Second)}).WithBlockHeight(v18UpgradeHeight)
}

func (s *UpgradeTestSuite) runv19Upgrade() {
	s.Ctx = s.Ctx.WithBlockHeight(v19UpgradeHeight - 1)
	plan := upgradetypes.Plan{Name: "v19", Height: v19UpgradeHeight}
	err := s.App.UpgradeKeeper.ScheduleUpgrade(s.Ctx, plan)
	s.Require().NoError(err)
	_, err = s.App.UpgradeKeeper.GetUpgradePlan(s.Ctx)
	s.Require().NoError(err)

	s.Ctx = s.Ctx.WithHeaderInfo(header.Info{Height: v19UpgradeHeight, Time: s.Ctx.BlockTime().Add(time.Second)}).WithBlockHeight(v19UpgradeHeight)
}

func stakingSyntheticDenom(denom, valAddr string) string {
	return fmt.Sprintf("%s/superbonding/%s", denom, valAddr)
}
