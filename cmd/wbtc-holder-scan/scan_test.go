package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cosmossdk.io/collections"
	"cosmossdk.io/math"
	tmdb "github.com/cometbft/cometbft-db"
	"github.com/cometbft/cometbft/crypto/ed25519"
	sm "github.com/cometbft/cometbft/state"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sdk "github.com/cosmos/cosmos-sdk/types"
	transfertypes "github.com/cosmos/ibc-go/v8/modules/apps/transfer/types"
	channeltypes "github.com/cosmos/ibc-go/v8/modules/core/04-channel/types"
	"github.com/stretchr/testify/suite"

	"github.com/osmosis-labs/osmosis/osmomath"
	"github.com/osmosis-labs/osmosis/v33/app/apptesting"
	incentivestypes "github.com/osmosis-labs/osmosis/v33/x/incentives/types"
)

const testDenom = "factory/osmo1z0qrq605sjgcqpylfl4aa6s90x738j7m58wyatt0tdzflg2ha26q67k743/wbtc"

type ScanTestSuite struct {
	apptesting.KeeperTestHelper
}

func TestScanTestSuite(t *testing.T) {
	suite.Run(t, new(ScanTestSuite))
}

func (s *ScanTestSuite) SetupTest() {
	s.Setup()
}

// TestScanFindsUnindexedHoldersAndClassifies checks that the full scan finds a holder missing from
// the denom index, reconciles with supply, and classifies each kind of holder.
func (s *ScanTestSuite) TestScanFindsUnindexedHoldersAndClassifies() {
	user := s.userWithPubKey()
	noPubKey := apptesting.CreateRandomAccounts(1)[0]
	unindexed := s.userWithPubKey()
	s.FundAcc(user, sdk.NewCoins(sdk.NewInt64Coin(testDenom, 1_000)))
	s.FundAcc(noPubKey, sdk.NewCoins(sdk.NewInt64Coin(testDenom, 20)))
	s.FundAcc(unindexed, sdk.NewCoins(sdk.NewInt64Coin(testDenom, 300)))
	s.FundModuleAcc(incentivestypes.ModuleName, sdk.NewCoins(sdk.NewInt64Coin(testDenom, 4_000)))

	// An open transfer channel whose escrow holds the denom.
	s.App.IBCKeeper.ChannelKeeper.SetChannel(s.Ctx, transfertypes.PortID, "channel-0", channeltypes.Channel{
		State: channeltypes.OPEN, Ordering: channeltypes.UNORDERED,
		Counterparty: channeltypes.NewCounterparty(transfertypes.PortID, "channel-141"), ConnectionHops: []string{"connection-0"}, Version: transfertypes.Version,
	})
	escrow := transfertypes.GetEscrowAddress(transfertypes.PortID, "channel-0")
	s.FundAcc(escrow, sdk.NewCoins(sdk.NewInt64Coin(testDenom, 50_000)))

	// Reproduce mainnet: a balance that the denom index does not list.
	err := s.App.BankKeeper.Balances.Indexes.Denom.Unreference(s.Ctx, collections.Join(unindexed, testDenom), nil)
	s.Require().NoError(err)

	r, err := Scan(s.Ctx, &s.App.AppKeepers, Config{Denom: testDenom}, io.Discard)
	s.Require().NoError(err)

	s.Require().True(r.SupplyMatches, "holders %s, supply %s", r.HoldersTotal, r.Supply)
	s.Require().Equal(5, r.Holders)
	s.Require().Equal(1, r.UnindexedHolders)
	s.Require().Equal(osmomath.NewInt(300), r.UnindexedAmount)
	s.Require().Empty(r.StaleIndexEntries)

	byAddr := map[string]Holder{}
	for _, h := range r.holders {
		byAddr[h.Address] = h
	}
	s.Require().False(byAddr[unindexed.String()].InDenomIndex)
	s.Require().Equal("user_pubkey", byAddr[user.String()].Category)
	s.Require().True(byAddr[user.String()].WouldMigrate)
	s.Require().True(byAddr[unindexed.String()].WouldMigrate)
	s.Require().Equal("no_pubkey_other", byAddr[noPubKey.String()].Category)
	s.Require().False(byAddr[noPubKey.String()].WouldMigrate)
	s.Require().Equal("ibc_escrow", byAddr[escrow.String()].Category)
	s.Require().True(byAddr[escrow.String()].WouldMigrate)
	moduleAddr := s.App.AccountKeeper.GetModuleAddress(incentivestypes.ModuleName)
	s.Require().Equal("module_account", byAddr[moduleAddr.String()].Category)

	s.Require().Equal(3, r.WouldMigrate.Accounts)
	s.Require().Equal(osmomath.NewInt(51_300), r.WouldMigrate.Amount)
	s.Require().Equal(CategoryTotal{Accounts: 2, Amount: math.NewInt(1_300)}, r.Categories["user_pubkey"])
	s.Require().Equal(CategoryTotal{Accounts: 1, Amount: math.NewInt(50_000)}, r.Categories["ibc_escrow"])
}

