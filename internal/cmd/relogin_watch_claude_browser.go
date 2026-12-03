package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
)

type claudeBrowserSchedule struct {
	allowed  func(context.Context) bool
	deadline func(context.Context, string, adapter.Env, string) (time.Time, error)
	revision func(context.Context, adapter.Env, string) (keychain.LoginItemRevision, error)
}

func (schedule *claudeBrowserSchedule) observeRevision(ctx context.Context, app *App, home string) (keychain.LoginItemRevision, error) {
	if schedule.revision == nil {
		return keychain.LoginItemRevision{}, os.ErrInvalid
	}
	before, err := schedule.revision(ctx, app.Env, home)
	if err != nil || before.Modified.IsZero() {
		return keychain.LoginItemRevision{}, os.ErrInvalid
	}
	now := app.Now()
	currentSecond := now.Truncate(time.Second)
	switch {
	case before.Modified.Before(currentSecond):
		return before, nil
	case !before.Modified.Equal(currentSecond):
		return keychain.LoginItemRevision{}, os.ErrInvalid
	}
	// Keychain records whole seconds. Read the deadline from the following
	// second so a change during that read gets a different modification time.
	timer := time.NewTimer(currentSecond.Add(time.Second).Sub(now))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return keychain.LoginItemRevision{}, ctx.Err()
	case <-timer.C:
	}
	after, err := schedule.revision(ctx, app.Env, home)
	if err != nil || after != before || !after.Modified.Before(app.Now().Truncate(time.Second)) {
		return keychain.LoginItemRevision{}, os.ErrInvalid
	}
	return after, nil
}

type claudeBrowserNotDue struct{}

func (claudeBrowserNotDue) Error() string { return "Claude browser renewal is not due" }

func (app *App) prepareScheduledClaudeBrowser(ctx context.Context, configuredData, name, previous string,
	profile *reloginChromeProfile, schedule *claudeBrowserSchedule,
) (*scheduledBrowserRelogin, time.Time, error) {
	if ctx.Err() != nil || !schedule.allowed(ctx) || previous == "" || profile == nil ||
		!profile.Dedicated || !app.reloginProfileStillSelected(profile) || !app.allowsBackgroundRelogin(profile.dedicatedID) {
		return nil, time.Time{}, claudeBrowserNotDue{}
	}
	const tool = constants.ToolClaude
	shared := app.Paths.ClaudeSharedRunDir(name)
	generation, err := app.selectedClaudeNativeGeneration(shared)
	capture, valid := app.claudeBrowserCapture(ctx, name)
	if err != nil || generation.path != previous || !valid || capture.ClaudeIdentityDigest == "" {
		return nil, time.Time{}, os.ErrInvalid
	}
	allowed := func(ctx context.Context) bool {
		if ctx.Err() != nil || !schedule.allowed(ctx) || app.checkClaudeConfiguredData(configuredData) != nil ||
			!app.reloginProfileStillSelected(profile) || !app.claudeRenewalRouting(ctx, previous) {
			return false
		}
		selected, err := app.selectedClaudeNativeGeneration(shared)
		currentCapture, valid := app.claudeBrowserCapture(ctx, name)
		return err == nil && selected.path == previous && generation.matches(selected.dir) &&
			valid && sameClaudeRenewalCapture(capture, currentCapture) &&
			claude.NativeConfigWorkspaceDigest(previous) == capture.ClaudeIdentityDigest
	}
	if !allowed(ctx) {
		return nil, time.Time{}, os.ErrInvalid
	}
	target := claudeWatchBrowserTarget(profile, previous)
	reservations, err := app.readWatchRetries(ctx, reloginWatchBrowserFile)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, time.Time{}, err
	}
	if reservations.ClaudeBrowserTarget[name] == target {
		return nil, time.Time{}, errScheduledBrowserApproval
	}
	now := app.Now()
	if reservations.waiting(name, now) && !reservations.AttemptedAt[name].After(now) {
		return nil, time.Time{}, errReloginWatchPending
	}
	binary, err := app.claudeBrowserExecutable(ctx)
	if err != nil {
		return nil, time.Time{}, err
	}
	deadline, err := schedule.deadline(ctx, binary, app.Env, previous)
	if err != nil || !allowed(ctx) {
		return nil, time.Time{}, os.ErrInvalid
	}
	if deadline.IsZero() || deadline.After(app.Now().Add(reloginLeadTime)) {
		return nil, time.Time{}, claudeBrowserNotDue{}
	}
	if status := app.updateWatchRetryCooldown(ctx, reloginWatchBrowserFile, name, true); status != "" {
		return nil, time.Time{}, errReloginWatchPending
	}
	reserve := func(ctx context.Context) error {
		switch app.reserveWatchBrowser(ctx, tool, name, target) {
		case "":
			return nil
		case constants.ReloginWatchReloginNeeded:
			return errScheduledBrowserApproval
		default:
			return errReloginWatchPending
		}
	}
	return &scheduledBrowserRelogin{authorize: allowed, reserve: reserve}, deadline, nil
}

func claudeWatchBrowserTarget(profile *reloginChromeProfile, generation string) string {
	hash := sha256.Sum256([]byte(profile.dedicatedID + "\x00" + generation))
	return hex.EncodeToString(hash[:])
}

func (app *App) claudeBrowserApprovalPending(ctx context.Context, name, target string) bool {
	profile := app.reloginChromeProfile(constants.ToolClaude, name)
	if ctx.Err() != nil || profile == nil || !profile.Dedicated || !app.reloginProfileStillSelected(profile) {
		return false
	}
	previous, err := app.selectedClaudeNativeHome(app.Paths.ClaudeSharedRunDir(name))
	return err == nil && previous != "" && claudeWatchBrowserTarget(profile, previous) == target
}

func claudeScheduledBrowserStatus(err error) string {
	switch {
	case err == nil:
		return constants.ReloginWatchRefreshed
	case errors.Is(err, claudeBrowserNotDue{}):
		return constants.ReloginWatchNotDue
	case errors.Is(err, errScheduledBrowserApproval):
		return constants.ReloginWatchReloginNeeded
	case errors.Is(err, errReloginWatchPending), exitOf(err) == constants.ExitLockBusy:
		return constants.ReloginWatchRetryLater
	default:
		return constants.ReloginWatchUnavailable
	}
}
