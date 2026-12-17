package distrmodule_test

import (
	"testing"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/stretchr/testify/suite"

	storetypes "cosmossdk.io/store/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	distr "github.com/cosmos/cosmos-sdk/x/distribution"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/osmosis-labs/osmosis/v32/app/apptesting"
	"github.com/osmosis-labs/osmosis/v32/app/distrmodule"
)

type DistrModuleTestSuite struct {
	apptesting.KeeperTestHelper
}

func TestDistrModuleTestSuite(t *testing.T) {
	suite.Run(t, new(DistrModuleTestSuite))
}

// TestModuleManagerUsesWrapper guards against the app wiring the plain distribution module back in,
// which would silently fall back to the fork's BeginBlocker.
func (s *DistrModuleTestSuite) TestModuleManagerUsesWrapper() {
	s.Setup()
	mm := s.App.ModuleManager()
	_, ok := mm.Modules[distrtypes.ModuleName].(distrmodule.AppModule)
	s.Require().True(ok, "distribution module is %T", mm.Modules[distrtypes.ModuleName])
}

// TestBeginBlockerMatchesFork checks that the BeginBlocker here behaves exactly like the one in the
// osmosis-labs cosmos-sdk fork (x/distribution/abci.go): same error, events and store writes, at
// heights that do and do not allocate. Delete this test together with the fork dependency.
func (s *DistrModuleTestSuite) TestBeginBlockerMatchesFork() {
	s.Setup()
	s.Require().Equal(int64(50), distr.BlockMultipleToDistributeRewards, "the fork's interval changed")

	signer := s.consAddr(s.SetupValidator(stakingtypes.Bonded))
	absent := s.consAddr(s.SetupValidator(stakingtypes.Bonded))
	voteInfos := []abci.VoteInfo{
		{Validator: abci.Validator{Address: signer, Power: 70}, BlockIdFlag: cmtproto.BlockIDFlagCommit},
		{Validator: abci.Validator{Address: absent, Power: 30}, BlockIdFlag: cmtproto.BlockIDFlagAbsent},
	}
	s.FundModuleAcc(authtypes.FeeCollectorName, sdk.NewCoins(
		sdk.NewInt64Coin("uosmo", 1_234_567), sdk.NewInt64Coin("uion", 89_101),
	))

	for _, height := range []int64{1, 2, 10, 25, 49, 50, 51, 75, 99, 100, 125, 150} {
		ctx := s.Ctx.WithBlockHeight(height).
			WithVoteInfos(voteInfos).
			WithBlockHeader(cmtproto.Header{Height: height, ProposerAddress: signer})

		forkCtx, forkStore := branch(ctx)
		forkErr := distr.BeginBlocker(forkCtx, *s.App.DistrKeeper)

		localCtx, localStore := branch(ctx)
		localErr := distrmodule.BeginBlocker(localCtx, *s.App.DistrKeeper)

		s.Require().Equal(forkErr, localErr, "height %d", height)
		s.Require().Equal(forkCtx.EventManager().Events(), localCtx.EventManager().Events(), "height %d", height)
		s.requireSameStores(forkStore, localStore, height)
	}

	// Sanity check that the allocating heights do move the fees, so the comparison is not vacuous.
	ctx, _ := branch(s.Ctx.WithBlockHeight(50).WithVoteInfos(voteInfos).WithBlockHeader(cmtproto.Header{Height: 50, ProposerAddress: signer}))
	feeCollector := s.App.AccountKeeper.GetModuleAddress(authtypes.FeeCollectorName)
	s.Require().NoError(distrmodule.BeginBlocker(ctx, *s.App.DistrKeeper))
	s.Require().True(s.App.BankKeeper.GetAllBalances(ctx, feeCollector).IsZero())
}

func (s *DistrModuleTestSuite) consAddr(valAddr sdk.ValAddress) []byte {
	validator, err := s.App.StakingKeeper.GetValidator(s.Ctx, valAddr)
	s.Require().NoError(err)
	consAddr, err := validator.GetConsAddr()
	s.Require().NoError(err)
	return consAddr
}

func branch(ctx sdk.Context) (sdk.Context, storetypes.CacheMultiStore) {
	ms := ctx.MultiStore().CacheMultiStore()
	return ctx.WithMultiStore(ms).WithEventManager(sdk.NewEventManager()), ms
}

func (s *DistrModuleTestSuite) requireSameStores(a, b storetypes.CacheMultiStore, height int64) {
	for name, key := range s.App.GetKVStoreKey() {
		itA := a.GetKVStore(key).Iterator(nil, nil)
		itB := b.GetKVStore(key).Iterator(nil, nil)
		for ; itA.Valid(); itA.Next() {
			s.Require().True(itB.Valid(), "height %d store %s: extra key %X in fork branch", height, name, itA.Key())
			s.Require().Equal(itA.Key(), itB.Key(), "height %d store %s: key mismatch", height, name)
			s.Require().Equal(itA.Value(), itB.Value(), "height %d store %s: value mismatch at %X", height, name, itA.Key())
			itB.Next()
		}
		s.Require().False(itB.Valid(), "height %d store %s: extra key in wrapper branch", height, name)
		s.Require().NoError(itA.Close())
		s.Require().NoError(itB.Close())
	}
}
