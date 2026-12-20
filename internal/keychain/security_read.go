package keychain

import (
	"context"
	"time"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// SecurityReadLimit bounds one password read through SecurityPath. It is two
// orders of magnitude above the read of the selected managed login item
// measured at 0.019 s through /usr/bin/security (2026-12-13), so only a dialog or a stalled
// securityd reaches it, and a renewal attempt's reads still end well inside
// the renewal budget.
const SecurityReadLimit = 3 * time.Second

// SecurityPath is the absolute security command for reads that must not
// resolve it through PATH.
const SecurityPath = "/usr/bin/security"

// securityMaxOutput bounds the captured password: the in-process reader's
// payload limit, doubled for the hex form, plus the trailing newline.
const securityMaxOutput = 2<<20 + 1

var errSecurityRead = l10n.Errorf("could not verify a read of the exact Keychain item through /usr/bin/security")

// ReadLoginThroughSecurity reads the password of one exact item through
// SecurityPath, whose path the item's ACL trusts when the client created it
// through the same command. The in-process silent reader first verifies the
// login Keychain route and a unique match from the item's metadata; an empty
// search is an error because it cannot prove absence. The command then reads
// only that file, and the reader verifies the same item revision afterwards.
// A dialog cannot be refused: the read ends at SecurityReadLimit, and a
// timeout, a non-zero exit or a changed revision returns an error without
// the path, address, output or stderr. found is true whenever err is nil.
func (k Keychain) ReadLoginThroughSecurity(ctx context.Context, path, service, account string) (payload []byte, found bool, err error) {
	if err := k.ready(); err != nil {
		return nil, false, err
	}
	return readThroughSecurity(ctx, k.Run, ObserveLoginItemRevision, SecurityReadLimit, path, service, account)
}

func readThroughSecurity(ctx context.Context, run proc.Runner,
	observe func(path, service, account string) (LoginItemRevision, error),
	limit time.Duration, path, service, account string,
) ([]byte, bool, error) {
	if ctx.Err() != nil {
		return nil, false, errSecurityRead
	}
	before, err := observe(path, service, account)
	if err != nil {
		return nil, false, err
	}
	read, stop := context.WithTimeout(ctx, limit)
	res := run.Run(read, runner.ProcCommand(runner.SystemDir, SecurityPath, "find-generic-password", "-s", service, "-a", account, "-w", path))
	stdout := res.Stdout
	expired := read.Err() != nil
	stop()
	if expired || res.Code != 0 || runner.ProcFailure(res) != nil || len(stdout) > securityMaxOutput {
		return nil, false, errSecurityRead
	}
	payload := parseSecurityPassword(stdout)
	if len(payload) == 0 {
		return nil, false, errSecurityRead
	}
	after, err := observe(path, service, account)
	if err != nil || after.Identity != before.Identity || !after.Modified.Equal(before.Modified) || ctx.Err() != nil {
		clear(payload)
		return nil, false, errSecurityRead
	}
	return payload, true, nil
}
