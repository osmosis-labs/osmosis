package v33

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	icatypes "github.com/cosmos/ibc-go/v8/modules/apps/27-interchain-accounts/types"
	transfertypes "github.com/cosmos/ibc-go/v8/modules/apps/transfer/types"

	"github.com/osmosis-labs/osmosis/osmomath"
	"github.com/osmosis-labs/osmosis/osmoutils"
	"github.com/osmosis-labs/osmosis/v33/app/keepers"
	v3 "github.com/osmosis-labs/osmosis/v33/x/cosmwasmpool/cosmwasm/msg/v3"
)

// wbtcUnindexedHolders lists the WBTC holders that the bank denom index does not list. The index was
// never backfilled on osmosis-1, so it misses accounts whose balance has not changed since it was
// added back. Such an account is added to the index on its next balance change, so this list (taken
// from a full scan of the balances store) and the index together cover every holder.
//
//go:embed wbtc_unindexed_holders.txt
var wbtcUnindexedHolders string

// wbtcNeverSignedHolders lists the WBTC holders on osmosis-1 that have never signed a transaction, so
// their account has no public key. Each was checked to be a plain account owned by a key: not a module
// account, contract, pool, ICA host account or IBC transfer escrow. A fixed list is used, rather than
// every account without a public key, because protocol accounts have no public key either, and
// because anyone could otherwise add fresh accounts to the upgrade block by sending them WBTC.
//
//go:embed wbtc_never_signed_holders.txt
var wbtcNeverSignedHolders string

// wbtcLPShareHolders lists the holders of the shares of gamm pools holding WBTC on osmosis-1, taken
// from a full scan of the balances store. Like the WBTC balances, many share balances are missing
// from the bank denom index, so the index alone would miss liquidity owed to them.
//
//go:embed wbtc_lp_share_holders.txt
var wbtcLPShareHolders string

// WBTCMigration configures MigrateWBTCToAllBTC.
type WBTCMigration struct {
	// Transmuter is the alloy transmuter that WBTC is deposited into.
	Transmuter string
	// Admin is the admin of Transmuter. The migration lifts the WBTC limiters as this account while
	// it deposits, and restores them afterwards (see MigrateWBTCToAllBTC).
	Admin sdk.AccAddress
	// WBTCDenom is the denom migrated.
	WBTCDenom string
	// AlloyedDenom is the denom Transmuter mints. Each holder must receive exactly the amount of
	// WBTCDenom it deposited.
	AlloyedDenom string
	// Excluded accounts are never migrated.
	Excluded []sdk.AccAddress
	// UnindexedHolders are holders of WBTCDenom that the bank denom index does not list.
	UnindexedHolders []sdk.AccAddress
	// NeverSigned are accounts without a public key that are migrated like user accounts, as long as
	// they are still plain accounts that are not contracts (see isNeverSignedAccount). Other accounts
	// without a public key are never migrated.
	NeverSigned []sdk.AccAddress
	// LPShareHolders are holders of the shares of gamm pools holding WBTCDenom that the bank denom
	// index may not list (see withdrawWBTCPositions).
	LPShareHolders []sdk.AccAddress
	// Orderbooks are the orderbook pools whose limit orders are withdrawn before the migration.
	Orderbooks []uint64
}

// WBTCMigrationResult summarizes a WBTC to allBTC migration.
type WBTCMigrationResult struct {
	// Migrated is the number of user accounts whose WBTC was deposited into the transmuter.
	Migrated int
	// Skipped is the number of holders that are excluded, are not user accounts, or have no spendable
	// WBTC.
	Skipped int
	// Failed is the number of user accounts whose deposit failed and was rolled back.
	Failed int
	// Total is the amount of WBTC deposited into the transmuter for user accounts.
	Total osmomath.Int
	// EscrowsConverted reports whether the IBC transfer escrow conversion was applied. It is true
	// even if no escrow held WBTC, and false if the conversion failed and was rolled back.
	EscrowsConverted bool
	// EscrowsMigrated is the number of IBC transfer escrow accounts converted in place.
	EscrowsMigrated int
	// EscrowsTotal is the amount of WBTC converted in place for IBC transfer escrow accounts.
	EscrowsTotal osmomath.Int
	// Positions counts the liquidity positions and limit orders withdrawn before the migration.
	Positions WBTCPositionsResult
}

