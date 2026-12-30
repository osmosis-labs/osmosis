package types

import (
	"errors"
	"fmt"

	govtypesv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1beta1"
)

// Proposal types the superfluid proposals reported while x/superfluid existed.
// They are deliberately not passed to govtypesv1.RegisterProposalType, so the
// v1beta1 MsgSubmitProposal path rejects them.
const (
	ProposalTypeSetSuperfluidAssets    = "SetSuperfluidAssets"
	ProposalTypeRemoveSuperfluidAssets = "RemoveSuperfluidAssets"
	ProposalTypeUpdateUnpoolWhitelist  = "UpdateUnpoolWhitelist"
)

// ErrSuperfluidProposalRemoved is returned by ValidateBasic of every superfluid
// proposal.
var ErrSuperfluidProposalRemoved = errors.New("x/superfluid was removed in v34; superfluid proposals are no longer supported")

var (
	_ govtypesv1.Content = &SetSuperfluidAssetsProposal{}
	_ govtypesv1.Content = &RemoveSuperfluidAssetsProposal{}
	_ govtypesv1.Content = &UpdateUnpoolWhiteListProposal{}
)

// GetTitle gets the title of the proposal.
func (p *SetSuperfluidAssetsProposal) GetTitle() string { return p.Title }

// GetDescription gets the description of the proposal.
func (p *SetSuperfluidAssetsProposal) GetDescription() string { return p.Description }

// ProposalRoute returns the router key the proposal used while it was supported.
func (p *SetSuperfluidAssetsProposal) ProposalRoute() string { return RouterKey }

// ProposalType returns the type the proposal reported while it was supported.
func (p *SetSuperfluidAssetsProposal) ProposalType() string {
	return ProposalTypeSetSuperfluidAssets
}

// ValidateBasic always fails: x/superfluid was removed.
func (p *SetSuperfluidAssetsProposal) ValidateBasic() error { return ErrSuperfluidProposalRemoved }

// String returns a string containing the proposal.
func (p SetSuperfluidAssetsProposal) String() string {
	return fmt.Sprintf(`Set Superfluid Assets Proposal:
	Title:       %s
	Description: %s
	Assets:     %+v
  `, p.Title, p.Description, p.Assets)
}

// GetTitle gets the title of the proposal.
func (p *RemoveSuperfluidAssetsProposal) GetTitle() string { return p.Title }

// GetDescription gets the description of the proposal.
func (p *RemoveSuperfluidAssetsProposal) GetDescription() string { return p.Description }

// ProposalRoute returns the router key the proposal used while it was supported.
func (p *RemoveSuperfluidAssetsProposal) ProposalRoute() string { return RouterKey }

// ProposalType returns the type the proposal reported while it was supported.
func (p *RemoveSuperfluidAssetsProposal) ProposalType() string {
	return ProposalTypeRemoveSuperfluidAssets
}

// ValidateBasic always fails: x/superfluid was removed.
func (p *RemoveSuperfluidAssetsProposal) ValidateBasic() error { return ErrSuperfluidProposalRemoved }

// String returns a string containing the proposal.
func (p RemoveSuperfluidAssetsProposal) String() string {
	return fmt.Sprintf(`Remove Superfluid Assets Proposal:
  Title:       %s
  Description: %s
  SuperfluidAssetDenoms:     %+v
`, p.Title, p.Description, p.SuperfluidAssetDenoms)
}

// GetTitle gets the title of the proposal.
func (p *UpdateUnpoolWhiteListProposal) GetTitle() string { return p.Title }

// GetDescription gets the description of the proposal.
func (p *UpdateUnpoolWhiteListProposal) GetDescription() string { return p.Description }

// ProposalRoute returns the router key the proposal used while it was supported.
func (p *UpdateUnpoolWhiteListProposal) ProposalRoute() string { return RouterKey }

// ProposalType returns the type the proposal reported while it was supported.
func (p *UpdateUnpoolWhiteListProposal) ProposalType() string {
	return ProposalTypeUpdateUnpoolWhitelist
}

// ValidateBasic always fails: x/superfluid was removed.
func (p *UpdateUnpoolWhiteListProposal) ValidateBasic() error { return ErrSuperfluidProposalRemoved }

// String returns a string containing the proposal.
func (p UpdateUnpoolWhiteListProposal) String() string {
	return fmt.Sprintf(`Update Unpool Whitelist Assets Proposal:
	Title:       %s
	Description: %s
	Pool Ids:     %+v
	IsOverwrite:  %t
  `, p.Title, p.Description, p.Ids, p.IsOverwrite)
}
