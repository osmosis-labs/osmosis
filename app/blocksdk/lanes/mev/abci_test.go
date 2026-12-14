package mev_test

import (
	log "cosmossdk.io/log"
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/osmosis-labs/osmosis/v32/app/blocksdk/block"
	"github.com/osmosis-labs/osmosis/v32/app/blocksdk/block/proposals"
	"github.com/osmosis-labs/osmosis/v32/app/blocksdk/block/utils"
	"github.com/osmosis-labs/osmosis/v32/app/blocksdk/lanes/mev"
	testutils "github.com/osmosis-labs/osmosis/v32/app/blocksdk/testutils"
)

func (s *MEVTestSuite) TestPrepareLane() {
	s.Ctx = s.Ctx.WithExecMode(sdk.ExecModePrepareProposal)

	s.Run("can prepare a lane with no txs in mempool", func() {
		lane := s.InitLane(math.LegacyOneDec(), nil, false)
		proposal := proposals.NewProposal(log.NewNopLogger(), 200, 100)

		proposal, err := lane.PrepareLane(s.Ctx, proposal, block.NoOpPrepareLanesHandler())
		s.Require().NoError(err)
		s.Require().Equal(0, len(proposal.Txs))
		s.Require().Equal(0, len(proposal.Info.TxsByLane))
		s.Require().Equal(int64(0), proposal.Info.BlockSize)
		s.Require().Equal(uint64(0), proposal.Info.GasLimit)
	})

	s.Run("can prepare a lane with a single bid tx in mempool", func() {
		bidTx, _, err := testutils.CreateAuctionTx(
			s.EncCfg.TxConfig,
			s.Accounts[0],
			sdk.NewCoin(s.GasTokenDenom, math.NewInt(100)),
			0,
			0,
			nil,
			100,
		)
		s.Require().NoError(err)
		size := s.getTxSize(bidTx)

		lane := s.InitLane(math.LegacyOneDec(), map[sdk.Tx]bool{bidTx: true}, false)
		s.Require().NoError(lane.Insert(s.Ctx, bidTx))

		proposal := proposals.NewProposal(log.NewNopLogger(), 200, 100)

		proposal, err = lane.PrepareLane(s.Ctx, proposal, block.NoOpPrepareLanesHandler())
		s.Require().NoError(err)
		s.Require().Equal(1, len(proposal.Txs))
		s.Require().Equal(1, len(proposal.Info.TxsByLane))
		s.Require().Equal(size, proposal.Info.BlockSize)
		s.Require().Equal(uint64(100), proposal.Info.GasLimit)

		expectedProposal := []sdk.Tx{bidTx}
		txBzs, err := utils.GetEncodedTxs(s.EncCfg.TxConfig.TxEncoder(), expectedProposal)
		s.Require().NoError(err)
		s.Require().Equal(txBzs[0], proposal.Txs[0])
	})

	s.Run("can prepare a lane with multiple bid txs where highest bid fails", func() {
		bidTx1, _, err := testutils.CreateAuctionTx(
			s.EncCfg.TxConfig,
			s.Accounts[0],
			sdk.NewCoin(s.GasTokenDenom, math.NewInt(100)),
			0,
			0,
			nil,
			100,
		)
		s.Require().NoError(err)

		bidTx2, _, err := testutils.CreateAuctionTx(
			s.EncCfg.TxConfig,
			s.Accounts[1],
			sdk.NewCoin(s.GasTokenDenom, math.NewInt(200)),
			0,
			0,
			nil,
			100,
		)
		s.Require().NoError(err)

		lane := s.InitLane(math.LegacyOneDec(), map[sdk.Tx]bool{bidTx1: true, bidTx2: false}, false)
		s.Require().NoError(lane.Insert(s.Ctx, bidTx1))
		s.Require().NoError(lane.Insert(s.Ctx, bidTx2))

		proposal := proposals.NewProposal(log.NewNopLogger(), 20000, 100000)

		proposal, err = lane.PrepareLane(s.Ctx, proposal, block.NoOpPrepareLanesHandler())
		s.Require().NoError(err)
		s.Require().Equal(1, len(proposal.Txs))
		s.Require().Equal(1, len(proposal.Info.TxsByLane))
		s.Require().Equal(s.getTxSize(bidTx1), proposal.Info.BlockSize)
		s.Require().Equal(uint64(100), proposal.Info.GasLimit)

		expectedProposal := []sdk.Tx{bidTx1}
		txBzs, err := utils.GetEncodedTxs(s.EncCfg.TxConfig.TxEncoder(), expectedProposal)
		s.Require().NoError(err)
		s.Require().Equal(txBzs[0], proposal.Txs[0])
	})

	s.Run("can prepare a lane with multiple bid txs where highest bid passes", func() {
		bidTx1, _, err := testutils.CreateAuctionTx(
			s.EncCfg.TxConfig,
			s.Accounts[0],
			sdk.NewCoin(s.GasTokenDenom, math.NewInt(100)),
			0,
			0,
			nil,
			100,
		)
		s.Require().NoError(err)

		bidTx2, _, err := testutils.CreateAuctionTx(
			s.EncCfg.TxConfig,
			s.Accounts[1],
			sdk.NewCoin(s.GasTokenDenom, math.NewInt(200)),
			0,
			0,
			nil,
			100,
		)
		s.Require().NoError(err)

		lane := s.InitLane(math.LegacyOneDec(), map[sdk.Tx]bool{bidTx1: false, bidTx2: true}, false)
		s.Require().NoError(lane.Insert(s.Ctx, bidTx1))
		s.Require().NoError(lane.Insert(s.Ctx, bidTx2))

		proposal := proposals.NewProposal(log.NewNopLogger(), 20000, 100000)

		proposal, err = lane.PrepareLane(s.Ctx, proposal, block.NoOpPrepareLanesHandler())
		s.Require().NoError(err)
		s.Require().Equal(1, len(proposal.Txs))
		s.Require().Equal(1, len(proposal.Info.TxsByLane))
		s.Require().Equal(s.getTxSize(bidTx2), proposal.Info.BlockSize)
		s.Require().Equal(uint64(100), proposal.Info.GasLimit)

		expectedProposal := []sdk.Tx{bidTx2}
		txBzs, err := utils.GetEncodedTxs(s.EncCfg.TxConfig.TxEncoder(), expectedProposal)
		s.Require().NoError(err)
		s.Require().Equal(txBzs[0], proposal.Txs[0])
	})

	s.Run("can build a proposal with bid tx that has a bundle", func() {
		bidTx, bundle, err := testutils.CreateAuctionTx(
			s.EncCfg.TxConfig,
			s.Accounts[0],
			sdk.NewCoin(s.GasTokenDenom, math.NewInt(100)),
			0,
			0,
			s.Accounts[0:2],
			100,
		)
		s.Require().NoError(err)

		lane := s.InitLane(math.LegacyOneDec(), map[sdk.Tx]bool{bidTx: true, bundle[0]: true, bundle[1]: true}, false)
		s.Require().NoError(lane.Insert(s.Ctx, bidTx))

		proposal := proposals.NewProposal(log.NewNopLogger(), 20000, 100000)

		proposal, err = lane.PrepareLane(s.Ctx, proposal, block.NoOpPrepareLanesHandler())
		s.Require().NoError(err)
		s.Require().Equal(3, len(proposal.Txs))
		s.Require().Equal(1, len(proposal.Info.TxsByLane))
		s.Require().Equal(uint64(3), proposal.Info.TxsByLane[lane.Name()])
		s.Require().Equal(s.getTxSize(bidTx)+s.getTxSize(bundle[0])+s.getTxSize(bundle[1]), proposal.Info.BlockSize)
		s.Require().Equal(uint64(100), proposal.Info.GasLimit)

		expectedProposal := []sdk.Tx{bidTx, bundle[0], bundle[1]}
		txBzs, err := utils.GetEncodedTxs(s.EncCfg.TxConfig.TxEncoder(), expectedProposal)
		s.Require().NoError(err)
		s.Require().Equal(txBzs, proposal.Txs)
	})

	s.Run("can reject a bid that is too large", func() {
		bidTx, bundle, err := testutils.CreateAuctionTx(
			s.EncCfg.TxConfig,
			s.Accounts[0],
			sdk.NewCoin(s.GasTokenDenom, math.NewInt(200)),
			0,
			0,
			s.Accounts[0:2],
			100,
		)
		s.Require().NoError(err)

		lane := s.InitLane(math.LegacyOneDec(), map[sdk.Tx]bool{bidTx: true, bundle[0]: true, bundle[1]: true}, false)
		s.Require().NoError(lane.Insert(s.Ctx, bidTx))

		proposal := proposals.NewProposal(log.NewNopLogger(), s.getTxSize(bidTx), 100000)

		proposal, err = lane.PrepareLane(s.Ctx, proposal, block.NoOpPrepareLanesHandler())
		s.Require().NoError(err)
		s.Require().Equal(0, len(proposal.Txs))
		s.Require().Equal(0, len(proposal.Info.TxsByLane))
		s.Require().Equal(int64(0), proposal.Info.BlockSize)
		s.Require().Equal(uint64(0), proposal.Info.GasLimit)
		s.Require().Equal(0, lane.CountTx())
	})

	s.Run("can reject a bid that is too gas intensive", func() {
		bidTx, _, err := testutils.CreateAuctionTx(
			s.EncCfg.TxConfig,
			s.Accounts[0],
			sdk.NewCoin(s.GasTokenDenom, math.NewInt(200)),
			0,
			0,
			nil,
			100,
		)
		s.Require().NoError(err)

		lane := s.InitLane(math.LegacyOneDec(), map[sdk.Tx]bool{bidTx: true}, false)
		s.Require().NoError(lane.Insert(s.Ctx, bidTx))

		proposal := proposals.NewProposal(log.NewNopLogger(), s.getTxSize(bidTx), 99)

		proposal, err = lane.PrepareLane(s.Ctx, proposal, block.NoOpPrepareLanesHandler())
		s.Require().NoError(err)
		s.Require().Equal(0, len(proposal.Txs))
		s.Require().Equal(0, len(proposal.Info.TxsByLane))
		s.Require().Equal(int64(0), proposal.Info.BlockSize)
		s.Require().Equal(uint64(0), proposal.Info.GasLimit)
		s.Require().Equal(0, lane.CountTx())
	})
}

