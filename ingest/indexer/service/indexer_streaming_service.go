package service

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"cosmossdk.io/log"
	storetypes "cosmossdk.io/store/types"
	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cosmos/gogoproto/proto"

	"github.com/cometbft/cometbft/crypto/tmhash"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/osmosis-labs/osmosis/osmomath"
	concentratedliquiditytypes "github.com/osmosis-labs/osmosis/v32/x/concentrated-liquidity/types"
	cosmwasmpooltypes "github.com/osmosis-labs/osmosis/v32/x/cosmwasmpool/types"
	gammtypes "github.com/osmosis-labs/osmosis/v32/x/gamm/types"
	poolmanagertypes "github.com/osmosis-labs/osmosis/v32/x/poolmanager/types"

	commondomain "github.com/osmosis-labs/osmosis/v32/ingest/common/domain"
	commonservice "github.com/osmosis-labs/osmosis/v32/ingest/common/service"
	"github.com/osmosis-labs/osmosis/v32/ingest/indexer/domain"
	"github.com/osmosis-labs/osmosis/v32/ingest/indexer/service/blockprocessor"
	sqsdomain "github.com/osmosis-labs/osmosis/v32/ingest/sqs/domain"
)

var (
	_      storetypes.ABCIListener = (*indexerStreamingService)(nil)
	oneDec                         = osmomath.OneDec()
)

// ind is a streaming service that processes block data and ingests it into the indexer
type indexerStreamingService struct {
	// manages tracking of whether all the data should be processed or only the changed in the block
	blockProcessStrategyManager commondomain.BlockProcessStrategyManager

	client domain.Publisher

	keepers domain.Keepers

	blockUpdatesProcessUtils commondomain.BlockUpdateProcessUtilsI

	// extracts the pools from chain state
	poolExtractor commondomain.PoolExtractor

	poolTracker sqsdomain.BlockPoolUpdateTracker

	nodeStatusChecker commonservice.NodeStatusChecker

	txDecoder sdk.TxDecoder

	logger log.Logger
}

// New creates a new sqsStreamingService.
// writeListeners is a map of store keys to write listeners.
// sqsIngester is an ingester that ingests the block data into SQS.
// poolTracker is a tracker that tracks the pools that were changed in the block.
// nodeStatusChecker is a checker that checks if the node is syncing.
func New(blockUpdatesProcessUtils commondomain.BlockUpdateProcessUtilsI, blockProcessStrategyManager commondomain.BlockProcessStrategyManager, client domain.Publisher, storeKeyMap map[string]storetypes.StoreKey, poolExtractor commondomain.PoolExtractor, poolTracker sqsdomain.BlockPoolUpdateTracker, keepers domain.Keepers, txDecoder sdk.TxDecoder, nodeStatusChecker commonservice.NodeStatusChecker, logger log.Logger) *indexerStreamingService {
	return &indexerStreamingService{
		blockProcessStrategyManager: blockProcessStrategyManager,

		poolExtractor: poolExtractor,

		poolTracker: poolTracker,

		client: client,

		keepers: keepers,

		blockUpdatesProcessUtils: blockUpdatesProcessUtils,

		txDecoder: txDecoder,

		nodeStatusChecker: nodeStatusChecker,

		logger: logger,
	}
}

// Close implements baseapp.StreamingService.
func (s *indexerStreamingService) Close() error {
	return nil
}

// publishBlock publishes the block data to the indexer backend.
func (s *indexerStreamingService) publishBlock(ctx context.Context, req abci.RequestFinalizeBlock) error {
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	height := uint64(req.GetHeight())
	timeEndBlock := sdkCtx.BlockTime().UTC()
	chainId := sdkCtx.ChainID()
	gasConsumed := sdkCtx.GasMeter().GasConsumed()
	block := domain.Block{
		ChainId:     chainId,
		Height:      height,
		BlockTime:   timeEndBlock,
		GasConsumed: gasConsumed,
	}
	return s.client.PublishBlock(sdkCtx, block)
}

