package v34

import (
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/osmosis-labs/osmosis/v33/app/keepers"
)

// CollectHolders exposes collectHolders so tests can check which holders the migration visits.
var CollectHolders = collectHolders

// ParseAddresses, MainnetNobleUSDCMigration, MainnetNobleUSDCPoolMigration, and the Noble USDC lists expose internal helpers for tests.
var (
	ParseAddresses                = parseAddresses
	MainnetNobleUSDCMigration     = mainnetNobleUSDCMigration
	MainnetNobleUSDCPoolMigration = mainnetNobleUSDCPoolMigration
	NobleUSDCUnindexedHolders     = nobleUSDCUnindexedHolders
	NobleUSDCNeverSignedHolders   = nobleUSDCNeverSignedHolders
)

// SetNobleUSDCMigrationBuilderForTest overrides the mainnet Noble USDC migration builder and returns
// a restore function.
func SetNobleUSDCMigrationBuilderForTest(builder func(sdk.Context, *keepers.AppKeepers) (AlloyMigration, error)) func() {
	prev := nobleUSDCMigrationBuilder
	nobleUSDCMigrationBuilder = builder
	return func() {
		nobleUSDCMigrationBuilder = prev
	}
}
