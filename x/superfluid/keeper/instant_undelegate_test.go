package keeper_test

import (
	"bytes"
	"fmt"

	storetypes "cosmossdk.io/store/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/osmosis-labs/osmosis/osmomath"
)

// TestInstantUndelegateMatchesFork checks that the superfluid copy of InstantUndelegate behaves exactly
// like the staking keeper method of the osmosis-labs cosmos-sdk fork: same return values, same events
// and the same writes to every store. Delete this test together with the fork dependency.
func (s *KeeperTestSuite) TestInstantUndelegateMatchesFork() {
	delegated := osmomath.NewInt(1_000_000)
	tests := map[string]struct {
		status     stakingtypes.BondStatus
		sharesFn   func(delShares osmomath.Dec) osmomath.Dec
		unknownVal bool
	}{
		"bonded, partial":            {status: stakingtypes.Bonded, sharesFn: func(d osmomath.Dec) osmomath.Dec { return d.QuoInt64(3) }},
		"bonded, full":               {status: stakingtypes.Bonded, sharesFn: func(d osmomath.Dec) osmomath.Dec { return d }},
		"unbonded, partial":          {status: stakingtypes.Unbonded, sharesFn: func(d osmomath.Dec) osmomath.Dec { return d.QuoInt64(7) }},
		"unbonding, full":            {status: stakingtypes.Unbonding, sharesFn: func(d osmomath.Dec) osmomath.Dec { return d }},
		"more shares than delegated": {status: stakingtypes.Bonded, sharesFn: func(d osmomath.Dec) osmomath.Dec { return d.MulInt64(2) }},
		"unknown validator":          {status: stakingtypes.Bonded, sharesFn: func(d osmomath.Dec) osmomath.Dec { return d }, unknownVal: true},
	}

	for name, tc := range tests {
		s.Run(name, func() {
			s.SetupTest()
			valAddr := s.SetupValidator(tc.status)
			delAddr := s.TestAccs[0]
			bondDenom, err := s.App.StakingKeeper.BondDenom(s.Ctx)
			s.Require().NoError(err)
			s.FundAcc(delAddr, sdk.NewCoins(sdk.NewCoin(bondDenom, delegated)))

			validator, err := s.App.StakingKeeper.GetValidator(s.Ctx, valAddr)
			s.Require().NoError(err)
			delShares, err := s.App.StakingKeeper.Delegate(s.Ctx, delAddr, delegated, stakingtypes.Unbonded, validator, true)
			s.Require().NoError(err)
			shares := tc.sharesFn(delShares)
			if tc.unknownVal {
				valAddr = sdk.ValAddress(bytes.Repeat([]byte{0xAB}, 20))
			}

			forkCtx, forkStore := s.branch()
			forkCoins, forkErr := s.App.StakingKeeper.InstantUndelegate(forkCtx, delAddr, valAddr, shares)

			localCtx, localStore := s.branch()
			localCoins, localErr := s.App.SuperfluidKeeper.InstantUndelegate(localCtx, delAddr, valAddr, shares)

			s.Require().Equal(fmt.Sprint(forkErr), fmt.Sprint(localErr))
			s.Require().Equal(forkCoins.String(), localCoins.String())
			s.Require().Equal(forkCtx.EventManager().Events(), localCtx.EventManager().Events())
			s.requireSameStores(forkStore, localStore)
		})
	}
}

// branch returns a context on a fresh branch of the current state, with its own event manager.
func (s *KeeperTestSuite) branch() (sdk.Context, storetypes.CacheMultiStore) {
	ms := s.Ctx.MultiStore().CacheMultiStore()
	return s.Ctx.WithMultiStore(ms).WithEventManager(sdk.NewEventManager()), ms
}

func (s *KeeperTestSuite) requireSameStores(a, b storetypes.CacheMultiStore) {
	for name, key := range s.App.GetKVStoreKey() {
		itA := a.GetKVStore(key).Iterator(nil, nil)
		itB := b.GetKVStore(key).Iterator(nil, nil)
		for ; itA.Valid(); itA.Next() {
			s.Require().True(itB.Valid(), "store %s: extra key %X in fork branch", name, itA.Key())
			s.Require().Equal(itA.Key(), itB.Key(), "store %s: key mismatch", name)
			s.Require().Equal(itA.Value(), itB.Value(), "store %s: value mismatch at %X", name, itA.Key())
			itB.Next()
		}
		s.Require().False(itB.Valid(), "store %s: extra key in superfluid branch", name)
		s.Require().NoError(itA.Close())
		s.Require().NoError(itB.Close())
	}
}
