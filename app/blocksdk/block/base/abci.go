package base

import (
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/osmosis-labs/osmosis/v33/app/blocksdk/block"
	"github.com/osmosis-labs/osmosis/v33/app/blocksdk/block/proposals"
	"github.com/osmosis-labs/osmosis/v33/app/blocksdk/block/utils"
)

// PrepareLane will prepare a partial proposal for the lane. It will select transactions from the
// lane respecting the selection logic of the prepareLaneHandler. It will then update the partial
// proposal with the selected transactions. If the proposal is unable to be updated, we return an
// error. The proposal will only be modified if it passes all of the invariant checks.
func (l *BaseLane) PrepareLane(
	ctx sdk.Context,
	proposal proposals.Proposal,
	next block.PrepareLanesHandler,
) (proposals.Proposal, error) {
	l.Logger().Info("preparing lane", "lane", l.Name())

	// Select transactions from the lane respecting the selection logic of the lane and the
	// max block space for the lane.
	limit := proposal.GetLaneLimits(l.cfg.MaxBlockSpace)
	txsToInclude, txsToRemove, err := l.prepareLaneHandler(ctx, proposal, limit)
	if err != nil {
		l.Logger().Error(
			"failed to prepare lane",
			"lane", l.Name(),
			"err", err,
		)

		return proposal, err
	}

	// Remove all transactions that were invalid during the creation of the partial proposal.
	if err := utils.RemoveTxsFromLane(txsToRemove, l); err != nil {
		l.Logger().Error(
			"failed to remove transactions from lane",
			"lane", l.Name(),
			"err", err,
		)
	}

	// Get the transaction info for each transaction that was selected.
	txsWithInfo := make([]utils.TxWithInfo, len(txsToInclude))
	for i, tx := range txsToInclude {
		txInfo, err := l.GetTxInfo(ctx, tx)
		if err != nil {
			l.Logger().Error(
				"failed to get tx info",
				"lane", l.Name(),
				"err", err,
			)

			return proposal, err
		}

		txsWithInfo[i] = txInfo
	}

	// Update the proposal with the selected transactions. This fails if the lane attempted to add
	// more transactions than the allocated max block space for the lane.
	if err := proposal.UpdateProposal(l, txsWithInfo); err != nil {
		l.Logger().Error(
			"failed to update proposal",
			"lane", l.Name(),
			"err", err,
			"num_txs_to_add", len(txsToInclude),
			"num_txs_to_remove", len(txsToRemove),
			"lane_max_block_size", limit.MaxTxBytes,
			"lane_max_gas_limit", limit.MaxGasLimit,
		)

		return proposal, err
	}

	l.Logger().Info(
		"lane prepared",
		"lane", l.Name(),
		"num_txs_added", len(txsToInclude),
		"num_txs_removed", len(txsToRemove),
		"lane_max_block_size", limit.MaxTxBytes,
		"lane_max_gas_limit", limit.MaxGasLimit,
	)

	return next(ctx, proposal)
}

// VerifyTx verifies that the transaction is valid respecting the ante verification logic of
// of the antehandler chain.
func (l *BaseLane) VerifyTx(ctx sdk.Context, tx sdk.Tx, simulate bool) error {
	if l.cfg.AnteHandler != nil {
		// Only write to the context if the tx does not fail.
		catchCtx, write := ctx.CacheContext()
		if _, err := l.cfg.AnteHandler(catchCtx, tx, simulate); err != nil {
			return err
		}

		write()

		return nil
	}

	return nil
}
