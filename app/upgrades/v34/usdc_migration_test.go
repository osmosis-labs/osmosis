package v34_test

import (
	"encoding/json"
	"time"

	"cosmossdk.io/collections"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
	icatypes "github.com/cosmos/ibc-go/v8/modules/apps/27-interchain-accounts/types"
	transfertypes "github.com/cosmos/ibc-go/v8/modules/apps/transfer/types"
	channeltypes "github.com/cosmos/ibc-go/v8/modules/core/04-channel/types"

	"github.com/osmosis-labs/osmosis/osmomath"
	"github.com/osmosis-labs/osmosis/v33/app/apptesting"
	"github.com/osmosis-labs/osmosis/v33/app/keepers"
	v34 "github.com/osmosis-labs/osmosis/v33/app/upgrades/v34"
	incentivestypes "github.com/osmosis-labs/osmosis/v33/x/incentives/types"
)

// otherAlloyDenom is the second asset of the test alloy transmuter.
const otherAlloyDenom = "usdc.axl"

// prepareAlloyTransmuter creates an alloy transmuter holding 1e9 of denom and 1e9 of otherAlloyDenom
// with normalization factors of 1, and returns its address and alloyed denom.
func (s *UpgradeTestSuite) prepareAlloyTransmuter(denom string) (string, string) {
	pool := s.PrepareCustomTransmuterPoolV3(s.TestAccs[0], []string{denom, otherAlloyDenom}, []uint16{1, 1})
	contract := pool.GetContractAddress()
	return contract, "factory/" + contract + "/alloyed/" + apptesting.DefaultAlloyedSubDenom
}

// migrateAlloy runs the migration against transmuter without limiter lifting (Admin empty).
func (s *UpgradeTestSuite) migrateAlloy(denom, transmuter, alloyed string, excluded, unindexed, neverSigned []sdk.AccAddress) v34.AlloyMigrationResult {
	result, err := v34.MigrateToAlloy(s.Ctx, &s.App.AppKeepers, v34.AlloyMigration{
		Name: denom, Transmuter: transmuter, Denom: denom, AlloyedDenom: alloyed,
		Excluded: excluded, UnindexedHolders: unindexed, NeverSigned: neverSigned, MaxHolders: 100,
	})
	s.Require().NoError(err)
	return result
}

