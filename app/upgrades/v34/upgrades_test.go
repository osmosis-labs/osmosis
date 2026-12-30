package v34_test

import (
	"bytes"
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/stretchr/testify/suite"

	"cosmossdk.io/core/appmodule"
	"cosmossdk.io/core/header"
	"cosmossdk.io/log"
	storetypes "cosmossdk.io/store/types"
	"cosmossdk.io/x/upgrade"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/address"
	"github.com/cosmos/cosmos-sdk/types/module"
	"github.com/cosmos/cosmos-sdk/x/slashing"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/osmosis-labs/osmosis/v33/app/apptesting"
	"github.com/osmosis-labs/osmosis/v33/app/keepers"
	v34 "github.com/osmosis-labs/osmosis/v33/app/upgrades/v34"
	incentives "github.com/osmosis-labs/osmosis/v33/x/incentives/types"
	lockup "github.com/osmosis-labs/osmosis/v33/x/lockup/types"
)

const v34UpgradeHeight = int64(10)

var upgradeBlockTime = time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)

type UpgradeTestSuite struct {
	apptesting.KeeperTestHelper
	preModule appmodule.HasPreBlocker
}

func TestUpgradeTestSuite(t *testing.T) {
	suite.Run(t, new(UpgradeTestSuite))
}

func (s *UpgradeTestSuite) SetupTest() {
	s.Setup()
	s.preModule = upgrade.NewAppModule(s.App.UpgradeKeeper, addresscodec.NewBech32Codec("osmo"))
	s.Ctx = s.Ctx.WithBlockTime(upgradeBlockTime)
}

func (s *UpgradeTestSuite) runUpgrade() {
	s.Require().NoError(s.tryUpgrade())
}

func (s *UpgradeTestSuite) tryUpgrade() error {
	s.Ctx = s.Ctx.WithBlockHeight(v34UpgradeHeight - 1)
	plan := upgradetypes.Plan{Name: v34.UpgradeName, Height: v34UpgradeHeight}
	s.Require().NoError(s.App.UpgradeKeeper.ScheduleUpgrade(s.Ctx, plan))
	_, err := s.App.UpgradeKeeper.GetUpgradePlan(s.Ctx)
	s.Require().NoError(err)

	s.Ctx = s.Ctx.WithHeaderInfo(header.Info{Height: v34UpgradeHeight, Time: s.Ctx.BlockTime().Add(time.Second)}).WithBlockHeight(v34UpgradeHeight)
	_, err = s.preModule.PreBlock(s.Ctx)
	return err
}

func (s *UpgradeTestSuite) slashingStore() storetypes.KVStore {
	return s.Ctx.KVStore(s.App.AppKeepers.GetKey(slashingtypes.StoreKey))
}

// prefixKeys returns the keys of the slashing store under prefix.
func (s *UpgradeTestSuite) prefixKeys(prefix []byte) [][]byte {
	iter := storetypes.KVStorePrefixIterator(s.slashingStore(), prefix)
	defer iter.Close()
	var keys [][]byte
	for ; iter.Valid(); iter.Next() {
		keys = append(keys, append([]byte(nil), iter.Key()...))
	}
	return keys
}

// bitmapChunkKey is the key of a missed block bitmap chunk under prefix, as both the fork (0x10)
// and upstream (0x02) build it.
func bitmapChunkKey(prefix []byte, consAddr sdk.ConsAddress, chunk int64) []byte {
	key := append(append([]byte(nil), prefix...), address.MustLengthPrefix(consAddr)...)
	return append(key, sdk.Uint64ToBigEndian(uint64(chunk))...)
}

// bondedValidators returns the consensus addresses and powers of the bonded validators, which
// have signing infos after Setup.
func (s *UpgradeTestSuite) bondedValidators() ([]sdk.ConsAddress, []int64) {
	vals, err := s.App.StakingKeeper.GetBondedValidatorsByPower(s.Ctx)
	s.Require().NoError(err)
	s.Require().NotEmpty(vals)
	consAddrs := make([]sdk.ConsAddress, len(vals))
	powers := make([]int64, len(vals))
	for i, val := range vals {
		consAddr, err := val.GetConsAddr()
		s.Require().NoError(err)
		consAddrs[i] = consAddr
		powers[i] = val.ConsensusPower(sdk.DefaultPowerReduction)
	}
	return consAddrs, powers
}

