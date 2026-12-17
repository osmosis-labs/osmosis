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

// tokenSwappedAttributes holds the raw token_swapped event attributes used for enrichment.
type tokenSwappedAttributes struct {
	poolID        string
	tokensIn      string
	tokensInIndex int
	tokensOut     string
}

// parseTokenSwappedAttributes extracts the pool id, tokens in (and its index) and tokens out
// from the event attributes in a single pass. The first occurrence of each key wins.
func parseTokenSwappedAttributes(event *abci.Event) tokenSwappedAttributes {
	attrs := tokenSwappedAttributes{tokensInIndex: -1}
	for index, attribute := range event.Attributes {
		switch {
		case attribute.Key == concentratedliquiditytypes.AttributeKeyPoolId && attrs.poolID == "":
			attrs.poolID = attribute.Value
		case attribute.Key == concentratedliquiditytypes.AttributeKeyTokensIn && attrs.tokensInIndex < 0:
			attrs.tokensIn = attribute.Value
			attrs.tokensInIndex = index
		case attribute.Key == concentratedliquiditytypes.AttributeKeyTokensOut && attrs.tokensOut == "":
			attrs.tokensOut = attribute.Value
		}
		if attrs.poolID != "" && attrs.tokensInIndex >= 0 && attrs.tokensOut != "" {
			break
		}
	}
	return attrs
}

// parsePoolID parses the pool id attribute value.
func parsePoolID(poolIDStr string) (uint64, error) {
	if poolIDStr == "" {
		return 0, errors.New("pool id not found")
	}
	return strconv.ParseUint(poolIDStr, 10, 64)
}

// enrichTokenSwappedEvent consolidates liquidity enrichment, CL spread-factor adjustment,
// and spot-price enrichment for a token_swapped event into a single attribute pass and pool lookup.
// A non-nil fatalErr aborts transaction publishing; skip drops only this event.
func (s *indexerStreamingService) enrichTokenSwappedEvent(sdkCtx sdk.Context, event *abci.Event) (fatalErr error, skip bool) {
	attrs := parseTokenSwappedAttributes(event)

	poolID, err := parsePoolID(attrs.poolID)
	if err != nil {
		s.logger.Error("Error adding token liquidity to event", "error", err)
		return err, false
	}

	pool, err := s.keepers.PoolManagerKeeper.GetPool(sdkCtx, poolID)
	if err != nil {
		s.logger.Error("Error adding token liquidity to event", "error", err)
		return err, false
	}

	if err := s.appendPoolLiquidity(sdkCtx, pool, event); err != nil {
		s.logger.Error("Error adding token liquidity to event", "error", err)
		return err, false
	}

	if err := adjustTokenInBySpreadFactor(sdkCtx, pool, attrs, event); err != nil {
		s.logger.Error("Error adjusting amount by spread factor", "error", err)
		return nil, true
	}

	if err := s.appendSpotPrice(sdkCtx, poolID, attrs, event); err != nil {
		s.logger.Error("Error setting spot price", "error", err)
		return nil, true
	}

	return nil, false
}

// appendPoolLiquidity adds the token liquidity to the event.
// It refers to the pooled amount of each asset after a swap event has occurred,
// keyed by "liquidity_" + denom.
func (s *indexerStreamingService) appendPoolLiquidity(sdkCtx sdk.Context, pool poolmanagertypes.PoolI, event *abci.Event) error {
	var coins sdk.Coins
	if cfmmPool, ok := pool.(gammtypes.CFMMPoolI); ok {
		// CFMM liquidity is held in the already-loaded pool object; avoid re-fetching it.
		coins = cfmmPool.GetTotalPoolLiquidity(sdkCtx)
	} else {
		var err error
		coins, err = s.keepers.PoolManagerKeeper.GetTotalPoolLiquidity(sdkCtx, pool.GetId())
		if err != nil {
			return err
		}
	}

	for _, coin := range coins {
		event.Attributes = append(event.Attributes, abci.EventAttribute{
			Key:   "liquidity_" + coin.Denom,
			Value: coin.Amount.String(),
		})
	}
	return nil
}

// adjustTokenInBySpreadFactor adjusts the tokens in amount by the spread factor.
// The amount in the event is the amount AFTER the spread factor is applied,
// so we adjust it to get the amount BEFORE the spread factor is applied.
// NOTE: The adjustment applies to CL pools only, but tokens in is required for all pools.
func adjustTokenInBySpreadFactor(sdkCtx sdk.Context, pool poolmanagertypes.PoolI, attrs tokenSwappedAttributes, event *abci.Event) error {
	if attrs.tokensInIndex < 0 || attrs.tokensIn == "" {
		return errors.New("pool id or tokens in not found")
	}
	if pool.GetType() != poolmanagertypes.Concentrated {
		return nil
	}
	coins, err := sdk.ParseCoinsNormalized(attrs.tokensIn)
	if err != nil || len(coins) == 0 {
		return errors.New("failed to parse tokens in")
	}
	spreadFactor := pool.GetSpreadFactor(sdkCtx)
	// Adjust the amount by the spread factor, i.e. before = after/(1 - spreadFactor)
	adjustedAmt := coins[0].Amount.ToLegacyDec().Quo(oneDec.Sub(spreadFactor))
	event.Attributes[attrs.tokensInIndex].Value = adjustedAmt.String() + coins[0].Denom
	return nil
}

// appendSpotPrice sets the spot price for the token swapped event in the event's attributes map.
// This approach ensures a reliable and consistent way to provide PriceNative data for token_swapped events.
// Using the event's token amount to provide priceNative may introduce rounding errors, especially with small amounts.
// Additionally, determining PriceNative from pool reserves is not applicable to all pool types (e.g., CL pools).
// The spot price is keyed by "quote_tokenin_base_tokenout", i.e. a quote using the tokenin denom with the
// tokenout denom as base; it may require reversing in the /events endpoint.
//
// The spot price goes through the pool manager route (not the pool object directly) so that module-level
// validation applies, e.g. CL pools without positions return an error instead of panicking on a zero price.
func (s *indexerStreamingService) appendSpotPrice(sdkCtx sdk.Context, poolID uint64, attrs tokenSwappedAttributes, event *abci.Event) error {
	if attrs.tokensIn == "" || attrs.tokensOut == "" {
		return errors.New("pool ID, tokens in, or tokens out not found in token_swapped event")
	}
	tokensIn, err := sdk.ParseCoinNormalized(attrs.tokensIn)
	if err != nil {
		return fmt.Errorf("error parsing tokens in: %w", err)
	}
	tokensOut, err := sdk.ParseCoinNormalized(attrs.tokensOut)
	if err != nil {
		return fmt.Errorf("error parsing tokens out: %w", err)
	}
	spotPrice, err := s.keepers.PoolManagerKeeper.RouteCalculateSpotPrice(sdkCtx, poolID, tokensIn.Denom, tokensOut.Denom)
	if err != nil {
		return fmt.Errorf("error getting spot price: %w", err)
	}
	event.Attributes = append(event.Attributes, abci.EventAttribute{
		Key:   "quote_tokenin_base_tokenout",
		Value: spotPrice.String(),
	})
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
