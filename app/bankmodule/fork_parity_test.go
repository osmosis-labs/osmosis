package bankmodule_test

// Equivalence of Keeper with the bank hooks of the osmosis-labs cosmos-sdk fork. Delete this file
// together with the fork dependency: it uses BaseKeeper.SetHooks, NewMultiBankHooks and clawback
// vesting accounts, which only exist in the fork.

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/stretchr/testify/suite"

	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	wasmkeeper "github.com/CosmWasm/wasmd/x/wasm/keeper"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/osmosis-labs/osmosis/v33/app/apptesting"
	"github.com/osmosis-labs/osmosis/v33/app/attackerfreeze"
	"github.com/osmosis-labs/osmosis/v33/app/bankmodule"
	appparams "github.com/osmosis-labs/osmosis/v33/app/params"
	tokenfactorykeeper "github.com/osmosis-labs/osmosis/v33/x/tokenfactory/keeper"
	tokenfactorytypes "github.com/osmosis-labs/osmosis/v33/x/tokenfactory/types"
)

// maxSweepLimits caps the gas limits tried per scenario.
const maxSweepLimits = 120

type ForkParitySuite struct {
	apptesting.KeeperTestHelper

	// fork is a copy of the app's base bank keeper with the x/tokenfactory hooks set the way the
	// fork does it (SetHooks); the app's own bank keeper is the wrapper under test.
	fork bankkeeper.Keeper

	no100, infinite     string // factory denoms with the no100 and infinite loop BeforeSend contracts
	creator, b, c, poor sdk.AccAddress
	clawback, frozen    sdk.AccAddress
}

func TestForkParitySuite(t *testing.T) {
	suite.Run(t, new(ForkParitySuite))
}

func (s *ForkParitySuite) SetupTest() {
	s.Setup()
	s.SkipIfWSL()
	s.creator, s.b, s.c = s.TestAccs[0], s.TestAccs[1], s.TestAccs[2]
	s.poor = sdk.AccAddress("bankmodule-poor-acct")

	forkBase := s.App.BankKeeper.BaseKeeper
	// SetHooks panics if hooks are set, so this also checks that the app leaves the fork hooks unset.
	forkBase.SetHooks(banktypes.NewMultiBankHooks(s.App.TokenFactoryKeeper.Hooks()))
	s.fork = &forkBase
}

// setupDenoms creates the two factory denoms, funds accounts and modules, and only then sets the
// BeforeSend contracts, so the setup itself does not run them.
func (s *ForkParitySuite) setupDenoms() {
	tf := tokenfactorykeeper.NewMsgServerImpl(*s.App.TokenFactoryKeeper)
	ck := wasmkeeper.NewGovPermissionKeeper(s.App.WasmKeeper)
	s.FundAcc(s.creator, sdk.NewCoins(sdk.NewInt64Coin(appparams.BaseCoinUnit, 1_000_000_000_000)))

	contract := func(file string) string {
		code, err := os.ReadFile("../../x/tokenfactory/keeper/testdata/" + file)
		s.Require().NoError(err)
		codeID, _, err := ck.Create(s.Ctx, s.creator, code, nil)
		s.Require().NoError(err)
		addr, _, err := ck.Instantiate(s.Ctx, codeID, s.creator, s.creator, []byte("{}"), "", nil)
		s.Require().NoError(err)
		return addr.String()
	}
	denom := func(subdenom string) string {
		res, err := tf.CreateDenom(s.Ctx, tokenfactorytypes.NewMsgCreateDenom(s.creator.String(), subdenom))
		s.Require().NoError(err)
		_, err = tf.Mint(s.Ctx, tokenfactorytypes.NewMsgMint(s.creator.String(), sdk.NewInt64Coin(res.NewTokenDenom, 1_000_000)))
		s.Require().NoError(err)
		return res.NewTokenDenom
	}
	no100, infinite := contract("no100.wasm"), contract("infinite_track_beforesend.wasm")
	s.no100, s.infinite = denom("no100"), denom("infinite")

	funds := sdk.NewCoins(sdk.NewInt64Coin(s.no100, 1000), sdk.NewInt64Coin(s.infinite, 1000), sdk.NewInt64Coin(appparams.BaseCoinUnit, 1000))
	for _, m := range []string{distrtypes.ModuleName, stakingtypes.BondedPoolName} {
		s.Require().NoError(s.App.BankKeeper.SendCoinsFromAccountToModule(s.Ctx, s.creator, m, funds))
	}

	// A clawback vesting account (fork only), refused by DelegateCoins before the hooks.
	s.clawback = sdk.AccAddress("bankmodule-clawback-")
	base := authtypes.NewBaseAccountWithAddress(s.clawback)
	base.AccountNumber = s.App.AccountKeeper.NextAccountNumber(s.Ctx)
	s.App.AccountKeeper.SetAccount(s.Ctx, vestingtypes.NewClawbackVestingAccount(base, s.creator, nil, 0, nil, nil))
	s.Require().NoError(s.App.BankKeeper.SendCoins(s.Ctx, s.creator, s.clawback, funds))

	// An attacker freeze account: the send restriction refuses its sends after the hooks.
	frozen := attackerfreeze.MustLoad(addresscodec.NewBech32Codec(appparams.Bech32PrefixAccAddr), map[string]bool{})
	s.frozen = frozen[0]
	s.Require().NoError(s.App.BankKeeper.SendCoins(s.Ctx, s.creator, s.frozen, funds))

	for denom, addr := range map[string]string{s.no100: no100, s.infinite: infinite} {
		_, err := tf.SetBeforeSendHook(s.Ctx, tokenfactorytypes.NewMsgSetBeforeSendHook(s.creator.String(), denom, addr))
		s.Require().NoError(err)
	}
}

