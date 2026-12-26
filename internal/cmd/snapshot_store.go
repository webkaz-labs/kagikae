package cmd

// Writing a saved login: the one place that decides, under a lock, whether a copy of a
// login may replace the account's snapshot.

import (
	"context"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// snapshotLockWait is how long a command tries the busy snapshot lock of one account.
const snapshotLockWait = 2 * time.Second

type snapshotWaitKey struct{}

// withOneSnapshotWait returns a context whose saves share one snapshotLockWait, for a
// caller that holds a lock others wait for.
func withOneSnapshotWait(ctx context.Context) context.Context {
	left := snapshotLockWait
	return context.WithValue(ctx, snapshotWaitKey{}, &left)
}

// acquireSnapshotLock takes the lock under which tool/accountName's snapshot is read,
// compared and written. It is the innermost lock: its holder takes no other one, except a
// rename, which holds those of both its names. A tool whose copies kae does not order has
// none.
//
// The name is folded, so two accounts whose names differ only in case share the lock on
// every file system.
func (app *App) acquireSnapshotLock(ctx context.Context, tool, accountName string) (held *lock.Lock, err error) {
	if !rotatesSingleUse(tool) {
		return nil, nil
	}
	left, shared := ctx.Value(snapshotWaitKey{}).(*time.Duration)
	if !shared {
		own := snapshotLockWait
		left = &own
	}
	_, err = app.retryBusy(ctx, left, func() error {
		held, err = app.acquireNamedLock("snapshot-"+tool+"-"+strings.ToLower(accountName),
			"another kae process is saving the login of %s/%s; retry shortly", tool, accountName)
		return err
	})
	return held, err
}

// snapshotSave is what became of a login offered to a snapshot.
type snapshotSave uint8

const (
	// snapshotSaveFailed: the snapshot may lack the login, so its copy must stay.
	snapshotSaveFailed snapshotSave = iota
	snapshotSaved
	// snapshotAlreadyLater: the snapshot holds this login or a later one.
	snapshotAlreadyLater
)

// saveLaterLogin saves live, a login of acc, as tool/accountName's snapshot credential
// when it is later than the one saved there, and returns the login the snapshot then
// holds; a failure returns live.
//
// The caller read acc and compared the two before the lock, so both are read again
// under it: another kae may have saved a later login, renamed the account or captured
// another one under its name meanwhile. Every writer decides here, or as persistSnapshot
// and a rename do under the same lock, so a snapshot never goes back to an older login and
// a copy found to be no later may be deleted after the lock is released.
func (app *App) saveLaterLogin(ctx context.Context, be secret.Backend, tool, accountName string,
	acc account.Account, live []byte,
) (newest []byte, result snapshotSave, err error) {
	held, err := app.acquireSnapshotLock(ctx, tool, accountName)
	if err != nil {
		return live, snapshotSaveFailed, err
	}
	defer held.Release()
	return app.saveLaterLoginLocked(ctx, be, tool, accountName, acc, live)
}

func (app *App) saveLaterLoginLocked(ctx context.Context, be secret.Backend, tool, accountName string,
	acc account.Account, live []byte,
) (newest []byte, result snapshotSave, err error) {
	artName := credentialArtifactName(tool)
	secret.Forget(ctx, acc.Artifacts[artName].SecretRef)
	current, saved, _, err := app.snapshotCredential(ctx, be, tool, accountName, artName)
	if err != nil {
		return live, snapshotSaveFailed, err
	}
	if current.ClaudeIdentityDigest != acc.ClaudeIdentityDigest {
		return live, snapshotSaveFailed, errf(constants.ExitUnsafeRefused,
			"another kae process captured another login as %s/%s meanwhile", tool, accountName)
	}
	if !supersedes(freshnessOf(tool, live), freshnessOf(tool, saved)) {
		return saved, snapshotAlreadyLater, nil
	}
	if err := be.Set(ctx, current.Artifacts[artName].SecretRef, live); err != nil {
		return live, snapshotSaveFailed, err
	}
	app.recordHarvestTime(tool, accountName)
	return live, snapshotSaved, nil
}

// refuseOlderCapture refuses to replace tool/accountName's saved login by credential, a
// login read before the snapshot lock was held, when the saved one is later: another kae
// saved it meanwhile. It is recaptureWouldDowngrade's comparison, asked again under the
// lock. A name that is not registered holds no login to keep, and a saved login kae cannot
// read is replaced, as that comparison lets it be.
func (app *App) refuseOlderCapture(ctx context.Context, be secret.Backend, tool, accountName string, credential []byte) error {
	if !rotatesSingleUse(tool) {
		return nil
	}
	acc, found, err := account.Load(app.Paths.AccountDir(tool, accountName))
	if err != nil || !found {
		return err
	}
	artName := credentialArtifactName(tool)
	secret.Forget(ctx, acc.Artifacts[artName].SecretRef)
	saved, ok := storedPayload(ctx, be, acc, artName)
	if !ok || !supersedes(freshnessOf(tool, saved), freshnessOf(tool, credential)) {
		return nil
	}
	return errf(constants.ExitUnsafeRefused,
		"another kae process saved a later %s login of %s/%s meanwhile, and kae kept it", tool, tool, accountName)
}