// TestMigrateToAlloy checks that user accounts are migrated 1:1, that only spendable vesting coins
// move, that transmuter liquidity increases by the deposited total, and that module accounts,
// contracts, ICA host accounts (even with a public key), accounts without a public key, and
// excluded accounts are left alone.
func (s *UpgradeTestSuite) TestMigrateToAlloy() {
	denom := v34.NobleUSDCDenom
	transmuter, alloyed := s.prepareAlloyTransmuter(denom)
	transmuterAddr := sdk.MustAccAddressFromBech32(transmuter)
	reservesBefore := s.App.BankKeeper.GetBalance(s.Ctx, transmuterAddr, denom).Amount

	// A second contract that merely holds the denom. Its balance is not deposited.
	otherPool := s.PrepareCustomTransmuterPoolV3(s.TestAccs[0], []string{"ibc/other", otherAlloyDenom}, []uint16{1, 1})
	otherContract := sdk.MustAccAddressFromBech32(otherPool.GetContractAddress())
	s.FundAcc(otherContract, sdk.NewCoins(sdk.NewInt64Coin(denom, 42)))

	userA, userB := s.newUser(), s.newUser()
	s.FundAcc(userA, sdk.NewCoins(sdk.NewInt64Coin(denom, 1_000), sdk.NewInt64Coin("uosmo", 7)))
	s.FundAcc(userB, sdk.NewCoins(sdk.NewInt64Coin(denom, 25_000_000)))

	// A delayed vesting account with 400 of its 1,000 still locked.
	vesting := s.newVestingAccount(sdk.NewInt64Coin(denom, 1_000), sdk.NewInt64Coin(denom, 400))

	moduleCoins := sdk.NewCoins(sdk.NewInt64Coin(denom, 5_000))
	s.FundModuleAcc(incentivestypes.ModuleName, moduleCoins)
	moduleAddr := s.App.AccountKeeper.GetModuleAddress(incentivestypes.ModuleName)
	moduleBefore := s.App.BankKeeper.GetBalance(s.Ctx, moduleAddr, denom)

	// An ICA host account with a public key set must still be skipped.
	icaAddr := s.newICAHostAccount(true)
	s.FundAcc(icaAddr, sdk.NewCoins(sdk.NewInt64Coin(denom, 1_500)))

	// An account that has never signed, and an explicitly excluded account.
	noPubKey, excluded := apptesting.CreateRandomAccounts(1)[0], s.newUser()
	s.FundAcc(noPubKey, sdk.NewCoins(sdk.NewInt64Coin(denom, 300)))
	s.FundAcc(excluded, sdk.NewCoins(sdk.NewInt64Coin(denom, 900)))

	result := s.migrateAlloy(denom, transmuter, alloyed, []sdk.AccAddress{excluded}, nil, nil)

	s.Require().Equal(3, result.Migrated)
	s.Require().Equal(0, result.Failed)
	// The module account, the transmuter, the other contract, the ICA host account, the account
	// without a public key, and the excluded account.
	s.Require().Equal(6, result.Skipped)
	s.Require().Equal(osmomath.NewInt(1_000+25_000_000+600), result.Total)

	s.Require().True(s.App.BankKeeper.GetBalance(s.Ctx, userA, denom).IsZero())
	s.Require().Equal(osmomath.NewInt(1_000), s.App.BankKeeper.GetBalance(s.Ctx, userA, alloyed).Amount)
	s.Require().Equal(osmomath.NewInt(7), s.App.BankKeeper.GetBalance(s.Ctx, userA, "uosmo").Amount)
	s.Require().True(s.App.BankKeeper.GetBalance(s.Ctx, userB, denom).IsZero())
	s.Require().Equal(osmomath.NewInt(25_000_000), s.App.BankKeeper.GetBalance(s.Ctx, userB, alloyed).Amount)

	s.Require().Equal(osmomath.NewInt(400), s.App.BankKeeper.GetBalance(s.Ctx, vesting, denom).Amount)
	s.Require().Equal(osmomath.NewInt(600), s.App.BankKeeper.GetBalance(s.Ctx, vesting, alloyed).Amount)

	s.Require().Equal(moduleBefore, s.App.BankKeeper.GetBalance(s.Ctx, moduleAddr, denom))
	s.Require().Equal(osmomath.NewInt(42), s.App.BankKeeper.GetBalance(s.Ctx, otherContract, denom).Amount)
	s.Require().True(s.App.BankKeeper.GetBalance(s.Ctx, otherContract, alloyed).IsZero())
	s.Require().Equal(osmomath.NewInt(1_500), s.App.BankKeeper.GetBalance(s.Ctx, icaAddr, denom).Amount)
	s.Require().True(s.App.BankKeeper.GetBalance(s.Ctx, icaAddr, alloyed).IsZero())
	s.Require().Equal(osmomath.NewInt(300), s.App.BankKeeper.GetBalance(s.Ctx, noPubKey, denom).Amount)
	s.Require().Equal(osmomath.NewInt(900), s.App.BankKeeper.GetBalance(s.Ctx, excluded, denom).Amount)
	s.Require().Equal(reservesBefore.Add(result.Total), s.App.BankKeeper.GetBalance(s.Ctx, transmuterAddr, denom).Amount)

	// The contract's own accounting includes the deposits, so holders can exit back to the denom.
	liquidity, err := s.App.CosmwasmPoolKeeper.GetTotalPoolLiquidity(s.Ctx, s.transmuterPoolID(transmuter))
	s.Require().NoError(err)
	s.Require().Equal(reservesBefore.Add(result.Total), liquidity.AmountOf(denom))
}

