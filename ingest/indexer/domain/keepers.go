package domain

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/osmosis-labs/osmosis/osmomath"
	"github.com/osmosis-labs/osmosis/v33/x/poolmanager/types"
)

type PoolManagerKeeperI interface {
	GetTradingPairTakerFee(ctx sdk.Context, denom0, denom1 string) (osmomath.Dec, error)
	GetTotalPoolLiquidity(ctx sdk.Context, poolId uint64) (sdk.Coins, error)
	GetPool(ctx sdk.Context, poolId uint64) (types.PoolI, error)
	RouteCalculateSpotPrice(ctx sdk.Context, poolId uint64, quoteAssetDenom string, baseAssetDenom string) (price osmomath.BigDec, err error)
}

// BankKeeper is the bank keeper with supply offsets (app/bankoffset.Keeper).
type BankKeeper interface {
	IterateTotalSupply(ctx context.Context, cb func(sdk.Coin) bool)
	GetSupplyOffset(ctx context.Context, denom string) osmomath.Int
}

type Keepers struct {
	BankKeeper        BankKeeper
	PoolManagerKeeper PoolManagerKeeperI
}
