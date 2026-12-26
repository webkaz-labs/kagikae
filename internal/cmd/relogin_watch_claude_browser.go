package cmd

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"os/user"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
)

type claudeBrowserSchedule struct {
	configuredData string
	capture        account.Account
	allowed        func(context.Context) bool
	observe        func(context.Context, string, adapter.Env, string, func(context.Context) error) (claude.LoginDeadline, error)
	deadline       func(context.Context, string, adapter.Env, string) (claude.LoginDeadline, error)
	revision       func(context.Context, adapter.Env, string) (keychain.LoginItemRevision, error)
	// observed is the pass's last observation of the selected login: its
	// deadline, or the recorded rejection still bound to it, which the
	// check record reports (claudeAutomaticCheck).
	observed scheduledClaudeDeadline
}

func (schedule *claudeBrowserSchedule) observeRevision(ctx context.Context, app *App, home string) (keychain.LoginItemRevision, error) {
	return observeSettledClaudeRevision(ctx, app, home, schedule.revision)
}

// observeSettledClaudeRevision reads home's Keychain item revision with read
// and returns it once it is settled before the current second, so a deadline
// read after it is bound to a revision no later write can share.
func observeSettledClaudeRevision(ctx context.Context, app *App, home string,
	read func(context.Context, adapter.Env, string) (keychain.LoginItemRevision, error),
) (keychain.LoginItemRevision, error) {
	if read == nil {
		return keychain.LoginItemRevision{}, os.ErrInvalid
	}
	before, err := read(ctx, app.Env, home)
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
	after, err := read(ctx, app.Env, home)
	if err != nil || after != before || !after.Modified.Before(app.Now().Truncate(time.Second)) {
		return keychain.LoginItemRevision{}, os.ErrInvalid
	}
	return after, nil
}

type claudeBrowserNotDue struct{}

func (claudeBrowserNotDue) Error() string { return "Claude browser renewal is not due" }

type scheduledClaudeDeadline struct {
	// rejected stands in for a deadline: a rejected login is due now.
	rejected bool
	// signedOutUnverified: the official status reported the login signed
	// out without the evidence that records a rejection
	// (claudeSignOutConfirmed).
	signedOutUnverified bool
	latest              time.Time
	revision            keychain.LoginItemRevision
	current             func(context.Context) bool
}

func (app *App) observeScheduledClaudeDeadline(ctx context.Context, name, home string, schedule *claudeBrowserSchedule) (scheduledClaudeDeadline, error) {
	configured := schedule.configuredData
	if ctx.Err() != nil || !schedule.allowed(ctx) || home == "" {
		return scheduledClaudeDeadline{}, claudeBrowserNotDue{}
	}
	capture, valid := app.claudeBrowserCapture(ctx, name)
	if !valid || !sameClaudeRenewalCapture(schedule.capture, capture) || schedule.capture.Identity != capture.Identity {
		return scheduledClaudeDeadline{}, os.ErrInvalid
	}
	binary, err := app.claudeBrowserExecutable(ctx)
	if err != nil {
		return scheduledClaudeDeadline{}, err
	}
	proof := app.beginClaudeSelectedLogin(ctx, configured, home, capture)
	if proof == nil {
		return scheduledClaudeDeadline{}, os.ErrInvalid
	}
	selected := func(ctx context.Context) error {
		if ctx.Err() != nil || !schedule.allowed(ctx) || app.checkClaudeConfiguredData(configured) != nil ||
			app.claudeDeadlineOwner(ctx, capture, home) != proof.owner || app.Now().UTC().Before(proof.checkedAt) {
			return os.ErrInvalid
		}
		return nil
	}
	// A rejection makes the login due now, as a deadline within the lead
	// time does, so its official status is not needed; one the pass read
	// from a signed-out status is read again, and a signed-in status for the
	// same item revision withdraws it, unless kae read the item itself empty at
	// that revision.
	rejected := func(current func(context.Context) bool) (scheduledClaudeDeadline, error) {
		if !current(ctx) {
			return scheduledClaudeDeadline{}, os.ErrInvalid
		}
		schedule.observed = scheduledClaudeDeadline{rejected: true, revision: proof.revision, current: current}
		return schedule.observed, nil
	}
	// currentSince reports that the selected login and its revision are those
	// observed at observedAt.
	currentSince := func(observedAt time.Time) func(context.Context) bool {
		return func(ctx context.Context) bool {
			return selected(ctx) == nil && proof.current(ctx, app, configured, observedAt) && selected(ctx) == nil
		}
	}
	wasRejected := app.claudeLoginRejected(name, proof.owner, proof.revision)
	emptied, _ := app.claudeSignedOutCheck(name, claudeLoginRejectedBinding(proof.owner, proof.revision))
	if wasRejected && (emptied || !app.claudeRejectionFromStatus(name)) {
		return rejected(currentSince(app.Now().UTC()))
	}
	observed, err := schedule.observe(ctx, binary, app.Env, home, selected)
	observedAt := app.Now().UTC()
	current := currentSince(observedAt)
	signedOut := errors.Is(err, claude.ErrSignedOut) || errors.Is(err, claude.ErrSignedOutUnconfirmed)
	if err != nil && wasRejected {
		// Still signed out, or unread: the rejection stands.
		return rejected(current)
	}
	if signedOut {
		return app.observeScheduledClaudeSignOut(ctx, name, home, *proof, errors.Is(err, claude.ErrSignedOut), current, schedule)
	}
	if err != nil || !current(ctx) {
		return scheduledClaudeDeadline{}, os.ErrInvalid
	}
	if wasRejected {
		app.withdrawClaudeStatusRejection(name, claudeLoginRejectedBinding(proof.owner, proof.revision))
		// The handoff the rejection asked for goes too, unless the deadline
		// makes the login due anyway.
		if observed.Latest.IsZero() || observed.Latest.After(app.Now().Add(reloginLeadTime)) {
			app.dropClaudeBrowserTarget(ctx, name)
		}
	}
	app.saveClaudeLoginDeadline(ctx, capture, home, proof.revision, observed, observedAt, proof.owner, constants.ClaudeRevisionObserverWatch, current)
	schedule.observed = scheduledClaudeDeadline{latest: observed.Latest, revision: proof.revision, current: current}
	return schedule.observed, nil
}

