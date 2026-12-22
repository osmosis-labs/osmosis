// Package types holds what is left of the x/superfluid module, which was
// removed in v34.
//
// Historical x/gov proposals stored on mainnet wrap three superfluid gov
// v1beta1 Content types in a MsgExecLegacyContent. x/gov unpacks every stored
// proposal in its Proposals query and in genesis export, so those types stay
// registered with the InterfaceRegistry (see RegisterInterfaces). They are
// decode-only: ValidateBasic always fails, their proposal types are not
// registered with x/gov and no gov route handles them, so a new proposal
// holding one is rejected and can never be executed.
//
// Historical transactions still decode through sdk.Msg registrations.
// No superfluid message handler is installed, so these messages cannot execute.
package types
