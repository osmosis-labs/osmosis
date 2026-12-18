package app

import (
	"testing"

	upgradetypes "cosmossdk.io/x/upgrade/types"
	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	govv1beta1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1beta1"
	paramproposal "github.com/cosmos/cosmos-sdk/x/params/types/proposal"
	gogoproto "github.com/cosmos/gogoproto/proto"
	ibcclienttypes "github.com/cosmos/ibc-go/v8/modules/core/02-client/types"
	"github.com/stretchr/testify/require"

	concentratedliquiditytypes "github.com/osmosis-labs/osmosis/v33/x/concentrated-liquidity/types"
	cosmwasmpooltypes "github.com/osmosis-labs/osmosis/v33/x/cosmwasmpool/types"
	gammtypes "github.com/osmosis-labs/osmosis/v33/x/gamm/types"
	incentivestypes "github.com/osmosis-labs/osmosis/v33/x/incentives/types"
	poolincentivestypes "github.com/osmosis-labs/osmosis/v33/x/pool-incentives/types"
	protorevtypes "github.com/osmosis-labs/osmosis/v33/x/protorev/types"
	superfluidtypes "github.com/osmosis-labs/osmosis/v33/x/superfluid/types"
	txfeestypes "github.com/osmosis-labs/osmosis/v33/x/txfees/types"
)

