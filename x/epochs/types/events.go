package types

const (
	EventTypeEpochEnd   = "epoch_end"
	EventTypeEpochStart = "epoch_start"
	// EventTypeEpochHookFailed is emitted when an epoch hook returns an error or panics, and its state changes are discarded.
	EventTypeEpochHookFailed = "epoch_hook_failed"

	AttributeEpochNumber    = "epoch_number"
	AttributeEpochStartTime = "start_time"
	AttributeModule         = "module"
	AttributeIdentifier     = "identifier"
	AttributeIsBeforeHook   = "is_before_hook"
	AttributeError          = "error"
)
