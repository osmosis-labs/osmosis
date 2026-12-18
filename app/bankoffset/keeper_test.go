package bankoffset_test

import (
	"testing"

	"github.com/stretchr/testify/suite"

	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/query"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	"github.com/osmosis-labs/osmosis/v33/app/apptesting"
	"github.com/osmosis-labs/osmosis/v33/app/bankoffset"
)

type BankOffsetTestSuite struct {
	apptesting.KeeperTestHelper
}

func TestBankOffsetTestSuite(t *testing.T) {
	suite.Run(t, new(BankOffsetTestSuite))
}

// Denoms used by the tests: supplied ones in denom order, then one with no supply.
var (
	suppliedDenoms = []string{"aaa", "ibc/27394FB092D2ECCD56123C74F36E4C1F926001CEADA9CA97EA622B25F41E5EB2", "uion", "uosmo", "zzz"}
	allDenoms      = append(append([]string{}, suppliedDenoms...), "nosupply")
)

// TestKeyMatchesFork pins the store prefix to the fork's, which is what makes the move free of
// any state migration.
func (s *BankOffsetTestSuite) TestKeyMatchesFork() {
	s.Require().Equal([]byte{0x58}, []byte(bankoffset.SupplyOffsetKey))
	s.Require().Equal([]byte(banktypes.SupplyOffsetKey), []byte(bankoffset.SupplyOffsetKey))
}

// TestKeeperMatchesFork applies the same offset changes with the fork's bank keeper and with the
// in-tree keeper on two branches of the same state, and requires identical results, gas and store
// writes after every step. Delete this test together with the fork dependency.
func (s *BankOffsetTestSuite) TestKeeperMatchesFork() {
	s.Setup()
	s.fundSupply()

	steps := []struct {
		denom  string
		amount int64
	}{
		{"uosmo", 1_000},
		{"uosmo", -250},
		{"uosmo", -750},              // back to zero: the key is deleted
		{"aaa", 5},                   // positive offset
		{"nosupply", 7},              // offset of a denom with no supply
		{"zzz", -10},                 // partial negative offset
		{"aaa", 0},                   // adding zero to a non-zero offset
		{"unknown", 0},               // adding zero to no offset
		{"zzz", -2_000_000_000 + 10}, // below minus the supply: supply with offset clamps to zero
		{"zzz", 1_000_000_000},       // exactly minus the supply: supply with offset is zero
		{"zzz", 1_000_000_000 - 100}, // positive again
		{"uion", -1_000},             // a denom the test app already has a supply of
		{"ibc/27394FB092D2ECCD56123C74F36E4C1F926001CEADA9CA97EA622B25F41E5EB2", 3},
	}

	forkCtx, forkStore := branch(s.Ctx)
	localCtx, localStore := branch(s.Ctx)
	fork, local := s.App.BankKeeper, s.App.SupplyOffsetKeeper
	for i, step := range steps {
		amount := math.NewInt(step.amount)
		s.requireSameGas(i, "AddSupplyOffset", forkCtx, localCtx,
			func() { fork.AddSupplyOffset(forkCtx, step.denom, amount) },
			func() { local.AddSupplyOffset(localCtx, step.denom, amount) },
		)
		s.requireSameStores(forkStore, localStore, i)

		for _, denom := range allDenoms {
			var forkOffset, localOffset math.Int
			s.requireSameGas(i, "GetSupplyOffset", forkCtx, localCtx,
				func() { forkOffset = fork.GetSupplyOffset(forkCtx, denom) },
				func() { localOffset = local.GetSupplyOffset(localCtx, denom) },
			)
			s.Require().Equal(forkOffset, localOffset, "step %d denom %s", i, denom)

			var forkSupply, localSupply sdk.Coin
			s.requireSameGas(i, "GetSupplyWithOffset", forkCtx, localCtx,
				func() { forkSupply = fork.GetSupplyWithOffset(forkCtx, denom) },
				func() { localSupply = local.GetSupplyWithOffset(localCtx, denom) },
			)
			s.Require().Equal(forkSupply, localSupply, "step %d denom %s", i, denom)
			s.Require().False(localSupply.IsNegative(), "step %d denom %s", i, denom)
		}

		s.requireSameIteration(i, forkCtx, localCtx)
		if !s.anyNegativeSupplyWithOffset(localCtx) {
			s.requireSamePages(i, forkCtx, localCtx)
		}
	}

	// Sanity checks, so the comparison is not vacuous.
	s.Require().Equal(math.NewInt(5), local.GetSupplyOffset(localCtx, "aaa"))
	s.Require().Equal(math.NewInt(7), local.GetSupplyWithOffset(localCtx, "nosupply").Amount)
	s.Require().True(local.GetSupplyOffset(localCtx, "uosmo").IsZero())
	bankStore := localStore.GetKVStore(s.App.GetKey(banktypes.StoreKey))
	s.Require().False(bankStore.Has(append([]byte{0x58}, "uosmo"...)), "zero offset must be deleted")
	bz := bankStore.Get(append([]byte{0x58}, "aaa"...))
	s.Require().NotNil(bz)
	var stored math.Int
	s.Require().NoError(stored.Unmarshal(bz))
	s.Require().Equal(math.NewInt(5), stored)
}

// TestPaginationPanicsLikeFork checks that a negative supply with offset panics in the paginated
// total supply, as in the fork, rather than being returned or skipped.
func (s *BankOffsetTestSuite) TestPaginationPanicsLikeFork() {
	s.Setup()
	s.fundSupply()
	ctx, _ := branch(s.Ctx)
	s.App.SupplyOffsetKeeper.AddSupplyOffset(ctx, "zzz", math.NewInt(-2_000_000_000))

	s.Require().Panics(func() {
		_, _, _ = s.App.BankKeeper.GetPaginatedTotalSupplyWithOffsets(ctx, nil)
	})
	s.Require().Panics(func() {
		_, _, _ = s.App.SupplyOffsetKeeper.GetPaginatedTotalSupplyWithOffsets(ctx, nil)
	})
}

