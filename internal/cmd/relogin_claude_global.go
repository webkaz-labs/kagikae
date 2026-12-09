package cmd

import (
	"context"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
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
	return validateClaudeAuthSettings(ctx, app.realToolHome(tool), app.Env.Home, claudeAuthNamedRelogin)
}

// globalClaudeApplyReady reports whether Overview can start the named global
// login without another choice. The login flow repeats these checks under its
// locks before it opens Claude.
func (app *App) globalClaudeApplyReady(ctx context.Context, name string) bool {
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

// Seams for the official status read and the ordinary route check.
var (
	readOrdinaryClaudeStatusDeadline = func(app *App, ctx context.Context) (claude.LoginDeadline, error) {
		binary, err := app.claudeNativeRunBinary(ctx, toolBinary(constants.ToolClaude))
		if err != nil {
			return claude.LoginDeadline{}, err
		}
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
// verified carries the ordinary observation's evidence: the live identity
// matches the registration and the Keychain item stayed the same around the
// read. Without it the date is a display estimate only.
type ordinaryClaudeDeadlineRead struct {
	deadline       claude.LoginDeadline
	read, verified bool
}

func (app *App) readOrdinaryClaudeDeadline(ctx context.Context, name string) ordinaryClaudeDeadlineRead {
	capture, err := app.readAccountMetadata(ctx, constants.ToolClaude, name)
	owner := ""
	if err == nil {
		owner = verifyOrdinaryClaudeReadbackRoute(app, ctx, capture)
	}
	var before claudeDeadlineRevisionResponse
	if owner != "" {
		if before, err = probeClaudeOrdinaryRevision(app, ctx, app.Paths.DataDir, name, owner, true, false); err != nil {
			owner = ""
		}
	}
	deadline, err := readOrdinaryClaudeStatusDeadline(app, ctx)
	if err != nil || ctx.Err() != nil {
		return ordinaryClaudeDeadlineRead{}
	}
	if owner != "" {
		after, err := probeClaudeOrdinaryRevision(app, ctx, app.Paths.DataDir, name, owner, true, false)
		if err != nil || after.LoginItemRevision != before.LoginItemRevision ||
			verifyOrdinaryClaudeReadbackRoute(app, ctx, capture) != owner {
			owner = ""
		}
	}
	return ordinaryClaudeDeadlineRead{deadline: deadline, read: true, verified: owner != ""}
}

// ordinaryClaudeReadback reports extended only when both reads are verified
// and dated. A dated read is returned for display in the other cases.
func ordinaryClaudeReadback(before, after ordinaryClaudeDeadlineRead) (string, time.Time) {
	if !after.read || !after.deadline.Reported || after.deadline.Latest.IsZero() {
		return constants.ReloginDeadlineUnknown, time.Time{}
	}
	latest := after.deadline.Latest
	switch {
	case !after.verified:
		return constants.ReloginDeadlineUnverified, latest
	case !before.read || !before.verified || !before.deadline.Reported || before.deadline.Latest.IsZero():
		return constants.ReloginDeadlineUnknown, latest
	case latest.After(before.deadline.Latest):
		return constants.ReloginDeadlineExtended, latest
	default:
		return constants.ReloginDeadlineNotExtended, latest
	}
}
