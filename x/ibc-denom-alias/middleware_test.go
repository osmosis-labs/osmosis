package ibcdenomalias_test

import (
	"testing"

	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/stretchr/testify/require"

	"cosmossdk.io/log"
	sdk "github.com/cosmos/cosmos-sdk/types"
	capabilitytypes "github.com/cosmos/ibc-go/modules/capability/types"
	transfertypes "github.com/cosmos/ibc-go/v8/modules/apps/transfer/types"
	clienttypes "github.com/cosmos/ibc-go/v8/modules/core/02-client/types"
	channeltypes "github.com/cosmos/ibc-go/v8/modules/core/04-channel/types"
	porttypes "github.com/cosmos/ibc-go/v8/modules/core/05-port/types"
	ibcexported "github.com/cosmos/ibc-go/v8/modules/core/exported"

	"github.com/osmosis-labs/osmosis/osmomath"
	ibcdenomalias "github.com/osmosis-labs/osmosis/v32/x/ibc-denom-alias"
)

const (
	testChainID   = "osmosis-1"
	testFromDenom = "factory/osmo1issuer/wbtc"
	testToDenom   = "factory/osmo1transmuter/alloyed/allBTC"
)

type mockEscrowKeeper struct {
	totals map[string]osmomath.Int
	calls  int
}

func (m *mockEscrowKeeper) GetTotalEscrowForDenom(_ sdk.Context, denom string) sdk.Coin {
	m.calls++
	if amt, ok := m.totals[denom]; ok {
		return sdk.NewCoin(denom, amt)
	}
	return sdk.NewCoin(denom, osmomath.ZeroInt())
}

type mockIBCModule struct {
	lastRecvPacket    channeltypes.Packet
	lastAckPacket     channeltypes.Packet
	lastTimeoutPacket channeltypes.Packet
	handshakeCalls    []string
}

func (m *mockIBCModule) OnChanOpenInit(_ sdk.Context, _ channeltypes.Order, _ []string, _, _ string, _ *capabilitytypes.Capability, _ channeltypes.Counterparty, version string) (string, error) {
	m.handshakeCalls = append(m.handshakeCalls, "OnChanOpenInit")
	return version, nil
}

func (m *mockIBCModule) OnChanOpenTry(_ sdk.Context, _ channeltypes.Order, _ []string, _, _ string, _ *capabilitytypes.Capability, _ channeltypes.Counterparty, version string) (string, error) {
	m.handshakeCalls = append(m.handshakeCalls, "OnChanOpenTry")
	return version, nil
}

func (m *mockIBCModule) OnChanOpenAck(_ sdk.Context, _, _, _, _ string) error {
	m.handshakeCalls = append(m.handshakeCalls, "OnChanOpenAck")
	return nil
}

func (m *mockIBCModule) OnChanOpenConfirm(_ sdk.Context, _, _ string) error {
	m.handshakeCalls = append(m.handshakeCalls, "OnChanOpenConfirm")
	return nil
}

func (m *mockIBCModule) OnChanCloseInit(_ sdk.Context, _, _ string) error {
	m.handshakeCalls = append(m.handshakeCalls, "OnChanCloseInit")
	return nil
}

func (m *mockIBCModule) OnChanCloseConfirm(_ sdk.Context, _, _ string) error {
	m.handshakeCalls = append(m.handshakeCalls, "OnChanCloseConfirm")
	return nil
}

func (m *mockIBCModule) OnRecvPacket(_ sdk.Context, packet channeltypes.Packet, _ sdk.AccAddress) ibcexported.Acknowledgement {
	m.lastRecvPacket = packet
	return channeltypes.NewResultAcknowledgement([]byte{1})
}

func (m *mockIBCModule) OnAcknowledgementPacket(_ sdk.Context, packet channeltypes.Packet, _ []byte, _ sdk.AccAddress) error {
	m.lastAckPacket = packet
	return nil
}

