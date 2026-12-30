package v34

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	icatypes "github.com/cosmos/ibc-go/v8/modules/apps/27-interchain-accounts/types"

	"github.com/osmosis-labs/osmosis/osmomath"
	"github.com/osmosis-labs/osmosis/osmoutils"
	"github.com/osmosis-labs/osmosis/v33/app/keepers"
	v3 "github.com/osmosis-labs/osmosis/v33/x/cosmwasmpool/cosmwasm/msg/v3"
)

// nobleUSDCUnindexedHolders lists the Noble USDC holders that the bank denom index does not list.
// The file is a placeholder until cmd/wbtc-holder-scan (--issuer="") is run against a mainnet export.
//
//go:embed noble_usdc_unindexed_holders.txt
var nobleUSDCUnindexedHolders string

// nobleUSDCNeverSignedHolders lists the Noble USDC holders on osmosis-1 that have never signed a
// transaction, so their account has no public key. Each must be verified to be a plain account
// owned by a key: not a module account, contract, pool, ICA host account or IBC transfer escrow.
// The file is a placeholder until cmd/wbtc-holder-scan (--issuer="") is run against a mainnet export.
//
//go:embed noble_usdc_never_signed_holders.txt
var nobleUSDCNeverSignedHolders string

// Bounds on contract responses. A longer list may be truncated, and a truncated corrupted-denom
// list could hide the denom being migrated, so the migration is skipped instead.
const (
	maxListedAssetConfigs = 64
	maxCorruptedDenoms    = 64
)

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

// AlloyMigration configures MigrateToAlloy for one denom deposited into an alloy transmuter.
type AlloyMigration struct {
	// Name identifies the migration in logs.
	Name string
	// Transmuter is the alloy transmuter the denom is deposited into.
	Transmuter string
	// Admin is the optional admin of Transmuter. When set, the migration lifts Denom's limiters
	// as this account while it deposits and restores them afterwards in an all-or-nothing cache
	// context. When empty, limiter lifting is skipped.
	Admin sdk.AccAddress
	// Denom is the denom migrated.
	Denom string
	// AlloyedDenom is the denom Transmuter mints. Each holder must receive exactly the amount of
	// Denom it deposited, which requires the two denoms to share a normalization factor.
	AlloyedDenom string
	// Excluded accounts are never migrated.
	Excluded []sdk.AccAddress
	// UnindexedHolders are holders of Denom that the bank denom index does not list.
	UnindexedHolders []sdk.AccAddress
	// NeverSigned are accounts without a public key that are migrated like user accounts, as long as
	// they are still plain accounts that are not contracts (see isNeverSignedAccount). Other accounts
	// without a public key are never migrated.
	NeverSigned []sdk.AccAddress
	// MaxHolders bounds the holder list. More holders than this skips the migration.
	MaxHolders int
}

// AlloyMigrationResult summarizes one alloy migration.
type AlloyMigrationResult struct {
	// Migrated is the number of accounts whose denom was deposited into the transmuter.
	Migrated int
	// Skipped is the number of holders that are excluded, are not eligible accounts, or have no
	// spendable balance of the denom.
	Skipped int
	// Failed is the number of eligible accounts whose deposit failed and was rolled back.
	Failed int
	// Total is the amount of the denom deposited into the transmuter.
	Total osmomath.Int
}

// nobleUSDCMigrationBuilder builds the osmosis-1 Noble USDC migration. Swappable in tests.
var nobleUSDCMigrationBuilder = mainnetNobleUSDCMigration

// migrateNobleUSDCAndLog runs the mainnet Noble USDC migration and logs the outcome. A pre-flight
// failure or any other error is logged and skipped. It never returns an error, so the migration
// cannot halt the v34 upgrade.
func migrateNobleUSDCAndLog(ctx sdk.Context, keepers *keepers.AppKeepers) {
	m, err := nobleUSDCMigrationBuilder(ctx, keepers)
	if err != nil {
		ctx.Logger().Error("v34 upgrade: alloy migration skipped", "name", m.Name, "error", err)
		return
	}
	result, err := MigrateToAlloy(ctx, keepers, m)
	if err != nil {
		ctx.Logger().Error("v34 upgrade: alloy migration skipped", "name", m.Name, "error", err)
		return
	}
	ctx.Logger().Info("v34 upgrade: alloy migration finished",
		"name", m.Name, "migrated", result.Migrated, "skipped", result.Skipped, "failed", result.Failed,
		"total", sdk.NewCoin(m.Denom, result.Total).String())
}