// TestMigrateToAlloyNeverSigned checks that pubkey-less accounts are only migrated when on the
// NeverSigned allowlist and still plain BaseAccounts that are not contracts.
func (s *UpgradeTestSuite) TestMigrateToAlloyNeverSigned() {
	denom := v34.NobleUSDCDenom
	transmuter, alloyed := s.prepareAlloyTransmuter(denom)

	listedPlain := apptesting.CreateRandomAccounts(1)[0]
	s.FundAcc(listedPlain, sdk.NewCoins(sdk.NewInt64Coin(denom, 700)))
	s.unindex(listedPlain, denom)

	unlistedPlain := apptesting.CreateRandomAccounts(1)[0]
	s.FundAcc(unlistedPlain, sdk.NewCoins(sdk.NewInt64Coin(denom, 300)))

	// A contract listed on NeverSigned must still be skipped.
	otherPool := s.PrepareCustomTransmuterPoolV3(s.TestAccs[0], []string{"ibc/other", otherAlloyDenom}, []uint16{1, 1})
	listedContract := sdk.MustAccAddressFromBech32(otherPool.GetContractAddress())
	s.FundAcc(listedContract, sdk.NewCoins(sdk.NewInt64Coin(denom, 42)))

	// A pubkey-less ICA host account listed on NeverSigned must still be skipped.
	listedICA := s.newICAHostAccount(false)
	s.FundAcc(listedICA, sdk.NewCoins(sdk.NewInt64Coin(denom, 150)))

	// A pubkey-less delayed vesting account listed on NeverSigned is not a BaseAccount and is skipped.
	listedVesting := apptesting.CreateRandomAccounts(1)[0]
	base := authtypes.NewBaseAccount(listedVesting, nil, s.App.AccountKeeper.NextAccountNumber(s.Ctx), 0)
	vestAcc, err := vestingtypes.NewDelayedVestingAccount(base, sdk.NewCoins(sdk.NewInt64Coin(denom, 100)), s.Ctx.BlockTime().Add(365*24*3600*1e9).Unix())
	s.Require().NoError(err)
	s.App.AccountKeeper.SetAccount(s.Ctx, vestAcc)
	s.FundAcc(listedVesting, sdk.NewCoins(sdk.NewInt64Coin(denom, 250)))

	neverSigned := []sdk.AccAddress{listedPlain, listedContract, listedICA, listedVesting}
	result := s.migrateAlloy(denom, transmuter, alloyed, nil, nil, neverSigned)

	s.Require().Equal(1, result.Migrated)
	s.Require().Equal(0, result.Failed)
	s.Require().Equal(osmomath.NewInt(700), result.Total)
	s.Require().True(s.App.BankKeeper.GetBalance(s.Ctx, listedPlain, denom).IsZero())
	s.Require().Equal(osmomath.NewInt(700), s.App.BankKeeper.GetBalance(s.Ctx, listedPlain, alloyed).Amount)
	s.Require().Equal(osmomath.NewInt(300), s.App.BankKeeper.GetBalance(s.Ctx, unlistedPlain, denom).Amount)
	s.Require().Equal(osmomath.NewInt(42), s.App.BankKeeper.GetBalance(s.Ctx, listedContract, denom).Amount)
	s.Require().Equal(osmomath.NewInt(150), s.App.BankKeeper.GetBalance(s.Ctx, listedICA, denom).Amount)
	s.Require().Equal(osmomath.NewInt(250), s.App.BankKeeper.GetBalance(s.Ctx, listedVesting, denom).Amount)
}

// TestMigrateToAlloyUnindexedHolders checks that holders missing from the bank denom index are
// migrated when listed, and only once when they are also in the index.
func (s *UpgradeTestSuite) TestMigrateToAlloyUnindexedHolders() {
	denom := v34.NobleUSDCDenom
	transmuter, alloyed := s.prepareAlloyTransmuter(denom)
	indexed, unindexed, emptied := s.newUser(), s.newUser(), s.newUser()
	s.FundAcc(indexed, sdk.NewCoins(sdk.NewInt64Coin(denom, 1_000)))
	s.FundAcc(unindexed, sdk.NewCoins(sdk.NewInt64Coin(denom, 300)))
	s.unindex(unindexed, denom)

	// The index alone misses the unindexed holder.
	holders, err := v34.CollectHolders(s.Ctx, &s.App.AppKeepers, denom, nil, 100)
	s.Require().NoError(err)
	s.Require().NotContains(holders, unindexed)

	// indexed is also in the index, and emptied has none of the denom.
	result := s.migrateAlloy(denom, transmuter, alloyed, nil, []sdk.AccAddress{unindexed, indexed, emptied}, nil)

	s.Require().Equal(2, result.Migrated)
	s.Require().Equal(osmomath.NewInt(1_300), result.Total)
	s.Require().True(s.App.BankKeeper.GetBalance(s.Ctx, unindexed, denom).IsZero())
	s.Require().Equal(osmomath.NewInt(300), s.App.BankKeeper.GetBalance(s.Ctx, unindexed, alloyed).Amount)
	s.Require().Equal(osmomath.NewInt(1_000), s.App.BankKeeper.GetBalance(s.Ctx, indexed, alloyed).Amount)
	s.Require().True(s.App.BankKeeper.GetBalance(s.Ctx, emptied, alloyed).IsZero())
}

// TestMigrateToAlloyKeepsIBCEscrow checks that coins escrowed for a counterparty chain stay in the
// escrow, so tokens returning from that chain can still be unescrowed.
func (s *UpgradeTestSuite) TestMigrateToAlloyKeepsIBCEscrow() {
	denom := v34.NobleUSDCDenom
	transmuter, alloyed := s.prepareAlloyTransmuter(denom)

	escrow := transfertypes.GetEscrowAddress(transfertypes.PortID, "channel-0")
	escrowed := sdk.NewInt64Coin(denom, 8_692_065)
	s.FundAcc(escrow, sdk.NewCoins(escrowed))
	s.App.TransferKeeper.SetTotalEscrowForDenom(s.Ctx, escrowed)

	result := s.migrateAlloy(denom, transmuter, alloyed, nil, nil, nil)
	s.Require().Zero(result.Migrated)
	s.Require().Equal(escrowed, s.App.BankKeeper.GetBalance(s.Ctx, escrow, denom))

	receiver := s.TestAccs[1]
	packet := channeltypes.Packet{
		Sequence:           1,
		SourcePort:         transfertypes.PortID,
		SourceChannel:      "channel-141",
		DestinationPort:    transfertypes.PortID,
		DestinationChannel: "channel-0",
	}
	data := transfertypes.NewFungibleTokenPacketData("transfer/channel-141/"+denom, escrowed.Amount.String(), "cosmos1sender", receiver.String(), "")
	s.Require().NoError(s.App.TransferKeeper.OnRecvPacket(s.Ctx, packet, data))
	s.Require().Equal(escrowed, s.App.BankKeeper.GetBalance(s.Ctx, receiver, denom))
}

