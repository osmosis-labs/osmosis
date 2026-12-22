package bankoffset_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	gogogrpc "github.com/cosmos/gogoproto/grpc"
	"google.golang.org/grpc"

	"cosmossdk.io/math"

	"github.com/cosmos/cosmos-sdk/baseapp"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	"github.com/cosmos/cosmos-sdk/types/query"
	"github.com/cosmos/cosmos-sdk/x/bank"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	"github.com/osmosis-labs/osmosis/v33/app/bankoffset"
)

// TestModuleManagerUsesWrapper guards against the app wiring the plain bank module back in, which
// would serve TotalSupply and SupplyOf without offsets since upstream x/bank has no supply offsets, and checks that
// the wrapper preserves the bank module's CLI tx commands and AutoCLI options.
func (s *BankOffsetTestSuite) TestModuleManagerUsesWrapper() {
	s.Setup()
	mm := s.App.ModuleManager()
	wrapped, ok := mm.Modules[banktypes.ModuleName].(bankoffset.AppModule)
	s.Require().True(ok, "bank module is %T", mm.Modules[banktypes.ModuleName])

	plain := bank.NewAppModule(s.App.AppCodec(), s.App.BankKeeper.BaseKeeper, s.App.AccountKeeper, s.App.GetSubspace(banktypes.ModuleName))
	s.Require().Equal(plain.AutoCLIOptions(), wrapped.AutoCLIOptions())
	s.Require().Equal(plain.QuerierRoute(), wrapped.QuerierRoute())

	txCmd := wrapped.GetTxCmd()
	s.Require().NotNil(txCmd)
	sendCmd, _, err := txCmd.Find([]string{"send"})
	s.Require().NoError(err)
	s.Require().Equal("send", sendCmd.Name())
	multiSendCmd, _, err := txCmd.Find([]string{"multi-send"})
	s.Require().NoError(err)
	s.Require().Equal("multi-send", multiSendCmd.Name())
}

// TestRegisterServicesMatchesBank requires the wrapper to register the same msg and query services
// and migrations as the bank module, with only the query server implementation wrapped.
func (s *BankOffsetTestSuite) TestRegisterServicesMatchesBank() {
	s.Setup()
	bankModule := bank.NewAppModule(s.App.AppCodec(), s.App.BankKeeper.BaseKeeper, s.App.AccountKeeper, s.App.GetSubspace(banktypes.ModuleName))

	plain := newRecordingConfigurator()
	bankModule.RegisterServices(plain)
	wrapped := newRecordingConfigurator()
	bankoffset.NewAppModule(bankModule, s.App.SupplyOffsetKeeper).RegisterServices(wrapped)

	s.Require().Equal([]string{"cosmos.bank.v1beta1.Msg"}, wrapped.msg.names)
	s.Require().Equal(plain.msg.names, wrapped.msg.names)
	s.Require().Equal(plain.msg.types(), wrapped.msg.types())
	s.Require().Empty(plain.root.names)
	s.Require().Empty(wrapped.root.names)
	s.Require().Equal([]string{"bank/1", "bank/2", "bank/3"}, wrapped.migrations)
	s.Require().Equal(plain.migrations, wrapped.migrations)

	s.Require().Equal([]string{"cosmos.bank.v1beta1.Query"}, wrapped.query.names)
	s.Require().Equal(plain.query.names, wrapped.query.names)
	queryServer, ok := wrapped.query.impls[0].(bankoffset.QueryServer)
	s.Require().True(ok, "query server is %T", wrapped.query.impls[0])
	// The bank module registers its keeper; the wrapper must wrap that same implementation.
	s.Require().Equal(reflect.TypeOf(plain.query.impls[0]), reflect.TypeOf(queryServer.QueryServer))
}

