package keeper_test

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/osmosis-labs/osmosis/osmomath"
)

// TestGovTallyCountsSuperfluidDelegations runs proposals through the app's real gov keeper. Gov is
// wired with the superfluid keeper as its staking keeper, and only superfluid's IterateDelegations
// reports superfluid stake as a delegation. A voter's superfluid stake must therefore count for the
// voter's own vote and be deducted from the validator's inherited vote. If gov is ever wired to the
// plain staking keeper (for example while unforking cosmos-sdk), superfluid voters lose their voting
// power and this test fails.
func (s *KeeperTestSuite) TestGovTallyCountsSuperfluidDelegations() {
	const lpAmount = 1_000_000
	nativeAmount := osmomath.NewInt(3_000_000)

	tests := map[string]struct {
		validatorVotes bool
		nativeStake    bool
		undelegate     bool
	}{
		"superfluid voter overrides validator vote":       {validatorVotes: true},
		"superfluid voter, validator does not vote":       {},
		"native and superfluid stake add up":              {validatorVotes: true, nativeStake: true},
		"superfluid undelegated: no voting power remains": {validatorVotes: true, undelegate: true},
	}

	for name, tc := range tests {
		s.Run(name, func() {
			s.SetupTest()
			valAddrs := s.SetupValidators([]stakingtypes.BondStatus{stakingtypes.Bonded})
			valAddr := valAddrs[0]
			denoms, _ := s.SetupGammPoolsAndSuperfluidAssets([]osmomath.Dec{osmomath.NewDec(20)})
			delAddrs, interAccs, locks := s.setupSuperfluidDelegations(valAddrs,
				[]superfluidDelegation{{delIndex: 0, valIndex: 0, lpIndex: 0, lpAmount: lpAmount}}, denoms)
			s.Require().Len(delAddrs, 1)
			s.Require().Len(interAccs, 1)
			voter := delAddrs[0]

			if tc.nativeStake {
				s.delegate(voter, valAddr, nativeAmount)
			}
			if tc.undelegate {
				err := s.App.SuperfluidKeeper.SuperfluidUndelegate(s.Ctx, voter.String(), locks[0].ID)
				s.Require().NoError(err)
			}

			// Voting power gov should give the voter. Superfluid power is taken from the intermediary
			// account's real delegation, not from superfluid's IterateDelegations.
			validator, err := s.App.StakingKeeper.GetValidator(s.Ctx, valAddr)
			s.Require().NoError(err)
			votingPower := func(shares osmomath.Dec) osmomath.Dec {
				return shares.MulInt(validator.GetBondedTokens()).Quo(validator.GetDelegatorShares())
			}
			wantVoterShares := osmomath.ZeroDec()
			if !tc.undelegate {
				interDel, err := s.App.StakingKeeper.GetDelegation(s.Ctx, interAccs[0].GetAccAddress(), valAddr)
				s.Require().NoError(err)
				s.Require().True(interDel.Shares.IsPositive())
				wantVoterShares = wantVoterShares.Add(interDel.Shares)
			}
			if tc.nativeStake {
				del, err := s.App.StakingKeeper.GetDelegation(s.Ctx, voter, valAddr)
				s.Require().NoError(err)
				wantVoterShares = wantVoterShares.Add(del.Shares)
			}
			wantNo := votingPower(wantVoterShares).TruncateInt()
			wantYes := osmomath.ZeroInt()
			if tc.validatorVotes {
				wantYes = votingPower(validator.GetDelegatorShares().Sub(wantVoterShares)).TruncateInt()
			}

			proposal := s.votingProposal()
			if tc.validatorVotes {
				s.vote(proposal.Id, sdk.AccAddress(valAddr), govv1.OptionYes)
			}
			s.vote(proposal.Id, voter, govv1.OptionNo)

			_, _, tally, err := s.App.GovKeeper.Tally(s.Ctx, proposal)
			s.Require().NoError(err)
			s.Require().Equal(wantNo.String(), tally.NoCount, "voter's power")
			s.Require().Equal(wantYes.String(), tally.YesCount, "validator's power after the voter's deduction")
			s.Require().Equal("0", tally.AbstainCount)
			s.Require().Equal("0", tally.NoWithVetoCount)
		})
	}
}

