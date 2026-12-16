package v33

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/osmosis-labs/osmosis/osmomath"
	"github.com/osmosis-labs/osmosis/osmoutils"
	"github.com/osmosis-labs/osmosis/v32/app/keepers"
	gammtypes "github.com/osmosis-labs/osmosis/v32/x/gamm/types"
)

// orderbookPageLimit is the page size used to list the ticks and orders of an orderbook.
const orderbookPageLimit = 100

// errOwnerNotMigrated marks a position or order whose owner the migration does not convert.
var errOwnerNotMigrated = errors.New("owner not migrated")

// WBTCPositionsResult counts the liquidity positions and limit orders withdrawn to their owners
// before the WBTC migration.
type WBTCPositionsResult struct {
	// Withdrawn is the number of gamm pool exits, CL position withdrawals and limit order
	// cancellations or claims that succeeded.
	Withdrawn int
	// Failed is the number of withdrawals that failed and were rolled back. The position or order is
	// left as it was, except that a limit order whose filled amount was claimed keeps that claim when
	// its remainder cannot be cancelled.
	Failed int
	// Skipped is the number of positions and orders left in place because their owner is not
	// migrated, such as a contract.
	Skipped int
}

// withdrawWBTCPositions withdraws, on behalf of each owner the migration converts (see
// isMigratable), the liquidity of every gamm and CL pool that holds m.WBTCDenom and the limit orders
// of the orderbooks in m.Orderbooks. The withdrawn WBTC lands in the owner's account, where the
// account migration converts it. Positions of other owners, such as contracts, are left alone.
//
// Each withdrawal runs in its own cache context: a failure is logged and rolled back without
// affecting the others. If an owner's deposit still fails after its positions were withdrawn, the
// withdrawn coins, WBTC included, stay in the owner's account. The withdrawals are best effort: if a step cannot list its positions, the
// error is logged and the other steps and the account migration still run.
func withdrawWBTCPositions(ctx sdk.Context, keepers *keepers.AppKeepers, m WBTCMigration) WBTCPositionsResult {
	var result WBTCPositionsResult
	record := func(kind string, owner sdk.AccAddress, id uint64, err error) {
		if err == errOwnerNotMigrated {
			ctx.Logger().Info("v33 upgrade: WBTC position left in place, owner not migrated", "kind", kind, "owner", owner.String(), "id", id)
			result.Skipped++
			return
		}
		if err != nil {
			ctx.Logger().Error("v33 upgrade: WBTC position withdrawal failed", "kind", kind, "owner", owner.String(), "id", id, "error", err)
			result.Failed++
			return
		}
		result.Withdrawn++
	}

	logStepError := func(step string, err error) {
		if err != nil {
			ctx.Logger().Error("v33 upgrade: WBTC position withdrawal step failed", "step", step, "error", err)
		}
	}
	logStepError("gamm", exitGammPools(ctx, keepers, m, record))
	logStepError("cl", withdrawCLPositions(ctx, keepers, m, record))
	for _, poolID := range m.Orderbooks {
		logStepError(fmt.Sprintf("orderbook %d", poolID), withdrawOrders(ctx, keepers, m, poolID, record))
	}
	return result
}

// exitGammPools exits the shares of every migratable holder of each gamm pool that holds
// m.WBTCDenom. The holders are those in the bank denom index of the share denom plus the listed
// m.LPShareHolders, since the index misses balances unchanged since it was added back. Locked
// shares are not exited.
//
// A pool refuses an exit of all its shares, so a holder of every share exits all but one share
// unit, which leaves at most one base unit of each asset in the pool.
func exitGammPools(ctx sdk.Context, keepers *keepers.AppKeepers, m WBTCMigration, record func(string, sdk.AccAddress, uint64, error)) error {
	pools, err := keepers.GAMMKeeper.GetPools(ctx)
	if err != nil {
		return fmt.Errorf("listing gamm pools: %w", err)
	}
	for _, pool := range pools {
		if !slices.Contains(pool.GetPoolDenoms(ctx), m.WBTCDenom) {
			continue
		}
		poolID := pool.GetId()
		shareDenom := gammtypes.GetPoolShareDenom(poolID)
		holders, err := collectHolders(ctx, keepers, shareDenom, m.LPShareHolders)
		if err != nil {
			return fmt.Errorf("listing holders of %s: %w", shareDenom, err)
		}
		for _, holder := range holders {
			if !isMigratable(ctx, keepers, m, holder) {
				record("gamm", holder, poolID, errOwnerNotMigrated)
				continue
			}
			shares := keepers.BankKeeper.SpendableCoin(ctx, holder, shareDenom).Amount
			if !shares.IsPositive() {
				continue
			}
			err := osmoutils.ApplyFuncIfNoErrorLogToDebug(ctx, func(cacheCtx sdk.Context) error {
				cfmmPool, err := keepers.GAMMKeeper.GetCFMMPool(cacheCtx, poolID)
				if err != nil {
					return err
				}
				exiting := shares
				if total := cfmmPool.GetTotalShares(); exiting.GTE(total) {
					exiting = total.Sub(osmomath.OneInt())
				}
				if !exiting.IsPositive() {
					return fmt.Errorf("pool %d has %s shares, none can be exited", poolID, cfmmPool.GetTotalShares())
				}
				_, err = keepers.GAMMKeeper.ExitPool(cacheCtx, holder, poolID, exiting, sdk.Coins{})
				return err
			})
			record("gamm", holder, poolID, err)
		}
	}
	return nil
}

