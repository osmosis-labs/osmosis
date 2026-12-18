// Package bankoffset owns Osmosis's bank supply offsets.
//
// A supply offset is a signed amount per denom, added to the bank supply to report the supply of
// that denom that is in circulation (for example, OSMO minted for superfluid staking is offset
// out). They used to live in the osmosis-labs cosmos-sdk fork's x/bank. This package reads and
// writes the same keys of the bank store (SupplyOffsetKey || denom) with the same encoding, so no
// state migration is needed, and its AppModule serves the bank TotalSupply and SupplyOf queries
// with offsets applied, as the fork does. Delete the equivalence tests in this package together
// with the fork dependency.
package bankoffset

import (
	"context"
	"fmt"

	"cosmossdk.io/collections"
	corestore "cosmossdk.io/core/store"
	"cosmossdk.io/math"
	"cosmossdk.io/store/prefix"

	"github.com/cosmos/cosmos-sdk/runtime"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/query"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

// SupplyOffsetKey is the prefix of the supply offsets in the bank store: 0x58 || denom holds the
// offset of denom as a marshalled math.Int. It is the fork's x/bank SupplyOffsetKey. Changing it
// is state machine breaking.
var SupplyOffsetKey = collections.NewPrefix(88)

// Keeper is the bank keeper with supply offsets. It embeds the app's bank keeper by pointer, so
// send restrictions and hooks set on the bank keeper apply to it too, and adds the offset
// methods. On the fork these shadow the bank keeper's own offset methods, with identical
// behaviour.
type Keeper struct {
	*bankkeeper.BaseKeeper
	storeService corestore.KVStoreService
}

// NewKeeper returns a Keeper for bank, which must use storeService as its store.
func NewKeeper(bank *bankkeeper.BaseKeeper, storeService corestore.KVStoreService) *Keeper {
	if bank == nil || storeService == nil {
		panic("bankoffset: nil bank keeper or store service")
	}
	return &Keeper{BaseKeeper: bank, storeService: storeService}
}

func (k Keeper) offsetStore(ctx context.Context) prefix.Store {
	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	return prefix.NewStore(store, SupplyOffsetKey)
}

// GetSupplyOffset returns the supply offset of denom, zero if it has none.
func (k Keeper) GetSupplyOffset(ctx context.Context, denom string) math.Int {
	bz := k.offsetStore(ctx).Get([]byte(denom))
	if bz == nil {
		return math.NewInt(0)
	}

	var amount math.Int
	if err := amount.Unmarshal(bz); err != nil {
		panic(fmt.Errorf("unable to unmarshal supply offset value %v", err))
	}
	return amount
}

// setSupplyOffset stores the supply offset of denom, deleting it when it is zero.
func (k Keeper) setSupplyOffset(ctx context.Context, denom string, offsetAmount math.Int) {
	intBytes, err := offsetAmount.Marshal()
	if err != nil {
		panic(fmt.Errorf("unable to marshal amount value %v", err))
	}

	store := k.offsetStore(ctx)
	// Bank invariants and IBC require zero coins to be removed.
	if offsetAmount.IsZero() {
		store.Delete([]byte(denom))
	} else {
		store.Set([]byte(denom), intBytes)
	}
}

// AddSupplyOffset adds offsetAmount, which may be negative, to the supply offset of denom.
func (k Keeper) AddSupplyOffset(ctx context.Context, denom string, offsetAmount math.Int) {
	k.setSupplyOffset(ctx, denom, k.GetSupplyOffset(ctx, denom).Add(offsetAmount))
}

// GetSupplyWithOffset returns the supply of denom plus its offset, or zero if that is negative,
// since an sdk.Coin can't be negative.
func (k Keeper) GetSupplyWithOffset(ctx context.Context, denom string) sdk.Coin {
	supply := k.GetSupply(ctx, denom)
	supply.Amount = supply.Amount.Add(k.GetSupplyOffset(ctx, denom))

	if supply.Amount.IsNegative() {
		supply.Amount = math.ZeroInt()
	}
	return supply
}

// GetPaginatedTotalSupplyWithOffsets returns a page of the total supply with offsets applied.
// Denoms whose supply with offset is zero are left out of the coins but count towards the page; a
// negative one panics, as in the fork.
func (k Keeper) GetPaginatedTotalSupplyWithOffsets(ctx context.Context, pagination *query.PageRequest) (sdk.Coins, *query.PageResponse, error) {
	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	supplyStore := prefix.NewStore(store, banktypes.SupplyKey)

	supply := sdk.NewCoins()

	pageRes, err := query.Paginate(supplyStore, pagination, func(key, value []byte) error {
		denom := string(key)

		var amount math.Int
		if err := amount.Unmarshal(value); err != nil {
			return fmt.Errorf("unable to convert amount string to Int %v", err)
		}

		amount = amount.Add(k.GetSupplyOffset(ctx, denom))

		// Add leaves out zero coins.
		supply = supply.Add(sdk.NewCoin(denom, amount))
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	return supply, pageRes, nil
}

// IterateTotalSupplyWithOffsets calls cb with the supply with offset of each denom, in denom
// order, until cb returns true. Unlike GetSupplyWithOffset it does not clamp negative amounts.
func (k Keeper) IterateTotalSupplyWithOffsets(ctx context.Context, cb func(sdk.Coin) bool) {
	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	supplyStore := prefix.NewStore(store, banktypes.SupplyKey)

	iterator := supplyStore.Iterator(nil, nil)
	defer iterator.Close()

	for ; iterator.Valid(); iterator.Next() {
		var amount math.Int
		if err := amount.Unmarshal(iterator.Value()); err != nil {
			panic(fmt.Errorf("unable to unmarshal supply value %v", err))
		}

		balance := sdk.Coin{
			Denom:  string(iterator.Key()),
			Amount: amount.Add(k.GetSupplyOffset(ctx, string(iterator.Key()))),
		}

		if cb(balance) {
			break
		}
	}
}
