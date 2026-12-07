// Package distrmodule wraps the cosmos-sdk distribution module to allocate fee rewards every
// BlocksPerRewardAllocation blocks instead of every block.
//
// The osmosis-labs cosmos-sdk fork hardcodes this in x/distribution/abci.go. Owning it here leaves
// the fork's BeginBlocker unused, so the fork patch can be dropped without a change in behaviour.
// Delete the equivalence test in this package together with the fork dependency.
package distrmodule

import (
	"context"

	"github.com/cosmos/cosmos-sdk/telemetry"
	sdk "github.com/cosmos/cosmos-sdk/types"
	distr "github.com/cosmos/cosmos-sdk/x/distribution"
	distrkeeper "github.com/cosmos/cosmos-sdk/x/distribution/keeper"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
)

// BlocksPerRewardAllocation is how often fee rewards are allocated to validators and delegators.
// Fees accumulate in the fee collector in between, and the whole amount is allocated using the
// votes of the allocating block. Changing it is state machine breaking.
const BlocksPerRewardAllocation int64 = 50

// AppModule is the distribution module with BeginBlock replaced. Every other method, including
// services, genesis and invariants, is the embedded module's.
type AppModule struct {
	distr.AppModule
	keeper distrkeeper.Keeper
}

// NewAppModule wraps a distribution AppModule that was built with keeper.
func NewAppModule(module distr.AppModule, keeper distrkeeper.Keeper) AppModule {
	return AppModule{AppModule: module, keeper: keeper}
}

// BeginBlock allocates the fees collected since the last allocation, every
// BlocksPerRewardAllocation blocks, and records the block proposer on every block.
func (am AppModule) BeginBlock(ctx context.Context) error {
	return BeginBlocker(sdk.UnwrapSDKContext(ctx), am.keeper)
}

// BeginBlocker is the distribution BeginBlocker with allocation limited to every
// BlocksPerRewardAllocation blocks.
func BeginBlocker(ctx sdk.Context, k distrkeeper.Keeper) error {
	defer telemetry.ModuleMeasureSince(distrtypes.ModuleName, telemetry.Now(), telemetry.MetricKeyBeginBlocker)

	blockHeight := ctx.BlockHeight()
	if blockHeight > 1 && blockHeight%BlocksPerRewardAllocation == 0 {
		var previousTotalPower int64
		for _, voteInfo := range ctx.VoteInfos() {
			previousTotalPower += voteInfo.Validator.Power
		}
		if err := k.AllocateTokens(ctx, previousTotalPower, ctx.VoteInfos()); err != nil {
			return err
		}
	}

	// Record the proposer for the next allocation.
	consAddr := sdk.ConsAddress(ctx.BlockHeader().ProposerAddress)
	return k.SetPreviousProposerConsAddr(ctx, consAddr)
}
