package keeper

import (
	"testing"

	storetypes "cosmossdk.io/store/types"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	channeltypes "github.com/cosmos/ibc-go/v8/modules/core/04-channel/types"
)

// Packets received on different local channels keep separate ack actors, even when their
// counterparty channel id and sequence are the same.
func TestPacketAckActorKeyedByLocalChannel(t *testing.T) {
	key := storetypes.NewKVStoreKey("ibchooks")
	ctx := testutil.DefaultContext(key, storetypes.NewTransientStoreKey("transient"))
	k := Keeper{storeKey: key}

	newPacket := func(destChannel string) channeltypes.Packet {
		return channeltypes.Packet{
			Sequence:           7,
			SourcePort:         "transfer",
			SourceChannel:      "channel-0",
			DestinationPort:    "transfer",
			DestinationChannel: destChannel,
		}
	}
	packetA, packetB := newPacket("channel-1"), newPacket("channel-2")
	contractA := sdk.AccAddress([]byte("contract-a__________")).String()
	contractB := sdk.AccAddress([]byte("contract-b__________")).String()

	k.StorePacketAckActor(ctx, packetA, contractA)
	k.StorePacketAckActor(ctx, packetB, contractB)

	for _, tc := range []struct {
		packet   channeltypes.Packet
		contract string
	}{{packetA, contractA}, {packetB, contractB}} {
		wantHash, err := hashPacket(tc.packet)
		if err != nil {
			t.Fatal(err)
		}
		gotContract, gotHash := k.GetPacketAckActor(ctx, tc.packet.DestinationChannel, 7)
		if gotContract != tc.contract || gotHash != wantHash {
			t.Fatalf("channel %s: got (%s, %s), want (%s, %s)", tc.packet.DestinationChannel, gotContract, gotHash, tc.contract, wantHash)
		}
	}
	if contract, _ := k.GetPacketAckActor(ctx, "channel-0", 7); contract != "" {
		t.Fatalf("actor found under the counterparty channel: %s", contract)
	}
}