// setSpotPrice sets the spot price for the token swapped event in the event's attributes map
// This approach ensures a reliable and consistent way to provide PriceNative data for token_swapped events.
// Using the event's token amount to provide priceNative may introduce rounding errors, especially with small amounts.
// Additionally, determining PriceNative from pool reserves is not applicable to all pool types (e.g., CL pools).
// Please note the spot price is set in the event's attributes map, keyed by "quote_tokenin_base_tokenout",
// which means it's a quote using tokenin denom using tokenout as the base denom, it may require reversing in the /events endpoint
func (s *indexerStreamingService) setSpotPrice(ctx context.Context, event *abci.Event) error {
	var poolId string
	var tokensIn sdk.Coin
	var tokensOut sdk.Coin
	// Find the pool id, tokens in and tokens out from the event attributes
	for _, attribute := range event.Attributes {
		if attribute.Key == concentratedliquiditytypes.AttributeKeyPoolId {
			poolId = attribute.Value
		}
		if attribute.Key == concentratedliquiditytypes.AttributeKeyTokensIn {
			var err error
			tokensIn, err = sdk.ParseCoinNormalized(attribute.Value)
			if err != nil {
				s.logger.Error("Error parsing tokens in", "error", err)
				continue
			}
		}
		if attribute.Key == concentratedliquiditytypes.AttributeKeyTokensOut {
			var err error
			tokensOut, err = sdk.ParseCoinNormalized(attribute.Value)
			if err != nil {
				s.logger.Error("Error parsing tokens out", "error", err)
				continue
			}
		}
		if !tokensIn.IsNil() && !tokensOut.IsNil() && poolId != "" {
			break
		}
	}
	if poolId == "" || tokensIn.IsNil() || tokensOut.IsNil() {
		return fmt.Errorf("pool ID, tokens in, or tokens out not found in token_swapped event")
	}
	poolIdUint, err := strconv.ParseUint(poolId, 10, 64)
	if err != nil {
		return fmt.Errorf("error parsing pool ID %v", err)
	}
	// Get the spot price from the pool manager keeper
	spotPrice, err := s.keepers.PoolManagerKeeper.RouteCalculateSpotPrice(sdk.UnwrapSDKContext(ctx), poolIdUint, tokensIn.Denom, tokensOut.Denom)
	if err != nil {
		return fmt.Errorf("error getting spot price %v", err)
	}
	// Set the spot price in the event's attributes map
	event.Attributes = append(event.Attributes, abci.EventAttribute{
		Key:   "quote_tokenin_base_tokenout",
		Value: spotPrice.String(),
	})
	return nil
}