// setForkLivenessState writes signing infos and bitmaps shaped like mainnet's under the fork: a
// missed blocks counter matching set bits under 0x10, and a stale IndexOffset.
func (s *UpgradeTestSuite) setForkLivenessState(consAddrs []sdk.ConsAddress) map[string]slashingtypes.ValidatorSigningInfo {
	store := s.slashingStore()
	jailedUntil := upgradeBlockTime.Add(-time.Hour)
	want := map[string]slashingtypes.ValidatorSigningInfo{}
	for i, consAddr := range consAddrs {
		info := slashingtypes.NewValidatorSigningInfo(consAddr, int64(3+i), int64(1_000+i), jailedUntil, i%2 == 1, int64(40+i))
		s.Require().NoError(s.App.SlashingKeeper.SetValidatorSigningInfo(s.Ctx, consAddr, info))
		want[consAddr.String()] = info

		for chunk := int64(0); chunk < 30; chunk++ {
			bits := make([]byte, 128)
			bits[0] = 0xff
			store.Set(bitmapChunkKey(v34.LegacyMissedBlockBitmapKeyPrefix, consAddr, chunk), bits)
		}
		// Leftovers of the cosmos-sdk v0.47 bit arrays, never written on mainnet but deleted too.
		store.Set(bitmapChunkKey(slashingtypes.ValidatorMissedBlockBitmapKeyPrefix, consAddr, 0), []byte{0x01})
	}
	return want
}

func (s *UpgradeTestSuite) TestSlashingLivenessReset() {
	consAddrs, _ := s.bondedValidators()
	// A validator that is no longer bonded keeps its signing info, which is reset too.
	unbonded := sdk.ConsAddress([]byte("unbonded_validator__"))
	consAddrs = append(consAddrs, unbonded)
	before := s.setForkLivenessState(consAddrs)

	// Keys next to the bitmap prefixes are kept.
	store := s.slashingStore()
	unrelated := [][]byte{{0x0f, 0x01}, {0x11, 0x01}, {0x04}}
	for _, key := range unrelated {
		store.Set(key, []byte{0x2a})
	}
	paramsBefore, err := s.App.SlashingKeeper.GetParams(s.Ctx)
	s.Require().NoError(err)
	pubkeysBefore := s.prefixKeys(slashingtypes.AddrPubkeyRelationKeyPrefix)
	s.Require().NotEmpty(pubkeysBefore)
	s.Require().NotEmpty(s.prefixKeys(v34.LegacyMissedBlockBitmapKeyPrefix))
	s.Require().NotEmpty(s.prefixKeys(slashingtypes.ValidatorMissedBlockBitmapKeyPrefix))

	s.runUpgrade()

	s.Require().Empty(s.prefixKeys(v34.LegacyMissedBlockBitmapKeyPrefix))
	s.Require().Empty(s.prefixKeys(slashingtypes.ValidatorMissedBlockBitmapKeyPrefix))

	seen := 0
	err = s.App.SlashingKeeper.IterateValidatorSigningInfos(s.Ctx, func(consAddr sdk.ConsAddress, info slashingtypes.ValidatorSigningInfo) bool {
		seen++
		old, ok := before[consAddr.String()]
		s.Require().True(ok, consAddr.String())
		s.Require().Zero(info.MissedBlocksCounter, consAddr.String())
		s.Require().Zero(info.IndexOffset, consAddr.String())
		s.Require().Equal(old.Address, info.Address)
		s.Require().Equal(old.StartHeight, info.StartHeight)
		s.Require().True(old.JailedUntil.Equal(info.JailedUntil))
		s.Require().Equal(old.Tombstoned, info.Tombstoned)
		return false
	})
	s.Require().NoError(err)
	s.Require().Equal(len(before), seen)

	paramsAfter, err := s.App.SlashingKeeper.GetParams(s.Ctx)
	s.Require().NoError(err)
	s.Require().Equal(paramsBefore, paramsAfter)
	s.Require().Equal(pubkeysBefore, s.prefixKeys(slashingtypes.AddrPubkeyRelationKeyPrefix))
	for _, key := range unrelated {
		s.Require().Equal([]byte{0x2a}, store.Get(key), "%x", key)
	}
}

