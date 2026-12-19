package cmd

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

const statuslineInputByteLimit = 1 << 20

// claudeLaunchTime is the earliest time the calling Claude process can have
// started; zero when its start is unknown.
type claudeLaunchTime struct {
	earliest time.Time
}

func cmdStatusline(ctx context.Context, args []string, newApp func(string) *App) int {
	if len(args) != 1 || args[0] != constants.ToolClaude {
		return cmdClaudeLaunchDiagnostic(ctx, args, newApp)
	}
	return runClaudeStatusline(ctx, false, newApp)
}

// runClaudeStatusline answers one Claude statusline callback from stdin. With
// warningOnly it prints the warning alone; the record and exit code are the
// same.
func runClaudeStatusline(ctx context.Context, warningOnly bool, newApp func(string) *App) int {
	input, err := io.ReadAll(io.LimitReader(os.Stdin, statuslineInputByteLimit+1))
	if err != nil {
		return finish(commonOpts{}, err)
	}
	if len(input) > statuslineInputByteLimit {
		return finish(commonOpts{}, l10n.Errorf("Claude statusline input exceeds the size limit"))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return finish(commonOpts{}, l10n.Errorf("cannot find the home directory"))
	}
	env := claudeProcessEnv(home, newApp("").Env.Proc)
	summary, warning, err := claudeStatuslineParts(ctx, paths.Resolve(env.Getenv, home), env, input, time.Now(), newApp)
	if err != nil {
		return finish(commonOpts{}, err)
	}
	if warningOnly {
		summary = ""
	}
	if out := withStatuslineWarning(summary, warning); out != "" {
		fmt.Fprintln(os.Stdout, out)
	}
	return constants.ExitOK
}

// claudeStatusline is the statusline summary of one callback. After the
// summary is decided it records the session (recordClaudeStatuslineSession),
// which changes neither the summary nor the error.
func claudeStatusline(ctx context.Context, p paths.Paths, env adapter.Env, input []byte, now time.Time, newApp func(string) *App) (string, error) {
	summary, warning, err := claudeStatuslineParts(ctx, p, env, input, now, newApp)
	return withStatuslineWarning(summary, warning), err
}

// claudeStatuslineParts is claudeStatusline with the summary and the warning
// kept apart.
func claudeStatuslineParts(ctx context.Context, p paths.Paths, env adapter.Env, input []byte, now time.Time, newApp func(string) *App) (summary, warning string, err error) {
	parsed := claudeadapter.ParseStatuslineInput(input)
	summary, scope, err := claudeStatuslineSummary(ctx, p, env, parsed, now, newApp)
	// The callback's own scope, read once: the label and the login check use
	// it, and so does the session record when the usage reading had no
	// destination to attribute.
	name, ownScope := claudeStatuslineScope(p, env)
	if scope == "" {
		scope = ownScope
	}
	recordClaudeStatuslineSession(p, env, scope, parsed, now)
	// A /login as another account shows in the ordinary terminal's next
	// statusline; the statusline only reports it (docs/CLI.md § Claude
	// statusline input).
	account, label, mismatch := claudeStatuslineIdentity(p, env, name, ownScope)
	if label != "" {
		summary = withStatuslineWarning(label, summary)
	}
	warning = cmp.Or(claudeStatuslineWarning(ctx, p, env, now), mismatch)
	if warning == "" {
		warning = claudeStatuslineLoginNote(ctx, p, env, ownScope, account, now)
	}
	return summary, warning, err
}

// claudeStatuslineSummary formats the summary; scope is the attribution's
// launch scope, "" when the input had no usage to attribute.
func claudeStatuslineSummary(ctx context.Context, p paths.Paths, env adapter.Env, input claudeadapter.StatuslineInput, now time.Time, newApp func(string) *App) (summary, scope string, err error) {
	var held *lock.Lock
	defer func() { held.Release() }()
	summary, err = formatStatuslineInput(input, now, func() claudeadapter.StatuslineDestination {
		var attribution claudeLaunchReport
		attribution, held = claudeLaunchAttribution(ctx, p, env, "", os.Getppid(), now, claudeAncestorStartedAt, newApp)
		scope = attribution.Scope
		if attribution.dir != "" && claudeStatuslineContradictsProvider(p, attribution.Account, attribution.generation, input.Windows(), now) {
			return claudeadapter.StatuslineDestination{}
		}
		return claudeadapter.StatuslineDestination{Dir: attribution.dir, Owner: attribution.digest, Generation: attribution.generation, Current: func() bool {
			current, found, err := account.Load(attribution.dir)
			return err == nil && found && current.Tool == constants.ToolClaude && current.Name == attribution.Account &&
				current.CapturedAt.Equal(attribution.generation) && (current.ClaudeIdentityDigest == "" || current.ClaudeIdentityDigest == attribution.digest)
		}}
	})
	return summary, scope, err
}

