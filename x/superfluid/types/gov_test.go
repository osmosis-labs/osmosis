package types_test

import (
	"testing"
	"time"

	"github.com/cosmos/cosmos-sdk/codec"
	cdctypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	govv1beta1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1beta1"
	gogoproto "github.com/cosmos/gogoproto/proto"
	"github.com/stretchr/testify/require"

	"github.com/osmosis-labs/osmosis/v33/x/superfluid/types"
)

// legacyContent is a gov v1beta1 Content that is also a proto message.
type legacyContent interface {
	govv1beta1.Content
	gogoproto.Message
}

// historicalContents returns one of each superfluid gov Content type, as stored on mainnet, with the
// type URL it is stored under.
func historicalContents() []struct {
	typeURL string
	content legacyContent
} {
	return []struct {
		typeURL string
		content legacyContent
	}{
		{"/osmosis.superfluid.v1beta1.SetSuperfluidAssetsProposal", &types.SetSuperfluidAssetsProposal{
			Title:       "Set superfluid assets",
			Description: "Historical proposal",
			Assets: []types.SuperfluidAsset{
				{Denom: "gamm/pool/1", AssetType: types.SuperfluidAssetTypeLPShare},
				{Denom: "cl/pool/1099", AssetType: types.SuperfluidAssetTypeConcentratedShare},
			},
		}},
		{"/osmosis.superfluid.v1beta1.RemoveSuperfluidAssetsProposal", &types.RemoveSuperfluidAssetsProposal{
			Title:                 "Remove superfluid assets",
			Description:           "Historical proposal",
			SuperfluidAssetDenoms: []string{"gamm/pool/1"},
		}},
		{"/osmosis.superfluid.v1beta1.UpdateUnpoolWhiteListProposal", &types.UpdateUnpoolWhiteListProposal{
			Title:       "Update unpool whitelist",
			Description: "Historical proposal",
			Ids:         []uint64{560, 562},
			IsOverwrite: true,
		}},
	}
}

func newGovRegistry() cdctypes.InterfaceRegistry {
	registry := cdctypes.NewInterfaceRegistry()
	govv1.RegisterInterfaces(registry)
	govv1beta1.RegisterInterfaces(registry)
	return registry
}

// TestHistoricalProposalsDecodeFromGovState checks that a stored gov proposal holding each removed
// superfluid Content type only decodes once RegisterInterfaces has run. Upstream x/gov unpacks every
// stored proposal in its Proposals query, so a missing registration fails the whole query.
func TestHistoricalProposalsDecodeFromGovState(t *testing.T) {
	govAddr := authtypes.NewModuleAddress(govtypes.ModuleName).String()
	submitTime := time.Unix(1_640_000_000, 0).UTC()

	for _, tc := range historicalContents() {
		t.Run(tc.typeURL, func(t *testing.T) {
			require.Equal(t, tc.typeURL, sdk.MsgTypeURL(tc.content))

			msg, err := govv1.NewLegacyContent(tc.content, govAddr)
			require.NoError(t, err)
			proposal, err := govv1.NewProposal([]sdk.Msg{msg}, 1, submitTime, submitTime.Add(time.Hour), "", tc.content.GetTitle(), tc.content.GetDescription(), sdk.AccAddress("proposer"), false)
			require.NoError(t, err)

			bz, err := codec.NewProtoCodec(newGovRegistry()).Marshal(&proposal)
			require.NoError(t, err)

			// Without the superfluid registrations the stored proposal does not decode.
			var undecodable govv1.Proposal
			err = codec.NewProtoCodec(newGovRegistry()).Unmarshal(bz, &undecodable)
			require.ErrorContains(t, err, "no concrete type registered for type URL "+tc.typeURL)

			registry := newGovRegistry()
			types.RegisterInterfaces(registry)
			var decoded govv1.Proposal
			require.NoError(t, codec.NewProtoCodec(registry).Unmarshal(bz, &decoded))

			require.Len(t, decoded.Messages, 1)
			execMsg, ok := decoded.Messages[0].GetCachedValue().(*govv1.MsgExecLegacyContent)
			require.True(t, ok)
			decodedContent, err := govv1.LegacyContentFromMessage(execMsg)
			require.NoError(t, err)
			require.Equal(t, tc.content, decodedContent)
		})
	}
}

// TestProposalsCannotBeSubmitted checks the v1beta1 submission guards: ValidateBasic fails and the
// proposal types are not registered with x/gov.
func TestProposalsCannotBeSubmitted(t *testing.T) {
	expectedTypes := map[string]string{
		"/osmosis.superfluid.v1beta1.SetSuperfluidAssetsProposal":    types.ProposalTypeSetSuperfluidAssets,
		"/osmosis.superfluid.v1beta1.RemoveSuperfluidAssetsProposal": types.ProposalTypeRemoveSuperfluidAssets,
		"/osmosis.superfluid.v1beta1.UpdateUnpoolWhiteListProposal":  types.ProposalTypeUpdateUnpoolWhitelist,
	}
	for _, tc := range historicalContents() {
		t.Run(tc.typeURL, func(t *testing.T) {
			require.ErrorIs(t, tc.content.ValidateBasic(), types.ErrSuperfluidProposalRemoved)
			require.Equal(t, expectedTypes[tc.typeURL], tc.content.ProposalType())
			require.False(t, govv1beta1.IsValidProposalType(tc.content.ProposalType()))
			require.Equal(t, types.RouterKey, tc.content.ProposalRoute())
		})
	}
}

// TestNoMessagesRegistered checks that RegisterInterfaces registers no sdk.Msg: every x/superfluid
// message was removed in v34.
func TestNoMessagesRegistered(t *testing.T) {
	registry := cdctypes.NewInterfaceRegistry()
	types.RegisterInterfaces(registry)
	for _, typeURL := range []string{
		"/osmosis.superfluid.MsgSuperfluidDelegate",
		"/osmosis.superfluid.MsgSuperfluidUndelegate",
		"/osmosis.superfluid.MsgUnPoolWhitelistedPool",
		"/osmosis.superfluid.MsgUnbondConvertAndStake",
	} {
		_, err := registry.Resolve(typeURL)
		require.Error(t, err, typeURL)
	}
	require.Empty(t, registry.ListImplementations(sdk.MsgInterfaceProtoName))
}