func (m *mockIBCModule) OnTimeoutPacket(_ sdk.Context, packet channeltypes.Packet, _ sdk.AccAddress) error {
	m.lastTimeoutPacket = packet
	return nil
}

var _ porttypes.IBCModule = (*mockIBCModule)(nil)

type mockICS4Wrapper struct {
	sendCalled bool
	ackCalled  bool
	verCalled  bool
	lastData   []byte
}

func (m *mockICS4Wrapper) SendPacket(_ sdk.Context, _ *capabilitytypes.Capability, _, _ string, _ clienttypes.Height, _ uint64, data []byte) (uint64, error) {
	m.sendCalled = true
	m.lastData = data
	return 42, nil
}

func (m *mockICS4Wrapper) WriteAcknowledgement(_ sdk.Context, _ *capabilitytypes.Capability, _ ibcexported.PacketI, _ ibcexported.Acknowledgement) error {
	m.ackCalled = true
	return nil
}

func (m *mockICS4Wrapper) GetAppVersion(_ sdk.Context, _, _ string) (string, bool) {
	m.verCalled = true
	return transfertypes.Version, true
}

var _ porttypes.ICS4Wrapper = (*mockICS4Wrapper)(nil)

func newTestCtx(chainID string) sdk.Context {
	return sdk.NewContext(nil, cmtproto.Header{ChainID: chainID}, false, log.NewNopLogger())
}

func packetDataBytes(denom string) []byte {
	return transfertypes.NewFungibleTokenPacketData(denom, "12345", "cosmos1sender", "osmo1receiver", `{"note":"keep"}`).GetBytes()
}

