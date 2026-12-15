package v33

import (
	"time"

	"github.com/osmosis-labs/osmosis/osmomath"
	"github.com/osmosis-labs/osmosis/v32/app/keepers"
	"github.com/osmosis-labs/osmosis/v32/app/upgrades"

	store "cosmossdk.io/store/types"
)

// UpgradeName defines the on-chain upgrade name for the Osmosis v33 upgrade.
const UpgradeName = "v33"

const (
	// CrisisStoreKey is the store key of the removed x/crisis module. It is spelled out rather than
	// imported from x/crisis/types so that the upgrade does not depend on the removed module.
	CrisisStoreKey = "crisis"

	// MainnetChainID is the chain on which the OSMO burn and WBTC migration run.
	MainnetChainID = keepers.MainnetChainID
	// OsmoBurnAddress is the null address used to burn OSMO.
	OsmoBurnAddress = "osmo1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqmcn030"
)

// OsmoBurnSourceAddresses are the accounts whose OSMO is moved at the v33 upgrade.
var OsmoBurnSourceAddresses = [...]string{
	// Levana sub-DAO, burn approved by governance in proposal 1003
	// (https://www.mintscan.io/osmosis/proposals/1003).
	"osmo1qzm2kyesqqpu4d7uaskkf023t4husm6vaan2gkc2xru0xcvzx23qq5f5c7",
	// NeutrOsmosis sub-DAO, burn approved by governance in proposal 1050
	// (https://www.mintscan.io/osmosis/proposals/1050).
	"osmo128laly00yvpr69usz6s9n7j8f8sx6780npyauyt9ku46mpwx2n5qsxapq6",
}

var Upgrade = upgrades.Upgrade{
	UpgradeName:          UpgradeName,
	CreateUpgradeHandler: CreateUpgradeHandler,
	StoreUpgrades: store.StoreUpgrades{
		Added: []string{},
		// x/crisis is removed ahead of cosmos-sdk v0.54, which moves it to contrib. Its store holds
		// only the MsgVerifyInvariant constant fee.
		Deleted: []string{CrisisStoreKey},
	},
}

// StaleGaugeStartCutoff is the start time before which an active, non-perpetual gauge that never
// distributed is considered stale and is pruned by the upgrade. See pruneStaleGauges.
var StaleGaugeStartCutoff = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

// StaleGaugeMaxID is the highest gauge ID that pruneStaleGauges may prune. It is the highest ID of the
// stale gauges audited on mainnet, all created in 2021 and 2022.
//
// The start time alone does not bound a gauge's age: `osmosisd tx incentives create-gauge` defaults
// the start time to the Unix epoch, so a recent gauge that has not yet had a qualifying lock looks
// like one that started before the cutoff. Mainnet gauge 36983 is such a gauge and is not pruned.
const StaleGaugeMaxID uint64 = 21_734

// HUAHUA recovery, approved by governance in proposal 609
// (https://www.mintscan.io/osmosis/proposals/609).
//
// In January 2022 six external gauges were created to incentivize pools 605 (HUAHUA/OSMO) and
// 606 (HUAHUA/ATOM), but with the lock denoms "GAMM605" / "GAMM606" instead of
// "gamm/pool/605" / "gamm/pool/606". No lock can ever match these denoms, so the gauges never
// distributed and 6,000,000,000 HUAHUA remain held by the incentives module account.
const (
	// HuahuaDenom is uhuahua over transfer/channel-113.
	HuahuaDenom = "ibc/B9E0A1A524E98BB407D3CED8720EFEFD186002F90C1B1B7964811DD0CCC12228"

	// HuahuaRecoveryAddress is the Chihuahua ecosystem fund address on Osmosis.
	HuahuaRecoveryAddress = "osmo14fketv99hlrlk80mkggw643spsj3yyf7t2pjhr"
)

// HuahuaStuckGauges maps each stuck gauge ID to the (incorrect) lock denom it distributes to.
var HuahuaStuckGauges = []struct {
	GaugeID uint64
	Denom   string
}{
	{1954, "GAMM605"},
	{1955, "GAMM605"},
	{1956, "GAMM605"},
	{1957, "GAMM606"},
	{1958, "GAMM606"},
	{1959, "GAMM606"},
}

// Native WBTC to allBTC migration, approved by governance in proposal TODO(prop): fill in the
// proposal number and link before merging.
//
// Liquidity in gamm and CL pools holding WBTC, and the limit orders of the WBTC orderbooks, are
// first withdrawn to their owners. Then the spendable native WBTC of every account that has a public
// key, and of the listed accounts that have never signed a transaction, apart from the WBTC
// issuer's merchants and custodian, is deposited into the allBTC alloy transmuter on its behalf
// (join_pool), which mints the same amount of allBTC back to the account. IBC transfer escrow
// accounts holding WBTC are also converted in place to allBTC, and their accounted total escrow is
// moved from WBTC to allBTC so returning WBTC vouchers and refunds settle in allBTC through the
// denom-alias middleware. Other accounts without a public key are skipped: they are protocol
// accounts (module accounts, pools, contracts, CL spread reward and incentive addresses, ICA host
// accounts) whose WBTC balance is owed to someone else. Positions and orders owned by such accounts
// are not withdrawn either.
//
// The transmuter's WBTC limiters would reject deposits that push WBTC's weight past their bounds.
// The gov module, the transmuter's admin, lifts the WBTC limiters for the user and escrow deposits,
// and their configured bounds are restored once the deposits are done.
const (
	// WBTCDenom is native WBTC, issued on Osmosis through tokenfactory.
	WBTCDenom = keepers.WBTCDenom

	// WBTCIssuerAddress is the WBTC controller contract. Its merchants and custodian hold WBTC that
	// backs mints and burns, so they are not migrated.
	WBTCIssuerAddress = keepers.WBTCIssuerAddress

	// AllBTCTransmuterAddress is the alloy transmuter contract that mints allBTC.
	AllBTCTransmuterAddress = keepers.AllBTCTransmuterAddress

	// AllBTCDenom is the alloyed denom minted by AllBTCTransmuterAddress.
	AllBTCDenom = keepers.AllBTCDenom

	// maxWBTCIssuerMembers bounds the merchant list read from the WBTC issuer.
	maxWBTCIssuerMembers = 100
)

// WBTCOrderbookPoolIDs are the orderbook pools on osmosis-1 that trade WBTC.
var WBTCOrderbookPoolIDs = []uint64{1904}

// MinCommissionRate is the network minimum validator commission from v33, approved by governance in
// proposal 1066 (https://www.mintscan.io/osmosis/proposals/1066).
var MinCommissionRate = osmomath.MustNewDecFromStr("0.10")

// Event emitted for each validator whose commission the upgrade raises.
const (
	EventTypeMinCommissionRaised = "v33_min_commission_raised"
	AttributeKeyValidator        = "validator"
	AttributeKeyOldRate          = "old_rate"
	AttributeKeyNewRate          = "new_rate"
	AttributeKeyOldMaxRate       = "old_max_rate"
	AttributeKeyNewMaxRate       = "new_max_rate"
)

// Event emitted once with the outcome of the IBC escrow conversion of the WBTC migration. converted
// is "false" if the conversion failed and was rolled back, in which case returning WBTC vouchers
// keep being paid in WBTC.
const (
	EventTypeWBTCEscrowConversion = "v33_wbtc_escrow_conversion"
	AttributeKeyConverted         = "converted"
	AttributeKeyEscrows           = "escrows"
	AttributeKeyAmount            = "amount"
)