// TestMigrateToAlloyIsolatesFailures checks that a rejected deposit is rolled back without
// affecting the other accounts.
func (s *UpgradeTestSuite) TestMigrateToAlloyIsolatesFailures() {
	denom := v34.NobleUSDCDenom
	transmuter, alloyed := s.prepareAlloyTransmuter(denom)

	// The denom may not exceed 60% of the pool: a 1e8 deposit fits, a 1e10 deposit does not.
	s.registerStaticLimiter(transmuter, denom, "0.6")
	small, large := s.newUser(), s.newUser()
	s.FundAcc(small, sdk.NewCoins(sdk.NewInt64Coin(denom, 100_000_000)))
	s.FundAcc(large, sdk.NewCoins(sdk.NewInt64Coin(denom, 10_000_000_000)))

	result := s.migrateAlloy(denom, transmuter, alloyed, nil, nil, nil)
	s.Require().Equal(1, result.Migrated)
	s.Require().Equal(1, result.Failed)

	s.Require().True(s.App.BankKeeper.GetBalance(s.Ctx, small, denom).IsZero())
	s.Require().Equal(osmomath.NewInt(100_000_000), s.App.BankKeeper.GetBalance(s.Ctx, small, alloyed).Amount)
	s.Require().Equal(osmomath.NewInt(10_000_000_000), s.App.BankKeeper.GetBalance(s.Ctx, large, denom).Amount)
	s.Require().True(s.App.BankKeeper.GetBalance(s.Ctx, large, alloyed).IsZero())
}

// TestMigrateToAlloyLiftsLimitersWhenAdminSet checks that setting Admin lifts the denom's limiters
// during deposits and restores their configured bounds afterwards.
func (s *UpgradeTestSuite) TestMigrateToAlloyLiftsLimitersWhenAdminSet() {
	denom := v34.NobleUSDCDenom
	transmuter, alloyed := s.prepareAlloyTransmuter(denom)
	s.registerStaticLimiter(transmuter, denom, "0.5")
	s.registerChangeLimiter(transmuter, denom, "0.001")
	s.registerStaticLimiter(transmuter, otherAlloyDenom, "0.9")
	limitersBefore := s.listLimiters(transmuter)

	s.joinTransmuter(transmuter, s.TestAccs[0], sdk.NewInt64Coin(otherAlloyDenom, 1_000_000))
	s.Ctx = s.Ctx.WithBlockTime(s.Ctx.BlockTime().Add(10 * time.Minute))
	s.Require().ErrorContains(s.tryJoinTransmuter(transmuter, sdk.NewInt64Coin(denom, 10_000_000)), "Upper limit exceeded")

	user := s.newUser()
	s.FundAcc(user, sdk.NewCoins(sdk.NewInt64Coin(denom, 1_000_000_000)))

	result, err := v34.MigrateToAlloy(s.Ctx, &s.App.AppKeepers, v34.AlloyMigration{
		Name: "Noble USDC to allUSDC", Transmuter: transmuter, Admin: s.TestAccs[0],
		Denom: denom, AlloyedDenom: alloyed, MaxHolders: 100,
	})
	s.Require().NoError(err)
	s.Require().Equal(1, result.Migrated)
	s.Require().Equal(0, result.Failed)
	s.Require().True(s.App.BankKeeper.GetBalance(s.Ctx, user, denom).IsZero())
	s.Require().Equal(osmomath.NewInt(1_000_000_000), s.App.BankKeeper.GetBalance(s.Ctx, user, alloyed).Amount)

	// Limiters are restored and enforce their configured bounds again.
	s.Require().Equal(boundsOf(limitersBefore), boundsOf(s.listLimiters(transmuter)))
	s.Require().ErrorContains(s.tryJoinTransmuter(transmuter, sdk.NewInt64Coin(denom, 10_000_000)), "Upper limit exceeded")
}

