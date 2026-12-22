package v34_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"cosmossdk.io/core/appmodule"
	"cosmossdk.io/core/header"
	"cosmossdk.io/log"
	"cosmossdk.io/x/upgrade"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	"github.com/cosmos/cosmos-sdk/types/module"

	"github.com/osmosis-labs/osmosis/v33/app/apptesting"
	"github.com/osmosis-labs/osmosis/v33/app/keepers"
	v34 "github.com/osmosis-labs/osmosis/v33/app/upgrades/v34"
)

const v34UpgradeHeight = int64(10)

type UpgradeTestSuite struct {
	apptesting.KeeperTestHelper
	preModule appmodule.HasPreBlocker
}

func TestUpgradeTestSuite(t *testing.T) {
	suite.Run(t, new(UpgradeTestSuite))
}

func (s *UpgradeTestSuite) SetupTest() {
	s.Setup()
	s.preModule = upgrade.NewAppModule(s.App.UpgradeKeeper, addresscodec.NewBech32Codec("osmo"))
}

// TestStoreUpgrades checks that v34 marks the superfluid store for deletion and that the app no longer mounts it.
func (s *UpgradeTestSuite) TestStoreUpgrades() {
	s.Require().Equal("superfluid", v34.SuperfluidStoreKey)
	s.Require().Empty(v34.Upgrade.StoreUpgrades.Added)
	s.Require().Empty(v34.Upgrade.StoreUpgrades.Renamed)
	s.Require().Equal([]string{v34.SuperfluidStoreKey}, v34.Upgrade.StoreUpgrades.Deleted)

	s.Require().NotContains(keepers.KVStoreKeys(), v34.SuperfluidStoreKey)
	s.Require().Nil(s.App.GetKey(v34.SuperfluidStoreKey))
}

// TestUpgrade runs the v34 upgrade through the upgrade module's PreBlock, on a version map that still
// holds superfluid, as mainnet's does.
func (s *UpgradeTestSuite) TestUpgrade() {
	s.SetupTest()
	s.storeSuperfluidVersion()

	s.runUpgrade()

	doneHeight, err := s.App.UpgradeKeeper.GetDoneHeight(s.Ctx, v34.UpgradeName)
	s.Require().NoError(err)
	s.Require().Equal(v34UpgradeHeight, doneHeight)

	mm := s.App.ModuleManager()
	vm, err := s.App.UpgradeKeeper.GetModuleVersionMap(s.Ctx)
	s.Require().NoError(err)
	for name, version := range mm.GetVersionMap() {
		s.Require().Equal(version, vm[name], name)
	}
}

// TestRunMigrations calls the v34 handler directly and checks that RunMigrations succeeds and that
// superfluid, which is no longer in the module manager, drops out of the returned version map.
func (s *UpgradeTestSuite) TestRunMigrations() {
	s.SetupTest()
	fromVM := s.storeSuperfluidVersion()

	mm := s.App.ModuleManager()
	configurator := module.NewConfigurator(s.App.AppCodec(), s.App.MsgServiceRouter(), s.App.GRPCQueryRouter())
	handler := v34.CreateUpgradeHandler(&mm, configurator, nil, &s.App.AppKeepers)

	var logs bytes.Buffer
	ctx := s.Ctx.WithLogger(log.NewLogger(&logs))
	migrations, err := handler(ctx, upgradetypes.Plan{Name: v34.UpgradeName, Height: v34UpgradeHeight}, fromVM)
	s.Require().NoError(err)
	s.Require().Contains(logs.String(), "Starting module migrations")
	s.Require().Contains(logs.String(), "Module migrations completed")
	s.Require().Contains(logs.String(), "duration")
	s.Require().NotContains(migrations, v34.SuperfluidStoreKey)
	s.Require().Equal(mm.GetVersionMap(), migrations)
}

// storeSuperfluidVersion adds superfluid to the stored module version map and returns the map.
func (s *UpgradeTestSuite) storeSuperfluidVersion() module.VersionMap {
	vm, err := s.App.UpgradeKeeper.GetModuleVersionMap(s.Ctx)
	s.Require().NoError(err)
	s.Require().NotContains(vm, v34.SuperfluidStoreKey)
	vm[v34.SuperfluidStoreKey] = 1
	s.Require().NoError(s.App.UpgradeKeeper.SetModuleVersionMap(s.Ctx, vm))
	return vm
}

// runUpgrade schedules the v34 plan and runs it through the upgrade module's PreBlock.
func (s *UpgradeTestSuite) runUpgrade() {
	s.Ctx = s.Ctx.WithBlockHeight(v34UpgradeHeight - 1)
	plan := upgradetypes.Plan{Name: v34.UpgradeName, Height: v34UpgradeHeight}
	s.Require().NoError(s.App.UpgradeKeeper.ScheduleUpgrade(s.Ctx, plan))
	_, err := s.App.UpgradeKeeper.GetUpgradePlan(s.Ctx)
	s.Require().NoError(err)

	s.Ctx = s.Ctx.WithHeaderInfo(header.Info{Height: v34UpgradeHeight, Time: s.Ctx.BlockTime().Add(time.Second)}).WithBlockHeight(v34UpgradeHeight)
	s.Require().NotPanics(func() {
		_, err := s.preModule.PreBlock(s.Ctx)
		s.Require().NoError(err)
	})
}
