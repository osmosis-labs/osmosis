package keeper_test

import (
	sdk "github.com/cosmos/cosmos-sdk/types"

	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/osmosis-labs/osmosis/osmomath"
	valPref "github.com/osmosis-labs/osmosis/v32/x/valset-pref"
	"github.com/osmosis-labs/osmosis/v32/x/valset-pref/types"
)

func (s *KeeperTestSuite) TestValidateLockForForceUnlock() {
	locks := s.SetupLocks(sdk.AccAddress([]byte("addr1---------------")))

	tests := []struct {
		name          string
		lockID        uint64
		delegatorAddr string
		expectPass    bool
	}{
		{
			name:          "happy case",
			lockID:        locks[0].ID,
			delegatorAddr: sdk.AccAddress([]byte("addr1---------------")).String(),
			expectPass:    true,
		},
		{
			name:          "lock Id does not match with delegator",
			lockID:        locks[0].ID,
			delegatorAddr: "addr2---------------",
			expectPass:    false,
		},
		{
			name:          "Invalid Lock: contains multiple coins",
			lockID:        locks[6].ID,
			delegatorAddr: "addr1---------------",
			expectPass:    false,
		},
		{
			name:          "Invalid Lock: contains non osmo denom",
			lockID:        locks[1].ID,
			delegatorAddr: "addr1---------------",
			expectPass:    false,
		},
		{
			name:          "Invalid Lock: contains lock with duration > 2 weeks",
			lockID:        locks[3].ID,
			delegatorAddr: "addr1---------------",
			expectPass:    false,
		},
		{
			name:          "Invalid lock: non bonded lockId",
			lockID:        locks[4].ID,
			delegatorAddr: "addr1---------------",
			expectPass:    false,
		},
	}

	for _, test := range tests {
		s.Run(test.name, func() {
			_, _, err := s.App.ValidatorSetPreferenceKeeper.ValidateLockForForceUnlock(s.Ctx, test.lockID, test.delegatorAddr)
			if test.expectPass {
				s.Require().NoError(err)
			} else {
				s.Require().Error(err)
			}
		})
	}
}

func (s *KeeperTestSuite) TestIsValidatorSetEqual() {
	valAddrs := s.SetupMultipleValidators(3)
	valSetOne := []types.ValidatorPreference{
		{
			ValOperAddress: valAddrs[0],
			Weight:         osmomath.NewDecWithPrec(5, 1),
		},
		{
			ValOperAddress: valAddrs[1],
			Weight:         osmomath.NewDecWithPrec(5, 1),
		},
	}

	valSetTwo := []types.ValidatorPreference{
		{
			ValOperAddress: valAddrs[0],
			Weight:         osmomath.NewDecWithPrec(5, 1),
		},
		{
			ValOperAddress: valAddrs[2],
			Weight:         osmomath.NewDecWithPrec(5, 1),
		},
	}

	valSetThree := []types.ValidatorPreference{
		{
			ValOperAddress: valAddrs[0],
			Weight:         osmomath.NewDecWithPrec(2, 1),
		},
		{
			ValOperAddress: valAddrs[1],
			Weight:         osmomath.NewDecWithPrec(8, 1),
		},
	}

	tests := []struct {
		name               string
		existingPreference []types.ValidatorPreference
		newValPreference   []types.ValidatorPreference
		expectEqual        bool
	}{
		{
			name:               "Valsets: same address and same weights",
			existingPreference: valSetOne,
			newValPreference:   valSetOne,
			expectEqual:        true,
		},
		{
			name:               "Valsets: same address, different weights",
			existingPreference: valSetOne,
			newValPreference:   valSetThree,
			expectEqual:        false,
		},
		{
			name:               "ValSets: different address, same weights",
			existingPreference: valSetOne,
			newValPreference:   valSetTwo,
			expectEqual:        false,
		},
		{
			name:               "ValSets: different address, different weights",
			existingPreference: valSetOne,
			newValPreference:   valSetThree,
			expectEqual:        false,
		},
	}

	for _, test := range tests {
		s.Run(test.name, func() {
			isEqual := s.App.ValidatorSetPreferenceKeeper.IsValidatorSetEqual(test.newValPreference, test.existingPreference)
			s.Require().Equal(test.expectEqual, isEqual)
		})
	}
}