// publishTxn iterates through the transactions in the block and publishes them to the indexer backend.
func (s *indexerStreamingService) publishTxn(ctx context.Context, req abci.RequestFinalizeBlock, res abci.ResponseFinalizeBlock) error {
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	txns := req.GetTxs()
	// Iterate through the transactions in the block
	for txnIndex, txByteArr := range txns {
		txnResult := res.TxResults[txnIndex]
		if txnResult.IsErr() {
			// Skip if the transaction is not successful, before decoding or hashing the tx bytes.
			continue
		}

		// Decode the transaction
		tx, err := s.txDecoder(txByteArr)
		if err != nil {
			return err
		}
		// Calculate the transaction hash
		txHash := strings.ToUpper(hex.EncodeToString(tmhash.Sum(txByteArr)))

		// Gas data
		gasWanted := txnResult.GasWanted
		gasUsed := txnResult.GasUsed

		// Fee data
		feeTx, _ := tx.(sdk.FeeTx)
		fee := feeTx.GetFee()

		// Message type
		txMessages := tx.GetMsgs()
		msgType := proto.MessageName(txMessages[0])

		// Looping through the transaction results, each result has a list of events to be looped through
		var includedEvents []domain.EventWrapper

		events := txnResult.GetEvents()

		// Iterate through the events in the transaction.
		// Filter by event.Type BEFORE cloning to avoid allocating copies of irrelevant events.
		// Include these events only:
		// - token_swapped
		// - pool_joined
		// - pool_exited
		// - create_position
		// - withdraw_position
		for i, event := range events {
			switch event.Type {
			case gammtypes.TypeEvtTokenSwapped:
				clonedEvent := deepCloneEvent(&event)
				fatalErr, skip := s.enrichTokenSwappedEvent(sdkCtx, clonedEvent)
				if fatalErr != nil {
					return fatalErr
				}
				if skip {
					continue
				}
				includedEvents = append(includedEvents, domain.EventWrapper{Index: i, Event: *clonedEvent})
			case gammtypes.TypeEvtPoolJoined,
				gammtypes.TypeEvtPoolExited,
				concentratedliquiditytypes.TypeEvtCreatePosition,
				concentratedliquiditytypes.TypeEvtWithdrawPosition:
				clonedEvent := deepCloneEvent(&event)
				includedEvents = append(includedEvents, domain.EventWrapper{Index: i, Event: *clonedEvent})
			case poolmanagertypes.TypeEvtPoolCreated:
				// Track the newly created pool ID
				// IMPORTANT NOTE:
				// 1. Using event attributes in a transaction, ONLY pool ID of the newly created pool is available and being tracked by the underlying pool tracker.
				// 2. For the other pool metadata of the newly created pool, such as denoms and fees, they are available and tracked thru OnWrite listeners in the common/writelistener package.
				// 3. See: block_updates_indexer_block_process_strategy.go::publishCreatedPools for more details.
				if err := s.trackCreatedPoolID(event, sdkCtx.BlockHeight(), sdkCtx.BlockTime().UTC(), txHash); err != nil {
					s.logger.Error("Error tracking newly created pool ID %v. event skipped.", err)
				}
			}
		}
		// Publish the transaction
		txn := domain.Transaction{
			Height:             uint64(sdkCtx.BlockHeight()),
			BlockTime:          sdkCtx.BlockTime().UTC(),
			GasWanted:          uint64(gasWanted),
			GasUsed:            uint64(gasUsed),
			Fees:               fee,
			MessageType:        msgType,
			TransactionHash:    txHash,
			TransactionIndexId: txnIndex,
			Events:             includedEvents,
		}
		err = s.client.PublishTransaction(sdkCtx, txn)
		if err != nil {
			// if there is an error in publishing the transaction, return the error
			return err
		}
	}
	return nil
}

