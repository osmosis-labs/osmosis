// Package bankmodule wraps the cosmos-sdk bank keeper and module to call the x/tokenfactory
// BeforeSend hooks (BlockBeforeSend and TrackBeforeSend).
//
// The osmosis-labs cosmos-sdk fork calls these hooks inside x/bank (BankHooks, SetHooks,
// SendCoinsWithoutBlockHook). Upstream x/bank has no hooks, and its send restrictions run after
// the sender is debited and also for module to module sends, so they cannot replace the hooks
// without a change in behaviour. Keeper calls the hooks itself, at the same points and in the same
// order as the fork, and then calls the embedded keeper, whose own hooks are never set. The fork's
// hook mechanism is left unused, so it can be dropped without a change in behaviour.
//
// Which hooks run, per entry point (as in the fork):
//
//   - SendCoins, SendCoinsFromModuleToAccount, SendCoinsFromAccountToModule, DelegateCoins,
//     UndelegateCoins and the module variants of the last two: BlockBeforeSend, then
//     TrackBeforeSend.
//   - InputOutputCoins: BlockBeforeSend, then TrackBeforeSend, for each output in turn.
//   - SendCoinsFromModuleToManyAccounts / SendManyCoins: TrackBeforeSend, then BlockBeforeSend, for
//     each recipient in turn.
//   - SendCoinsFromModuleToModule: TrackBeforeSend only.
//
// The hooks always run before the sender is debited, so a hook contract that queries balances sees
// the balances from before the send. A hook error aborts the send before anything is written.
//
// Delete the fork equivalence test in this package together with the fork dependency, along with
// SendCoinsWithoutBlockHook, SendManyCoins, SendCoinsFromModuleToManyAccounts and the clawback
// check in delegationReachesHooks, which only exist in the fork.
package bankmodule