// TestIterateDelegationsReportsSuperfluidStake checks the delegations superfluid's IterateDelegations
// hands to gov: native delegations first, then one synthetic delegation per bonded superfluid lock,
// with indexes counting up from zero across both and iteration ending when the callback says stop.
func (s *KeeperTestSuite) TestIterateDelegationsReportsSuperfluidStake() {
	s.SetupTest()
	valAddrs := s.SetupValidators([]stakingtypes.BondStatus{stakingtypes.Bonded, stakingtypes.Bonded})
	denoms, _ := s.SetupGammPoolsAndSuperfluidAssets([]osmomath.Dec{osmomath.NewDec(20), osmomath.NewDec(20)})
	delAddrs, interAccs, _ := s.setupSuperfluidDelegations(valAddrs, []superfluidDelegation{
		{delIndex: 0, valIndex: 0, lpIndex: 0, lpAmount: 1_000_000},
		{delIndex: 0, valIndex: 1, lpIndex: 1, lpAmount: 2_000_000},
	}, denoms)
	s.Require().Len(interAccs, 2)
	voter := delAddrs[0]
	s.delegate(voter, valAddrs[0], osmomath.NewInt(4_000_000))
	s.delegate(voter, valAddrs[1], osmomath.NewInt(5_000_000))

	nativeDels, err := s.App.StakingKeeper.GetDelegatorDelegations(s.Ctx, voter, 10)
	s.Require().NoError(err)
	s.Require().Len(nativeDels, 2)
	want := append([]stakingtypes.Delegation{}, nativeDels...)
	for _, acc := range interAccs {
		valAddr, err := sdk.ValAddressFromBech32(acc.ValAddr)
		s.Require().NoError(err)
		interDel, err := s.App.StakingKeeper.GetDelegation(s.Ctx, acc.GetAccAddress(), valAddr)
		s.Require().NoError(err)
		want = append(want, stakingtypes.Delegation{
			DelegatorAddress: voter.String(),
			ValidatorAddress: acc.ValAddr,
			Shares:           interDel.Shares,
		})
	}

	var got []stakingtypes.Delegation
	err = s.App.SuperfluidKeeper.IterateDelegations(s.Ctx, voter, func(i int64, del stakingtypes.DelegationI) bool {
		s.Require().Equal(int64(len(got)), i, "index")
		got = append(got, stakingtypes.Delegation{
			DelegatorAddress: del.GetDelegatorAddr(),
			ValidatorAddress: del.GetValidatorAddr(),
			Shares:           del.GetShares(),
		})
		return false
	})
	s.Require().NoError(err)
	s.Require().ElementsMatch(want, got)
	s.Require().ElementsMatch(nativeDels, got[:len(nativeDels)], "native delegations come first")

	// Stopping at every position, in the native and in the superfluid part, ends the iteration there.
	for stopAt := range len(want) {
		calls := 0
		err := s.App.SuperfluidKeeper.IterateDelegations(s.Ctx, voter, func(i int64, _ stakingtypes.DelegationI) bool {
			calls++
			return i == int64(stopAt)
		})
		s.Require().NoError(err)
		s.Require().Equal(stopAt+1, calls, "stop at %d", stopAt)
	}
}

func (s *KeeperTestSuite) delegate(delAddr sdk.AccAddress, valAddr sdk.ValAddress, amount osmomath.Int) {
	bondDenom, err := s.App.StakingKeeper.BondDenom(s.Ctx)
	s.Require().NoError(err)
	s.FundAcc(delAddr, sdk.NewCoins(sdk.NewCoin(bondDenom, amount)))
	validator, err := s.App.StakingKeeper.GetValidator(s.Ctx, valAddr)
	s.Require().NoError(err)
	_, err = s.App.StakingKeeper.Delegate(s.Ctx, delAddr, amount, stakingtypes.Unbonded, validator, true)
	s.Require().NoError(err)
}

// votingProposal submits a text proposal and moves it straight into its voting period.
func (s *KeeperTestSuite) votingProposal() govv1.Proposal {
	proposal, err := s.App.GovKeeper.SubmitProposal(s.Ctx, nil, "", "superfluid tally", "superfluid tally", s.TestAccs[0], false)
	s.Require().NoError(err)
	s.Require().NoError(s.App.GovKeeper.ActivateVotingPeriod(s.Ctx, proposal))
	proposal, err = s.App.GovKeeper.Proposals.Get(s.Ctx, proposal.Id)
	s.Require().NoError(err)
	return proposal
}

func (s *KeeperTestSuite) vote(proposalID uint64, voter sdk.AccAddress, option govv1.VoteOption) {
	s.Require().NoError(s.App.GovKeeper.AddVote(s.Ctx, proposalID, voter, govv1.NewNonSplitVoteOption(option), ""))
}
