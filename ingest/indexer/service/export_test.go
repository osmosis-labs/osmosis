package service

import (
	"context"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"

	sdk "github.com/cosmos/cosmos-sdk/types"

	gammtypes "github.com/osmosis-labs/osmosis/v32/x/gamm/types"
)

type IndexerStreamingService = indexerStreamingService

// AddTokenLiquidity exercises the liquidity enrichment step of enrichTokenSwappedEvent in isolation.
func (s *indexerStreamingService) AddTokenLiquidity(ctx context.Context, event *abci.Event) error {
	if event.Type != gammtypes.TypeEvtTokenSwapped {
		return nil
	}
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	poolID, err := parsePoolID(parseTokenSwappedAttributes(event).poolID)
	if err != nil {
		return err
	}
	pool, err := s.keepers.PoolManagerKeeper.GetPool(sdkCtx, poolID)
	if err != nil {
		return err
	}
	return s.appendPoolLiquidity(sdkCtx, pool, event)
}

// AdjustTokenInAmountBySpreadFactor exercises the spread factor adjustment step of enrichTokenSwappedEvent in isolation.
func (s *indexerStreamingService) AdjustTokenInAmountBySpreadFactor(ctx context.Context, event *abci.Event) error {
	if event.Type != gammtypes.TypeEvtTokenSwapped {
		return nil
	}
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	attrs := parseTokenSwappedAttributes(event)
	poolID, err := parsePoolID(attrs.poolID)
	if err != nil {
		return err
	}
	pool, err := s.keepers.PoolManagerKeeper.GetPool(sdkCtx, poolID)
	if err != nil {
		return err
	}
	return adjustTokenInBySpreadFactor(sdkCtx, pool, attrs, event)
}

func (s *indexerStreamingService) TrackCreatedPoolID(event abci.Event, blockHeight int64, blockTime time.Time, txHash string) error {
	return s.trackCreatedPoolID(event, blockHeight, blockTime, txHash)
}

// SetSpotPrice exercises the spot price enrichment step of enrichTokenSwappedEvent in isolation.
func (s *indexerStreamingService) SetSpotPrice(ctx context.Context, event *abci.Event) error {
	attrs := parseTokenSwappedAttributes(event)
	poolID, err := parsePoolID(attrs.poolID)
	if err != nil {
		return err
	}
	return s.appendSpotPrice(sdk.UnwrapSDKContext(ctx), poolID, attrs, event)
}