// migrateWBTCAndLog runs the mainnet WBTC migration and logs the outcome. The migration is not
// critical to the chain, so a failure is logged instead of halting the upgrade.
func migrateWBTCAndLog(ctx sdk.Context, keepers *keepers.AppKeepers) {
	migration, err := mainnetWBTCMigration(ctx, keepers)
	if err == nil {
		var result WBTCMigrationResult
		result, err = MigrateWBTCToAllBTC(ctx, keepers, migration)
		if err == nil {
			ctx.Logger().Info("v33 upgrade: WBTC migrated to allBTC",
				"migrated", result.Migrated, "skipped", result.Skipped, "failed", result.Failed,
				"total", sdk.NewCoin(migration.WBTCDenom, result.Total).String(),
				"escrows_converted", result.EscrowsConverted, "escrows_migrated", result.EscrowsMigrated,
				"escrows_total", sdk.NewCoin(migration.WBTCDenom, result.EscrowsTotal).String(),
				"positions_withdrawn", result.Positions.Withdrawn, "positions_failed", result.Positions.Failed,
				"positions_skipped", result.Positions.Skipped)
			return
		}
	}
	ctx.Logger().Error("v33 upgrade: WBTC to allBTC migration skipped", "error", err)
	// A skipped migration leaves the escrows unconverted, so the event still reports the outcome.
	emitEscrowConversionEvent(ctx, false, 0, sdk.NewCoin(WBTCDenom, osmomath.ZeroInt()))
}

// emitEscrowConversionEvent records whether the IBC escrows were converted. The outcome decides
// whether returning WBTC vouchers are paid in the alloyed denom, so it is recorded in the block
// events and not only in the node log.
func emitEscrowConversionEvent(ctx sdk.Context, converted bool, escrows int, amount sdk.Coin) {
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		EventTypeWBTCEscrowConversion,
		sdk.NewAttribute(AttributeKeyConverted, strconv.FormatBool(converted)),
		sdk.NewAttribute(AttributeKeyEscrows, strconv.Itoa(escrows)),
		sdk.NewAttribute(AttributeKeyAmount, amount.String()),
	))
}

// mainnetWBTCMigration returns the osmosis-1 migration: the issuer's merchants and custodian are
// excluded, the holders missing from the denom index are added, and the transmuter's limiters are
// lifted as the gov module, which is the allBTC transmuter's admin.
func mainnetWBTCMigration(ctx sdk.Context, keepers *keepers.AppKeepers) (WBTCMigration, error) {
	unindexed, err := parseAddresses(wbtcUnindexedHolders)
	if err != nil {
		return WBTCMigration{}, fmt.Errorf("unindexed WBTC holders: %w", err)
	}
	neverSigned, err := parseAddresses(wbtcNeverSignedHolders)
	if err != nil {
		return WBTCMigration{}, fmt.Errorf("never-signed WBTC holders: %w", err)
	}
	lpShareHolders, err := parseAddresses(wbtcLPShareHolders)
	if err != nil {
		return WBTCMigration{}, fmt.Errorf("WBTC LP share holders: %w", err)
	}
	excluded, err := wbtcIssuerMembers(ctx, keepers, WBTCIssuerAddress)
	if err != nil {
		return WBTCMigration{}, err
	}
	return WBTCMigration{
		Transmuter:       AllBTCTransmuterAddress,
		Admin:            keepers.AccountKeeper.GetModuleAddress(govtypes.ModuleName),
		WBTCDenom:        WBTCDenom,
		AlloyedDenom:     AllBTCDenom,
		Excluded:         excluded,
		UnindexedHolders: unindexed,
		NeverSigned:      neverSigned,
		LPShareHolders:   lpShareHolders,
		Orderbooks:       WBTCOrderbookPoolIDs,
	}, nil
}

