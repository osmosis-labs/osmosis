package mev_test

import (
	"crypto/rand"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	testutils "github.com/osmosis-labs/osmosis/v32/app/blocksdk/testutils"
	auctiontypes "github.com/osmosis-labs/osmosis/v32/x/auction/types"
)

func (s *MEVTestSuite) TestGetAuctionBidInfo() {
	s.Run("normal sdk tx returns nil bid info", func() {
		tx, err := testutils.CreateRandomTx(s.EncCfg.TxConfig, s.Accounts[0], 0, 2, 0, 0)
		s.Require().NoError(err)

		bidInfo, err := s.Config.GetAuctionBidInfo(tx)
		s.Require().NoError(err)
		s.Require().Nil(bidInfo)
	})

	s.Run("malformed multi-msg auction bid tx errors", func() {
		msgAuctionBid, err := testutils.CreateMsgAuctionBid(s.EncCfg.TxConfig, s.Accounts[0], sdk.NewInt64Coin("stake", 100), 0, 2)
		s.Require().NoError(err)

		msgs := append(testutils.CreateRandomMsgs(s.Accounts[0].Address, 2), msgAuctionBid)
		tx, err := testutils.CreateTx(s.EncCfg.TxConfig, s.Accounts[0], 0, 0, msgs)
		s.Require().NoError(err)

		bidInfo, err := s.Config.GetAuctionBidInfo(tx)
		s.Require().Error(err)
		s.Require().Nil(bidInfo)
	})

	s.Run("valid auction bid tx populates full BidInfo", func() {
		bid := sdk.NewCoin("stake", math.NewInt(100))
		bundledTxs := make([][]byte, 2)
		expectedSigners := make([]map[string]struct{}, 2)
		for i := range bundledTxs {
			acc := s.Accounts[i]
			txBz, err := testutils.CreateRandomTxBz(s.EncCfg.TxConfig, acc, 0, 1, uint64(i+5), 0)
			s.Require().NoError(err)
			bundledTxs[i] = txBz
			expectedSigners[i] = map[string]struct{}{acc.Address.String(): {}}
		}

		msg := auctiontypes.NewMsgAuctionBid(s.Accounts[0].Address, bid, bundledTxs)
		tx, err := testutils.CreateTx(s.EncCfg.TxConfig, s.Accounts[0], 0, 10, []sdk.Msg{msg})
		s.Require().NoError(err)

		bidInfo, err := s.Config.GetAuctionBidInfo(tx)
		s.Require().NoError(err)
		s.Require().NotNil(bidInfo)
		s.Require().Equal(s.Accounts[0].Address, bidInfo.Bidder)
		s.Require().Equal(bid, bidInfo.Bid)
		s.Require().Equal(bundledTxs, bidInfo.Transactions)
		s.Require().Equal(expectedSigners, bidInfo.Signers)
		s.Require().Equal(uint64(10), bidInfo.Timeout)
		s.Require().Equal([]uint64{5, 6}, bidInfo.TransactionTimeouts)
	})
}

func (s *MEVTestSuite) TestWrapBundleTransaction() {
	s.Run("normal sdk tx", func() {
		tx, err := testutils.CreateRandomTx(s.EncCfg.TxConfig, s.Accounts[0], 0, 1, 0, 0)
		s.Require().NoError(err)

		bz, err := s.EncCfg.TxConfig.TxEncoder()(tx)
		s.Require().NoError(err)

		wrappedTx, err := s.Config.WrapBundleTransaction(bz)
		s.Require().NoError(err)

		wrappedBz, err := s.EncCfg.TxConfig.TxEncoder()(wrappedTx)
		s.Require().NoError(err)
		s.Require().Equal(bz, wrappedBz)
	})

	s.Run("random bytes fail", func() {
		bz := make([]byte, 100)
		_, err := rand.Read(bz)
		s.Require().NoError(err)

		_, err = s.Config.WrapBundleTransaction(bz)
		s.Require().Error(err)
	})
}