// TestMigrateToAlloyRequiresMatchingAdmin checks that a non-empty wrong Admin aborts with no state change.
func (s *UpgradeTestSuite) TestMigrateToAlloyRequiresMatchingAdmin() {
	denom := v34.NobleUSDCDenom
	transmuter, alloyed := s.prepareAlloyTransmuter(denom)
	holder := s.newUser()
	s.FundAcc(holder, sdk.NewCoins(sdk.NewInt64Coin(denom, 1_000)))

	_, err := v34.MigrateToAlloy(s.Ctx, &s.App.AppKeepers, v34.AlloyMigration{
		Name: "Noble USDC to allUSDC", Transmuter: transmuter, Admin: s.TestAccs[1],
		Denom: denom, AlloyedDenom: alloyed, MaxHolders: 100,
	})
	s.Require().ErrorContains(err, "expected "+s.TestAccs[1].String())
	s.Require().Equal(osmomath.NewInt(1_000), s.App.BankKeeper.GetBalance(s.Ctx, holder, denom).Amount)
}

// TestMigrateToAlloyPreflight checks that a failed pre-flight changes nothing.
func (s *UpgradeTestSuite) TestMigrateToAlloyPreflight() {
	denom := v34.NobleUSDCDenom
	holder := s.newUser()
	s.FundAcc(holder, sdk.NewCoins(sdk.NewInt64Coin(denom, 1_000)))

	s.Run("denom not listed", func() {
		pool := s.PrepareCustomTransmuterPoolV3(s.TestAccs[0], []string{"ibc/other", otherAlloyDenom}, []uint16{1, 1})
		contract := pool.GetContractAddress()
		s.expectPreflightSkip(holder, denom, contract, "factory/"+contract+"/alloyed/"+apptesting.DefaultAlloyedSubDenom, "does not list")
	})
	s.Run("alloyed denom not listed", func() {
		transmuter, _ := s.prepareAlloyTransmuter(denom)
		s.expectPreflightSkip(holder, denom, transmuter, "factory/"+transmuter+"/alloyed/not-the-share", "does not list")
	})
	s.Run("normalization mismatch", func() {
		pool := s.PrepareCustomTransmuterPoolV3WithNormalization(s.TestAccs[0], []string{denom, otherAlloyDenom}, []string{"1000", "1"}, []uint16{1, 1})
		contract := pool.GetContractAddress()
		s.expectPreflightSkip(holder, denom, contract, "factory/"+contract+"/alloyed/"+apptesting.DefaultAlloyedSubDenom, "normalization factor")
	})
	s.Run("inactive pool", func() {
		transmuter, alloyed := s.prepareAlloyTransmuter(denom)
		s.execTransmuter(transmuter, map[string]any{"set_active_status": map[string]any{"active": false}})
		s.expectPreflightSkip(holder, denom, transmuter, alloyed, "not active")
	})
	s.Run("corrupted denom", func() {
		transmuter, alloyed := s.prepareAlloyTransmuter(denom)
		s.execTransmuter(transmuter, map[string]any{"mark_corrupted_assets": map[string]any{"denoms": []string{denom}}})
		s.expectPreflightSkip(holder, denom, transmuter, alloyed, "corrupted")
	})
	s.Run("missing contract", func() {
		missing := apptesting.CreateRandomAccounts(1)[0].String()
		s.expectPreflightSkip(holder, denom, missing, "factory/"+missing+"/alloyed/allUSDC", "not a contract")
	})
}

// TestMigrateToAlloyHolderCap checks that exceeding MaxHolders changes nothing.
func (s *UpgradeTestSuite) TestMigrateToAlloyHolderCap() {
	denom := v34.NobleUSDCDenom
	transmuter, alloyed := s.prepareAlloyTransmuter(denom)
	holder := s.newUser()
	s.FundAcc(holder, sdk.NewCoins(sdk.NewInt64Coin(denom, 1_000)))
	before := s.App.BankKeeper.GetAllBalances(s.Ctx, holder)

	_, err := v34.MigrateToAlloy(s.Ctx, &s.App.AppKeepers, v34.AlloyMigration{
		Name: "Noble USDC to allUSDC", Transmuter: transmuter, Denom: denom, AlloyedDenom: alloyed, MaxHolders: 1,
	})
	s.Require().ErrorContains(err, "more than 1 holders")
	s.Require().Equal(before, s.App.BankKeeper.GetAllBalances(s.Ctx, holder))
}

// expectPreflightSkip runs the migration and checks that it fails without moving the holder's funds.
func (s *UpgradeTestSuite) expectPreflightSkip(holder sdk.AccAddress, denom, transmuter, alloyed, errContains string) {
	before := s.App.BankKeeper.GetAllBalances(s.Ctx, holder)
	_, err := v34.MigrateToAlloy(s.Ctx, &s.App.AppKeepers, v34.AlloyMigration{
		Name: denom, Transmuter: transmuter, Denom: denom, AlloyedDenom: alloyed, MaxHolders: 100,
	})
	s.Require().ErrorContains(err, errContains)
	s.Require().Equal(before, s.App.BankKeeper.GetAllBalances(s.Ctx, holder))
	s.Require().True(s.App.BankKeeper.GetBalance(s.Ctx, holder, denom).IsPositive())
}

