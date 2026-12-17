package cmd

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"

	"github.com/osmosis-labs/osmosis/v32/app"
	txfeestypes "github.com/osmosis-labs/osmosis/v32/x/txfees/types"
)

// TestRemoveModuleAccounts tests that module accounts are removed from the derived balances
// while community pool accounts and regular user accounts are kept.
func TestRemoveModuleAccounts(t *testing.T) {
	cdc := app.MakeEncodingConfig().Marshaler

	userAddress := types.AccAddress("user_address________").String()
	communityPoolAddress := authtypes.NewModuleAddress(distrtypes.ModuleName).String()
	takerFeeCommunityPoolAddress := authtypes.NewModuleAddress(txfeestypes.TakerFeeCommunityPoolName).String()
	bondedTokensPoolAddress := authtypes.NewModuleAddress("bonded_tokens_pool").String()
	feeCollectorAddress := authtypes.NewModuleAddress("fee_collector").String()

	testCases := map[string]struct {
		// moduleAccountNames are the module accounts in the auth genesis.
		moduleAccountNames []string
		// snapshotAddresses are the addresses in the derived balances before filtering.
		snapshotAddresses []string
		// expectedAddresses are the addresses in the derived balances after filtering.
		expectedAddresses []string
	}{
		"keeps community pool accounts and removes other module accounts": {
			moduleAccountNames: []string{
				distrtypes.ModuleName,
				txfeestypes.TakerFeeCommunityPoolName,
				"bonded_tokens_pool",
				"fee_collector",
			},
			snapshotAddresses: []string{
				userAddress,
				communityPoolAddress,
				takerFeeCommunityPoolAddress,
				bondedTokensPoolAddress,
				feeCollectorAddress,
			},
			expectedAddresses: []string{
				userAddress,
				communityPoolAddress,
				takerFeeCommunityPoolAddress,
			},
		},
		"module account that is not in the snapshot is ignored": {
			moduleAccountNames: []string{"bonded_tokens_pool"},
			snapshotAddresses:  []string{userAddress},
			expectedAddresses:  []string{userAddress},
		},
		"no module accounts": {
			snapshotAddresses: []string{userAddress},
			expectedAddresses: []string{userAddress},
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			genAccounts := authtypes.GenesisAccounts{
				authtypes.NewBaseAccount(types.AccAddress("user_address________"), nil, 0, 0),
			}
			for _, moduleAccountName := range tc.moduleAccountNames {
				baseAccount := authtypes.NewBaseAccount(authtypes.NewModuleAddress(moduleAccountName), nil, 0, 0)
				genAccounts = append(genAccounts, authtypes.NewModuleAccount(baseAccount, moduleAccountName))
			}

			authGenesis := authtypes.GenesisState{}
			accounts, err := authtypes.PackAccounts(genAccounts)
			require.NoError(t, err)
			authGenesis.Accounts = accounts

			authGenesisJSON, err := cdc.MarshalJSON(&authGenesis)
			require.NoError(t, err)

			genState := map[string]json.RawMessage{
				authtypes.ModuleName: authGenesisJSON,
			}

			snapshotAccs := map[string]DerivedAccount{}
			for _, address := range tc.snapshotAddresses {
				snapshotAccs[address] = newDerivedAccount(address)
			}

			err = removeModuleAccounts(genState, cdc, snapshotAccs)
			require.NoError(t, err)

			actualAddresses := make([]string, 0, len(snapshotAccs))
			for address := range snapshotAccs {
				actualAddresses = append(actualAddresses, address)
			}
			require.ElementsMatch(t, tc.expectedAddresses, actualAddresses)
		})
	}
}

// TestRemoveModuleAccountsWithoutAuthGenesis tests that a genesis without auth state is a no-op.
func TestRemoveModuleAccountsWithoutAuthGenesis(t *testing.T) {
	cdc := app.MakeEncodingConfig().Marshaler

	address := types.AccAddress("user_address________").String()
	snapshotAccs := map[string]DerivedAccount{
		address: newDerivedAccount(address),
	}

	err := removeModuleAccounts(map[string]json.RawMessage{}, cdc, snapshotAccs)
	require.NoError(t, err)
	require.Equal(t, map[string]DerivedAccount{address: newDerivedAccount(address)}, snapshotAccs)
}
