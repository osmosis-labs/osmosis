package app_test

import (
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/query"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/cosmos/cosmos-sdk/x/gov"
	govkeeper "github.com/cosmos/cosmos-sdk/x/gov/keeper"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	govv1beta1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1beta1"
	"github.com/stretchr/testify/suite"

	"github.com/osmosis-labs/osmosis/v33/app"
	"github.com/osmosis-labs/osmosis/v33/app/apptesting"
	superfluidtypes "github.com/osmosis-labs/osmosis/v33/x/superfluid/types"
)

// SuperfluidGovTestSuite covers the superfluid gov v1beta1 Content types that stay registered after
// x/superfluid was removed, so that historical x/gov proposals holding them still decode.
type SuperfluidGovTestSuite struct {
	apptesting.KeeperTestHelper
}

func TestSuperfluidGovTestSuite(t *testing.T) {
	suite.Run(t, new(SuperfluidGovTestSuite))
}

// historicalSuperfluidContents returns one of each superfluid gov Content type, shaped like the
// proposals stored on mainnet.
func historicalSuperfluidContents() []govv1beta1.Content {
	return []govv1beta1.Content{
		&superfluidtypes.SetSuperfluidAssetsProposal{
			Title:       "Set superfluid assets",
			Description: "Historical proposal",
			Assets: []superfluidtypes.SuperfluidAsset{
				{Denom: "gamm/pool/1", AssetType: superfluidtypes.SuperfluidAssetTypeLPShare},
				{Denom: "cl/pool/1099", AssetType: superfluidtypes.SuperfluidAssetTypeConcentratedShare},
			},
		},
		&superfluidtypes.RemoveSuperfluidAssetsProposal{
			Title:                 "Remove superfluid assets",
			Description:           "Historical proposal",
			SuperfluidAssetDenoms: []string{"gamm/pool/1"},
		},
		&superfluidtypes.UpdateUnpoolWhiteListProposal{
			Title:       "Update unpool whitelist",
			Description: "Historical proposal",
			Ids:         []uint64{560, 562},
			IsOverwrite: true,
		},
	}
}

func (s *SuperfluidGovTestSuite) govAuthority() string {
	return s.App.GovKeeper.GetGovernanceAccount(s.Ctx).GetAddress().String()
}

// storeHistoricalProposal writes a passed proposal holding the given legacy content straight to
// GovKeeper.Proposals, as mainnet state holds proposals submitted while x/superfluid existed.
func (s *SuperfluidGovTestSuite) storeHistoricalProposal(content govv1beta1.Content) uint64 {
	msg, err := govv1.NewLegacyContent(content, s.govAuthority())
	s.Require().NoError(err)

	return s.storePassedProposal(msg, content.GetTitle(), content.GetDescription())
}

func (s *SuperfluidGovTestSuite) storePassedProposal(msg sdk.Msg, title, description string) uint64 {
	id, err := s.App.GovKeeper.ProposalID.Next(s.Ctx)
	s.Require().NoError(err)
	submitTime := s.Ctx.BlockTime().Add(-30 * 24 * time.Hour)
	proposal, err := govv1.NewProposal([]sdk.Msg{msg}, id, submitTime, submitTime.Add(time.Hour), "", title, description, s.TestAccs[0], false)
	s.Require().NoError(err)
	proposal.Status = govv1.StatusPassed

	s.Require().NoError(s.App.GovKeeper.Proposals.Set(s.Ctx, id, proposal))
	return id
}

func (s *SuperfluidGovTestSuite) requireLegacyContent(proposal *govv1.Proposal, expected govv1beta1.Content) {
	s.Require().Len(proposal.Messages, 1)
	execMsg, ok := proposal.Messages[0].GetCachedValue().(*govv1.MsgExecLegacyContent)
	s.Require().True(ok)
	content, err := govv1.LegacyContentFromMessage(execMsg)
	s.Require().NoError(err)
	s.Require().Equal(expected, content)
}

