package app

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
)

// disabledMsgs lists the messages the node refuses to execute. They are rejected by the message
// service router, so every path that executes a message is covered: transactions, authz MsgExec,
// ICA host packets and CosmWasm contract dispatches. An ante decorator would only see the first.
//
// The check reads no state and charges no gas; changing this list is state machine breaking.
var disabledMsgs = map[string]struct{}{
	// Clawback vesting accounts exist only in the osmosis-labs cosmos-sdk fork. Refusing new ones
	// fixes the set of accounts that have to be migrated or re-registered before the fork can be
	// dropped. MsgClawback stays enabled so funders keep their rights over existing accounts.
	sdk.MsgTypeURL(&vestingtypes.MsgCreateClawbackVestingAccount{}): {},
}

// staticMsgCircuitBreaker is a baseapp.CircuitBreaker that refuses the messages in disabled.
type staticMsgCircuitBreaker struct {
	disabled map[string]struct{}
}

func (cb staticMsgCircuitBreaker) IsAllowed(_ context.Context, typeURL string) (bool, error) {
	_, isDisabled := cb.disabled[typeURL]
	return !isDisabled, nil
}