import (
	"context"
	"fmt"

	errorsmod "cosmossdk.io/errors"

	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	vestexported "github.com/cosmos/cosmos-sdk/x/auth/vesting/exported"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

// BeforeSendHooks are called before coins move between accounts. x/tokenfactory implements them
// to call the BeforeSend contract of a denom.
type BeforeSendHooks interface {
	// TrackBeforeSend must not fail the send: errors are the implementation's to handle.
	TrackBeforeSend(ctx context.Context, from, to sdk.AccAddress, amount sdk.Coins)
	// BlockBeforeSend fails the send by returning an error.
	BlockBeforeSend(ctx context.Context, from, to sdk.AccAddress, amount sdk.Coins) error
}

// Keeper is the bank keeper with BeforeSendHooks. Every method that moves coins between accounts
// calls the hooks and then the embedded BaseKeeper. Everything else is the embedded keeper's.
//
// Always share a *Keeper: SetBeforeSendHooks is called after the keepers are wired, and a copy made
// before it would not call the hooks.
type Keeper struct {
	bankkeeper.BaseKeeper

	ak    banktypes.AccountKeeper
	hooks BeforeSendHooks
}

var _ bankkeeper.Keeper = (*Keeper)(nil)

// NewKeeper wraps base. ak must be the account keeper base was built with: the module account
// checks done here before the hooks must read the same accounts, at the same gas cost, as base.
func NewKeeper(base bankkeeper.BaseKeeper, ak banktypes.AccountKeeper) *Keeper {
	if ak == nil {
		panic("bankmodule: nil account keeper")
	}
	return &Keeper{BaseKeeper: base, ak: ak}
}

// SetBeforeSendHooks sets the hooks. It panics if they are already set.
func (k *Keeper) SetBeforeSendHooks(hooks BeforeSendHooks) *Keeper {
	if k.hooks != nil {
		panic("bankmodule: cannot set before send hooks twice")
	}
	if hooks == nil {
		panic("bankmodule: nil before send hooks")
	}
	k.hooks = hooks
	return k
}

// BeforeSendHooks returns the hooks, nil if none are set.
func (k *Keeper) BeforeSendHooks() BeforeSendHooks { return k.hooks }

// WithMintCoinsRestriction panics because the SDK bankkeeper.Keeper signature returns a concrete
// BaseKeeper value, which would silently drop BeforeSendHooks. Wrap a restricted BaseKeeper with
// NewKeeper instead if minting restrictions are ever needed.
func (k *Keeper) WithMintCoinsRestriction(banktypes.MintingRestrictionFn) bankkeeper.BaseKeeper {
	panic("bankmodule: WithMintCoinsRestriction would return an unhooked BaseKeeper; wrap the restricted BaseKeeper with NewKeeper instead")
}

// blockThenTrack runs BlockBeforeSend and, if it passes, TrackBeforeSend.
func (k *Keeper) blockThenTrack(ctx context.Context, from, to sdk.AccAddress, amt sdk.Coins) error {
	if err := k.hooks.BlockBeforeSend(ctx, from, to, amt); err != nil {
		return err
	}
	k.hooks.TrackBeforeSend(ctx, from, to, amt)
	return nil
}

// SendCoins runs BlockBeforeSend and TrackBeforeSend, then sends.
func (k *Keeper) SendCoins(ctx context.Context, fromAddr, toAddr sdk.AccAddress, amt sdk.Coins) error {
	if k.hooks != nil {
		if err := k.blockThenTrack(ctx, fromAddr, toAddr, amt); err != nil {
			return err
		}
	}
	return k.BaseKeeper.SendCoins(ctx, fromAddr, toAddr, amt)
}

// SendCoinsWithoutBlockHook runs TrackBeforeSend only, then sends. Fork only.
func (k *Keeper) SendCoinsWithoutBlockHook(ctx context.Context, fromAddr, toAddr sdk.AccAddress, amt sdk.Coins) error {
	if k.hooks != nil {
		k.hooks.TrackBeforeSend(ctx, fromAddr, toAddr, amt)
	}
	return k.BaseKeeper.SendCoinsWithoutBlockHook(ctx, fromAddr, toAddr, amt)
}

// InputOutputCoins runs BlockBeforeSend and TrackBeforeSend for each output, then sends. The
// checks before the hooks are the base keeper's and use no gas; it repeats them.
func (k *Keeper) InputOutputCoins(ctx context.Context, input banktypes.Input, outputs []banktypes.Output) error {
	if k.hooks != nil {
		if err := banktypes.ValidateInputOutputs(input, outputs); err != nil {
			return err
		}
	}
	return k.inputOutputCoinsPrevalidated(ctx, input, outputs)
}

// inputOutputCoinsPrevalidated runs the hooks and delegates to BaseKeeper.InputOutputCoins without
// repeating ValidateInputOutputs when the caller (such as msgServer.MultiSend) has already run it.
func (k *Keeper) inputOutputCoinsPrevalidated(ctx context.Context, input banktypes.Input, outputs []banktypes.Output) error {
	if k.hooks != nil {
		inAddress, err := k.ak.AddressCodec().StringToBytes(input.Address)
		if err != nil {
			return err
		}
		for _, out := range outputs {
			outAddress, err := k.ak.AddressCodec().StringToBytes(out.Address)
			if err != nil {
				return err
			}
			if err := k.blockThenTrack(ctx, inAddress, outAddress, out.Coins); err != nil {
				return err
			}
		}
	}
	return k.BaseKeeper.InputOutputCoins(ctx, input, outputs)
}

// SendCoinsFromModuleToAccount sends from a module account to an account, running the hooks as
// SendCoins does.
func (k *Keeper) SendCoinsFromModuleToAccount(ctx context.Context, senderModule string, recipientAddr sdk.AccAddress, amt sdk.Coins) error {
	if k.hooks == nil {
		return k.BaseKeeper.SendCoinsFromModuleToAccount(ctx, senderModule, recipientAddr, amt)
	}
	senderAddr := k.ak.GetModuleAddress(senderModule)
	if senderAddr == nil {
		panic(errorsmod.Wrapf(sdkerrors.ErrUnknownAddress, "module account %s does not exist", senderModule))
	}
	if k.BlockedAddr(recipientAddr) {
		return errorsmod.Wrapf(sdkerrors.ErrUnauthorized, "%s is not allowed to receive funds", recipientAddr)
	}
	return k.SendCoins(ctx, senderAddr, recipientAddr, amt)
}

// SendCoinsFromAccountToModule sends from an account to a module account, running the hooks as
// SendCoins does.
func (k *Keeper) SendCoinsFromAccountToModule(ctx context.Context, senderAddr sdk.AccAddress, recipientModule string, amt sdk.Coins) error {
	if k.hooks == nil {
		return k.BaseKeeper.SendCoinsFromAccountToModule(ctx, senderAddr, recipientModule, amt)
	}
	recipientAcc := k.ak.GetModuleAccount(ctx, recipientModule)
	if recipientAcc == nil {
		panic(errorsmod.Wrapf(sdkerrors.ErrUnknownAddress, "module account %s does not exist", recipientModule))
	}
	return k.SendCoins(ctx, senderAddr, recipientAcc.GetAddress(), amt)
}

// SendCoinsFromModuleToModule sends between module accounts. It runs TrackBeforeSend only: a
// BeforeSend contract cannot block module to module sends.
func (k *Keeper) SendCoinsFromModuleToModule(ctx context.Context, senderModule, recipientModule string, amt sdk.Coins) error {
	if k.hooks == nil {
		return k.BaseKeeper.SendCoinsFromModuleToModule(ctx, senderModule, recipientModule, amt)
	}
	senderAddr := k.ak.GetModuleAddress(senderModule)
	if senderAddr == nil {
		panic(errorsmod.Wrapf(sdkerrors.ErrUnknownAddress, "module account %s does not exist", senderModule))
	}
	recipientAcc := k.ak.GetModuleAccount(ctx, recipientModule)
	if recipientAcc == nil {
		panic(errorsmod.Wrapf(sdkerrors.ErrUnknownAddress, "module account %s does not exist", recipientModule))
	}
	k.hooks.TrackBeforeSend(ctx, senderAddr, recipientAcc.GetAddress(), amt)
	return k.BaseKeeper.SendCoins(ctx, senderAddr, recipientAcc.GetAddress(), amt)
}

// SendCoinsFromModuleToManyAccounts sends from a module account to several accounts, running the
// hooks as SendManyCoins does. Fork only.
func (k *Keeper) SendCoinsFromModuleToManyAccounts(ctx context.Context, senderModule string, recipientAddrs []sdk.AccAddress, amts []sdk.Coins) error {
	if k.hooks == nil {
		return k.BaseKeeper.SendCoinsFromModuleToManyAccounts(ctx, senderModule, recipientAddrs, amts)
	}
	if len(recipientAddrs) != len(amts) {
		panic(fmt.Errorf("addresses and amounts numbers does not match"))
	}
	senderAddr := k.ak.GetModuleAddress(senderModule)
	if senderAddr == nil {
		panic(errorsmod.Wrapf(sdkerrors.ErrUnknownAddress, "module account %s does not exist", senderModule))
	}
	for _, recipientAddr := range recipientAddrs {
		if k.BlockedAddr(recipientAddr) {
			return errorsmod.Wrapf(sdkerrors.ErrUnauthorized, "%s is not allowed to receive funds", recipientAddr)
		}
	}
	return k.SendManyCoins(ctx, senderAddr, recipientAddrs, amts)
}

// SendManyCoins runs TrackBeforeSend and then BlockBeforeSend for each recipient, then sends. Fork
// only.
func (k *Keeper) SendManyCoins(ctx context.Context, fromAddr sdk.AccAddress, toAddrs []sdk.AccAddress, amts []sdk.Coins) error {
	if k.hooks != nil && len(toAddrs) == len(amts) {
		totalAmt := sdk.Coins{}
		for i, amt := range amts {
			k.hooks.TrackBeforeSend(ctx, fromAddr, toAddrs[i], amt)
			if err := k.hooks.BlockBeforeSend(ctx, fromAddr, toAddrs[i], amt); err != nil {
				return err
			}
			totalAmt = sdk.Coins.Add(totalAmt, amt...)
		}
	}
	return k.BaseKeeper.SendManyCoins(ctx, fromAddr, toAddrs, amts)
}

// DelegateCoinsFromAccountToModule delegates to a module account, running the hooks as
// DelegateCoins does.
func (k *Keeper) DelegateCoinsFromAccountToModule(ctx context.Context, senderAddr sdk.AccAddress, recipientModule string, amt sdk.Coins) error {
	if k.hooks == nil {
		return k.BaseKeeper.DelegateCoinsFromAccountToModule(ctx, senderAddr, recipientModule, amt)
	}
	recipientAcc := k.ak.GetModuleAccount(ctx, recipientModule)
	if recipientAcc == nil {
		panic(errorsmod.Wrapf(sdkerrors.ErrUnknownAddress, "module account %s does not exist", recipientModule))
	}
	if !recipientAcc.HasPermission(authtypes.Staking) {
		panic(errorsmod.Wrapf(sdkerrors.ErrUnauthorized, "module account %s does not have permissions to receive delegated coins", recipientModule))
	}
	return k.DelegateCoins(ctx, senderAddr, recipientAcc.GetAddress(), amt)
}

// UndelegateCoinsFromModuleToAccount undelegates from a module account, running the hooks as
// UndelegateCoins does.
func (k *Keeper) UndelegateCoinsFromModuleToAccount(ctx context.Context, senderModule string, recipientAddr sdk.AccAddress, amt sdk.Coins) error {
	if k.hooks == nil {
		return k.BaseKeeper.UndelegateCoinsFromModuleToAccount(ctx, senderModule, recipientAddr, amt)
	}
	acc := k.ak.GetModuleAccount(ctx, senderModule)
	if acc == nil {
		panic(errorsmod.Wrapf(sdkerrors.ErrUnknownAddress, "module account %s does not exist", senderModule))
	}
	if !acc.HasPermission(authtypes.Staking) {
		panic(errorsmod.Wrapf(sdkerrors.ErrUnauthorized, "module account %s does not have permissions to undelegate coins", senderModule))
	}
	return k.UndelegateCoins(ctx, acc.GetAddress(), recipientAddr, amt)
}

// DelegateCoins runs BlockBeforeSend and TrackBeforeSend, then delegates. The hooks only run if
// the account checks that come first in the base keeper pass.
func (k *Keeper) DelegateCoins(ctx context.Context, delegatorAddr, moduleAccAddr sdk.AccAddress, amt sdk.Coins) error {
	if k.hooks == nil {
		return k.BaseKeeper.DelegateCoins(ctx, delegatorAddr, moduleAccAddr, amt)
	}
	return k.hooksAfterChecks(ctx,
		func() bool { return k.delegationReachesHooks(ctx, delegatorAddr, moduleAccAddr, amt) },
		delegatorAddr, moduleAccAddr, amt,
		func() error { return k.BaseKeeper.DelegateCoins(ctx, delegatorAddr, moduleAccAddr, amt) },
	)
}

// UndelegateCoins runs BlockBeforeSend and TrackBeforeSend, then undelegates. The hooks only run
// if the account checks that come first in the base keeper pass.
func (k *Keeper) UndelegateCoins(ctx context.Context, moduleAccAddr, delegatorAddr sdk.AccAddress, amt sdk.Coins) error {
	if k.hooks == nil {
		return k.BaseKeeper.UndelegateCoins(ctx, moduleAccAddr, delegatorAddr, amt)
	}
	return k.hooksAfterChecks(ctx,
		func() bool { return k.undelegationReachesHooks(ctx, moduleAccAddr, amt) },
		moduleAccAddr, delegatorAddr, amt,
		func() error { return k.BaseKeeper.UndelegateCoins(ctx, moduleAccAddr, delegatorAddr, amt) },
	)
}

// delegationReachesHooks repeats the checks DelegateCoins does before the hooks, reading the same
// accounts in the same order.
func (k *Keeper) delegationReachesHooks(ctx context.Context, delegatorAddr, moduleAccAddr sdk.AccAddress, amt sdk.Coins) bool {
	if k.ak.GetAccount(ctx, moduleAccAddr) == nil {
		return false
	}
	// Fork only: delegation from clawback vesting accounts is refused.
	if _, ok := k.ak.GetAccount(ctx, delegatorAddr).(vestexported.ClawbackVestingAccountI); ok {
		return false
	}
	return amt.IsValid()
}

// undelegationReachesHooks repeats the checks UndelegateCoins does before the hooks.
func (k *Keeper) undelegationReachesHooks(ctx context.Context, moduleAccAddr sdk.AccAddress, amt sdk.Coins) bool {
	return k.ak.GetAccount(ctx, moduleAccAddr) != nil && amt.IsValid()
}

// hooksAfterChecks runs the hooks if checks pass, then run. checks must repeat the reads run does
// before its hooks point, so the gas meter sees the same sequence of charges as one call that runs
// its hooks in the middle:
//
//   - checks reads the accounts (charged as base does), then the hooks run (charged);
//   - the gas checks used is refunded, and run reads the same accounts again (charged again).
//
// The refund is skipped when a hook left the meter past its limit (TrackBeforeSend recovers an out
// of gas panic): the first read in run then panics with the same consumed gas as the read after
// the hooks in the fork. A failed check returns run's error with the same gas as the fork.
func (k *Keeper) hooksAfterChecks(ctx context.Context, checks func() bool, from, to sdk.AccAddress, amt sdk.Coins, run func() error) error {
	gasMeter := sdk.UnwrapSDKContext(ctx).GasMeter()
	before := gasMeter.GasConsumed()
	reached := checks()
	checksGas := gasMeter.GasConsumed() - before
	if reached {
		if err := k.blockThenTrack(ctx, from, to, amt); err != nil {
			return err
		}
	}
	if !gasMeter.IsPastLimit() {
		gasMeter.RefundGas(checksGas, "bankmodule: repeated account checks")
	}
	return run()
}