// TestCollectHoldersCap checks that the holder list is bounded and counts listed unindexed holders.
func (s *UpgradeTestSuite) TestCollectHoldersCap() {
	denom := v34.NobleUSDCDenom
	accs := apptesting.CreateRandomAccounts(3)
	for _, acc := range accs {
		s.FundAcc(acc, sdk.NewCoins(sdk.NewInt64Coin(denom, 1)))
	}
	s.unindex(accs[2], denom)

	holders, err := v34.CollectHolders(s.Ctx, &s.App.AppKeepers, denom, accs[2:], 3)
	s.Require().NoError(err)
	s.Require().ElementsMatch(accs, holders)

	_, err = v34.CollectHolders(s.Ctx, &s.App.AppKeepers, denom, accs[2:], 2)
	s.Require().ErrorContains(err, "more than 2 holders")
}

// TestNobleUSDCPlaceholders checks that the embedded holder lists are empty scan placeholders.
func (s *UpgradeTestSuite) TestNobleUSDCPlaceholders() {
	s.Require().Contains(v34.NobleUSDCUnindexedHolders, "TODO(scan)")
	s.Require().NotContains(v34.NobleUSDCUnindexedHolders, "osmo1")
	unindexed, err := v34.ParseAddresses(v34.NobleUSDCUnindexedHolders, v34.MaxNobleUSDCHoldersToMigrate)
	s.Require().NoError(err)
	s.Require().Empty(unindexed)

	s.Require().Contains(v34.NobleUSDCNeverSignedHolders, "TODO(scan)")
	s.Require().NotContains(v34.NobleUSDCNeverSignedHolders, "osmo1")
	neverSigned, err := v34.ParseAddresses(v34.NobleUSDCNeverSignedHolders, v34.MaxNobleUSDCHoldersToMigrate)
	s.Require().NoError(err)
	s.Require().Empty(neverSigned)

	m, err := v34.MainnetNobleUSDCMigration(s.Ctx, &s.App.AppKeepers)
	s.Require().NoError(err)
	s.Require().Equal("Noble USDC to allUSDC", m.Name)
	s.Require().Equal(v34.NobleUSDCDenom, m.Denom)
	s.Require().Equal(v34.AllUSDCDenom, m.AlloyedDenom)
	s.Require().Equal(v34.AllUSDCTransmuterAddress, m.Transmuter)
	s.Require().Equal(v34.MaxNobleUSDCHoldersToMigrate, m.MaxHolders)
	s.Require().Empty(m.Admin)
	s.Require().Empty(m.Excluded)
	s.Require().Empty(m.UnindexedHolders)
	s.Require().Empty(m.NeverSigned)
}

// TestUpgradeSkipsUSDCMigrationOffMainnet checks that a non-mainnet upgrade skips the migration
// and still resets x/slashing liveness.
func (s *UpgradeTestSuite) TestUpgradeSkipsUSDCMigrationOffMainnet() {
	s.Ctx = s.Ctx.WithChainID("osmosis-testnet")
	consAddrs, _ := s.bondedValidators()
	s.setForkLivenessState(consAddrs)

	transmuter, alloyed := s.prepareAlloyTransmuter(v34.NobleUSDCDenom)
	holder := s.newUser()
	s.FundAcc(holder, sdk.NewCoins(sdk.NewInt64Coin(v34.NobleUSDCDenom, 500)))

	called := false
	restore := v34.SetNobleUSDCMigrationBuilderForTest(func(sdk.Context, *keepers.AppKeepers) (v34.AlloyMigration, error) {
		called = true
		return v34.AlloyMigration{
			Name: "Noble USDC to allUSDC", Transmuter: transmuter, Denom: v34.NobleUSDCDenom,
			AlloyedDenom: alloyed, MaxHolders: 100,
		}, nil
	})
	defer restore()

	s.runUpgrade()
	s.Require().False(called)
	s.Require().Equal(osmomath.NewInt(500), s.App.BankKeeper.GetBalance(s.Ctx, holder, v34.NobleUSDCDenom).Amount)
	s.Require().Empty(s.prefixKeys(v34.LegacyMissedBlockBitmapKeyPrefix))
}

