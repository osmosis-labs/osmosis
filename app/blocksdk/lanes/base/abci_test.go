package base_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"cosmossdk.io/log"
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	signer_extraction "github.com/osmosis-labs/osmosis/v32/app/blocksdk/adapters/signer_extraction_adapter"
	"github.com/osmosis-labs/osmosis/v32/app/blocksdk/block"
	"github.com/osmosis-labs/osmosis/v32/app/blocksdk/block/base"
	"github.com/osmosis-labs/osmosis/v32/app/blocksdk/block/mocks"
	"github.com/osmosis-labs/osmosis/v32/app/blocksdk/block/proposals"
	"github.com/osmosis-labs/osmosis/v32/app/blocksdk/block/utils"
	defaultlane "github.com/osmosis-labs/osmosis/v32/app/blocksdk/lanes/base"
	testutils "github.com/osmosis-labs/osmosis/v32/app/blocksdk/testutils"
)

func (s *BaseTestSuite) TestPrepareLane() {
	s.Run("should not build a proposal when amount configured to lane is too small", func() {
		// Create a basic transaction that should not in the proposal
		tx, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			0,
			1,
			0,
			1,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1)),
		)
		s.Require().NoError(err)

		expectedExecution := map[sdk.Tx]bool{
			tx: true,
		}
		lane := s.initLane(math.LegacyMustNewDecFromStr("0.5"), expectedExecution)
		s.Require().NoError(lane.Insert(s.ctx, tx))
		s.Require().Equal(1, lane.CountTx())

		txBz, err := s.encodingConfig.TxConfig.TxEncoder()(tx)
		s.Require().NoError(err)

		emptyProposal := proposals.NewProposal(
			log.NewNopLogger(),
			int64(len(txBz)),
			1,
		)

		finalProposal, err := lane.PrepareLane(s.ctx, emptyProposal, block.NoOpPrepareLanesHandler())
		s.Require().NoError(err)

		// Ensure the proposal is empty
		s.Require().Equal(0, len(finalProposal.Txs))
		s.Require().Equal(int64(0), finalProposal.Info.BlockSize)
		s.Require().Equal(uint64(0), finalProposal.Info.GasLimit)
		s.Require().Equal(0, lane.CountTx())
		s.Require().False(lane.Contains(tx))
	})

	s.Run("should not build a proposal when gas configured to lane is too small", func() {
		// Create a basic transaction that should not in the proposal
		tx, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			0,
			1,
			0,
			10,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1)),
		)
		s.Require().NoError(err)

		expectedExecution := map[sdk.Tx]bool{
			tx: true,
		}
		lane := s.initLane(math.LegacyMustNewDecFromStr("0.5"), expectedExecution)

		// Insert the transaction into the lane
		s.Require().NoError(lane.Insert(s.ctx, tx))
		s.Require().Equal(1, lane.CountTx())

		txBz, err := s.encodingConfig.TxConfig.TxEncoder()(tx)
		s.Require().NoError(err)

		limit := proposals.LaneLimits{
			MaxTxBytes:  int64(len(txBz)) * 10,
			MaxGasLimit: 10,
		}
		emptyProposal := proposals.NewProposal(
			log.NewNopLogger(),
			limit.MaxTxBytes,
			limit.MaxGasLimit,
		)

		finalProposal, err := lane.PrepareLane(s.ctx, emptyProposal, block.NoOpPrepareLanesHandler())
		s.Require().NoError(err)

		// Ensure the proposal is empty
		s.Require().Equal(0, len(finalProposal.Txs))
		s.Require().Equal(int64(0), finalProposal.Info.BlockSize)
		s.Require().Equal(uint64(0), finalProposal.Info.GasLimit)
		s.Require().Equal(0, lane.CountTx())
		s.Require().False(lane.Contains(tx))
	})

	s.Run("should not build a proposal when gas configured to lane is too small p2", func() {
		// Create a basic transaction that should not in the proposal
		tx, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			0,
			1,
			0,
			10,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1)),
		)
		s.Require().NoError(err)

		expectedExecution := map[sdk.Tx]bool{
			tx: true,
		}
		lane := s.initLane(math.LegacyMustNewDecFromStr("0.5"), expectedExecution)

		// Insert the transaction into the lane
		s.Require().NoError(lane.Insert(s.ctx, tx))

		txBz, err := s.encodingConfig.TxConfig.TxEncoder()(tx)
		s.Require().NoError(err)

		// Create a proposal
		limit := proposals.LaneLimits{
			MaxTxBytes:  int64(len(txBz)) * 10, // have enough space for 10 of these txs
			MaxGasLimit: 10,
		}
		emptyProposal := proposals.NewProposal(
			log.NewNopLogger(),
			limit.MaxTxBytes,
			limit.MaxGasLimit,
		)

		finalProposal, err := lane.PrepareLane(s.ctx, emptyProposal, block.NoOpPrepareLanesHandler())
		s.Require().NoError(err)

		// Ensure the proposal is empty
		s.Require().Equal(0, len(finalProposal.Txs))
		s.Require().Equal(int64(0), finalProposal.Info.BlockSize)
		s.Require().Equal(uint64(0), finalProposal.Info.GasLimit)
		s.Require().Equal(0, lane.CountTx())
	})

	s.Run("should be able to build a proposal with a tx that just fits in", func() {
		// Create a basic transaction that should just fit in with the gas limit
		// and max size
		tx, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			0,
			1,
			0,
			10,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1)),
		)
		s.Require().NoError(err)

		expectedExecution := map[sdk.Tx]bool{
			tx: true,
		}
		lane := s.initLane(math.LegacyOneDec(), expectedExecution)

		s.Require().NoError(lane.Insert(s.ctx, tx))

		txBz, err := s.encodingConfig.TxConfig.TxEncoder()(tx)
		s.Require().NoError(err)

		limit := proposals.LaneLimits{
			MaxTxBytes:  int64(len(txBz)),
			MaxGasLimit: 10,
		}
		emptyProposal := proposals.NewProposal(
			log.NewNopLogger(),
			limit.MaxTxBytes,
			limit.MaxGasLimit,
		)

		finalProposal, err := lane.PrepareLane(s.ctx, emptyProposal, block.NoOpPrepareLanesHandler())
		s.Require().NoError(err)

		// Ensure the proposal is not empty and contains the transaction
		s.Require().Equal(1, len(finalProposal.Txs))
		s.Require().Equal(limit.MaxTxBytes, finalProposal.Info.BlockSize)
		s.Require().Equal(uint64(10), finalProposal.Info.GasLimit)
		s.Require().Equal(txBz, finalProposal.Txs[0])
	})

	s.Run("should not build a proposal with a that fails verify tx", func() {
		// Create a basic transaction that should not in the proposal
		tx, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			0,
			1,
			0,
			10,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1)),
		)
		s.Require().NoError(err)

		// We expect the transaction to fail verify tx
		expectedExecution := map[sdk.Tx]bool{
			tx: false,
		}
		lane := s.initLane(math.LegacyOneDec(), expectedExecution)

		s.Require().NoError(lane.Insert(s.ctx, tx))

		txBz, err := s.encodingConfig.TxConfig.TxEncoder()(tx)
		s.Require().NoError(err)

		emptyProposal := proposals.NewProposal(
			log.NewNopLogger(),
			int64(len(txBz)),
			10,
		)

		finalProposal, err := lane.PrepareLane(s.ctx, emptyProposal, block.NoOpPrepareLanesHandler())
		s.Require().NoError(err)

		// Ensure the proposal is empty
		s.Require().Equal(0, len(finalProposal.Txs))
		s.Require().Equal(int64(0), finalProposal.Info.BlockSize)
		s.Require().Equal(uint64(0), finalProposal.Info.GasLimit)

		// Ensure the transaction is removed from the lane
		s.Require().False(lane.Contains(tx))
		s.Require().Equal(0, lane.CountTx())
	})

	s.Run("should order transactions correctly in the proposal", func() {
		tx1, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			0,
			1,
			0,
			10,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(2)),
		)
		s.Require().NoError(err)

		tx2, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[1],
			0,
			1,
			0,
			10,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1)),
		)
		s.Require().NoError(err)

		expectedExecution := map[sdk.Tx]bool{
			tx1: true,
			tx2: true,
		}
		lane := s.initLane(math.LegacyOneDec(), expectedExecution)

		s.Require().NoError(lane.Insert(s.ctx, tx1))
		s.Require().NoError(lane.Insert(s.ctx, tx2))

		txBz1, err := s.encodingConfig.TxConfig.TxEncoder()(tx1)
		s.Require().NoError(err)

		txBz2, err := s.encodingConfig.TxConfig.TxEncoder()(tx2)
		s.Require().NoError(err)

		size := int64(len(txBz1)) + int64(len(txBz2))
		gasLimit := uint64(20)
		emptyProposal := proposals.NewProposal(
			log.NewNopLogger(),
			size,
			gasLimit,
		)

		finalProposal, err := lane.PrepareLane(s.ctx, emptyProposal, block.NoOpPrepareLanesHandler())
		s.Require().NoError(err)

		// Ensure the proposal is ordered correctly
		s.Require().Equal(2, len(finalProposal.Txs))
		s.Require().Equal(size, finalProposal.Info.BlockSize)
		s.Require().Equal(gasLimit, finalProposal.Info.GasLimit)
		s.Require().Equal([][]byte{txBz1, txBz2}, finalProposal.Txs)
	})

	s.Run("should order transactions correctly in the proposal (with different insertion)", func() {
		tx1, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[1],
			1,
			1,
			0,
			1,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1)),
		)
		s.Require().NoError(err)

		tx2, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[1],
			0,
			1,
			0,
			1,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(2)),
		)
		s.Require().NoError(err)

		expectedExecution := map[sdk.Tx]bool{
			tx1: true,
			tx2: true,
		}
		lane := s.initLane(math.LegacyOneDec(), expectedExecution)

		s.Require().NoError(lane.Insert(s.ctx, tx1))
		s.Require().NoError(lane.Insert(s.ctx, tx2))

		txBz1, err := s.encodingConfig.TxConfig.TxEncoder()(tx1)
		s.Require().NoError(err)

		txBz2, err := s.encodingConfig.TxConfig.TxEncoder()(tx2)
		s.Require().NoError(err)

		size := int64(len(txBz1)) + int64(len(txBz2))
		gasLimit := uint64(2)
		emptyProposal := proposals.NewProposal(
			log.NewNopLogger(),
			size,
			gasLimit,
		)

		finalProposal, err := lane.PrepareLane(s.ctx, emptyProposal, block.NoOpPrepareLanesHandler())
		s.Require().NoError(err)

		// Ensure the proposal is ordered correctly
		s.Require().Equal(2, len(finalProposal.Txs))
		s.Require().Equal(size, finalProposal.Info.BlockSize)
		s.Require().Equal(gasLimit, finalProposal.Info.GasLimit)
		s.Require().Equal([][]byte{txBz2, txBz1}, finalProposal.Txs)
	})

	s.Run("should include tx that fits in proposal when other does not", func() {
		// Create a basic transaction that should not in the proposal
		tx1, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			0,
			1,
			0,
			2,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1)),
		)
		s.Require().NoError(err)

		tx2, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[1],
			0,
			10, // This tx is too large to fit in the proposal
			0,
			1,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1)),
		)
		s.Require().NoError(err)

		// Create a lane with a max block space of 1 but a proposal that is smaller than the tx
		expectedExecution := map[sdk.Tx]bool{
			tx1: true,
			tx2: true,
		}
		lane := s.initLane(math.LegacyOneDec(), expectedExecution)

		// Insert the transaction into the lane
		s.Require().NoError(lane.Insert(s.ctx.WithPriority(10), tx1))
		s.Require().NoError(lane.Insert(s.ctx.WithPriority(5), tx2))

		txBz1, err := s.encodingConfig.TxConfig.TxEncoder()(tx1)
		s.Require().NoError(err)

		txBz2, err := s.encodingConfig.TxConfig.TxEncoder()(tx2)
		s.Require().NoError(err)

		size := int64(len(txBz1)) + int64(len(txBz2)) - 1
		gasLimit := uint64(3)
		emptyProposal := proposals.NewProposal(
			log.NewNopLogger(),
			size,
			gasLimit,
		)

		finalProposal, err := lane.PrepareLane(s.ctx, emptyProposal, block.NoOpPrepareLanesHandler())
		s.Require().NoError(err)

		// Ensure the proposal is ordered correctly
		s.Require().Equal(1, len(finalProposal.Txs))
		s.Require().Equal(int64(len(txBz1)), finalProposal.Info.BlockSize)
		s.Require().Equal(uint64(2), finalProposal.Info.GasLimit)
		s.Require().Equal([][]byte{txBz1}, finalProposal.Txs)
	})

	s.Run("should include tx that consumes all gas in proposal while other cannot", func() {
		// Create a basic transaction that should not in the proposal
		tx1, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			0,
			1,
			0,
			2,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1)),
		)
		s.Require().NoError(err)

		tx2, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[1],
			0,
			10, // This tx is too large to fit in the proposal
			0,
			1,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1)),
		)
		s.Require().NoError(err)

		// Create a lane with a max block space of 1 but a proposal that is smaller than the tx
		expectedExecution := map[sdk.Tx]bool{
			tx1: true,
			tx2: true,
		}
		lane := s.initLane(math.LegacyOneDec(), expectedExecution)

		// Insert the transaction into the lane
		s.Require().NoError(lane.Insert(s.ctx, tx1))
		s.Require().NoError(lane.Insert(s.ctx, tx2))

		txBz1, err := s.encodingConfig.TxConfig.TxEncoder()(tx1)
		s.Require().NoError(err)

		txBz2, err := s.encodingConfig.TxConfig.TxEncoder()(tx2)
		s.Require().NoError(err)

		size := int64(len(txBz1)) + int64(len(txBz2)) - 1
		gasLimit := uint64(1)
		emptyProposal := proposals.NewProposal(
			log.NewNopLogger(),
			size,
			gasLimit,
		)

		finalProposal, err := lane.PrepareLane(s.ctx, emptyProposal, block.NoOpPrepareLanesHandler())
		s.Require().NoError(err)

		// Ensure the proposal is ordered correctly
		s.Require().Equal(1, len(finalProposal.Txs))
		s.Require().Equal(int64(len(txBz2)), finalProposal.Info.BlockSize)
		s.Require().Equal(uint64(1), finalProposal.Info.GasLimit)
		s.Require().Equal([][]byte{txBz2}, finalProposal.Txs)
	})

	s.Run("should not attempt to include transaction already included in the proposal", func() {
		// Create a basic transaction that should not in the proposal
		tx, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			0,
			1,
			0,
			2,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1)),
		)
		s.Require().NoError(err)

		// Create a lane with a max block space of 1 but a proposal that is smaller than the tx
		expectedExecution := map[sdk.Tx]bool{
			tx: true,
		}
		lane := s.initLane(math.LegacyOneDec(), expectedExecution)

		// Insert the transaction into the lane
		s.Require().NoError(lane.Insert(s.ctx, tx))

		txBz, err := s.encodingConfig.TxConfig.TxEncoder()(tx)
		s.Require().NoError(err)

		emptyProposal := proposals.NewProposal(
			log.NewNopLogger(),
			int64(len(txBz))*10,
			1000000,
		)

		mockLane := mocks.NewLane(s.T())

		mockLane.On("Name").Return("test")
		mockLane.On("GetMaxBlockSpace").Return(math.LegacyOneDec())

		txWithInfo, err := lane.GetTxInfo(s.ctx, tx)
		s.Require().NoError(err)

		err = emptyProposal.UpdateProposal(mockLane, []utils.TxWithInfo{txWithInfo})
		s.Require().NoError(err)

		finalProposal, err := lane.PrepareLane(s.ctx, emptyProposal, block.NoOpPrepareLanesHandler())
		s.Require().NoError(err)

		// Ensure the proposal is ordered correctly
		s.Require().Equal(1, len(finalProposal.Txs))
		s.Require().Equal(int64(len(txBz)), finalProposal.Info.BlockSize)
		s.Require().Equal(uint64(2), finalProposal.Info.GasLimit)
		s.Require().Equal([][]byte{txBz}, finalProposal.Txs)
	})

	s.Run("should not attempt to include transaction that matches to a different lane", func() {
		// Create a basic transaction that should not in the proposal
		tx, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			0,
			1,
			0,
			2,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1)),
		)
		s.Require().NoError(err)

		mh := func(_ sdk.Context, _ sdk.Tx) bool {
			return true
		}

		// Create a lane with a max block space of 1 but a proposal that is smaller than the tx
		expectedExecution := map[sdk.Tx]bool{
			tx: true,
		}
		lane := s.initLaneWithMatchHandlers(math.LegacyOneDec(), expectedExecution, []base.MatchHandler{mh})

		// Insert the transaction into the lane
		s.Require().NoError(lane.Insert(s.ctx, tx))

		txBz, err := s.encodingConfig.TxConfig.TxEncoder()(tx)
		s.Require().NoError(err)

		emptyProposal := proposals.NewProposal(
			log.NewNopLogger(),
			int64(len(txBz))*10,
			1000000,
		)

		finalProposal, err := lane.PrepareLane(s.ctx, emptyProposal, block.NoOpPrepareLanesHandler())
		s.Require().NoError(err)
		s.Require().Len(finalProposal.Txs, 0)
	})
}

