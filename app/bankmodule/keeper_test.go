package bankmodule_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/osmosis-labs/osmosis/v33/app/apptesting"
	"github.com/osmosis-labs/osmosis/v33/app/attackerfreeze"
	"github.com/osmosis-labs/osmosis/v33/app/bankmodule"
	appparams "github.com/osmosis-labs/osmosis/v33/app/params"
	"github.com/osmosis-labs/osmosis/v33/app/recoverylock/sdk50"
	tokenfactorytypes "github.com/osmosis-labs/osmosis/v33/x/tokenfactory/types"
)

const (
	block = "block"
	track = "track"
	// blockedDenom is refused by the BlockBeforeSend of recordingHooks.
	blockedDenom = "blocked"
)

var errBlocked = errors.New("blocked by hook")

// hookCall is one hook call, with the sender's balances when it was made.
type hookCall struct {
	kind        string
	from, to    sdk.AccAddress
	amount      sdk.Coins
	fromBalance sdk.Coins
}

// recordingHooks records every call. BlockBeforeSend refuses blockedDenom.
type recordingHooks struct {
	bank  *bankmodule.Keeper
	calls []hookCall
}

func (h *recordingHooks) record(ctx context.Context, kind string, from, to sdk.AccAddress, amount sdk.Coins) {
	h.calls = append(h.calls, hookCall{kind: kind, from: from, to: to, amount: amount, fromBalance: h.bank.GetAllBalances(ctx, from)})
}

func (h *recordingHooks) TrackBeforeSend(ctx context.Context, from, to sdk.AccAddress, amount sdk.Coins) {
	h.record(ctx, track, from, to, amount)
}

func (h *recordingHooks) BlockBeforeSend(ctx context.Context, from, to sdk.AccAddress, amount sdk.Coins) error {
	h.record(ctx, block, from, to, amount)
	if amount.AmountOf(blockedDenom).IsPositive() {
		return errBlocked
	}
	return nil
}

type KeeperTestSuite struct {
	apptesting.KeeperTestHelper
	hooks *recordingHooks
	// bank wraps the app's base bank keeper with recordingHooks.
	bank *bankmodule.Keeper
}

func TestKeeperTestSuite(t *testing.T) {
	suite.Run(t, new(KeeperTestSuite))
}

func (s *KeeperTestSuite) SetupTest() {
	s.Setup()
	s.bank = bankmodule.NewKeeper(s.App.BankKeeper.BaseKeeper, s.App.AccountKeeper)
	s.hooks = &recordingHooks{bank: s.bank}
	s.bank.SetBeforeSendHooks(s.hooks)
}

func (s *KeeperTestSuite) module(name string) sdk.AccAddress {
	return s.App.AccountKeeper.GetModuleAddress(name)
}

func coins(amounts ...sdk.Coin) sdk.Coins { return sdk.NewCoins(amounts...) }

// TestAppWiring checks that the app's bank keeper calls the x/tokenfactory hooks.
func (s *KeeperTestSuite) TestAppWiring() {
	s.Require().Equal(s.App.TokenFactoryKeeper.Hooks(), s.App.BankKeeper.BeforeSendHooks())
	s.Require().Panics(func() { s.App.BankKeeper.SetBeforeSendHooks(s.hooks) }, "hooks can only be set once")
	s.Require().Panics(func() { bankmodule.NewKeeper(s.App.BankKeeper.BaseKeeper, s.App.AccountKeeper).SetBeforeSendHooks(nil) })
}