func (s *KeeperTestSuite) TestUndelegateFromValidatorSet() {
	tests := []struct {
		name                  string
		delegateAmt           []osmomath.Int
		undelegateAmt         osmomath.Int
		noValset              bool
		expectedUndelegateAmt []osmomath.Int
		expectedError         error
	}{
		{
			name:                  "exit at step 4: undelegating amount is under existing delegation amount",
			delegateAmt:           []osmomath.Int{osmomath.NewInt(100), osmomath.NewInt(50)},
			undelegateAmt:         osmomath.NewInt(50),
			expectedUndelegateAmt: []osmomath.Int{osmomath.NewInt(33), osmomath.NewInt(17)},
		},
		{
			name:          "error: attempt to undelegate more than delegated",
			delegateAmt:   []osmomath.Int{osmomath.NewInt(100), osmomath.NewInt(50)},
			undelegateAmt: osmomath.NewInt(200),
			expectedError: types.UndelegateMoreThanDelegatedError{TotalDelegatedAmt: osmomath.NewDec(150), UndelegationAmt: osmomath.NewInt(200)},
		},
		{
			name:          "error: user does not have val-set preference set",
			delegateAmt:   []osmomath.Int{osmomath.NewInt(100), osmomath.NewInt(50)},
			undelegateAmt: osmomath.NewInt(100),
			noValset:      true,
			expectedError: types.NoValidatorSetOrExistingDelegationsError{DelegatorAddr: s.TestAccs[0].String()},
		},
	}
	for _, test := range tests {
		s.Run(test.name, func() {
			s.SetupTest()
			valAddrs := s.SetupMultipleValidators(3)
			defaultDelegator := s.TestAccs[0]
			bondDenom, err := s.App.StakingKeeper.BondDenom(s.Ctx)
			s.Require().NoError(err)

			// set val-set pref
			valPreferences := []types.ValidatorPreference{
				{
					ValOperAddress: valAddrs[0],
					Weight:         osmomath.NewDecWithPrec(1, 1),
				},
				{
					ValOperAddress: valAddrs[1],
					Weight:         osmomath.NewDecWithPrec(9, 1),
				},
			}

			if !test.noValset {
				s.App.ValidatorSetPreferenceKeeper.SetValidatorSetPreferences(s.Ctx, defaultDelegator.String(), types.ValidatorSetPreferences{
					Preferences: valPreferences,
				})
				// delegate for each of the validators
				for i, valsetPref := range valPreferences {
					valAddr, err := sdk.ValAddressFromBech32(valsetPref.ValOperAddress)
					s.Require().NoError(err)
					validator, err := s.App.StakingKeeper.GetValidator(s.Ctx, valAddr)
					s.Require().NoError(err)

					s.FundAcc(defaultDelegator, sdk.NewCoins(sdk.NewCoin(bondDenom, test.delegateAmt[i])))
					_, err = s.App.StakingKeeper.Delegate(s.Ctx, defaultDelegator, test.delegateAmt[i], stakingtypes.Unbonded, validator, true)
					s.Require().NoError(err)
				}
			}

			// System Under Test
			err = s.App.ValidatorSetPreferenceKeeper.UndelegateFromValidatorSet(s.Ctx, defaultDelegator.String(), sdk.NewCoin(bondDenom, test.undelegateAmt))

			if test.expectedError != nil {
				s.Require().Error(err)
				s.Require().ErrorContains(err, test.expectedError.Error())
				return
			}
			s.Require().NoError(err)

			for i, valsetPref := range valPreferences {
				valAddr, err := sdk.ValAddressFromBech32(valsetPref.ValOperAddress)
				s.Require().NoError(err)

				delegation, err := s.App.StakingKeeper.GetUnbondingDelegation(s.Ctx, defaultDelegator, valAddr)
				s.Require().NoError(err)
				s.Require().Equal(delegation.Entries[0].Balance, test.expectedUndelegateAmt[i])
			}
		})
	}
}

func (s *KeeperTestSuite) TestUndelegateFromRebalancedValidatorSet() {
	tests := []struct {
		name                  string
		delegateAmt           []osmomath.Int
		undelegateAmt         osmomath.Int
		noValset              bool
		expectedUndelegateAmt []osmomath.Int
		expectedError         error
	}{
		{
			name:                  "happy path: undelegate all, weights match the current delegations to valset",
			delegateAmt:           []osmomath.Int{osmomath.NewInt(10), osmomath.NewInt(90)},
			undelegateAmt:         osmomath.NewInt(100),
			expectedUndelegateAmt: []osmomath.Int{osmomath.NewInt(10), osmomath.NewInt(90)},
		},
		{
			name:                  "happy path: undelegate some, weights match the current delegations to valset",
			delegateAmt:           []osmomath.Int{osmomath.NewInt(10), osmomath.NewInt(90)},
			undelegateAmt:         osmomath.NewInt(50),
			expectedUndelegateAmt: []osmomath.Int{osmomath.NewInt(5), osmomath.NewInt(45)},
		},
		{
			name:                  "undelegate all, weights do not match the current delegations to valset",
			delegateAmt:           []osmomath.Int{osmomath.NewInt(90), osmomath.NewInt(10)},
			undelegateAmt:         osmomath.NewInt(100),
			expectedUndelegateAmt: []osmomath.Int{osmomath.NewInt(90), osmomath.NewInt(10)},
		},
		{
			name:                  "undelegate some, weights do not match the current delegations to valset",
			delegateAmt:           []osmomath.Int{osmomath.NewInt(90), osmomath.NewInt(10)},
			undelegateAmt:         osmomath.NewInt(50),
			expectedUndelegateAmt: []osmomath.Int{osmomath.NewInt(45), osmomath.NewInt(5)},
		},
		{
			name:          "error: attempt to undelegate more than delegated",
			delegateAmt:   []osmomath.Int{osmomath.NewInt(100), osmomath.NewInt(50)},
			undelegateAmt: osmomath.NewInt(200),
			expectedError: types.UndelegateMoreThanDelegatedError{TotalDelegatedAmt: osmomath.NewDec(150), UndelegationAmt: osmomath.NewInt(200)},
		},
		{
			name:          "error: user does not have val-set preference set",
			delegateAmt:   []osmomath.Int{osmomath.NewInt(100), osmomath.NewInt(50)},
			undelegateAmt: osmomath.NewInt(100),
			noValset:      true,
			expectedError: types.NoValidatorSetOrExistingDelegationsError{DelegatorAddr: s.TestAccs[0].String()},
		},
	}
	for _, test := range tests {
		s.Run(test.name, func() {
			s.SetupTest()
			valAddrs := s.SetupMultipleValidators(3)
			defaultDelegator := s.TestAccs[0]
			bondDenom, err := s.App.StakingKeeper.BondDenom(s.Ctx)
			s.Require().NoError(err)

			// set val-set pref
			valPreferences := []types.ValidatorPreference{
				{
					ValOperAddress: valAddrs[0],
					Weight:         osmomath.NewDecWithPrec(1, 1),
				},
				{
					ValOperAddress: valAddrs[1],
					Weight:         osmomath.NewDecWithPrec(9, 1),
				},
			}

			if !test.noValset {
				s.App.ValidatorSetPreferenceKeeper.SetValidatorSetPreferences(s.Ctx, defaultDelegator.String(), types.ValidatorSetPreferences{
					Preferences: valPreferences,
				})
				// delegate for each of the validators
				for i, valsetPref := range valPreferences {
					valAddr, err := sdk.ValAddressFromBech32(valsetPref.ValOperAddress)
					s.Require().NoError(err)
					validator, err := s.App.StakingKeeper.GetValidator(s.Ctx, valAddr)
					s.Require().NoError(err)

					s.FundAcc(defaultDelegator, sdk.NewCoins(sdk.NewCoin(bondDenom, test.delegateAmt[i])))
					_, err = s.App.StakingKeeper.Delegate(s.Ctx, defaultDelegator, test.delegateAmt[i], stakingtypes.Unbonded, validator, true)
					s.Require().NoError(err)
				}
			}

			// System Under Test
			err = s.App.ValidatorSetPreferenceKeeper.UndelegateFromRebalancedValidatorSet(s.Ctx, defaultDelegator.String(), sdk.NewCoin(bondDenom, test.undelegateAmt))

			if test.expectedError != nil {
				s.Require().Error(err)
				s.Require().ErrorContains(err, test.expectedError.Error())
				return
			}
			s.Require().NoError(err)

			for i, valsetPref := range valPreferences {
				valAddr, err := sdk.ValAddressFromBech32(valsetPref.ValOperAddress)
				s.Require().NoError(err)

				delegation, err := s.App.StakingKeeper.GetUnbondingDelegation(s.Ctx, defaultDelegator, valAddr)
				s.Require().NoError(err)
				s.Require().Equal(delegation.Entries[0].Balance, test.expectedUndelegateAmt[i])
			}
		})
	}
}

