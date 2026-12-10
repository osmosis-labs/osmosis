package types

import (
	fmt "fmt"
	"strconv"

	"github.com/cosmos/cosmos-sdk/telemetry"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/hashicorp/go-metrics"

	"github.com/osmosis-labs/osmosis/osmoutils"
)

type EpochHooks interface {
	// the first block whose timestamp is after the duration is counted as the end of the epoch
	AfterEpochEnd(ctx sdk.Context, epochIdentifier string, epochNumber int64) error
	// new epoch is next block of epoch end block
	BeforeEpochStart(ctx sdk.Context, epochIdentifier string, epochNumber int64) error
	// Returns the name of the module implementing epoch hook.
	GetModuleName() string
}

const (
	// flag indicating whether this is a before epoch hook
	isBeforeEpoch = true
)

var _ EpochHooks = MultiEpochHooks{}

// combine multiple gamm hooks, all hook functions are run in array sequence.
type MultiEpochHooks []EpochHooks

// GetModuleName implements EpochHooks.
func (MultiEpochHooks) GetModuleName() string {
	return ModuleName
}

func NewMultiEpochHooks(hooks ...EpochHooks) MultiEpochHooks {
	return hooks
}

// AfterEpochEnd is called when epoch is going to be ended, epochNumber is the number of epoch that is ending.
func (h MultiEpochHooks) AfterEpochEnd(ctx sdk.Context, epochIdentifier string, epochNumber int64) error {
	for _, hook := range h {
		panicCatchingEpochHook(ctx, hook.AfterEpochEnd, epochIdentifier, epochNumber, hook.GetModuleName(), !isBeforeEpoch)
	}
	return nil
}

// BeforeEpochStart is called when epoch is going to be started, epochNumber is the number of epoch that is starting.
func (h MultiEpochHooks) BeforeEpochStart(ctx sdk.Context, epochIdentifier string, epochNumber int64) error {
	for _, hook := range h {
		panicCatchingEpochHook(ctx, hook.BeforeEpochStart, epochIdentifier, epochNumber, hook.GetModuleName(), isBeforeEpoch)
	}
	return nil
}

func panicCatchingEpochHook(
	ctx sdk.Context,
	hookFn func(ctx sdk.Context, epochIdentifier string, epochNumber int64) error,
	epochIdentifier string,
	epochNumber int64,
	moduleName string,
	isBeforeEpoch bool,
) {
	wrappedHookFn := func(ctx sdk.Context) error {
		return hookFn(ctx, epochIdentifier, epochNumber)
	}
	err := osmoutils.ApplyFuncIfNoError(ctx, wrappedHookFn)
	if err != nil {
		telemetry.IncrCounterWithLabels([]string{}, 1, []metrics.Label{
			{
				Name:  "module_name",
				Value: moduleName,
			},
			{
				Name:  "error",
				Value: err.Error(),
			},
			{
				Name:  "is_before_hook",
				Value: strconv.FormatBool(isBeforeEpoch),
			},
		})

		ctx.Logger().Error(fmt.Sprintf("error in epoch hook %v", err),
			"module", moduleName, "identifier", epochIdentifier, "epoch_number", epochNumber, "is_before_hook", isBeforeEpoch)
		ctx.EventManager().EmitEvent(sdk.NewEvent(
			EventTypeEpochHookFailed,
			sdk.NewAttribute(AttributeModule, moduleName),
			sdk.NewAttribute(AttributeIdentifier, epochIdentifier),
			sdk.NewAttribute(AttributeEpochNumber, strconv.FormatInt(epochNumber, 10)),
			sdk.NewAttribute(AttributeIsBeforeHook, strconv.FormatBool(isBeforeEpoch)),
			sdk.NewAttribute(AttributeError, err.Error()),
		))
	}
}