// TestUpgradeRunsUSDCMigrationOnMainnet checks that a mainnet upgrade runs the migration.
func (s *UpgradeTestSuite) TestUpgradeRunsUSDCMigrationOnMainnet() {
	s.Ctx = s.Ctx.WithChainID(v34.MainnetChainID)
	consAddrs, _ := s.bondedValidators()
	s.setForkLivenessState(consAddrs)

	transmuter, alloyed := s.prepareAlloyTransmuter(v34.NobleUSDCDenom)
	holder := s.newUser()
	s.FundAcc(holder, sdk.NewCoins(sdk.NewInt64Coin(v34.NobleUSDCDenom, 2_000)))

	restore := v34.SetNobleUSDCMigrationBuilderForTest(func(sdk.Context, *keepers.AppKeepers) (v34.AlloyMigration, error) {
		return v34.AlloyMigration{
			Name: "Noble USDC to allUSDC", Transmuter: transmuter, Denom: v34.NobleUSDCDenom,
			AlloyedDenom: alloyed, MaxHolders: 100,
		}, nil
	})
	defer restore()

	s.runUpgrade()
	s.Require().True(s.App.BankKeeper.GetBalance(s.Ctx, holder, v34.NobleUSDCDenom).IsZero())
	s.Require().Equal(osmomath.NewInt(2_000), s.App.BankKeeper.GetBalance(s.Ctx, holder, alloyed).Amount)
	s.Require().Empty(s.prefixKeys(v34.LegacyMissedBlockBitmapKeyPrefix))
}

// TestUpgradeMainnetWithoutTransmuter checks that a mainnet upgrade without the transmuter neither
// halts nor moves Noble USDC, while x/slashing liveness is still reset.
func (s *UpgradeTestSuite) TestUpgradeMainnetWithoutTransmuter() {
	s.Ctx = s.Ctx.WithChainID(v34.MainnetChainID)
	consAddrs, _ := s.bondedValidators()
	s.setForkLivenessState(consAddrs)

	holder := s.newUser()
	s.FundAcc(holder, sdk.NewCoins(sdk.NewInt64Coin(v34.NobleUSDCDenom, 500)))

	s.runUpgrade()
	s.Require().Equal(osmomath.NewInt(500), s.App.BankKeeper.GetBalance(s.Ctx, holder, v34.NobleUSDCDenom).Amount)
	s.Require().Empty(s.prefixKeys(v34.LegacyMissedBlockBitmapKeyPrefix))
}

// newUser creates an account that has signed a transaction, so it has a public key.
func (s *UpgradeTestSuite) newUser() sdk.AccAddress {
	pub := secp256k1.GenPrivKey().PubKey()
	addr := sdk.AccAddress(pub.Address())
	acc := s.App.AccountKeeper.NewAccountWithAddress(s.Ctx, addr)
	s.Require().NoError(acc.SetPubKey(pub))
	s.App.AccountKeeper.SetAccount(s.Ctx, acc)
	return addr
}

// newICAHostAccount creates an interchain account, optionally with a public key set.
func (s *UpgradeTestSuite) newICAHostAccount(withPubKey bool) sdk.AccAddress {
	var pub = secp256k1.GenPrivKey().PubKey()
	addr := sdk.AccAddress(pub.Address())
	if !withPubKey {
		pub = nil
	}
	baseAcc := authtypes.NewBaseAccount(addr, pub, s.App.AccountKeeper.NextAccountNumber(s.Ctx), 0)
	icaAcc := icatypes.NewInterchainAccount(baseAcc, "cosmos1owner")
	s.App.AccountKeeper.SetAccount(s.Ctx, icaAcc)
	return addr
}

// unindex removes the balance of addr from the bank denom index, as on mainnet for balances
// unchanged since the index was added back.
func (s *UpgradeTestSuite) unindex(addr sdk.AccAddress, denom string) {
	s.Require().NoError(s.App.BankKeeper.Balances.Indexes.Denom.Unreference(s.Ctx, collections.Join(addr, denom), nil))
}

// newVestingAccount creates a funded delayed vesting account with a public key whose locked coins are
// still vesting.
func (s *UpgradeTestSuite) newVestingAccount(funds, locked sdk.Coin) sdk.AccAddress {
	pub := secp256k1.GenPrivKey().PubKey()
	addr := sdk.AccAddress(pub.Address())
	base := authtypes.NewBaseAccount(addr, pub, 0, 0)
	acc, err := vestingtypes.NewDelayedVestingAccount(base, sdk.NewCoins(locked), s.Ctx.BlockTime().Add(365*24*3600*1e9).Unix())
	s.Require().NoError(err)
	s.App.AccountKeeper.SetAccount(s.Ctx, s.App.AccountKeeper.NewAccount(s.Ctx, acc))
	s.FundAcc(addr, sdk.NewCoins(funds))
	s.Require().Equal(funds.Sub(locked), s.App.BankKeeper.SpendableCoin(s.Ctx, addr, funds.Denom))
	return addr
}