// TestHistoricalGovContentTypesDecode checks that every legacy gov v1beta1
// Content type that a stored proposal can hold resolves to a Content
// implementation in the app's InterfaceRegistry. Upstream x/gov unpacks every
// stored proposal in its Proposals query, so dropping one of these from
// RegisterInterfaces, even after its handler is gone, breaks that query for
// all proposals.
//
// Content types that were never registered in RegisterInterfaces of any
// release (pool-incentives ReplacePoolIncentivesProposal and poolmanager
// DenomPairTakerFeeProposal) could never be submitted, so no stored proposal
// holds them and they are not listed.
func TestHistoricalGovContentTypesDecode(t *testing.T) {
	historicalContent := []struct {
		typeURL string
		content gogoproto.Message
	}{
		// cosmos-sdk
		{"/cosmos.gov.v1beta1.TextProposal", &govv1beta1.TextProposal{}},
		{"/cosmos.params.v1beta1.ParameterChangeProposal", &paramproposal.ParameterChangeProposal{}},
		{"/cosmos.upgrade.v1beta1.SoftwareUpgradeProposal", &upgradetypes.SoftwareUpgradeProposal{}},
		{"/cosmos.upgrade.v1beta1.CancelSoftwareUpgradeProposal", &upgradetypes.CancelSoftwareUpgradeProposal{}},
		{"/cosmos.distribution.v1beta1.CommunityPoolSpendProposal", &distrtypes.CommunityPoolSpendProposal{}},
		// ibc-go
		{"/ibc.core.client.v1.ClientUpdateProposal", &ibcclienttypes.ClientUpdateProposal{}},
		{"/ibc.core.client.v1.UpgradeProposal", &ibcclienttypes.UpgradeProposal{}},
		// wasmd
		{"/cosmwasm.wasm.v1.StoreCodeProposal", &wasmtypes.StoreCodeProposal{}},
		{"/cosmwasm.wasm.v1.InstantiateContractProposal", &wasmtypes.InstantiateContractProposal{}},
		{"/cosmwasm.wasm.v1.InstantiateContract2Proposal", &wasmtypes.InstantiateContract2Proposal{}},
		{"/cosmwasm.wasm.v1.MigrateContractProposal", &wasmtypes.MigrateContractProposal{}},
		{"/cosmwasm.wasm.v1.SudoContractProposal", &wasmtypes.SudoContractProposal{}},
		{"/cosmwasm.wasm.v1.ExecuteContractProposal", &wasmtypes.ExecuteContractProposal{}},
		{"/cosmwasm.wasm.v1.UpdateAdminProposal", &wasmtypes.UpdateAdminProposal{}},
		{"/cosmwasm.wasm.v1.ClearAdminProposal", &wasmtypes.ClearAdminProposal{}},
		{"/cosmwasm.wasm.v1.PinCodesProposal", &wasmtypes.PinCodesProposal{}},
		{"/cosmwasm.wasm.v1.UnpinCodesProposal", &wasmtypes.UnpinCodesProposal{}},
		{"/cosmwasm.wasm.v1.UpdateInstantiateConfigProposal", &wasmtypes.UpdateInstantiateConfigProposal{}},
		{"/cosmwasm.wasm.v1.StoreAndInstantiateContractProposal", &wasmtypes.StoreAndInstantiateContractProposal{}},
		// osmosis
		{"/osmosis.concentratedliquidity.v1beta1.CreateConcentratedLiquidityPoolsProposal", &concentratedliquiditytypes.CreateConcentratedLiquidityPoolsProposal{}},
		{"/osmosis.concentratedliquidity.v1beta1.TickSpacingDecreaseProposal", &concentratedliquiditytypes.TickSpacingDecreaseProposal{}},
		{"/osmosis.cosmwasmpool.v1beta1.UploadCosmWasmPoolCodeAndWhiteListProposal", &cosmwasmpooltypes.UploadCosmWasmPoolCodeAndWhiteListProposal{}},
		{"/osmosis.cosmwasmpool.v1beta1.MigratePoolContractsProposal", &cosmwasmpooltypes.MigratePoolContractsProposal{}},
		{"/osmosis.gamm.v1beta1.UpdateMigrationRecordsProposal", &gammtypes.UpdateMigrationRecordsProposal{}},
		{"/osmosis.gamm.v1beta1.ReplaceMigrationRecordsProposal", &gammtypes.ReplaceMigrationRecordsProposal{}},
		{"/osmosis.gamm.v1beta1.CreateConcentratedLiquidityPoolsAndLinktoCFMMProposal", &gammtypes.CreateConcentratedLiquidityPoolsAndLinktoCFMMProposal{}},
		{"/osmosis.gamm.v1beta1.SetScalingFactorControllerProposal", &gammtypes.SetScalingFactorControllerProposal{}},
		{"/osmosis.incentives.CreateGroupsProposal", &incentivestypes.CreateGroupsProposal{}},
		{"/osmosis.poolincentives.v1beta1.UpdatePoolIncentivesProposal", &poolincentivestypes.UpdatePoolIncentivesProposal{}},
		{"/osmosis.protorev.v1beta1.SetProtoRevEnabledProposal", &protorevtypes.SetProtoRevEnabledProposal{}},
		{"/osmosis.protorev.v1beta1.SetProtoRevAdminAccountProposal", &protorevtypes.SetProtoRevAdminAccountProposal{}},
		{"/osmosis.superfluid.v1beta1.SetSuperfluidAssetsProposal", &superfluidtypes.SetSuperfluidAssetsProposal{}},
		{"/osmosis.superfluid.v1beta1.RemoveSuperfluidAssetsProposal", &superfluidtypes.RemoveSuperfluidAssetsProposal{}},
		{"/osmosis.superfluid.v1beta1.UpdateUnpoolWhiteListProposal", &superfluidtypes.UpdateUnpoolWhiteListProposal{}},
		{"/osmosis.txfees.v1beta1.UpdateFeeTokenProposal", &txfeestypes.UpdateFeeTokenProposal{}},
	}

	registry := GetEncodingConfig().InterfaceRegistry
	for _, tc := range historicalContent {
		t.Run(tc.typeURL, func(t *testing.T) {
			require.Equal(t, tc.typeURL, sdk.MsgTypeURL(tc.content))
			bz, err := gogoproto.Marshal(tc.content)
			require.NoError(t, err)
			// Built by hand so that no cached value short-circuits the lookup,
			// as when the Any is read back from the store.
			stored := &codectypes.Any{TypeUrl: tc.typeURL, Value: bz}

			var unpacked govv1beta1.Content
			require.NoError(t, registry.UnpackAny(stored, &unpacked))
			require.IsType(t, tc.content, unpacked)
		})
	}
}