// MigrateWBTCToAllBTC deposits the spendable WBTC of every user account into the alloy transmuter
// with join_pool, executed as the account, so the account receives the alloyed denom in return. A
// user account is one with a public key that is not excluded, a module account or a contract (see
// isUserAccount). Each user deposit runs in its own cache context: a failed deposit is logged and
// rolled back without affecting the others.
//
// After the user deposits and before the limiters are restored, IBC transfer escrow accounts that
// hold WBTC are converted in place in their own all-or-nothing cache context, and the transfer
// module's accounted total escrow is moved from WBTC to the alloyed denom. If the escrow
// conversion fails, its changes are rolled back and logged at error level while the user-account
// migration is kept.
//
// The transmuter's limiters reject a deposit that pushes WBTC's weight in the pool past their bound,
// and the migration raises WBTC's weight well above its current level. The migration therefore lifts
// the WBTC limiters as m.Admin before depositing and restores their configured bounds afterwards.
// Limiters of the other assets are left alone: depositing WBTC only lowers their weight,
// and the transmuter only enforces a limiter when the weight rises. Lifting, depositing and restoring
// are applied together or not at all, so the limiters are never left lifted.
//
// An error is returned, with no state changed, if the transmuter fails pre-flight (it does not
// accept WBTC 1:1 with the alloyed denom, m.Admin is not its admin, or a WBTC limiter has an
// unknown type), or the limiters cannot be lifted or restored. In that case no liquidity position or
// limit order is withdrawn either.
func MigrateWBTCToAllBTC(ctx sdk.Context, keepers *keepers.AppKeepers, m WBTCMigration) (WBTCMigrationResult, error) {
	noResult := WBTCMigrationResult{Total: osmomath.ZeroInt(), EscrowsTotal: osmomath.ZeroInt()}
	transmuterAddr, err := sdk.AccAddressFromBech32(m.Transmuter)
	if err != nil {
		return noResult, fmt.Errorf("transmuter address: %w", err)
	}
	if err := checkTransmuterAcceptsDenom(ctx, keepers, transmuterAddr, m.WBTCDenom, m.AlloyedDenom); err != nil {
		return noResult, err
	}
	if err := checkTransmuterAdmin(ctx, keepers, transmuterAddr, m.Admin); err != nil {
		return noResult, err
	}
	limiters, err := denomLimiters(ctx, keepers, transmuterAddr, m.WBTCDenom)
	if err != nil {
		return noResult, err
	}
	var result WBTCMigrationResult
	var positions WBTCPositionsResult
	err = osmoutils.ApplyFuncIfNoError(ctx, func(cacheCtx sdk.Context) error {
		// Liquidity positions and limit orders are withdrawn to their owners first, so their WBTC is
		// migrated with the owner's account. They are withdrawn inside this cache context so that a
		// limiter failure below rolls them back with the rest of the migration.
		positions = withdrawWBTCPositions(cacheCtx, keepers, m)
		// Collect the holders before changing any balance, since every deposit updates the denom index.
		holders, err := collectHolders(cacheCtx, keepers, m.WBTCDenom, append(append([]sdk.AccAddress{}, m.UnindexedHolders...), m.NeverSigned...))
		if err != nil {
			return err
		}
		if err := setLimiterBounds(cacheCtx, keepers, transmuterAddr, m.Admin, m.WBTCDenom, limiters, true); err != nil {
			return fmt.Errorf("lifting %s limiters: %w", m.WBTCDenom, err)
		}
		result = depositHolders(cacheCtx, keepers, m, transmuterAddr, holders)
		escrowsMigrated, escrowsTotal, escrowErr := convertIBCEscrows(cacheCtx, keepers, m, transmuterAddr)
		if escrowErr != nil {
			cacheCtx.Logger().Error("v33 upgrade: IBC escrow WBTC conversion failed; keeping user migration", "error", escrowErr)
		} else {
			result.EscrowsConverted = true
			result.EscrowsMigrated = escrowsMigrated
			result.EscrowsTotal = escrowsTotal
		}
		if err := setLimiterBounds(cacheCtx, keepers, transmuterAddr, m.Admin, m.WBTCDenom, limiters, false); err != nil {
			return fmt.Errorf("restoring %s limiters: %w", m.WBTCDenom, err)
		}
		return nil
	})
	if err != nil {
		return noResult, err
	}
	result.Positions = positions
	emitEscrowConversionEvent(ctx, result.EscrowsConverted, result.EscrowsMigrated, sdk.NewCoin(m.WBTCDenom, result.EscrowsTotal))
	return result, nil
}

