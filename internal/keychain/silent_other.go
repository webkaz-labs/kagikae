//go:build !darwin

package keychain

import "github.com/webkaz-labs/kagikae/internal/l10n"

func ReadLoginSilently(path, service, account string) ([]byte, bool, error) {
	return nil, false, l10n.Errorf("silent Keychain reads are unavailable on this platform")
}

func HasLoginItemSilently(path, service, account string) (bool, error) {
	return false, l10n.Errorf("silent Keychain reads are unavailable on this platform")
}

func ObserveLoginItemRevision(path, service, account string) (LoginItemRevision, error) {
	return LoginItemRevision{}, errLoginItemRevision
}

func observeLoginItem(path, service, account string) (LoginItemRevision, bool, error) {
	return LoginItemRevision{}, false, errLoginItemRevision
}