// enrichTokenSwappedEvent consolidates liquidity enrichment, CL spread-factor adjustment,
// and spot-price enrichment for a token_swapped event into a single attribute pass and pool lookup.
func (s *indexerStreamingService) enrichTokenSwappedEvent(sdkCtx sdk.Context, event *abci.Event) (fatalErr error, skip bool) {
	var (
		poolIdStr     string
		tokensInStr   string
		tokensInIndex = -1
		tokensOutStr  string
	)
	for index, attribute := range event.Attributes {
		switch attribute.Key {
		case concentratedliquiditytypes.AttributeKeyPoolId:
			poolIdStr = attribute.Value
		case concentratedliquiditytypes.AttributeKeyTokensIn:
			tokensInStr = attribute.Value
			tokensInIndex = index
		case concentratedliquiditytypes.AttributeKeyTokensOut:
			tokensOutStr = attribute.Value
		}
		if poolIdStr != "" && tokensInStr != "" && tokensOutStr != "" {
			break
		}
	}

	if poolIdStr == "" {
		err := errors.New("pool id not found")
		s.logger.Error("Error adding token liquidity to event", "error", err)
		return err, false
	}

	poolId, err := strconv.ParseUint(poolIdStr, 10, 64)
	if err != nil {
		s.logger.Error("Error adding token liquidity to event", "error", err)
		return err, false
	}

	pool, err := s.keepers.PoolManagerKeeper.GetPool(sdkCtx, poolId)
	if err != nil {
		s.logger.Error("Error adding token liquidity to event", "error", err)
		return err, false
	}

	var coins sdk.Coins
	switch p := pool.(type) {
	case gammtypes.CFMMPoolI:
		coins = p.GetTotalPoolLiquidity(sdkCtx)
	case cosmwasmpooltypes.CosmWasmExtension:
		coins = p.GetTotalPoolLiquidity(sdkCtx)
	case concentratedliquiditytypes.ConcentratedPoolExtension:
		if s.keepers.BankKeeper != nil {
			addr := p.GetAddress()
			coins = sdk.NewCoins(
				s.keepers.BankKeeper.GetBalance(sdkCtx, addr, p.GetToken0()),
				s.keepers.BankKeeper.GetBalance(sdkCtx, addr, p.GetToken1()),
			)
		} else {
			coins, err = s.keepers.PoolManagerKeeper.GetTotalPoolLiquidity(sdkCtx, poolId)
			if err != nil {
				s.logger.Error("Error adding token liquidity to event", "error", err)
				return err, false
			}
		}
	default:
		coins, err = s.keepers.PoolManagerKeeper.GetTotalPoolLiquidity(sdkCtx, poolId)
		if err != nil {
			s.logger.Error("Error adding token liquidity to event", "error", err)
			return err, false
		}
	}

	for _, coin := range coins {
		event.Attributes = append(event.Attributes, abci.EventAttribute{
			Key:   "liquidity_" + coin.Denom,
			Value: coin.Amount.String(),
		})
	}

	if tokensInStr == "" {
		s.logger.Error("Error adjusting amount by spread factor", "error", errors.New("pool id or tokens in not found"))
		return nil, true
	}

	tokensInCoins, err := sdk.ParseCoinsNormalized(tokensInStr)
	if err != nil || len(tokensInCoins) == 0 {
		s.logger.Error("Error adjusting amount by spread factor", "error", errors.New("failed to parse tokens in"))
		return nil, true
	}
	tokensIn := tokensInCoins[0]

	if pool.GetType() == poolmanagertypes.Concentrated {
		spreadFactor := pool.GetSpreadFactor(sdkCtx)
		tokenInAmount := tokensIn.Amount.ToLegacyDec()
		adjustedAmt := tokenInAmount.Quo(oneDec.Sub(spreadFactor))
		event.Attributes[tokensInIndex].Value = adjustedAmt.String() + tokensIn.Denom
	}

	if tokensOutStr == "" {
		s.logger.Error("Error setting spot price", "error", fmt.Errorf("pool ID, tokens in, or tokens out not found in token_swapped event"))
		return nil, true
	}

	tokensOut, err := sdk.ParseCoinNormalized(tokensOutStr)
	if err != nil {
		s.logger.Error("Error parsing tokens out", "error", err)
		s.logger.Error("Error setting spot price", "error", fmt.Errorf("pool ID, tokens in, or tokens out not found in token_swapped event"))
		return nil, true
	}

	spotPrice, err := pool.SpotPrice(sdkCtx, tokensIn.Denom, tokensOut.Denom)
	if err != nil {
		s.logger.Error("Error setting spot price", "error", fmt.Errorf("error getting spot price %v", err))
		return nil, true
	}

	event.Attributes = append(event.Attributes, abci.EventAttribute{
		Key:   "quote_tokenin_base_tokenout",
		Value: spotPrice.String(),
	})

	return nil, false
}

// addTokenLiquidity adds the token liquidity to the event.
// It refers to the pooled amount of each asset after a swap event has occurred.
func (s *indexerStreamingService) addTokenLiquidity(ctx context.Context, event *abci.Event) error {
	if event.Type != gammtypes.TypeEvtTokenSwapped {
		return nil
	}
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	var poolIdStr string
	attributes := event.Attributes
	// Find the pool id from the token_swapped
	for _, attribute := range attributes {
		if attribute.Key == concentratedliquiditytypes.AttributeKeyPoolId {
			poolIdStr = attribute.Value
			break
		}
	}
	if poolIdStr == "" {
		return errors.New("pool id not found")
	}
	poolId, err := strconv.ParseUint(poolIdStr, 10, 64)
	if err != nil {
		return err
	}
	coins, err := s.keepers.PoolManagerKeeper.GetTotalPoolLiquidity(sdkCtx, poolId)
	if err != nil {
		return err
	}
	// Store the liquidity of the token in the attributes map of the event, keyed by "liquidity_" + coin.Denom
	for _, coin := range coins {
		event.Attributes = append(event.Attributes, abci.EventAttribute{
			Key:   "liquidity_" + coin.Denom,
			Value: coin.Amount.String(),
		})
	}
	return nil
}