// depositHolders deposits the spendable WBTC of every user account among holders into the
// transmuter. See MigrateWBTCToAllBTC.
func depositHolders(ctx sdk.Context, keepers *keepers.AppKeepers, m WBTCMigration, transmuter sdk.AccAddress, holders []sdk.AccAddress) WBTCMigrationResult {
	result := WBTCMigrationResult{Total: osmomath.ZeroInt(), EscrowsTotal: osmomath.ZeroInt()}
	for _, holder := range holders {
		if !isMigratable(ctx, keepers, m, holder) {
			result.Skipped++
			continue
		}
		coin := keepers.BankKeeper.SpendableCoin(ctx, holder, m.WBTCDenom)
		if !coin.IsPositive() {
			result.Skipped++
			continue
		}
		err := osmoutils.ApplyFuncIfNoErrorLogToDebug(ctx, func(cacheCtx sdk.Context) error {
			return joinAsHolder(cacheCtx, keepers, transmuter, holder, coin, m.AlloyedDenom)
		})
		if err != nil {
			ctx.Logger().Error("v33 upgrade: WBTC migration failed for account", "address", holder.String(), "amount", coin.String(), "error", err)
			result.Failed++
			continue
		}
		result.Migrated++
		result.Total = result.Total.Add(coin.Amount)
	}
	return result
}

// convertIBCEscrows deposits the spendable WBTC of every IBC transfer escrow account into the
// transmuter in place, then moves the transfer module's accounted total escrow from WBTC to the
// alloyed denom. All escrow deposits and accounting updates run in a single cache context so that
// any failure rolls them all back without affecting the user-account migration. The caller logs the
// error.
func convertIBCEscrows(
	ctx sdk.Context,
	keepers *keepers.AppKeepers,
	m WBTCMigration,
	transmuter sdk.AccAddress,
) (int, osmomath.Int, error) {
	converted := 0
	convertedTotal := osmomath.ZeroInt()
	err := osmoutils.ApplyFuncIfNoErrorLogToDebug(ctx, func(cacheCtx sdk.Context) error {
		for _, escrow := range transferEscrowsHolding(cacheCtx, keepers, m.WBTCDenom) {
			coin := keepers.BankKeeper.SpendableCoin(cacheCtx, escrow, m.WBTCDenom)
			if err := joinAsHolder(cacheCtx, keepers, transmuter, escrow, coin, m.AlloyedDenom); err != nil {
				return fmt.Errorf("converting IBC escrow %s (%s): %w", escrow, coin, err)
			}
			converted++
			convertedTotal = convertedTotal.Add(coin.Amount)
		}

		prev := keepers.TransferKeeper.GetTotalEscrowForDenom(cacheCtx, m.WBTCDenom)
		if convertedTotal.LT(prev.Amount) {
			return fmt.Errorf("converted escrow total %s %s is below accounted total escrow %s", convertedTotal, m.WBTCDenom, prev)
		}

		keepers.TransferKeeper.SetTotalEscrowForDenom(cacheCtx, sdk.NewCoin(m.WBTCDenom, osmomath.ZeroInt()))
		if prev.Amount.IsPositive() {
			alloyedTotal := keepers.TransferKeeper.GetTotalEscrowForDenom(cacheCtx, m.AlloyedDenom)
			keepers.TransferKeeper.SetTotalEscrowForDenom(cacheCtx, alloyedTotal.Add(sdk.NewCoin(m.AlloyedDenom, prev.Amount)))
		}

		if remaining := keepers.TransferKeeper.GetTotalEscrowForDenom(cacheCtx, m.WBTCDenom); !remaining.IsZero() {
			return fmt.Errorf("WBTC total escrow is %s after reset, expected zero", remaining)
		}
		return nil
	})
	if err != nil {
		return 0, osmomath.ZeroInt(), err
	}
	return converted, convertedTotal, nil
}