func (s *KeeperTestSuite) TestGetValsetRatios() {
	defaultDelegationAmt := osmomath.NewInt(100)
	tests := []struct {
		name              string
		useSingleValPref  bool
		undelegateAmt     osmomath.Int
		expectedError     bool
		notDelegated      bool
		expectedValRatios []valPref.ValRatio
	}{
		{
			name:             "single validator, undelegate full amount",
			useSingleValPref: true,
			undelegateAmt:    osmomath.NewInt(100),
			expectedValRatios: []valPref.ValRatio{
				{
					Weight:        osmomath.NewDec(1),
					DelegatedAmt:  defaultDelegationAmt,
					UndelegateAmt: defaultDelegationAmt,
					VRatio:        osmomath.NewDec(1),
				},
			},
		},
		{
			name:             "single validator, undelegate partial amount",
			useSingleValPref: true,
			undelegateAmt:    osmomath.NewInt(50),
			expectedValRatios: []valPref.ValRatio{
				{
					Weight:        osmomath.NewDec(1),
					DelegatedAmt:  defaultDelegationAmt,
					UndelegateAmt: defaultDelegationAmt.Quo(osmomath.NewInt(2)),
					// 0.5 since we are undelegating half amount
					VRatio: osmomath.NewDecWithPrec(5, 1),
				},
			},
		},
		{
			name:          "multiple validator, undelegate full amount",
			undelegateAmt: defaultDelegationAmt,
			expectedValRatios: []valPref.ValRatio{
				{
					Weight:        osmomath.MustNewDecFromStr("0.333333333333333333"),
					DelegatedAmt:  defaultDelegationAmt,
					UndelegateAmt: osmomath.NewInt(33),
					VRatio:        osmomath.MustNewDecFromStr("0.33"),
				},
				{
					Weight:        osmomath.MustNewDecFromStr("0.666666666666666667"),
					DelegatedAmt:  defaultDelegationAmt,
					UndelegateAmt: osmomath.NewInt(66),
					VRatio:        osmomath.MustNewDecFromStr("0.66"),
				},
			},
		},
		{
			name:          "multiple validator, undelegate partial amount",
			undelegateAmt: defaultDelegationAmt.Quo(osmomath.NewInt(2)),
			expectedValRatios: []valPref.ValRatio{
				{
					Weight:       osmomath.MustNewDecFromStr("0.333333333333333333"),
					DelegatedAmt: defaultDelegationAmt,
					// 1/3 of undelegating amount(50)
					UndelegateAmt: osmomath.NewInt(16),
					VRatio:        osmomath.MustNewDecFromStr("0.16"),
				},
				{
					Weight:       osmomath.MustNewDecFromStr("0.666666666666666667"),
					DelegatedAmt: defaultDelegationAmt,
					// 2/3 of undelegating amount(50)
					UndelegateAmt: osmomath.NewInt(33),
					VRatio:        osmomath.MustNewDecFromStr("0.33"),
				},
			},
		},
		{
			name:             "error: not delegated",
			undelegateAmt:    defaultDelegationAmt,
			useSingleValPref: true,
			notDelegated:     true,
			expectedError:    true,
		},
	}
	for _, test := range tests {
		s.Run(test.name, func() {
			s.SetupTest()
			valAddrs := s.SetupMultipleValidators(3)
			defaultDelegator := s.TestAccs[0]

			var valsetPrefs []types.ValidatorPreference
			if test.useSingleValPref {
				valsetPrefs = []types.ValidatorPreference{
					{
						ValOperAddress: valAddrs[0],
						Weight:         osmomath.OneDec(),
					},
				}
			} else { // other cases, we assume we are using val set pref with multiple validators
				valsetPrefs = []types.ValidatorPreference{
					{
						ValOperAddress: valAddrs[0],
						Weight:         osmomath.MustNewDecFromStr("0.333333333333333333"),
					},
					{
						ValOperAddress: valAddrs[1],
						Weight:         osmomath.MustNewDecFromStr("0.666666666666666667"),
					},
				}
			}

			// set up delegation for each of the valset prefs
			expectedTotalDelegatedAmt := osmomath.ZeroDec()
			if !test.notDelegated {
				for i, valsetPref := range valsetPrefs {
					valAddr, err := sdk.ValAddressFromBech32(valsetPref.ValOperAddress)
					s.Require().NoError(err)
					validator, err := s.App.StakingKeeper.GetValidator(s.Ctx, valAddr)
					s.Require().NoError(err)
					bondDenom, err := s.App.StakingKeeper.BondDenom(s.Ctx)
					s.Require().NoError(err)

					s.FundAcc(defaultDelegator, sdk.NewCoins(sdk.NewCoin(bondDenom, defaultDelegationAmt)))
					_, err = s.App.StakingKeeper.Delegate(s.Ctx, defaultDelegator, defaultDelegationAmt, stakingtypes.Unbonded, validator, true)
					s.Require().NoError(err)

					expectedTotalDelegatedAmt = expectedTotalDelegatedAmt.Add(defaultDelegationAmt.ToLegacyDec())
					test.expectedValRatios[i].ValAddr = valAddr
				}
			}

			// system under test
			valRatios, validators, totalDelegatedAmt, err := s.App.ValidatorSetPreferenceKeeper.GetValsetRatios(s.Ctx, defaultDelegator, valsetPrefs, test.undelegateAmt)
			if test.expectedError {
				s.Require().Error(err)
				return
			}

			s.Require().NoError(err)
			s.Require().True(totalDelegatedAmt.Equal(expectedTotalDelegatedAmt))
			// iterate over returned validators, make sure correct validators are returned in the map
			for valAddr, val := range validators {
				valAddr, err := sdk.ValAddressFromBech32(valAddr)
				s.Require().NoError(err)
				validator, err := s.App.StakingKeeper.GetValidator(s.Ctx, valAddr)
				s.Require().NoError(err)
				s.Require().True(validator.Equal(&val))
			}

			s.Require().Equal(valRatios, test.expectedValRatios)
		})
	}
}