// mainnetNobleUSDCMigration returns the osmosis-1 Noble USDC migration. Noble USDC is an IBC
// voucher, so there is no issuer to query. Exclusions are the explicit nobleUSDCExcludedBech32 list.
func mainnetNobleUSDCMigration(_ sdk.Context, _ *keepers.AppKeepers) (AlloyMigration, error) {
	unindexed, err := parseAddresses(nobleUSDCUnindexedHolders, MaxNobleUSDCHoldersToMigrate)
	if err != nil {
		return AlloyMigration{Name: "Noble USDC to allUSDC"}, fmt.Errorf("unindexed Noble USDC holders: %w", err)
	}
	neverSigned, err := parseAddresses(nobleUSDCNeverSignedHolders, MaxNobleUSDCHoldersToMigrate)
	if err != nil {
		return AlloyMigration{Name: "Noble USDC to allUSDC"}, fmt.Errorf("never-signed Noble USDC holders: %w", err)
	}
	excluded, err := accAddressesFromBech32("excluded Noble USDC account", nobleUSDCExcludedBech32)
	if err != nil {
		return AlloyMigration{Name: "Noble USDC to allUSDC"}, err
	}
	return AlloyMigration{
		Name:             "Noble USDC to allUSDC",
		Transmuter:       AllUSDCTransmuterAddress,
		Denom:            NobleUSDCDenom,
		AlloyedDenom:     AllUSDCDenom,
		Excluded:         excluded,
		UnindexedHolders: unindexed,
		NeverSigned:      neverSigned,
		MaxHolders:       MaxNobleUSDCHoldersToMigrate,
	}, nil
}

// accAddressesFromBech32 parses a configured address list.
func accAddressesFromBech32(label string, list []string) ([]sdk.AccAddress, error) {
	addrs := make([]sdk.AccAddress, 0, len(list))
	for _, bech32 := range list {
		addr, err := sdk.AccAddressFromBech32(bech32)
		if err != nil {
			return nil, fmt.Errorf("%s %q: %w", label, bech32, err)
		}
		addrs = append(addrs, addr)
	}
	return addrs, nil
}

// MigrateToAlloy deposits the spendable balance of m.Denom of every eligible account into the alloy
// transmuter with join_pool, executed as the account, so the account receives the alloyed denom in
// return. An eligible account is not excluded and is either a user account (see isUserAccount) or a
// listed never-signed plain account (see isNeverSignedAccount). Each deposit runs in its own cache
// context: a failed deposit is logged and rolled back without affecting the others.
//
// If m.Admin is non-empty, the migration verifies m.Admin is the transmuter's admin, lifts m.Denom's
// limiters before depositing, and restores their configured bounds afterwards, all within a single
// cache context so the limiters are never left lifted.
//
// An error is returned, with no state changed, if the transmuter fails pre-flight, there are more
// than m.MaxHolders holders, or (when m.Admin is set) limiter lifting/restoring fails.
func MigrateToAlloy(ctx sdk.Context, keepers *keepers.AppKeepers, m AlloyMigration) (AlloyMigrationResult, error) {
	noResult := AlloyMigrationResult{Total: osmomath.ZeroInt()}
	if err := m.validate(); err != nil {
		return noResult, err
	}
	transmuterAddr, err := sdk.AccAddressFromBech32(m.Transmuter)
	if err != nil {
		return noResult, fmt.Errorf("transmuter address: %w", err)
	}
	if err := checkTransmuter(ctx, keepers, transmuterAddr, m.Denom, m.AlloyedDenom); err != nil {
		return noResult, err
	}

	extraHolders := make([]sdk.AccAddress, 0, len(m.UnindexedHolders)+len(m.NeverSigned))
	extraHolders = append(extraHolders, m.UnindexedHolders...)
	extraHolders = append(extraHolders, m.NeverSigned...)

	if len(m.Admin) == 0 {
		// Collect the holders before changing any balance, since every deposit updates the denom index.
		holders, err := collectHolders(ctx, keepers, m.Denom, extraHolders, m.MaxHolders)
		if err != nil {
			return noResult, err
		}
		return joinHolders(ctx, keepers, m, transmuterAddr, holders), nil
	}

	if err := checkTransmuterAdmin(ctx, keepers, transmuterAddr, m.Admin); err != nil {
		return noResult, err
	}
	limiters, err := denomLimiters(ctx, keepers, transmuterAddr, m.Denom)
	if err != nil {
		return noResult, err
	}

	var result AlloyMigrationResult
	err = osmoutils.ApplyFuncIfNoError(ctx, func(cacheCtx sdk.Context) error {
		// Collect the holders before changing any balance, since every deposit updates the denom index.
		holders, err := collectHolders(cacheCtx, keepers, m.Denom, extraHolders, m.MaxHolders)
		if err != nil {
			return err
		}
		if err := setLimiterBounds(cacheCtx, keepers, transmuterAddr, m.Admin, m.Denom, limiters, true); err != nil {
			return fmt.Errorf("lifting %s limiters: %w", m.Denom, err)
		}
		result = joinHolders(cacheCtx, keepers, m, transmuterAddr, holders)
		if err := setLimiterBounds(cacheCtx, keepers, transmuterAddr, m.Admin, m.Denom, limiters, false); err != nil {
			return fmt.Errorf("restoring %s limiters: %w", m.Denom, err)
		}
		return nil
	})
	if err != nil {
		return noResult, err
	}
	return result, nil
}