// TestHistoricalSuperfluidProposalQueries checks that stored proposals holding each superfluid
// Content type are served by x/gov's Proposal and Proposals queries, by the upstream
// query.CollectionFilteredPaginate (which, unlike the cosmos-sdk fork's gov-only copy, does not skip
// proposals that fail to decode), and by x/gov genesis export.
func (s *SuperfluidGovTestSuite) TestHistoricalSuperfluidProposalQueries() {
	s.Setup()
	contents := historicalSuperfluidContents()
	ids := make([]uint64, 0, len(contents)+1)
	for _, content := range contents {
		ids = append(ids, s.storeHistoricalProposal(content))
	}
	textContent := govv1beta1.NewTextProposal("Text", "A proposal after the superfluid ones")
	contents = append(contents, textContent)
	ids = append(ids, s.storeHistoricalProposal(textContent))

	queryServer := govkeeper.NewQueryServer(s.App.GovKeeper)
	legacyQueryServer := govkeeper.NewLegacyQueryServer(s.App.GovKeeper)
	for i, id := range ids {
		resp, err := queryServer.Proposal(s.Ctx, &govv1.QueryProposalRequest{ProposalId: id})
		s.Require().NoError(err)
		s.requireLegacyContent(resp.Proposal, contents[i])

		// The legacy v1beta1 Query/Proposal converts the stored proposal back to its Content.
		legacyResp, err := legacyQueryServer.Proposal(s.Ctx, &govv1beta1.QueryProposalRequest{ProposalId: id})
		s.Require().NoError(err)
		s.Require().Equal(contents[i], legacyResp.Proposal.GetContent())
	}

	proposalsResp, err := queryServer.Proposals(s.Ctx, &govv1.QueryProposalsRequest{})
	s.Require().NoError(err)
	s.Require().Len(proposalsResp.Proposals, len(ids))
	for i, proposal := range proposalsResp.Proposals {
		s.Require().Equal(ids[i], proposal.Id)
		s.requireLegacyContent(proposal, contents[i])
	}

	// Upstream pagination: everything with a count, then key pages in both directions, so both the
	// no-key and the by-key iteration decode every proposal.
	toProposal := func(_ uint64, p govv1.Proposal) (*govv1.Proposal, error) { return &p, nil }
	paginate := func(req *query.PageRequest) ([]*govv1.Proposal, *query.PageResponse) {
		results, pageRes, err := query.CollectionFilteredPaginate(s.Ctx, s.App.GovKeeper.Proposals, req, nil, toProposal)
		s.Require().NoError(err)
		return results, pageRes
	}

	all, pageRes := paginate(&query.PageRequest{CountTotal: true})
	s.Require().Len(all, len(ids))
	s.Require().Equal(uint64(len(ids)), pageRes.Total)
	for i, proposal := range all {
		s.requireLegacyContent(proposal, contents[i])
	}

	for _, reverse := range []bool{false, true} {
		var key []byte
		for i := range ids {
			page, pageRes := paginate(&query.PageRequest{Key: key, Limit: 1, Reverse: reverse})
			s.Require().Len(page, 1)
			idx := i
			if reverse {
				idx = len(ids) - 1 - i
			}
			s.Require().Equal(ids[idx], page[0].Id)
			s.requireLegacyContent(page[0], contents[idx])
			key = pageRes.NextKey
		}
	}

	// Genesis export unpacks every proposal and must serialize it to JSON, as osmosisd export does,
	// and the exported JSON must import back to the same contents.
	genState, err := gov.ExportGenesis(s.Ctx, s.App.GovKeeper)
	s.Require().NoError(err)
	s.Require().Len(genState.Proposals, len(ids))
	bz, err := s.App.AppCodec().MarshalJSON(genState)
	s.Require().NoError(err)
	for _, typeURL := range []string{
		"/osmosis.superfluid.v1beta1.SetSuperfluidAssetsProposal",
		"/osmosis.superfluid.v1beta1.RemoveSuperfluidAssetsProposal",
		"/osmosis.superfluid.v1beta1.UpdateUnpoolWhiteListProposal",
	} {
		s.Require().Contains(string(bz), typeURL)
	}
	var imported govv1.GenesisState
	s.Require().NoError(s.App.AppCodec().UnmarshalJSON(bz, &imported))
	s.Require().Len(imported.Proposals, len(ids))
	for i, proposal := range imported.Proposals {
		s.requireLegacyContent(proposal, contents[i])
	}
}

