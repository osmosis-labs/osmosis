package app_test

import (
	"testing"

	wasmkeeper "github.com/CosmWasm/wasmd/x/wasm/keeper"
	wasmvmtypes "github.com/CosmWasm/wasmvm/v2/types"
	"github.com/stretchr/testify/suite"

	sdk "github.com/cosmos/cosmos-sdk/types"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
	"github.com/cosmos/cosmos-sdk/x/authz"

	"github.com/osmosis-labs/osmosis/v32/app/apptesting"
)

type DisabledMsgsTestSuite struct {
	apptesting.KeeperTestHelper
}

func TestDisabledMsgsTestSuite(t *testing.T) {
	suite.Run(t, new(DisabledMsgsTestSuite))
}

// TestCreateClawbackVestingAccountRejected checks that clawback vesting account creation is rejected on
// every path that executes messages. They all go through the message service router: transaction
// messages, authz MsgExec, CosmWasm contract messages, and interchain account host and governance
// messages, which reach the router in the same way.
func (s *DisabledMsgsTestSuite) TestCreateClawbackVestingAccountRejected() {
	s.Setup()
	from := s.TestAccs[0]
	to := sdk.AccAddress([]byte("clawback_recipient__"))
	s.FundAcc(from, sdk.NewCoins(sdk.NewInt64Coin("uosmo", 1_000)))
	createMsg := &vestingtypes.MsgCreateClawbackVestingAccount{
		FromAddress:    from.String(),
		ToAddress:      to.String(),
		StartTime:      s.Ctx.BlockTime().Unix(),
		VestingPeriods: []vestingtypes.Period{{Length: 100, Amount: sdk.NewCoins(sdk.NewInt64Coin("uosmo", 1_000))}},
	}
	router := s.App.MsgServiceRouter()

	execute := map[string]func() error{
		"transaction message": func() error {
			_, err := router.Handler(createMsg)(s.Ctx, createMsg)
			return err
		},
		"authz MsgExec": func() error {
			execMsg := authz.NewMsgExec(from, []sdk.Msg{createMsg})
			_, err := router.Handler(&execMsg)(s.Ctx, &execMsg)
			return err
		},
		"CosmWasm contract message": func() error {
			value, err := s.App.AppCodec().Marshal(createMsg)
			s.Require().NoError(err)
			// The handler that wasmd uses for contract messages, on the app's router. The contract is the signer.
			handler := wasmkeeper.NewSDKMessageHandler(s.App.AppCodec(), router, wasmkeeper.DefaultEncoders(s.App.AppCodec(), nil))
			_, _, _, err = handler.DispatchMsg(s.Ctx, from, "", wasmvmtypes.CosmosMsg{
				Any: &wasmvmtypes.AnyMsg{TypeURL: sdk.MsgTypeURL(createMsg), Value: value},
			})
			return err
		},
	}
	for name, run := range execute {
		s.Run(name, func() {
			err := run()
			s.Require().ErrorContains(err, sdk.MsgTypeURL(createMsg))
			s.Require().Nil(s.App.AccountKeeper.GetAccount(s.Ctx, to))
			s.Require().True(s.App.BankKeeper.GetAllBalances(s.Ctx, to).IsZero())
		})
	}
}