// userWithPubKey creates an account that has signed a transaction, i.e. has a public key set.
func (s *ScanTestSuite) userWithPubKey() sdk.AccAddress {
	pub := secp256k1.GenPrivKey().PubKey()
	addr := sdk.AccAddress(pub.Address())
	acc := s.App.AccountKeeper.NewAccountWithAddress(s.Ctx, addr)
	s.Require().NoError(acc.SetPubKey(pub))
	s.App.AccountKeeper.SetAccount(s.Ctx, acc)
	return addr
}

func (s *ScanTestSuite) TestScanEmptyIssuerSkipsControllerQuery() {
	const (
		usdcDenom      = "ibc/498A0751C798A0D9A389AA3691123DADA57DAA4FE165D5C75894505B876BA6E4"
		usdcTransmuter = "osmo147h5x9pcj7lm0cttlaefx6sqq5vdfnmwfcqxkmjd7exqm9gc7grqhr75m0"
	)
	user := s.userWithPubKey()
	transmuterAddr := sdk.MustAccAddressFromBech32(usdcTransmuter)
	s.FundAcc(user, sdk.NewCoins(sdk.NewInt64Coin(usdcDenom, 2_500)))
	s.FundAcc(transmuterAddr, sdk.NewCoins(sdk.NewInt64Coin(usdcDenom, 10_000)))

	r, err := Scan(s.Ctx, &s.App.AppKeepers, Config{
		Denom:      usdcDenom,
		Issuer:     "",
		Transmuter: usdcTransmuter,
	}, io.Discard)
	s.Require().NoError(err)
	s.Require().True(r.SupplyMatches)
	s.Require().Empty(r.Merchants)
	s.Require().Empty(r.Custodian)
	s.Require().Equal(2, r.Holders)
	s.Require().Equal(1, r.WouldMigrate.Accounts)
	s.Require().Equal(osmomath.NewInt(2_500), r.WouldMigrate.Amount)

	byAddr := map[string]Holder{}
	for _, h := range r.holders {
		byAddr[h.Address] = h
	}
	s.Require().Equal("user_pubkey", byAddr[user.String()].Category)
	s.Require().True(byAddr[user.String()].WouldMigrate)
	s.Require().Equal("allbtc_transmuter", byAddr[usdcTransmuter].Category)
	s.Require().False(byAddr[usdcTransmuter].WouldMigrate)
}

func (s *ScanTestSuite) TestCategoryClassifiesCLPool() {
	h := Holder{AccountType: "*types.BaseAccount", Tags: []string{"cl_pool:123"}}
	s.Require().Equal("cl_pool", category(h))
}

func (s *ScanTestSuite) TestLoadBlockTimeFromStateDB() {
	home := s.T().TempDir()
	dataDir := filepath.Join(home, "data")
	s.Require().NoError(os.MkdirAll(dataDir, 0o755))

	wantTime := time.Date(2026, 11, 17, 12, 34, 56, 0, time.UTC)
	valSet := cmttypes.NewValidatorSet([]*cmttypes.Validator{cmttypes.NewValidator(ed25519.GenPrivKey().PubKey(), 1)})
	stDB, err := tmdb.NewDB("state", tmdb.GoLevelDBBackend, dataDir)
	s.Require().NoError(err)
	stStore := sm.NewStore(stDB, sm.StoreOptions{})
	s.Require().NoError(stStore.Save(sm.State{
		Version:         sm.InitStateVersion,
		ChainID:         "osmosis-1",
		InitialHeight:   1,
		LastBlockHeight: 42,
		LastBlockTime:   wantTime,
		NextValidators:  valSet,
		Validators:      valSet,
		LastValidators:  valSet,
		ConsensusParams: *cmttypes.DefaultConsensusParams(),
	}))
	s.Require().NoError(stDB.Close())

	got, err := loadBlockTime(home, string(tmdb.GoLevelDBBackend), 42)
	s.Require().NoError(err)
	s.Require().True(wantTime.Equal(got), "got %s, want %s", got, wantTime)

	_, err = loadBlockTime(home, string(tmdb.GoLevelDBBackend), 41)
	s.Require().Error(err)
}