func (s *ForkParitySuite) coins(no100, infinite, base int64) sdk.Coins {
	return sdk.NewCoins(sdk.NewInt64Coin(s.no100, no100), sdk.NewInt64Coin(s.infinite, infinite), sdk.NewInt64Coin(appparams.BaseCoinUnit, base))
}

type parityScenario struct {
	name string
	// height, if set, is the block height to run at.
	height int64
	run    func(k bankkeeper.Keeper, ctx sdk.Context) error
	// sweep runs the scenario at gas limits around every gas charge of the fork run.
	sweep bool
	// want is empty if the scenario succeeds with an infinite gas meter, else a part of the error
	// or panic, so the comparison is not vacuous.
	want string
}

// TestMatchesFork runs every bank method that moves coins with the fork's hooks and with the
// Keeper here, on identical branches of state, and requires the same error or panic, gas used,
// events and store writes, with an infinite gas meter and at gas limits around every gas charge.
func (s *ForkParitySuite) TestMatchesFork() {
	s.setupDenoms()
	bonded := s.App.AccountKeeper.GetModuleAddress(stakingtypes.BondedPoolName)
	missing := sdk.AccAddress("bankmodule-no-module")
	invalid := sdk.Coins{sdk.Coin{Denom: s.no100, Amount: math.ZeroInt()}}

	for _, tc := range []parityScenario{
		{name: "send", sweep: true, run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.SendCoins(ctx, s.creator, s.b, s.coins(1, 0, 5))
		}},
		{name: "send blocked by contract", want: "Invalid Send Amount", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.SendCoins(ctx, s.creator, s.b, s.coins(100, 0, 5))
		}},
		{name: "send with out of gas contract", want: "gas meter hit maximum limit", sweep: true, run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.SendCoins(ctx, s.creator, s.b, s.coins(0, 1, 0))
		}},
		{name: "send without funds", want: "insufficient funds", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.SendCoins(ctx, s.poor, s.b, s.coins(1, 0, 0))
		}},
		{name: "send from frozen account", want: "account frozen", height: appparams.V32PatchActivationHeight, run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.SendCoins(ctx, s.frozen, s.b, s.coins(1, 0, 1))
		}},
		{name: "multi-send", sweep: true, run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.InputOutputCoins(ctx, banktypes.NewInput(s.creator, s.coins(3, 0, 2)),
				[]banktypes.Output{banktypes.NewOutput(s.b, s.coins(1, 0, 2)), banktypes.NewOutput(s.c, s.coins(2, 0, 0))})
		}},
		{name: "multi-send second output blocked", want: "Invalid Send Amount", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.InputOutputCoins(ctx, banktypes.NewInput(s.creator, s.coins(101, 0, 0)),
				[]banktypes.Output{banktypes.NewOutput(s.b, s.coins(1, 0, 0)), banktypes.NewOutput(s.c, s.coins(100, 0, 0))})
		}},
		{name: "multi-send invalid", want: "sum inputs != sum outputs", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.InputOutputCoins(ctx, banktypes.NewInput(s.creator, s.coins(2, 0, 0)),
				[]banktypes.Output{banktypes.NewOutput(s.b, s.coins(1, 0, 0))})
		}},
		{name: "module to account, contract errors ignored", sweep: true, run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.SendCoinsFromModuleToAccount(ctx, distrtypes.ModuleName, s.b, s.coins(100, 1, 0))
		}},
		{name: "module to blocked account", want: "is not allowed to receive funds", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.SendCoinsFromModuleToAccount(ctx, distrtypes.ModuleName, s.App.AccountKeeper.GetModuleAddress(distrtypes.ModuleName), s.coins(1, 0, 0))
		}},
		{name: "account to module", sweep: true, run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.SendCoinsFromAccountToModule(ctx, s.creator, distrtypes.ModuleName, s.coins(1, 0, 1))
		}},
		{name: "account to module blocked by contract", want: "Invalid Send Amount", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.SendCoinsFromAccountToModule(ctx, s.creator, distrtypes.ModuleName, s.coins(100, 0, 0))
		}},
		{name: "account to missing module panics", want: "module account no-such-module does not exist", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.SendCoinsFromAccountToModule(ctx, s.creator, "no-such-module", s.coins(1, 0, 0))
		}},
		{name: "module to module, TrackBeforeSend only", sweep: true, run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.SendCoinsFromModuleToModule(ctx, distrtypes.ModuleName, authtypes.FeeCollectorName, s.coins(100, 1, 1))
		}},
		{name: "SendCoinsWithoutBlockHook, TrackBeforeSend only", sweep: true, run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			type trackOnlySender interface {
				SendCoinsWithoutBlockHook(context.Context, sdk.AccAddress, sdk.AccAddress, sdk.Coins) error
			}
			return k.(trackOnlySender).SendCoinsWithoutBlockHook(ctx, s.creator, s.b, s.coins(100, 1, 1))
		}},
		{name: "module to many accounts", sweep: true, run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.SendCoinsFromModuleToManyAccounts(ctx, distrtypes.ModuleName,
				[]sdk.AccAddress{s.b, s.c}, []sdk.Coins{s.coins(1, 0, 1), s.coins(100, 1, 0)})
		}},
		{name: "delegate", sweep: true, run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.DelegateCoinsFromAccountToModule(ctx, s.creator, stakingtypes.BondedPoolName, s.coins(0, 0, 5))
		}},
		{name: "delegate factory denom", sweep: true, run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.DelegateCoins(ctx, s.creator, bonded, s.coins(1, 0, 5))
		}},
		{name: "delegate with out of gas contract", want: "gas meter hit maximum limit", sweep: true, run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.DelegateCoins(ctx, s.creator, bonded, s.coins(0, 1, 0))
		}},
		{name: "delegate to missing module account", want: "does not exist", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.DelegateCoins(ctx, s.creator, missing, s.coins(1, 0, 0))
		}},
		{name: "delegate from clawback account", want: "is restricted for delegation", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.DelegateCoins(ctx, s.clawback, bonded, s.coins(1, 0, 1))
		}},
		{name: "delegate invalid coins", want: "invalid coins", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.DelegateCoins(ctx, s.creator, bonded, invalid)
		}},
		{name: "delegate without funds", want: "insufficient funds", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.DelegateCoins(ctx, s.poor, bonded, s.coins(1, 0, 0))
		}},
		{name: "undelegate, contract errors ignored", sweep: true, run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.UndelegateCoinsFromModuleToAccount(ctx, stakingtypes.BondedPoolName, s.creator, s.coins(100, 1, 5))
		}},
		{name: "undelegate from missing module account", want: "does not exist", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.UndelegateCoins(ctx, missing, s.creator, s.coins(1, 0, 0))
		}},
		{name: "undelegate invalid coins", want: "invalid coins", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			return k.UndelegateCoins(ctx, bonded, s.creator, invalid)
		}},
		{name: "MsgSend", sweep: true, run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			_, err := msgServer(k).Send(ctx, banktypes.NewMsgSend(s.creator, s.b, s.coins(1, 0, 5)))
			return err
		}},
		{name: "MsgSend blocked by contract", want: "Invalid Send Amount", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			_, err := msgServer(k).Send(ctx, banktypes.NewMsgSend(s.creator, s.b, s.coins(100, 0, 0)))
			return err
		}},
		{name: "MsgSend to blocked address", want: "is not allowed to receive funds", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			_, err := msgServer(k).Send(ctx, banktypes.NewMsgSend(s.creator, bonded, s.coins(1, 0, 0)))
			return err
		}},
		{name: "MsgSend invalid address", want: "invalid from address", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			_, err := msgServer(k).Send(ctx, &banktypes.MsgSend{FromAddress: "x", ToAddress: s.b.String(), Amount: s.coins(1, 0, 0)})
			return err
		}},
		{name: "MsgSend invalid coins", want: "invalid coins", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			_, err := msgServer(k).Send(ctx, banktypes.NewMsgSend(s.creator, s.b, invalid))
			return err
		}},
		{name: "MsgMultiSend", sweep: true, run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			_, err := msgServer(k).MultiSend(ctx, &banktypes.MsgMultiSend{
				Inputs:  []banktypes.Input{banktypes.NewInput(s.creator, s.coins(3, 0, 1))},
				Outputs: []banktypes.Output{banktypes.NewOutput(s.b, s.coins(1, 0, 1)), banktypes.NewOutput(s.c, s.coins(2, 0, 0))},
			})
			return err
		}},
		{name: "MsgMultiSend blocked by contract", want: "Invalid Send Amount", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			_, err := msgServer(k).MultiSend(ctx, &banktypes.MsgMultiSend{
				Inputs:  []banktypes.Input{banktypes.NewInput(s.creator, s.coins(101, 0, 0))},
				Outputs: []banktypes.Output{banktypes.NewOutput(s.b, s.coins(1, 0, 0)), banktypes.NewOutput(s.c, s.coins(100, 0, 0))},
			})
			return err
		}},
		{name: "MsgMultiSend to blocked address", want: "is not allowed to receive funds", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			_, err := msgServer(k).MultiSend(ctx, &banktypes.MsgMultiSend{
				Inputs:  []banktypes.Input{banktypes.NewInput(s.creator, s.coins(2, 0, 0))},
				Outputs: []banktypes.Output{banktypes.NewOutput(s.b, s.coins(1, 0, 0)), banktypes.NewOutput(bonded, s.coins(1, 0, 0))},
			})
			return err
		}},
		{name: "MsgMultiSend without inputs", want: "no inputs", run: func(k bankkeeper.Keeper, ctx sdk.Context) error {
			_, err := msgServer(k).MultiSend(ctx, &banktypes.MsgMultiSend{})
			return err
		}},
	} {
		s.Run(tc.name, func() {
			ctx := s.Ctx
			if tc.height != 0 {
				ctx = ctx.WithBlockHeight(tc.height)
			}
			trace, out := s.requireSameOutcome(ctx, tc, nil)
			if tc.want == "" {
				s.Require().Empty(out.err + out.panic)
			} else {
				s.Require().Contains(out.err+out.panic, tc.want)
			}
			if tc.sweep {
				for _, limit := range sweepLimits(trace) {
					s.requireSameOutcome(ctx, tc, &limit)
				}
			}
		})
	}
}