// withdrawCLPositions withdraws the full liquidity of every position of a migratable owner in each
// CL pool that has m.WBTCDenom as one of its tokens. A withdrawal also pays out the position's spread
// rewards and incentives. A position backed by a lock that has not matured cannot be withdrawn, and
// is counted as failed.
func withdrawCLPositions(ctx sdk.Context, keepers *keepers.AppKeepers, m WBTCMigration, record func(string, sdk.AccAddress, uint64, error)) error {
	pools, err := keepers.ConcentratedLiquidityKeeper.GetPools(ctx)
	if err != nil {
		return fmt.Errorf("listing CL pools: %w", err)
	}
	for _, pool := range pools {
		if !slices.Contains(pool.GetPoolDenoms(ctx), m.WBTCDenom) {
			continue
		}
		positionIDs, err := keepers.ConcentratedLiquidityKeeper.GetPositionIDsByPoolID(ctx, pool.GetId())
		if err != nil {
			return fmt.Errorf("listing positions of CL pool %d: %w", pool.GetId(), err)
		}
		for _, positionID := range positionIDs {
			position, err := keepers.ConcentratedLiquidityKeeper.GetPosition(ctx, positionID)
			if err != nil {
				return fmt.Errorf("reading CL position %d: %w", positionID, err)
			}
			owner, err := sdk.AccAddressFromBech32(position.Address)
			if err != nil {
				return fmt.Errorf("owner of CL position %d: %w", positionID, err)
			}
			if !isMigratable(ctx, keepers, m, owner) {
				record("cl", owner, positionID, errOwnerNotMigrated)
				continue
			}
			err = osmoutils.ApplyFuncIfNoErrorLogToDebug(ctx, func(cacheCtx sdk.Context) error {
				_, _, err := keepers.ConcentratedLiquidityKeeper.WithdrawPosition(cacheCtx, owner, positionID, position.Liquidity)
				return err
			})
			record("cl", owner, positionID, err)
		}
	}
	return nil
}

// orderbookOrder is a limit order as listed by the orderbook contract.
type orderbookOrder struct {
	TickID  int64  `json:"tick_id"`
	OrderID uint64 `json:"order_id"`
	Owner   string `json:"owner"`
}

// withdrawOrders cancels, as its owner, every limit order of a migratable owner in the orderbook
// pool poolID, which refunds its amount. An order that is partly or fully filled cannot be
// cancelled, so its filled amount is claimed first and what is left of it is then cancelled. An
// error is returned if poolID is not an orderbook that trades m.WBTCDenom.
func withdrawOrders(ctx sdk.Context, keepers *keepers.AppKeepers, m WBTCMigration, poolID uint64, record func(string, sdk.AccAddress, uint64, error)) error {
	pool, err := keepers.CosmwasmPoolKeeper.GetPoolById(ctx, poolID)
	if err != nil {
		return fmt.Errorf("orderbook pool %d: %w", poolID, err)
	}
	contract, err := sdk.AccAddressFromBech32(pool.GetContractAddress())
	if err != nil {
		return fmt.Errorf("orderbook pool %d contract: %w", poolID, err)
	}
	var denoms struct {
		BaseDenom  string `json:"base_denom"`
		QuoteDenom string `json:"quote_denom"`
	}
	if err := querySmart(ctx, keepers, contract, `{"denoms": {}}`, &denoms); err != nil {
		return fmt.Errorf("orderbook pool %d: %w", poolID, err)
	}
	if denoms.BaseDenom != m.WBTCDenom && denoms.QuoteDenom != m.WBTCDenom {
		return fmt.Errorf("orderbook pool %d trades %s/%s, not %s", poolID, denoms.BaseDenom, denoms.QuoteDenom, m.WBTCDenom)
	}

	orders, err := listOrders(ctx, keepers, contract)
	if err != nil {
		return fmt.Errorf("orderbook pool %d: %w", poolID, err)
	}
	for _, order := range orders {
		owner, err := sdk.AccAddressFromBech32(order.Owner)
		if err != nil {
			return fmt.Errorf("orderbook pool %d order %d owner: %w", poolID, order.OrderID, err)
		}
		if !isMigratable(ctx, keepers, m, owner) {
			record("orderbook", owner, order.OrderID, errOwnerNotMigrated)
			continue
		}
		ids := map[string]any{"tick_id": order.TickID, "order_id": order.OrderID}
		execute := func(method string) error {
			return osmoutils.ApplyFuncIfNoErrorLogToDebug(ctx, func(cacheCtx sdk.Context) error {
				return executeAs(cacheCtx, keepers, contract, owner, method, ids)
			})
		}
		err = execute("cancel_limit")
		if cancelErr := err; cancelErr != nil {
			// The claim pays out the filled amount and keeps the order only if part of it is still
			// unfilled; that part can then be cancelled. A claim that succeeded is kept even if the
			// cancel then fails, and the order left open is logged so that it can be reconciled.
			if err = execute("claim_limit"); err != nil {
				err = errors.Join(cancelErr, err)
			} else if exists, qerr := orderExists(ctx, keepers, contract, order); qerr != nil {
				err = qerr
			} else if exists {
				if err = execute("cancel_limit"); err != nil {
					ctx.Logger().Error("v33 upgrade: WBTC order claimed, remainder left open", "pool_id", poolID,
						"tick_id", order.TickID, "order_id", order.OrderID, "owner", owner.String(), "error", err)
				}
			}
		}
		record("orderbook", owner, order.OrderID, err)
	}
	return nil
}