// adjustAmountBySpreadFactor adjusts the amount by the spread factor.
// This is done to adjust the amount of tokens in the token_swapped event by the spread factor,
// as the amount in the event is the amount AFTER the spread factor is applied.
// therefore, we need to adjust the amount by the spread factor to get the amount BEFORE the spread factor is applied.
// NOTE: This applies to CL pools only
func (s *indexerStreamingService) adjustTokenInAmountBySpreadFactor(ctx context.Context, event *abci.Event) error {
	if event.Type != gammtypes.TypeEvtTokenSwapped {
		return nil
	}
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	var poolIdStr string
	var afterTokensIn string
	var afterTokensInIndex int
	attributes := event.Attributes
	// Find the pool id and tokens in attributes from the token_swapped
	for index, attribute := range attributes {
		if poolIdStr != "" && afterTokensIn != "" {
			break
		}
		if attribute.Key == concentratedliquiditytypes.AttributeKeyPoolId {
			poolIdStr = attribute.Value
		}
		if attribute.Key == concentratedliquiditytypes.AttributeKeyTokensIn {
			afterTokensIn = attribute.Value
			afterTokensInIndex = index
		}
	}
	if poolIdStr == "" || afterTokensIn == "" {
		return errors.New("pool id or tokens in not found")
	}
	poolId, err := strconv.ParseInt(poolIdStr, 10, 64)
	if err != nil {
		return errors.New("failed to parse pool id")
	}
	// Get the pool, pool type and its spread factor
	pool, err := s.keepers.PoolManagerKeeper.GetPool(sdkCtx, uint64(poolId))
	if err != nil {
		return errors.New("failed to get pool")
	}
	poolType := pool.GetType()
	// Adjustment required only for CL pools
	if poolType != poolmanagertypes.Concentrated {
		return nil
	}
	spreadFactor := pool.GetSpreadFactor(sdkCtx)
	coins, err := sdk.ParseCoinsNormalized(afterTokensIn)
	if err != nil {
		return errors.New("failed to parse tokens in")
	}
	tokenInAmount := coins[0].Amount.ToLegacyDec()
	// Adjust the amount by the spread factor, i.e. before = after/(1 - spreadFactor)
	adjustedAmt := tokenInAmount.Quo(oneDec.Sub(spreadFactor))
	attributes[afterTokensInIndex].Value = adjustedAmt.String() + coins[0].Denom
	return nil
}

// ListenFinalizeBlock updates the streaming service with the latest FinalizeBlock messages
func (s *indexerStreamingService) ListenFinalizeBlock(ctx context.Context, req abci.RequestFinalizeBlock, res abci.ResponseFinalizeBlock) error {
	// Log the status only for the first block
	// Avoid subsequent blocks to avoid spamming the logs
	if s.blockProcessStrategyManager.ShouldPushAllData() {
		sdkCtx := sdk.UnwrapSDKContext(ctx)
		sdkCtx.Logger().Info("Starting indexer ingest ListenFinalizeBlock", "height", sdkCtx.BlockHeight())

		defer func() {
			sdkCtx.Logger().Info("Finished indexer ingest ListenFinalizeBlock", "height", sdkCtx.BlockHeight())
		}()
	}

	// Publish the block data
	var err error
	err = s.publishBlock(ctx, req)
	if err != nil {
		s.logger.Error("Error publishing block data by indexer", err)
		return err
	}
	// Iterate through the transactions in the block and publish them
	err = s.publishTxn(ctx, req, res)
	if err != nil {
		s.logger.Error("Error publishing transaction data by indexer", err)
		return err
	}
	return nil
}

