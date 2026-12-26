package cmd

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

const (
	reloginWatchRetryFile   = "relogin-watch-retry.json"
	reloginWatchBrowserFile = "relogin-watch-browser.json"
	reloginWatchRetryLock   = "relogin-watch-retry"
	reloginWatchRetryLimit  = 64 << 10
	reloginWatchRetryWait   = 15 * time.Minute
)

type codexWatchRetries struct {
	SchemaVersion       int                  `json:"schema_version"`
	AttemptedAt         map[string]time.Time `json:"attempted_at"`
	BrowserTarget       map[string]string    `json:"browser_target,omitempty"`
	ClaudeBrowserTarget map[string]string    `json:"claude_browser_target,omitempty"`
}

// browserTargets are the browser handoffs of tool's accounts.
func (retries *codexWatchRetries) browserTargets(tool string) *map[string]string {
	if tool == constants.ToolClaude {
		return &retries.ClaudeBrowserTarget
	}
	return &retries.BrowserTarget
}

func (retries codexWatchRetries) waiting(name string, now time.Time) bool {
	at, recorded := retries.AttemptedAt[name]
	return recorded && now.Before(at.Add(reloginWatchRetryWait))
}

func (app *App) readCodexWatchRetries(ctx context.Context) (codexWatchRetries, error) {
	return app.readWatchRetries(ctx, reloginWatchRetryFile)
}

func (app *App) readWatchRetries(ctx context.Context, filename string) (codexWatchRetries, error) {
	dir, err := filepath.EvalSymlinks(app.Paths.StateDir)
	if err != nil {
		return codexWatchRetries{}, err
	}
	var source quotaSourceFile
	return decodeCodexWatchRetries(source.read(ctx, filepath.Join(dir, filename), true))
}

func decodeCodexWatchRetries(raw []byte, err error) (codexWatchRetries, error) {
	var retries codexWatchRetries
	if err != nil {
		return retries, err
	}
	if len(raw) > reloginWatchRetryLimit || json.Unmarshal(raw, &retries, json.RejectUnknownMembers(true)) != nil ||
		retries.SchemaVersion != constants.SchemaVersion || retries.AttemptedAt == nil {
		return codexWatchRetries{}, fs.ErrInvalid
	}
	for name, at := range retries.AttemptedAt {
		if !config.ValidFileName(name) || at.IsZero() {
			return codexWatchRetries{}, fs.ErrInvalid
		}
	}
	for _, targets := range []map[string]string{retries.BrowserTarget, retries.ClaudeBrowserTarget} {
		for name, target := range targets {
			if !config.ValidFileName(name) || !validDedicatedChromeHex(target, 32) {
				return retries, fs.ErrInvalid
			}
		}
	}
	return retries, nil
}

// Resolve configured aliases and check the existing directory before creating
// missing descendants. A dangling alias cannot serve as a state directory.
func resolveCodexWatchRetryDir(ctx context.Context, dir string) (string, error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || dir == "/" {
		return "", quotaSourceUnsafe
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if errors.Is(err, fs.ErrNotExist) {
		if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
			return "", quotaSourceUnsafe
		}
		parent, err := resolveCodexWatchRetryDir(ctx, filepath.Dir(dir))
		if err != nil {
			return "", err
		}
		return filepath.Join(parent, filepath.Base(dir)), nil
	}
	if err != nil {
		return "", err
	}
	var source quotaSourceFile
	fd, _, err := source.openParent(ctx, filepath.Join(resolved, reloginWatchRetryFile))
	if err != nil {
		return "", err
	}
	unix.Close(fd)
	return resolved, nil
}

// The runtime locks can create the state tree before the first reservation.
// Sync user-owned ancestor entries, including above a system-owned directory.
func syncCodexWatchRetryAncestors(dir string, lstat func(string, *unix.Stat_t) error) error {
	for parent := filepath.Dir(dir); parent != "/"; parent = filepath.Dir(parent) {
		var info unix.Stat_t
		if err := lstat(parent, &info); err != nil {
			return err
		}
		if info.Mode&unix.S_IFMT != unix.S_IFDIR {
			return quotaSourceUnsafe
		}
		if !quotaSourceParentOwned(info) {
			if int(info.Uid) == os.Geteuid() {
				return quotaSourceUnsafe
			}
			continue
		}
		if err := patch.SyncDir(filepath.Dir(parent)); err != nil {
			return err
		}
	}
	return nil
}

// Eligibility only writes when it must rebase a future timestamp. The final
// reservation always reloads under the state-directory lock.
func (app *App) codexWatchRetryStatus(ctx context.Context, name string, now time.Time) string {
	retries, err := app.readCodexWatchRetries(ctx)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return constants.ReloginWatchUnavailable
	}
	if !retries.waiting(name, now) {
		return ""
	}
	if retries.AttemptedAt[name].After(now) {
		return app.updateCodexWatchRetries(ctx, name, false)
	}
	return constants.ReloginWatchRetryLater
}

func (app *App) updateCodexWatchRetries(ctx context.Context, name string, reserve bool) string {
	return app.updateWatchRetryCooldown(ctx, reloginWatchRetryFile, name, reserve)
}

