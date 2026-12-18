package v33_test

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	distributiontypes "github.com/cosmos/cosmos-sdk/x/distribution/types"

	"github.com/osmosis-labs/osmosis/osmomath"
	minttypes "github.com/osmosis-labs/osmosis/v33/x/mint/types"
)

var (
	// Mainnet mint state before proposal 1053, which set the proportions to 0 / 0 / 0 / 1. Mainnet no
	// longer has a developer rewards share; this fixture covers the rescale path that v33 takes on chains
	// that still do, such as osmo-test-5.
	devRewardsEpochProvisions         = osmomath.MustNewDecFromStr("121765601217.656011811263318112")
	devRewardsDistributionProportions = minttypes.DistributionProportions{
		Staking:          osmomath.MustNewDecFromStr("0.08"),
		PoolIncentives:   osmomath.ZeroDec(),
		DeveloperRewards: osmomath.MustNewDecFromStr("0.25"),
		CommunityPool:    osmomath.MustNewDecFromStr("0.67"),
	}

	// Mainnet mint state after proposal 1053, at the v33 upgrade.
	mainnetDistributionProportions = minttypes.DistributionProportions{
		Staking:          osmomath.ZeroDec(),
		PoolIncentives:   osmomath.ZeroDec(),
		DeveloperRewards: osmomath.ZeroDec(),
		CommunityPool:    osmomath.OneDec(),
	}
	mainnetDistributionStartEpoch = int64(100_000_000)

	devRewardsReceiver = sdk.AccAddress([]byte("dev_rewards_receiver"))
)

// TestSimplifyMintDistributionRescale runs the v33 upgrade on mint state with a developer rewards share
// and checks that the share is removed without changing what each recipient receives per epoch.
func (s *UpgradeTestSuite) TestSimplifyMintDistributionRescale() {
	s.setMintState(devRewardsDistributionProportions, devRewardsEpochProvisions)
	mintDenom := s.App.MintKeeper.GetParams(s.Ctx).MintDenom

	// Per-epoch amounts under the old flow: the full provisions are minted, the developer share is
	// burned and paid out of the developer vesting module account instead.
	oldMinted := devRewardsEpochProvisions.TruncateInt()
	oldStaking := oldMinted.ToLegacyDec().Mul(devRewardsDistributionProportions.Staking).TruncateInt()
	oldDevRewards := oldMinted.ToLegacyDec().Mul(devRewardsDistributionProportions.DeveloperRewards).TruncateInt()
	oldCommunityPool := oldMinted.Sub(oldStaking).Sub(oldDevRewards)
	oldNewSupply := oldMinted.Sub(oldDevRewards)

	s.runUpgrade()

	params := s.App.MintKeeper.GetParams(s.Ctx)
	proportions := params.DistributionProportions
	s.Require().True(proportions.DeveloperRewards.IsZero())
	s.Require().Empty(params.WeightedDeveloperRewardsReceivers)
	s.Require().Equal(osmomath.MustNewDecFromStr("0.106666666666666667"), proportions.Staking)
	s.Require().True(proportions.PoolIncentives.IsZero())
	s.Require().Equal(osmomath.MustNewDecFromStr("0.893333333333333333"), proportions.CommunityPool)
	s.Require().Equal(osmomath.OneDec(), proportions.Staking.Add(proportions.CommunityPool))
	s.Require().NoError(params.Validate())

	s.Require().Equal(devRewardsEpochProvisions.Mul(osmomath.MustNewDecFromStr("0.75")), s.App.MintKeeper.GetMinter(s.Ctx).EpochProvisions)

	// Run one mint epoch on the new state.
	feeCollector := s.App.AccountKeeper.GetModuleAddress(authtypes.FeeCollectorName)
	communityPool := s.App.AccountKeeper.GetModuleAddress(distributiontypes.ModuleName)
	devVesting := s.App.AccountKeeper.GetModuleAddress(minttypes.DeveloperVestingModuleAcctName)

	stakingBefore := s.App.BankKeeper.GetBalance(s.Ctx, feeCollector, mintDenom).Amount
	communityPoolBefore := s.App.BankKeeper.GetBalance(s.Ctx, communityPool, mintDenom).Amount
	devVestingBefore := s.App.BankKeeper.GetBalance(s.Ctx, devVesting, mintDenom)
	supplyBefore := s.App.SupplyOffsetKeeper.GetSupplyWithOffset(s.Ctx, mintDenom).Amount
	supplyOffsetBefore := s.App.SupplyOffsetKeeper.GetSupplyOffset(s.Ctx, mintDenom)

	s.runMintEpoch()

	staking := s.App.BankKeeper.GetBalance(s.Ctx, feeCollector, mintDenom).Amount.Sub(stakingBefore)
	community := s.App.BankKeeper.GetBalance(s.Ctx, communityPool, mintDenom).Amount.Sub(communityPoolBefore)
	newSupply := s.App.SupplyOffsetKeeper.GetSupplyWithOffset(s.Ctx, mintDenom).Amount.Sub(supplyBefore)

	// Rescaling the proportions rounds at 18 decimals, so allow a 1 uosmo difference per recipient.
	oneUnit := osmomath.OneInt()
	s.Require().True(staking.Sub(oldStaking).Abs().LTE(oneUnit), "staking: old %s, new %s", oldStaking, staking)
	s.Require().True(community.Sub(oldCommunityPool).Abs().LTE(oneUnit), "community pool: old %s, new %s", oldCommunityPool, community)
	s.Require().True(newSupply.Sub(oldNewSupply).Abs().LTE(oneUnit), "new supply: old %s, new %s", oldNewSupply, newSupply)

	// The developer vesting module account, the supply offset and the old receivers are untouched.
	s.Require().Equal(devVestingBefore, s.App.BankKeeper.GetBalance(s.Ctx, devVesting, mintDenom))
	s.Require().Equal(supplyOffsetBefore, s.App.SupplyOffsetKeeper.GetSupplyOffset(s.Ctx, mintDenom))
	s.Require().True(s.App.BankKeeper.GetBalance(s.Ctx, devRewardsReceiver, mintDenom).IsZero())
}