// observeScheduledClaudeSignOut handles an official status that reported the
// selected login signed out. It records a provider rejection, which makes the
// login due now, when claudeSignOutConfirmed holds or the item reads as emptied;
// otherwise the pass reports signed_out_unverified (docs/CLI.md § Automatic login
// maintenance).
func (app *App) observeScheduledClaudeSignOut(ctx context.Context, name, home string, proof claudeSelectedLogin,
	namedConfig bool, current func(context.Context) bool, schedule *claudeBrowserSchedule,
) (scheduledClaudeDeadline, error) {
	// The revision record is a file: it is checked before current, which
	// reads the item revision again.
	confirmed, fromStatus := namedConfig && app.claudeSignOutConfirmed(name, home, proof.revision) && current(ctx), true
	if !confirmed {
		// The item decides by itself, whatever the records lack.
		profile := app.reloginChromeProfile(constants.ToolClaude, name)
		emptied, err := app.claudeItemSignedOut(ctx, name, home, proof.owner, proof.revision, app.claudeItemHold(ctx, name, profile))
		if err != nil {
			schedule.observed = scheduledClaudeDeadline{signedOutUnverified: true}
			return scheduledClaudeDeadline{}, err
		}
		confirmed, fromStatus = emptied && current(ctx), false
	}
	if confirmed {
		app.recordClaudeRenewalRejection(name, &claudeRenewalRejection{}, proof.capture.ClaudeIdentityDigest,
			claudeLoginRejectedBinding(proof.owner, proof.revision), fromStatus)
		confirmed = app.claudeLoginRejected(name, proof.owner, proof.revision) && current(ctx)
	}
	if !confirmed {
		schedule.observed = scheduledClaudeDeadline{signedOutUnverified: true}
		return scheduledClaudeDeadline{}, os.ErrInvalid
	}
	schedule.observed = scheduledClaudeDeadline{rejected: true, revision: proof.revision, current: current}
	return schedule.observed, nil
}

func (app *App) scheduledClaudeProfileCurrent(profile *reloginChromeProfile) bool {
	return profile != nil && profile.Dedicated && app.reloginProfileStillSelected(profile) && app.allowsBackgroundRelogin(profile.dedicatedID)
}