// validate checks the migration config before any query or state change.
func (m AlloyMigration) validate() error {
	if m.Name == "" {
		return errors.New("migration name is empty")
	}
	if m.Denom == "" || m.AlloyedDenom == "" {
		return errors.New("migration denom is empty")
	}
	if m.Denom == m.AlloyedDenom {
		return fmt.Errorf("denom and alloyed denom are both %s", m.Denom)
	}
	if m.MaxHolders <= 0 {
		return errors.New("max holders must be positive")
	}
	return nil
}

// joinHolders deposits each eligible holder's spendable balance. A failed deposit is rolled back.
func joinHolders(ctx sdk.Context, keepers *keepers.AppKeepers, m AlloyMigration, transmuter sdk.AccAddress, holders []sdk.AccAddress) AlloyMigrationResult {
	result := AlloyMigrationResult{Total: osmomath.ZeroInt()}
	excluded := make(map[string]struct{}, len(m.Excluded))
	for _, addr := range m.Excluded {
		excluded[string(addr)] = struct{}{}
	}
	neverSigned := make(map[string]struct{}, len(m.NeverSigned))
	for _, addr := range m.NeverSigned {
		neverSigned[string(addr)] = struct{}{}
	}
	for _, holder := range holders {
		if _, isExcluded := excluded[string(holder)]; isExcluded {
			result.Skipped++
			continue
		}
		if !isUserAccount(ctx, keepers, holder) && !isListedNeverSigned(neverSigned, ctx, keepers, holder) {
			result.Skipped++
			continue
		}
		coin := keepers.BankKeeper.SpendableCoin(ctx, holder, m.Denom)
		if !coin.IsPositive() {
			result.Skipped++
			continue
		}
		err := osmoutils.ApplyFuncIfNoErrorLogToDebug(ctx, func(cacheCtx sdk.Context) error {
			return joinAsHolder(cacheCtx, keepers, transmuter, holder, coin, m.AlloyedDenom)
		})
		if err != nil {
			ctx.Logger().Error("v34 upgrade: alloy migration failed for account",
				"name", m.Name, "address", holder.String(), "amount", coin.String(), "error", err)
			result.Failed++
			continue
		}
		result.Migrated++
		result.Total = result.Total.Add(coin.Amount)
	}
	return result
}

