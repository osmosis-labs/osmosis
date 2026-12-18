package v27_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"cosmossdk.io/core/appmodule"
	"cosmossdk.io/core/header"
	"cosmossdk.io/x/upgrade"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	"github.com/osmosis-labs/osmosis/osmomath"
	"github.com/osmosis-labs/osmosis/v33/app/apptesting"
	v27 "github.com/osmosis-labs/osmosis/v33/app/upgrades/v27"
)

const (
	v27UpgradeHeight = int64(10)
)

type UpgradeTestSuite struct {
	apptesting.KeeperTestHelper
	preModule appmodule.HasPreBlocker
}

func TestUpgradeTestSuite(t *testing.T) {
	suite.Run(t, new(UpgradeTestSuite))
}

func (s *UpgradeTestSuite) TestUpgrade() {
	s.Setup()
	s.preModule = upgrade.NewAppModule(s.App.UpgradeKeeper, addresscodec.NewBech32Codec("osmo"))

	s.PrepareGovModuleConstitutionTest()
	s.PrepareSupplyOffsetTest()

	// Run the upgrade
	dummyUpgrade(s)
	s.Require().NotPanics(func() {
		_, err := s.preModule.PreBlock(s.Ctx)
		s.Require().NoError(err)
	})

	s.ExecuteGovModuleConstitutionTest()
	s.ExecuteSupplyOffsetTest()
}

func dummyUpgrade(s *UpgradeTestSuite) {
	s.Ctx = s.Ctx.WithBlockHeight(v27UpgradeHeight - 1)
	plan := upgradetypes.Plan{Name: v27.Upgrade.UpgradeName, Height: v27UpgradeHeight}
	err := s.App.UpgradeKeeper.ScheduleUpgrade(s.Ctx, plan)
	s.Require().NoError(err)
	_, err = s.App.UpgradeKeeper.GetUpgradePlan(s.Ctx)
	s.Require().NoError(err)

	s.Ctx = s.Ctx.WithHeaderInfo(header.Info{Height: v27UpgradeHeight, Time: s.Ctx.BlockTime().Add(time.Second)}).WithBlockHeight(v27UpgradeHeight)
}

// PrepareGovModuleConstitutionTest prepares the gov module constitution migration test
func (s *UpgradeTestSuite) PrepareGovModuleConstitutionTest() {
	govKeeper := s.App.GovKeeper
	pre, err := govKeeper.Constitution.Get(s.Ctx)
	s.Require().NoError(err)
	s.Require().Equal("", pre)
}

// ExecuteGovModuleConstitutionTest executes the gov module constitution migration test
func (s *UpgradeTestSuite) ExecuteGovModuleConstitutionTest() {
	govKeeper := s.App.GovKeeper
	post, err := govKeeper.Constitution.Get(s.Ctx)
	s.Require().NoError(err)
	s.Require().Equal("This chain has no constitution.", post)
}

func (s *UpgradeTestSuite) PrepareSupplyOffsetTest() {
	// Set some supply offsets, seeding the legacy 0x88 || denom key directly in the bank store.
	s.App.SupplyOffsetKeeper.AddSupplyOffset(s.Ctx, v27.OsmoToken, osmomath.NewInt(1000))
	oldOffset, err := osmomath.NewInt(-500).Marshal()
	s.Require().NoError(err)
	rawBankStore := s.Ctx.KVStore(s.App.AppKeepers.GetKey(banktypes.StoreKey))
	rawBankStore.Set(append([]byte{0x88}, []byte(v27.OsmoToken)...), oldOffset)
}

func (s *UpgradeTestSuite) ExecuteSupplyOffsetTest() {
	coin := s.App.SupplyOffsetKeeper.GetSupplyWithOffset(s.Ctx, v27.OsmoToken)
	offset := s.App.SupplyOffsetKeeper.GetSupplyOffset(s.Ctx, v27.OsmoToken)
	oldOffset := v27.GetSupplyOffsetOld(s.Ctx, &s.App.AppKeepers, v27.OsmoToken)
	rawBankStore := s.Ctx.KVStore(s.App.AppKeepers.GetKey(banktypes.StoreKey))
	s.Require().False(rawBankStore.Has(append([]byte{0x88}, []byte(v27.OsmoToken)...)))

	s.Require().Equal("500uosmo", coin.String())
	s.Require().Equal("500", offset.String())
	s.Require().Equal("0", oldOffset.String())
}