func TestOnRecvPacket(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		chainID        string
		escrowTotal    int64
		srcPort        string
		srcChannel     string
		data           []byte
		expDenom       string
		expRawData     []byte
		expEscrowCalls int
	}{
		{
			name:           "matching returning voucher is aliased",
			chainID:        testChainID,
			escrowTotal:    0,
			srcPort:        transfertypes.PortID,
			srcChannel:     "channel-141",
			data:           packetDataBytes("transfer/channel-141/" + testFromDenom),
			expDenom:       "transfer/channel-141/" + testToDenom,
			expEscrowCalls: 1,
		},
		{
			name:           "other channel prefix passes through without escrow read",
			chainID:        testChainID,
			escrowTotal:    0,
			srcPort:        transfertypes.PortID,
			srcChannel:     "channel-141",
			data:           packetDataBytes("transfer/channel-99/" + testFromDenom),
			expDenom:       "transfer/channel-99/" + testFromDenom,
			expEscrowCalls: 0,
		},
		{
			name:           "other port prefix passes through without escrow read",
			chainID:        testChainID,
			escrowTotal:    0,
			srcPort:        transfertypes.PortID,
			srcChannel:     "channel-141",
			data:           packetDataBytes("custom/channel-141/" + testFromDenom),
			expDenom:       "custom/channel-141/" + testFromDenom,
			expEscrowCalls: 0,
		},
		{
			name:           "multi-hop denom passes through without escrow read",
			chainID:        testChainID,
			escrowTotal:    0,
			srcPort:        transfertypes.PortID,
			srcChannel:     "channel-141",
			data:           packetDataBytes("transfer/channel-141/transfer/channel-5/" + testFromDenom),
			expDenom:       "transfer/channel-141/transfer/channel-5/" + testFromDenom,
			expEscrowCalls: 0,
		},
		{
			name:           "bare native denom passes through without escrow read",
			chainID:        testChainID,
			escrowTotal:    0,
			srcPort:        transfertypes.PortID,
			srcChannel:     "channel-141",
			data:           packetDataBytes(testFromDenom),
			expDenom:       testFromDenom,
			expEscrowCalls: 0,
		},
		{
			name:           "other denom passes through without escrow read",
			chainID:        testChainID,
			escrowTotal:    0,
			srcPort:        transfertypes.PortID,
			srcChannel:     "channel-141",
			data:           packetDataBytes("transfer/channel-141/uosmo"),
			expDenom:       "transfer/channel-141/uosmo",
			expEscrowCalls: 0,
		},
		{
			name:           "undecodable data passes through untouched",
			chainID:        testChainID,
			escrowTotal:    0,
			srcPort:        transfertypes.PortID,
			srcChannel:     "channel-141",
			data:           []byte("{not-valid-json"),
			expRawData:     []byte("{not-valid-json"),
			expEscrowCalls: 0,
		},
		{
			name:           "wrong chain ID passes through without escrow read",
			chainID:        "osmo-test-5",
			escrowTotal:    0,
			srcPort:        transfertypes.PortID,
			srcChannel:     "channel-141",
			data:           packetDataBytes("transfer/channel-141/" + testFromDenom),
			expDenom:       "transfer/channel-141/" + testFromDenom,
			expEscrowCalls: 0,
		},
		{
			name:           "non-zero WBTC escrow total keeps alias inactive",
			chainID:        testChainID,
			escrowTotal:    1,
			srcPort:        transfertypes.PortID,
			srcChannel:     "channel-141",
			data:           packetDataBytes("transfer/channel-141/" + testFromDenom),
			expDenom:       "transfer/channel-141/" + testFromDenom,
			expEscrowCalls: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			inner := &mockIBCModule{}
			escrow := &mockEscrowKeeper{totals: map[string]osmomath.Int{testFromDenom: osmomath.NewInt(tc.escrowTotal)}}
			mw := ibcdenomalias.NewIBCModule(inner, escrow, testChainID, testFromDenom, testToDenom)

			pkt := channeltypes.Packet{
				Sequence:           1,
				SourcePort:         tc.srcPort,
				SourceChannel:      tc.srcChannel,
				DestinationPort:    transfertypes.PortID,
				DestinationChannel: "channel-0",
				Data:               tc.data,
			}

			ack := mw.OnRecvPacket(newTestCtx(tc.chainID), pkt, nil)
			require.True(t, ack.Success())
			require.Equal(t, tc.expEscrowCalls, escrow.calls)

			if tc.expRawData != nil {
				require.Equal(t, tc.expRawData, inner.lastRecvPacket.Data)
				return
			}
			var got transfertypes.FungibleTokenPacketData
			require.NoError(t, transfertypes.ModuleCdc.UnmarshalJSON(inner.lastRecvPacket.Data, &got))
			require.Equal(t, tc.expDenom, got.Denom)
			require.Equal(t, "12345", got.Amount)
			require.Equal(t, "cosmos1sender", got.Sender)
			require.Equal(t, "osmo1receiver", got.Receiver)
			require.Equal(t, `{"note":"keep"}`, got.Memo)
		})
	}
}

