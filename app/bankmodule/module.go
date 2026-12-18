package bankmodule

import (
	"fmt"

	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/types/module"
	simtypes "github.com/cosmos/cosmos-sdk/types/simulation"
	"github.com/cosmos/cosmos-sdk/x/bank"
	"github.com/cosmos/cosmos-sdk/x/bank/exported"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

// AppModule is the bank module built with the Keeper here, so MsgSend and MsgMultiSend run the
// BeforeSend hooks. The cosmos-sdk module type asserts its keeper to bankkeeper.BaseKeeper in
// RegisterServices and RegisterStoreDecoder, so those two are replaced; every other method,
// including genesis, invariants and simulation, is the embedded module's using the Keeper here.
type AppModule struct {
	bank.AppModule
	keeper         *Keeper
	legacySubspace exported.Subspace
}

// NewAppModule creates the bank module for keeper.
func NewAppModule(cdc codec.Codec, keeper *Keeper, accountKeeper banktypes.AccountKeeper, ss exported.Subspace) AppModule {
	return AppModule{
		AppModule:      bank.NewAppModule(cdc, keeper, accountKeeper, ss),
		keeper:         keeper,
		legacySubspace: ss,
	}
}

// RegisterServices registers the message server on the Keeper here, and the query server and
// migrations as the cosmos-sdk module does.
func (am AppModule) RegisterServices(cfg module.Configurator) {
	banktypes.RegisterMsgServer(cfg.MsgServer(), NewMsgServerImpl(am.keeper))
	banktypes.RegisterQueryServer(cfg.QueryServer(), am.keeper.BaseKeeper)

	m := bankkeeper.NewMigrator(am.keeper.BaseKeeper, am.legacySubspace)
	if err := cfg.RegisterMigration(banktypes.ModuleName, 1, m.Migrate1to2); err != nil {
		panic(fmt.Sprintf("failed to migrate x/bank from version 1 to 2: %v", err))
	}
	if err := cfg.RegisterMigration(banktypes.ModuleName, 2, m.Migrate2to3); err != nil {
		panic(fmt.Sprintf("failed to migrate x/bank from version 2 to 3: %v", err))
	}
	if err := cfg.RegisterMigration(banktypes.ModuleName, 3, m.Migrate3to4); err != nil {
		panic(fmt.Sprintf("failed to migrate x/bank from version 3 to 4: %v", err))
	}
}

// RegisterStoreDecoder registers the bank store decoder for simulations.
func (am AppModule) RegisterStoreDecoder(sdr simtypes.StoreDecoderRegistry) {
	sdr[banktypes.StoreKey] = simtypes.NewStoreDecoderFuncFromCollectionsSchema(am.keeper.Schema)
}
