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

	"github.com/osmosis-labs/osmosis/v33/app/apptesting"
	"github.com/osmosis-labs/osmosis/v33/app/distrmodule"
)

type DistrModuleTestSuite struct {
	apptesting.KeeperTestHelper
}

func TestDistrModuleTestSuite(t *testing.T) {
	suite.Run(t, new(DistrModuleTestSuite))
}

// TestModuleManagerUsesWrapper guards against the app wiring the plain distribution module back in,
// which would allocate rewards every block.
func (s *DistrModuleTestSuite) TestModuleManagerUsesWrapper() {
	s.Setup()
	mm := s.App.ModuleManager()
	_, ok := mm.Modules[distrtypes.ModuleName].(distrmodule.AppModule)
	s.Require().True(ok, "distribution module is %T", mm.Modules[distrtypes.ModuleName])
}

// TestBeginBlockerAllocatesEveryFiftyBlocks checks that fee rewards are allocated at heights above
// 1 that are multiples of 50, exactly as upstream x/distribution allocates them, and that no other
// height allocates. The previous proposer is recorded at every height.
func (s *DistrModuleTestSuite) TestBeginBlockerAllocatesEveryFiftyBlocks() {
	s.Setup()
	s.Require().Equal(int64(50), distrmodule.BlocksPerRewardAllocation)

	signerVal := s.SetupValidator(stakingtypes.Bonded)
	signer := s.consAddr(signerVal)
	absent := s.consAddr(s.SetupValidator(stakingtypes.Bonded))
	voteInfos := []abci.VoteInfo{
		{Validator: abci.Validator{Address: signer, Power: 70}, BlockIdFlag: cmtproto.BlockIDFlagCommit},
		{Validator: abci.Validator{Address: absent, Power: 30}, BlockIdFlag: cmtproto.BlockIDFlagAbsent},
	}
	fees := sdk.NewCoins(sdk.NewInt64Coin("uosmo", 1_234_567), sdk.NewInt64Coin("uion", 89_101))
	s.FundModuleAcc(authtypes.FeeCollectorName, fees)
	feeCollector := s.App.AccountKeeper.GetModuleAddress(authtypes.FeeCollectorName)

	for _, height := range []int64{1, 2, 10, 25, 49, 50, 51, 75, 99, 100, 125, 150, 1_000, 1_001} {
		allocates := height%50 == 0
		ctx := s.Ctx.WithBlockHeight(height).
			WithVoteInfos(voteInfos).
			WithBlockHeader(cmtproto.Header{Height: height, ProposerAddress: absent})

		localCtx, localStore := branch(ctx)
		s.Require().NoError(distrmodule.BeginBlocker(localCtx, *s.App.DistrKeeper), "height %d", height)

		proposer, err := s.App.DistrKeeper.GetPreviousProposerConsAddr(localCtx)
		s.Require().NoError(err)
		s.Require().Equal(sdk.ConsAddress(absent), proposer, "height %d", height)

		rewards, err := s.App.DistrKeeper.GetValidatorOutstandingRewards(localCtx, signerVal)
		s.Require().NoError(err)
		feesLeft := s.App.BankKeeper.GetAllBalances(localCtx, feeCollector)
		if allocates {
			s.Require().True(feesLeft.IsZero(), "height %d: %s left", height, feesLeft)
			s.Require().False(rewards.Rewards.IsZero(), "height %d", height)

			// At allocating heights the wrapper is upstream's BeginBlocker, which allocates at every
			// height above 1.
			upstreamCtx, upstreamStore := branch(ctx)
			s.Require().NoError(distr.BeginBlocker(upstreamCtx, *s.App.DistrKeeper))
			s.Require().Equal(upstreamCtx.EventManager().Events(), localCtx.EventManager().Events(), "height %d", height)
			s.requireSameStores(upstreamStore, localStore, height)
		} else {
			s.Require().Equal(fees, feesLeft, "height %d", height)
			s.Require().True(rewards.Rewards.IsZero(), "height %d", height)
		}
	}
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
			s.Require().True(itB.Valid(), "height %d store %s: extra key %X in upstream branch", height, name, itA.Key())
			s.Require().Equal(itA.Key(), itB.Key(), "height %d store %s: key mismatch", height, name)
			s.Require().Equal(itA.Value(), itB.Value(), "height %d store %s: value mismatch at %X", height, name, itA.Key())
			itB.Next()
		}
		s.Require().False(itB.Valid(), "height %d store %s: extra key in wrapper branch", height, name)
		s.Require().NoError(itA.Close())
		s.Require().NoError(itB.Close())
	}
}