// TestOnRecvPacketForwardMemo checks that a returning voucher of the retired denom with a
// packet-forward memo is refused when the alias is active, and that nothing else is refused.
func TestOnRecvPacketForwardMemo(t *testing.T) {
	t.Parallel()

	const (
		forwardMemo = `{"forward":{"receiver":"cosmos1next","port":"transfer","channel":"channel-7"}}`
		returning   = "transfer/channel-141/" + testFromDenom
		aliased     = "transfer/channel-141/" + testToDenom
	)

	tests := []struct {
		name        string
		chainID     string
		escrowTotal int64
		denom       string
		memo        string
		expRefused  bool
		expDenom    string
	}{
		{name: "forward memo on aliased voucher is refused", chainID: testChainID, denom: returning, memo: forwardMemo, expRefused: true},
		{name: "forward memo with other keys is refused", chainID: testChainID, denom: returning, memo: `{"wasm":{},"forward":{"receiver":"x"}}`, expRefused: true},
		{name: "null forward key is aliased", chainID: testChainID, denom: returning, memo: `{"forward":null}`, expDenom: aliased},
		{name: "wasm memo is aliased", chainID: testChainID, denom: returning, memo: `{"wasm":{"contract":"osmo1c","msg":{}}}`, expDenom: aliased},
		{name: "plain text memo is aliased", chainID: testChainID, denom: returning, memo: "forward", expDenom: aliased},
		{name: "empty memo is aliased", chainID: testChainID, denom: returning, memo: "", expDenom: aliased},
		{name: "forward memo on other denom passes through", chainID: testChainID, denom: "transfer/channel-141/uosmo", memo: forwardMemo, expDenom: "transfer/channel-141/uosmo"},
		{name: "forward memo passes through while alias is inactive", chainID: testChainID, escrowTotal: 1, denom: returning, memo: forwardMemo, expDenom: returning},
		{name: "forward memo passes through on another chain", chainID: "osmo-test-5", denom: returning, memo: forwardMemo, expDenom: returning},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			inner := &mockIBCModule{}
			escrow := &mockEscrowKeeper{totals: map[string]osmomath.Int{testFromDenom: osmomath.NewInt(tc.escrowTotal)}}
			mw := ibcdenomalias.NewIBCModule(inner, escrow, testChainID, testFromDenom, testToDenom)

			pkt := channeltypes.Packet{
				Sequence:           1,
				SourcePort:         transfertypes.PortID,
				SourceChannel:      "channel-141",
				DestinationPort:    transfertypes.PortID,
				DestinationChannel: "channel-0",
				Data:               transfertypes.NewFungibleTokenPacketData(tc.denom, "12345", "cosmos1sender", "osmo1receiver", tc.memo).GetBytes(),
			}

			ack := mw.OnRecvPacket(newTestCtx(tc.chainID), pkt, nil)
			if tc.expRefused {
				require.False(t, ack.Success())
				require.Nil(t, inner.lastRecvPacket.Data, "a refused packet must not reach the wrapped stack")
				return
			}
			require.True(t, ack.Success())
			var got transfertypes.FungibleTokenPacketData
			require.NoError(t, transfertypes.ModuleCdc.UnmarshalJSON(inner.lastRecvPacket.Data, &got))
			require.Equal(t, tc.expDenom, got.Denom)
			require.Equal(t, tc.memo, got.Memo)
		})
	}
}