// ListenCommit updates the steaming service with the latest Commit messages and state changes
func (s *indexerStreamingService) ListenCommit(ctx context.Context, res abci.ResponseCommit, changeSet []*storetypes.StoreKVPair) error {
	sdkCtx := sdk.UnwrapSDKContext(ctx)

	// Log the status only for the first block
	// Avoid subsequent blocks to avoid spamming the logs
	if s.blockProcessStrategyManager.ShouldPushAllData() {
		sdkCtx := sdk.UnwrapSDKContext(ctx)
		sdkCtx.Logger().Info("Starting indexer ingest ListenCommit", "height", sdkCtx.BlockHeight())

		defer func() {
			sdkCtx.Logger().Info("Finished indexer ingest ListenCommit", "height", sdkCtx.BlockHeight())
		}()
	}

	defer func() {
		// Reset the pool tracker after processing the block.
		s.poolTracker.Reset()
		// Reset change set upon processing the block.
		s.blockUpdatesProcessUtils.SetChangeSet(nil)
	}()

	// Set change set on the block updates process utils.
	// These are processed in ProcessBlock(...) assuming "block updates" strategy.
	s.blockUpdatesProcessUtils.SetChangeSet(changeSet)

	// Create block processor
	// Note the returned block processor can be either full or incremental depending on the strategy
	// When node is syncing, it will be a full block processor
	// When node is already synced, it will be an incremental block processor
	blockProcessor := blockprocessor.NewBlockProcessor(s.blockProcessStrategyManager, s.client, s.poolExtractor, s.keepers, s.nodeStatusChecker, s.blockUpdatesProcessUtils)

	// Process block.
	if err := blockProcessor.ProcessBlock(sdkCtx); err != nil {
		// In the case of full block processor, if any error is returned, including node is syncing or sync check fails,
		// data is not marked as ingested and will be retried in the next block
		return err
	}

	// If block processor is a full block processor, mark the initial data as ingested
	if blockProcessor.IsFullBlockProcessor() {
		s.blockProcessStrategyManager.MarkInitialDataIngested()
	}

	return nil
}

// Stream implements baseapp.StreamingService.
func (s *indexerStreamingService) Stream(wg *sync.WaitGroup) error {
	return nil
}

// deepCloneEvent deep clones the event.
func deepCloneEvent(event *abci.Event) *abci.Event {
	clone := *event
	clone.Attributes = make([]abci.EventAttribute, len(event.Attributes))
	copy(clone.Attributes, event.Attributes)
	return &clone
}

// trackCreatedPoolID tracks the created pool ID.
// If the pool ID is not found in the event attributes, it logs an error.
// If the pool ID is found, it parses the pool ID to uint64 and tracks it.
func (s *indexerStreamingService) trackCreatedPoolID(event abci.Event, blockHeight int64, blockTime time.Time, txHash string) error {
	// Check if the event is pool created event
	if event.Type != poolmanagertypes.TypeEvtPoolCreated {
		return fmt.Errorf("event type is not pool created event")
	}

	// Check if block height, block time or tx hash is empty
	if blockHeight == 0 || blockTime.Equal(time.Unix(0, 0)) || txHash == "" {
		return fmt.Errorf("block height, block time or tx hash is empty")
	}

	// Check if event attributes are empty
	if len(event.Attributes) == 0 {
		return fmt.Errorf("event attributes are empty")
	}

	// Find the pool ID attribute from the event attributes
	poolIDStr := ""
	for _, attribute := range event.Attributes {
		if attribute.Key == poolmanagertypes.AttributeKeyPoolId {
			poolIDStr = attribute.Value
			break
		}
	}

	// Check if the pool ID attribute is empty
	if poolIDStr == "" {
		return fmt.Errorf("pool ID attribute is not found in event attributes")
	}

	// Parse to uint64
	createdPoolID, err := strconv.ParseUint(poolIDStr, 10, 64)
	if err != nil {
		return fmt.Errorf("error parsing pool ID from event attributes %v", err)
	}

	// Send the pool creation data to the pool tracker
	poolCreation := commondomain.PoolCreation{
		PoolId:      createdPoolID,
		BlockHeight: blockHeight,
		BlockTime:   blockTime,
		TxnHash:     txHash,
	}

	s.poolTracker.TrackCreatedPoolID(poolCreation)

	return nil
}
