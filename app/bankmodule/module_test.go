package bankmodule_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/suite"

	wasmkeeper "github.com/CosmWasm/wasmd/x/wasm/keeper"
	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	"github.com/osmosis-labs/osmosis/v33/app/apptesting"
	"github.com/osmosis-labs/osmosis/v33/app/bankmodule"
	"github.com/osmosis-labs/osmosis/v33/app/bankoffset"
	tokenfactorykeeper "github.com/osmosis-labs/osmosis/v33/x/tokenfactory/keeper"
	tokenfactorytypes "github.com/osmosis-labs/osmosis/v33/x/tokenfactory/types"
)

type ModuleTestSuite struct {
	apptesting.KeeperTestHelper
}

func TestModuleTestSuite(t *testing.T) {
	suite.Run(t, new(ModuleTestSuite))
}

// TestModuleManagerUsesWrapper guards against the app wiring the plain bank module back in, whose
// message server would send without the BeforeSend hooks.
func (s *ModuleTestSuite) TestModuleManagerUsesWrapper() {
	s.Setup()
	mod, ok := s.App.ModuleManager().Modules[banktypes.ModuleName].(bankoffset.AppModule)
	s.Require().True(ok, "bank module is %T", s.App.ModuleManager().Modules[banktypes.ModuleName])
	_, ok = mod.BankModule.(bankmodule.AppModule)
	s.Require().True(ok, "wrapped bank module is %T", mod.BankModule)
	simMod, ok := s.App.SimulationManager().Modules[1].(bankoffset.AppModule)
	s.Require().True(ok, "simulation bank module is %T", s.App.SimulationManager().Modules[1])
	_, ok = simMod.BankModule.(bankmodule.AppModule)
	s.Require().True(ok, "wrapped simulation bank module is %T", simMod.BankModule)
}

// TestMessagesRunContract sends MsgSend and MsgMultiSend through the app's message router and
// checks that the BeforeSend contract of a factory denom refuses them.
func (s *ModuleTestSuite) TestMessagesRunContract() {
	s.Setup()
	s.SkipIfWSL()
	creator, b, c := s.TestAccs[0], s.TestAccs[1], s.TestAccs[2]

	ck := wasmkeeper.NewGovPermissionKeeper(s.App.WasmKeeper)
	code, err := os.ReadFile("../../x/tokenfactory/keeper/testdata/no100.wasm")
	s.Require().NoError(err)
	codeID, _, err := ck.Create(s.Ctx, creator, code, nil)
	s.Require().NoError(err)
	contract, _, err := ck.Instantiate(s.Ctx, codeID, creator, creator, []byte("{}"), "", nil)
	s.Require().NoError(err)

	tf := tokenfactorykeeper.NewMsgServerImpl(*s.App.TokenFactoryKeeper)
	res, err := tf.CreateDenom(s.Ctx, tokenfactorytypes.NewMsgCreateDenom(creator.String(), "no100"))
	s.Require().NoError(err)
	denom := res.NewTokenDenom
	_, err = tf.Mint(s.Ctx, tokenfactorytypes.NewMsgMint(creator.String(), sdk.NewInt64Coin(denom, 1000)))
	s.Require().NoError(err)
	_, err = tf.SetBeforeSendHook(s.Ctx, tokenfactorytypes.NewMsgSetBeforeSendHook(creator.String(), denom, contract.String()))
	s.Require().NoError(err)

	amount := func(a int64) sdk.Coins { return sdk.NewCoins(sdk.NewInt64Coin(denom, a)) }
	multi := func(x, y int64) *banktypes.MsgMultiSend {
		return &banktypes.MsgMultiSend{
			Inputs:  []banktypes.Input{banktypes.NewInput(creator, amount(x+y))},
			Outputs: []banktypes.Output{banktypes.NewOutput(b, amount(x)), banktypes.NewOutput(c, amount(y))},
		}
	}
	for _, tc := range []struct {
		name    string
		msg     sdk.Msg
		refused bool
	}{
		{"MsgSend", banktypes.NewMsgSend(creator, b, amount(1)), false},
		{"MsgSend of 100", banktypes.NewMsgSend(creator, b, amount(100)), true},
		{"MsgMultiSend", multi(1, 2), false},
		{"MsgMultiSend with an output of 100", multi(1, 100), true},
	} {
		s.Run(tc.name, func() {
			ctx, _ := s.Ctx.CacheContext()
			_, err := s.App.MsgServiceRouter().Handler(tc.msg)(ctx, tc.msg)
			if tc.refused {
				s.Require().ErrorContains(err, "failed to call before send hook")
			} else {
				s.Require().NoError(err)
			}
		})
	}
}