// TestQueries sends bank queries through the app's gRPC query router, so through the registered
// services, and requires TotalSupply and SupplyOf to apply the offsets and the other queries to be
// the bank module's.
func (s *BankOffsetTestSuite) TestQueries() {
	s.Setup()
	s.fundSupply()
	s.App.SupplyOffsetKeeper.AddSupplyOffset(s.Ctx, "aaa", math.NewInt(-400_000_000))
	s.App.SupplyOffsetKeeper.AddSupplyOffset(s.Ctx, "zzz", math.NewInt(-1_000_000_000))
	s.App.SupplyOffsetKeeper.AddSupplyOffset(s.Ctx, "nosupply", math.NewInt(-9))
	s.App.SupplyOffsetKeeper.AddSupplyOffset(s.Ctx, "uion", math.NewInt(-1_000))

	routerCtx, _ := branch(s.Ctx)
	client := banktypes.NewQueryClient(&baseapp.QueryServiceTestHelper{GRPCQueryRouter: s.App.GRPCQueryRouter(), Ctx: routerCtx})

	for _, denom := range allDenoms {
		res, err := client.SupplyOf(routerCtx, &banktypes.QuerySupplyOfRequest{Denom: denom})
		s.Require().NoError(err)
		s.Require().Equal(s.App.SupplyOffsetKeeper.GetSupplyWithOffset(s.Ctx, denom).String(), res.Amount.String(), denom)
	}
	_, err := client.SupplyOf(routerCtx, &banktypes.QuerySupplyOfRequest{Denom: "!"})
	s.Require().ErrorContains(err, "invalid denom")

	for _, page := range []*query.PageRequest{nil, {Limit: 2, CountTotal: true}, {Offset: 1, Limit: 3, Reverse: true}} {
		res, err := client.TotalSupply(routerCtx, &banktypes.QueryTotalSupplyRequest{Pagination: page})
		s.Require().NoError(err)
		wantCoins, wantPage, err := s.App.SupplyOffsetKeeper.GetPaginatedTotalSupplyWithOffsets(s.Ctx, page)
		s.Require().NoError(err)
		s.Require().Equal(wantCoins.String(), res.Supply.String(), "page %v", page)
		s.Require().Equal(wantPage.NextKey, res.Pagination.NextKey, "page %v", page)
		s.Require().Equal(wantPage.Total, res.Pagination.Total, "page %v", page)
	}

	// Offsets are applied: zero supplies with offset are left out, negative ones clamp to zero.
	all, err := client.TotalSupply(routerCtx, &banktypes.QueryTotalSupplyRequest{})
	s.Require().NoError(err)
	s.Require().Equal(math.NewInt(600_000_000), all.Supply.AmountOf("aaa"))
	s.Require().True(all.Supply.AmountOf("zzz").IsZero())
	s.Require().Equal(s.App.BankKeeper.GetSupply(s.Ctx, "uion").Amount.SubRaw(1_000), all.Supply.AmountOf("uion"))
	s.Require().Equal(s.App.BankKeeper.GetSupply(s.Ctx, "uosmo").Amount, all.Supply.AmountOf("uosmo"))
	noSupply, err := client.SupplyOf(routerCtx, &banktypes.QuerySupplyOfRequest{Denom: "nosupply"})
	s.Require().NoError(err)
	s.Require().Equal(sdk.NewInt64Coin("nosupply", 0), noSupply.Amount)

	balance, err := client.Balance(routerCtx, &banktypes.QueryBalanceRequest{Address: s.TestAccs[0].String(), Denom: "aaa"})
	s.Require().NoError(err)
	s.Require().Equal(sdk.NewInt64Coin("aaa", 1_000_000_000), *balance.Balance)
	_, err = client.Balance(routerCtx, &banktypes.QueryBalanceRequest{Address: s.TestAccs[0].String(), Denom: "!"})
	s.Require().ErrorContains(err, "invalid denom")
}