// TestSuperfluidProposalsRejectedByGov checks that the decode-only superfluid Content types cannot be
// submitted through either gov API and that executing one fails.
func (s *SuperfluidGovTestSuite) TestSuperfluidProposalsRejectedByGov() {
	s.Setup()
	legacyRouter := s.App.GovKeeper.LegacyRouter()
	s.Require().False(legacyRouter.HasRoute(superfluidtypes.RouterKey))

	legacyMsgServer := govkeeper.NewLegacyMsgServerImpl(s.govAuthority(), govkeeper.NewMsgServerImpl(s.App.GovKeeper))
	for _, content := range historicalSuperfluidContents() {
		s.Run(content.ProposalType(), func() {
			msg, err := govv1.NewLegacyContent(content, s.govAuthority())
			s.Require().NoError(err)

			nextProposalID, err := s.App.GovKeeper.ProposalID.Peek(s.Ctx)
			s.Require().NoError(err)

			// v1 submission runs the legacy handler in a cache context, and no route exists.
			_, err = s.App.GovKeeper.SubmitProposal(s.Ctx, []sdk.Msg{msg}, "", content.GetTitle(), content.GetDescription(), s.TestAccs[0], false)
			s.Require().ErrorIs(err, govtypes.ErrNoProposalHandlerExists)

			// v1beta1 submission fails on the unregistered proposal type before reaching any handler.
			v1beta1Msg, err := govv1beta1.NewMsgSubmitProposal(content, sdk.NewCoins(), s.TestAccs[0])
			s.Require().NoError(err)
			_, err = legacyMsgServer.SubmitProposal(s.Ctx, v1beta1Msg)
			s.Require().ErrorIs(err, govtypes.ErrInvalidProposalType)

			// Executing it, as gov's EndBlocker does for a passed proposal, fails too.
			handler := s.App.MsgServiceRouter().Handler(msg)
			s.Require().NotNil(handler)
			_, err = handler(s.Ctx, msg)
			s.Require().ErrorIs(err, govtypes.ErrNoProposalHandlerExists)

			// Nothing was stored.
			afterProposalID, err := s.App.GovKeeper.ProposalID.Peek(s.Ctx)
			s.Require().NoError(err)
			s.Require().Equal(nextProposalID, afterProposalID)
		})
	}
}

func (s *SuperfluidGovTestSuite) TestHistoricalDirectMessageProposal() {
	s.Setup()
	msg := &superfluidtypes.MsgSuperfluidUndelegate{Sender: s.govAuthority(), LockId: 42}
	id := s.storePassedProposal(msg, "Undelegate", "Historical direct message")
	resp, err := govkeeper.NewQueryServer(s.App.GovKeeper).Proposal(s.Ctx, &govv1.QueryProposalRequest{ProposalId: id})
	s.Require().NoError(err)
	s.Require().Equal(msg, resp.Proposal.Messages[0].GetCachedValue())
	state, err := gov.ExportGenesis(s.Ctx, s.App.GovKeeper)
	s.Require().NoError(err)
	bz, err := s.App.AppCodec().MarshalJSON(state)
	s.Require().NoError(err)
	s.Require().Contains(string(bz), sdk.MsgTypeURL(msg))
}

func (s *SuperfluidGovTestSuite) TestHistoricalTransactions() {
	s.Setup()
	// Commit genesis so CheckTx sees the consensus block size used by the lanes.
	s.Commit()
	cfg := app.GetEncodingConfig().TxConfig
	sender := s.TestAccs[0]
	send := banktypes.NewMsgSend(sender, s.TestAccs[1], sdk.NewCoins(sdk.NewInt64Coin("uosmo", 1)))
	for _, msg := range []sdk.Msg{
		&superfluidtypes.MsgSuperfluidDelegate{Sender: sender.String()},
		&superfluidtypes.MsgSuperfluidUndelegate{Sender: sender.String(), LockId: 42},
		&superfluidtypes.MsgSuperfluidUnbondLock{Sender: sender.String()},
		&superfluidtypes.MsgSuperfluidUndelegateAndUnbondLock{Sender: sender.String()},
		&superfluidtypes.MsgLockAndSuperfluidDelegate{Sender: sender.String()},
		&superfluidtypes.MsgCreateFullRangePositionAndSuperfluidDelegate{Sender: sender.String()},
		&superfluidtypes.MsgUnPoolWhitelistedPool{Sender: sender.String()},
		&superfluidtypes.MsgUnlockAndMigrateSharesToFullRangeConcentratedPosition{Sender: sender.String()},
		&superfluidtypes.MsgAddToConcentratedLiquiditySuperfluidPosition{Sender: sender.String()},
		&superfluidtypes.MsgUnbondConvertAndStake{Sender: sender.String()},
	} {
		s.Run(sdk.MsgTypeURL(msg), func() {
			s.Require().Nil(s.App.MsgServiceRouter().Handler(msg))
			builder := cfg.NewTxBuilder()
			s.Require().NoError(builder.SetMsgs(send, msg))
			bz, err := cfg.TxEncoder()(builder.GetTx())
			s.Require().NoError(err)
			decoded, err := cfg.TxDecoder()(bz)
			s.Require().NoError(err)
			s.Require().Equal(send, decoded.GetMsgs()[0])
			s.Require().IsType(msg, decoded.GetMsgs()[1])
			resp, err := s.App.CheckTx(&abci.RequestCheckTx{Tx: bz})
			s.Require().NoError(err)
			s.Require().NotZero(resp.Code)
			s.Require().Contains(resp.Log, "no message handler found")
		})
	}
}
