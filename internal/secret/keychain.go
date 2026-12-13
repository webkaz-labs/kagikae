package secret

import (
	"context"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// keychainBackend stores entries as macOS Keychain generic passwords:
// service "kagikae", account = key. Values are base64 so the security CLI
// always round-trips them as printable ASCII.
type keychainBackend struct{ run proc.Runner }

func (keychainBackend) Name() string { return BackendKeychain }

func (b keychainBackend) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if err := validateKey(key); err != nil {
		return nil, false, err
	}
	res := b.run.Run(ctx, runner.ProcCommand(runner.SystemDir, "security",
		"find-generic-password", "-s", Service, "-a", key, "-w"))
	if err := runner.ProcFailure(res); err != nil {
		return nil, false, l10n.Errorf("security find-generic-password failed: %w", err)
	}
	if res.Code != 0 {
		if strings.Contains(res.Stderr, keychain.NotFoundMarker) {
			return nil, false, nil
		}
		return nil, false, l10n.Errorf("security find-generic-password failed (exit %d)", res.Code)
	}
	value, err := decodePayload(BackendKeychain, key, res.Stdout)
	if err != nil {
		return nil, false, err
	}
	return value, true, nil
}

func (b keychainBackend) Set(ctx context.Context, key string, value []byte) error {
	if err := validateKey(key); err != nil {
		return err
	}
	res := b.run.Run(ctx, runner.ProcCommand(runner.SystemDir, "security",
		"add-generic-password", "-U", "-s", Service, "-a", key, "-w", encodePayload(value)))
	if err := runner.ProcFailure(res); err != nil {
		return l10n.Errorf("security add-generic-password failed: %w", err)
	}
	if res.Code != 0 {
		return l10n.Errorf("security add-generic-password failed (exit %d): %s", res.Code, runner.Snippet(res.Stderr))
	}
	return nil
}

func (b keychainBackend) Delete(ctx context.Context, key string) error {
	if err := validateKey(key); err != nil {
		return err
	}
	res := b.run.Run(ctx, runner.ProcCommand(runner.SystemDir, "security",
		"delete-generic-password", "-s", Service, "-a", key))
	if err := runner.ProcFailure(res); err != nil {
		return l10n.Errorf("security delete-generic-password failed: %w", err)
	}
	if res.Code != 0 && !strings.Contains(res.Stderr, keychain.NotFoundMarker) {
		return l10n.Errorf("security delete-generic-password failed (exit %d)", res.Code)
	}
	return nil
}
