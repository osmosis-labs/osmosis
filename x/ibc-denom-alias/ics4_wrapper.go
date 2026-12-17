package ibcdenomalias

import (
	errorsmod "cosmossdk.io/errors"
	sdk "github.com/cosmos/cosmos-sdk/types"
	capabilitytypes "github.com/cosmos/ibc-go/modules/capability/types"
	transfertypes "github.com/cosmos/ibc-go/v8/modules/apps/transfer/types"
	clienttypes "github.com/cosmos/ibc-go/v8/modules/core/02-client/types"
	porttypes "github.com/cosmos/ibc-go/v8/modules/core/05-port/types"
	ibcexported "github.com/cosmos/ibc-go/v8/modules/core/exported"
)

const codespace = "ibc-denom-alias"

// ErrOutboundTransferDisabled is returned when a caller attempts to send the retired native denom
// over IBC on the configured chain.
var ErrOutboundTransferDisabled = errorsmod.Register(codespace, 1, "outbound IBC transfer disabled")

// ErrForwardDisabled is the error acknowledged for a returning voucher of the retired denom that
// carries a packet-forward memo.
var ErrForwardDisabled = errorsmod.Register(codespace, 2, "packet forwarding disabled for aliased denom")

var _ porttypes.ICS4Wrapper = (*ICS4Wrapper)(nil)

// ICS4Wrapper wraps the IBC channel keeper as the innermost send wrapper so that every ICS-20
// transfer passes through it. On chainID, any outbound transfer on the transfer port whose packet
// denom equals fromDenom exactly is rejected unconditionally.
//
// Rejecting unconditionally (without inspecting TotalEscrowForDenom) is required because ibc-go's
// sendTransfer calls escrowToken before ICS4Wrapper.SendPacket, which has already incremented
// TotalEscrowForDenom(fromDenom) in ctx. It is also safe in both upgrade outcomes:
//   - If the v33 escrow conversion succeeded, returning an error rolls back escrowToken, keeping
//     TotalEscrowForDenom(fromDenom) at zero so the receive/ack/timeout alias stays active.
//   - If the v33 escrow conversion was skipped, escrows still hold fromDenom for returning
//     vouchers while new outbound sends of the retired denom remain blocked.
type ICS4Wrapper struct {
	channel   porttypes.ICS4Wrapper
	chainID   string
	fromDenom string
	toDenom   string
}

// NewICS4Wrapper returns an ICS4Wrapper around channel that rejects outbound transfer packets of
// fromDenom on chainID.
func NewICS4Wrapper(channel porttypes.ICS4Wrapper, chainID, fromDenom, toDenom string) *ICS4Wrapper {
	if channel == nil {
		panic("ibc-denom-alias: channel cannot be nil")
	}
	validateAliasConfig(chainID, fromDenom, toDenom)
	return &ICS4Wrapper{
		channel:   channel,
		chainID:   chainID,
		fromDenom: fromDenom,
		toDenom:   toDenom,
	}
}

// SetChainID updates the chain ID on which outbound sends of fromDenom are rejected. Intended for
// tests using generated ibctesting chain IDs.
func (w *ICS4Wrapper) SetChainID(chainID string) {
	if chainID == "" {
		panic("ibc-denom-alias: chainID cannot be empty")
	}
	w.chainID = chainID
}

// SendPacket rejects outbound ICS-20 transfers of fromDenom on chainID and passes everything else
// through to the wrapped ICS4Wrapper.
func (w *ICS4Wrapper) SendPacket(
	ctx sdk.Context,
	chanCap *capabilitytypes.Capability,
	sourcePort, sourceChannel string,
	timeoutHeight clienttypes.Height,
	timeoutTimestamp uint64,
	data []byte,
) (uint64, error) {
	if sourcePort == transfertypes.PortID && ctx.ChainID() == w.chainID {
		var packetData transfertypes.FungibleTokenPacketData
		if err := transfertypes.ModuleCdc.UnmarshalJSON(data, &packetData); err == nil && packetData.Denom == w.fromDenom {
			return 0, errorsmod.Wrapf(
				ErrOutboundTransferDisabled,
				"native WBTC (%s) can no longer be sent over IBC; convert it to allBTC (%s) instead",
				w.fromDenom, w.toDenom,
			)
		}
	}
	return w.channel.SendPacket(ctx, chanCap, sourcePort, sourceChannel, timeoutHeight, timeoutTimestamp, data)
}

// WriteAcknowledgement passes straight through to the wrapped ICS4Wrapper.
func (w *ICS4Wrapper) WriteAcknowledgement(
	ctx sdk.Context,
	chanCap *capabilitytypes.Capability,
	packet ibcexported.PacketI,
	ack ibcexported.Acknowledgement,
) error {
	return w.channel.WriteAcknowledgement(ctx, chanCap, packet, ack)
}

// GetAppVersion passes straight through to the wrapped ICS4Wrapper.
func (w *ICS4Wrapper) GetAppVersion(ctx sdk.Context, portID, channelID string) (string, bool) {
	return w.channel.GetAppVersion(ctx, portID, channelID)
}