// TestHooksPerEntryPoint checks which hooks run, in which order and with which arguments, for each
// method that moves coins, and that they run before the sender is debited.
func (s *KeeperTestSuite) TestHooksPerEntryPoint() {
	a, b, c := s.TestAccs[0], s.TestAccs[1], s.TestAccs[2]
	amt := coins(sdk.NewInt64Coin("foo", 10))
	amt2 := coins(sdk.NewInt64Coin("foo", 3), sdk.NewInt64Coin("bar", 4))
	both := amt.Add(amt2...)
	bonded := s.module(stakingtypes.BondedPoolName)
	distr := s.module(distrtypes.ModuleName)
	mint := s.module(tokenfactorytypes.ModuleName)

	type call struct {
		kind     string
		from, to sdk.AccAddress
		amount   sdk.Coins
	}
	for _, tc := range []struct {
		name string
		run  func(ctx sdk.Context) error
		want []call
	}{
		{
			name: "SendCoins",
			run:  func(ctx sdk.Context) error { return s.bank.SendCoins(ctx, a, b, amt) },
			want: []call{{block, a, b, amt}, {track, a, b, amt}},
		},
		{
			name: "InputOutputCoins",
			run: func(ctx sdk.Context) error {
				return s.bank.InputOutputCoins(ctx, banktypes.NewInput(a, both),
					[]banktypes.Output{banktypes.NewOutput(b, amt), banktypes.NewOutput(c, amt2)})
			},
			want: []call{{block, a, b, amt}, {track, a, b, amt}, {block, a, c, amt2}, {track, a, c, amt2}},
		},
		{
			name: "SendCoinsFromModuleToAccount",
			run: func(ctx sdk.Context) error {
				return s.bank.SendCoinsFromModuleToAccount(ctx, distrtypes.ModuleName, a, amt)
			},
			want: []call{{block, distr, a, amt}, {track, distr, a, amt}},
		},
		{
			name: "SendCoinsFromAccountToModule",
			run: func(ctx sdk.Context) error {
				return s.bank.SendCoinsFromAccountToModule(ctx, a, distrtypes.ModuleName, amt)
			},
			want: []call{{block, a, distr, amt}, {track, a, distr, amt}},
		},
		{
			name: "SendCoinsFromModuleToModule runs TrackBeforeSend only",
			run: func(ctx sdk.Context) error {
				return s.bank.SendCoinsFromModuleToModule(ctx, distrtypes.ModuleName, tokenfactorytypes.ModuleName, amt)
			},
			want: []call{{track, distr, mint, amt}},
		},
		{
			name: "SendCoinsFromModuleToManyAccounts runs TrackBeforeSend first",
			run: func(ctx sdk.Context) error {
				return s.bank.SendCoinsFromModuleToManyAccounts(ctx, distrtypes.ModuleName, []sdk.AccAddress{a, b}, []sdk.Coins{amt, amt2})
			},
			want: []call{{track, distr, a, amt}, {block, distr, a, amt}, {track, distr, b, amt2}, {block, distr, b, amt2}},
		},
		{
			name: "DelegateCoinsFromAccountToModule",
			run: func(ctx sdk.Context) error {
				return s.bank.DelegateCoinsFromAccountToModule(ctx, a, stakingtypes.BondedPoolName, amt)
			},
			want: []call{{block, a, bonded, amt}, {track, a, bonded, amt}},
		},
		{
			name: "UndelegateCoinsFromModuleToAccount",
			run: func(ctx sdk.Context) error {
				return s.bank.UndelegateCoinsFromModuleToAccount(ctx, stakingtypes.BondedPoolName, a, amt)
			},
			want: []call{{block, bonded, a, amt}, {track, bonded, a, amt}},
		},
	} {
		s.Run(tc.name, func() {
			s.SetupTest()
			s.FundAcc(a, both)
			s.FundModuleAcc(distrtypes.ModuleName, both)
			s.FundModuleAcc(stakingtypes.BondedPoolName, both)

			s.Require().NoError(tc.run(s.Ctx))

			s.Require().Len(s.hooks.calls, len(tc.want))
			for i, w := range tc.want {
				got := s.hooks.calls[i]
				s.Require().Equal(w.kind, got.kind, "call %d", i)
				s.Require().Equal(w.from, got.from, "call %d", i)
				s.Require().Equal(w.to, got.to, "call %d", i)
				s.Require().Equal(w.amount, got.amount, "call %d", i)
				// All hooks run before the sender is debited: a hook sees the balance from before
				// the call, even for the last output of a multi-send.
				s.Require().Equal(s.hooks.calls[0].fromBalance, got.fromBalance, "call %d sees a debited sender", i)
				s.Require().True(got.fromBalance.IsAllGTE(both), "call %d: %s", i, got.fromBalance)
			}
		})
	}
}

