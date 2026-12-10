package app_test

import (
	"testing"
	"time"

	wasmkeeper "github.com/CosmWasm/wasmd/x/wasm/keeper"
	wasmvmtypes "github.com/CosmWasm/wasmvm/v2/types"
	"github.com/stretchr/testify/suite"

	sdk "github.com/cosmos/cosmos-sdk/types"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
	"github.com/cosmos/cosmos-sdk/x/authz"

	"github.com/osmosis-labs/osmosis/v32/app/apptesting"
)

type MsgCircuitTestSuite struct {
	apptesting.KeeperTestHelper
}

func TestMsgCircuitTestSuite(t *testing.T) {
	suite.Run(t, new(MsgCircuitTestSuite))
}

const circuitErr = "circuit breaker disables execution of this message"

func (s *MsgCircuitTestSuite) route(msg sdk.Msg) error {
	handler := s.App.MsgServiceRouter().Handler(msg)
	s.Require().NotNil(handler, "no route for %s", sdk.MsgTypeURL(msg))
	_, err := handler(s.Ctx, msg)
	return err
}

func (s *MsgCircuitTestSuite) createClawbackMsg() *vestingtypes.MsgCreateClawbackVestingAccount {
	funder, recipient := s.TestAccs[0], s.TestAccs[1]
	s.FundAcc(funder, sdk.NewCoins(sdk.NewInt64Coin("uosmo", 1_000)))
	periods := []vestingtypes.Period{{Length: int64(time.Hour.Seconds()), Amount: sdk.NewCoins(sdk.NewInt64Coin("uosmo", 100))}}
	return vestingtypes.NewMsgCreateClawbackVestingAccount(funder, recipient, s.Ctx.BlockTime().Unix(), periods, periods, false)
}

func (s *MsgCircuitTestSuite) TestCreateClawbackVestingAccountIsDisabled() {
	s.Setup()
	msg := s.createClawbackMsg()

	err := s.route(msg)
	s.Require().ErrorContains(err, circuitErr)

	// Nesting the message in authz MsgExec does not get around the circuit breaker. The funder executes
	// its own message, which authz accepts without a grant, so the message reaches the router.
	exec := authz.NewMsgExec(s.TestAccs[0], []sdk.Msg{msg})
	err = s.route(&exec)
	s.Require().ErrorContains(err, circuitErr)

	// A contract dispatching the message goes through wasmd's SDK message handler to the same router.
	value, err := s.App.AppCodec().Marshal(msg)
	s.Require().NoError(err)
	wasmHandler := wasmkeeper.NewSDKMessageHandler(s.App.AppCodec(), s.App.MsgServiceRouter(), wasmkeeper.DefaultEncoders(s.App.AppCodec(), nil))
	_, _, _, err = wasmHandler.DispatchMsg(s.Ctx, s.TestAccs[0], "", wasmvmtypes.CosmosMsg{
		Any: &wasmvmtypes.AnyMsg{TypeURL: sdk.MsgTypeURL(msg), Value: value},
	})
	s.Require().ErrorContains(err, circuitErr)

	recipient, err := s.App.AccountKeeper.AddressCodec().StringToBytes(msg.ToAddress)
	s.Require().NoError(err)
	_, isClawback := s.App.AccountKeeper.GetAccount(s.Ctx, recipient).(*vestingtypes.ClawbackVestingAccount)
	s.Require().False(isClawback, "a clawback vesting account was created")
}

func (s *MsgCircuitTestSuite) TestOtherMessagesAreAllowed() {
	s.Setup()
	periods := []vestingtypes.Period{{Length: int64(time.Hour.Seconds()), Amount: sdk.NewCoins(sdk.NewInt64Coin("uosmo", 100))}}
	s.FundAcc(s.TestAccs[0], sdk.NewCoins(sdk.NewInt64Coin("uosmo", 1_000)))
	periodic := vestingtypes.NewMsgCreatePeriodicVestingAccount(s.TestAccs[0], s.TestAccs[2], s.Ctx.BlockTime().Unix(), periods)
	s.Require().NoError(s.route(periodic))

	// MsgClawback stays available to funders of existing accounts. Here it fails because the
	// target is not a clawback vesting account, but it reaches the handler.
	clawback := vestingtypes.NewMsgClawback(s.TestAccs[0], s.TestAccs[2], nil)
	err := s.route(clawback)
	s.Require().Error(err)
	s.Require().NotContains(err.Error(), circuitErr)
}