func TestOnAcknowledgementAndTimeoutPacket(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		chainID        string
		escrowTotal    int64
		data           []byte
		expDenom       string
		expRawData     []byte
		expEscrowCalls int
	}{
		{
			name:           "matching outbound native denom is aliased",
			chainID:        testChainID,
			escrowTotal:    0,
			data:           packetDataBytes(testFromDenom),
			expDenom:       testToDenom,
			expEscrowCalls: 1,
		},
		{
			name:           "prefixed voucher denom passes through",
			chainID:        testChainID,
			escrowTotal:    0,
			data:           packetDataBytes("transfer/channel-0/" + testFromDenom),
			expDenom:       "transfer/channel-0/" + testFromDenom,
			expEscrowCalls: 0,
		},
		{
			name:           "other denom passes through",
			chainID:        testChainID,
			escrowTotal:    0,
			data:           packetDataBytes("uosmo"),
			expDenom:       "uosmo",
			expEscrowCalls: 0,
		},
		{
			name:           "undecodable data passes through untouched",
			chainID:        testChainID,
			escrowTotal:    0,
			data:           []byte("not-json"),
			expRawData:     []byte("not-json"),
			expEscrowCalls: 0,
		},
		{
			name:           "wrong chain ID passes through",
			chainID:        "osmo-test-5",
			escrowTotal:    0,
			data:           packetDataBytes(testFromDenom),
			expDenom:       testFromDenom,
			expEscrowCalls: 0,
		},
		{
			name:           "non-zero WBTC escrow total keeps alias inactive",
			chainID:        testChainID,
			escrowTotal:    500,
			data:           packetDataBytes(testFromDenom),
			expDenom:       testFromDenom,
			expEscrowCalls: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			pkt := channeltypes.Packet{
				Sequence:           7,
				SourcePort:         transfertypes.PortID,
				SourceChannel:      "channel-0",
				DestinationPort:    transfertypes.PortID,
				DestinationChannel: "channel-141",
				Data:               tc.data,
			}

			// OnAcknowledgementPacket
			innerAck := &mockIBCModule{}
			escrowAck := &mockEscrowKeeper{totals: map[string]osmomath.Int{testFromDenom: osmomath.NewInt(tc.escrowTotal)}}
			mwAck := ibcdenomalias.NewIBCModule(innerAck, escrowAck, testChainID, testFromDenom, testToDenom)

			require.NoError(t, mwAck.OnAcknowledgementPacket(newTestCtx(tc.chainID), pkt, []byte(`{"error":"failed"}`), nil))
			require.Equal(t, tc.expEscrowCalls, escrowAck.calls)

			// OnTimeoutPacket
			innerTimeout := &mockIBCModule{}
			escrowTimeout := &mockEscrowKeeper{totals: map[string]osmomath.Int{testFromDenom: osmomath.NewInt(tc.escrowTotal)}}
			mwTimeout := ibcdenomalias.NewIBCModule(innerTimeout, escrowTimeout, testChainID, testFromDenom, testToDenom)

			require.NoError(t, mwTimeout.OnTimeoutPacket(newTestCtx(tc.chainID), pkt, nil))
			require.Equal(t, tc.expEscrowCalls, escrowTimeout.calls)

			for _, gotPkt := range []channeltypes.Packet{innerAck.lastAckPacket, innerTimeout.lastTimeoutPacket} {
				if tc.expRawData != nil {
					require.Equal(t, tc.expRawData, gotPkt.Data)
					continue
				}
				var got transfertypes.FungibleTokenPacketData
				require.NoError(t, transfertypes.ModuleCdc.UnmarshalJSON(gotPkt.Data, &got))
				require.Equal(t, tc.expDenom, got.Denom)
				require.Equal(t, "12345", got.Amount)
				require.Equal(t, "cosmos1sender", got.Sender)
				require.Equal(t, "osmo1receiver", got.Receiver)
				require.Equal(t, `{"note":"keep"}`, got.Memo)
			}
		})
	}
}

func TestICS4WrapperSendPacket(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		chainID    string
		sourcePort string
		data       []byte
		expReject  bool
	}{
		{
			name:       "native WBTC on transfer port and matching chain ID is rejected",
			chainID:    testChainID,
			sourcePort: transfertypes.PortID,
			data:       packetDataBytes(testFromDenom),
			expReject:  true,
		},
		{
			name:       "native WBTC on different chain ID passes through",
			chainID:    "osmo-test-5",
			sourcePort: transfertypes.PortID,
			data:       packetDataBytes(testFromDenom),
			expReject:  false,
		},
		{
			name:       "native WBTC on non-transfer port passes through",
			chainID:    testChainID,
			sourcePort: "icahost",
			data:       packetDataBytes(testFromDenom),
			expReject:  false,
		},
		{
			name:       "allBTC on transfer port passes through",
			chainID:    testChainID,
			sourcePort: transfertypes.PortID,
			data:       packetDataBytes(testToDenom),
			expReject:  false,
		},
		{
			name:       "other denom passes through",
			chainID:    testChainID,
			sourcePort: transfertypes.PortID,
			data:       packetDataBytes("uosmo"),
			expReject:  false,
		},
		{
			name:       "prefixed voucher denom passes through",
			chainID:    testChainID,
			sourcePort: transfertypes.PortID,
			data:       packetDataBytes("transfer/channel-0/" + testFromDenom),
			expReject:  false,
		},
		{
			name:       "undecodable packet data passes through",
			chainID:    testChainID,
			sourcePort: transfertypes.PortID,
			data:       []byte("{bad-json"),
			expReject:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			inner := &mockICS4Wrapper{}
			w := ibcdenomalias.NewICS4Wrapper(inner, testChainID, testFromDenom, testToDenom)

			seq, err := w.SendPacket(newTestCtx(tc.chainID), nil, tc.sourcePort, "channel-0", clienttypes.Height{}, 0, tc.data)
			if tc.expReject {
				require.ErrorIs(t, err, ibcdenomalias.ErrOutboundTransferDisabled)
				require.ErrorContains(t, err, "native WBTC")
				require.ErrorContains(t, err, "allBTC")
				require.Zero(t, seq)
				require.False(t, inner.sendCalled)
			} else {
				require.NoError(t, err)
				require.Equal(t, uint64(42), seq)
				require.True(t, inner.sendCalled)
				require.Equal(t, tc.data, inner.lastData)
			}
		})
	}
}

