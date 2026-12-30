package concentrated_liquidity_test

import (
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/osmosis-labs/osmosis/osmomath"
)

// TestReplacePoolDenomUnsafe checks replacing Token0 or Token1, and verifies that invalid,
// duplicate, or missing denom replacements return an error without modifying the pool.
func (s *KeeperTestSuite) TestReplacePoolDenomUnsafe() {
	s.SetupTest()
	pool := s.PrepareCustomConcentratedPool(s.TestAccs[0], "token0", "token1", 1, osmomath.ZeroDec())
	poolId := pool.GetId()
	token0, token1 := pool.GetToken0(), pool.GetToken1()

	for name, args := range map[string][2]string{
		"empty old denom":   {"", "newdenom"},
		"empty new denom":   {token0, ""},
		"same denom":        {token0, token0},
		"old denom missing": {"missing", "newdenom"},
		"new denom present": {token0, token1},
		"swap to token0":    {token1, token0},
	} {
		s.Require().Error(s.App.ConcentratedLiquidityKeeper.ReplacePoolDenomUnsafe(s.Ctx, poolId, args[0], args[1]), name)
	}
	s.Require().Error(s.App.ConcentratedLiquidityKeeper.ReplacePoolDenomUnsafe(s.Ctx, 999_999, token0, "newdenom"))

	unchanged, err := s.App.ConcentratedLiquidityKeeper.GetConcentratedPoolById(s.Ctx, poolId)
	s.Require().NoError(err)
	s.Require().Equal(token0, unchanged.GetToken0())
	s.Require().Equal(token1, unchanged.GetToken1())

	// Replace Token0.
	s.Require().NoError(s.App.ConcentratedLiquidityKeeper.ReplacePoolDenomUnsafe(s.Ctx, poolId, token0, "new0"))
	updated, err := s.App.ConcentratedLiquidityKeeper.GetConcentratedPoolById(s.Ctx, poolId)
	s.Require().NoError(err)
	s.Require().Equal("new0", updated.GetToken0())
	s.Require().Equal(token1, updated.GetToken1())

	// Replace Token1.
	s.Require().NoError(s.App.ConcentratedLiquidityKeeper.ReplacePoolDenomUnsafe(s.Ctx, poolId, token1, "new1"))
	updated, err = s.App.ConcentratedLiquidityKeeper.GetConcentratedPoolById(s.Ctx, poolId)
	s.Require().NoError(err)
	s.Require().Equal("new0", updated.GetToken0())
	s.Require().Equal("new1", updated.GetToken1())
	s.Require().Equal(pool.GetCurrentSqrtPrice(), updated.GetCurrentSqrtPrice())
	s.Require().Equal(pool.GetLiquidity(), updated.GetLiquidity())
}

// TestGetPositionIdsForPool checks that position IDs are returned in ascending order, isolated per
// pool, and bounded by maxPositions.
func (s *KeeperTestSuite) TestGetPositionIdsForPool() {
	s.SetupTest()
	pool := s.PrepareConcentratedPool()
	otherPool := s.PrepareConcentratedPool()
	poolId := pool.GetId()

	ids, err := s.App.ConcentratedLiquidityKeeper.GetPositionIdsForPool(s.Ctx, poolId, 10)
	s.Require().NoError(err)
	s.Require().Empty(ids)

	coins := sdk.NewCoins(sdk.NewInt64Coin(pool.GetToken0(), 1_000_000), sdk.NewInt64Coin(pool.GetToken1(), 1_000_000))
	expected := make([]uint64, 0, 3)
	for i := 0; i < 3; i++ {
		posID, _ := s.CreateFullRangePosition(pool, coins)
		expected = append(expected, posID)
	}
	// Position in another pool must not appear.
	s.CreateFullRangePosition(otherPool, sdk.NewCoins(sdk.NewInt64Coin(otherPool.GetToken0(), 1_000_000), sdk.NewInt64Coin(otherPool.GetToken1(), 1_000_000)))

	// Exact bound succeeds and returns IDs in ascending order.
	got, err := s.App.ConcentratedLiquidityKeeper.GetPositionIdsForPool(s.Ctx, poolId, len(expected))
	s.Require().NoError(err)
	s.Require().Equal(expected, got)
	for i := 1; i < len(got); i++ {
		s.Require().Less(got[i-1], got[i])
	}

	// Larger bound also succeeds.
	got, err = s.App.ConcentratedLiquidityKeeper.GetPositionIdsForPool(s.Ctx, poolId, 10)
	s.Require().NoError(err)
	s.Require().Equal(expected, got)

	// Tighter bound returns an error.
	_, err = s.App.ConcentratedLiquidityKeeper.GetPositionIdsForPool(s.Ctx, poolId, len(expected)-1)
	s.Require().ErrorContains(err, "more than 2 positions")
}
