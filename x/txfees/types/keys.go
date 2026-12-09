package types

const (
	// ModuleName defines the module name.
	ModuleName   = "txfees"
	KeySeparator = "|"

	// StoreKey defines the primary module store key.
	StoreKey = ModuleName

	// RouterKey is the message route for slashing.
	RouterKey = ModuleName

	// NonNativeTxFeeCollectorName is the module account name for the alt fee collector account address (used for auto-swapping non-OSMO tx fees).
	// N.B. OSMO goes to authtypes.FeeCollectorName, matching the normal SDK flow.
	NonNativeTxFeeCollectorName = "non_native_fee_collector"

	// TakerFeeCommunityPoolName is the name of the module account that collects non-native taker fees, swaps, and sends them to the community pool.
	// Note, all taker fees initially get sent to the TakerFeeCollectorName, and then prior to the taker fees slated for the community pool being swapped and sent to the community pool, they are sent to this account.
	// This is done so that, in the event of a failed swap, the funds slated for the community pool are not grouped back with the rest of the taker fees in the next epoch.
	TakerFeeCommunityPoolName = "non_native_fee_collector_community_pool"

	// TakerFeeStakersName is the name of the module account that collects non-native taker fees, swaps, and sends them to the auth module account for stakers.
	// Note, all taker fees initially get sent to the TakerFeeCollectorName, and then prior to the taker fees slated for stakers being swapped and sent to stakers, they are sent to this account.
	// This is done so that, in the event of a failed swap, the funds slated for stakers are not grouped back with the rest of the taker fees in the next epoch.
	TakerFeeStakersName = "non_native_fee_collector_stakers"

	// TakerFeeBurnName is the name of the module account that collects non-native taker fees, swaps them to OSMO, and burns them.
	// Note, all taker fees initially get sent to the TakerFeeCollectorName, and then prior to the taker fees slated for burn being swapped and burned, they are sent to this account.
	// This is done so that, in the event of a failed swap, the funds slated for burn are not grouped back with the rest of the taker fees in the next epoch.
	TakerFeeBurnName = "non_native_fee_collector_burn"

	// TakerFeeCollectorName is the module account name for the taker fee collector account address. It collects both native and non-native taker fees.
	TakerFeeCollectorName = "taker_fee_collector"

	// TakerFeeStakingRewardsBuffer is the module account name for the staking rewards smoothing buffer.
	// Taker fees destined for stakers accumulate here and are distributed gradually to smooth APR display.
	TakerFeeStakingRewardsBuffer = "taker_fee_staking_rewards_buffer"

	// QuerierRoute defines the module's query routing key
	QuerierRoute = ModuleName
)

var (
	BaseDenomKey         = []byte("base_denom")
	FeeTokensStorePrefix = []byte("fee_tokens")

	// Deprecated: the v21 tx fee tracker wrote these keys and they still hold data in
	// mainnet state. Nothing reads or writes them now; do not reuse the names.
	KeyTxFeeProtorevTracker            = []byte("txfee_protorev_tracker")
	KeyTxFeeProtorevTrackerStartHeight = []byte("txfee_protorev_tracker_start_height")
)
