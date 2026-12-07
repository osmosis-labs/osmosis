package txfee_filters_test

import (
	"encoding/json"
	"testing"

	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/suite"

	"github.com/osmosis-labs/osmosis/osmomath"
	"github.com/osmosis-labs/osmosis/v32/app/apptesting"
	appparams "github.com/osmosis-labs/osmosis/v32/app/params"
	"github.com/osmosis-labs/osmosis/v32/x/gamm/types"
	poolmanagertypes "github.com/osmosis-labs/osmosis/v32/x/poolmanager/types"
	"github.com/osmosis-labs/osmosis/v32/x/txfees/keeper/txfee_filters"
)

type KeeperTestSuite struct {
	apptesting.KeeperTestHelper
}

func TestTxFeeFilters(t *testing.T) {
	suite.Run(t, new(KeeperTestSuite))
}

// Tests that the arb filter is enabled on the affiliate swap msg.
func (suite *KeeperTestSuite) TestIsArbTxLooseAuthz_AffiliateSwapMsg() {
	affiliateSwapMsg := &txfee_filters.AffiliateSwapMsg{
		Swap: txfee_filters.Swap{
			FeeCollector:  "osmo1dldrxz5p8uezxz3qstpv92de7wgfp7hvr72dcm",
			FeePercentage: osmomath.ZeroDec(),
			Routes: []poolmanagertypes.SwapAmountInRoute{
				{
					PoolId:        1221,
					TokenOutDenom: appparams.BaseCoinUnit,
				},
				{
					PoolId:        3,
					TokenOutDenom: "ibc/1480B8FD20AD5FCAE81EA87584D269547DD4D436843C1D20F15E00EB64743EF4",
				},
				{
					PoolId:        4,
					TokenOutDenom: "ibc/27394FB092D2ECCD56123C74F36E4C1F926001CEADA9CA97EA622B25F41E5EB",
				},
				{
					PoolId:        1251,
					TokenOutDenom: "ibc/498A0751C798A0D9A389AA3691123DADA57DAA4FE165D5C75894505B876BA6E4",
				},
			},
			TokenOutMinAmount: sdk.NewCoin("ibc/498A0751C798A0D9A389AA3691123DADA57DAA4FE165D5C75894505B876BA6E4", osmomath.NewInt(217084399)),
		},
	}

	affiliateSwapMsgBz, err := json.Marshal(affiliateSwapMsg)
	suite.Require().NoError(err)

	// https://celatone.osmosis.zone/osmosis-1/txs/315EB6284778EBB5BAC0F94CC740F5D7E35DDA5BBE4EC9EC79F012548589C6E5
	executeMsg := &wasmtypes.MsgExecuteContract{
		Contract: "osmo1etpha3a65tds0hmn3wfjeag6wgxgrkuwg2zh94cf5hapz7mz04dq6c25s5",
		Sender:   "osmo1dldrxz5p8uezxz3qstpv92de7wgfp7hvr72dcm",
		Funds:    sdk.NewCoins(sdk.NewCoin("ibc/498A0751C798A0D9A389AA3691123DADA57DAA4FE165D5C75894505B876BA6E4", osmomath.NewInt(217084399))),
		Msg:      affiliateSwapMsgBz,
	}

	_, isArb := txfee_filters.IsArbTxLooseAuthz(executeMsg, executeMsg.Funds[0].Denom, map[types.LiquidityChangeType]bool{})
	suite.Require().True(isArb)
}

// Tests that the arb filter is enabled on swap msg.
func (suite *KeeperTestSuite) TestIsArbTxLooseAuthz_SwapMsg() {
	contractSwapMsg := &txfee_filters.ContractSwapMsg{
		ContractSwap: txfee_filters.ContractSwap{
			InputCoin: txfee_filters.InputCoin{
				Amount: "2775854",
				Denom:  "ibc/D1542AA8762DB13087D8364F3EA6509FD6F009A34F00426AF9E4F9FA85CBBF1F",
			},
			OutputDenom: "ibc/D1542AA8762DB13087D8364F3EA6509FD6F009A34F00426AF9E4F9FA85CBBF1F",
			Slippage: txfee_filters.Slippage{
				MinOutputAmount: "2775854",
			},
		},
	}

	msgBz, err := json.Marshal(contractSwapMsg)
	suite.Require().NoError(err)

	// https://celatone.osmosis.zone/osmosis-1/txs/8D20755D4E009CB72C763963A76886BCCCC5C2EBFC3F57266332710216A0D10D
	executeMsg := &wasmtypes.MsgExecuteContract{
		Contract: "osmo1etpha3a65tds0hmn3wfjeag6wgxgrkuwg2zh94cf5hapz7mz04dq6c25s5",
		Sender:   "osmo1dldrxz5p8uezxz3qstpv92de7wgfp7hvr72dcm",
		Funds:    sdk.NewCoins(sdk.NewCoin("ibc/498A0751C798A0D9A389AA3691123DADA57DAA4FE165D5C75894505B876BA6E4", osmomath.NewInt(217084399))),
		Msg:      msgBz,
	}

	_, isArb := txfee_filters.IsArbTxLooseAuthz(executeMsg, executeMsg.Funds[0].Denom, map[types.LiquidityChangeType]bool{})
	suite.Require().True(isArb)
}

