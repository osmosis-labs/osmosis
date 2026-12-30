package v34

import (
	store "cosmossdk.io/store/types"

	"github.com/osmosis-labs/osmosis/v33/app/keepers"
	"github.com/osmosis-labs/osmosis/v33/app/upgrades"
)

// UpgradeName defines the on-chain upgrade name for the Osmosis v34 upgrade.
const UpgradeName = "v34"

// MainnetChainID is the only chain the Noble USDC migration runs on.
const MainnetChainID = keepers.MainnetChainID

// Noble USDC to allUSDC migration, approved by governance in proposal TODO(prop): fill in the
// proposal number and link before merging.
//
// The spendable Noble USDC of every account that has a public key, and of the listed accounts that
// have never signed a transaction, apart from the accounts in nobleUSDCExcludedBech32, is deposited
// into the allUSDC alloy transmuter on its behalf (join_pool), which mints the same amount of
// allUSDC back to the account. Module accounts, contracts, ICA host accounts, and other accounts
// without a public key are skipped. Noble USDC is an IBC voucher: there is no tokenfactory issuer,
// so there are no merchants or a custodian to exclude, and IBC transfer escrows are not converted.
const (
	// NobleUSDCDenom is Noble USDC on Osmosis, an IBC voucher. It has no tokenfactory issuer.
	NobleUSDCDenom = "ibc/498A0751C798A0D9A389AA3691123DADA57DAA4FE165D5C75894505B876BA6E4"

	// AllUSDCTransmuterAddress is the alloy transmuter contract that mints allUSDC (code 996,
	// cosmwasm pool 3497).
	AllUSDCTransmuterAddress = "osmo147h5x9pcj7lm0cttlaefx6sqq5vdfnmwfcqxkmjd7exqm9gc7grqhr75m0"

	// AllUSDCDenom is the alloyed denom minted by AllUSDCTransmuterAddress.
	AllUSDCDenom = "factory/" + AllUSDCTransmuterAddress + "/alloyed/allUSDC"

	// MaxNobleUSDCHoldersToMigrate bounds the migration loop. If the chain has more Noble USDC
	// holders than this, the whole migration is skipped. Revalidate against the final
	// cmd/wbtc-holder-scan before merge: indexed plus unindexed holders must stay under this cap.
	MaxNobleUSDCHoldersToMigrate = 40_000
)

// nobleUSDCExcludedBech32 is the explicit list of accounts whose Noble USDC is not migrated.
// TODO(ops): exchanges, market makers, and bridge-solver wallets must be decided before merge.
var nobleUSDCExcludedBech32 = []string{}

// LegacyMissedBlockBitmapKeyPrefix is the x/slashing key prefix of the missed block bitmaps written by
// the osmosis-labs cosmos-sdk fork. Upstream cosmos-sdk stores them under
// slashingtypes.ValidatorMissedBlockBitmapKeyPrefix (0x02), which the fork reserved for the bit
// arrays of cosmos-sdk v0.47 and earlier.
var LegacyMissedBlockBitmapKeyPrefix = []byte{0x10}

var Upgrade = upgrades.Upgrade{
	UpgradeName:          UpgradeName,
	CreateUpgradeHandler: CreateUpgradeHandler,
	StoreUpgrades: store.StoreUpgrades{
		Added:   []string{},
		Deleted: []string{},
	},
}
