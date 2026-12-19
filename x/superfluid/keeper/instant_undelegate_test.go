package keeper_test

import (
	"bytes"

	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/osmosis-labs/osmosis/osmomath"
)

// TestInstantUndelegate checks that InstantUndelegate unbonds the shares and pays the tokens out of
// the validator's pool straight to the delegator, without an unbonding delegation, and that it
// fails without changing anything when the validator or delegation is missing or too few shares
// are delegated.
func (s *KeeperTestSuite) TestInstantUndelegate() {
	delegated := osmomath.NewInt(1_000_000)
	tests := map[string]struct {
		status       stakingtypes.BondStatus
		sharesFn     func(delShares osmomath.Dec) osmomath.Dec
		unknownVal   bool
		noDelegation bool
		wantErr      error
	}{
		"bonded, partial":            {status: stakingtypes.Bonded, sharesFn: func(d osmomath.Dec) osmomath.Dec { return d.QuoInt64(3) }},
		"bonded, full":               {status: stakingtypes.Bonded, sharesFn: func(d osmomath.Dec) osmomath.Dec { return d }},
		"unbonded, partial":          {status: stakingtypes.Unbonded, sharesFn: func(d osmomath.Dec) osmomath.Dec { return d.QuoInt64(7) }},
		"unbonded, full":             {status: stakingtypes.Unbonded, sharesFn: func(d osmomath.Dec) osmomath.Dec { return d }},
		"unbonding, full":            {status: stakingtypes.Unbonding, sharesFn: func(d osmomath.Dec) osmomath.Dec { return d }},
		"more shares than delegated": {status: stakingtypes.Bonded, sharesFn: func(d osmomath.Dec) osmomath.Dec { return d.MulInt64(2) }, wantErr: stakingtypes.ErrNotEnoughDelegationShares},
		"unknown validator":          {status: stakingtypes.Bonded, sharesFn: func(d osmomath.Dec) osmomath.Dec { return d }, unknownVal: true, wantErr: stakingtypes.ErrNoDelegatorForAddress},
		"no delegation":              {status: stakingtypes.Bonded, sharesFn: func(d osmomath.Dec) osmomath.Dec { return d }, noDelegation: true, wantErr: stakingtypes.ErrNoDelegatorForAddress},
	}

	for name, tc := range tests {
		s.Run(name, func() {
			s.SetupTest()
			realValAddr := s.SetupValidator(tc.status)
			delAddr := s.TestAccs[0]
			bondDenom, err := s.App.StakingKeeper.BondDenom(s.Ctx)
			s.Require().NoError(err)
			s.FundAcc(delAddr, sdk.NewCoins(sdk.NewCoin(bondDenom, delegated)))

			validator, err := s.App.StakingKeeper.GetValidator(s.Ctx, realValAddr)
			s.Require().NoError(err)
			delShares, err := s.App.StakingKeeper.Delegate(s.Ctx, delAddr, delegated, stakingtypes.Unbonded, validator, true)
			s.Require().NoError(err)
			shares := tc.sharesFn(delShares)
			valAddr := realValAddr
			if tc.unknownVal {
				valAddr = sdk.ValAddress(bytes.Repeat([]byte{0xAB}, 20))
			}
			if tc.noDelegation {
				delAddr = s.TestAccs[1]
			}

			pool := stakingtypes.NotBondedPoolName
			if tc.status == stakingtypes.Bonded {
				pool = stakingtypes.BondedPoolName
			}
			poolAddr := s.App.AccountKeeper.GetModuleAddress(pool)
			validator, err = s.App.StakingKeeper.GetValidator(s.Ctx, realValAddr)
			s.Require().NoError(err)
			wantAmount := validator.TokensFromShares(shares).TruncateInt()
			delBalanceBefore := s.App.BankKeeper.GetBalance(s.Ctx, delAddr, bondDenom)
			poolBalanceBefore := s.App.BankKeeper.GetBalance(s.Ctx, poolAddr, bondDenom)
			delegationBefore, delegationErrBefore := s.App.StakingKeeper.GetDelegation(s.Ctx, delAddr, realValAddr)

			ctx := s.Ctx.WithEventManager(sdk.NewEventManager())
			coins, err := s.App.SuperfluidKeeper.InstantUndelegate(ctx, delAddr, valAddr, shares)

			delegation, delegationErr := s.App.StakingKeeper.GetDelegation(s.Ctx, delAddr, realValAddr)
			if tc.wantErr != nil {
				s.Require().ErrorIs(err, tc.wantErr)
				s.Require().Nil(coins)
				s.Require().Equal(delBalanceBefore, s.App.BankKeeper.GetBalance(s.Ctx, delAddr, bondDenom))
				s.Require().Equal(poolBalanceBefore, s.App.BankKeeper.GetBalance(s.Ctx, poolAddr, bondDenom))
				s.Require().Equal(delegationBefore, delegation)
				s.Require().Equal(delegationErrBefore, delegationErr)
				return
			}
			s.Require().NoError(err)

			want := sdk.NewCoins(sdk.NewCoin(bondDenom, wantAmount))
			s.Require().Equal(want, coins)
			s.Require().True(wantAmount.IsPositive())
			s.Require().Equal(delBalanceBefore.Add(want[0]), s.App.BankKeeper.GetBalance(s.Ctx, delAddr, bondDenom))
			s.Require().Equal(poolBalanceBefore.Sub(want[0]), s.App.BankKeeper.GetBalance(s.Ctx, poolAddr, bondDenom))

			validatorAfter, err := s.App.StakingKeeper.GetValidator(s.Ctx, valAddr)
			s.Require().NoError(err)
			s.Require().Equal(validator.Tokens.Sub(wantAmount), validatorAfter.Tokens)
			s.Require().Equal(validator.DelegatorShares.Sub(shares), validatorAfter.DelegatorShares)

			if shares.Equal(delShares) {
				s.Require().ErrorIs(delegationErr, stakingtypes.ErrNoDelegation)
			} else {
				s.Require().NoError(delegationErr)
				s.Require().Equal(delShares.Sub(shares), delegation.Shares)
			}

			// Paid out directly: no unbonding delegation is created.
			_, err = s.App.StakingKeeper.GetUnbondingDelegation(s.Ctx, delAddr, valAddr)
			s.Require().ErrorIs(err, stakingtypes.ErrNoUnbondingDelegation)

			// The payout is a bank undelegation from the pool to the delegator.
			s.Require().True(hasEvent(ctx.EventManager().Events(), banktypes.EventTypeCoinReceived,
				sdk.NewAttribute(banktypes.AttributeKeyReceiver, delAddr.String()),
				sdk.NewAttribute(sdk.AttributeKeyAmount, want.String())))
			s.Require().True(hasEvent(ctx.EventManager().Events(), banktypes.EventTypeCoinSpent,
				sdk.NewAttribute(banktypes.AttributeKeySpender, poolAddr.String()),
				sdk.NewAttribute(sdk.AttributeKeyAmount, want.String())))
			s.Require().False(hasEvent(ctx.EventManager().Events(), stakingtypes.EventTypeUnbond))
		})
	}
}

// hasEvent reports whether events has an event of type typ with all of attrs.
func hasEvent(events sdk.Events, typ string, attrs ...sdk.Attribute) bool {
	for _, event := range events {
		if event.Type != typ {
			continue
		}
		matched := 0
		for _, want := range attrs {
			for _, got := range event.Attributes {
				if got.Key == want.Key && got.Value == want.Value {
					matched++
					break
				}
			}
		}
		if matched == len(attrs) {
			return true
		}
	}
	return false
}