func (s *MEVTestSuite) TestVerifyBidBasic() {
	lane := s.InitLane(math.LegacyOneDec(), nil, false)
	proposal := proposals.NewProposal(log.NewNopLogger(), 200, 100)
	limits := proposal.GetLaneLimits(lane.GetMaxBlockSpace())

	handler := mev.NewProposalHandler(lane.BaseLane, lane.Factory)

	s.Run("can verify a bid with no bundled txs", func() {
		bidTx, expectedBundle, err := testutils.CreateAuctionTx(
			s.EncCfg.TxConfig,
			s.Accounts[0],
			sdk.NewCoin(s.GasTokenDenom, math.NewInt(100)),
			0,
			0,
			nil,
			100,
		)
		s.Require().NoError(err)

		bundle, err := handler.VerifyBidBasic(s.Ctx, bidTx, proposal, limits)
		s.Require().NoError(err)
		s.compare(bundle, expectedBundle)
	})

	s.Run("can reject a tx that is not a bid", func() {
		tx, err := testutils.CreateRandomTx(
			s.EncCfg.TxConfig,
			s.Accounts[0],
			0,
			1,
			0,
			100,
		)
		s.Require().NoError(err)

		_, err = handler.VerifyBidBasic(s.Ctx, tx, proposal, limits)
		s.Require().Error(err)
	})

	s.Run("can reject a bundle that is too gas intensive", func() {
		bidTx, _, err := testutils.CreateAuctionTx(
			s.EncCfg.TxConfig,
			s.Accounts[0],
			sdk.NewCoin(s.GasTokenDenom, math.NewInt(100)),
			0,
			0,
			nil,
			101,
		)
		s.Require().NoError(err)

		_, err = handler.VerifyBidBasic(s.Ctx, bidTx, proposal, limits)
		s.Require().Error(err)
	})

	s.Run("can reject a bundle that is too large", func() {
		bidTx, _, err := testutils.CreateAuctionTx(
			s.EncCfg.TxConfig,
			s.Accounts[0],
			sdk.NewCoin(s.GasTokenDenom, math.NewInt(100)),
			0,
			0,
			s.Accounts[0:2],
			100,
		)
		s.Require().NoError(err)

		size := s.getTxSize(bidTx)
		proposal := proposals.NewProposal(log.NewNopLogger(), size-1, 100)
		limits := proposal.GetLaneLimits(lane.GetMaxBlockSpace())

		_, err = handler.VerifyBidBasic(s.Ctx, bidTx, proposal, limits)
		s.Require().Error(err)
	})

	s.Run("can reject a bundle with malformed txs", func() {
		bidMsg, err := testutils.CreateMsgAuctionBid(
			s.EncCfg.TxConfig,
			s.Accounts[0],
			sdk.NewCoin(s.GasTokenDenom, math.NewInt(100)),
			0,
			3,
		)
		s.Require().NoError(err)

		bidMsg.Transactions[2] = []byte("invalid")

		bidTx, err := testutils.CreateTx(
			s.EncCfg.TxConfig,
			s.Accounts[0],
			0,
			0,
			[]sdk.Msg{bidMsg},
		)
		s.Require().NoError(err)

		_, err = handler.VerifyBidBasic(s.Ctx, bidTx, proposal, limits)
		s.Require().Error(err)
	})
}