// msgServer is the bank message server the app would register for k: the cosmos-sdk one for the
// fork's BaseKeeper, the one in this package for the wrapper.
func msgServer(k bankkeeper.Keeper) banktypes.MsgServer {
	if w, ok := k.(*bankmodule.Keeper); ok {
		return bankmodule.NewMsgServerImpl(w)
	}
	return bankkeeper.NewMsgServerImpl(*k.(*bankkeeper.BaseKeeper))
}

type outcome struct {
	err, panic string
	gas        uint64
	events     sdk.Events
}

// requireSameOutcome runs tc with the fork and with the wrapper, with an infinite gas meter if
// limit is nil, and returns the consumed gas after each gas charge of the fork run.
func (s *ForkParitySuite) requireSameOutcome(ctx sdk.Context, tc parityScenario, limit *uint64) ([]uint64, outcome) {
	meter := func() storetypes.GasMeter {
		if limit == nil {
			return storetypes.NewInfiniteGasMeter()
		}
		return storetypes.NewGasMeter(*limit)
	}
	forkMeter := &recordingMeter{GasMeter: meter()}
	forkCtx, forkStore := branch(ctx.WithGasMeter(forkMeter))
	localCtx, localStore := branch(ctx.WithGasMeter(meter()))

	forkOut := run(forkCtx, func(ctx sdk.Context) error { return tc.run(s.fork, ctx) })
	localOut := run(localCtx, func(ctx sdk.Context) error { return tc.run(s.App.BankKeeper, ctx) })

	where := "infinite gas"
	if limit != nil {
		where = fmt.Sprintf("gas limit %d", *limit)
	}
	s.Require().Equal(forkOut, localOut, where)
	s.requireSameStores(forkStore, localStore, where)
	return forkMeter.trace, localOut
}