// transferEscrowsHolding returns the escrow account of every transfer channel that holds spendable
// denom, in channel store order. It reads the balance of each channel's escrow rather than relying
// on a holder list, so that no escrow can be missed: the receive alias is only correct if every
// escrow was converted. Mainnet has more than 100,000 transfer channels, which costs one balance
// read each. Only spendable balances count: anyone can create a locked vesting account at the escrow
// address of an unused channel, and its locked coins could not be deposited, which would fail the
// whole conversion. Coins the transfer module escrows into such an account later are spendable, so
// they are still converted.
func transferEscrowsHolding(ctx sdk.Context, keepers *keepers.AppKeepers, denom string) []sdk.AccAddress {
	channels := keepers.IBCKeeper.ChannelKeeper.GetAllChannelsWithPortPrefix(ctx, transfertypes.PortID)
	escrows := make([]sdk.AccAddress, 0, 64)
	for _, ch := range channels {
		// The prefix also matches ports whose name merely starts with the transfer port's.
		if ch.PortId != transfertypes.PortID {
			continue
		}
		escrow := transfertypes.GetEscrowAddress(transfertypes.PortID, ch.ChannelId)
		if keepers.BankKeeper.SpendableCoin(ctx, escrow, denom).IsPositive() {
			escrows = append(escrows, escrow)
		}
	}
	return escrows
}

// liftedLimiterBound is the bound a limiter is set to while the migration deposits. A weight is at
// most 1, so a static limiter with an upper limit of 1 never rejects a deposit, and neither does a
// change limiter with a boundary offset of 1, whose bound is its moving average plus the offset.
const liftedLimiterBound = "1"

// transmuterLimiter is a limiter the transmuter enforces on one denom. Exactly one of
// StaticUpperLimit and ChangeBoundaryOffset is set, depending on the limiter's type.
type transmuterLimiter struct {
	Label                string
	StaticUpperLimit     string
	ChangeBoundaryOffset string
}

// checkTransmuterAdmin returns an error unless admin is the transmuter's admin, the only account
// allowed to change its limiters.
func checkTransmuterAdmin(ctx sdk.Context, keepers *keepers.AppKeepers, transmuter, admin sdk.AccAddress) error {
	var resp struct {
		Admin string `json:"admin"`
	}
	if err := querySmart(ctx, keepers, transmuter, `{"get_admin": {}}`, &resp); err != nil {
		return err
	}
	if resp.Admin != admin.String() {
		return fmt.Errorf("transmuter %s has admin %q, expected %s", transmuter, resp.Admin, admin)
	}
	return nil
}

// denomLimiters returns the limiters the transmuter enforces on denom. It returns an error if one of
// them is neither a static nor a change limiter, since it could not be lifted.
func denomLimiters(ctx sdk.Context, keepers *keepers.AppKeepers, transmuter sdk.AccAddress, denom string) ([]transmuterLimiter, error) {
	// Each entry is [[denom, label], {"<limiter type>": {...}}].
	var resp struct {
		Limiters [][2]json.RawMessage `json:"limiters"`
	}
	if err := querySmart(ctx, keepers, transmuter, `{"list_limiters": {}}`, &resp); err != nil {
		return nil, err
	}

	var limiters []transmuterLimiter
	for _, entry := range resp.Limiters {
		var key [2]string
		if err := json.Unmarshal(entry[0], &key); err != nil {
			return nil, fmt.Errorf("decoding limiter key %s: %w", entry[0], err)
		}
		if key[0] != denom {
			continue
		}
		var params struct {
			Static *struct {
				UpperLimit string `json:"upper_limit"`
			} `json:"static_limiter"`
			Change *struct {
				BoundaryOffset string `json:"boundary_offset"`
			} `json:"change_limiter"`
		}
		if err := json.Unmarshal(entry[1], &params); err != nil {
			return nil, fmt.Errorf("decoding limiter %q of %s: %w", key[1], denom, err)
		}
		limiter := transmuterLimiter{Label: key[1]}
		switch {
		case params.Static != nil && params.Static.UpperLimit != "":
			limiter.StaticUpperLimit = params.Static.UpperLimit
		case params.Change != nil && params.Change.BoundaryOffset != "":
			limiter.ChangeBoundaryOffset = params.Change.BoundaryOffset
		default:
			return nil, fmt.Errorf("limiter %q of %s has an unknown type: %s", key[1], denom, entry[1])
		}
		limiters = append(limiters, limiter)
	}
	return limiters, nil
}

