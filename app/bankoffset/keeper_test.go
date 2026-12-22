package bankoffset_test

import (
	"sort"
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

// TestSupplyOffsetKey pins the store prefix to the one the osmosis-labs cosmos-sdk fork's x/bank
// used, which is what made the move free of any state migration.
func (s *BankOffsetTestSuite) TestSupplyOffsetKey() {
	s.Require().Equal([]byte{0x58}, []byte(bankoffset.SupplyOffsetKey))
}

// TestKeeperOffsets applies offset changes and checks every read method and the stored bytes
// against a model of the offsets after every step.
func (s *BankOffsetTestSuite) TestKeeperOffsets() {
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

	ctx, ms := branch(s.Ctx)
	k := s.App.SupplyOffsetKeeper
	supplies := s.supplies(ctx)
	// The test app starts with offsets of its own, such as x/mint's for the developer vesting.
	offsets := map[string]math.Int{}
	for denom := range supplies {
		if offset := k.GetSupplyOffset(ctx, denom); !offset.IsZero() {
			offsets[denom] = offset
		}
	}
	s.Require().NotEmpty(offsets)
	for i, step := range steps {
		k.AddSupplyOffset(ctx, step.denom, math.NewInt(step.amount))
		offset, ok := offsets[step.denom]
		if !ok {
			offset = math.ZeroInt()
		}
		offsets[step.denom] = offset.AddRaw(step.amount)

		s.requireOffsets(i, ctx, ms, supplies, offsets)
		s.requireIteration(i, ctx, supplies, offsets)
		if !s.anyNegativeSupplyWithOffset(ctx) {
			s.requirePages(i, ctx, supplies, offsets)
		}
	}

	// Sanity checks, so the model is not vacuous.
	s.Require().Equal(math.NewInt(5), k.GetSupplyOffset(ctx, "aaa"))
	s.Require().Equal(math.NewInt(7), k.GetSupplyWithOffset(ctx, "nosupply").Amount)
	s.Require().True(k.GetSupplyOffset(ctx, "uosmo").IsZero())
	s.Require().Equal(math.NewInt(1_000_000_000-100), k.GetSupplyWithOffset(ctx, "zzz").Amount)
}

// TestPaginationPanicsOnNegativeSupply checks that a negative supply with offset panics in the
// paginated total supply, as in the fork, rather than being returned or skipped, while
// GetSupplyWithOffset clamps it to zero and IterateTotalSupplyWithOffsets returns it.
func (s *BankOffsetTestSuite) TestPaginationPanicsOnNegativeSupply() {
	s.Setup()
	s.fundSupply()
	ctx, _ := branch(s.Ctx)
	s.App.SupplyOffsetKeeper.AddSupplyOffset(ctx, "zzz", math.NewInt(-2_000_000_000))

	s.Require().Panics(func() {
		_, _, _ = s.App.SupplyOffsetKeeper.GetPaginatedTotalSupplyWithOffsets(ctx, nil)
	})
	s.Require().Equal(sdk.NewInt64Coin("zzz", 0), s.App.SupplyOffsetKeeper.GetSupplyWithOffset(ctx, "zzz"))
	s.Require().True(s.anyNegativeSupplyWithOffset(ctx))
}

// TestGas pins the gas of the offset methods. Supply offsets are read from wasm stargate queries
// and written by x/mint and x/superfluid, so their gas is consensus critical. The values are those
// of the osmosis-labs cosmos-sdk fork, which the in-tree keeper was checked against before the
// fork was dropped.
func (s *BankOffsetTestSuite) TestGas() {
	s.Setup()
	s.fundSupply()
	ctx, _ := branch(s.Ctx)
	k := s.App.SupplyOffsetKeeper
	gasOf := func(f func()) uint64 {
		meter := storetypes.NewInfiniteGasMeter()
		ctx = ctx.WithGasMeter(meter)
		f()
		return meter.GasConsumed()
	}

	got := []uint64{
		gasOf(func() { k.AddSupplyOffset(ctx, "aaa", math.NewInt(-5)) }),
		gasOf(func() { k.AddSupplyOffset(ctx, "aaa", math.NewInt(-5)) }),
		gasOf(func() { k.GetSupplyOffset(ctx, "aaa") }),
		gasOf(func() { k.GetSupplyOffset(ctx, "zzz") }),
		gasOf(func() { k.GetSupplyWithOffset(ctx, "aaa") }),
		gasOf(func() { k.AddSupplyOffset(ctx, "aaa", math.NewInt(10)) }),
	}
	// AddSupplyOffset of a new offset, of an existing one, and back to zero (deleting it);
	// GetSupplyOffset of an existing offset and of a missing one; GetSupplyWithOffset.
	s.Require().Equal([]uint64{gasNewOffset, gasUpdateOffset, gasGetOffset, gasGetNoOffset, gasSupplyWithOffset, gasDeleteOffset}, got)
}

// TestKeeperSharesBankKeeper checks that the keeper embeds the app's bank keeper itself, so send
// restrictions and hooks set on it apply to mint and superfluid, which use this keeper.
func (s *BankOffsetTestSuite) TestKeeperSharesBankKeeper() {
	s.Setup()
	s.Require().Same(s.App.BankKeeper, s.App.SupplyOffsetKeeper.Keeper)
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

// supplies returns the bank supply of every denom.
func (s *BankOffsetTestSuite) supplies(ctx sdk.Context) map[string]math.Int {
	supplies := map[string]math.Int{}
	s.App.BankKeeper.IterateTotalSupply(ctx, func(coin sdk.Coin) bool {
		supplies[coin.Denom] = coin.Amount
		return false
	})
	return supplies
}

// supplyWithOffset is the model's unclamped supply with offset of denom.
func supplyWithOffset(supplies, offsets map[string]math.Int, denom string) math.Int {
	amount, ok := supplies[denom]
	if !ok {
		amount = math.ZeroInt()
	}
	if offset, ok := offsets[denom]; ok {
		amount = amount.Add(offset)
	}
	return amount
}

// suppliedDenomsSorted returns the denoms with a bank supply in store order.
func suppliedDenomsSorted(supplies map[string]math.Int) []string {
	denoms := make([]string, 0, len(supplies))
	for denom := range supplies {
		denoms = append(denoms, denom)
	}
	sort.Strings(denoms)
	return denoms
}

func (s *BankOffsetTestSuite) requireOffsets(step int, ctx sdk.Context, ms storetypes.CacheMultiStore, supplies, offsets map[string]math.Int) {
	k := s.App.SupplyOffsetKeeper
	bankStore := ms.GetKVStore(s.App.GetKey(banktypes.StoreKey))
	for _, denom := range append(append([]string{}, allDenoms...), "unknown") {
		want, ok := offsets[denom]
		if !ok {
			want = math.ZeroInt()
		}
		s.Require().True(want.Equal(k.GetSupplyOffset(ctx, denom)), "step %d denom %s", step, denom)

		// Stored as a marshalled math.Int under 0x58 || denom, and deleted when zero.
		bz := bankStore.Get(append([]byte{0x58}, denom...))
		if want.IsZero() {
			s.Require().Nil(bz, "step %d denom %s: zero offset must be deleted", step, denom)
		} else {
			var stored math.Int
			s.Require().NoError(stored.Unmarshal(bz))
			s.Require().True(want.Equal(stored), "step %d denom %s", step, denom)
		}

		wantSupply := supplyWithOffset(supplies, offsets, denom)
		if wantSupply.IsNegative() {
			wantSupply = math.ZeroInt()
		}
		got := k.GetSupplyWithOffset(ctx, denom)
		s.Require().Equal(denom, got.Denom)
		s.Require().True(wantSupply.Equal(got.Amount), "step %d denom %s: %s", step, denom, got)
	}
}

func (s *BankOffsetTestSuite) requireIteration(step int, ctx sdk.Context, supplies, offsets map[string]math.Int) {
	denoms := suppliedDenomsSorted(supplies)
	for _, stopAfter := range []int{1, 2, 1_000} {
		var got []sdk.Coin
		s.App.SupplyOffsetKeeper.IterateTotalSupplyWithOffsets(ctx, func(coin sdk.Coin) bool {
			got = append(got, coin)
			return len(got) == stopAfter
		})
		s.Require().Len(got, min(stopAfter, len(denoms)), "step %d stop after %d", step, stopAfter)
		for i, coin := range got {
			s.Require().Equal(denoms[i], coin.Denom, "step %d", step)
			// Not clamped, unlike GetSupplyWithOffset.
			s.Require().True(supplyWithOffset(supplies, offsets, coin.Denom).Equal(coin.Amount), "step %d %s", step, coin)
		}
	}
}

func (s *BankOffsetTestSuite) requirePages(step int, ctx sdk.Context, supplies, offsets map[string]math.Int) {
	denoms := suppliedDenomsSorted(supplies)
	want := sdk.NewCoins()
	for _, denom := range denoms {
		want = want.Add(sdk.NewCoin(denom, supplyWithOffset(supplies, offsets, denom)))
	}
	k := s.App.SupplyOffsetKeeper

	all, res, err := k.GetPaginatedTotalSupplyWithOffsets(ctx, nil)
	s.Require().NoError(err)
	s.Require().Equal(want, all, "step %d", step)
	s.Require().Nil(res.NextKey)

	// Paging through with a limit returns the same coins. Zero supplies with offset are left out of
	// the coins but count towards the page.
	paged := sdk.NewCoins()
	var key []byte
	pages := 0
	for {
		coins, res, err := k.GetPaginatedTotalSupplyWithOffsets(ctx, &query.PageRequest{Key: key, Limit: 2, CountTotal: pages == 0})
		s.Require().NoError(err)
		s.Require().LessOrEqual(len(coins), 2)
		if pages == 0 {
			s.Require().Equal(uint64(len(denoms)), res.Total)
		}
		paged = paged.Add(coins...)
		pages++
		if res.NextKey == nil {
			break
		}
		key = res.NextKey
	}
	s.Require().Equal(want, paged, "step %d", step)
	s.Require().Equal((len(denoms)+1)/2, pages, "step %d", step)

	reversed, _, err := k.GetPaginatedTotalSupplyWithOffsets(ctx, &query.PageRequest{Limit: 1, Reverse: true})
	s.Require().NoError(err)
	last := denoms[len(denoms)-1]
	s.Require().Equal(sdk.NewCoins(sdk.NewCoin(last, supplyWithOffset(supplies, offsets, last))), reversed, "step %d", step)
}

func branch(ctx sdk.Context) (sdk.Context, storetypes.CacheMultiStore) {
	ms := ctx.MultiStore().CacheMultiStore()
	return ctx.WithMultiStore(ms).WithEventManager(sdk.NewEventManager()).WithGasMeter(storetypes.NewInfiniteGasMeter()), ms
}

// Gas pinned by TestGas.
const (
	gasNewOffset        uint64 = 3_192
	gasUpdateOffset     uint64 = 3_228
	gasGetOffset        uint64 = 1_021
	gasGetNoOffset      uint64 = 1_012
	gasSupplyWithOffset uint64 = 2_063
	gasDeleteOffset     uint64 = 2_021
)