func (s *BaseTestSuite) initLane(
	maxBlockSpace math.LegacyDec,
	expectedExecution map[sdk.Tx]bool,
) *base.BaseLane {
	config := base.NewLaneConfig(
		log.NewNopLogger(),
		s.encodingConfig.TxConfig.TxEncoder(),
		s.encodingConfig.TxConfig.TxDecoder(),
		s.setUpAnteHandler(expectedExecution),
		signer_extraction.NewDefaultAdapter(),
		maxBlockSpace,
	)

	return defaultlane.NewDefaultLane(config, base.DefaultMatchHandler())
}

func (s *BaseTestSuite) initLaneWithMatchHandlers(
	maxBlockSpace math.LegacyDec,
	expectedExecution map[sdk.Tx]bool,
	matchHandlers []base.MatchHandler,
) *base.BaseLane {
	config := base.NewLaneConfig(
		log.NewNopLogger(),
		s.encodingConfig.TxConfig.TxEncoder(),
		s.encodingConfig.TxConfig.TxDecoder(),
		s.setUpAnteHandler(expectedExecution),
		signer_extraction.NewDefaultAdapter(),
		maxBlockSpace,
	)

	mh := base.NewMatchHandler(base.DefaultMatchHandler(), matchHandlers...)

	return defaultlane.NewDefaultLane(config, mh)
}

func (s *BaseTestSuite) setUpAnteHandler(expectedExecution map[sdk.Tx]bool) sdk.AnteHandler {
	txCache := make(map[string]bool)
	for tx, pass := range expectedExecution {
		bz, err := s.encodingConfig.TxConfig.TxEncoder()(tx)
		s.Require().NoError(err)

		hash := sha256.Sum256(bz)
		hashStr := hex.EncodeToString(hash[:])
		txCache[hashStr] = pass
	}

	anteHandler := func(ctx sdk.Context, tx sdk.Tx, _ bool) (newCtx sdk.Context, err error) {
		bz, err := s.encodingConfig.TxConfig.TxEncoder()(tx)
		s.Require().NoError(err)

		hash := sha256.Sum256(bz)
		hashStr := hex.EncodeToString(hash[:])

		pass, found := txCache[hashStr]
		if !found {
			return ctx, fmt.Errorf("tx not found")
		}

		if pass {
			return ctx, nil
		}

		return ctx, fmt.Errorf("tx failed")
	}

	return anteHandler
}