func (app *App) updateWatchRetryCooldown(ctx context.Context, filename, name string, reserve bool) string {
	unavailable := constants.ReloginWatchUnavailable
	if ctx.Err() != nil || !config.ValidFileName(name) {
		return unavailable
	}
	return app.changeWatchRetries(ctx, filename, func(retries *codexWatchRetries) (string, bool) {
		now := app.Now().UTC()
		rebased := false
		for label, at := range retries.AttemptedAt {
			switch {
			case at.After(now):
				// A backward clock adjustment must neither reopen the gate nor
				// postpone renewal beyond a new retry window.
				retries.AttemptedAt[label] = now
				rebased = true
			case !now.Before(at.Add(reloginWatchRetryWait)):
				delete(retries.AttemptedAt, label)
			}
		}
		status := ""
		if retries.waiting(name, now) {
			status = constants.ReloginWatchRetryLater
		}
		if reserve && status == "" {
			retries.AttemptedAt[name] = now
		} else if !rebased {
			return status, false
		}
		return status, true
	})
}

func (app *App) reserveWatchBrowser(ctx context.Context, tool, name, target string) string {
	if ctx.Err() != nil || !dedicatedChromeAccount(tool, name) || !validDedicatedChromeHex(target, 32) {
		return constants.ReloginWatchUnavailable
	}
	return app.changeWatchRetries(ctx, reloginWatchBrowserFile, func(retries *codexWatchRetries) (string, bool) {
		targets := retries.browserTargets(tool)
		if (*targets)[name] == target {
			return constants.ReloginWatchReloginNeeded, false
		}
		if *targets == nil {
			*targets = make(map[string]string)
		}
		(*targets)[name] = target
		return "", true
	})
}

// releaseWatchBrowser removes the handoff reserveWatchBrowser recorded for target and
// reports whether it is gone. A handoff of another target stays. It waits a moment for a
// busy record, because a handoff left behind keeps the job from trying again.
func (app *App) releaseWatchBrowser(ctx context.Context, tool, name, target string) bool {
	left := typedLockWait.state
	_, err := app.retryBusy(ctx, &left, func() error {
		switch app.changeWatchRetries(ctx, reloginWatchBrowserFile, func(retries *codexWatchRetries) (string, bool) {
			targets := *retries.browserTargets(tool)
			if targets[name] != target {
				return "", false
			}
			delete(targets, name)
			return "", true
		}) {
		case "":
			return nil
		case constants.ReloginWatchRetryLater:
			return errf(constants.ExitLockBusy, reloginWatchBusy)
		default:
			return os.ErrInvalid
		}
	})
	return err == nil
}

// dropClaudeBrowserTarget forgets name's Claude browser handoff, as when the
// rejection that asked for it was withdrawn.
func (app *App) dropClaudeBrowserTarget(ctx context.Context, name string) {
	app.changeWatchRetries(ctx, reloginWatchBrowserFile, func(retries *codexWatchRetries) (string, bool) {
		if _, ok := retries.ClaudeBrowserTarget[name]; !ok {
			return "", false
		}
		delete(retries.ClaudeBrowserTarget, name)
		return "", true
	})
}

func (app *App) changeWatchRetries(ctx context.Context, filename string, update func(*codexWatchRetries) (string, bool)) string {
	empty := func() codexWatchRetries {
		return codexWatchRetries{SchemaVersion: constants.SchemaVersion, AttemptedAt: make(map[string]time.Time)}
	}
	return changeStateRecord(ctx, app, filename, reloginWatchRetryLock, reloginWatchRetryLimit, decodeCodexWatchRetries, empty,
		func(retries *codexWatchRetries) (string, bool) {
			if filename == reloginWatchRetryFile && (retries.BrowserTarget != nil || retries.ClaudeBrowserTarget != nil) {
				return constants.ReloginWatchUnavailable, false
			}
			return update(retries)
		})
}

// changeStateRecord reads a private JSON record in the state directory under
// the adjacent lockName, applies update and durably publishes the result when
// update reports a change. It returns update's status, retry_later when the
// lock is busy or the result exceeds limit, or unavailable when the record
// cannot be read or written safely. A missing record starts from empty().
func changeStateRecord[T any](ctx context.Context, app *App, filename, lockName string, limit int,
	decode func([]byte, error) (T, error), empty func() T, update func(*T) (string, bool),
) string {
	unavailable := constants.ReloginWatchUnavailable
	dir, err := resolveCodexWatchRetryDir(ctx, app.Paths.StateDir)
	if err != nil || patch.MkdirAllDurable(dir, 0o700) != nil {
		return unavailable
	}
	var retryLock quotaSourceFile
	f, err := retryLock.open(ctx, lock.Path(dir, lockName), true, nil, true)
	if err != nil {
		return unavailable
	}
	held, err := lock.AcquireFile(f)
	if errors.Is(err, lock.ErrBusy) {
		return constants.ReloginWatchRetryLater
	}
	if err != nil {
		return unavailable
	}
	defer held.Close()
	if !retryLock.current(ctx) {
		return unavailable
	}
	var source quotaSourceFile
	record, err := decode(source.readInParent(ctx, filepath.Join(dir, filename), true, &retryLock.dir))
	missing := errors.Is(err, fs.ErrNotExist)
	switch {
	case missing:
		record = empty()
	case err != nil:
		return unavailable
	}
	status, changed := update(&record)
	if !changed {
		return status
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return unavailable
	}
	if len(raw) > limit {
		return constants.ReloginWatchRetryLater
	}
	if syncCodexWatchRetryAncestors(dir, unix.Lstat) != nil {
		return unavailable
	}
	write := patch.WriteFileAtomic
	if missing {
		write = patch.WriteFileAtomicNew
	}
	if ctx.Err() != nil || !retryLock.current(ctx) || !source.current(ctx) {
		return unavailable
	}
	if err := write(source.path, raw, 0o600); err != nil {
		return unavailable
	}
	if patch.SyncDir(dir) != nil || ctx.Err() != nil || !retryLock.current(ctx) {
		return unavailable
	}
	return status
}
