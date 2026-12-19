package types_test

import (
	"testing"
	"time"

	"cosmossdk.io/math"
	"github.com/cosmos/cosmos-sdk/codec"
	cdctypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	govv1beta1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1beta1"
	proto "github.com/cosmos/gogoproto/proto"
	"github.com/stretchr/testify/require"

	"github.com/osmosis-labs/osmosis/v33/x/concentrated-liquidity/types"
)

// legacyCreateCLPoolsProposal builds a v1 gov proposal shaped like the ones
// stored on mainnet before #9026: a MsgExecLegacyContent wrapping a
// CreateConcentratedLiquidityPoolsProposal.
func legacyCreateCLPoolsProposal(t *testing.T) (govv1.Proposal, *types.CreateConcentratedLiquidityPoolsProposal) {
	t.Helper()
	content := &types.CreateConcentratedLiquidityPoolsProposal{
		Title:       "Create CL pools",
		Description: "Historical proposal",
		PoolRecords: []types.PoolRecord{{
			Denom0:       "uosmo",
			Denom1:       "uion",
			TickSpacing:  100,
			SpreadFactor: math.LegacyMustNewDecFromStr("0.002"),
		}},
	}
	govAddr := authtypes.NewModuleAddress(govtypes.ModuleName).String()
	msg, err := govv1.NewLegacyContent(content, govAddr)
	require.NoError(t, err)
	submitTime := time.Unix(1_686_000_000, 0).UTC()
	proposal, err := govv1.NewProposal([]sdk.Msg{msg}, 1, submitTime, submitTime.Add(time.Hour), "", content.Title, content.Description, sdk.AccAddress("proposer"), false)
	require.NoError(t, err)
	return proposal, content
}

// TestCreateConcentratedLiquidityPoolsProposalDecodesFromGovState checks that a
// stored gov proposal holding the removed CreateConcentratedLiquidityPoolsProposal
// only decodes once RegisterInterfaces has run. Upstream x/gov unpacks every
// stored proposal in its Proposals query, so a missing registration fails the
// whole query.
func TestCreateConcentratedLiquidityPoolsProposalDecodesFromGovState(t *testing.T) {
	proposal, content := legacyCreateCLPoolsProposal(t)

	newGovRegistry := func() cdctypes.InterfaceRegistry {
		registry := cdctypes.NewInterfaceRegistry()
		govv1.RegisterInterfaces(registry)
		govv1beta1.RegisterInterfaces(registry)
		return registry
	}

	bz, err := codec.NewProtoCodec(newGovRegistry()).Marshal(&proposal)
	require.NoError(t, err)

	// Without the CL registrations the stored proposal does not decode.
	var undecodable govv1.Proposal
	err = codec.NewProtoCodec(newGovRegistry()).Unmarshal(bz, &undecodable)
	require.ErrorContains(t, err, "no concrete type registered for type URL /osmosis.concentratedliquidity.v1beta1.CreateConcentratedLiquidityPoolsProposal")

	registry := newGovRegistry()
	types.RegisterInterfaces(registry)
	var decoded govv1.Proposal
	require.NoError(t, codec.NewProtoCodec(registry).Unmarshal(bz, &decoded))

	require.Len(t, decoded.Messages, 1)
	execMsg, ok := decoded.Messages[0].GetCachedValue().(*govv1.MsgExecLegacyContent)
	require.True(t, ok)
	decodedContent, err := govv1.LegacyContentFromMessage(execMsg)
	require.NoError(t, err)
	require.Equal(t, content, decodedContent)
}

// TestCreateConcentratedLiquidityPoolsProposalCannotBeSubmitted checks the
// v1beta1 submission guards: ValidateBasic fails and the proposal type is not
// registered with x/gov.
func TestCreateConcentratedLiquidityPoolsProposalCannotBeSubmitted(t *testing.T) {
	_, content := legacyCreateCLPoolsProposal(t)

	require.ErrorIs(t, content.ValidateBasic(), types.ErrCreateConcentratedLiquidityPoolsProposalRemoved)
	require.Equal(t, types.ProposalTypeCreateConcentratedLiquidityPool, content.ProposalType())
	require.False(t, govv1beta1.IsValidProposalType(content.ProposalType()))
	require.Equal(t, types.RouterKey, content.ProposalRoute())

	// The registered TickSpacingDecreaseProposal type is unaffected.
	require.True(t, govv1beta1.IsValidProposalType(types.ProposalTypeTickSpacingDecrease))
}

func TestTickSpacingDecreaseProposalMarshalUnmarshal(t *testing.T) {
	tests := []struct {
		proposal *types.TickSpacingDecreaseProposal
	}{
		{ // empty title
			proposal: &types.TickSpacingDecreaseProposal{
				Title:       "",
				Description: "proposal to update migration records",
			},
		},
		{ // empty description
			proposal: &types.TickSpacingDecreaseProposal{
				Title:       "title",
				Description: "",
			},
		},
		{ // happy path
			proposal: &types.TickSpacingDecreaseProposal{
				Title:       "title",
				Description: "proposal to update migration records",
				PoolIdToTickSpacingRecords: []types.PoolIdToTickSpacingRecord{
					{
						PoolId:         1,
						NewTickSpacing: uint64(1),
					},
				},
			},
		},
	}

	for _, test := range tests {
		bz, err := proto.Marshal(test.proposal)
		require.NoError(t, err)
		decoded := types.TickSpacingDecreaseProposal{}
		err = proto.Unmarshal(bz, &decoded)
		require.NoError(t, err)
		require.Equal(t, *test.proposal, decoded)
	}
}
