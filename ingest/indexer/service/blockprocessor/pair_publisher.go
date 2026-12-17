package blockprocessor

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"

	storetypes "cosmossdk.io/store/types"

	"github.com/osmosis-labs/osmosis/osmomath"
	commondomain "github.com/osmosis-labs/osmosis/v32/ingest/common/domain"
	"github.com/osmosis-labs/osmosis/v32/ingest/indexer/domain"
	poolmanagertypes "github.com/osmosis-labs/osmosis/v32/x/poolmanager/types"
)

type PairPublisher struct {
	client            domain.Publisher
	poolManagerKeeper domain.PoolManagerKeeperI
}

const (
	keySeparator = "|"
)

var _ domain.PairPublisher = &PairPublisher{}

// NewPairPublisher creates a new pair publisher.
func NewPairPublisher(client domain.Publisher, poolManagerKeeper domain.PoolManagerKeeperI) domain.PairPublisher {
	return PairPublisher{
		client:            client,
		poolManagerKeeper: poolManagerKeeper,
	}
}

// PublishPoolPairs publishes the denom pairs contained in the pools.
// Each pool pair is published with the taker fee and spread factor.
// Invalid denoms are skipped as per domain.ShouldFilterDenom function.
// Returns error if at least one of the pairs failed to be published.
// Nil otherwise.
func (p PairPublisher) PublishPoolPairs(ctx sdk.Context, pools []poolmanagertypes.PoolI, createdPoolIDs map[uint64]commondomain.PoolCreation) error {
	ctx = ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())

	// Use map to cache the taker fee for each denom pair
	// and avoid querying the chain for the same pair multiple times.
	denomPairToTakerFeeMap := make(map[string]osmomath.Dec)

	// Retain the first error and keep attempting the remaining pairs, so that one failing pair
	// (e.g. an undecodable taker fee record or a transient publish failure) does not drop
	// unrelated pairs that would not be retried on a later block.
	var firstErr error
	recordErr := func(err error) {
		if firstErr == nil {
			firstErr = err
		}
	}

	// Read chain state sequentially (Cosmos SDK KVStore/gas meter is not goroutine-safe)
	// and publish asynchronously via the cached batched PubSub topic.
	for _, pool := range pools {
		denoms := pool.GetPoolDenoms(ctx)
		spreadFactor := pool.GetSpreadFactor(ctx)
		poolID := pool.GetId()
		multiAsset := domain.IsMultiDenom(denoms)
		poolCreation, hasPoolCreation := createdPoolIDs[poolID]

		for i, denomI := range denoms {
			// Skip unsupported denoms.
			if domain.ShouldFilterDenom(denomI) {
				continue
			}

			for j := i + 1; j < len(denoms); j++ {
				denomJ := denoms[j]
				// Skip unsupported denoms.
				if domain.ShouldFilterDenom(denomJ) {
					continue
				}

				// Retrieve the taker fee for the denom pair if it does not exist in the map
				takerFeeKey := denomI + keySeparator + denomJ
				takerFee, ok := denomPairToTakerFeeMap[takerFeeKey]
				if !ok {
					var err error
					takerFee, err = p.poolManagerKeeper.GetTradingPairTakerFee(ctx, denomI, denomJ)
					if err != nil {
						recordErr(err)
						continue
					}
					denomPairToTakerFeeMap[takerFeeKey] = takerFee
				}

				// Create pair struct and publish it
				pair := domain.Pair{
					PoolID:     poolID,
					MultiAsset: multiAsset,
					Denom0:     denomI,
					IdxDenom0:  uint8(i),
					Denom1:     denomJ,
					IdxDenom1:  uint8(j),
					FeeBps:     takerFee.Add(spreadFactor).MulInt64(10000).TruncateInt().Uint64(),
				}
				if hasPoolCreation {
					pair.PairCreatedAt = poolCreation.BlockTime
					pair.PairCreatedAtHeight = uint64(poolCreation.BlockHeight)
					pair.PairCreatedAtTxnHash = poolCreation.TxnHash
				}

				if pair.IdxDenom0 == pair.IdxDenom1 {
					recordErr(fmt.Errorf("denom0 and denom1 index are the same for pair %v", pair))
					continue
				}

				if err := p.client.PublishPair(ctx, pair); err != nil {
					recordErr(err)
				}
			}
		}
	}

	return firstErr
}