func TestPassThroughCallbacksAndSetChainID(t *testing.T) {
	t.Parallel()

	inner := &mockIBCModule{}
	escrow := &mockEscrowKeeper{totals: map[string]osmomath.Int{}}
	mw := ibcdenomalias.NewIBCModule(inner, escrow, testChainID, testFromDenom, testToDenom)
	ctx := newTestCtx("testchain1-1")

	ver, err := mw.OnChanOpenInit(ctx, channeltypes.UNORDERED, nil, transfertypes.PortID, "channel-0", nil, channeltypes.Counterparty{}, transfertypes.Version)
	require.NoError(t, err)
	require.Equal(t, transfertypes.Version, ver)

	ver, err = mw.OnChanOpenTry(ctx, channeltypes.UNORDERED, nil, transfertypes.PortID, "channel-0", nil, channeltypes.Counterparty{}, transfertypes.Version)
	require.NoError(t, err)
	require.Equal(t, transfertypes.Version, ver)

	require.NoError(t, mw.OnChanOpenAck(ctx, transfertypes.PortID, "channel-0", "channel-1", transfertypes.Version))
	require.NoError(t, mw.OnChanOpenConfirm(ctx, transfertypes.PortID, "channel-0"))
	require.NoError(t, mw.OnChanCloseInit(ctx, transfertypes.PortID, "channel-0"))
	require.NoError(t, mw.OnChanCloseConfirm(ctx, transfertypes.PortID, "channel-0"))
	require.Equal(t, []string{
		"OnChanOpenInit",
		"OnChanOpenTry",
		"OnChanOpenAck",
		"OnChanOpenConfirm",
		"OnChanCloseInit",
		"OnChanCloseConfirm",
	}, inner.handshakeCalls)

	// Enabling on the test chain ID via SetChainID activates aliasing on that chain.
	mw.SetChainID("testchain1-1")
	pkt := channeltypes.Packet{
		SourcePort:    transfertypes.PortID,
		SourceChannel: "channel-141",
		Data:          packetDataBytes("transfer/channel-141/" + testFromDenom),
	}
	require.True(t, mw.OnRecvPacket(ctx, pkt, nil).Success())
	var got transfertypes.FungibleTokenPacketData
	require.NoError(t, transfertypes.ModuleCdc.UnmarshalJSON(inner.lastRecvPacket.Data, &got))
	require.Equal(t, "transfer/channel-141/"+testToDenom, got.Denom)

	// ICS4Wrapper pass-throughs and SetChainID.
	innerICS4 := &mockICS4Wrapper{}
	w := ibcdenomalias.NewICS4Wrapper(innerICS4, testChainID, testFromDenom, testToDenom)
	require.NoError(t, w.WriteAcknowledgement(ctx, nil, pkt, channeltypes.NewResultAcknowledgement([]byte{1})))
	require.True(t, innerICS4.ackCalled)
	gotVer, ok := w.GetAppVersion(ctx, transfertypes.PortID, "channel-0")
	require.True(t, ok)
	require.Equal(t, transfertypes.Version, gotVer)
	require.True(t, innerICS4.verCalled)

	w.SetChainID("testchain1-1")
	_, err = w.SendPacket(ctx, nil, transfertypes.PortID, "channel-0", clienttypes.Height{}, 0, packetDataBytes(testFromDenom))
	require.ErrorIs(t, err, ibcdenomalias.ErrOutboundTransferDisabled)
}