// isListedNeverSigned reports whether addr is in neverSigned and still a plain non-contract account.
func isListedNeverSigned(neverSigned map[string]struct{}, ctx sdk.Context, keepers *keepers.AppKeepers, addr sdk.AccAddress) bool {
	if _, ok := neverSigned[string(addr)]; !ok {
		return false
	}
	return isNeverSignedAccount(ctx, keepers, addr)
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

// checkTransmuter returns an error unless transmuter is a contract that can take denom 1:1 into
// alloyedDenom: both denoms are listed, their normalization factors are equal, the pool is active,
// and denom is not corrupted. Any failure means the caller must not change state.
func checkTransmuter(ctx sdk.Context, keepers *keepers.AppKeepers, transmuter sdk.AccAddress, denom, alloyedDenom string) error {
	if !keepers.WasmKeeper.HasContractInfo(ctx, transmuter) {
		return fmt.Errorf("transmuter %s is not a contract", transmuter)
	}
	denomFactor, alloyedFactor, err := transmuterNormalization(ctx, keepers, transmuter, denom, alloyedDenom)
	if err != nil {
		return err
	}
	if !denomFactor.Equal(alloyedFactor) {
		return fmt.Errorf("normalization factor of %s (%s) does not equal %s (%s)", denom, denomFactor, alloyedDenom, alloyedFactor)
	}
	if err := transmuterMustBeActive(ctx, keepers, transmuter); err != nil {
		return err
	}
	return denomMustNotBeCorrupted(ctx, keepers, transmuter, denom)
}

// transmuterNormalization reads list_asset_configs and returns the normalization factors of denom
// and alloyedDenom. Both must be listed.
func transmuterNormalization(ctx sdk.Context, keepers *keepers.AppKeepers, transmuter sdk.AccAddress, denom, alloyedDenom string) (osmomath.Int, osmomath.Int, error) {
	var resp v3.ListAssetConfigsResponse
	if err := querySmart(ctx, keepers, transmuter, `{"list_asset_configs": {}}`, &resp); err != nil {
		return osmomath.Int{}, osmomath.Int{}, err
	}
	if len(resp.AssetConfigs) > maxListedAssetConfigs {
		return osmomath.Int{}, osmomath.Int{}, fmt.Errorf("transmuter %s returned %d asset configs", transmuter, len(resp.AssetConfigs))
	}
	denomFactor, ok, err := normalizationFactor(resp.AssetConfigs, denom)
	if err != nil || !ok {
		if err != nil {
			return osmomath.Int{}, osmomath.Int{}, err
		}
		return osmomath.Int{}, osmomath.Int{}, fmt.Errorf("transmuter %s does not list %s", transmuter, denom)
	}
	alloyedFactor, ok, err := normalizationFactor(resp.AssetConfigs, alloyedDenom)
	if err != nil || !ok {
		if err != nil {
			return osmomath.Int{}, osmomath.Int{}, err
		}
		return osmomath.Int{}, osmomath.Int{}, fmt.Errorf("transmuter %s does not list %s", transmuter, alloyedDenom)
	}
	return denomFactor, alloyedFactor, nil
}

// normalizationFactor returns the listed factor for denom. ok is false when denom is absent.
func normalizationFactor(configs []v3.AssetConfig, denom string) (osmomath.Int, bool, error) {
	for _, config := range configs {
		if config.Denom != denom {
			continue
		}
		factor, ok := osmomath.NewIntFromString(config.NormalizationFactor)
		if !ok || !factor.IsPositive() {
			return osmomath.Int{}, false, fmt.Errorf("normalization factor of %s is not a positive integer: %q", denom, config.NormalizationFactor)
		}
		return factor, true, nil
	}
	return osmomath.Int{}, false, nil
}

// transmuterMustBeActive returns an error unless the transmuter reports is_active.
func transmuterMustBeActive(ctx sdk.Context, keepers *keepers.AppKeepers, transmuter sdk.AccAddress) error {
	var resp struct {
		IsActive bool `json:"is_active"`
	}
	if err := querySmart(ctx, keepers, transmuter, `{"is_active": {}}`, &resp); err != nil {
		return err
	}
	if !resp.IsActive {
		return fmt.Errorf("transmuter %s is not active", transmuter)
	}
	return nil
}

// denomMustNotBeCorrupted returns an error when denom is in get_corrupted_denoms.
func denomMustNotBeCorrupted(ctx sdk.Context, keepers *keepers.AppKeepers, transmuter sdk.AccAddress, denom string) error {
	var resp struct {
		CorruptedDenoms []string `json:"corrupted_denoms"`
	}
	if err := querySmart(ctx, keepers, transmuter, `{"get_corrupted_denoms": {}}`, &resp); err != nil {
		return err
	}
	if len(resp.CorruptedDenoms) > maxCorruptedDenoms {
		return fmt.Errorf("transmuter %s returned %d corrupted denoms", transmuter, len(resp.CorruptedDenoms))
	}
	for _, corrupted := range resp.CorruptedDenoms {
		if corrupted == denom {
			return fmt.Errorf("transmuter %s lists %s as corrupted", transmuter, denom)
		}
	}
	return nil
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
// denom. It returns an error if there are more than maxHolders.
func collectHolders(ctx sdk.Context, keepers *keepers.AppKeepers, denom string, unindexed []sdk.AccAddress, maxHolders int) ([]sdk.AccAddress, error) {
	holders := make([]sdk.AccAddress, 0, holderCapHint(maxHolders))
	seen := make(map[string]struct{}, holderCapHint(maxHolders))
	add := func(addr sdk.AccAddress) error {
		if _, ok := seen[string(addr)]; ok {
			return nil
		}
		if len(holders) == maxHolders {
			return fmt.Errorf("more than %d holders of %s", maxHolders, denom)
		}
		seen[string(addr)] = struct{}{}
		holders = append(holders, addr)
		return nil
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
		if err := add(pk.K1()); err != nil {
			return nil, err
		}
	}

	for _, addr := range unindexed {
		if keepers.BankKeeper.GetBalance(ctx, addr, denom).IsZero() {
			continue
		}
		if err := add(addr); err != nil {
			return nil, err
		}
	}
	return holders, nil
}

// holderCapHint is the initial capacity for a holder collection, capped so a large MaxHolders does
// not allocate up front.
func holderCapHint(maxHolders int) int {
	if maxHolders < 2048 {
		return maxHolders
	}
	return 2048
}

// isUserAccount reports whether addr is an account controlled by a key: an existing account with a
// public key that is not a module account, an ICA host account, or a wasm contract.
//
// Accounts without a public key are skipped unless explicitly listed in NeverSigned. That includes
// protocol accounts (pools, IBC escrows, CL spread-reward and incentive addresses, ICA host
// accounts, contracts) and accounts that have never sent a transaction.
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
	denomBefore := keepers.BankKeeper.GetBalance(ctx, holder, coin.Denom).Amount
	alloyedBefore := keepers.BankKeeper.GetBalance(ctx, holder, alloyedDenom).Amount

	if _, err := keepers.ContractKeeper.Execute(ctx, transmuter, holder, []byte(`{"join_pool": {}}`), sdk.NewCoins(coin)); err != nil {
		return err
	}

	spent := denomBefore.Sub(keepers.BankKeeper.GetBalance(ctx, holder, coin.Denom).Amount)
	if !spent.Equal(coin.Amount) {
		return fmt.Errorf("spent %s %s, expected %s", spent, coin.Denom, coin.Amount)
	}
	received := keepers.BankKeeper.GetBalance(ctx, holder, alloyedDenom).Amount.Sub(alloyedBefore)
	if !received.Equal(coin.Amount) {
		return fmt.Errorf("received %s %s, expected %s", received, alloyedDenom, coin.Amount)
	}
	return nil
}

// parseAddresses parses one bech32 address per line, ignoring blank lines and lines starting with #.
// It returns an error if there are more than maxAddresses.
func parseAddresses(list string, maxAddresses int) ([]sdk.AccAddress, error) {
	addrs := make([]sdk.AccAddress, 0, holderCapHint(maxAddresses))
	for _, line := range strings.Split(list, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(addrs) == maxAddresses {
			return nil, errors.New("too many addresses")
		}
		addr, err := sdk.AccAddressFromBech32(line)
		if err != nil {
			return nil, fmt.Errorf("address %q: %w", line, err)
		}
		addrs = append(addrs, addr)
	}
	return addrs, nil
}