// TestKeeperSharesBankKeeper checks that the keeper embeds the app's bank keeper itself, so send
// restrictions and hooks set on it apply to mint and superfluid, which use this keeper.
func (s *BankOffsetTestSuite) TestKeeperSharesBankKeeper() {
	s.Setup()
	s.Require().Same(s.App.BankKeeper, s.App.SupplyOffsetKeeper.BaseKeeper)
}

// fundSupply mints the supplied denoms, giving each a supply of 1_000_000_000 next to the
// supplies the test app starts with.
func (s *BankOffsetTestSuite) fundSupply() {
	coins := sdk.NewCoins()
	for _, denom := range suppliedDenoms {
		coins = coins.Add(sdk.NewInt64Coin(denom, 1_000_000_000))
	}
	s.FundAcc(s.TestAccs[0], coins)
}

func (s *BankOffsetTestSuite) anyNegativeSupplyWithOffset(ctx sdk.Context) bool {
	negative := false
	s.App.SupplyOffsetKeeper.IterateTotalSupplyWithOffsets(ctx, func(coin sdk.Coin) bool {
		negative = coin.Amount.IsNegative()
		return negative
	})
	return negative
}

func (s *BankOffsetTestSuite) requireSameIteration(step int, forkCtx, localCtx sdk.Context) {
	for _, stopAfter := range []int{1, 2, 1_000} {
		var forkCoins, localCoins []sdk.Coin
		collect := func(coins *[]sdk.Coin) func(sdk.Coin) bool {
			return func(coin sdk.Coin) bool {
				*coins = append(*coins, coin)
				return len(*coins) == stopAfter
			}
		}
		s.requireSameGas(step, "IterateTotalSupplyWithOffsets", forkCtx, localCtx,
			func() { s.App.BankKeeper.IterateTotalSupplyWithOffsets(forkCtx, collect(&forkCoins)) },
			func() { s.App.SupplyOffsetKeeper.IterateTotalSupplyWithOffsets(localCtx, collect(&localCoins)) },
		)
		s.Require().Equal(forkCoins, localCoins, "step %d stop after %d", step, stopAfter)
		s.Require().NotEmpty(localCoins)
	}
}

func (s *BankOffsetTestSuite) requireSamePages(step int, forkCtx, localCtx sdk.Context) {
	pages := []*query.PageRequest{
		nil,
		{Limit: 1},
		{Limit: 2, CountTotal: true},
		{Offset: 2, Limit: 2},
		{Key: []byte("uion"), Limit: 3},
		{Limit: 3, Reverse: true},
		{Offset: 1, CountTotal: true, Reverse: true},
	}
	for _, page := range pages {
		var forkCoins, localCoins sdk.Coins
		var forkRes, localRes *query.PageResponse
		var forkErr, localErr error
		s.requireSameGas(step, "GetPaginatedTotalSupplyWithOffsets", forkCtx, localCtx,
			func() {
				forkCoins, forkRes, forkErr = s.App.BankKeeper.GetPaginatedTotalSupplyWithOffsets(forkCtx, page)
			},
			func() {
				localCoins, localRes, localErr = s.App.SupplyOffsetKeeper.GetPaginatedTotalSupplyWithOffsets(localCtx, page)
			},
		)
		s.Require().Equal(forkErr, localErr, "step %d page %v", step, page)
		s.Require().Equal(forkCoins, localCoins, "step %d page %v", step, page)
		s.Require().Equal(forkRes, localRes, "step %d page %v", step, page)
	}
}

// requireSameGas runs fork and local with fresh gas meters and requires them to use the same gas.
// Supply offsets are read from wasm stargate queries, where gas is consensus critical.
func (s *BankOffsetTestSuite) requireSameGas(step int, name string, forkCtx, localCtx sdk.Context, fork, local func()) {
	forkMeter, localMeter := forkCtx.GasMeter(), localCtx.GasMeter()
	forkBefore, localBefore := forkMeter.GasConsumed(), localMeter.GasConsumed()
	fork()
	local()
	s.Require().Equal(forkMeter.GasConsumed()-forkBefore, localMeter.GasConsumed()-localBefore, "step %d %s gas", step, name)
}

func branch(ctx sdk.Context) (sdk.Context, storetypes.CacheMultiStore) {
	ms := ctx.MultiStore().CacheMultiStore()
	return ctx.WithMultiStore(ms).WithEventManager(sdk.NewEventManager()).WithGasMeter(storetypes.NewInfiniteGasMeter()), ms
}

func (s *BankOffsetTestSuite) requireSameStores(a, b storetypes.CacheMultiStore, step int) {
	for name, key := range s.App.GetKVStoreKey() {
		itA := a.GetKVStore(key).Iterator(nil, nil)
		itB := b.GetKVStore(key).Iterator(nil, nil)
		for ; itA.Valid(); itA.Next() {
			s.Require().True(itB.Valid(), "step %d store %s: extra key %X in fork branch", step, name, itA.Key())
			s.Require().Equal(itA.Key(), itB.Key(), "step %d store %s: key mismatch", step, name)
			s.Require().Equal(itA.Value(), itB.Value(), "step %d store %s: value mismatch at %X", step, name, itA.Key())
			itB.Next()
		}
		s.Require().False(itB.Valid(), "step %d store %s: extra key in bankoffset branch", step, name)
		s.Require().NoError(itA.Close())
		s.Require().NoError(itB.Close())
	}
}