// claudeStatuslineContradictsProvider reports whether a callback names another
// reset for a window that the account's verified provider response for the
// same capture still has open. Readings of one account share their reset
// deadlines, so such a callback is left unattributed (docs/CLI.md § Claude
// statusline input).
func claudeStatuslineContradictsProvider(p paths.Paths, name string, generation time.Time, windows []usagelimit.Window, now time.Time) bool {
	cache, ok := loadUsageCache(p.UsageCacheFile())
	if !ok {
		return false
	}
	entry, found := cache.byAccount(constants.ToolClaude, name)
	if !found || !verifiedClaudeReceipt(entry, now) || !entry.CapturedAt.Equal(generation) {
		return false
	}
	return slices.ContainsFunc(windows, func(local usagelimit.Window) bool {
		return !local.ResetsAt.IsZero() && slices.ContainsFunc(entry.Windows, func(provider usagelimit.Window) bool {
			return provider.ID == local.ID && provider.ResetsAt.After(now) && !matchesStatuslineReset(provider, local.ID, local.ResetsAt)
		})
	})
}

// recordClaudeStatuslineSession keeps the session's last window value for
// session adoption (docs/CLI.md § Claude statusline input) when the callback
// comes from the real-home shared store. Failures are silent: the statusline's
// output and exit code never depend on it.
func recordClaudeStatuslineSession(p paths.Paths, env adapter.Env, scope string, input claudeadapter.StatuslineInput, now time.Time) {
	if input.SessionID == "" || !claudeRealHomeSharedSession(env, scope) {
		return
	}
	_ = claudeadapter.RecordStatuslineSession(p.StateDir, input.SessionID, input.Session, now)
}

// claudeRealHomeSharedSession reports a direct shared launch (which has no
// credential directory and no authentication override: claudeStatuslineScope)
// whose CLAUDE_CONFIG_DIR is unset or names the real-home ~/.claude.
func claudeRealHomeSharedSession(env adapter.Env, scope string) bool {
	if scope != constants.ClaudeLaunchScopeDirectShared {
		return false
	}
	dir := env.Getenv(isolationEnvVar(constants.ToolClaude))
	return dir == "" || isRealClaudeHome(env.Home, dir)
}

// isRealClaudeHome reports whether dir names the real home's ~/.claude.
func isRealClaudeHome(home, dir string) bool {
	return filepath.IsAbs(dir) && filepath.Clean(dir) == filepath.Join(home, ".claude")
}

// claudeProcessEnv is the environment of a Claude callback: this process's
// variables and platform. The platform decides whether the Keychain driver
// applies (claudeadapter.PlaintextFallback). run is the factory App's Proc, so
// a test's guarded runner reaches the callback too.
func claudeProcessEnv(home string, run proc.Runner) adapter.Env {
	return adapter.Env{GOOS: runtime.GOOS, Home: home, Getenv: os.Getenv, LookupEnv: os.LookupEnv, Proc: run}
}

// claudeStatuslineScope is a statusline callback's launch scope and its
// account name: unknown under an authentication override, which no local
// login answers.
func claudeStatuslineScope(p paths.Paths, env adapter.Env) (name, scope string) {
	if !(claudeadapter.Claude{}).CanAttributeLocalLogin(env) {
		return "", constants.ClaudeLaunchScopeUnknown
	}
	return claudeScopedStatuslineAccount(p, env)
}

// claudeSelectionGetenv reads the environment a Claude shared selection's
// scope is derived from: the selection is recorded from a shell without kae's
// user settings reference, and an ordinary Claude carries it, so the reference
// reads as no credential directory (claudeGlobalCredential; docs/CLI.md
// § Claude statusline input).
func claudeSelectionGetenv(p paths.Paths, env adapter.Env) func(string) string {
	credVar := credentialEnvVar(constants.ToolClaude)
	credential := claudeGlobalCredential(p, env)
	return func(key string) string {
		if key == credVar {
			return credential
		}
		return env.Getenv(key)
	}
}

func claudeRunScope(account string, getenv func(string) string) string {
	return fmt.Sprintf("%s:%x", account, sha256.Sum256([]byte(getenv(isolationEnvVar(constants.ToolClaude))+"\x00"+
		getenv(credentialEnvVar(constants.ToolClaude)))))
}

