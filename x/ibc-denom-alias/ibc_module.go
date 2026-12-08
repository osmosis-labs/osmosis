// Package ibcdenomalias provides stateless IBC transfer middleware that aliases a retired native
// denom to a replacement denom on packet receive, acknowledgement, and timeout, while rejecting
// new outbound transfers of the retired denom.
//
// It is used after the Osmosis v33 upgrade converts IBC transfer escrow balances from native WBTC
// to allBTC so that WBTC vouchers returning from counterparty chains (and pre-upgrade outbound
// WBTC transfers that fail or time out) settle in allBTC, and no new WBTC can be escrowed.
package ibcdenomalias

import (
	"encoding/json"

	errorsmod "cosmossdk.io/errors"
	sdk "github.com/cosmos/cosmos-sdk/types"
	capabilitytypes "github.com/cosmos/ibc-go/modules/capability/types"
	transfertypes "github.com/cosmos/ibc-go/v8/modules/apps/transfer/types"
	channeltypes "github.com/cosmos/ibc-go/v8/modules/core/04-channel/types"
	porttypes "github.com/cosmos/ibc-go/v8/modules/core/05-port/types"
	ibcexported "github.com/cosmos/ibc-go/v8/modules/core/exported"

	"github.com/osmosis-labs/osmosis/osmoutils"
)

var _ porttypes.IBCModule = (*IBCModule)(nil)

// EscrowKeeper reads the transfer module's accounted total escrow for a denom.
type EscrowKeeper interface {
	GetTotalEscrowForDenom(ctx sdk.Context, denom string) sdk.Coin
}

// IBCModule wraps the IBC transfer stack as its outermost receive layer. When the alias is active,
// it rewrites packet data denoms from fromDenom to toDenom before passing the packet down to
// ibc-hooks, ibc-rate-limit, packet-forward, and transfer.
//
// The alias is active when both hold:
//   - ctx.ChainID() equals chainID ("osmosis-1" in app wiring), and
//   - transferKeeper.GetTotalEscrowForDenom(ctx, fromDenom) is zero.
//
// The zero-escrow check is the correctness condition, not an optimization: aliasing returning
// vouchers and outbound refunds is safe precisely when no escrowed fromDenom is accounted, because
// then every outstanding voucher of fromDenom on counterparty chains is backed by toDenom in its
// channel escrow. It holds after a successful v33 escrow conversion. If the conversion was skipped
// it is false, and packet handling behaves as before the upgrade, until every voucher has returned
// and the total has drained to zero, at which point no voucher is left for the alias to act on.
//
// A returning voucher that carries a packet-forward memo is refused with an error acknowledgement
// instead of being aliased. Packet-forward keeps the packet data it is given and uses it when it
// writes the acknowledgement later, so an aliased packet would be acknowledged with data that does
// not match the commitment on the sending chain, and relayers could not deliver the acknowledgement.
// The sender is refunded on its own chain and can return the voucher without the memo.
//
// This predicate relies on ICS4Wrapper.SendPacket rejecting outbound transfers of fromDenom
// unconditionally on chainID: because new sends are blocked before committing, transfer's
// escrowToken can never raise TotalEscrowForDenom(fromDenom) above zero once the escrows have been
// converted, keeping the alias permanently active.
type IBCModule struct {
	app            porttypes.IBCModule
	transferKeeper EscrowKeeper
	chainID        string
	fromDenom      string
	toDenom        string
}

// NewIBCModule returns an IBCModule wrapping app that aliases fromDenom to toDenom on chainID.
func NewIBCModule(
	app porttypes.IBCModule,
	transferKeeper EscrowKeeper,
	chainID, fromDenom, toDenom string,
) *IBCModule {
	if app == nil {
		panic("ibc-denom-alias: app cannot be nil")
	}
	if transferKeeper == nil {
		panic("ibc-denom-alias: transferKeeper cannot be nil")
	}
	validateAliasConfig(chainID, fromDenom, toDenom)
	return &IBCModule{
		app:            app,
		transferKeeper: transferKeeper,
		chainID:        chainID,
		fromDenom:      fromDenom,
		toDenom:        toDenom,
	}
}

// SetChainID updates the chain ID on which this middleware is active. Intended for tests using
// generated ibctesting chain IDs.
func (im *IBCModule) SetChainID(chainID string) {
	if chainID == "" {
		panic("ibc-denom-alias: chainID cannot be empty")
	}
	im.chainID = chainID
}

// OnChanOpenInit passes straight through to the wrapped IBCModule.
func (im *IBCModule) OnChanOpenInit(
	ctx sdk.Context,
	order channeltypes.Order,
	connectionHops []string,
	portID string,
	channelID string,
	channelCap *capabilitytypes.Capability,
	counterparty channeltypes.Counterparty,
	version string,
) (string, error) {
	return im.app.OnChanOpenInit(ctx, order, connectionHops, portID, channelID, channelCap, counterparty, version)
}

// OnChanOpenTry passes straight through to the wrapped IBCModule.
func (im *IBCModule) OnChanOpenTry(
	ctx sdk.Context,
	order channeltypes.Order,
	connectionHops []string,
	portID, channelID string,
	channelCap *capabilitytypes.Capability,
	counterparty channeltypes.Counterparty,
	counterpartyVersion string,
) (string, error) {
	return im.app.OnChanOpenTry(ctx, order, connectionHops, portID, channelID, channelCap, counterparty, counterpartyVersion)
}