// setLimiterBounds sets the bound of each of denom's limiters, executed as the transmuter's admin:
// liftedLimiterBound if lift is set, otherwise the limiter's configured bound.
func setLimiterBounds(ctx sdk.Context, keepers *keepers.AppKeepers, transmuter, admin sdk.AccAddress, denom string, limiters []transmuterLimiter, lift bool) error {
	for _, limiter := range limiters {
		method, field, bound := "set_static_limiter_upper_limit", "upper_limit", limiter.StaticUpperLimit
		if limiter.StaticUpperLimit == "" {
			method, field, bound = "set_change_limiter_boundary_offset", "boundary_offset", limiter.ChangeBoundaryOffset
		}
		if lift {
			bound = liftedLimiterBound
		}
		bz, err := json.Marshal(map[string]map[string]string{method: {"denom": denom, "label": limiter.Label, field: bound}})
		if err != nil {
			return err
		}
		if _, err := keepers.ContractKeeper.Execute(ctx, transmuter, admin, bz, nil); err != nil {
			return fmt.Errorf("%s for limiter %q: %w", method, limiter.Label, err)
		}
	}
	return nil
}

// checkTransmuterAcceptsDenom returns an error unless transmuter is a contract that lists both
// denom and alloyedDenom in its asset configs with equal normalization factors, so join_pool
// exchanges them 1:1.
func checkTransmuterAcceptsDenom(ctx sdk.Context, keepers *keepers.AppKeepers, transmuter sdk.AccAddress, denom, alloyedDenom string) error {
	if !keepers.WasmKeeper.HasContractInfo(ctx, transmuter) {
		return fmt.Errorf("transmuter %s is not a contract", transmuter)
	}
	var resp v3.ListAssetConfigsResponse
	if err := querySmart(ctx, keepers, transmuter, `{"list_asset_configs": {}}`, &resp); err != nil {
		return err
	}
	var denomFactor, alloyedFactor string
	for _, config := range resp.AssetConfigs {
		switch config.Denom {
		case denom:
			denomFactor = config.NormalizationFactor
		case alloyedDenom:
			alloyedFactor = config.NormalizationFactor
		}
	}
	if denomFactor == "" {
		return fmt.Errorf("transmuter %s does not accept %s", transmuter, denom)
	}
	if alloyedFactor == "" {
		return fmt.Errorf("transmuter %s does not list alloyed denom %s", transmuter, alloyedDenom)
	}
	if denomFactor != alloyedFactor {
		return fmt.Errorf("transmuter %s normalization factor mismatch: %s has %s, %s has %s (expected 1:1)", transmuter, denom, denomFactor, alloyedDenom, alloyedFactor)
	}
	return nil
}

