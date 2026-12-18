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
	historicalContent := []gogoproto.Message{
		// cosmos-sdk
		&govv1beta1.TextProposal{},
		&paramproposal.ParameterChangeProposal{},
		&upgradetypes.SoftwareUpgradeProposal{},
		&upgradetypes.CancelSoftwareUpgradeProposal{},
		&distrtypes.CommunityPoolSpendProposal{},
		// ibc-go
		&ibcclienttypes.ClientUpdateProposal{},
		&ibcclienttypes.UpgradeProposal{},
		// wasmd
		&wasmtypes.StoreCodeProposal{},
		&wasmtypes.InstantiateContractProposal{},
		&wasmtypes.InstantiateContract2Proposal{},
		&wasmtypes.MigrateContractProposal{},
		&wasmtypes.SudoContractProposal{},
		&wasmtypes.ExecuteContractProposal{},
		&wasmtypes.UpdateAdminProposal{},
		&wasmtypes.ClearAdminProposal{},
		&wasmtypes.PinCodesProposal{},
		&wasmtypes.UnpinCodesProposal{},
		&wasmtypes.UpdateInstantiateConfigProposal{},
		&wasmtypes.StoreAndInstantiateContractProposal{},
		// osmosis
		&concentratedliquiditytypes.CreateConcentratedLiquidityPoolsProposal{},
		&concentratedliquiditytypes.TickSpacingDecreaseProposal{},
		&cosmwasmpooltypes.UploadCosmWasmPoolCodeAndWhiteListProposal{},
		&cosmwasmpooltypes.MigratePoolContractsProposal{},
		&gammtypes.UpdateMigrationRecordsProposal{},
		&gammtypes.ReplaceMigrationRecordsProposal{},
		&gammtypes.CreateConcentratedLiquidityPoolsAndLinktoCFMMProposal{},
		&gammtypes.SetScalingFactorControllerProposal{},
		&incentivestypes.CreateGroupsProposal{},
		&poolincentivestypes.UpdatePoolIncentivesProposal{},
		&protorevtypes.SetProtoRevEnabledProposal{},
		&protorevtypes.SetProtoRevAdminAccountProposal{},
		&superfluidtypes.SetSuperfluidAssetsProposal{},
		&superfluidtypes.RemoveSuperfluidAssetsProposal{},
		&superfluidtypes.UpdateUnpoolWhiteListProposal{},
		&txfeestypes.UpdateFeeTokenProposal{},
	}

	registry := GetEncodingConfig().InterfaceRegistry
	for _, content := range historicalContent {
		typeURL := sdk.MsgTypeURL(content)
		t.Run(typeURL, func(t *testing.T) {
			bz, err := gogoproto.Marshal(content)
			require.NoError(t, err)
			// Built by hand so that no cached value short-circuits the lookup,
			// as when the Any is read back from the store.
			stored := &codectypes.Any{TypeUrl: typeURL, Value: bz}

			var unpacked govv1beta1.Content
			require.NoError(t, registry.UnpackAny(stored, &unpacked))
			require.IsType(t, content, unpacked)
		})
	}
}
