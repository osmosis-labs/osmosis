package base

import (
	"github.com/osmosis-labs/osmosis/v32/app/blocksdk/block"
	"github.com/osmosis-labs/osmosis/v32/app/blocksdk/block/base"
)

const (
	// LaneName defines the name of the default lane.
	LaneName = "default"
)

// NewDefaultLane returns a new default lane. The DefaultLane defines a default
// lane implementation. The default lane orders transactions by the transaction fees.
// The default lane accepts any transaction. The default lane builds and verifies blocks
// in a similar fashion to how the CometBFT/Tendermint consensus engine builds and verifies
// blocks pre SDK version 0.47.0.
func NewDefaultLane(cfg base.LaneConfig, matchHandler base.MatchHandler) *base.BaseLane {
	options := []base.LaneOption{
		base.WithMatchHandler(matchHandler),
	}

	lane, err := base.NewBaseLane(
		cfg,
		LaneName,
		options...,
	)
	if err != nil {
		panic(err)
	}

	return lane
}

// NewDefaultLaneWithMempool returns a new default lane. The DefaultLane defines a default
// lane implementation ith a custom mempool.
func NewDefaultLaneWithMempool(cfg base.LaneConfig, matchHandler base.MatchHandler, mempool block.LaneMempool) *base.BaseLane {
	options := []base.LaneOption{
		base.WithMatchHandler(matchHandler),
		base.WithMempool(mempool),
	}

	lane, err := base.NewBaseLane(
		cfg,
		LaneName,
		options...,
	)
	if err != nil {
		panic(err)
	}

	return lane
}
