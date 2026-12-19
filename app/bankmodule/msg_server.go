package bankmodule

import (
	"context"

	"github.com/hashicorp/go-metrics"

	errorsmod "cosmossdk.io/errors"

	"github.com/cosmos/cosmos-sdk/telemetry"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

// msgServer is the cosmos-sdk bank message server with Send and MultiSend sending through the
// Keeper here. The cosmos-sdk Send and MultiSend refuse any keeper that is not a
// bankkeeper.BaseKeeper ("invalid keeper type"), so they are copied here with the keeper replaced;
// they are otherwise identical. UpdateParams and SetSendEnabled are the cosmos-sdk ones.
type msgServer struct {
	banktypes.MsgServer
	k *Keeper
}

var _ banktypes.MsgServer = msgServer{}

// NewMsgServerImpl returns the bank message server for k.
func NewMsgServerImpl(k *Keeper) banktypes.MsgServer {
	return msgServer{MsgServer: bankkeeper.NewMsgServerImpl(k.BaseKeeper), k: k}
}

// Send is the cosmos-sdk MsgSend handler.
func (m msgServer) Send(goCtx context.Context, msg *banktypes.MsgSend) (*banktypes.MsgSendResponse, error) {
	from, err := m.k.ak.AddressCodec().StringToBytes(msg.FromAddress)
	if err != nil {
		return nil, sdkerrors.ErrInvalidAddress.Wrapf("invalid from address: %s", err)
	}
	to, err := m.k.ak.AddressCodec().StringToBytes(msg.ToAddress)
	if err != nil {
		return nil, sdkerrors.ErrInvalidAddress.Wrapf("invalid to address: %s", err)
	}

	if !msg.Amount.IsValid() {
		return nil, errorsmod.Wrap(sdkerrors.ErrInvalidCoins, msg.Amount.String())
	}

	if !msg.Amount.IsAllPositive() {
		return nil, errorsmod.Wrap(sdkerrors.ErrInvalidCoins, msg.Amount.String())
	}

	ctx := sdk.UnwrapSDKContext(goCtx)
	if err := m.k.IsSendEnabledCoins(ctx, msg.Amount...); err != nil {
		return nil, err
	}

	if m.k.BlockedAddr(to) {
		return nil, errorsmod.Wrapf(sdkerrors.ErrUnauthorized, "%s is not allowed to receive funds", msg.ToAddress)
	}

	if err := m.k.SendCoins(ctx, from, to, msg.Amount); err != nil {
		return nil, err
	}

	defer func() {
		for _, a := range msg.Amount {
			if a.Amount.IsInt64() {
				telemetry.SetGaugeWithLabels(
					[]string{"tx", "msg", "send"},
					float32(a.Amount.Int64()),
					[]metrics.Label{telemetry.NewLabel("denom", a.Denom)},
				)
			}
		}
	}()

	return &banktypes.MsgSendResponse{}, nil
}

// MultiSend is the cosmos-sdk MsgMultiSend handler.
func (m msgServer) MultiSend(goCtx context.Context, msg *banktypes.MsgMultiSend) (*banktypes.MsgMultiSendResponse, error) {
	if len(msg.Inputs) == 0 {
		return nil, banktypes.ErrNoInputs
	}

	if len(msg.Inputs) != 1 {
		return nil, banktypes.ErrMultipleSenders
	}

	if len(msg.Outputs) == 0 {
		return nil, banktypes.ErrNoOutputs
	}

	if err := banktypes.ValidateInputOutputs(msg.Inputs[0], msg.Outputs); err != nil {
		return nil, err
	}

	ctx := sdk.UnwrapSDKContext(goCtx)

	// Input and output totals have already been checked.
	for _, in := range msg.Inputs {
		if err := m.k.IsSendEnabledCoins(ctx, in.Coins...); err != nil {
			return nil, err
		}
	}

	for _, out := range msg.Outputs {
		accAddr, err := m.k.ak.AddressCodec().StringToBytes(out.Address)
		if err != nil {
			return nil, err
		}

		if m.k.BlockedAddr(accAddr) {
			return nil, errorsmod.Wrapf(sdkerrors.ErrUnauthorized, "%s is not allowed to receive funds", out.Address)
		}
	}

	if err := m.k.inputOutputCoinsPrevalidated(ctx, msg.Inputs[0], msg.Outputs); err != nil {
		return nil, err
	}

	return &banktypes.MsgMultiSendResponse{}, nil
}
