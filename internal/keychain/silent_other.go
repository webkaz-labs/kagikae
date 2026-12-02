//go:build !darwin

package keychain

import "github.com/webkaz-labs/kagikae/internal/l10n"

func ReadLoginSilently(path, service, account string) ([]byte, bool, error) {
	return nil, false, l10n.Errorf("silent Keychain reads are unavailable on this platform")
}