func (app *App) claudeSnapshotIdentityDigest(ctx context.Context, acc account.Account) string {
	if acc.ClaudeIdentityDigest != "" {
		return acc.ClaudeIdentityDigest
	}
	art, ok := acc.Artifacts[claudeadapter.OAuthIdentityArtifact]
	if !ok || !art.Present || art.SecretRef != account.SecretRef(constants.ToolClaude, acc.Name, claudeadapter.OAuthIdentityArtifact) {
		return ""
	}
	be, err := app.secretBackend()
	if err != nil {
		return ""
	}
	bounded, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	data, found, err := be.Get(bounded, art.SecretRef)
	if err != nil || !found {
		return ""
	}
	return claudeadapter.OAuthIdentityDigest(data)
}

// claudeRunChild returns the account of a Claude child kae launched with a
// run scope, when the scope matches the child's own environment, and "" for
// any other process.
func claudeRunChild(getenv func(string) string) string {
	scope := getenv(constants.EnvKaeClaudeRunAccount)
	name, _, _ := strings.Cut(scope, ":")
	if config.ValidName(name) && scope == claudeRunScope(name, getenv) {
		return name
	}
	return ""
}

func claudeScopedStatuslineAccount(p paths.Paths, env adapter.Env) (string, string) {
	if name := claudeRunChild(env.Getenv); name != "" {
		return name, constants.ClaudeLaunchScopeTemporaryShared
	}
	credDir := claudeGlobalCredential(p, env)
	if credDir == "" {
		return "", constants.ClaudeLaunchScopeDirectShared
	}
	if place := claudeManagedLinePlace(p, credDir); place != "" {
		// A rename leaves the login under the old name; the state says whose it is.
		return claudeLoginOwner(claudeLoginStateForDisplay(p), place), constants.ClaudeLaunchScopeManagedLogin
	}
	name := filepath.Base(credDir)
	if p.CredStoreDir(constants.ToolClaude, name) != credDir {
		return "", constants.ClaudeLaunchScopeUnmanaged
	}
	return name, constants.ClaudeLaunchScopeAccountStore
}

func claudeStatuslineAccount(ctx context.Context, p paths.Paths, name, configPath string, newApp func(string) *App) (string, string, time.Time) {
	if !config.ValidName(name) {
		return "", "", time.Time{}
	}
	dir := p.AccountDir(constants.ToolClaude, name)
	root, rootErr := filepath.EvalSymlinks(p.DataDir)
	resolved, dirErr := filepath.EvalSymlinks(dir)
	if rootErr != nil || dirErr != nil || resolved != (paths.Paths{DataDir: root}).AccountDir(constants.ToolClaude, name) {
		return "", "", time.Time{}
	}
	acc, found, err := account.Load(dir)
	if err != nil || !found || acc.Tool != constants.ToolClaude || acc.Name != name {
		return "", "", time.Time{}
	}
	digest := acc.ClaudeIdentityDigest
	if digest == "" && acc.Artifacts[claudeadapter.OAuthIdentityArtifact].Present {
		digest = newApp(configPath).claudeSnapshotIdentityDigest(ctx, acc)
	}
	if digest == "" {
		return "", "", time.Time{}
	}
	return dir, digest, acc.CapturedAt
}

func (app *App) recordClaudeSharedSelection(st *state.State, name string) {
	getenv := claudeSelectionGetenv(app.Paths, app.Env)
	home := getenv(isolationEnvVar(constants.ToolClaude))
	if name == "" || (home != "" && !filepath.IsAbs(home)) || app.isKaeManagedHomeOverride(home) ||
		getenv(credentialEnvVar(constants.ToolClaude)) != "" {
		st.ClaudeSharedSelection = nil
		return
	}
	at, bootID := claudeSelectionClock(app.Now())
	st.ClaudeSharedSelection = &state.ClaudeSharedSelection{Scope: claudeRunScope(name, getenv), At: at, BootID: bootID}
}

