package keeper

import (
	"github.com/osmosis-labs/osmosis/osmomath"

	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

// instantUndelegate unbonds sharesAmount of the delegation from delAddr to valAddr and returns the
// tokens to delAddr immediately, skipping the unbonding queue: no UnbondingDelegationEntry is created.
//
// It is a copy of the InstantUndelegate method that the osmosis-labs cosmos-sdk fork adds to the
// staking keeper (osmo-v30/0.50.14, x/staking/keeper/delegation.go), moved here so that superfluid no
// longer depends on the fork. Its behaviour, including error values and the order of state writes,
// must stay identical to the fork's, since it runs in consensus.
func (k Keeper) instantUndelegate(
	ctx sdk.Context, delAddr sdk.AccAddress, valAddr sdk.ValAddress, sharesAmount osmomath.Dec,
) (sdk.Coins, error) {
	validator, err := k.sk.GetValidator(ctx, valAddr)
	if err != nil {
		return nil, stakingtypes.ErrNoDelegatorForAddress
	}

	returnAmount, err := k.sk.Unbond(ctx, delAddr, valAddr, sharesAmount)
	if err != nil {
		return nil, err
	}

	stakingParams, err := k.sk.GetParams(ctx)
	if err != nil {
		return nil, err
	}

	res := sdk.NewCoins(sdk.NewCoin(stakingParams.BondDenom, returnAmount))

	moduleName := stakingtypes.NotBondedPoolName
	if validator.IsBonded() {
		moduleName = stakingtypes.BondedPoolName
	}
	if err := k.bk.UndelegateCoinsFromModuleToAccount(ctx, moduleName, delAddr, res); err != nil {
		return nil, err
	}
	return res, nil
}
