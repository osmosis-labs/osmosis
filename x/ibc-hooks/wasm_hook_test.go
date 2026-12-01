package ibc_hooks

import (
	"errors"
	"testing"

	storetypes "cosmossdk.io/store/types"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	capabilitytypes "github.com/cosmos/ibc-go/modules/capability/types"
	clienttypes "github.com/cosmos/ibc-go/v8/modules/core/02-client/types"
	ibcexported "github.com/cosmos/ibc-go/v8/modules/core/exported"

	"github.com/osmosis-labs/osmosis/x/ibc-hooks/types"
)

// A failed callback keeps none of its writes or events and is charged the full callback gas limit, so it
// only counts as failed when that limit was available; with less transaction gas left, any failure is an
// out of gas for the transaction. The callback never gets more gas than the transaction has left.
func TestRunCallbackIsolatesFailures(t *testing.T) {
	key := storetypes.NewKVStoreKey("test")
	baseCtx := testutil.DefaultContext(key, storetypes.NewTransientStoreKey("transient"))
	writeAndEmit := func(ctx sdk.Context) {
		ctx.KVStore(key).Set([]byte("k"), []byte("v"))
		ctx.EventManager().EmitEvent(sdk.NewEvent("callback"))
	}
	burnGas := func(ctx sdk.Context) error {
		writeAndEmit(ctx)
		ctx.GasMeter().ConsumeGas(types.CallbackGasLimit+1, "loop")
		return nil
	}
	newCtx := func(txGas uint64) sdk.Context {
		return baseCtx.WithGasMeter(storetypes.NewGasMeter(txGas)).WithEventManager(sdk.NewEventManager())
	}
	requireNothingKept := func(t *testing.T, ctx sdk.Context) {
		t.Helper()
		if ctx.KVStore(key).Has([]byte("k")) {
			t.Fatal("failed callback write was kept")
		}
		if len(ctx.EventManager().Events()) != 0 {
			t.Fatal("failed callback event was kept")
		}
	}

	t.Run("error discards writes", func(t *testing.T) {
		ctx := newCtx(10 * types.CallbackGasLimit)
		err := runCallback(ctx, func(ctx sdk.Context) error {
			writeAndEmit(ctx)
			return errors.New("contract error")
		})
		if err == nil {
			t.Fatal("expected error")
		}
		requireNothingKept(t, ctx)
	})

	t.Run("out of callback gas is an error", func(t *testing.T) {
		ctx := newCtx(10 * types.CallbackGasLimit)
		before := ctx.GasMeter().GasConsumed()
		if err := runCallback(ctx, burnGas); err == nil {
			t.Fatal("expected error")
		}
		if used := ctx.GasMeter().GasConsumed() - before; used != types.CallbackGasLimit {
			t.Fatalf("charged %d gas, want %d", used, types.CallbackGasLimit)
		}
		requireNothingKept(t, ctx)
	})

	t.Run("out of transaction gas panics", func(t *testing.T) {
		ctx := newCtx(types.CallbackGasLimit / 2)
		defer func() {
			if _, ok := recover().(storetypes.ErrorOutOfGas); !ok {
				t.Fatal("expected an out of gas panic")
			}
		}()
		_ = runCallback(ctx, burnGas)
	})

	t.Run("failure with less than the limit left panics", func(t *testing.T) {
		ctx := newCtx(types.CallbackGasLimit / 2)
		defer func() {
			if _, ok := recover().(storetypes.ErrorOutOfGas); !ok {
				t.Fatal("expected an out of gas panic")
			}
		}()
		_ = runCallback(ctx, func(ctx sdk.Context) error {
			if ctx.GasMeter().Limit() > types.CallbackGasLimit/2 {
				t.Fatalf("callback gas limit %d is more than the transaction has left", ctx.GasMeter().Limit())
			}
			return errors.New("contract error")
		})
	})

	t.Run("success keeps writes", func(t *testing.T) {
		ctx := newCtx(10 * types.CallbackGasLimit)
		err := runCallback(ctx, func(ctx sdk.Context) error {
			writeAndEmit(ctx)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if !ctx.KVStore(key).Has([]byte("k")) || len(ctx.EventManager().Events()) != 1 {
			t.Fatal("successful callback was not kept")
		}
	})
}

type recordingChannel struct {
	sent []byte
}

func (c *recordingChannel) SendPacket(_ sdk.Context, _ *capabilitytypes.Capability, _ string, _ string, _ clienttypes.Height, _ uint64, data []byte) (uint64, error) {
	c.sent = data
	return 42, nil
}

func (c *recordingChannel) WriteAcknowledgement(sdk.Context, *capabilitytypes.Capability, ibcexported.PacketI, ibcexported.Acknowledgement) error {
	return nil
}

func (c *recordingChannel) GetAppVersion(sdk.Context, string, string) (string, bool) {
	return "", false
}

// Packets on other ports than transfer are sent unchanged, even when they look like ICS-20 JSON with an
// ibc_callback memo.
func TestSendPacketOverrideOnlyTransferPort(t *testing.T) {
	channel := &recordingChannel{}
	ics4 := NewICS4Middleware(channel, WasmHooks{})
	data := []byte(`{"data":"YWJj","memo":"{\"ibc_callback\":\"not-bech32\"}","type":"TYPE_EXECUTE_TX"}`)

	seq, err := WasmHooks{}.SendPacketOverride(ics4, sdk.Context{}, nil, "icacontroller-owner", "channel-0", clienttypes.Height{}, 1, data)
	if err != nil {
		t.Fatal(err)
	}
	if seq != 42 || string(channel.sent) != string(data) {
		t.Fatalf("got seq %d data %s, want 42 and the packet unchanged", seq, channel.sent)
	}
}