func (s *KeeperTestSuite) TestIsPreferenceValid() {
	valAddrs := s.SetupMultipleValidators(5)
	s.setValidatorStatus(valAddrs[4], true, stakingtypes.Unbonded)

	tests := []struct {
		name             string
		valSetPreference []types.ValidatorPreference
		expectedWeights  []osmomath.Dec
		expectPass       bool
	}{
		{
			name: "Valid Preference: Check rounding",
			valSetPreference: []types.ValidatorPreference{
				{
					ValOperAddress: valAddrs[0],
					Weight:         osmomath.MustNewDecFromStr("0.3315"), // rounds to = 0.33
				},
				{
					ValOperAddress: valAddrs[1],
					Weight:         osmomath.MustNewDecFromStr("0.000"), // rounds to = 0
				},
				{
					ValOperAddress: valAddrs[2],
					Weight:         osmomath.MustNewDecFromStr("0.536"), // rounds to = 0.54
				},
				{
					ValOperAddress: valAddrs[3],
					Weight:         osmomath.MustNewDecFromStr("0.119"), // rounds to = 0.12
				},
			},
			expectedWeights: []osmomath.Dec{osmomath.NewDecWithPrec(33, 2), osmomath.ZeroDec(), osmomath.NewDecWithPrec(54, 2), osmomath.NewDecWithPrec(12, 2)},
			expectPass:      true,
		},
		{
			name: "Invalid preference, invalid validator",
			valSetPreference: []types.ValidatorPreference{
				{
					ValOperAddress: "addr1---------------",
					Weight:         osmomath.MustNewDecFromStr("0.3415"),
				},
				{
					ValOperAddress: valAddrs[0],
					Weight:         osmomath.MustNewDecFromStr("0.000"),
				},
			},
			expectPass: false,
		},
		{
			name: "Invalid preference, jailed validator",
			valSetPreference: []types.ValidatorPreference{
				{
					ValOperAddress: valAddrs[0],
					Weight:         osmomath.MustNewDecFromStr("0.5"),
				},
				{
					ValOperAddress: valAddrs[4],
					Weight:         osmomath.MustNewDecFromStr("0.5"),
				},
			},
			expectPass: false,
		},
	}

	for _, test := range tests {
		s.Run(test.name, func() {
			valSet, err := s.App.ValidatorSetPreferenceKeeper.IsPreferenceValid(s.Ctx, test.valSetPreference)
			if test.expectPass {
				s.Require().NoError(err)
				for i, vals := range valSet {
					s.Require().Equal(test.expectedWeights[i], vals.Weight)
				}
			} else {
				s.Require().Error(err)
			}
		})
	}
}

