package v34_test

import (
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/stretchr/testify/suite"

	"cosmossdk.io/core/appmodule"
	"cosmossdk.io/core/header"
	storetypes "cosmossdk.io/store/types"
	"cosmossdk.io/x/upgrade"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/address"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/cosmos/cosmos-sdk/x/slashing"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/osmosis-labs/osmosis/v33/app/apptesting"
	v34 "github.com/osmosis-labs/osmosis/v33/app/upgrades/v34"
	tokenfactorytypes "github.com/osmosis-labs/osmosis/v33/x/tokenfactory/types"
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
	s.Ctx = s.Ctx.WithBlockHeight(v34UpgradeHeight - 1)
	plan := upgradetypes.Plan{Name: v34.UpgradeName, Height: v34UpgradeHeight}
	s.Require().NoError(s.App.UpgradeKeeper.ScheduleUpgrade(s.Ctx, plan))
	_, err := s.App.UpgradeKeeper.GetUpgradePlan(s.Ctx)
	s.Require().NoError(err)

	s.Ctx = s.Ctx.WithHeaderInfo(header.Info{Height: v34UpgradeHeight, Time: s.Ctx.BlockTime().Add(time.Second)}).WithBlockHeight(v34UpgradeHeight)
	s.Require().NotPanics(func() {
		_, err := s.preModule.PreBlock(s.Ctx)
		s.Require().NoError(err)
	})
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

// setLegacyTokenFactoryModuleAccount stores the x/tokenfactory module account as on mainnet: with
// account number 0, while the by-number index serves the user account that number belongs to. The
// account is written straight to the store, as the keeper refuses a number that is already taken.
func (s *UpgradeTestSuite) setLegacyTokenFactoryModuleAccount() {
	ak := s.App.AccountKeeper
	moduleAcc := ak.GetModuleAccount(s.Ctx, tokenfactorytypes.ModuleName)
	ak.RemoveAccount(s.Ctx, moduleAcc)
	s.Require().NoError(moduleAcc.SetAccountNumber(0))
	bz, err := s.App.AppCodec().MarshalInterface(moduleAcc)
	s.Require().NoError(err)
	key := append(append([]byte(nil), authtypes.AddressStoreKeyPrefix...), moduleAcc.GetAddress()...)
	s.Ctx.KVStore(s.App.AppKeepers.GetKey(authtypes.StoreKey)).Set(key, bz)
	s.Require().Zero(ak.GetModuleAccount(s.Ctx, tokenfactorytypes.ModuleName).GetAccountNumber())
}

// TestTokenFactoryModuleAccountRenumbered checks that the upgrade moves the x/tokenfactory module
// account off the account number it shares with a user account, and that afterwards the by-number
// index serves both accounts.
func (s *UpgradeTestSuite) TestTokenFactoryModuleAccountRenumbered() {
	ak := s.App.AccountKeeper
	s.setLegacyTokenFactoryModuleAccount()
	moduleAccBefore := ak.GetModuleAccount(s.Ctx, tokenfactorytypes.ModuleName)
	userAddr, err := ak.Accounts.Indexes.Number.MatchExact(s.Ctx, 0)
	s.Require().NoError(err)
	s.Require().NotEqual(moduleAccBefore.GetAddress(), userAddr)
	userAccBefore := ak.GetAccount(s.Ctx, userAddr)
	wantNumber, err := ak.AccountNumber.Peek(s.Ctx)
	s.Require().NoError(err)

	s.runUpgrade()

	moduleAcc := ak.GetModuleAccount(s.Ctx, tokenfactorytypes.ModuleName)
	s.Require().Equal(wantNumber, moduleAcc.GetAccountNumber())
	s.Require().Equal(moduleAccBefore.GetAddress(), moduleAcc.GetAddress())
	s.Require().Equal(moduleAccBefore.GetPermissions(), moduleAcc.GetPermissions())
	indexed, err := ak.Accounts.Indexes.Number.MatchExact(s.Ctx, wantNumber)
	s.Require().NoError(err)
	s.Require().Equal(moduleAcc.GetAddress(), indexed)

	s.Require().Equal(userAccBefore, ak.GetAccount(s.Ctx, userAddr))
	indexed, err = ak.Accounts.Indexes.Number.MatchExact(s.Ctx, 0)
	s.Require().NoError(err)
	s.Require().Equal(userAddr, indexed)
}

// TestTokenFactoryModuleAccountKept checks that the upgrade keeps the number of an x/tokenfactory
// module account that does not share it, as on chains started after the creation was fixed.
func (s *UpgradeTestSuite) TestTokenFactoryModuleAccountKept() {
	ak := s.App.AccountKeeper
	before := ak.GetModuleAccount(s.Ctx, tokenfactorytypes.ModuleName)
	nextNumber, err := ak.AccountNumber.Peek(s.Ctx)
	s.Require().NoError(err)

	s.runUpgrade()

	s.Require().Equal(before, ak.GetModuleAccount(s.Ctx, tokenfactorytypes.ModuleName))
	nextNumberAfter, err := ak.AccountNumber.Peek(s.Ctx)
	s.Require().NoError(err)
	s.Require().Equal(nextNumber, nextNumberAfter)
}
