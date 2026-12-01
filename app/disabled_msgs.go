package app

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
)

// disabledMsgTypeURLs are the messages that the chain no longer executes.
//
// Clawback vesting account creation is disabled. MsgClawback is still allowed, so funders of
// existing clawback vesting accounts keep their clawback right.
var disabledMsgTypeURLs = map[string]struct{}{
	sdk.MsgTypeURL(&vestingtypes.MsgCreateClawbackVestingAccount{}): {},
}

// disabledMsgsCircuitBreaker rejects the messages in disabledMsgTypeURLs.
//
// It is set on the message service router, which every message passes through before reaching its
// msg server: transaction messages (on both the classic and the smart account ante paths), messages
// nested in authz MsgExec, messages dispatched by CosmWasm contracts, interchain account host
// messages and governance proposal messages. An ante decorator would only see transaction messages.
type disabledMsgsCircuitBreaker struct{}

func (disabledMsgsCircuitBreaker) IsAllowed(_ context.Context, typeURL string) (bool, error) {
	_, disabled := disabledMsgTypeURLs[typeURL]
	return !disabled, nil
}
