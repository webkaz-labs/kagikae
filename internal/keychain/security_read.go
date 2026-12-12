package keychain

import (
	"context"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// SecurityReadLimit bounds one password read through /usr/bin/security. The
// live read of the selected Claude login took 0.019 s attended and from a
// LaunchAgent (docs/ACCEPTANCE.md § Silent read of the selected managed login
// item). Three seconds leaves a margin of more than a hundredfold for a cold
// start or a busy securityd, while a dialog, which the command cannot refuse,
// holds a renewal attempt (claudeRenewalBudget, 45 s) for at most this long.
const SecurityReadLimit = 3 * time.Second

// securityBinary is the only route: never a PATH lookup.
const securityBinary = "/usr/bin/security"

// securityMaxOutput bounds the captured password: the in-process reader's
// payload limit, doubled for the hex form, plus the trailing newline.
const securityMaxOutput = 2<<20 + 1

var errSecurityRead = l10n.Errorf("could not verify a read of the exact Keychain item through /usr/bin/security")

// ReadLoginThroughSecurity reads the password of one exact item through
// /usr/bin/security, whose path the item's ACL trusts when the client created
// it through the same command. The in-process silent reader first verifies
// the login Keychain route and a unique match from the item's metadata, then
// the command reads only that file, and the reader verifies the same item
// revision afterwards. No match returns found false. A dialog cannot be
// refused: the read ends at SecurityReadLimit, and a timeout, a non-zero exit
// or a changed revision returns an error without the path, address, output or
// stderr.
func ReadLoginThroughSecurity(ctx context.Context, path, service, account string) ([]byte, bool, error) {
	return readThroughSecurity(ctx, runner.Default, observeLoginItem, SecurityReadLimit, path, service, account)
}

func readThroughSecurity(ctx context.Context, run runner.Runner,
	observe func(path, service, account string) (LoginItemRevision, bool, error),
	limit time.Duration, path, service, account string,
) ([]byte, bool, error) {
	if ctx.Err() != nil {
		return nil, false, errSecurityRead
	}
	before, found, err := observe(path, service, account)
	if err != nil {
		return nil, false, err
	}
	if !found {
		return nil, false, nil
	}
	read, stop := context.WithTimeout(ctx, limit)
	stdout, _, code := run.Run(read, securityBinary, "find-generic-password", "-s", service, "-a", account, "-w", path)
	expired := read.Err() != nil
	stop()
	if expired || code != 0 || len(stdout) > securityMaxOutput {
		return nil, false, errSecurityRead
	}
	raw, _ := strings.CutSuffix(stdout, "\n")
	payload := []byte(raw)
	if decoded, ok := decodeHexPayload(raw); ok {
		payload = decoded
	}
	if len(payload) == 0 {
		return nil, false, errSecurityRead
	}
	after, found, err := observe(path, service, account)
	if err != nil || !found || after.Identity != before.Identity || !after.Modified.Equal(before.Modified) || ctx.Err() != nil {
		clear(payload)
		return nil, false, errSecurityRead
	}
	return payload, true, nil
}