// claudeBrowserHold returns why the job may start no browser login for the selected
// store previous at revision now: a person has to finish one, or the last attempt was
// too recent.
func (app *App) claudeBrowserHold(ctx context.Context, name, previous string, profile *reloginChromeProfile, revision keychain.LoginItemRevision) error {
	reservations, err := app.readWatchRetries(ctx, reloginWatchBrowserFile)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if pending := reservations.ClaudeBrowserTarget[name]; pending != "" && profile != nil &&
		(pending == reloginReviewDigest(profile.dedicatedID, previous) || pending == claudeWatchBrowserTarget(profile, previous, revision)) {
		return errScheduledBrowserApproval
	}
	if now := app.Now(); reservations.waiting(name, now) && !reservations.AttemptedAt[name].After(now) {
		return errReloginWatchPending
	}
	return nil
}

// claudeItemHold is claudeBrowserHold for name and profile, as a read of the item asks it.
func (app *App) claudeItemHold(ctx context.Context, name string, profile *reloginChromeProfile) claudeItemHold {
	return func(home string, revision keychain.LoginItemRevision) error {
		return app.claudeBrowserHold(ctx, name, home, profile, revision)
	}
}

func (app *App) prepareScheduledClaudeBrowser(ctx context.Context, name, previous string,
	profile *reloginChromeProfile, observed scheduledClaudeDeadline,
) (*scheduledBrowserRelogin, claudeReloginUncarried, error) {
	var none claudeReloginUncarried
	if !app.scheduledClaudeProfileCurrent(profile) {
		return nil, none, claudeBrowserNotDue{}
	}
	allowed := func(ctx context.Context) bool {
		return app.scheduledClaudeProfileCurrent(profile) && observed.current(ctx) && app.scheduledClaudeProfileCurrent(profile)
	}
	if err := app.claudeBrowserHold(ctx, name, previous, profile, observed.revision); err != nil {
		return nil, none, err
	}
	if !observed.rejected && (observed.latest.IsZero() || observed.latest.After(app.Now().Add(reloginLeadTime))) {
		return nil, none, claudeBrowserNotDue{}
	}
	uncarried, err := app.prepareClaudeReloginSettings(ctx, app.Paths.ClaudeSharedRunDir(name), previous, "")
	if err != nil {
		return nil, none, err
	}
	if !allowed(ctx) {
		return nil, none, os.ErrInvalid
	}
	if status := app.updateWatchRetryCooldown(ctx, reloginWatchBrowserFile, name, true); status != "" {
		return nil, none, errReloginWatchPending
	}
	target := claudeWatchBrowserTarget(profile, previous, observed.revision)
	reserve := func(ctx context.Context) error {
		switch app.reserveWatchBrowser(ctx, constants.ToolClaude, name, target) {
		case "":
			return nil
		case constants.ReloginWatchReloginNeeded:
			return errScheduledBrowserApproval
		default:
			return errReloginWatchPending
		}
	}
	return &scheduledBrowserRelogin{authorize: allowed, reserve: reserve, release: func(ctx context.Context) bool {
		return app.releaseWatchBrowser(ctx, constants.ToolClaude, name, target)
	}}, uncarried, nil
}

func claudeWatchBrowserTarget(profile *reloginChromeProfile, generation string, revision keychain.LoginItemRevision) string {
	return reloginReviewDigest(profile.dedicatedID, generation, hex.EncodeToString(revision.Identity[:]), revision.Modified.UTC().Format(time.RFC3339))
}

var selectedClaudeBrowserRevision = func(ctx context.Context, app *App, home string) (keychain.LoginItemRevision, error) {
	login, err := app.ordinaryClaudeLoginUser(ordinaryLoginUID, user.LookupId)
	if err != nil {
		return keychain.LoginItemRevision{}, err
	}
	return claude.NativeConfigStoreRevision(ctx, app.Env, home, ordinaryLoginKeychainPath(login))
}

func (app *App) claudeBrowserApprovalPending(ctx context.Context, name, target string) bool {
	profile := app.reloginChromeProfile(constants.ToolClaude, name)
	if ctx.Err() != nil || profile == nil || !profile.Dedicated || profile.DirectoryStatus != constants.ReloginChromeDirectoryPresent || !app.reloginProfileStillSelected(profile) {
		return false
	}
	_, previous, err := app.selectedClaudeLoginHome(name)
	if err != nil || previous == "" {
		return false
	}
	// A legacy reservation bound only to the profile and selected generation.
	// Preserve its handoff until the user explicitly completes re-login.
	if target == reloginReviewDigest(profile.dedicatedID, previous) {
		return true
	}
	revision, err := selectedClaudeBrowserRevision(ctx, app, previous)
	return err == nil && !revision.Modified.IsZero() && claudeWatchBrowserTarget(profile, previous, revision) == target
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