// NOTE: this is the case that used to error. Fixed by this PR
func (s *KeeperTestSuite) TestUndelegateFromValSetErrorCase() {
	s.SetupTest()

	valAddrs := s.SetupMultipleValidators(3)
	valPreferences := []types.ValidatorPreference{
		{
			ValOperAddress: valAddrs[0],
			Weight:         osmomath.NewDecWithPrec(5, 1), // 0.5
		},
		{
			ValOperAddress: valAddrs[1],
			Weight:         osmomath.NewDecWithPrec(5, 1), // 0.5
		},
	}

	delegator := sdk.AccAddress([]byte("addr1---------------"))
	coinToStake := sdk.NewCoin(sdk.DefaultBondDenom, osmomath.NewInt(10_000_000))   // delegate 10osmo using Valset now and 10 osmo using regular staking delegate
	coinToUnStake := sdk.NewCoin(sdk.DefaultBondDenom, osmomath.NewInt(20_000_000)) // undelegate 20osmo
	expectedShares := []osmomath.Dec{osmomath.NewDec(15_000_000), osmomath.NewDec(500_000)}

	s.FundAcc(delegator, sdk.Coins{sdk.NewInt64Coin(sdk.DefaultBondDenom, 100_000_000)}) // 100 osmo

	// valset test setup
	// SetValidatorSetPreference sets a new list of val-set
	_, err := s.App.ValidatorSetPreferenceKeeper.ValidateValidatorSetPreference(s.Ctx, delegator.String(), valPreferences)
	s.Require().NoError(err)

	s.App.ValidatorSetPreferenceKeeper.SetValidatorSetPreferences(s.Ctx, delegator.String(), types.ValidatorSetPreferences{
		Preferences: valPreferences,
	})

	// DelegateToValidatorSet delegate to existing val-set
	err = s.App.ValidatorSetPreferenceKeeper.DelegateToValidatorSet(s.Ctx, delegator.String(), coinToStake)
	s.Require().NoError(err)

	valAddr, err := sdk.ValAddressFromBech32(valAddrs[0])
	s.Require().NoError(err)

	validator, err := s.App.StakingKeeper.GetValidator(s.Ctx, valAddr)
	s.Require().NoError(err)

	// Delegate more token to the validator. This will cause valset and regular staking to go out of sync
	_, err = s.App.StakingKeeper.Delegate(s.Ctx, delegator, osmomath.NewInt(10_000_000), stakingtypes.Unbonded, validator, true)
	s.Require().NoError(err)

	err = s.App.ValidatorSetPreferenceKeeper.UndelegateFromValidatorSet(s.Ctx, delegator.String(), coinToUnStake)
	s.Require().NoError(err)

	for i, val := range valPreferences {
		valAddr, err := sdk.ValAddressFromBech32(val.ValOperAddress)
		s.Require().NoError(err)

		// guarantees that the delegator exists because we check it in UnDelegateToValidatorSet
		del, err := s.App.StakingKeeper.GetDelegation(s.Ctx, delegator, valAddr)
		if err == nil {
			s.Require().Equal(expectedShares[i], del.GetShares())
		}
	}
}

// NOTE: this is the case that used to error. Fixed by this PR
func (s *KeeperTestSuite) TestUndelegateFromValSetErrorCase1() {
	s.SetupTest()

	valAddrs := s.SetupMultipleValidators(4)
	valPreferences := []types.ValidatorPreference{
		{
			ValOperAddress: valAddrs[0],
			Weight:         osmomath.MustNewDecFromStr("0.05"),
		},
		{
			ValOperAddress: valAddrs[1],
			Weight:         osmomath.MustNewDecFromStr("0.05"),
		},
		{
			ValOperAddress: valAddrs[2],
			Weight:         osmomath.NewDecWithPrec(45, 2), // 0.45
		},
		{
			ValOperAddress: valAddrs[3],
			Weight:         osmomath.NewDecWithPrec(45, 2), // 0.45
		},
	}

	delegator := sdk.AccAddress([]byte("addr4---------------"))
	coinToStake := sdk.NewCoin(sdk.DefaultBondDenom, osmomath.NewInt(100_000_000))   // delegate 100osmo using Valset now and 10 osmo using regular staking delegate
	coinToUnStake := sdk.NewCoin(sdk.DefaultBondDenom, osmomath.NewInt(200_000_000)) // undelegate 20osmo

	s.FundAcc(delegator, sdk.Coins{sdk.NewInt64Coin(sdk.DefaultBondDenom, 300_000_000)}) // 100 osmo

	// valset test setup
	// SetValidatorSetPreference sets a new list of val-set
	msgServer := valPref.NewMsgServerImpl(s.App.ValidatorSetPreferenceKeeper)
	c := s.Ctx

	// SetValidatorSetPreference sets a new list of val-set
	_, err := msgServer.SetValidatorSetPreference(c, types.NewMsgSetValidatorSetPreference(delegator, valPreferences))
	s.Require().NoError(err)

	// DelegateToValidatorSet delegate to existing val-set
	err = s.App.ValidatorSetPreferenceKeeper.DelegateToValidatorSet(s.Ctx, delegator.String(), coinToStake)
	s.Require().NoError(err)

	valAddr, err := sdk.ValAddressFromBech32(valAddrs[0])
	s.Require().NoError(err)

	validator, err := s.App.StakingKeeper.GetValidator(s.Ctx, valAddr)
	s.Require().NoError(err)

	valAddr2, err := sdk.ValAddressFromBech32(valAddrs[1])
	s.Require().NoError(err)

	validator2, err := s.App.StakingKeeper.GetValidator(s.Ctx, valAddr2)
	s.Require().NoError(err)

	// Delegate more token to the validator. This will cause valset and regular staking to go out of sync
	_, err = s.App.StakingKeeper.Delegate(s.Ctx, delegator, osmomath.NewInt(50_000_000), stakingtypes.Unbonded, validator, true)
	s.Require().NoError(err)

	_, err = s.App.StakingKeeper.Delegate(s.Ctx, delegator, osmomath.NewInt(50_000_000), stakingtypes.Unbonded, validator2, true)
	s.Require().NoError(err)

	err = s.App.ValidatorSetPreferenceKeeper.UndelegateFromValidatorSet(s.Ctx, delegator.String(), coinToUnStake)
	s.Require().NoError(err)

	expectedUnbondingAmts := []osmomath.Int{
		osmomath.NewInt(55_000_000),
		osmomath.NewInt(55_000_000),
		osmomath.NewInt(45_000_000),
		osmomath.NewInt(45_000_000),
	}

	for i, val := range valPreferences {
		valAddr, err := sdk.ValAddressFromBech32(val.ValOperAddress)
		s.Require().NoError(err)

		_, err = s.App.StakingKeeper.GetDelegation(s.Ctx, delegator, valAddr)
		s.Require().ErrorIs(err, stakingtypes.ErrNoDelegation)

		ubd, err := s.App.StakingKeeper.GetUnbondingDelegation(s.Ctx, delegator, valAddr)
		s.Require().NoError(err)
		s.Require().Len(ubd.Entries, 1)
		s.Require().Equal(expectedUnbondingAmts[i], ubd.Entries[0].Balance)
	}
}