// wbtcIssuerMembers returns the merchants and the custodian of the WBTC controller contract issuer.
func wbtcIssuerMembers(ctx sdk.Context, keepers *keepers.AppKeepers, issuer string) ([]sdk.AccAddress, error) {
	issuerAddr, err := sdk.AccAddressFromBech32(issuer)
	if err != nil {
		return nil, fmt.Errorf("issuer address: %w", err)
	}
	var merchants struct {
		Merchants []string `json:"merchants"`
	}
	query := fmt.Sprintf(`{"list_merchants": {"limit": %d}}`, maxWBTCIssuerMembers)
	if err := querySmart(ctx, keepers, issuerAddr, query, &merchants); err != nil {
		return nil, err
	}
	// A full page may be truncated, and a missed merchant would be migrated.
	if len(merchants.Merchants) >= maxWBTCIssuerMembers {
		return nil, fmt.Errorf("issuer %s has at least %d merchants", issuer, maxWBTCIssuerMembers)
	}
	var custodian struct {
		Address string `json:"address"`
	}
	if err := querySmart(ctx, keepers, issuerAddr, `{"get_custodian": {}}`, &custodian); err != nil {
		return nil, err
	}
	if custodian.Address == "" {
		return nil, fmt.Errorf("issuer %s returned no custodian", issuer)
	}

	members := make([]sdk.AccAddress, 0, len(merchants.Merchants)+1)
	for _, member := range append(merchants.Merchants, custodian.Address) {
		addr, err := sdk.AccAddressFromBech32(member)
		if err != nil {
			return nil, fmt.Errorf("issuer member %q: %w", member, err)
		}
		members = append(members, addr)
	}
	return members, nil
}

// querySmart runs a smart query against contract and decodes the response into resp.
func querySmart(ctx sdk.Context, keepers *keepers.AppKeepers, contract sdk.AccAddress, query string, resp any) error {
	bz, err := keepers.WasmKeeper.QuerySmart(ctx, contract, []byte(query))
	if err != nil {
		return fmt.Errorf("querying %s with %s: %w", contract, query, err)
	}
	if err := json.Unmarshal(bz, resp); err != nil {
		return fmt.Errorf("decoding %s response of %s: %w", query, contract, err)
	}
	return nil
}

// collectHolders returns the addresses with a balance of denom: those in the bank denom index, in
// address order, followed by the addresses of unindexed that are not in the index and still hold
// denom. Holders are not capped: a cap would let anyone cancel the migration by exceeding it.
// Fresh addresses without a public key are skipped by a single account lookup, whereas dusting
// existing accounts that already have a public key triggers a join_pool execution per account in
// the upgrade block.
func collectHolders(ctx sdk.Context, keepers *keepers.AppKeepers, denom string, unindexed []sdk.AccAddress) ([]sdk.AccAddress, error) {
	holders := make([]sdk.AccAddress, 0, 2048)
	seen := make(map[string]struct{}, 2048)
	add := func(addr sdk.AccAddress) {
		if _, ok := seen[string(addr)]; ok {
			return
		}
		seen[string(addr)] = struct{}{}
		holders = append(holders, addr)
	}

	iter, err := keepers.BankKeeper.Balances.Indexes.Denom.MatchExact(ctx, denom)
	if err != nil {
		return nil, err
	}
	defer iter.Close()
	for ; iter.Valid(); iter.Next() {
		pk, err := iter.PrimaryKey()
		if err != nil {
			return nil, err
		}
		add(pk.K1())
	}

	for _, addr := range unindexed {
		if keepers.BankKeeper.GetBalance(ctx, addr, denom).IsZero() {
			continue
		}
		add(addr)
	}
	return holders, nil
}

// isMigratable reports whether the WBTC of addr is converted: addr is not excluded, is either a
// user account or a listed account that has never signed, and may send coins to the transmuter.
func isMigratable(ctx sdk.Context, keepers *keepers.AppKeepers, m WBTCMigration, addr sdk.AccAddress) bool {
	for _, excluded := range m.Excluded {
		if excluded.Equals(addr) {
			return false
		}
	}
	if !isUserAccount(ctx, keepers, addr) && !isListedNeverSigned(ctx, keepers, m, addr) {
		return false
	}
	return canDeposit(ctx, keepers, m, addr)
}

// isListedNeverSigned reports whether addr is in m.NeverSigned and still a plain account.
func isListedNeverSigned(ctx sdk.Context, keepers *keepers.AppKeepers, m WBTCMigration, addr sdk.AccAddress) bool {
	for _, listed := range m.NeverSigned {
		if listed.Equals(addr) {
			return isNeverSignedAccount(ctx, keepers, addr)
		}
	}
	return false
}

