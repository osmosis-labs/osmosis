package types

import (
	cdctypes "github.com/cosmos/cosmos-sdk/codec/types"
	govtypesv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1beta1"
)

// RegisterInterfaces registers the decode-only superfluid gov v1beta1 Content
// types, so historical x/gov proposals that hold them can still be unpacked by
// x/gov queries and genesis export. Without this registration x/gov fails to
// decode those proposals, and its Proposals query fails on them.
//
// Nothing else is registered: every x/superfluid message was removed in v34
// and can no longer be decoded from a transaction.
func RegisterInterfaces(registry cdctypes.InterfaceRegistry) {
	registry.RegisterImplementations(
		(*govtypesv1.Content)(nil),
		&SetSuperfluidAssetsProposal{},
		&RemoveSuperfluidAssetsProposal{},
		&UpdateUnpoolWhiteListProposal{},
	)
}
