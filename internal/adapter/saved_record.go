package adapter

import (
	"errors"
	"io/fs"
	"syscall"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// SavedRecordState is the answer of a lookup for a tool's saved conversation
// record, which tests path existence only (docs/SECURITY.md § Resume record
// lookup). Its values are the JSON tokens of the resume preview.
type SavedRecordState string

const (
	SavedRecordAbsent  SavedRecordState = constants.RunConversationRecordAbsent
	SavedRecordPresent SavedRecordState = constants.RunConversationRecordPresent
	// SavedRecordUnknown means the lookup failed, met a record that is not a
	// regular file, or stopped at its bound before it could tell.
	SavedRecordUnknown SavedRecordState = constants.RunConversationRecordUnknown
)

// MissingPath reports whether err from a path lookup means that the path does
// not exist, including a component on the way that is not a directory.
func MissingPath(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}