func (s *UpgradeTestSuite) TestSlashingLivenessResetEmptyState() {
	s.Require().Empty(s.prefixKeys(v34.LegacyMissedBlockBitmapKeyPrefix))
	s.runUpgrade()
	s.Require().Empty(s.prefixKeys(v34.LegacyMissedBlockBitmapKeyPrefix))
	s.Require().Empty(s.prefixKeys(slashingtypes.ValidatorMissedBlockBitmapKeyPrefix))
}

// TestSlashingBeginBlockerAfterUpgrade runs upstream x/slashing on the reset state: misses are
// tracked under 0x02 from a zero counter, signed blocks change nothing, and nothing is written
// under the fork's prefix.
func (s *UpgradeTestSuite) TestSlashingBeginBlockerAfterUpgrade() {
	consAddrs, powers := s.bondedValidators()
	s.setForkLivenessState(consAddrs)
	s.runUpgrade()

	missing := consAddrs[0]
	votes := make([]abci.VoteInfo, len(consAddrs))
	for i, consAddr := range consAddrs {
		flag := cmtproto.BlockIDFlagCommit
		if i == 0 {
			flag = cmtproto.BlockIDFlagAbsent
		}
		votes[i] = abci.VoteInfo{Validator: abci.Validator{Address: consAddr, Power: powers[i]}, BlockIdFlag: flag}
	}

	const blocks = 5
	for i := int64(1); i <= blocks; i++ {
		s.Ctx = s.Ctx.WithBlockHeight(v34UpgradeHeight + i).WithVoteInfos(votes)
		s.Require().NoError(slashing.BeginBlocker(s.Ctx, *s.App.SlashingKeeper))
	}

	for i, consAddr := range consAddrs {
		info, err := s.App.SlashingKeeper.GetValidatorSigningInfo(s.Ctx, consAddr)
		s.Require().NoError(err)
		s.Require().Equal(int64(blocks), info.IndexOffset, consAddr.String())
		if i == 0 {
			s.Require().Equal(int64(blocks), info.MissedBlocksCounter)
		} else {
			s.Require().Zero(info.MissedBlocksCounter, consAddr.String())
		}
		for index := int64(0); index < blocks; index++ {
			missed, err := s.App.SlashingKeeper.GetMissedBlockBitmapValue(s.Ctx, consAddr, index)
			s.Require().NoError(err)
			s.Require().Equal(i == 0, missed, "validator %d index %d", i, index)
		}
	}

	// Missed blocks are tracked under the upstream prefix only.
	s.Require().Equal([][]byte{bitmapChunkKey(slashingtypes.ValidatorMissedBlockBitmapKeyPrefix, missing, 0)}, s.prefixKeys(slashingtypes.ValidatorMissedBlockBitmapKeyPrefix))
	s.Require().Empty(s.prefixKeys(v34.LegacyMissedBlockBitmapKeyPrefix))

	// The validator that missed blocks stays bonded: the window starts afresh at the upgrade.
	val, err := s.App.StakingKeeper.GetValidatorByConsAddr(s.Ctx, missing)
	s.Require().NoError(err)
	s.Require().Equal(stakingtypes.Bonded, val.GetStatus())
	s.Require().False(val.IsJailed())
}

// TestStoreUpgrades checks that v34 marks the superfluid store for deletion and that the app no longer mounts it.
func (s *UpgradeTestSuite) TestStoreUpgrades() {
	s.Require().Equal("superfluid", v34.SuperfluidStoreKey)
	s.Require().Empty(v34.Upgrade.StoreUpgrades.Added)
	s.Require().Empty(v34.Upgrade.StoreUpgrades.Renamed)
	s.Require().Equal([]string{v34.SuperfluidStoreKey}, v34.Upgrade.StoreUpgrades.Deleted)

	s.Require().NotContains(keepers.KVStoreKeys(), v34.SuperfluidStoreKey)
	s.Require().Nil(s.App.GetKey(v34.SuperfluidStoreKey))
}