// TestBlockAbortsBeforeAnyWrite checks that a BlockBeforeSend error fails the send with that
// error, before the sender is debited and before the hooks of later outputs.
func (s *KeeperTestSuite) TestBlockAbortsBeforeAnyWrite() {
	a, b, c := s.TestAccs[0], s.TestAccs[1], s.TestAccs[2]
	ok := coins(sdk.NewInt64Coin("foo", 1))
	bad := coins(sdk.NewInt64Coin(blockedDenom, 1))
	for _, tc := range []struct {
		name      string
		run       func(ctx sdk.Context) error
		wantCalls []string
	}{
		{"SendCoins", func(ctx sdk.Context) error { return s.bank.SendCoins(ctx, a, b, bad) }, []string{block}},
		{"InputOutputCoins", func(ctx sdk.Context) error {
			return s.bank.InputOutputCoins(ctx, banktypes.NewInput(a, ok.Add(bad...).Add(ok...)),
				[]banktypes.Output{banktypes.NewOutput(b, ok), banktypes.NewOutput(c, bad), banktypes.NewOutput(b, ok)})
		}, []string{block, track, block}},
		{"SendCoinsFromAccountToModule", func(ctx sdk.Context) error {
			return s.bank.SendCoinsFromAccountToModule(ctx, a, distrtypes.ModuleName, bad)
		}, []string{block}},
		{"DelegateCoinsFromAccountToModule", func(ctx sdk.Context) error {
			return s.bank.DelegateCoinsFromAccountToModule(ctx, a, stakingtypes.BondedPoolName, bad)
		}, []string{block}},
	} {
		s.Run(tc.name, func() {
			s.SetupTest()
			s.FundAcc(a, ok.Add(bad...).Add(ok...))
			before := s.bank.GetAllBalances(s.Ctx, a)

			s.Require().ErrorIs(tc.run(s.Ctx), errBlocked)

			s.Require().Equal(before, s.bank.GetAllBalances(s.Ctx, a))
			kinds := make([]string, 0, len(s.hooks.calls))
			for _, call := range s.hooks.calls {
				kinds = append(kinds, call.kind)
			}
			s.Require().Equal(tc.wantCalls, kinds)
		})
	}
}

// TestModuleToModuleCannotBeBlocked checks that BlockBeforeSend is not consulted for module to
// module sends, while every other send from a module is refused.
func (s *KeeperTestSuite) TestModuleToModuleCannotBeBlocked() {
	bad := coins(sdk.NewInt64Coin(blockedDenom, 5))
	s.FundModuleAcc(distrtypes.ModuleName, bad.Add(bad...))

	err := s.bank.SendCoinsFromModuleToAccount(s.Ctx, distrtypes.ModuleName, s.TestAccs[0], bad)
	s.Require().ErrorIs(err, errBlocked)

	s.Require().NoError(s.bank.SendCoinsFromModuleToModule(s.Ctx, distrtypes.ModuleName, authtypes.FeeCollectorName, bad))
	s.Require().Equal(bad, s.bank.GetAllBalances(s.Ctx, s.module(authtypes.FeeCollectorName)))
}

