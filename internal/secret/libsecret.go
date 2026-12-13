package secret

import (
	"context"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// libsecretBackend stores entries via secret-tool (Secret Service / KWallet).
// Attributes: service=kagikae, key=<key>. The payload is passed via stdin on
// store, never argv. secret-tool exits 1 both for "not found" and real
// errors; non-empty stderr is treated as the error discriminator.
type libsecretBackend struct{ run proc.Runner }

func (libsecretBackend) Name() string { return BackendLibsecret }

func (b libsecretBackend) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if err := validateKey(key); err != nil {
		return nil, false, err
	}
	res := b.run.Run(ctx, runner.ProcCommand(runner.SystemDir, "secret-tool",
		"lookup", "service", Service, "key", key))
	if err := runner.ProcFailure(res); err != nil {
		return nil, false, l10n.Errorf("secret-tool lookup failed: %w", err)
	}
	if res.Code != 0 {
		if strings.TrimSpace(res.Stderr) == "" {
			return nil, false, nil
		}
		return nil, false, l10n.Errorf("secret-tool lookup failed (exit %d): %s", res.Code, runner.Snippet(res.Stderr))
	}
	value, err := decodePayload(BackendLibsecret, key, res.Stdout)
	if err != nil {
		return nil, false, err
	}
	return value, true, nil
}

func (b libsecretBackend) Set(ctx context.Context, key string, value []byte) error {
	if err := validateKey(key); err != nil {
		return err
	}
	req := runner.ProcCommand(runner.SystemDir, "secret-tool",
		"store", "--label", Service+"/"+key, "service", Service, "key", key)
	req.Stdin = strings.NewReader(encodePayload(value))
	res := b.run.Run(ctx, req)
	if err := runner.ProcFailure(res); err != nil {
		return l10n.Errorf("secret-tool store failed: %w", err)
	}
	if res.Code != 0 {
		return l10n.Errorf("secret-tool store failed (exit %d): %s", res.Code, runner.Snippet(res.Stderr))
	}
	return nil
}

func (b libsecretBackend) Delete(ctx context.Context, key string) error {
	if err := validateKey(key); err != nil {
		return err
	}
	res := b.run.Run(ctx, runner.ProcCommand(runner.SystemDir, "secret-tool",
		"clear", "service", Service, "key", key))
	if err := runner.ProcFailure(res); err != nil {
		return l10n.Errorf("secret-tool clear failed: %w", err)
	}
	if res.Code != 0 && strings.TrimSpace(res.Stderr) != "" {
		return l10n.Errorf("secret-tool clear failed (exit %d): %s", res.Code, runner.Snippet(res.Stderr))
	}
	return nil
}

// Keys lists every stored key via `secret-tool search --all`, parsing the
// `attribute.key` lines. The search output also carries `secret = ...` lines;
// only attribute.key is read and the raw output is never logged, so no secret
// value leaks (docs/SECURITY.md). A non-zero exit with empty stderr means no
// items are stored.
func (b libsecretBackend) Keys(ctx context.Context) ([]string, error) {
	res := b.run.Run(ctx, runner.ProcCommand(runner.SystemDir, "secret-tool",
		"search", "--all", "service", Service))
	if err := runner.ProcFailure(res); err != nil {
		return nil, l10n.Errorf("secret-tool search failed: %w", err)
	}
	if res.Code != 0 {
		if strings.TrimSpace(res.Stderr) == "" {
			return nil, nil
		}
		return nil, l10n.Errorf("secret-tool search failed (exit %d): %s", res.Code, runner.Snippet(res.Stderr))
	}
	var keys []string
	for line := range strings.SplitSeq(res.Stdout, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "attribute.key = "); ok {
			keys = append(keys, v)
		}
	}
	return keys, nil
}
