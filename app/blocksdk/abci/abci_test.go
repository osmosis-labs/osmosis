package abci_test

import (
	"math/rand"
	"testing"

	"cosmossdk.io/log"
	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	cometabci "github.com/cometbft/cometbft/abci/types"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/suite"

	"github.com/osmosis-labs/osmosis/v32/app/blocksdk/abci"
	"github.com/osmosis-labs/osmosis/v32/app/blocksdk/block"
	"github.com/osmosis-labs/osmosis/v32/app/blocksdk/testutils"
)

type ProposalsTestSuite struct {
	suite.Suite
	ctx sdk.Context
	key *storetypes.KVStoreKey

	encodingConfig testutils.EncodingConfig
	random         *rand.Rand
	accounts       []testutils.Account
	gasTokenDenom  string
}

func TestProposalsTestSuite(t *testing.T) {
	suite.Run(t, new(ProposalsTestSuite))
}

func (s *ProposalsTestSuite) SetupTest() {
	// Set up basic TX encoding config.
	s.encodingConfig = testutils.CreateTestEncodingConfig()

	// Create a few random accounts
	s.random = rand.New(rand.NewSource(1))
	s.accounts = testutils.RandomAccounts(s.random, 5)
	s.gasTokenDenom = "stake"

	s.key = storetypes.NewKVStoreKey("test")
	testCtx := testutil.DefaultContextWithDB(s.T(), s.key, storetypes.NewTransientStoreKey("transient_test"))
	s.ctx = testCtx.Ctx.WithIsCheckTx(true)
	s.ctx = s.ctx.WithBlockHeight(1)
}

func (s *ProposalsTestSuite) SetupSubTest() {
	s.setBlockParams(1000000000000, 1000000000000)
}

