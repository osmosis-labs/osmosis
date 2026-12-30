package app_test

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/stretchr/testify/require"

	"github.com/osmosis-labs/osmosis/v33/app"
	"github.com/osmosis-labs/osmosis/v33/app/apptesting"
)

// TestRemovedModuleAccountsBlocked checks that the module accounts of removed modules, which are no
// longer in the module account permissions, still cannot receive tokens.
func TestRemovedModuleAccountsBlocked(t *testing.T) {
	require.Equal(t, []string{"superfluid"}, app.RemovedModuleAccounts)

	var s apptesting.KeeperTestHelper
	s.SetT(t)
	s.Setup()

	for _, name := range app.RemovedModuleAccounts {
		addr := authtypes.NewModuleAddress(name)
		require.True(t, s.App.BlockedAddrs()[addr.String()], name)
		require.True(t, s.App.BankKeeper.BlockedAddr(addr), name)
		require.NotContains(t, app.ModuleAccountAddrs(), addr.String(), name)

		// A user send to the account is refused.
		sender := s.TestAccs[0]
		msg := banktypes.NewMsgSend(sender, addr, sdk.NewCoins(sdk.NewInt64Coin("uosmo", 1)))
		handler := s.App.MsgServiceRouter().Handler(msg)
		require.NotNil(t, handler)
		_, err := handler(s.Ctx, msg)
		require.ErrorContains(t, err, "is not allowed to receive funds", name)
	}
}