// setValidatorStatus sets a validator's jailed flag and bond status directly, to simulate a
// validator that was jailed or left the active set after a preference was stored.
func (s *KeeperTestSuite) setValidatorStatus(valAddrStr string, jailed bool, status stakingtypes.BondStatus) {
	valAddr, err := sdk.ValAddressFromBech32(valAddrStr)
	s.Require().NoError(err)
	validator, err := s.App.StakingKeeper.GetValidator(s.Ctx, valAddr)
	s.Require().NoError(err)
	validator.Jailed = jailed
	validator = validator.UpdateStatus(status)
	s.Require().NoError(s.App.StakingKeeper.SetValidator(s.Ctx, validator))
}

// A stored preference can point at validators that were jailed or left the active set after it was set.
// New stake skips them, the remaining weights are renormalised and the amounts sum exactly to the request.
func (s *KeeperTestSuite) TestDelegateToValidatorSetSkipsJailedAndUnbonded() {
	s.SetupTest()
	valAddrs := s.SetupMultipleValidators(4)
	s.setValidatorStatus(valAddrs[1], true, stakingtypes.Unbonded)  // jailed
	s.setValidatorStatus(valAddrs[3], false, stakingtypes.Unbonded) // left the active set
	delegator := s.TestAccs[0]
	bondDenom, err := s.App.StakingKeeper.BondDenom(s.Ctx)
	s.Require().NoError(err)

	s.App.ValidatorSetPreferenceKeeper.SetValidatorSetPreferences(s.Ctx, delegator.String(), types.ValidatorSetPreferences{
		Preferences: []types.ValidatorPreference{
			{ValOperAddress: valAddrs[0], Weight: osmomath.NewDecWithPrec(2, 1)},
			{ValOperAddress: valAddrs[1], Weight: osmomath.NewDecWithPrec(3, 1)},
			{ValOperAddress: valAddrs[2], Weight: osmomath.NewDecWithPrec(3, 1)},
			{ValOperAddress: valAddrs[3], Weight: osmomath.NewDecWithPrec(2, 1)},
		},
	})

	amount := osmomath.NewInt(10_000_001)
	s.FundAcc(delegator, sdk.NewCoins(sdk.NewCoin(bondDenom, amount)))
	balanceBefore := s.App.BankKeeper.GetBalance(s.Ctx, delegator, bondDenom).Amount

	err = s.App.ValidatorSetPreferenceKeeper.DelegateToValidatorSet(s.Ctx, delegator.String(), sdk.NewCoin(bondDenom, amount))
	s.Require().NoError(err)

	// 0.2 and 0.3 renormalise to 0.4 and 0.6; the last eligible validator takes the remainder.
	expected := []osmomath.Int{osmomath.NewInt(4_000_000), osmomath.ZeroInt(), osmomath.NewInt(6_000_001), osmomath.ZeroInt()}
	total := osmomath.ZeroInt()
	for i, valAddrStr := range valAddrs {
		valAddr, err := sdk.ValAddressFromBech32(valAddrStr)
		s.Require().NoError(err)
		del, err := s.App.StakingKeeper.GetDelegation(s.Ctx, delegator, valAddr)
		if expected[i].IsZero() {
			s.Require().ErrorIs(err, stakingtypes.ErrNoDelegation)
			continue
		}
		s.Require().NoError(err)
		s.Require().Equal(expected[i].ToLegacyDec(), del.Shares)
		total = total.Add(del.Shares.TruncateInt())
	}
	s.Require().Equal(amount.String(), total.String())
	s.Require().Equal(balanceBefore.Sub(amount).String(), s.App.BankKeeper.GetBalance(s.Ctx, delegator, bondDenom).Amount.String())

	// With no bonded, non-jailed validator left, delegation fails and no funds move.
	s.setValidatorStatus(valAddrs[0], true, stakingtypes.Unbonding)
	s.setValidatorStatus(valAddrs[2], false, stakingtypes.Unbonding)
	s.FundAcc(delegator, sdk.NewCoins(sdk.NewCoin(bondDenom, amount)))
	balanceBefore = s.App.BankKeeper.GetBalance(s.Ctx, delegator, bondDenom).Amount
	err = s.App.ValidatorSetPreferenceKeeper.DelegateToValidatorSet(s.Ctx, delegator.String(), sdk.NewCoin(bondDenom, amount))
	s.Require().ErrorIs(err, types.NoBondedValidatorInSetError{DelegatorAddr: delegator.String()})
	s.Require().Equal(balanceBefore.String(), s.App.BankKeeper.GetBalance(s.Ctx, delegator, bondDenom).Amount.String())
}

