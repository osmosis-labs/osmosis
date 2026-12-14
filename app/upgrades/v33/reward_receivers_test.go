package v33_test

import (
	"time"

	sdk "github.com/cosmos/cosmos-sdk/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
)

// TestResetBlockedRewardReceivers checks that the upgrade resets reward receivers that are blocked addresses
// to the lock owner, and leaves the other locks unchanged.
func (s *UpgradeTestSuite) TestResetBlockedRewardReceivers() {
	coins := sdk.NewCoins(sdk.NewInt64Coin("gamm/pool/1", 100))
	owner, otherAcc := s.TestAccs[0], s.TestAccs[1]
	blockedAddr := s.App.AccountKeeper.GetModuleAddress(distrtypes.ModuleName)
	s.Require().True(s.App.BankKeeper.BlockedAddr(blockedAddr))

	receivers := []string{blockedAddr.String(), otherAcc.String(), ""}
	expectedReceivers := []string{"", otherAcc.String(), ""}
	lockIDs := make([]uint64, len(receivers))
	for i, receiver := range receivers {
		s.FundAcc(owner, coins)
		lock, err := s.App.LockupKeeper.CreateLock(s.Ctx, owner, coins, time.Hour)
		s.Require().NoError(err)
		lockIDs[i] = lock.ID
		if receiver != "" {
			s.Require().NoError(s.App.LockupKeeper.SetLockRewardReceiverAddress(s.Ctx, lock.ID, owner, receiver))
		}
	}

	s.runUpgrade()

	for i, lockID := range lockIDs {
		lock, err := s.App.LockupKeeper.GetLockByID(s.Ctx, lockID)
		s.Require().NoError(err)
		s.Require().Equal(expectedReceivers[i], lock.RewardReceiverAddress, "lock %d", lockID)
		s.Require().Equal(owner.String(), lock.Owner)
	}
}
