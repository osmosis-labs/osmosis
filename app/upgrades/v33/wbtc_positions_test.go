package v33_test

import (
	"context"
	"encoding/json"
	"errors"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/osmosis-labs/osmosis/osmomath"
	"github.com/osmosis-labs/osmosis/v32/app/apptesting"
	v33 "github.com/osmosis-labs/osmosis/v32/app/upgrades/v33"
	"github.com/osmosis-labs/osmosis/v32/x/cosmwasmpool/model"
	cosmwasmpooltypes "github.com/osmosis-labs/osmosis/v32/x/cosmwasmpool/types"
	gammtypes "github.com/osmosis-labs/osmosis/v32/x/gamm/types"
	poolmanagertypes "github.com/osmosis-labs/osmosis/v32/x/poolmanager/types"
)

// TestMigrateWBTCToAllBTCWithdrawsPositions checks that gamm liquidity and CL positions holding WBTC
// are withdrawn to a user before its account is migrated, so the user ends with allBTC and no WBTC,
// and that the positions of an account without a public key and of an account the bank refuses to
// send from are left alone. The orderbook step is covered by
// TestMigrateWBTCToAllBTCKeepsClaimOfPartlyFilledOrder.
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

// TestMigrateWBTCToAllBTCKeepsClaimOfPartlyFilledOrder checks, on the orderbook code deployed on
// osmosis-1 (code 885), that the filled part of a WBTC ask is claimed and kept when the cancel of its
// remainder fails, and that the remainder stays open.
func (s *UpgradeTestSuite) TestMigrateWBTCToAllBTCKeepsClaimOfPartlyFilledOrder() {
	transmuter, alloyed := s.prepareWBTCTransmuter()
	user := s.newUser()
	s.FundAcc(user, sdk.NewCoins(sdk.NewInt64Coin(v33.WBTCDenom, 10_000)))
	pool := s.prepareDeployedOrderbook(v33.WBTCDenom, "uosmo")
	ob, poolID := pool.GetAddress(), pool.GetId()

	// An ask of 1,000 WBTC at price 1, about half filled by a swap.
	_, err := s.App.ContractKeeper.Execute(s.Ctx, ob, user,
		[]byte(`{"place_limit":{"tick_id":0,"order_direction":"ask","quantity":"1000"}}`),
		sdk.NewCoins(sdk.NewInt64Coin(v33.WBTCDenom, 1_000)))
	s.Require().NoError(err)
	taker := s.TestAccs[1]
	s.FundAcc(taker, sdk.NewCoins(sdk.NewInt64Coin("uosmo", 500)))
	_, err = s.App.PoolManagerKeeper.RouteExactAmountIn(s.Ctx, taker,
		[]poolmanagertypes.SwapAmountInRoute{{PoolId: poolID, TokenOutDenom: v33.WBTCDenom}},
		sdk.NewInt64Coin("uosmo", 500), osmomath.OneInt())
	s.Require().NoError(err)

	// The orderbook cannot refund WBTC to the user, so the cancel of the remainder fails while the
	// claim, paid in uosmo, goes through.
	s.App.BankKeeper.AppendSendRestriction(func(_ context.Context, from, to sdk.AccAddress, amt sdk.Coins) (sdk.AccAddress, error) {
		if from.Equals(ob) && to.Equals(user) && amt.AmountOf(v33.WBTCDenom).IsPositive() {
			return nil, errors.New("refund blocked")
		}
		return to, nil
	})

	migration := s.wbtcMigration(transmuter, alloyed, nil, nil)
	migration.Orderbooks = []uint64{poolID}
	result, err := v33.MigrateWBTCToAllBTC(s.Ctx, &s.App.AppKeepers, migration)
	s.Require().NoError(err)

	s.Require().Equal(v33.WBTCPositionsResult{Failed: 1}, result.Positions)
	claimed := s.App.BankKeeper.GetBalance(s.Ctx, user, "uosmo").Amount
	s.Require().True(claimed.IsPositive() && claimed.LT(osmomath.NewInt(1_000)), claimed.String())
	bz, err := s.App.WasmKeeper.QuerySmart(s.Ctx, ob, []byte(`{"orders_by_owner":{"owner":"`+user.String()+`"}}`))
	s.Require().NoError(err)
	var open struct {
		Orders []json.RawMessage `json:"orders"`
	}
	s.Require().NoError(json.Unmarshal(bz, &open))
	s.Require().Len(open.Orders, 1)
	// The WBTC outside the order is migrated.
	s.Require().Equal(osmomath.NewInt(9_000), s.App.BankKeeper.GetBalance(s.Ctx, user, alloyed).Amount)
}

// prepareDeployedOrderbook creates an orderbook pool from the orderbook code deployed on osmosis-1
// (code 885, checksum f131608e6a394543a5d2556fdb4ea48e047c3b6d02b925cb51500fd965f78c26) and returns
// the pool.
func (s *UpgradeTestSuite) prepareDeployedOrderbook(base, quote string) cosmwasmpooltypes.CosmWasmExtension {
	codeID := s.StoreCosmWasmPoolContractCodeCustomProject("sumtree_orderbook_885", "osmosis", "app/upgrades/v33/testdata")
	s.App.CosmwasmPoolKeeper.WhitelistCodeId(s.Ctx, codeID)
	creator := s.TestAccs[0]
	s.FundAcc(creator, apptesting.DefaultAcctFunds)
	msg, err := json.Marshal(apptesting.OrderbookInstantiateMsg{BaseDenom: base, QuoteDenom: quote})
	s.Require().NoError(err)
	poolID, err := s.App.PoolManagerKeeper.CreatePool(s.Ctx, model.NewMsgCreateCosmWasmPool(codeID, creator, msg))
	s.Require().NoError(err)
	pool, err := s.App.CosmwasmPoolKeeper.GetPoolById(s.Ctx, poolID)
	s.Require().NoError(err)
	return pool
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
