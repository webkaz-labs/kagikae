package cmd

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// ordinaryClaudeReloginTargetKey marks a named global Claude relogin. Its Chrome
// review covers the active global registration instead of a shared-config store.
type ordinaryClaudeReloginTargetKey struct{}

// globalClaudeApplyEnabled gates the Overview apply route for the ordinary
// global login until its acceptance passes (docs/ROADMAP.md § Account workflow
// delivery order, item 3). The manual command does not depend on it.
var globalClaudeApplyEnabled = false

func withOrdinaryClaudeReview(ctx context.Context) context.Context {
	return context.WithValue(ctx, ordinaryClaudeReloginTargetKey{}, true)
}

func ordinaryClaudeReviewed(ctx context.Context) bool {
	marked, _ := ctx.Value(ordinaryClaudeReloginTargetKey{}).(bool)
	return marked
}

// claudeAuthOverridesSet reports known local Claude authentication overrides.
func (app *App) claudeAuthOverridesSet() bool {
	return len((claude.Claude{}).CredentialOverrideWarnings(app.Env)) != 0 ||
		app.Env.IsSet(claude.EnvOAuthRefreshToken) || app.Env.IsSet(claude.EnvOAuthScopes)
}

// globalStoreOverrideSet reports a shell variable that moves the tool's store
// away from its global location.
func (app *App) globalStoreOverrideSet(tool string) bool {
	return app.Env.IsSet(isolationEnvVar(tool)) || app.Env.IsSet(credentialEnvVar(tool))
}

// checkNamedGlobalClaudeSelection checks the recorded global selection and the
// ordinary authentication files before a named global Claude login.
func (app *App) checkNamedGlobalClaudeSelection(ctx context.Context, st *state.State, name string) error {
	const tool = constants.ToolClaude
	if st.Active[tool] != name {
		return errf(constants.ExitUnsafeRefused, "the %s store is unavailable for %s/%s",
			constants.ReloginScopeGlobal, tool, name)
	}
	if st.Synced[tool] != "" {
		return errf(constants.ExitUnsafeRefused, "Claude has a globally isolated selection; confirm the intended store with kae status")
	}
	if err := app.checkNamedGlobalClaudeStore(); err != nil {
		return err
	}
	return validateClaudeAuthSettings(ctx, app.realToolHome(tool), app.Env.Home, claudeAuthNamedRelogin, app.claudeKaeReferenceFile())
}

// globalClaudeApplyAllowed is the part of globalClaudeApplyReady that starts no
// subprocess, for refusing a reviewed start before its backup.
func (app *App) globalClaudeApplyAllowed(ctx context.Context, name string) bool {
	const tool = constants.ToolClaude
	if !globalClaudeApplyEnabled || app.Env.GOOS != "darwin" || app.claudeAuthOverridesSet() || app.globalStoreOverrideSet(tool) {
		return false
	}
	dir, err := cwdAbs()
	if err != nil {
		return false
	}
	if _, bound, err := readReloginBinding(ctx, dir); err != nil || bound {
		return false
	}
	st, err := app.loadState()
	return err == nil && app.checkNamedGlobalClaudeSelection(ctx, st, name) == nil && ctx.Err() == nil
}

// globalClaudeApplyReady reports whether Overview can start the named global
// login without another choice. The login flow repeats these checks under its
// locks before it opens Claude.
func (app *App) globalClaudeApplyReady(ctx context.Context, name string) bool {
	const tool = constants.ToolClaude
	if !app.globalClaudeApplyAllowed(ctx, name) {
		return false
	}
	if _, err := resolveOrdinaryClaudeExecutable(app, ctx); err != nil {
		return false
	}
	return app.globalClaudeRouteReady(ctx, name)
}

// globalClaudeRouteReady checks the verified ordinary route and the exact
// default Keychain item. A reviewed launch checks it with the executable it
// already resolved.
func (app *App) globalClaudeRouteReady(ctx context.Context, name string) bool {
	const tool = constants.ToolClaude
	// The exact probe of the default Keychain item reads its revision only, not
	// the credential.
	capture, err := app.readAccountMetadata(ctx, tool, name)
	if err != nil {
		return false
	}
	owner := verifyOrdinaryClaudeReadbackRoute(app, ctx, capture)
	if owner == "" {
		return false
	}
	reply, err := probeClaudeOrdinaryRevision(app, ctx, app.Paths.DataDir, name, owner, true, false)
	return err == nil && reply.Failure == "" && reply.LoginItemRevision != (keychain.LoginItemRevision{})
}

// Reviewed ordinary Claude login stages on the shared operation progress
// reporter. Dispatched follows the final reviewed checks, just before the
// official login starts; returned follows its return without a launch failure
// or cancellation, before kae checks the result. Neither says that Chrome
// opened, that approval is pending, or that the login succeeded.
const (
	ordinaryClaudeLoginDispatched operationStage = 0x05
	ordinaryClaudeLoginReturned   operationStage = 0x06
)