// canDeposit reports whether the bank send restrictions let addr send coins to the transmuter, by
// sending it no coins in a context that is discarded. An account whose deposit they would refuse,
// such as a frozen or recovery-locked account, is left alone, so that its liquidity positions and
// limit orders are not withdrawn for a deposit that cannot happen.
func canDeposit(ctx sdk.Context, keepers *keepers.AppKeepers, m WBTCMigration, addr sdk.AccAddress) bool {
	transmuter, err := sdk.AccAddressFromBech32(m.Transmuter)
	if err != nil {
		return false
	}
	cacheCtx, _ := ctx.CacheContext()
	return keepers.BankKeeper.SendCoins(cacheCtx, addr, transmuter, sdk.Coins{}) == nil
}

// isNeverSignedAccount reports whether addr is still a plain account (a base account, not a module,
// vesting or ICA host account) that is not a contract. A listed account that has since signed is a
// user account and is migrated as one.
func isNeverSignedAccount(ctx sdk.Context, keepers *keepers.AppKeepers, addr sdk.AccAddress) bool {
	if _, isBase := keepers.AccountKeeper.GetAccount(ctx, addr).(*authtypes.BaseAccount); !isBase {
		return false
	}
	return !keepers.WasmKeeper.HasContractInfo(ctx, addr)
}

// isUserAccount reports whether addr is an account controlled by a key: an existing account with a
// public key that is not a module account, an ICA host account, or a wasm contract. Accounts
// without a public key are protocol accounts (pools, CL spread reward and incentive addresses, ICA
// host accounts, contracts, and IBC transfer escrows, which are converted separately by
// convertIBCEscrows) whose balance is owed to others, or accounts that have never signed a
// transaction.
func isUserAccount(ctx sdk.Context, keepers *keepers.AppKeepers, addr sdk.AccAddress) bool {
	acc := keepers.AccountKeeper.GetAccount(ctx, addr)
	if acc == nil || acc.GetPubKey() == nil {
		return false
	}
	if _, isModule := acc.(sdk.ModuleAccountI); isModule {
		return false
	}
	if _, isICA := acc.(*icatypes.InterchainAccount); isICA {
		return false
	}
	return !keepers.WasmKeeper.HasContractInfo(ctx, addr)
}

// joinAsHolder deposits coin into the transmuter on behalf of holder and checks that holder spent
// exactly coin and received exactly the same amount of alloyedDenom in return.
func joinAsHolder(ctx sdk.Context, keepers *keepers.AppKeepers, transmuter, holder sdk.AccAddress, coin sdk.Coin, alloyedDenom string) error {
	wbtcBefore := keepers.BankKeeper.GetBalance(ctx, holder, coin.Denom).Amount
	alloyedBefore := keepers.BankKeeper.GetBalance(ctx, holder, alloyedDenom).Amount

	if _, err := keepers.ContractKeeper.Execute(ctx, transmuter, holder, []byte(`{"join_pool": {}}`), sdk.NewCoins(coin)); err != nil {
		return err
	}

	if spent := wbtcBefore.Sub(keepers.BankKeeper.GetBalance(ctx, holder, coin.Denom).Amount); !spent.Equal(coin.Amount) {
		return fmt.Errorf("spent %s %s, expected %s", spent, coin.Denom, coin.Amount)
	}
	received := keepers.BankKeeper.GetBalance(ctx, holder, alloyedDenom).Amount.Sub(alloyedBefore)
	if !received.Equal(coin.Amount) {
		return fmt.Errorf("received %s %s, expected %s", received, alloyedDenom, coin.Amount)
	}
	return nil
}

// parseAddresses parses one bech32 address per line, ignoring blank lines and lines starting with #.
func parseAddresses(list string) ([]sdk.AccAddress, error) {
	addrs := make([]sdk.AccAddress, 0, 512)
	for _, line := range strings.Split(list, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		addr, err := sdk.AccAddressFromBech32(line)
		if err != nil {
			return nil, fmt.Errorf("address %q: %w", line, err)
		}
		addrs = append(addrs, addr)
	}
	return addrs, nil
}
