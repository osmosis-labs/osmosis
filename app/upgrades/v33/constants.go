package v33

import (
	"time"

	"github.com/osmosis-labs/osmosis/osmomath"
	"github.com/osmosis-labs/osmosis/v32/app/upgrades"

	store "cosmossdk.io/store/types"
)

// UpgradeName defines the on-chain upgrade name for the Osmosis v33 upgrade.
const UpgradeName = "v33"

const (
	MainnetChainID = "osmosis-1"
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
		Added:   []string{},
		Deleted: []string{},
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

// MinCommissionRate is the network minimum validator commission from v33, approved by governance in
// proposal 1066 (https://www.mintscan.io/osmosis/proposals/1066).
var MinCommissionRate = osmomath.MustNewDecFromStr("0.10")

// MaxSuperfluidBurnAmount is the most uosmo the superfluid cleanup may burn from intermediary account
// delegations (see cleanupSuperfluid). It is the mainnet total of superfluid delegations on
// 2026-11-30 (/osmosis/superfluid/v1beta1/all_superfluid_delegations), with no superfluid asset
// enabled. No new superfluid delegation can be made, so the total can only fall. The query rounds
// each delegation to the nearest uosmo, while undelegating truncates, so the burn cannot exceed it.
// A larger amount means the state is not what the cleanup expects, and the cleanup is skipped.
var MaxSuperfluidBurnAmount = osmomath.NewInt(87_789_340)

// Event emitted for each validator whose commission the upgrade raises.
const (
	EventTypeMinCommissionRaised = "v33_min_commission_raised"
	AttributeKeyValidator        = "validator"
	AttributeKeyOldRate          = "old_rate"
	AttributeKeyNewRate          = "new_rate"
	AttributeKeyOldMaxRate       = "old_max_rate"
	AttributeKeyNewMaxRate       = "new_max_rate"
)