// A weight that truncates to zero must not create a zero-share delegation, and the rebalanced
// undelegate must tolerate zero-share delegations that already exist.
func (s *KeeperTestSuite) TestUndelegateFromRebalancedValidatorSetZeroShareDelegation() {
	s.SetupTest()
	valAddrs := s.SetupMultipleValidators(2)
	delegator := s.TestAccs[0]
	bondDenom, err := s.App.StakingKeeper.BondDenom(s.Ctx)
	s.Require().NoError(err)
	val0, err := sdk.ValAddressFromBech32(valAddrs[0])
	s.Require().NoError(err)
	val1, err := sdk.ValAddressFromBech32(valAddrs[1])
	s.Require().NoError(err)

	s.App.ValidatorSetPreferenceKeeper.SetValidatorSetPreferences(s.Ctx, delegator.String(), types.ValidatorSetPreferences{
		Preferences: []types.ValidatorPreference{
			{ValOperAddress: valAddrs[0], Weight: osmomath.NewDecWithPrec(5, 1)},
			{ValOperAddress: valAddrs[1], Weight: osmomath.NewDecWithPrec(5, 1)},
		},
	})
	s.FundAcc(delegator, sdk.NewCoins(sdk.NewInt64Coin(bondDenom, 1)))

	// 0.5 * 1 truncates to 0 for the first validator, the last one takes the remaining 1.
	err = s.App.ValidatorSetPreferenceKeeper.DelegateToValidatorSet(s.Ctx, delegator.String(), sdk.NewInt64Coin(bondDenom, 1))
	s.Require().NoError(err)
	_, err = s.App.StakingKeeper.GetDelegation(s.Ctx, delegator, val0)
	s.Require().ErrorIs(err, stakingtypes.ErrNoDelegation)

	// Zero-share delegations can already exist in state; recreate one.
	err = s.App.StakingKeeper.SetDelegation(s.Ctx, stakingtypes.NewDelegation(delegator.String(), valAddrs[0], osmomath.ZeroDec()))
	s.Require().NoError(err)

	err = s.App.ValidatorSetPreferenceKeeper.UndelegateFromRebalancedValidatorSet(s.Ctx, delegator.String(), sdk.NewInt64Coin(bondDenom, 1))
	s.Require().NoError(err)
	ubd, err := s.App.StakingKeeper.GetUnbondingDelegation(s.Ctx, delegator, val1)
	s.Require().NoError(err)
	s.Require().Equal(osmomath.OneInt(), ubd.Entries[0].Balance)
}

// A validator whose share of the undelegation truncates to zero gets no unbonding entry,
// since each entry counts towards the max entries limit for the whole unbonding period.
func (s *KeeperTestSuite) TestUndelegateFromRebalancedValidatorSetSkipsZeroShares() {
	s.SetupTest()
	valAddrs := s.SetupMultipleValidators(3)
	delegator := s.TestAccs[0]
	bondDenom, err := s.App.StakingKeeper.BondDenom(s.Ctx)
	s.Require().NoError(err)

	s.App.ValidatorSetPreferenceKeeper.SetValidatorSetPreferences(s.Ctx, delegator.String(), types.ValidatorSetPreferences{
		Preferences: []types.ValidatorPreference{
			{ValOperAddress: valAddrs[0], Weight: osmomath.NewDecWithPrec(98, 2)},
			{ValOperAddress: valAddrs[1], Weight: osmomath.NewDecWithPrec(1, 2)},
			{ValOperAddress: valAddrs[2], Weight: osmomath.NewDecWithPrec(1, 2)},
		},
	})
	s.FundAcc(delegator, sdk.NewCoins(sdk.NewInt64Coin(bondDenom, 100)))
	err = s.App.ValidatorSetPreferenceKeeper.DelegateToValidatorSet(s.Ctx, delegator.String(), sdk.NewInt64Coin(bondDenom, 100))
	s.Require().NoError(err)

	// 98/1/1 delegated; undelegating 50 gives 49 for the 98 validator and 0 for each 1-uosmo validator, except
	// that the validator iterated last takes the remainder. Which one is last follows the delegation store order,
	// which depends on the randomly generated validator addresses, so check the property rather than the split:
	// at least one validator gets no unbonding entry, every entry is non-empty, and the entries sum to 50.
	err = s.App.ValidatorSetPreferenceKeeper.UndelegateFromRebalancedValidatorSet(s.Ctx, delegator.String(), sdk.NewInt64Coin(bondDenom, 50))
	s.Require().NoError(err)

	total := osmomath.ZeroInt()
	emptyCount := 0
	for _, valAddrStr := range valAddrs {
		valAddr, err := sdk.ValAddressFromBech32(valAddrStr)
		s.Require().NoError(err)
		ubd, err := s.App.StakingKeeper.GetUnbondingDelegation(s.Ctx, delegator, valAddr)
		if err != nil {
			s.Require().ErrorIs(err, stakingtypes.ErrNoUnbondingDelegation)
			emptyCount++
			continue
		}
		s.Require().Len(ubd.Entries, 1)
		s.Require().True(ubd.Entries[0].Balance.IsPositive())
		total = total.Add(ubd.Entries[0].Balance)
	}
	s.Require().GreaterOrEqual(emptyCount, 1)
	s.Require().Equal(osmomath.NewInt(50).String(), total.String())
}

