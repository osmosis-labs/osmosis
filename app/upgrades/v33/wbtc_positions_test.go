package v33_test

import (
	"context"
	"errors"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/osmosis-labs/osmosis/osmomath"
	"github.com/osmosis-labs/osmosis/v32/app/apptesting"
	v33 "github.com/osmosis-labs/osmosis/v32/app/upgrades/v33"
	gammtypes "github.com/osmosis-labs/osmosis/v32/x/gamm/types"
)

// TestMigrateWBTCToAllBTCWithdrawsPositions checks that gamm liquidity and CL positions holding WBTC
// are withdrawn to a user before its account is migrated, so the user ends with allBTC and no WBTC,
// and that the positions of an account without a public key and of an account the bank refuses to
// send from are left alone. The orderbook step needs
// the deployed orderbook contract, so it is exercised on a mainnet fork instead.
func (s *UpgradeTestSuite) TestMigrateWBTCToAllBTCWithdrawsPositions() {
	transmuter, alloyed := s.prepareWBTCTransmuter()
	user, keyless := s.newUser(), apptesting.CreateRandomAccounts(1)[0]
	funds := sdk.NewCoins(sdk.NewInt64Coin(v33.WBTCDenom, 10_000_000), sdk.NewInt64Coin("uosmo", 10_000_000))
	s.FundAcc(user, funds)
	s.FundAcc(keyless, funds)
	creator := s.TestAccs[0]

	// A gamm pool shared with its creator, and one whose only LP is the user and whose share balance
	// is missing from the denom index, so the user is found only through the listed holders.
	shared := s.PrepareBalancerPoolWithCoins(sdk.NewInt64Coin(v33.WBTCDenom, 1_000_000), sdk.NewInt64Coin("uosmo", 1_000_000))
	s.sendShares(creator, user, shared, 2)
	sole := s.PrepareBalancerPoolWithCoins(sdk.NewInt64Coin(v33.WBTCDenom, 1_000_000), sdk.NewInt64Coin("uosmo", 1_000_000))
	s.sendShares(creator, user, sole, 1)
	soleShares := gammtypes.GetPoolShareDenom(sole)
	s.Require().NoError(s.App.BankKeeper.Balances.Indexes.Denom.Unreference(s.Ctx, collections.Join(user, soleShares), nil))

	clPool := s.PrepareCustomConcentratedPool(creator, v33.WBTCDenom, "uosmo", 1, osmomath.ZeroDec())
	positionCoins := sdk.NewCoins(sdk.NewInt64Coin(v33.WBTCDenom, 1_000_000), sdk.NewInt64Coin("uosmo", 1_000_000))
	userPosition, err := s.App.ConcentratedLiquidityKeeper.CreateFullRangePosition(s.Ctx, clPool.GetId(), user, positionCoins)
	s.Require().NoError(err)
	keylessPosition, err := s.App.ConcentratedLiquidityKeeper.CreateFullRangePosition(s.Ctx, clPool.GetId(), keyless, positionCoins)
	s.Require().NoError(err)

	// An account whose deposit would be refused, as for a frozen or recovery-locked account.
	locked := s.newUser()
	s.FundAcc(locked, funds)
	lockedPosition, err := s.App.ConcentratedLiquidityKeeper.CreateFullRangePosition(s.Ctx, clPool.GetId(), locked, positionCoins)
	s.Require().NoError(err)
	s.App.BankKeeper.AppendSendRestriction(func(_ context.Context, from, to sdk.AccAddress, _ sdk.Coins) (sdk.AccAddress, error) {
		if from.Equals(locked) {
			return nil, errors.New("locked")
		}
		return to, nil
	})

	migration := s.wbtcMigration(transmuter, alloyed, nil, nil)
	migration.LPShareHolders = []sdk.AccAddress{user}
	result, err := v33.MigrateWBTCToAllBTC(s.Ctx, &s.App.AppKeepers, migration)
	s.Require().NoError(err)

	// Two gamm exits and one CL withdrawal. The creator's half of the shared pool and the keyless
	// position belong to accounts without a public key, and the locked account cannot deposit, so
	// they are skipped.
	s.Require().Equal(v33.WBTCPositionsResult{Withdrawn: 3, Skipped: 3}, result.Positions)
	_, err = s.App.ConcentratedLiquidityKeeper.GetPosition(s.Ctx, lockedPosition.ID)
	s.Require().NoError(err)
	s.Require().True(s.App.BankKeeper.GetBalance(s.Ctx, locked, alloyed).IsZero())

	s.Require().True(s.App.BankKeeper.GetBalance(s.Ctx, user, v33.WBTCDenom).IsZero())
	s.Require().True(s.App.BankKeeper.GetBalance(s.Ctx, user, gammtypes.GetPoolShareDenom(shared)).IsZero())
	// The pool refuses a full exit, so the user keeps one share unit and the pool one unit of WBTC.
	s.Require().Equal(osmomath.OneInt(), s.App.BankKeeper.GetBalance(s.Ctx, user, soleShares).Amount)
	soleLiquidity, err := s.App.GAMMKeeper.GetTotalPoolLiquidity(s.Ctx, sole)
	s.Require().NoError(err)
	s.Require().Equal(osmomath.OneInt(), soleLiquidity.AmountOf(v33.WBTCDenom))
	_, err = s.App.ConcentratedLiquidityKeeper.GetPosition(s.Ctx, userPosition.ID)
	s.Require().Error(err)

	// The user's 10,000,000 WBTC, with the CL deposit returned less rounding, plus half of the shared
	// pool's WBTC and all but one unit of the sole pool's.
	received := s.App.BankKeeper.GetBalance(s.Ctx, user, alloyed).Amount
	full := osmomath.NewInt(10_000_000 + 500_000 + 999_999)
	s.Require().True(received.LTE(full) && received.GTE(full.SubRaw(10)), received.String())
	s.Require().Equal(result.Total, received)

	// The account without a public key keeps its position and WBTC.
	_, err = s.App.ConcentratedLiquidityKeeper.GetPosition(s.Ctx, keylessPosition.ID)
	s.Require().NoError(err)
	s.Require().True(s.App.BankKeeper.GetBalance(s.Ctx, keyless, alloyed).IsZero())
}

