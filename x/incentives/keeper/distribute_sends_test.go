package keeper_test

import (
	"context"
	"errors"

	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"

	"github.com/osmosis-labs/osmosis/v33/x/incentives/types"
)

// sendRecipient selects a recipient of TestDoDistributionSends.
type sendRecipient int

const (
	recipientAcc0 sendRecipient = iota
	recipientAcc1
	// recipientNoAccount is an address without an account.
	recipientNoAccount
	// recipientBlocked is the x/distribution module account, a blocked address.
	recipientBlocked
)

func (s *KeeperTestSuite) sendRecipientAddr(r sendRecipient) sdk.AccAddress {
	switch r {
	case recipientAcc0:
		return s.TestAccs[0]
	case recipientAcc1:
		return s.TestAccs[1]
	case recipientNoAccount:
		return sdk.AccAddress([]byte("addr_without_account"))
	case recipientBlocked:
		return s.App.AccountKeeper.GetModuleAddress(distrtypes.ModuleName)
	}
	s.FailNow("unknown recipient")
	return nil
}

// TestDoDistributionSends checks the sends at the end of a distribution: balances, account creation, blocked
// recipients, insufficient module funds and events.
func (s *KeeperTestSuite) TestDoDistributionSends() {
	moduleFunds := sdk.NewCoins(sdk.NewInt64Coin("bar", 10_000), sdk.NewInt64Coin("foo", 10_000))
	tests := []struct {
		name        string
		recipients  []sendRecipient
		amounts     []sdk.Coins
		expectedErr error
	}{
		{
			name: "no recipients",
		},
		{
			name:       "one recipient",
			recipients: []sendRecipient{recipientAcc0},
			amounts:    []sdk.Coins{sdk.NewCoins(sdk.NewInt64Coin("foo", 100))},
		},
		{
			name:       "several recipients and denoms, one without an account",
			recipients: []sendRecipient{recipientAcc0, recipientNoAccount, recipientAcc1},
			amounts: []sdk.Coins{
				sdk.NewCoins(sdk.NewInt64Coin("foo", 100)),
				sdk.NewCoins(sdk.NewInt64Coin("bar", 200), sdk.NewInt64Coin("foo", 300)),
				sdk.NewCoins(sdk.NewInt64Coin("bar", 9_800)),
			},
		},
		{
			name:        "a blocked recipient fails the distribution before any coins move",
			recipients:  []sendRecipient{recipientAcc0, recipientBlocked},
			amounts:     []sdk.Coins{sdk.NewCoins(sdk.NewInt64Coin("foo", 100)), sdk.NewCoins(sdk.NewInt64Coin("foo", 100))},
			expectedErr: sdkerrors.ErrUnauthorized,
		},
		{
			name:        "insufficient module funds",
			recipients:  []sendRecipient{recipientAcc0, recipientAcc1},
			amounts:     []sdk.Coins{sdk.NewCoins(sdk.NewInt64Coin("foo", 5_000)), sdk.NewCoins(sdk.NewInt64Coin("foo", 5_001))},
			expectedErr: sdkerrors.ErrInsufficientFunds,
		},
		{
			name:        "malformed non-empty coins fail before any coins move",
			recipients:  []sendRecipient{recipientAcc0, recipientAcc1},
			amounts:     []sdk.Coins{sdk.NewCoins(sdk.NewInt64Coin("foo", 100)), {sdk.NewInt64Coin("foo", 0)}},
			expectedErr: sdkerrors.ErrInvalidCoins,
		},
	}
	for _, tc := range tests {
		s.Run(tc.name, func() {
			s.SetupTest()
			s.FundModuleAcc(types.ModuleName, moduleFunds)
			moduleAddr := s.App.AccountKeeper.GetModuleAddress(types.ModuleName)
			recipients := make([]sdk.AccAddress, len(tc.recipients))
			balancesBefore := make([]sdk.Coins, len(tc.recipients))
			for i, r := range tc.recipients {
				recipients[i] = s.sendRecipientAddr(r)
				balancesBefore[i] = s.App.BankKeeper.GetAllBalances(s.Ctx, recipients[i])
			}
			s.Require().False(s.App.AccountKeeper.HasAccount(s.Ctx, s.sendRecipientAddr(recipientNoAccount)))
			s.Ctx = s.Ctx.WithEventManager(sdk.NewEventManager())

			err := s.App.IncentivesKeeper.DoDistributionSends(s.Ctx, recipients, tc.amounts)

			if tc.expectedErr != nil {
				s.Require().ErrorIs(err, tc.expectedErr)
				for i, recipient := range recipients {
					s.Require().Equal(balancesBefore[i], s.App.BankKeeper.GetAllBalances(s.Ctx, recipient), "recipient %d", i)
				}
				s.AssertEventEmitted(s.Ctx, types.TypeEvtDistribution, 0)
				s.AssertEventEmitted(s.Ctx, banktypes.EventTypeTransfer, 0)
				return
			}
			s.Require().NoError(err)

			total := sdk.NewCoins()
			for i, recipient := range recipients {
				total = total.Add(tc.amounts[i]...)
				s.Require().Equal(balancesBefore[i].Add(tc.amounts[i]...), s.App.BankKeeper.GetAllBalances(s.Ctx, recipient), "recipient %d", i)
				s.Require().True(s.App.AccountKeeper.HasAccount(s.Ctx, recipient), "recipient %d", i)
			}
			s.Require().Equal(moduleFunds.Sub(total...), s.App.BankKeeper.GetAllBalances(s.Ctx, moduleAddr))

			// One distribution event per recipient, in order, after all bank events.
			var distrEvents []sdk.Event
			seenDistr := false
			for _, event := range s.Ctx.EventManager().Events() {
				if event.Type == types.TypeEvtDistribution {
					seenDistr = true
					distrEvents = append(distrEvents, event)
				} else {
					s.Require().False(seenDistr, "unexpected non-distribution event %q after distribution event", event.Type)
				}
			}
			s.Require().Len(distrEvents, len(recipients))
			for i, event := range distrEvents {
				receiver, ok := event.GetAttribute(types.AttributeReceiver)
				s.Require().True(ok)
				s.Require().Equal(recipients[i].String(), receiver.Value)
				amount, ok := event.GetAttribute(types.AttributeAmount)
				s.Require().True(ok)
				s.Require().Equal(tc.amounts[i].String(), amount.Value)
			}
			s.AssertEventEmitted(s.Ctx, banktypes.EventTypeTransfer, len(recipients))
			s.AssertEventEmitted(s.Ctx, banktypes.EventTypeCoinReceived, len(recipients))
			// The module account is debited once for all recipients.
			s.AssertEventEmitted(s.Ctx, banktypes.EventTypeCoinSpent, min(len(recipients), 1))
		})
	}
}

