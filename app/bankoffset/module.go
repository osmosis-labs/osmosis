package bankoffset

import (
	"context"
	"fmt"

	gogogrpc "github.com/cosmos/gogoproto/grpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	"github.com/cosmos/cosmos-sdk/x/bank"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

// bankQueryService is the full name of the bank query service.
const bankQueryService = "cosmos.bank.v1beta1.Query"

// AppModule is the bank module with the TotalSupply and SupplyOf queries reporting supply with
// offsets. Every other method, including the msg service, the other queries, migrations,
// genesis and invariants, is the embedded module's.
type AppModule struct {
	bank.AppModule
	keeper *Keeper
}

// NewAppModule wraps a bank AppModule that was built with keeper's bank keeper.
func NewAppModule(module bank.AppModule, keeper *Keeper) AppModule {
	if keeper == nil {
		panic("bankoffset: nil keeper")
	}
	return AppModule{AppModule: module, keeper: keeper}
}

// RegisterServices registers the bank module's services, with its query server wrapped so that
// TotalSupply and SupplyOf apply supply offsets. The bank module registers everything else
// itself, so its msg server and migrations stay exactly as upstream defines them.
func (am AppModule) RegisterServices(cfg module.Configurator) {
	queryServer := &overridingQueryServer{Server: cfg.QueryServer(), keeper: am.keeper}
	am.AppModule.RegisterServices(configurator{Configurator: cfg, queryServer: queryServer})
	if !queryServer.overridden {
		panic(fmt.Sprintf("bankoffset: the bank module did not register %s on the query server", bankQueryService))
	}
}

// configurator is cfg with its query server replaced.
type configurator struct {
	module.Configurator
	queryServer gogogrpc.Server
}

func (c configurator) QueryServer() gogogrpc.Server { return c.queryServer }

// overridingQueryServer registers services on Server, wrapping the bank query service
// implementation in a QueryServer.
type overridingQueryServer struct {
	gogogrpc.Server
	keeper     *Keeper
	overridden bool
}

func (s *overridingQueryServer) RegisterService(sd *grpc.ServiceDesc, impl interface{}) {
	if sd.ServiceName == bankQueryService {
		bankServer, ok := impl.(banktypes.QueryServer)
		if !ok {
			panic(fmt.Sprintf("bankoffset: bank query service implementation %T is not a banktypes.QueryServer", impl))
		}
		impl = NewQueryServer(bankServer, s.keeper)
		s.overridden = true
	}
	s.Server.RegisterService(sd, impl)
}

// QueryServer is a bank query server whose TotalSupply and SupplyOf apply supply offsets, as the
// fork's x/bank does. Every other query is the embedded server's.
type QueryServer struct {
	banktypes.QueryServer
	keeper *Keeper
}

var _ banktypes.QueryServer = QueryServer{}

// NewQueryServer wraps bankServer.
func NewQueryServer(bankServer banktypes.QueryServer, keeper *Keeper) QueryServer {
	return QueryServer{QueryServer: bankServer, keeper: keeper}
}

// TotalSupply returns a page of the total supply with offsets applied.
func (q QueryServer) TotalSupply(ctx context.Context, req *banktypes.QueryTotalSupplyRequest) (*banktypes.QueryTotalSupplyResponse, error) {
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	totalSupply, pageRes, err := q.keeper.GetPaginatedTotalSupplyWithOffsets(sdkCtx, req.Pagination)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &banktypes.QueryTotalSupplyResponse{Supply: totalSupply, Pagination: pageRes}, nil
}

// SupplyOf returns the supply of a denom with its offset applied, or zero if that is negative.
func (q QueryServer) SupplyOf(c context.Context, req *banktypes.QuerySupplyOfRequest) (*banktypes.QuerySupplyOfResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "empty request")
	}

	if err := sdk.ValidateDenom(req.Denom); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	ctx := sdk.UnwrapSDKContext(c)
	supply := q.keeper.GetSupplyWithOffset(ctx, req.Denom)

	return &banktypes.QuerySupplyOfResponse{Amount: sdk.NewCoin(req.Denom, supply.Amount)}, nil
}