func run(ctx sdk.Context, f func(sdk.Context) error) (o outcome) {
	defer func() {
		if r := recover(); r != nil {
			// Error() leaves out the source location that %v adds to a wrapped error.
			if err, ok := r.(error); ok {
				o.panic = err.Error()
			} else {
				o.panic = fmt.Sprint(r)
			}
		}
		o.gas = ctx.GasMeter().GasConsumed()
		o.events = ctx.EventManager().Events()
	}()
	if err := f(ctx); err != nil {
		o.err = err.Error()
	}
	return o
}

// sweepLimits returns gas limits just below and at every consumed value of trace, and a few inside
// long gaps (a contract call), at most maxSweepLimits of them.
func sweepLimits(trace []uint64) []uint64 {
	set := map[uint64]struct{}{0: {}}
	prev := uint64(0)
	for _, c := range trace {
		set[c] = struct{}{}
		if c > 0 {
			set[c-1] = struct{}{}
		}
		if gap := c - prev; c > prev && gap > 10_000 {
			for i := uint64(1); i < 4; i++ {
				set[prev+gap*i/4] = struct{}{}
			}
		}
		prev = c
	}
	limits := make([]uint64, 0, len(set))
	for l := range set {
		limits = append(limits, l)
	}
	slices.Sort(limits)
	if len(limits) <= maxSweepLimits {
		return limits
	}
	sampled := make([]uint64, 0, maxSweepLimits)
	for i := 0; i < maxSweepLimits; i++ {
		sampled = append(sampled, limits[i*len(limits)/maxSweepLimits])
	}
	return sampled
}

