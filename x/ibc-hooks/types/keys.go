package types

const (
	ModuleName = "ibchooks"
	RouterKey  = ModuleName
	StoreKey   = "hooks-for-ibc" // not using the module name because of collisions with key "ibc"

	IBCCallbackKey = "ibc_callback"
	IBCAsyncAckKey = "ibc_async_ack"

	MsgEmitAckKey           = "emit_ack"
	AttributeSender         = "sender"
	AttributeChannel        = "channel"
	AttributePacketSequence = "sequence"

	SenderPrefix = "ibc-wasm-hook-intermediary"

	// CallbackGasLimit is the most gas an ibc_callback contract may use when it is told about an
	// acknowledgement or a timeout. It is part of consensus: whether a callback runs out of gas, and so
	// whether its writes are kept, must not depend on anything a node or relayer chooses.
	CallbackGasLimit uint64 = 5_000_000

	EventTypeAckCallbackError     = "ibc-acknowledgement-callback-error"
	EventTypeTimeoutCallbackError = "ibc-timeout-callback-error"
)