// orderExists reports whether order is still open in the orderbook contract.
func orderExists(ctx sdk.Context, keepers *keepers.AppKeepers, contract sdk.AccAddress, order orderbookOrder) (bool, error) {
	query, err := json.Marshal(map[string]any{"orders_by_tick": map[string]any{"tick_id": order.TickID, "start_from": order.OrderID, "limit": 1}})
	if err != nil {
		return false, err
	}
	var page struct {
		Orders []orderbookOrder `json:"orders"`
	}
	if err := querySmart(ctx, keepers, contract, string(query), &page); err != nil {
		return false, err
	}
	return len(page.Orders) > 0 && page.Orders[0].OrderID == order.OrderID, nil
}

// listOrders returns every open order of the orderbook contract, tick by tick.
func listOrders(ctx sdk.Context, keepers *keepers.AppKeepers, contract sdk.AccAddress) ([]orderbookOrder, error) {
	var tickIDs []int64
	var startFrom *int64
	for {
		query, err := json.Marshal(map[string]any{"all_ticks": map[string]any{"start_from": startFrom, "limit": orderbookPageLimit}})
		if err != nil {
			return nil, err
		}
		var page struct {
			Ticks []struct {
				TickID int64 `json:"tick_id"`
			} `json:"ticks"`
		}
		if err := querySmart(ctx, keepers, contract, string(query), &page); err != nil {
			return nil, err
		}
		added := 0
		for _, tick := range page.Ticks {
			// start_from is inclusive, so the first tick of a later page was already listed.
			if len(tickIDs) > 0 && tick.TickID <= tickIDs[len(tickIDs)-1] {
				continue
			}
			tickIDs = append(tickIDs, tick.TickID)
			added++
		}
		if len(page.Ticks) < orderbookPageLimit || added == 0 {
			break
		}
		last := tickIDs[len(tickIDs)-1]
		startFrom = &last
	}

	var orders []orderbookOrder
	for _, tickID := range tickIDs {
		var startFrom *uint64
		for {
			query, err := json.Marshal(map[string]any{"orders_by_tick": map[string]any{"tick_id": tickID, "start_from": startFrom, "limit": orderbookPageLimit}})
			if err != nil {
				return nil, err
			}
			var page struct {
				Orders []orderbookOrder `json:"orders"`
			}
			if err := querySmart(ctx, keepers, contract, string(query), &page); err != nil {
				return nil, err
			}
			added := 0
			for _, order := range page.Orders {
				// start_from is inclusive, so the first order of a later page was already listed.
				if startFrom != nil && order.OrderID <= *startFrom {
					continue
				}
				orders = append(orders, order)
				added++
			}
			if len(page.Orders) < orderbookPageLimit || added == 0 {
				break
			}
			last := orders[len(orders)-1].OrderID
			startFrom = &last
		}
	}
	return orders, nil
}

// executeAs executes {method: args} on contract with sender as the caller and no funds.
func executeAs(ctx sdk.Context, keepers *keepers.AppKeepers, contract, sender sdk.AccAddress, method string, args any) error {
	msg, err := json.Marshal(map[string]any{method: args})
	if err != nil {
		return err
	}
	_, err = keepers.ContractKeeper.Execute(ctx, contract, sender, msg, nil)
	return err
}
