// This file contains integration tests, using "true" messages.
// We expect tests for:
// * MsgCreatePool creating correct pool as expected
// * MsgStableSwapAdjustScalingFactors works as expected
package stableswap_test

import (
	"testing"

	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/suite"

	"github.com/osmosis-labs/osmosis/v32/app/apptesting"
	"github.com/osmosis-labs/osmosis/v32/x/gamm/pool-models/stableswap"
)

type TestSuite struct {
	apptesting.KeeperTestHelper
}

func TestTestSuite(t *testing.T) {
	suite.Run(t, new(TestSuite))
}

func (suite *TestSuite) SetupTest() {
	suite.Setup()
}

func (s *TestSuite) TestSetScalingFactors() {
	s.SetupTest()
	pk1 := ed25519.GenPrivKey().PubKey()
	addr1 := sdk.AccAddress(pk1.Address())
	pk2 := ed25519.GenPrivKey().PubKey()
	addr2 := sdk.AccAddress(pk2.Address())
	nextPoolId := s.App.GAMMKeeper.GetNextPoolId(s.Ctx)
	defaultCreatePoolMsg := *baseCreatePoolMsgGen(addr1)
	defaultCreatePoolMsg.ScalingFactorController = defaultCreatePoolMsg.Sender
	updatedScalingFactors := []uint64{2, 3}
	defaultAdjustSFMsg := stableswap.NewMsgStableSwapAdjustScalingFactors(defaultCreatePoolMsg.Sender, nextPoolId, updatedScalingFactors)
	unauthorizedAdjustSFMsg := stableswap.NewMsgStableSwapAdjustScalingFactors(addr2.String(), nextPoolId, updatedScalingFactors)

	tests := map[string]struct {
		createMsg  stableswap.MsgCreateStableswapPool
		setMsg     stableswap.MsgStableSwapAdjustScalingFactors
		expectPass bool
	}{
		"valid_msg":           {defaultCreatePoolMsg, defaultAdjustSFMsg, true},
		"unauthorized_sender": {defaultCreatePoolMsg, unauthorizedAdjustSFMsg, false},
	}

	for name, tc := range tests {
		s.Run(name, func() {
			s.SetupTest()
			sender := tc.createMsg.GetSigners()[0]
			s.FundAcc(sender, s.App.GAMMKeeper.GetParams(s.Ctx).PoolCreationFee)
			s.FundAcc(sender, tc.createMsg.InitialPoolLiquidity.Sort())
			_, err := s.RunMsg(&tc.createMsg)
			s.Require().NoError(err)

			_, err = s.RunMsg(&tc.setMsg)
			poolI, getErr := s.App.GAMMKeeper.GetPool(s.Ctx, nextPoolId)
			s.Require().NoError(getErr)
			pool, ok := poolI.(*stableswap.Pool)
			s.Require().True(ok)

			if tc.expectPass {
				s.Require().NoError(err)
				s.Require().Equal(tc.setMsg.ScalingFactors, pool.GetScalingFactors())
			} else {
				s.Require().Error(err)
				s.Require().Equal(tc.createMsg.ScalingFactors, pool.GetScalingFactors())
			}
		})
	}
}
