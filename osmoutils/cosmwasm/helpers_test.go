package cosmwasm_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"cosmossdk.io/log"
	storetypes "cosmossdk.io/store/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/osmosis-labs/osmosis/osmoutils/cosmwasm"
)

var testContractAddress = sdk.AccAddress("contract____________").String()

// recordingContractKeeper is a contract keeper that records the gas limit of the context a sudo call was made
// on and consumes a fixed amount of gas from it.
type recordingContractKeeper struct {
	gasToConsume storetypes.Gas
	seenGasLimit storetypes.Gas
}

func (k *recordingContractKeeper) Instantiate(sdk.Context, uint64, sdk.AccAddress, sdk.AccAddress, []byte, string, sdk.Coins) (sdk.AccAddress, []byte, error) {
	return nil, nil, nil
}

func (k *recordingContractKeeper) Execute(sdk.Context, sdk.AccAddress, sdk.AccAddress, []byte, sdk.Coins) ([]byte, error) {
	return nil, nil
}

func (k *recordingContractKeeper) Sudo(ctx sdk.Context, _ sdk.AccAddress, _ []byte) ([]byte, error) {
	k.seenGasLimit = ctx.GasMeter().Limit()
	ctx.GasMeter().ConsumeGas(k.gasToConsume, "contract call")
	return nil, nil
}

// TestSudoGasLimit tests that a sudo call gets a gas meter limited to what the caller has left, capped at
// DefaultContractCallGasLimit, and that the gas the call consumes is charged to the caller.
func TestSudoGasLimit(t *testing.T) {
	tests := map[string]struct {
		gasMeter             storetypes.GasMeter
		consumedBeforeCall   storetypes.Gas
		gasToConsume         storetypes.Gas
		expectedGasLimit     storetypes.Gas
		expectedErr          bool
		expectedOutOfGas     bool
		expectedConsumedPost storetypes.Gas
	}{
		"limit is the gas remaining in the caller's meter, not its total limit": {
			gasMeter:             storetypes.NewGasMeter(1_000_000),
			consumedBeforeCall:   900_000,
			gasToConsume:         50_000,
			expectedGasLimit:     100_000,
			expectedConsumedPost: 950_000,
		},
		"limit is capped at the default contract call gas limit": {
			gasMeter:             storetypes.NewGasMeter(100_000_000),
			consumedBeforeCall:   1_000_000,
			gasToConsume:         50_000,
			expectedGasLimit:     cosmwasm.DefaultContractCallGasLimit,
			expectedConsumedPost: 1_050_000,
		},
		"infinite gas meter gets the default contract call gas limit": {
			gasMeter:             storetypes.NewInfiniteGasMeter(),
			consumedBeforeCall:   1_000_000,
			gasToConsume:         50_000,
			expectedGasLimit:     cosmwasm.DefaultContractCallGasLimit,
			expectedConsumedPost: 1_050_000,
		},
		"call that needs more than the caller has left runs out of gas at what is left": {
			gasMeter:           storetypes.NewGasMeter(1_000_000),
			consumedBeforeCall: 900_000,
			gasToConsume:       500_000,
			expectedGasLimit:   100_000,
			expectedOutOfGas:   true,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			ctx := sdk.NewContext(nil, cmtproto.Header{}, false, log.NewNopLogger()).WithGasMeter(tc.gasMeter)
			ctx.GasMeter().ConsumeGas(tc.consumedBeforeCall, "before call")
			contractKeeper := &recordingContractKeeper{gasToConsume: tc.gasToConsume}

			call := func() {
				_, err := cosmwasm.Sudo[struct{}, struct{}](ctx, contractKeeper, testContractAddress, struct{}{})
				require.NoError(t, err)
			}

			if tc.expectedOutOfGas {
				// The call's consumption is charged to the caller, whose meter then runs out.
				require.PanicsWithValue(t, storetypes.ErrorOutOfGas{Descriptor: "Track contract call gas"}, call)
			} else {
				call()
				require.Equal(t, tc.expectedConsumedPost, ctx.GasMeter().GasConsumed())
			}
			require.Equal(t, tc.expectedGasLimit, contractKeeper.seenGasLimit)
		})
	}
}

// recordingWasmKeeper is a wasm keeper whose QueryGasLimit stands in for a node's query_gas_limit setting. Its
// smart query consumes a fixed amount of gas and records the gas limit of the context it was made on.
type recordingWasmKeeper struct {
	nodeQueryGasLimit storetypes.Gas
	gasToConsume      storetypes.Gas
	seenGasLimit      storetypes.Gas
}

func (k *recordingWasmKeeper) QuerySmart(goCtx context.Context, _ sdk.AccAddress, _ []byte) ([]byte, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	k.seenGasLimit = ctx.GasMeter().Limit()
	ctx.GasMeter().ConsumeGas(k.gasToConsume, "contract query")
	return []byte(`{"amount":"42"}`), nil
}

func (k *recordingWasmKeeper) QueryGasLimit() storetypes.Gas {
	return k.nodeQueryGasLimit
}

// TestQueryGasLimitIgnoresNodeSetting tests that a query run on a non-check context with an infinite gas meter
// gets the same gas limit and the same result whatever the node's query_gas_limit setting is.
func TestQueryGasLimitIgnoresNodeSetting(t *testing.T) {
	type response struct {
		Amount string `json:"amount"`
	}

	// A query that needs more gas than the wasmd default query_gas_limit (3M).
	const gasToConsume = 5_000_000

	for _, nodeQueryGasLimit := range []storetypes.Gas{1_000_000, 3_000_000, 100_000_000} {
		ctx := sdk.NewContext(nil, cmtproto.Header{}, false, log.NewNopLogger()).WithGasMeter(storetypes.NewInfiniteGasMeter())
		wasmKeeper := &recordingWasmKeeper{nodeQueryGasLimit: nodeQueryGasLimit, gasToConsume: gasToConsume}

		resp, err := cosmwasm.Query[struct{}, response](ctx, wasmKeeper, testContractAddress, struct{}{})
		require.NoError(t, err, "node query_gas_limit %d", nodeQueryGasLimit)
		require.Equal(t, "42", resp.Amount)
		require.Equal(t, storetypes.Gas(cosmwasm.DefaultContractCallGasLimit), wasmKeeper.seenGasLimit)
		require.Equal(t, storetypes.Gas(gasToConsume), ctx.GasMeter().GasConsumed())
	}

	// A gRPC query context (check context, ExecModeCheck) keeps the node setting as a ceiling; Simulate, which
	// also runs on a check context, does not.
	queryCtx := sdk.NewContext(nil, cmtproto.Header{}, true, log.NewNopLogger()).WithGasMeter(storetypes.NewInfiniteGasMeter())
	wasmKeeper := &recordingWasmKeeper{nodeQueryGasLimit: 3_000_000, gasToConsume: 1}
	_, err := cosmwasm.Query[struct{}, response](queryCtx, wasmKeeper, testContractAddress, struct{}{})
	require.NoError(t, err)
	require.Equal(t, storetypes.Gas(3_000_000), wasmKeeper.seenGasLimit)

	_, err = cosmwasm.Query[struct{}, response](queryCtx.WithExecMode(sdk.ExecModeSimulate), wasmKeeper, testContractAddress, struct{}{})
	require.NoError(t, err)
	require.Equal(t, storetypes.Gas(cosmwasm.DefaultContractCallGasLimit), wasmKeeper.seenGasLimit)
}
