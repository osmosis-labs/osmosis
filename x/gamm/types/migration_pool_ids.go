package types

// MigrationPoolIDs are the IDs of the balancer pool that a migration leaves and
// the concentrated liquidity pool that it enters.
type MigrationPoolIDs struct {
	LeavingID  uint64
	EnteringID uint64
}