func (s *ProposalsTestSuite) TestPrepareProposal() {
	s.Run("can prepare a proposal with no transactions", func() {
		// Set up the default lane with no transactions
		defaultLane := s.setUpStandardLane(math.LegacyMustNewDecFromStr("1"), nil)

		proposalHandler := s.setUpProposalHandlers([]block.Lane{defaultLane}).PrepareProposalHandler()

		maxTxBytes := s.ctx.ConsensusParams().Block.MaxBytes
		resp, err := proposalHandler(s.ctx, &cometabci.RequestPrepareProposal{Height: 2, MaxTxBytes: maxTxBytes})
		s.Require().NoError(err)
		s.Require().NotNil(resp)
		s.Require().Equal(0, len(resp.Txs))
	})

	s.Run("can build a proposal with a single tx from the lane", func() {
		// Create a random transaction that will be inserted into the default lane
		tx, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			0,
			1,
			0,
			1,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1000000)),
		)
		s.Require().NoError(err)

		// Set up the default lane
		defaultLane := s.setUpStandardLane(math.LegacyMustNewDecFromStr("1"), map[sdk.Tx]bool{tx: true})
		s.Require().NoError(defaultLane.Insert(sdk.Context{}, tx))

		proposalHandler := s.setUpProposalHandlers([]block.Lane{defaultLane}).PrepareProposalHandler()

		maxTxBytes := s.ctx.ConsensusParams().Block.MaxBytes
		resp, err := proposalHandler(s.ctx, &cometabci.RequestPrepareProposal{Height: 2, MaxTxBytes: maxTxBytes})
		s.Require().NotNil(resp)
		s.Require().NoError(err)

		proposal := s.getTxBytes(tx)
		s.Require().Equal(1, len(resp.Txs))
		s.Require().Equal(proposal, resp.Txs)
	})

	s.Run("can build a proposal with multiple txs from the default lane", func() {
		// Create a random transaction that will be inserted into the default lane
		tx1, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			1,
			1,
			0,
			1,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1000000)),
		)
		s.Require().NoError(err)

		// Create a second random transaction that will be inserted into the default lane
		tx2, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			0,
			1,
			0,
			1,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(200000000)),
		)
		s.Require().NoError(err)

		// Set up the default lane with both transactions passing
		defaultLane := s.setUpStandardLane(math.LegacyMustNewDecFromStr("1"), map[sdk.Tx]bool{tx1: true, tx2: true})
		s.Require().NoError(defaultLane.Insert(sdk.Context{}, tx1))
		s.Require().NoError(defaultLane.Insert(sdk.Context{}, tx2))

		proposalHandler := s.setUpProposalHandlers([]block.Lane{defaultLane}).PrepareProposalHandler()

		maxTxBytes := s.ctx.ConsensusParams().Block.MaxBytes
		resp, err := proposalHandler(s.ctx, &cometabci.RequestPrepareProposal{Height: 2, MaxTxBytes: maxTxBytes})
		s.Require().NotNil(resp)
		s.Require().NoError(err)

		proposal := s.getTxBytes(tx2, tx1)
		s.Require().Equal(2, len(resp.Txs))
		s.Require().Equal(proposal, resp.Txs)
	})

	s.Run("can build a proposal with single tx with other that fails", func() {
		// Create a random transaction that will be inserted into the default lane
		tx1, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			0,
			1,
			0,
			1,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1000000)),
		)
		s.Require().NoError(err)

		// Create a second random transaction that will be inserted into the default lane
		tx2, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[1],
			1,
			1,
			0,
			1,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(200000000)),
		)
		s.Require().NoError(err)

		// Set up the default lane with both transactions passing
		defaultLane := s.setUpStandardLane(math.LegacyMustNewDecFromStr("1"), map[sdk.Tx]bool{tx1: true, tx2: false})
		s.Require().NoError(defaultLane.Insert(sdk.Context{}, tx1))
		s.Require().NoError(defaultLane.Insert(sdk.Context{}, tx2))

		proposalHandler := s.setUpProposalHandlers([]block.Lane{defaultLane}).PrepareProposalHandler()

		maxTxBytes := s.ctx.ConsensusParams().Block.MaxBytes
		resp, err := proposalHandler(s.ctx, &cometabci.RequestPrepareProposal{Height: 2, MaxTxBytes: maxTxBytes})
		s.Require().NotNil(resp)
		s.Require().NoError(err)

		proposal := s.getTxBytes(tx1)
		s.Require().Equal(1, len(resp.Txs))
		s.Require().Equal(proposal, resp.Txs)
	})

	s.Run("can build a proposal an empty proposal with multiple lanes", func() {
		mevLane := s.setUpTOBLane(math.LegacyMustNewDecFromStr("0.5"), nil)
		defaultLane := s.setUpStandardLane(math.LegacyMustNewDecFromStr("0.5"), nil)

		proposalHandler := s.setUpProposalHandlers([]block.Lane{mevLane, defaultLane}).PrepareProposalHandler()

		maxTxBytes := s.ctx.ConsensusParams().Block.MaxBytes
		resp, err := proposalHandler(s.ctx, &cometabci.RequestPrepareProposal{Height: 2, MaxTxBytes: maxTxBytes})
		s.Require().NoError(err)
		s.Require().NotNil(resp)
		s.Require().Equal(0, len(resp.Txs))
	})

	s.Run("can build a proposal with transactions from a single lane given multiple lanes", func() {
		// Create a bid tx that includes a single bundled tx
		tx, bundleTxs, err := testutils.CreateAuctionTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1000000)),
			0,
			0,
			s.accounts[0:1],
			100,
		)
		s.Require().NoError(err)

		// Set up the TOB lane with the bid tx and the bundled tx
		mevLane := s.setUpTOBLane(math.LegacyMustNewDecFromStr("0.5"), map[sdk.Tx]bool{
			tx:           true,
			bundleTxs[0]: true,
		})
		s.Require().NoError(mevLane.Insert(sdk.Context{}, tx))

		defaultLane := s.setUpStandardLane(math.LegacyMustNewDecFromStr("0.5"), nil)

		proposalHandler := s.setUpProposalHandlers([]block.Lane{mevLane, defaultLane}).PrepareProposalHandler()

		maxTxBytes := s.ctx.ConsensusParams().Block.MaxBytes
		resp, err := proposalHandler(s.ctx, &cometabci.RequestPrepareProposal{Height: 2, MaxTxBytes: maxTxBytes})
		s.Require().NoError(err)
		s.Require().NotNil(resp)

		proposal := s.getTxBytes(tx, bundleTxs[0])
		s.Require().Equal(2, len(resp.Txs))
		s.Require().Equal(proposal, resp.Txs)
	})

	s.Run("can ignore txs that are already included in a proposal", func() {
		// Create a bid tx that includes a single bundled tx
		tx, bundleTxs, err := testutils.CreateAuctionTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1000000)),
			0,
			0,
			s.accounts[0:1],
			100,
		)
		s.Require().NoError(err)

		// Set up the TOB lane with the bid tx and the bundled tx
		mevLane := s.setUpTOBLane(math.LegacyMustNewDecFromStr("0.5"), map[sdk.Tx]bool{
			tx:           true,
			bundleTxs[0]: true,
		})
		s.Require().NoError(mevLane.Insert(sdk.Context{}, tx))

		// Set up the default lane with the bid tx and the bundled tx
		defaultLane := s.setUpStandardLane(math.LegacyMustNewDecFromStr("0.5"), map[sdk.Tx]bool{
			tx:           true,
			bundleTxs[0]: true,
		})
		s.Require().NoError(defaultLane.Insert(sdk.Context{}, tx))
		s.Require().NoError(defaultLane.Insert(sdk.Context{}, bundleTxs[0]))

		proposalHandler := s.setUpProposalHandlers([]block.Lane{mevLane, defaultLane}).PrepareProposalHandler()

		maxTxBytes := s.ctx.ConsensusParams().Block.MaxBytes
		resp, err := proposalHandler(s.ctx, &cometabci.RequestPrepareProposal{Height: 2, MaxTxBytes: maxTxBytes})
		s.Require().NoError(err)
		s.Require().NotNil(resp)

		proposal := s.getTxBytes(tx, bundleTxs[0])
		s.Require().Equal(2, len(resp.Txs))
		s.Require().Equal(proposal, resp.Txs)
	})

	s.Run("can build a proposal where first lane has failing tx and second lane has a valid tx", func() {
		// Create a bid tx that includes a single bundled tx
		tx, bundleTxs, err := testutils.CreateAuctionTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1000000)),
			0,
			0,
			s.accounts[0:1],
			100,
		)
		s.Require().NoError(err)

		// Set up the TOB lane with the bid tx and the bundled tx
		mevLane := s.setUpTOBLane(math.LegacyMustNewDecFromStr("0.5"), map[sdk.Tx]bool{
			tx:           false,
			bundleTxs[0]: true,
		})
		s.Require().NoError(mevLane.Insert(sdk.Context{}, tx))

		// Set up the default lane with the bid tx and the bundled tx
		defaultLane := s.setUpStandardLane(math.LegacyMustNewDecFromStr("0"), map[sdk.Tx]bool{
			// Even though this passes it should not include it in the proposal because it is in the ignore list
			tx:           true,
			bundleTxs[0]: true,
		})
		s.Require().NoError(defaultLane.Insert(sdk.Context{}, tx))
		s.Require().NoError(defaultLane.Insert(sdk.Context{}, bundleTxs[0]))

		proposalHandler := s.setUpProposalHandlers([]block.Lane{mevLane, defaultLane}).PrepareProposalHandler()

		maxTxBytes := s.ctx.ConsensusParams().Block.MaxBytes
		resp, err := proposalHandler(s.ctx, &cometabci.RequestPrepareProposal{Height: 2, MaxTxBytes: maxTxBytes})
		s.Require().NoError(err)
		s.Require().NotNil(resp)

		proposal := s.getTxBytes(bundleTxs[0])
		s.Require().Equal(1, len(resp.Txs))
		s.Require().Equal(proposal, resp.Txs)
	})

	s.Run("can build a proposal with single tx from middle lane", func() {
		mevLane := s.setUpTOBLane(math.LegacyMustNewDecFromStr("0.25"), nil)

		middleTx, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			0,
			1,
			0,
			1,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1000000)),
		)
		s.Require().NoError(err)

		defaultLane := s.setUpStandardLane(math.LegacyMustNewDecFromStr("0.0"), map[sdk.Tx]bool{
			middleTx: true,
		})
		s.Require().NoError(defaultLane.Insert(sdk.Context{}, middleTx))

		middleLane := s.setUpCustomMatchHandlerLane(
			math.LegacyMustNewDecFromStr("0.25"),
			map[sdk.Tx]bool{middleTx: true},
			func(_ sdk.Context, tx sdk.Tx) bool { return tx == middleTx },
			"middle",
		)
		s.Require().NoError(middleLane.Insert(sdk.Context{}, middleTx))

		proposalHandler := s.setUpProposalHandlers([]block.Lane{mevLane, middleLane, defaultLane}).PrepareProposalHandler()

		proposal := s.getTxBytes(middleTx)

		maxTxBytes := s.ctx.ConsensusParams().Block.MaxBytes
		resp, err := proposalHandler(s.ctx, &cometabci.RequestPrepareProposal{Height: 2, MaxTxBytes: maxTxBytes})
		s.Require().NoError(err)
		s.Require().NotNil(resp)

		s.Require().Equal(1, len(resp.Txs))
		s.Require().Equal(proposal, resp.Txs)
	})

	s.Run("transaction from every lane", func() {
		// Create a bid tx that includes a single bundled tx
		tx, bundleTxs, err := testutils.CreateAuctionTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1000000)),
			0,
			0,
			s.accounts[0:4],
			100,
		)
		s.Require().NoError(err)

		// Create a normal tx
		normalTx, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[1],
			0,
			0,
			0,
			1,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1000000)),
		)
		s.Require().NoError(err)

		// Create a middle-lane tx
		middleTx, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[2],
			0,
			1,
			0,
			1,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1000000)),
		)
		s.Require().NoError(err)

		mevLane := s.setUpTOBLane(math.LegacyMustNewDecFromStr("0.25"), map[sdk.Tx]bool{
			tx:           true,
			bundleTxs[0]: true,
			bundleTxs[1]: true,
			bundleTxs[2]: true,
			bundleTxs[3]: true,
		})
		s.Require().NoError(mevLane.Insert(sdk.Context{}, tx))

		defaultLane := s.setUpStandardLane(math.LegacyMustNewDecFromStr("0.0"), map[sdk.Tx]bool{
			normalTx: true,
		})
		s.Require().NoError(defaultLane.Insert(sdk.Context{}, normalTx))

		middleLane := s.setUpCustomMatchHandlerLane(
			math.LegacyMustNewDecFromStr("0.25"),
			map[sdk.Tx]bool{middleTx: true},
			func(_ sdk.Context, tx sdk.Tx) bool { return tx == middleTx },
			"middle",
		)
		s.Require().NoError(middleLane.Insert(sdk.Context{}, middleTx))

		proposalHandler := s.setUpProposalHandlers([]block.Lane{mevLane, middleLane, defaultLane}).PrepareProposalHandler()
		proposal := s.getTxBytes(tx, bundleTxs[0], bundleTxs[1], bundleTxs[2], bundleTxs[3], middleTx, normalTx)

		maxTxBytes := s.ctx.ConsensusParams().Block.MaxBytes
		resp, err := proposalHandler(s.ctx, &cometabci.RequestPrepareProposal{Height: 2, MaxTxBytes: maxTxBytes})
		s.Require().NoError(err)
		s.Require().NotNil(resp)

		s.Require().Equal(7, len(resp.Txs))
		s.Require().Equal(proposal, resp.Txs)
	})

	s.Run("can build a proposal where first lane does not have enough gas but second lane does", func() {
		// set up the gas block limit for the proposal
		s.setBlockParams(100, 1000000000)

		// Create a bid tx that includes a single bundled tx
		tx, bundleTxs, err := testutils.CreateAuctionTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1000000)),
			0,
			0,
			s.accounts[0:1],
			51,
		)
		s.Require().NoError(err)

		// Set up the TOB lane with the bid tx and the bundled tx
		mevLane := s.setUpTOBLane(math.LegacyMustNewDecFromStr("0.5"), map[sdk.Tx]bool{
			tx:           true,
			bundleTxs[0]: true,
		})
		s.Require().NoError(mevLane.Insert(sdk.Context{}, tx))

		// create a random tx to be included in the default lane
		normalTx, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[1],
			0,
			0,
			0,
			100, // This should consume all of the block limit
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1000000)),
		)
		s.Require().NoError(err)

		defaultLane := s.setUpStandardLane(math.LegacyMustNewDecFromStr("0.0"), map[sdk.Tx]bool{
			normalTx: true,
		})
		s.Require().NoError(defaultLane.Insert(sdk.Context{}, normalTx))

		proposalHandler := s.setUpProposalHandlers([]block.Lane{mevLane, defaultLane}).PrepareProposalHandler()
		proposal := s.getTxBytes(tx, bundleTxs[0], normalTx)

		// Should be theoretically sufficient to fit the bid tx and the bundled tx + normal tx
		maxTxBytes := s.ctx.ConsensusParams().Block.MaxBytes
		resp, err := proposalHandler(s.ctx, &cometabci.RequestPrepareProposal{Height: 2, MaxTxBytes: maxTxBytes})
		s.Require().NoError(err)
		s.Require().NotNil(resp)

		s.Require().Equal(1, len(resp.Txs))
		s.Require().Equal(proposal[2:], resp.Txs)
	})
}