// After a slash a validator's tokens per share fall below 1. Redelegating off it moves the whole
// position to the new set.
func (s *KeeperTestSuite) TestRedelegateFromSlashedValidatorLeavesNoResidual() {
	s.SetupTest()
	valAddrs := s.SetupMultipleValidators(2)
	delegator := s.TestAccs[0]
	bondDenom, err := s.App.StakingKeeper.BondDenom(s.Ctx)
	s.Require().NoError(err)
	val0, err := sdk.ValAddressFromBech32(valAddrs[0])
	s.Require().NoError(err)
	val1, err := sdk.ValAddressFromBech32(valAddrs[1])
	s.Require().NoError(err)

	s.App.ValidatorSetPreferenceKeeper.SetValidatorSetPreferences(s.Ctx, delegator.String(), types.ValidatorSetPreferences{
		Preferences: []types.ValidatorPreference{{ValOperAddress: valAddrs[0], Weight: osmomath.OneDec()}},
	})
	s.FundAcc(delegator, sdk.NewCoins(sdk.NewInt64Coin(bondDenom, 100_000_000)))
	err = s.App.ValidatorSetPreferenceKeeper.DelegateToValidatorSet(s.Ctx, delegator.String(), sdk.NewInt64Coin(bondDenom, 100_000_000))
	s.Require().NoError(err)

	// Slash the first validator by 5%: the delegator's 100M shares are now worth 95M tokens.
	validator, err := s.App.StakingKeeper.GetValidator(s.Ctx, val0)
	s.Require().NoError(err)
	validator.Tokens = validator.Tokens.MulRaw(95).QuoRaw(100)
	s.Require().NoError(s.App.StakingKeeper.SetValidator(s.Ctx, validator))

	msgServer := valPref.NewMsgServerImpl(s.App.ValidatorSetPreferenceKeeper)
	_, err = msgServer.RedelegateValidatorSet(s.Ctx, types.NewMsgRedelegateValidatorSet(delegator, []types.ValidatorPreference{
		{ValOperAddress: valAddrs[1], Weight: osmomath.OneDec()},
	}))
	s.Require().NoError(err)

	_, err = s.App.StakingKeeper.GetDelegation(s.Ctx, delegator, val0)
	s.Require().ErrorIs(err, stakingtypes.ErrNoDelegation)
	del, err := s.App.StakingKeeper.GetDelegation(s.Ctx, delegator, val1)
	s.Require().NoError(err)
	s.Require().Equal(osmomath.NewDec(95_000_000), del.Shares)
}

// The same validator can appear twice in a preference. Each Delegate must see the validator as
// updated by the previous one, so its tokens and shares grow by the full amount.
func (s *KeeperTestSuite) TestDelegateToValidatorSetSameValidatorTwice() {
	s.SetupTest()
	valAddrs := s.SetupMultipleValidators(1)
	delegator := s.TestAccs[0]
	bondDenom, err := s.App.StakingKeeper.BondDenom(s.Ctx)
	s.Require().NoError(err)
	val0, err := sdk.ValAddressFromBech32(valAddrs[0])
	s.Require().NoError(err)

	s.App.ValidatorSetPreferenceKeeper.SetValidatorSetPreferences(s.Ctx, delegator.String(), types.ValidatorSetPreferences{
		Preferences: []types.ValidatorPreference{
			{ValOperAddress: valAddrs[0], Weight: osmomath.NewDecWithPrec(5, 1)},
			{ValOperAddress: valAddrs[0], Weight: osmomath.NewDecWithPrec(5, 1)},
		},
	})
	before, err := s.App.StakingKeeper.GetValidator(s.Ctx, val0)
	s.Require().NoError(err)

	amount := osmomath.NewInt(1_000_000)
	s.FundAcc(delegator, sdk.NewCoins(sdk.NewCoin(bondDenom, amount)))
	err = s.App.ValidatorSetPreferenceKeeper.DelegateToValidatorSet(s.Ctx, delegator.String(), sdk.NewCoin(bondDenom, amount))
	s.Require().NoError(err)

	after, err := s.App.StakingKeeper.GetValidator(s.Ctx, val0)
	s.Require().NoError(err)
	s.Require().Equal(before.Tokens.Add(amount).String(), after.Tokens.String())
	s.Require().Equal(before.DelegatorShares.Add(amount.ToLegacyDec()).String(), after.DelegatorShares.String())
}