// registerStaticLimiter registers a static limiter on the transmuter, executed by its admin.
func (s *UpgradeTestSuite) registerStaticLimiter(transmuter, denom, upperLimit string) {
	s.execTransmuter(transmuter, map[string]any{"register_limiter": map[string]any{
		"denom":          denom,
		"label":          "static",
		"limiter_params": map[string]any{"static_limiter": map[string]any{"upper_limit": upperLimit}},
	}})
}

// registerChangeLimiter registers a change limiter with a one hour window on the transmuter,
// executed by its admin.
func (s *UpgradeTestSuite) registerChangeLimiter(transmuter, denom, boundaryOffset string) {
	s.execTransmuter(transmuter, map[string]any{"register_limiter": map[string]any{
		"denom": denom,
		"label": "change",
		"limiter_params": map[string]any{"change_limiter": map[string]any{
			"window_config":   map[string]any{"window_size": "3600000000000", "division_count": "6"},
			"boundary_offset": boundaryOffset,
		}},
	}})
}

// listLimiters returns the transmuter's limiters by denom and label.
func (s *UpgradeTestSuite) listLimiters(transmuter string) map[[2]string]map[string]map[string]any {
	bz, err := s.App.WasmKeeper.QuerySmart(s.Ctx, sdk.MustAccAddressFromBech32(transmuter), []byte(`{"list_limiters": {}}`))
	s.Require().NoError(err)
	var resp struct {
		Limiters [][2]json.RawMessage `json:"limiters"`
	}
	s.Require().NoError(json.Unmarshal(bz, &resp))
	limiters := make(map[[2]string]map[string]map[string]any, len(resp.Limiters))
	for _, entry := range resp.Limiters {
		var key [2]string
		var limiter map[string]map[string]any
		s.Require().NoError(json.Unmarshal(entry[0], &key))
		s.Require().NoError(json.Unmarshal(entry[1], &limiter))
		limiters[key] = limiter
	}
	return limiters
}

// boundsOf returns the type and configured bound of each limiter, leaving out the moving average
// state of change limiters, which deposits update.
func boundsOf(limiters map[[2]string]map[string]map[string]any) map[[2]string]string {
	bounds := make(map[[2]string]string, len(limiters))
	for key, limiter := range limiters {
		if static, ok := limiter["static_limiter"]; ok {
			bounds[key] = "static " + static["upper_limit"].(string)
		} else {
			bounds[key] = "change " + limiter["change_limiter"]["boundary_offset"].(string)
		}
	}
	return bounds
}

// joinTransmuter funds sender with coin and deposits it into the transmuter.
func (s *UpgradeTestSuite) joinTransmuter(transmuter string, sender sdk.AccAddress, coin sdk.Coin) {
	s.FundAcc(sender, sdk.NewCoins(coin))
	_, err := s.App.ContractKeeper.Execute(s.Ctx, sdk.MustAccAddressFromBech32(transmuter), sender, []byte(`{"join_pool": {}}`), sdk.NewCoins(coin))
	s.Require().NoError(err)
}

// tryJoinTransmuter deposits coin into the transmuter from a new account in a discarded cache
// context, and returns the error of the deposit.
func (s *UpgradeTestSuite) tryJoinTransmuter(transmuter string, coin sdk.Coin) error {
	ctx := s.Ctx
	defer func() { s.Ctx = ctx }()
	s.Ctx, _ = ctx.CacheContext()
	sender := apptesting.CreateRandomAccounts(1)[0]
	s.FundAcc(sender, sdk.NewCoins(coin))
	_, err := s.App.ContractKeeper.Execute(s.Ctx, sdk.MustAccAddressFromBech32(transmuter), sender, []byte(`{"join_pool": {}}`), sdk.NewCoins(coin))
	return err
}

// execTransmuter executes msg on the transmuter as its admin.
func (s *UpgradeTestSuite) execTransmuter(transmuter string, msg any) {
	bz, err := json.Marshal(msg)
	s.Require().NoError(err)
	_, err = s.App.ContractKeeper.Execute(s.Ctx, sdk.MustAccAddressFromBech32(transmuter), s.TestAccs[0], bz, nil)
	s.Require().NoError(err)
}

// transmuterPoolID returns the cosmwasm pool ID of the given contract.
func (s *UpgradeTestSuite) transmuterPoolID(contract string) uint64 {
	pools, err := s.App.CosmwasmPoolKeeper.GetPoolsWithWasmKeeper(s.Ctx)
	s.Require().NoError(err)
	for _, pool := range pools {
		if pool.GetAddress().String() == contract {
			return pool.GetId()
		}
	}
	s.FailNow("pool not found", contract)
	return 0
}