// OnChanOpenAck passes straight through to the wrapped IBCModule.
func (im *IBCModule) OnChanOpenAck(
	ctx sdk.Context,
	portID, channelID string,
	counterpartyChannelID string,
	counterpartyVersion string,
) error {
	return im.app.OnChanOpenAck(ctx, portID, channelID, counterpartyChannelID, counterpartyVersion)
}

// OnChanOpenConfirm passes straight through to the wrapped IBCModule.
func (im *IBCModule) OnChanOpenConfirm(ctx sdk.Context, portID, channelID string) error {
	return im.app.OnChanOpenConfirm(ctx, portID, channelID)
}

// OnChanCloseInit passes straight through to the wrapped IBCModule.
func (im *IBCModule) OnChanCloseInit(ctx sdk.Context, portID, channelID string) error {
	return im.app.OnChanCloseInit(ctx, portID, channelID)
}

// OnChanCloseConfirm passes straight through to the wrapped IBCModule.
func (im *IBCModule) OnChanCloseConfirm(ctx sdk.Context, portID, channelID string) error {
	return im.app.OnChanCloseConfirm(ctx, portID, channelID)
}

// OnRecvPacket rewrites returning vouchers whose denom equals exactly
// GetDenomPrefix(packet.SourcePort, packet.SourceChannel) + fromDenom to use toDenom when the
// alias is active, and refuses those that carry a packet-forward memo (see IBCModule). Non-matching
// packets (including multi-hop denoms and undecodable payloads) pass through untouched.
func (im *IBCModule) OnRecvPacket(
	ctx sdk.Context,
	packet channeltypes.Packet,
	relayer sdk.AccAddress,
) ibcexported.Acknowledgement {
	var data transfertypes.FungibleTokenPacketData
	if err := transfertypes.ModuleCdc.UnmarshalJSON(packet.GetData(), &data); err != nil {
		return im.app.OnRecvPacket(ctx, packet, relayer)
	}

	prefix := transfertypes.GetDenomPrefix(packet.SourcePort, packet.SourceChannel)
	if data.Denom == prefix+im.fromDenom && im.isActive(ctx) {
		if hasForwardMemo(data.Memo) {
			return osmoutils.NewEmitErrorAcknowledgement(ctx, errorsmod.Wrapf(
				ErrForwardDisabled,
				"%s is paid out as %s and cannot be forwarded; send it without a forward memo",
				im.fromDenom, im.toDenom,
			))
		}
		data.Denom = prefix + im.toDenom
		packet.Data = data.GetBytes()
	}

	return im.app.OnRecvPacket(ctx, packet, relayer)
}

// OnAcknowledgementPacket rewrites outbound packets whose denom equals exactly fromDenom to
// toDenom when the alias is active, so an error acknowledgement for a transfer that was in flight
// at upgrade time refunds toDenom from the converted escrow.
func (im *IBCModule) OnAcknowledgementPacket(
	ctx sdk.Context,
	packet channeltypes.Packet,
	acknowledgement []byte,
	relayer sdk.AccAddress,
) error {
	packet = im.rewriteOutboundDenom(ctx, packet)
	return im.app.OnAcknowledgementPacket(ctx, packet, acknowledgement, relayer)
}

// OnTimeoutPacket rewrites outbound packets whose denom equals exactly fromDenom to toDenom when
// the alias is active, so a pre-upgrade transfer that times out refunds toDenom from the converted
// escrow.
func (im *IBCModule) OnTimeoutPacket(
	ctx sdk.Context,
	packet channeltypes.Packet,
	relayer sdk.AccAddress,
) error {
	packet = im.rewriteOutboundDenom(ctx, packet)
	return im.app.OnTimeoutPacket(ctx, packet, relayer)
}

// rewriteOutboundDenom replaces data.Denom with toDenom when it equals fromDenom exactly and the
// alias is active. The escrow store is read only after the denom matches.
func (im *IBCModule) rewriteOutboundDenom(ctx sdk.Context, packet channeltypes.Packet) channeltypes.Packet {
	var data transfertypes.FungibleTokenPacketData
	if err := transfertypes.ModuleCdc.UnmarshalJSON(packet.GetData(), &data); err != nil {
		return packet
	}
	if data.Denom != im.fromDenom || !im.isActive(ctx) {
		return packet
	}
	data.Denom = im.toDenom
	packet.Data = data.GetBytes()
	return packet
}

// isActive reports whether the receive/ack/timeout alias is active on ctx.
func (im *IBCModule) isActive(ctx sdk.Context) bool {
	return ctx.ChainID() == im.chainID && im.transferKeeper.GetTotalEscrowForDenom(ctx, im.fromDenom).IsZero()
}

// hasForwardMemo reports whether memo makes packet-forward handle the packet. It applies the same
// test as packet-forward's OnRecvPacket: the memo is a JSON object with a non-null "forward" key.
func hasForwardMemo(memo string) bool {
	fields := make(map[string]any)
	if err := json.Unmarshal([]byte(memo), &fields); err != nil {
		return false
	}
	return fields["forward"] != nil
}

func validateAliasConfig(chainID, fromDenom, toDenom string) {
	if chainID == "" {
		panic("ibc-denom-alias: chainID cannot be empty")
	}
	if fromDenom == "" || toDenom == "" {
		panic("ibc-denom-alias: fromDenom and toDenom must be non-empty")
	}
	if fromDenom == toDenom {
		panic("ibc-denom-alias: fromDenom and toDenom must differ")
	}
}
