package swapstrategy_test

import (
	"github.com/osmosis-labs/osmosis/osmomath"
	"github.com/osmosis-labs/osmosis/osmoutils/osmoassert"
	"github.com/osmosis-labs/osmosis/v32/x/concentrated-liquidity/swapstrategy"
	"github.com/osmosis-labs/osmosis/v32/x/concentrated-liquidity/types"
)

var onePercentSpreadFactor = osmomath.NewDecWithPrec(1, 2)

func (suite *StrategyTestSuite) TestComputespreadRewardChargePerSwapStepOutGivenIn() {
	tests := map[string]struct {
		currentSqrtPrice         osmomath.Dec
		hasReachedTarget         bool
		amountIn                 osmomath.Dec
		amountSpecifiedRemaining osmomath.Dec
		spreadFactor             osmomath.Dec

		expectedspreadRewardCharge osmomath.Dec
		expectPanic                bool
	}{
		"reached target -> charge spread factor on amount in": {
			hasReachedTarget:         true,
			amountIn:                 osmomath.NewDec(100),
			amountSpecifiedRemaining: five,
			spreadFactor:             onePercentSpreadFactor,

			// amount in * spread factor / (1 - spread factor)
			expectedspreadRewardCharge: swapstrategy.ComputeSpreadRewardChargeFromAmountIn(osmomath.NewDec(100), onePercentSpreadFactor),
		},
		"did not reach target -> charge spread factor on the difference between amount remaining and amount in": {
			hasReachedTarget:         false,
			amountIn:                 five,
			amountSpecifiedRemaining: osmomath.NewDec(100),
			spreadFactor:             onePercentSpreadFactor,

			expectedspreadRewardCharge: osmomath.MustNewDecFromStr("95"),
		},
		"zero spread factor": {
			hasReachedTarget:           true,
			amountIn:                   five,
			amountSpecifiedRemaining:   osmomath.NewDec(100),
			spreadFactor:               osmomath.ZeroDec(),
			expectedspreadRewardCharge: osmomath.ZeroDec(),
		},
		"negative spread factor - panic": {
			hasReachedTarget:         false,
			amountIn:                 osmomath.NewDec(100),
			amountSpecifiedRemaining: five,
			spreadFactor:             osmomath.OneDec().Neg(),

			expectPanic: true,
		},
		"amount specified remaining < amount in leads to negative spread factor - panic": {
			hasReachedTarget:         false,
			amountIn:                 osmomath.NewDec(102),
			amountSpecifiedRemaining: osmomath.NewDec(101),
			spreadFactor:             onePercentSpreadFactor,

			// 101 - 102 = -1 -> panic
			expectPanic: true,
		},
	}

	for name, tc := range tests {
		suite.Run(name, func() {
			suite.SetupTest()

			osmoassert.ConditionalPanic(suite.T(), tc.expectPanic, func() {
				actualspreadRewardCharge := swapstrategy.ComputeSpreadRewardChargePerSwapStepOutGivenIn(tc.hasReachedTarget, tc.amountIn, tc.amountSpecifiedRemaining, tc.spreadFactor)

				suite.Require().Equal(tc.expectedspreadRewardCharge, actualspreadRewardCharge)
			})
		})
	}
}

// An exact-in swap step that ends inside the tick rounds amount in up to a whole unit. When that would exceed a
// fractional amount remaining, the step must charge a whole-unit amount in that is no more than the amount remaining
// and still covers the exact input for the price move, with the fraction left over charged as spread reward, so the
// pool's principal receives at least what the price move needs.
func (suite *StrategyTestSuite) TestComputeSwapStepOutGivenIn_InTickAmountInWithinRemaining() {
	tests := map[string]struct {
		zeroForOne       bool
		sqrtPriceCurrent osmomath.Dec
		sqrtPriceTarget  osmomath.Dec
		liquidity        osmomath.Dec
		amountRemaining  osmomath.Dec
	}{
		"zero for one": {
			zeroForOne:       true,
			sqrtPriceCurrent: osmomath.MustNewDecFromStr("0.00005277578"),
			sqrtPriceTarget:  osmomath.MustNewDecFromStr("0.00002638789"),
			liquidity:        osmomath.MustNewDecFromStr("81678.22"),
			amountRemaining:  osmomath.MustNewDecFromStr("16.3617343"),
		},
		"zero for one, less than one unit remaining": {
			zeroForOne:       true,
			sqrtPriceCurrent: osmomath.MustNewDecFromStr("0.00005277578"),
			sqrtPriceTarget:  osmomath.MustNewDecFromStr("0.00002638789"),
			liquidity:        osmomath.MustNewDecFromStr("81678.22"),
			amountRemaining:  osmomath.MustNewDecFromStr("0.9"),
		},
		"one for zero, less than one unit remaining": {
			zeroForOne:       false,
			sqrtPriceCurrent: osmomath.MustNewDecFromStr("57.07463"),
			sqrtPriceTarget:  osmomath.MustNewDecFromStr("114.14926"),
			liquidity:        osmomath.MustNewDecFromStr("6906420000000000000000"),
			amountRemaining:  osmomath.MustNewDecFromStr("0.9"),
		},
	}

	spreadFactor := osmomath.MustNewDecFromStr("0.0001")
	for name, tc := range tests {
		suite.Run(name, func() {
			suite.SetupTest()
			sqrtPriceCurrent := osmomath.BigDecFromDec(tc.sqrtPriceCurrent)
			sqrtPriceTarget := osmomath.BigDecFromDec(tc.sqrtPriceTarget)
			strategy := swapstrategy.New(tc.zeroForOne, sqrtPriceTarget, suite.App.GetKey(types.ModuleName), spreadFactor)

			sqrtPriceNext, amountIn, _, spreadRewardCharge := strategy.ComputeSwapWithinBucketOutGivenIn(sqrtPriceCurrent, sqrtPriceTarget, tc.liquidity, tc.amountRemaining)

			suite.Require().False(sqrtPriceNext.Equal(sqrtPriceTarget), "step must end inside the tick")
			suite.Require().True(amountIn.Equal(amountIn.TruncateDec()), "amount in %s must be a whole unit", amountIn)
			suite.Require().True(amountIn.LTE(tc.amountRemaining.TruncateDec()), "amount in %s exceeds whole amount remaining", amountIn)
			suite.Require().Equal(tc.amountRemaining.Sub(amountIn), spreadRewardCharge)

			// Exact input for the price move, rounded up at BigDec precision, must not exceed what was charged as amount in.
			liquidity := osmomath.BigDecFromDec(tc.liquidity)
			var exactAmountIn osmomath.BigDec
			if tc.zeroForOne {
				exactAmountIn = liquidity.MulRoundUp(sqrtPriceCurrent.Sub(sqrtPriceNext)).QuoRoundUp(sqrtPriceNext).QuoRoundUp(sqrtPriceCurrent)
			} else {
				exactAmountIn = liquidity.MulRoundUp(sqrtPriceNext.Sub(sqrtPriceCurrent))
			}
			suite.Require().True(exactAmountIn.LTE(osmomath.BigDecFromDec(amountIn)), "exact amount in %s exceeds charged %s", exactAmountIn, amountIn)
		})
	}
}