func (s *MEVTestSuite) TestVerifyBidTx() {
	s.Run("can verify a valid bid", func() {
		bidTx, bundle, err := testutils.CreateAuctionTx(
			s.EncCfg.TxConfig,
			s.Accounts[0],
			sdk.NewCoin(s.GasTokenDenom, math.NewInt(100)),
			0,
			0,
			nil,
			100,
		)
		s.Require().NoError(err)

		lane := s.InitLane(math.LegacyOneDec(), map[sdk.Tx]bool{bidTx: true}, false)

		handler := mev.NewProposalHandler(lane.BaseLane, lane.Factory)
		s.Require().NoError(handler.VerifyBidTx(s.Ctx, bidTx, bundle))
	})

	s.Run("can reject a bid transaction", func() {
		bidTx, bundle, err := testutils.CreateAuctionTx(
			s.EncCfg.TxConfig,
			s.Accounts[0],
			sdk.NewCoin(s.GasTokenDenom, math.NewInt(100)),
			0,
			0,
			nil,
			100,
		)
		s.Require().NoError(err)

		lane := s.InitLane(math.LegacyOneDec(), map[sdk.Tx]bool{bidTx: false}, false)

		handler := mev.NewProposalHandler(lane.BaseLane, lane.Factory)
		s.Require().Error(handler.VerifyBidTx(s.Ctx, bidTx, bundle))
	})

	s.Run("can reject a bid transaction with a bad bundle", func() {
		bidTx, bundle, err := testutils.CreateAuctionTx(
			s.EncCfg.TxConfig,
			s.Accounts[0],
			sdk.NewCoin(s.GasTokenDenom, math.NewInt(100)),
			0,
			0,
			s.Accounts[0:2],
			100,
		)
		s.Require().NoError(err)

		lane := s.InitLane(math.LegacyOneDec(), map[sdk.Tx]bool{bidTx: true, bundle[0]: true, bundle[1]: false}, false)

		handler := mev.NewProposalHandler(lane.BaseLane, lane.Factory)
		s.Require().Error(handler.VerifyBidTx(s.Ctx, bidTx, bundle))
	})

	s.Run("can reject a bid transaction with a bundle that has another bid tx", func() {
		bidTx, bundle, err := testutils.CreateAuctionTx(
			s.EncCfg.TxConfig,
			s.Accounts[0],
			sdk.NewCoin(s.GasTokenDenom, math.NewInt(100)),
			0,
			0,
			s.Accounts[0:2],
			100,
		)
		s.Require().NoError(err)

		otherBidTx, _, err := testutils.CreateAuctionTx(
			s.EncCfg.TxConfig,
			s.Accounts[0],
			sdk.NewCoin(s.GasTokenDenom, math.NewInt(100)),
			0,
			0,
			nil,
			100,
		)
		s.Require().NoError(err)
		bundle = append(bundle, otherBidTx)

		lane := s.InitLane(math.LegacyOneDec(), map[sdk.Tx]bool{bidTx: true, bundle[0]: true, bundle[1]: true, otherBidTx: true}, false)

		handler := mev.NewProposalHandler(lane.BaseLane, lane.Factory)
		s.Require().Error(handler.VerifyBidTx(s.Ctx, bidTx, bundle))
	})
}