// TestQueryServerOverridesSupplyWithoutDelegating ensures TotalSupply and SupplyOf are handled
// by bankoffset.QueryServer itself rather than delegated to the embedded bank query server.
func (s *BankOffsetTestSuite) TestQueryServerOverridesSupplyWithoutDelegating() {
	s.Setup()
	s.fundSupply()
	s.App.SupplyOffsetKeeper.AddSupplyOffset(s.Ctx, "aaa", math.NewInt(-400_000_000))
	s.App.SupplyOffsetKeeper.AddSupplyOffset(s.Ctx, "zzz", math.NewInt(-1_000_000_000))

	qs := bankoffset.NewQueryServer(failingSupplyQueryServer{QueryServer: s.App.BankKeeper}, s.App.SupplyOffsetKeeper)

	supplyOfResp, err := qs.SupplyOf(s.Ctx, &banktypes.QuerySupplyOfRequest{Denom: "aaa"})
	s.Require().NoError(err)
	s.Require().Equal(sdk.NewInt64Coin("aaa", 600_000_000), supplyOfResp.Amount)

	totalResp, err := qs.TotalSupply(s.Ctx, &banktypes.QueryTotalSupplyRequest{})
	s.Require().NoError(err)
	s.Require().Equal(math.NewInt(600_000_000), totalResp.Supply.AmountOf("aaa"))
	s.Require().True(totalResp.Supply.AmountOf("zzz").IsZero())
}

type failingSupplyQueryServer struct {
	banktypes.QueryServer
}

func (failingSupplyQueryServer) TotalSupply(context.Context, *banktypes.QueryTotalSupplyRequest) (*banktypes.QueryTotalSupplyResponse, error) {
	return nil, errors.New("unexpected delegation to embedded TotalSupply")
}

func (failingSupplyQueryServer) SupplyOf(context.Context, *banktypes.QuerySupplyOfRequest) (*banktypes.QuerySupplyOfResponse, error) {
	return nil, errors.New("unexpected delegation to embedded SupplyOf")
}

// TestMsgServerStillRegistered sends a MsgSend through the app's message router.
func (s *BankOffsetTestSuite) TestMsgServerStillRegistered() {
	s.Setup()
	s.fundSupply()
	from, to := s.TestAccs[0], s.TestAccs[1]
	msg := banktypes.NewMsgSend(from, to, sdk.NewCoins(sdk.NewInt64Coin("aaa", 123)))

	handler := s.App.MsgServiceRouter().Handler(msg)
	s.Require().NotNil(handler)
	_, err := handler(s.Ctx, msg)
	s.Require().NoError(err)
	s.Require().Equal(math.NewInt(123), s.App.BankKeeper.GetBalance(s.Ctx, to, "aaa").Amount)
}

type recordingServer struct {
	names []string
	impls []interface{}
}

func (r *recordingServer) RegisterService(sd *grpc.ServiceDesc, impl interface{}) {
	r.names = append(r.names, sd.ServiceName)
	r.impls = append(r.impls, impl)
}

func (r *recordingServer) types() []reflect.Type {
	types := make([]reflect.Type, 0, len(r.impls))
	for _, impl := range r.impls {
		types = append(types, reflect.TypeOf(impl))
	}
	return types
}

// recordingConfigurator records what a module registers.
type recordingConfigurator struct {
	root, msg, query *recordingServer
	migrations       []string
}

var _ module.Configurator = (*recordingConfigurator)(nil)

func newRecordingConfigurator() *recordingConfigurator {
	return &recordingConfigurator{root: &recordingServer{}, msg: &recordingServer{}, query: &recordingServer{}}
}

func (c *recordingConfigurator) RegisterService(sd *grpc.ServiceDesc, impl interface{}) {
	c.root.RegisterService(sd, impl)
}
func (c *recordingConfigurator) Error() error                 { return nil }
func (c *recordingConfigurator) MsgServer() gogogrpc.Server   { return c.msg }
func (c *recordingConfigurator) QueryServer() gogogrpc.Server { return c.query }

func (c *recordingConfigurator) RegisterMigration(moduleName string, fromVersion uint64, _ module.MigrationHandler) error {
	c.migrations = append(c.migrations, fmt.Sprintf("%s/%d", moduleName, fromVersion))
	return nil
}