// TestUpgrade runs the v34 upgrade through the upgrade module's PreBlock, on a version map that still
// holds superfluid, as mainnet's does.
func (s *UpgradeTestSuite) TestUpgrade() {
	s.SetupTest()
	s.storeSuperfluidVersion()

	s.runUpgrade()

	doneHeight, err := s.App.UpgradeKeeper.GetDoneHeight(s.Ctx, v34.UpgradeName)
	s.Require().NoError(err)
	s.Require().Equal(v34UpgradeHeight, doneHeight)

	mm := s.App.ModuleManager()
	vm, err := s.App.UpgradeKeeper.GetModuleVersionMap(s.Ctx)
	s.Require().NoError(err)
	for name, version := range mm.GetVersionMap() {
		s.Require().Equal(version, vm[name], name)
	}
}

// TestRunMigrations calls the v34 handler directly and checks that RunMigrations succeeds and that
// superfluid, which is no longer in the module manager, drops out of the returned version map.
func (s *UpgradeTestSuite) TestRunMigrations() {
	s.SetupTest()
	fromVM := s.storeSuperfluidVersion()

	mm := s.App.ModuleManager()
	configurator := module.NewConfigurator(s.App.AppCodec(), s.App.MsgServiceRouter(), s.App.GRPCQueryRouter())
	handler := v34.CreateUpgradeHandler(&mm, configurator, nil, &s.App.AppKeepers)

	var logs bytes.Buffer
	ctx := s.Ctx.WithLogger(log.NewLogger(&logs))
	migrations, err := handler(ctx, upgradetypes.Plan{Name: v34.UpgradeName, Height: v34UpgradeHeight}, fromVM)
	s.Require().NoError(err)
	s.Require().Contains(logs.String(), "starting module migrations")
	s.Require().Contains(logs.String(), "module migrations complete")
	s.Require().Contains(logs.String(), "elapsed")
	s.Require().NotContains(migrations, v34.SuperfluidStoreKey)
	s.Require().Equal(mm.GetVersionMap(), migrations)
}

// storeSuperfluidVersion adds superfluid to the stored module version map and returns the map.
func (s *UpgradeTestSuite) storeSuperfluidVersion() module.VersionMap {
	vm, err := s.App.UpgradeKeeper.GetModuleVersionMap(s.Ctx)
	s.Require().NoError(err)
	s.Require().NotContains(vm, v34.SuperfluidStoreKey)
	vm[v34.SuperfluidStoreKey] = 1
	s.Require().NoError(s.App.UpgradeKeeper.SetModuleVersionMap(s.Ctx, vm))
	return vm
}

func (s *UpgradeTestSuite) seedSyntheticLock(denom string, unlocking bool) {
	coins := sdk.NewCoins(sdk.NewInt64Coin("gamm/pool/1", 100))
	s.FundAcc(s.TestAccs[0], coins)
	duration := 14 * 24 * time.Hour
	lock, err := s.App.LockupKeeper.CreateLock(s.Ctx, s.TestAccs[0], coins, duration)
	s.Require().NoError(err)
	s.Require().NoError(s.App.LockupKeeper.CreateSyntheticLockup(s.Ctx, lock.ID, denom, duration, unlocking))
}

func (s *UpgradeTestSuite) TestUnlockingSyntheticLockAllowsUpgrade() {
	s.storeSuperfluidVersion()
	s.seedSyntheticLock("gamm/pool/1/superunbonding/validator", true)
	s.runUpgrade()
}

func (s *UpgradeTestSuite) TestBondedSyntheticLockStopsUpgrade() {
	s.storeSuperfluidVersion()
	s.seedSyntheticLock("gamm/pool/1/superbonding/validator", false)
	s.Require().ErrorContains(s.tryUpgrade(), "bonded synthetic lock")
	done, err := s.App.UpgradeKeeper.GetDoneHeight(s.Ctx, v34.UpgradeName)
	s.Require().NoError(err)
	s.Require().Zero(done)
}