// beginTemporaryClaudeSelection opens a temporary run in the shared selection
// before records, for a run that copies another account's login into the global
// login: a Claude process adopts a stored login while it runs, so an ordinary
// Claude alive during the run is not attributed to the selection
// (claudeDirectStatuslineAccount). The returned func closes the run; nil when
// before records no selection of this scope.
func (app *App) beginTemporaryClaudeSelection(before *state.State) (func(), error) {
	name := before.Active[constants.ToolClaude]
	if sel := before.ClaudeSharedSelection; sel == nil || sel.Scope != claudeRunScope(name, claudeSelectionGetenv(app.Paths, app.Env)) {
		return nil, nil
	}
	mark := func(start bool) error {
		_, err := app.mutateState(func(st *state.State) {
			sel := st.ClaudeSharedSelection
			if sel == nil || sel.Scope != before.ClaudeSharedSelection.Scope || st.Active[constants.ToolClaude] != name {
				return
			}
			at, bootID := claudeSelectionClock(app.Now())
			if at.IsZero() || bootID != sel.BootID {
				st.ClaudeSharedSelection = nil
				return
			}
			if start {
				const limit = 16
				if n := len(sel.Temporary); n == limit {
					first := sel.Temporary[0]
					if first.To.IsZero() {
						st.ClaudeSharedSelection = nil
						return
					}
					sel.At = first.To
					sel.Temporary = sel.Temporary[1:]
				}
				sel.Temporary = append(sel.Temporary, state.ClaudeTemporaryRun{From: at})
			} else if n := len(sel.Temporary); n > 0 {
				sel.Temporary[n-1].To = at
			}
		})
		return err
	}
	if err := mark(true); err != nil {
		return nil, err
	}
	return func() {
		// An unclosed run vetoes later direct observations until the next selection.
		_ = mark(false)
	}, nil
}

func claudeDirectStatuslineAccount(ctx context.Context, p paths.Paths, env adapter.Env, parent int, now time.Time,
	startedAt func(context.Context, int) claudeLaunchTime, prepare func(string),
) (string, *lock.Lock, string) {
	st, err := state.Load(p.StateFile())
	if err != nil || st.ClaudeSharedSelection == nil {
		return "", nil, constants.ClaudeLaunchReasonSelectionUnavailable
	}
	name := st.Active[constants.ToolClaude]
	selection := *st.ClaudeSharedSelection
	if !config.ValidName(name) || selection.At.IsZero() || selection.Scope != claudeRunScope(name, claudeSelectionGetenv(p, env)) {
		return "", nil, constants.ClaudeLaunchReasonSelectionUnavailable
	}
	// The scope drops kae's user settings reference, so the managed login it
	// names must be the selected account's: a reference left on another account
	// would otherwise take that account's usage as the selection's.
	if credential := env.Getenv(credentialEnvVar(constants.ToolClaude)); credential != "" &&
		claudeLoginOwner(st, claudeManagedLinePlace(p, credential)) != name {
		return "", nil, constants.ClaudeLaunchReasonSelectionUnavailable
	}
	clock, bootID := claudeSelectionClock(now)
	start := startedAt(ctx, parent)
	if bootID != selection.BootID || !start.earliest.After(selection.At) || start.earliest.After(clock) ||
		// A Claude process adopts a stored login while it runs, so any process
		// alive during a temporary run may still hold that run's login.
		slices.ContainsFunc(selection.Temporary, func(run state.ClaudeTemporaryRun) bool {
			return run.To.IsZero() || !start.earliest.After(run.To)
		}) {
		return "", nil, constants.ClaudeLaunchReasonStartUnverified
	}
	if prepare != nil {
		prepare(name)
	}
	f, err := os.Open(lock.Path(p.LocksDir(), constants.ToolClaude))
	if err != nil {
		return "", nil, constants.ClaudeLaunchReasonSelectionUnavailable
	}
	held, err := lock.AcquireSharedFile(f)
	if err != nil {
		return "", nil, constants.ClaudeLaunchReasonSelectionUnavailable
	}
	current, err := state.Load(p.StateFile())
	if err == nil {
		actual := current.ClaudeSharedSelection
		if actual != nil && actual.At.Equal(selection.At) && actual.Scope == selection.Scope &&
			actual.BootID == selection.BootID && slices.Equal(actual.Temporary, selection.Temporary) &&
			current.Active[constants.ToolClaude] == name {
			return name, held, ""
		}
	}
	held.Release()
	return "", nil, constants.ClaudeLaunchReasonSelectionUnavailable
}

func formatStatuslineInput(input claudeadapter.StatuslineInput, now time.Time, destination func() claudeadapter.StatuslineDestination) (string, error) {
	reading, err := input.CaptureUsage(now, destination)
	if err != nil {
		return "", l10n.Errorf("cannot write Claude statusline usage")
	}
	parts := append(usagelimit.Parts(reading.Windows, now), conflictParts(reading.Conflicts, now, false)...)
	var values []string
	for _, part := range parts {
		values = append(values, part.Text())
	}
	return strings.Join(values, usagelimit.Separator), nil
}
