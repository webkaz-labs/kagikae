package adapter

// SavedRecordState is the answer of a lookup for a tool's saved conversation
// record, which tests path existence only (docs/SECURITY.md § Resume record
// lookup).
type SavedRecordState int

const (
	SavedRecordAbsent SavedRecordState = iota
	SavedRecordPresent
	// SavedRecordUnknown means the lookup failed or stopped at its bound before
	// it could tell.
	SavedRecordUnknown
)