// Seed legacy gauges directly because v34 rejects their creation.
func (s *UpgradeTestSuite) legacyGauge(denom string, perpetual bool, start time.Time, deposits, paid sdk.Coins) incentives.Gauge {
	k := s.App.IncentivesKeeper
	id := k.GetLastGaugeID(s.Ctx) + 1
	target := lockup.QueryCondition{LockQueryType: lockup.ByDuration, Denom: denom, Duration: time.Hour}
	g := incentives.NewGauge(id, perpetual, target, deposits, start, 1, 0, paid)
	s.Require().NoError(k.SetGaugeWithRefKey(s.Ctx, &g))
	k.SetLastGaugeID(s.Ctx, id)
	return g
}

func (s *UpgradeTestSuite) TestSweepPerpetualSyntheticGauges() {
	s.storeSuperfluidVersion()
	k := s.App.IncentivesKeeper
	now := s.Ctx.BlockTime()
	deposits := sdk.NewCoins(sdk.NewInt64Coin("uosmo", 100))
	paid := sdk.NewCoins(sdk.NewInt64Coin("uosmo", 40))
	other := sdk.NewCoins(sdk.NewInt64Coin("uatom", 7))
	const denom = "gamm/pool/1/superbonding/validator"
	active := s.legacyGauge(denom, true, now, deposits, paid)
	upcoming := s.legacyGauge("gamm/pool/1/superunbonding/validator", true, now.Add(time.Hour), other, nil)
	native := s.legacyGauge("gamm/pool/1", true, now, deposits, nil)
	finite := s.legacyGauge(denom, false, now, deposits, nil)
	expected := deposits.Sub(paid...).Add(other...)
	s.FundModuleAcc(incentives.ModuleName, expected.Add(deposits...).Add(deposits...))
	before, err := s.App.DistrKeeper.FeePool.Get(s.Ctx)
	s.Require().NoError(err)
	s.runUpgrade()
	s.Require().Equal(deposits.Add(deposits...), k.GetModuleToDistributeCoins(s.Ctx))
	after, err := s.App.DistrKeeper.FeePool.Get(s.Ctx)
	s.Require().NoError(err)
	s.Require().Equal(before.CommunityPool.Add(sdk.NewDecCoinsFromCoins(expected...)...), after.CommunityPool)
	for _, g := range []incentives.Gauge{active, upcoming, native, finite} {
		stored, err := k.GetGaugeByID(s.Ctx, g.Id)
		s.Require().NoError(err)
		s.Require().Equal(g.Coins, stored.Coins)
		if g.Id == active.Id || g.Id == upcoming.Id {
			s.Require().Equal(g.Coins, stored.DistributedCoins)
		} else {
			s.Require().Empty(stored.DistributedCoins)
		}
	}
	again, err := k.SweepPerpetualSyntheticGauges(s.Ctx)
	s.Require().NoError(err)
	s.Require().Empty(again)
	s.FundAcc(s.TestAccs[0], deposits)
	_, err = k.CreateGauge(s.Ctx, true, s.TestAccs[0], deposits, active.DistributeTo, now, 1, 0)
	s.Require().ErrorContains(err, "cannot create a perpetual synthetic gauge")
	s.Require().ErrorContains(k.AddToGaugeRewards(s.Ctx, s.TestAccs[0], deposits, active.Id), "cannot add rewards to perpetual synthetic gauge")
}

func (s *UpgradeTestSuite) TestSweepFailurePreservesGauge() {
	k := s.App.IncentivesKeeper
	g := s.legacyGauge("gamm/pool/1/superbonding/validator", true, s.Ctx.BlockTime(), sdk.NewCoins(sdk.NewInt64Coin("unfunded", 10)), nil)
	_, err := k.SweepPerpetualSyntheticGauges(s.Ctx)
	s.Require().Error(err)
	stored, err := k.GetGaugeByID(s.Ctx, g.Id)
	s.Require().NoError(err)
	s.Require().Empty(stored.DistributedCoins)
}
