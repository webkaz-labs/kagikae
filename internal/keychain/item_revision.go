package keychain

import (
	"crypto/sha256"
	"time"

	"github.com/webkaz-labs/kagikae/internal/l10n"
)

const loginItemRevisionTime = "20060102150405Z"

// LoginItemRevision identifies an item and the last whole-second update time.
type LoginItemRevision struct {
	Identity [sha256.Size]byte
	Modified time.Time
}

var errLoginItemRevision = l10n.Errorf("could not verify the Keychain item revision")

func decodeLoginItemRevision(raw []byte) (LoginItemRevision, error) {
	if len(raw) != sha256.Size+len(loginItemRevisionTime) {
		return LoginItemRevision{}, errLoginItemRevision
	}
	modified, err := time.Parse(loginItemRevisionTime, string(raw[sha256.Size:]))
	if err != nil {
		return LoginItemRevision{}, errLoginItemRevision
	}
	return LoginItemRevision{Identity: [sha256.Size]byte(raw[:sha256.Size]), Modified: modified}, nil
}