func (suite *KeeperTestSuite) TestIsArbTxLooseAuthz_OtherMsg() {
	otherMsg := []byte(`{"update_feed": {}}`)

	// https://celatone.osmosis.zone/osmosis-1/txs/315EB6284778EBB5BAC0F94CC740F5D7E35DDA5BBE4EC9EC79F012548589C6E5
	executeMsg := &wasmtypes.MsgExecuteContract{
		Contract: "osmo1etpha3a65tds0hmn3wfjeag6wgxgrkuwg2zh94cf5hapz7mz04dq6c25s5",
		Sender:   "osmo1dldrxz5p8uezxz3qstpv92de7wgfp7hvr72dcm",
		Funds:    sdk.NewCoins(sdk.NewCoin("ibc/498A0751C798A0D9A389AA3691123DADA57DAA4FE165D5C75894505B876BA6E4", osmomath.NewInt(217084399))),
		Msg:      otherMsg,
	}

	_, isArb := txfee_filters.IsArbTxLooseAuthz(executeMsg, executeMsg.Funds[0].Denom, map[types.LiquidityChangeType]bool{})
	suite.Require().False(isArb)
}

func (suite *KeeperTestSuite) TestIsArbTxLooseAuthz_FastPathAndEdgeCases() {
	tests := []struct {
		name          string
		msgJSON       string
		fundDenom     string
		prevSwapDenom string
		expectedArb   bool
	}{
		{
			name:        "fast-reject non-swap message without swap key",
			msgJSON:     `{"claim_rewards":{"pool_id":1}}`,
			fundDenom:   "uosmo",
			expectedArb: false,
		},
		{
			name:        "non-swap message mentioning swap as non-object value",
			msgJSON:     `{"action":"swap"}`,
			fundDenom:   "uosmo",
			expectedArb: false,
		},
		{
			name:        "swap object with empty token_out_min_amount is not affiliate swap",
			msgJSON:     `{"swap":{"routes":[{"pool_id":1,"token_out_denom":"uosmo"}],"token_out_min_amount":{}}}`,
			fundDenom:   "uosmo",
			expectedArb: false,
		},
		{
			name:        "swap object with empty input_coin is not contract swap",
			msgJSON:     `{"swap":{"input_coin":{},"output_denom":"uosmo"}}`,
			fundDenom:   "uosmo",
			expectedArb: false,
		},
		{
			name:        "non-arb affiliate swap with different in/out denoms",
			msgJSON:     `{"swap":{"routes":[{"pool_id":1,"token_out_denom":"uatom"}],"token_out_min_amount":{"denom":"uatom","amount":"100"},"fee_percentage":"0"}}`,
			fundDenom:   "uosmo",
			expectedArb: false,
		},
		{
			name:        "non-arb contract swap with different in/out denoms",
			msgJSON:     `{"swap":{"input_coin":{"denom":"uosmo","amount":"100"},"output_denom":"uatom"}}`,
			fundDenom:   "uosmo",
			expectedArb: false,
		},
		{
			name:        "arb contract swap where fund denom matches output denom",
			msgJSON:     `{"swap":{"input_coin":{"denom":"uatom","amount":"100"},"output_denom":"uosmo"}}`,
			fundDenom:   "uosmo",
			expectedArb: true,
		},
		{
			name:        "arb contract swap with unicode-escaped swap key is not fast-rejected",
			msgJSON:     `{"swap":{"input_coin":{"denom":"uosmo","amount":"100"},"output_denom":"uosmo"}}`,
			fundDenom:   "uosmo",
			expectedArb: true,
		},
		{
			name:          "arb multi-msg contract swap with different swap in denom",
			msgJSON:       `{"swap":{"input_coin":{"denom":"uatom","amount":"100"},"output_denom":"uusdc"}}`,
			fundDenom:     "uatom",
			prevSwapDenom: "uosmo",
			expectedArb:   true,
		},
	}

	for _, tc := range tests {
		suite.Run(tc.name, func() {
			executeMsg := &wasmtypes.MsgExecuteContract{
				Contract: "osmo1etpha3a65tds0hmn3wfjeag6wgxgrkuwg2zh94cf5hapz7mz04dq6c25s5",
				Sender:   "osmo1dldrxz5p8uezxz3qstpv92de7wgfp7hvr72dcm",
				Funds:    sdk.NewCoins(sdk.NewCoin(tc.fundDenom, osmomath.NewInt(1000))),
				Msg:      []byte(tc.msgJSON),
			}
			_, isArb := txfee_filters.IsArbTxLooseAuthz(executeMsg, tc.prevSwapDenom, map[types.LiquidityChangeType]bool{})
			suite.Require().Equal(tc.expectedArb, isArb)
		})
	}
}