// TestMigrateWBTCToAllBTCNeverSigned checks that a listed account without a public key is migrated,
// and that an unlisted one is not.
func (s *UpgradeTestSuite) TestMigrateWBTCToAllBTCNeverSigned() {
	transmuter, alloyed := s.prepareWBTCTransmuter()
	accounts := apptesting.CreateRandomAccounts(2)
	listed, unlisted := accounts[0], accounts[1]
	for _, addr := range accounts {
		s.FundAcc(addr, sdk.NewCoins(sdk.NewInt64Coin(v33.WBTCDenom, 300)))
	}

	migration := s.wbtcMigration(transmuter, alloyed, nil, nil)
	migration.NeverSigned = []sdk.AccAddress{listed}
	result, err := v33.MigrateWBTCToAllBTC(s.Ctx, &s.App.AppKeepers, migration)
	s.Require().NoError(err)

	s.Require().Equal(1, result.Migrated)
	s.Require().Equal(osmomath.NewInt(300), s.App.BankKeeper.GetBalance(s.Ctx, listed, alloyed).Amount)
	s.Require().Equal(osmomath.NewInt(300), s.App.BankKeeper.GetBalance(s.Ctx, unlisted, v33.WBTCDenom).Amount)
}

// TestWBTCHolderLists checks that the embedded never-signed and LP share holder lists parse, have the
// expected length and list no address twice.
func (s *UpgradeTestSuite) TestWBTCHolderLists() {
	for name, tc := range map[string]struct {
		list string
		len  int
	}{
		"never signed":     {v33.WBTCNeverSignedHolders, 87},
		"LP share holders": {v33.WBTCLPShareHolders, 24},
	} {
		addrs, err := v33.ParseAddresses(tc.list)
		s.Require().NoError(err, name)
		s.Require().Len(addrs, tc.len, name)
		seen := map[string]bool{}
		for _, addr := range addrs {
			s.Require().False(seen[addr.String()], "%s: duplicate %s", name, addr)
			seen[addr.String()] = true
		}
	}
}

// sendShares sends 1/divisor of from's shares of poolID to to.
func (s *UpgradeTestSuite) sendShares(from, to sdk.AccAddress, poolID uint64, divisor int64) {
	shares := s.App.BankKeeper.GetBalance(s.Ctx, from, gammtypes.GetPoolShareDenom(poolID))
	shares.Amount = shares.Amount.QuoRaw(divisor)
	s.Require().NoError(s.App.BankKeeper.SendCoins(s.Ctx, from, to, sdk.NewCoins(shares)))
}
