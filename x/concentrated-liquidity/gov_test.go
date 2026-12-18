package concentrated_liquidity_test

import (
	"time"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/query"
	govkeeper "github.com/cosmos/cosmos-sdk/x/gov/keeper"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	govv1beta1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1beta1"

	concentrated_liquidity "github.com/osmosis-labs/osmosis/v33/x/concentrated-liquidity"
	"github.com/osmosis-labs/osmosis/v33/x/concentrated-liquidity/types"
)

func (s *KeeperTestSuite) newLegacyCreateCLPoolsContent() *types.CreateConcentratedLiquidityPoolsProposal {
	return &types.CreateConcentratedLiquidityPoolsProposal{
		Title:       "Create CL pools",
		Description: "Historical proposal",
		PoolRecords: []types.PoolRecord{{
			Denom0:       ETH,
			Denom1:       USDC,
			TickSpacing:  DefaultTickSpacing,
			SpreadFactor: math.LegacyMustNewDecFromStr("0.002"),
		}},
	}
}

func (s *KeeperTestSuite) govAuthority() string {
	return s.App.GovKeeper.GetGovernanceAccount(s.Ctx).GetAddress().String()
}

// storeHistoricalProposal writes a passed proposal holding the given legacy
// content straight to GovKeeper.Proposals, as mainnet state holds proposals
// submitted before the content type lost its handler.
func (s *KeeperTestSuite) storeHistoricalProposal(content govv1beta1.Content) uint64 {
	msg, err := govv1.NewLegacyContent(content, s.govAuthority())
	s.Require().NoError(err)

	id, err := s.App.GovKeeper.ProposalID.Next(s.Ctx)
	s.Require().NoError(err)
	submitTime := s.Ctx.BlockTime().Add(-30 * 24 * time.Hour)
	proposal, err := govv1.NewProposal([]sdk.Msg{msg}, id, submitTime, submitTime.Add(time.Hour), "", content.GetTitle(), content.GetDescription(), s.TestAccs[0], false)
	s.Require().NoError(err)
	proposal.Status = govv1.StatusPassed

	s.Require().NoError(s.App.GovKeeper.Proposals.Set(s.Ctx, id, proposal))
	return id
}

func (s *KeeperTestSuite) requireLegacyContent(msgs []*govv1.Proposal, idx int, expected govv1beta1.Content) {
	s.Require().Len(msgs[idx].Messages, 1)
	execMsg, ok := msgs[idx].Messages[0].GetCachedValue().(*govv1.MsgExecLegacyContent)
	s.Require().True(ok)
	content, err := govv1.LegacyContentFromMessage(execMsg)
	s.Require().NoError(err)
	s.Require().Equal(expected, content)
}

// TestHistoricalCreateCLPoolsProposalQueries checks that a stored proposal
// holding the removed CreateConcentratedLiquidityPoolsProposal can be read by
// x/gov's Proposal queries and by the upstream query.CollectionFilteredPaginate,
// which, unlike the cosmos-sdk fork's gov-only copy, does not skip proposals
// whose content type is not registered.
func (s *KeeperTestSuite) TestHistoricalCreateCLPoolsProposalQueries() {
	s.SetupTest()
	clContent := s.newLegacyCreateCLPoolsContent()
	textContent := govv1beta1.NewTextProposal("Text", "A proposal after the CL one")
	clID := s.storeHistoricalProposal(clContent)
	textID := s.storeHistoricalProposal(textContent)

	// Query/Proposal.
	queryServer := govkeeper.NewQueryServer(s.App.GovKeeper)
	resp, err := queryServer.Proposal(s.Ctx, &govv1.QueryProposalRequest{ProposalId: clID})
	s.Require().NoError(err)
	s.requireLegacyContent([]*govv1.Proposal{resp.Proposal}, 0, clContent)

	// Query/Proposals returns both proposals.
	proposalsResp, err := queryServer.Proposals(s.Ctx, &govv1.QueryProposalsRequest{})
	s.Require().NoError(err)
	s.Require().Len(proposalsResp.Proposals, 2)
	s.requireLegacyContent(proposalsResp.Proposals, 0, clContent)

	// The legacy v1beta1 Query/Proposal converts the stored proposal back to
	// its Content.
	legacyResp, err := govkeeper.NewLegacyQueryServer(s.App.GovKeeper).Proposal(s.Ctx, &govv1beta1.QueryProposalRequest{ProposalId: clID})
	s.Require().NoError(err)
	s.Require().Equal(clContent, legacyResp.Proposal.GetContent())

	// Upstream pagination: offset pages, then key pages, then everything with
	// a count, so both the no-key and the by-key iteration decode the proposal.
	toProposal := func(_ uint64, p govv1.Proposal) (*govv1.Proposal, error) { return &p, nil }
	paginate := func(req *query.PageRequest) ([]*govv1.Proposal, *query.PageResponse) {
		results, pageRes, err := query.CollectionFilteredPaginate(s.Ctx, s.App.GovKeeper.Proposals, req, nil, toProposal)
		s.Require().NoError(err)
		return results, pageRes
	}

	all, pageRes := paginate(&query.PageRequest{CountTotal: true})
	s.Require().Len(all, 2)
	s.Require().Equal(uint64(2), pageRes.Total)
	s.Require().Equal(clID, all[0].Id)
	s.Require().Equal(textID, all[1].Id)
	s.requireLegacyContent(all, 0, clContent)
	s.requireLegacyContent(all, 1, textContent)

	first, pageRes := paginate(&query.PageRequest{Limit: 1})
	s.Require().Len(first, 1)
	s.Require().Equal(clID, first[0].Id)
	s.Require().NotNil(pageRes.NextKey)

	second, _ := paginate(&query.PageRequest{Key: pageRes.NextKey, Limit: 1})
	s.Require().Len(second, 1)
	s.Require().Equal(textID, second[0].Id)

	reversed, _ := paginate(&query.PageRequest{Reverse: true})
	s.Require().Len(reversed, 2)
	s.Require().Equal(clID, reversed[1].Id)

	// Reverse key pagination resumes directly on the CL proposal, and non-zero
	// offset pagination also decodes it.
	revFirst, revPageRes := paginate(&query.PageRequest{Reverse: true, Limit: 1})
	s.Require().Len(revFirst, 1)
	s.Require().Equal(textID, revFirst[0].Id)
	s.Require().NotNil(revPageRes.NextKey)

	revSecond, _ := paginate(&query.PageRequest{Key: revPageRes.NextKey, Reverse: true, Limit: 1})
	s.Require().Len(revSecond, 1)
	s.Require().Equal(clID, revSecond[0].Id)
	s.requireLegacyContent(revSecond, 0, clContent)

	offsetPage, _ := paginate(&query.PageRequest{Reverse: true, Offset: 1, Limit: 1})
	s.Require().Len(offsetPage, 1)
	s.Require().Equal(clID, offsetPage[0].Id)
	s.requireLegacyContent(offsetPage, 0, clContent)

	// A predicate that reads the messages, as gov's own filters do, also works.
	onlyLegacyCL := func(_ uint64, p govv1.Proposal) (bool, error) {
		execMsg, ok := p.Messages[0].GetCachedValue().(*govv1.MsgExecLegacyContent)
		if !ok {
			return false, nil
		}
		_, isCL := execMsg.Content.GetCachedValue().(*types.CreateConcentratedLiquidityPoolsProposal)
		return isCL, nil
	}
	filtered, _, err := query.CollectionFilteredPaginate(s.Ctx, s.App.GovKeeper.Proposals, nil, onlyLegacyCL, toProposal)
	s.Require().NoError(err)
	s.Require().Len(filtered, 1)
	s.Require().Equal(clID, filtered[0].Id)
}