// recordingMeter records the consumed gas after every charge.
type recordingMeter struct {
	storetypes.GasMeter
	trace []uint64
}

func (m *recordingMeter) ConsumeGas(amount storetypes.Gas, descriptor string) {
	m.GasMeter.ConsumeGas(amount, descriptor)
	m.trace = append(m.trace, m.GasMeter.GasConsumed())
}

func branch(ctx sdk.Context) (sdk.Context, storetypes.CacheMultiStore) {
	ms := ctx.MultiStore().CacheMultiStore()
	return ctx.WithMultiStore(ms).WithEventManager(sdk.NewEventManager()), ms
}

func (s *ForkParitySuite) requireSameStores(a, b storetypes.CacheMultiStore, where string) {
	for name, key := range s.App.GetKVStoreKey() {
		itA := a.GetKVStore(key).Iterator(nil, nil)
		itB := b.GetKVStore(key).Iterator(nil, nil)
		for ; itA.Valid(); itA.Next() {
			s.Require().True(itB.Valid(), "%s store %s: extra key %X in fork branch", where, name, itA.Key())
			s.Require().Equal(itA.Key(), itB.Key(), "%s store %s: key mismatch", where, name)
			s.Require().Equal(itA.Value(), itB.Value(), "%s store %s: value mismatch at %X", where, name, itA.Key())
			itB.Next()
		}
		s.Require().False(itB.Valid(), "%s store %s: extra key in wrapper branch", where, name)
		s.Require().NoError(itA.Close())
		s.Require().NoError(itB.Close())
	}
}
