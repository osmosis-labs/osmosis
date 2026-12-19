package v27

import (
	"fmt"

	"cosmossdk.io/math"
	"cosmossdk.io/store/prefix"

	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	"github.com/osmosis-labs/osmosis/v33/app/keepers"
)

// SupplyOffsetKeyOld is the bank store prefix of the supply offsets before cosmos-sdk v0.50. The
// v27 upgrade moves the OSMO offset from it to bankoffset.SupplyOffsetKey.
var SupplyOffsetKeyOld = []byte{0x88}

// OldSupplyOffsetStore returns the bank store under SupplyOffsetKeyOld.
func OldSupplyOffsetStore(ctx sdk.Context, keepers *keepers.AppKeepers) prefix.Store {
	return prefix.NewStore(ctx.KVStore(keepers.GetKey(banktypes.StoreKey)), SupplyOffsetKeyOld)
}

// GetSupplyOffsetOld returns the supply offset of denom under SupplyOffsetKeyOld, zero if it has
// none.
func GetSupplyOffsetOld(ctx sdk.Context, keepers *keepers.AppKeepers, denom string) math.Int {
	bz := OldSupplyOffsetStore(ctx, keepers).Get([]byte(denom))
	if bz == nil {
		return math.NewInt(0)
	}

	var amount math.Int
	if err := amount.Unmarshal(bz); err != nil {
		panic(fmt.Errorf("unable to unmarshal supply offset value %v", err))
	}
	return amount
}