// TestCreateCLPoolsProposalRejectedByGov checks that the re-registered
// CreateConcentratedLiquidityPoolsProposal still has no handler: it cannot be
// submitted through either gov API and executing one fails without creating a
// pool.
func (s *KeeperTestSuite) TestCreateCLPoolsProposalRejectedByGov() {
	s.SetupTest()
	content := s.newLegacyCreateCLPoolsContent()
	msg, err := govv1.NewLegacyContent(content, s.govAuthority())
	s.Require().NoError(err)

	nextProposalID, err := s.App.GovKeeper.ProposalID.Peek(s.Ctx)
	s.Require().NoError(err)
	nextPoolID := s.App.PoolManagerKeeper.GetNextPoolId(s.Ctx)

	// The legacy router has the CL route (for TickSpacingDecreaseProposal), but
	// its handler has no case for this content type.
	legacyRouter := s.App.GovKeeper.LegacyRouter()
	s.Require().True(legacyRouter.HasRoute(content.ProposalRoute()))
	err = legacyRouter.GetRoute(content.ProposalRoute())(s.Ctx, content)
	s.Require().ErrorContains(err, "unrecognized concentrated liquidity proposal content type")
	err = concentrated_liquidity.NewConcentratedLiquidityProposalHandler(*s.App.ConcentratedLiquidityKeeper)(s.Ctx, content)
	s.Require().ErrorContains(err, "unrecognized concentrated liquidity proposal content type")

	// v1 submission runs the legacy handler in a cache context and fails.
	_, err = s.App.GovKeeper.SubmitProposal(s.Ctx, []sdk.Msg{msg}, "", content.Title, content.Description, s.TestAccs[0], false)
	s.Require().ErrorIs(err, govtypes.ErrInvalidProposalContent)
	s.Require().ErrorContains(err, "unrecognized concentrated liquidity proposal content type")

	// v1beta1 submission fails on the unregistered proposal type before
	// reaching the handler.
	v1beta1Msg, err := govv1beta1.NewMsgSubmitProposal(content, sdk.NewCoins(), s.TestAccs[0])
	s.Require().NoError(err)
	legacyMsgServer := govkeeper.NewLegacyMsgServerImpl(s.govAuthority(), govkeeper.NewMsgServerImpl(s.App.GovKeeper))
	_, err = legacyMsgServer.SubmitProposal(s.Ctx, v1beta1Msg)
	s.Require().ErrorIs(err, govtypes.ErrInvalidProposalType)

	// Executing it, as gov's EndBlocker does for a passed proposal, fails too.
	handler := s.App.MsgServiceRouter().Handler(msg)
	s.Require().NotNil(handler)
	_, err = handler(s.Ctx, msg)
	s.Require().ErrorIs(err, govtypes.ErrInvalidProposalContent)

	// Nothing was stored or created.
	afterProposalID, err := s.App.GovKeeper.ProposalID.Peek(s.Ctx)
	s.Require().NoError(err)
	s.Require().Equal(nextProposalID, afterProposalID)
	s.Require().Equal(nextPoolID, s.App.PoolManagerKeeper.GetNextPoolId(s.Ctx))
}