// Seams for the official status read and the ordinary route check.
var (
	// resolveOrdinaryClaudeExecutable is the one executable that the status read
	// and a reviewed launch use.
	resolveOrdinaryClaudeExecutable = func(app *App, ctx context.Context) (string, error) {
		return app.claudeNativeRunBinary(ctx, toolBinary(constants.ToolClaude))
	}
	readOrdinaryClaudeStatusDeadline = func(app *App, ctx context.Context, binary string) (claude.LoginDeadline, error) {
		return observeOrdinaryClaudeStatus(ctx, binary, app.Env)
	}
	verifyOrdinaryClaudeReadbackRoute = func(app *App, ctx context.Context, capture account.Account) string {
		return app.ordinaryClaudeDeadlineOwner(ctx, capture)
	}
)

// globalClaudeReloginReport adds the official deadline readback to the
// shared relogin result.
type globalClaudeReloginReport struct {
	managedClaudeReloginReport
	LoginDeadline  string    `json:"login_deadline"`
	LoginExpiresAt time.Time `json:"login_expires_at,omitzero"`
}

// ordinaryClaudeDeadlineRead is one official status read of the default login.
// A zero deadline means kae did not read a date. verified means the ordinary
// route and the settled Keychain item held around the read.
type ordinaryClaudeDeadlineRead struct {
	deadline claude.LoginDeadline
	verified bool
}

// readOrdinaryClaudeDeadline reads the official deadline only when the ordinary
// default route is verified for the registration first. afterWrite waits for
// the next Keychain second, so a login written just before still counts as
// settled.
func (app *App) readOrdinaryClaudeDeadline(ctx context.Context, name string, afterWrite bool, binary string) ordinaryClaudeDeadlineRead {
	capture, err := app.readAccountMetadata(ctx, constants.ToolClaude, name)
	if err != nil || binary == "" {
		return ordinaryClaudeDeadlineRead{}
	}
	owner := verifyOrdinaryClaudeReadbackRoute(app, ctx, capture)
	if owner == "" {
		return ordinaryClaudeDeadlineRead{}
	}
	if afterWrite {
		now := app.Now()
		if waitOrdinaryClaudeSecond(ctx, now.Truncate(time.Second).Add(time.Second).Sub(now)) != nil {
			return ordinaryClaudeDeadlineRead{}
		}
	}
	deadline, settled := app.observeSettledOrdinaryClaudeStatus(ctx, app, app.Paths.DataDir, name, owner,
		func(ctx context.Context) (claude.LoginDeadline, error) {
			return readOrdinaryClaudeStatusDeadline(app, ctx, binary)
		},
		func() bool { return true },
		func() bool { return verifyOrdinaryClaudeReadbackRoute(app, ctx, capture) == owner })
	return ordinaryClaudeDeadlineRead{deadline: deadline, verified: settled}
}

var waitOrdinaryClaudeSecond = func(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// ordinaryClaudeReadback reports extended only when both reads are verified
// and the later deadline moved. Only a verified comparison returns the date.
func ordinaryClaudeReadback(before, after ordinaryClaudeDeadlineRead) (string, time.Time) {
	latest := after.deadline.Latest
	switch {
	case latest.IsZero():
		return constants.ReloginDeadlineUnknown, time.Time{}
	case !after.verified:
		return constants.ReloginDeadlineUnverified, time.Time{}
	case !before.verified:
		return constants.ReloginDeadlineUnknown, time.Time{}
	case latest.After(before.deadline.Latest):
		return constants.ReloginDeadlineExtended, latest
	default:
		return constants.ReloginDeadlineNotExtended, latest
	}
}

var reviewedClaudeLoginCommand = []string{"claude", "auth", "login", "--claudeai"}

// reviewedClaudeLoginEnv admits an Overview start of the named global login at
// the point of launch. It requires the enabled route, a JSON caller, the
// noninteractive official command and the exact default Keychain route. It loads the
// configuration once, matches it with the review and builds the Chrome launch
// from that same configuration.
func (app *App) reviewedClaudeLoginEnv(ctx context.Context, opts commonOpts, name, expected string, command []string) ([]string, error) {
	const tool = constants.ToolClaude
	if opts.Format != formatJSON || !slices.Equal(command, reviewedClaudeLoginCommand) ||
		!app.globalClaudeApplyAllowed(ctx, name) || !app.globalClaudeRouteReady(ctx, name) {
		return nil, errReviewedClaudeLoginUnavailable(name)
	}
	current, ok := app.reviewedChromeSelection(ctx, tool, name, expected)
	if !ok {
		return nil, errReviewedChromeProfileChanged()
	}
	profile := current.reloginChromeProfile(tool, name)
	env := current.claudeLoginBrowserEnv(tool, name)
	configPath, err := filepath.Abs(current.ConfigPath)
	if profile == nil || profile.DirectoryStatus != constants.ReloginChromeDirectoryPresent || err != nil ||
		!slices.ContainsFunc(env, func(entry string) bool { return strings.HasPrefix(entry, "BROWSER=") }) {
		return nil, errf(constants.ExitUnsafeRefused, "The reviewed Chrome profile is unavailable. Review the re-login again.").
			withReason(constants.ReloginReasonBrowserProfileUnavailable)
	}
	return append(env, claudeChromeReviewTargetEnv+"="+name+"\n"+configPath), nil
}

func errReviewedClaudeLoginUnavailable(name string) *cmdError {
	return errf(constants.ExitUnsafeRefused, "Overview cannot start this re-login. Run kae relogin claude %s --scope global in a terminal.", name).
		withReason(constants.ReloginReasonOrdinaryApplyPending)
}