// TestDoDistributionSends_SendRestriction checks that the bank send restrictions, such as those of recovery lock and
// attacker freeze, apply to distribution sends.
func (s *KeeperTestSuite) TestDoDistributionSends_SendRestriction() {
	rewards := sdk.NewCoins(sdk.NewInt64Coin("foo", 100))
	errRestricted := errors.New("restricted")

	s.Run("a restriction can redirect the rewards", func() {
		s.SetupTest()
		s.FundModuleAcc(types.ModuleName, rewards.Add(rewards...))
		moduleAddr := s.App.AccountKeeper.GetModuleAddress(types.ModuleName)
		redirectTo := s.TestAccs[2]
		s.App.BankKeeper.AppendSendRestriction(func(_ context.Context, from, to sdk.AccAddress, _ sdk.Coins) (sdk.AccAddress, error) {
			if from.Equals(moduleAddr) && to.Equals(s.TestAccs[1]) {
				return redirectTo, nil
			}
			return to, nil
		})
		before := []sdk.Coins{
			s.App.BankKeeper.GetAllBalances(s.Ctx, s.TestAccs[0]),
			s.App.BankKeeper.GetAllBalances(s.Ctx, s.TestAccs[1]),
			s.App.BankKeeper.GetAllBalances(s.Ctx, redirectTo),
		}

		err := s.App.IncentivesKeeper.DoDistributionSends(s.Ctx, []sdk.AccAddress{s.TestAccs[0], s.TestAccs[1]}, []sdk.Coins{rewards, rewards})
		s.Require().NoError(err)

		s.Require().Equal(before[0].Add(rewards...), s.App.BankKeeper.GetAllBalances(s.Ctx, s.TestAccs[0]))
		s.Require().Equal(before[1], s.App.BankKeeper.GetAllBalances(s.Ctx, s.TestAccs[1]))
		s.Require().Equal(before[2].Add(rewards...), s.App.BankKeeper.GetAllBalances(s.Ctx, redirectTo))
	})

	s.Run("a restriction refusing a later recipient rolls back via cache context", func() {
		s.SetupTest()
		moduleFunds := rewards.Add(rewards...)
		s.FundModuleAcc(types.ModuleName, moduleFunds)
		moduleAddr := s.App.AccountKeeper.GetModuleAddress(types.ModuleName)
		s.App.BankKeeper.AppendSendRestriction(func(_ context.Context, _, to sdk.AccAddress, _ sdk.Coins) (sdk.AccAddress, error) {
			if to.Equals(s.TestAccs[1]) {
				return nil, errRestricted
			}
			return to, nil
		})
		acc0Before := s.App.BankKeeper.GetAllBalances(s.Ctx, s.TestAccs[0])
		acc1Before := s.App.BankKeeper.GetAllBalances(s.Ctx, s.TestAccs[1])

		cacheCtx, write := s.Ctx.CacheContext()
		err := s.App.IncentivesKeeper.DoDistributionSends(cacheCtx, []sdk.AccAddress{s.TestAccs[0], s.TestAccs[1]}, []sdk.Coins{rewards, rewards})
		s.Require().ErrorIs(err, errRestricted)
		if err == nil {
			write()
		}

		// Neither the module debit nor the first recipient's credit commits when rolled back.
		s.Require().Equal(moduleFunds, s.App.BankKeeper.GetAllBalances(s.Ctx, moduleAddr))
		s.Require().Equal(acc0Before, s.App.BankKeeper.GetAllBalances(s.Ctx, s.TestAccs[0]))
		s.Require().Equal(acc1Before, s.App.BankKeeper.GetAllBalances(s.Ctx, s.TestAccs[1]))
	})
}