func (s *ProposalsTestSuite) TestPrepareProposalEdgeCases() {
	s.Run("can build a proposal if a lane panics first", func() {
		panicLane := s.setUpPanicLane("panik", math.LegacyMustNewDecFromStr("0.25"))

		tx, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			0,
			0,
			0,
			1,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1000000)),
		)
		s.Require().NoError(err)

		defaultLane := s.setUpStandardLane(math.LegacyMustNewDecFromStr("0.0"), map[sdk.Tx]bool{
			tx: true,
		})
		s.Require().NoError(defaultLane.Insert(sdk.Context{}, tx))

		lanes := []block.Lane{
			panicLane,
			defaultLane,
		}

		mempool, err := block.NewLanedMempool(
			log.NewNopLogger(),
			lanes,
		)
		s.Require().NoError(err)

		proposalHandler := abci.New(
			log.NewNopLogger(),
			s.encodingConfig.TxConfig.TxDecoder(),
			s.encodingConfig.TxConfig.TxEncoder(),
			mempool,
			true,
		).PrepareProposalHandler()

		maxTxBytes := s.ctx.ConsensusParams().Block.MaxBytes
		resp, err := proposalHandler(s.ctx, &cometabci.RequestPrepareProposal{Height: 2, MaxTxBytes: maxTxBytes})
		s.Require().NoError(err)
		s.Require().NotNil(resp)

		proposal := s.getTxBytes(tx)
		s.Require().Equal(1, len(resp.Txs))
		s.Require().Equal(proposal, resp.Txs)
	})

	s.Run("can build a proposal if second lane panics", func() {
		panicLane := s.setUpPanicLane("kek", math.LegacyMustNewDecFromStr("0.25"))

		tx, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			0,
			0,
			0,
			1,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1000000)),
		)
		s.Require().NoError(err)

		defaultLane := s.setUpStandardLane(math.LegacyMustNewDecFromStr("0.0"), map[sdk.Tx]bool{
			tx: true,
		})
		s.Require().NoError(defaultLane.Insert(sdk.Context{}, tx))

		lanes := []block.Lane{
			defaultLane,
			panicLane,
		}

		mempool, err := block.NewLanedMempool(
			log.NewNopLogger(),
			lanes,
		)
		s.Require().NoError(err)

		proposalHandler := abci.New(
			log.NewNopLogger(),
			s.encodingConfig.TxConfig.TxDecoder(),
			s.encodingConfig.TxConfig.TxEncoder(),
			mempool,
			true,
		).PrepareProposalHandler()

		maxTxBytes := s.ctx.ConsensusParams().Block.MaxBytes
		resp, err := proposalHandler(s.ctx, &cometabci.RequestPrepareProposal{Height: 2, MaxTxBytes: maxTxBytes})
		s.Require().NoError(err)
		s.Require().NotNil(resp)

		proposal := s.getTxBytes(tx)
		s.Require().Equal(1, len(resp.Txs))
		s.Require().Equal(proposal, resp.Txs)
	})

	s.Run("can build a proposal if multiple consecutive lanes panic", func() {
		panicLane := s.setUpPanicLane("on god we can still build a proposal", math.LegacyMustNewDecFromStr("0.25"))
		panicLane2 := s.setUpPanicLane("dont trip shawty the proposal is coming :)", math.LegacyMustNewDecFromStr("0.25"))

		tx, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			0,
			0,
			0,
			1,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1000000)),
		)
		s.Require().NoError(err)

		defaultLane := s.setUpStandardLane(math.LegacyMustNewDecFromStr("0.0"), map[sdk.Tx]bool{
			tx: true,
		})
		s.Require().NoError(defaultLane.Insert(sdk.Context{}, tx))

		lanes := []block.Lane{
			panicLane,
			panicLane2,
			defaultLane,
		}

		mempool, err := block.NewLanedMempool(
			log.NewNopLogger(),
			lanes,
		)
		s.Require().NoError(err)

		proposalHandler := abci.New(
			log.NewNopLogger(),
			s.encodingConfig.TxConfig.TxDecoder(),
			s.encodingConfig.TxConfig.TxEncoder(),
			mempool,
			true,
		).PrepareProposalHandler()

		maxTxBytes := s.ctx.ConsensusParams().Block.MaxBytes
		resp, err := proposalHandler(s.ctx, &cometabci.RequestPrepareProposal{Height: 2, MaxTxBytes: maxTxBytes})
		s.Require().NoError(err)
		s.Require().NotNil(resp)

		proposal := s.getTxBytes(tx)
		s.Require().Equal(1, len(resp.Txs))
		s.Require().Equal(proposal, resp.Txs)
	})

	s.Run("can build a proposal if the last few lanes panic", func() {
		panicLane := s.setUpPanicLane("lel", math.LegacyMustNewDecFromStr("0.25"))
		panicLane2 := s.setUpPanicLane("ahhhhh", math.LegacyMustNewDecFromStr("0.25"))

		tx, err := testutils.CreateRandomTx(
			s.encodingConfig.TxConfig,
			s.accounts[0],
			0,
			0,
			0,
			1,
			sdk.NewCoin(s.gasTokenDenom, math.NewInt(1000000)),
		)
		s.Require().NoError(err)

		defaultLane := s.setUpStandardLane(math.LegacyMustNewDecFromStr("0.0"), map[sdk.Tx]bool{
			tx: true,
		})
		s.Require().NoError(defaultLane.Insert(sdk.Context{}, tx))

		lanes := []block.Lane{
			defaultLane,
			panicLane,
			panicLane2,
		}

		mempool, err := block.NewLanedMempool(
			log.NewNopLogger(),
			lanes,
		)
		s.Require().NoError(err)

		proposalHandler := abci.New(
			log.NewNopLogger(),
			s.encodingConfig.TxConfig.TxDecoder(),
			s.encodingConfig.TxConfig.TxEncoder(),
			mempool,
			true,
		).PrepareProposalHandler()

		maxTxBytes := s.ctx.ConsensusParams().Block.MaxBytes
		resp, err := proposalHandler(s.ctx, &cometabci.RequestPrepareProposal{Height: 2, MaxTxBytes: maxTxBytes})
		s.Require().NoError(err)
		s.Require().NotNil(resp)

		proposal := s.getTxBytes(tx)
		s.Require().Equal(1, len(resp.Txs))
		s.Require().Equal(proposal, resp.Txs)
	})
}