// TestSimplifyMintDistributionTestnet runs the v33 upgrade on osmo-test-5 shaped mint state, which has
// both a pool incentives and a developer rewards share.
func (s *UpgradeTestSuite) TestSimplifyMintDistributionTestnet() {
	epochProvisions := osmomath.MustNewDecFromStr("1000000000")
	s.setMintState(minttypes.DistributionProportions{
		Staking:          osmomath.MustNewDecFromStr("0.65"),
		PoolIncentives:   osmomath.MustNewDecFromStr("0.15"),
		DeveloperRewards: osmomath.MustNewDecFromStr("0.2"),
		CommunityPool:    osmomath.ZeroDec(),
	}, epochProvisions)

	s.runUpgrade()

	params := s.App.MintKeeper.GetParams(s.Ctx)
	s.Require().Equal(minttypes.DistributionProportions{
		Staking:          osmomath.MustNewDecFromStr("0.8125"),
		PoolIncentives:   osmomath.ZeroDec(),
		DeveloperRewards: osmomath.ZeroDec(),
		CommunityPool:    osmomath.MustNewDecFromStr("0.1875"),
	}, params.DistributionProportions)
	s.Require().Empty(params.WeightedDeveloperRewardsReceivers)
	s.Require().Equal(osmomath.MustNewDecFromStr("800000000"), s.App.MintKeeper.GetMinter(s.Ctx).EpochProvisions)
}

// TestSimplifyMintDistributionMainnet checks that on current mainnet mint state, where the developer
// rewards share is already zero, the upgrade only clears the deprecated developer rewards receivers.
func (s *UpgradeTestSuite) TestSimplifyMintDistributionMainnet() {
	s.setMintState(mainnetDistributionProportions, devRewardsEpochProvisions)
	s.App.MintKeeper.SetParam(s.Ctx, minttypes.KeyMintingRewardsDistributionStartEpoch, mainnetDistributionStartEpoch)
	paramsBefore := s.App.MintKeeper.GetParams(s.Ctx)
	s.Require().Len(paramsBefore.WeightedDeveloperRewardsReceivers, 1)
	minterBefore := s.App.MintKeeper.GetMinter(s.Ctx)

	s.runUpgrade()

	params := s.App.MintKeeper.GetParams(s.Ctx)
	s.Require().Empty(params.WeightedDeveloperRewardsReceivers)
	s.Require().NoError(params.Validate())

	// Everything else, including the proportions and the provisions, is untouched.
	paramsBefore.WeightedDeveloperRewardsReceivers = nil
	s.Require().Equal(paramsBefore, params)
	s.Require().Equal(mainnetDistributionStartEpoch, params.MintingRewardsDistributionStartEpoch)
	s.Require().Equal(minterBefore, s.App.MintKeeper.GetMinter(s.Ctx))
}

// setMintState writes the given proportions, a single developer rewards receiver and the minter. The
// params are written key by key because non-zero developer rewards or pool incentives proportions no
// longer pass params validation.
func (s *UpgradeTestSuite) setMintState(proportions minttypes.DistributionProportions, epochProvisions osmomath.Dec) {
	s.App.MintKeeper.SetParam(s.Ctx, minttypes.KeyPoolAllocationRatio, proportions)
	s.App.MintKeeper.SetParam(s.Ctx, minttypes.KeyDeveloperRewardsReceiver, []minttypes.WeightedAddress{
		{Address: devRewardsReceiver.String(), Weight: osmomath.OneDec()},
	})
	s.App.MintKeeper.SetMinter(s.Ctx, minttypes.NewMinter(epochProvisions))
}

// runMintEpoch ends the distribution start epoch. The start epoch resets the last reduction epoch,
// so no reduction is triggered.
func (s *UpgradeTestSuite) runMintEpoch() {
	params := s.App.MintKeeper.GetParams(s.Ctx)
	s.Require().Positive(params.ReductionPeriodInEpochs)
	s.Require().NoError(s.App.MintKeeper.AfterEpochEnd(s.Ctx, params.EpochIdentifier, params.MintingRewardsDistributionStartEpoch))
}