// TestFailedChecksSkipHooks checks that the hooks do not run when the base keeper fails before the
// point where the fork called them, and that the error is the base keeper's.
func (s *KeeperTestSuite) TestFailedChecksSkipHooks() {
	a := s.TestAccs[0]
	amt := coins(sdk.NewInt64Coin("foo", 1))
	invalid := sdk.Coins{sdk.Coin{Denom: "foo", Amount: math.NewInt(-1)}}
	missing := sdk.AccAddress("no-such-module-account")
	bonded := s.module(stakingtypes.BondedPoolName)
	s.FundAcc(a, amt)

	for _, tc := range []struct {
		name string
		hook func(ctx sdk.Context) error
		base func(ctx sdk.Context) error
	}{
		{
			"delegate to missing module account",
			func(ctx sdk.Context) error { return s.bank.DelegateCoins(ctx, a, missing, amt) },
			func(ctx sdk.Context) error { return s.bank.BaseKeeper.DelegateCoins(ctx, a, missing, amt) },
		},
		{
			"delegate invalid coins",
			func(ctx sdk.Context) error { return s.bank.DelegateCoins(ctx, a, bonded, invalid) },
			func(ctx sdk.Context) error { return s.bank.BaseKeeper.DelegateCoins(ctx, a, bonded, invalid) },
		},
		{
			"undelegate from missing module account",
			func(ctx sdk.Context) error { return s.bank.UndelegateCoins(ctx, missing, a, amt) },
			func(ctx sdk.Context) error { return s.bank.BaseKeeper.UndelegateCoins(ctx, missing, a, amt) },
		},
		{
			"undelegate invalid coins",
			func(ctx sdk.Context) error { return s.bank.UndelegateCoins(ctx, bonded, a, invalid) },
			func(ctx sdk.Context) error { return s.bank.BaseKeeper.UndelegateCoins(ctx, bonded, a, invalid) },
		},
		{
			"multi-send with mismatched input and outputs",
			func(ctx sdk.Context) error {
				return s.bank.InputOutputCoins(ctx, banktypes.NewInput(a, amt.Add(amt...)), []banktypes.Output{banktypes.NewOutput(a, amt)})
			},
			func(ctx sdk.Context) error {
				return s.bank.BaseKeeper.InputOutputCoins(ctx, banktypes.NewInput(a, amt.Add(amt...)), []banktypes.Output{banktypes.NewOutput(a, amt)})
			},
		},
	} {
		s.Run(tc.name, func() {
			s.hooks.calls = nil
			hookCtx, _ := s.Ctx.CacheContext()
			hookCtx = hookCtx.WithGasMeter(storetypes.NewInfiniteGasMeter())
			baseCtx, _ := s.Ctx.CacheContext()
			baseCtx = baseCtx.WithGasMeter(storetypes.NewInfiniteGasMeter())

			hookErr := tc.hook(hookCtx)
			baseErr := tc.base(baseCtx)
			s.Require().Error(baseErr)
			s.Require().Equal(baseErr.Error(), hookErr.Error())
			s.Require().Empty(s.hooks.calls)
			s.Require().Equal(baseCtx.GasMeter().GasConsumed(), hookCtx.GasMeter().GasConsumed(), "gas")
		})
	}
}

// TestHooksRunBeforeSendRestrictions checks the order against the attacker freeze and recovery
// lock send restrictions: as in the fork, the hooks run first and the restriction then refuses
// the send.
func (s *KeeperTestSuite) TestHooksRunBeforeSendRestrictions() {
	ac := addresscodec.NewBech32Codec(appparams.Bech32PrefixAccAddr)
	frozen := attackerfreeze.MustLoad(ac, map[string]bool{})
	s.Require().NotEmpty(frozen)
	listed := s.App.RecoveryLock.Cfg.Listed()
	s.Require().NotEmpty(listed)
	start, expiry := s.App.RecoveryLock.Cfg.Window()
	amt := coins(sdk.NewInt64Coin("foo", 7))

	for _, tc := range []struct {
		name    string
		ctx     sdk.Context
		from    sdk.AccAddress
		wantErr error
	}{
		{
			name:    "attacker freeze",
			ctx:     s.Ctx.WithBlockHeight(appparams.V32PatchActivationHeight),
			from:    frozen[0],
			wantErr: attackerfreeze.ErrFrozen,
		},
		{
			name:    "recovery lock",
			ctx:     s.Ctx.WithBlockHeight(start).WithBlockTime(time.Unix(expiry-1, 0)),
			from:    listed[0],
			wantErr: sdk50.ErrLocked,
		},
	} {
		s.Run(tc.name, func() {
			s.hooks.calls = nil
			s.FundAcc(tc.from, amt)
			ctx, _ := tc.ctx.CacheContext()

			err := s.bank.SendCoins(ctx, tc.from, s.TestAccs[1], amt)
			s.Require().ErrorIs(err, tc.wantErr)
			s.Require().Len(s.hooks.calls, 2)
			s.Require().Equal(block, s.hooks.calls[0].kind)
			s.Require().Equal(track, s.hooks.calls[1].kind)

			// A hook error is returned before the restriction is consulted.
			s.hooks.calls = nil
			s.FundAcc(tc.from, coins(sdk.NewInt64Coin(blockedDenom, 1)))
			ctx, _ = tc.ctx.CacheContext()
			err = s.bank.SendCoins(ctx, tc.from, s.TestAccs[1], coins(sdk.NewInt64Coin(blockedDenom, 1)))
			s.Require().ErrorIs(err, errBlocked)
		})
	}
}
