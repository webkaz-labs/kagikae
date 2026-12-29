package cmd

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/installation"
	"github.com/webkaz-labs/kagikae/internal/integration"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/picker"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/textui"
	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

// App bundles the resolved environment every command needs. Tests construct
// it directly with temp homes and a fixed clock.
type App struct {
	// claudeObservations, when set, keeps one managed-login observation per
	// account for the run that set it (kae doctor).
	claudeObservations *claudeObservationCache
	Paths              paths.Paths
	Config             *config.Config
	ConfigPath         string
	ConfigWarnings     []message
	ConfigErr          error
	Env                adapter.Env
	Now                func() time.Time

	// globalScope records that applyGlobalScope already wrapped Env.Getenv.
	// Set by pinnedGlobalScope (modes.go) on the first global-scope command.
	globalScope bool
	// shellEnv is Env as it was before applyGlobalScope masked kae-managed
	// isolation values: the environment of the shell kae was started from. Nil
	// until then, when Env is that environment.
	shellEnv *adapter.Env

	// backendForTest overrides the resolved secret backend when set. It is a
	// test seam for Apps that tests construct directly;
	// nil in production, so secretBackend resolves from config as usual.
	backendForTest secret.Backend
	// claudeRegistry replaces the Claude session registry reading in tests;
	// nil reads the real home's registry (readClaudeRegistry).
	claudeRegistry func() claudeadapter.RegistryReading
	// processList replaces the process list in tests; nil reads the system's.
	processList func() ([]processEntry, bool)
	// codexProcessFiles reads the open files of codex processes for the count of
	// terminals a switch leaves; production sets it. Nil on an App a test builds
	// directly, whose switches then give the fixed session warning.
	codexProcessFiles codexProcessFilesFunc
	// claudePlaintextMoveHook lets a test act between the steps of a launch's
	// move of a plaintext Claude credential; nil in production.
	claudePlaintextMoveHook func(stage, path string)
	// Local managed-renewal readers and provider-route evidence.
	claudeRenewal *claudeRenewalStores
	// Set on the scoped App used by a managed Claude store operation.
	claudeNativeData *guardedSourceRoot
	// claudePinLogin is the managed login of the binding a scoped App prepares
	// (forPinLogin): the binding's store then gets no credential of its own.
	claudePinLogin string
	// claudeRevisionBudget replaces the time limit of one read of a Claude login's
	// revision when set (claudeScheduledRevisionBudget).
	claudeRevisionBudget time.Duration
	// usageClient fetches subscription windows when no local record and no
	// fresh cache entry exist. Nil skips the network. Production sets it;
	// tests leave it nil unless a case is about that fetch.
	usageClient      *http.Client
	quotaHandoff     quotaHandoff
	nextQuotaHandoff quotaHandoff
	// openTerminal opens the controlling terminal for an interactive chooser, or
	// says there is none (textui.Open). Nil in tests means no terminal, so a
	// test never depends on where it runs; production sets it.
	openTerminal func() (*textui.Terminal, bool)
	// pick replaces the interactive picker in tests, which have no terminal to
	// drive; it is handed exactly what the picker would show. Nil in production.
	pick func(ctx context.Context, items []picker.Item, opts picker.Options) (string, bool, error)
	// pickTable is pick for a picker.Table.
	pickTable func(ctx context.Context, table picker.Table, opts picker.Options) (picker.Choice, bool, error)
	// resumedInCopy is whether noteResumeInCopy was said.
	resumedInCopy bool
	// dialUnix connects the resident-daemon probe to its Unix socket; nil means
	// net.Dialer.DialContext (unixDialer). Tests leave it nil and serve a fake
	// daemon on a real socket, so the WebSocket framing is exercised.
	dialUnix wsrpc.Dialer
	// daemonStatusQuery runs the official `daemon version` command; nil means
	// runner.QueryWithEnv. testApp sets it to answer as codex does with no daemon
	// running, so a doctor test about another check never reaches a real codex.
	daemonStatusQuery func(ctx context.Context, env []string, name string, args ...string) (string, int)
	// residentProbeTimeout bounds one daemon probe; zero means the default
	// (residentProbeLimit). Tests shorten it so a silent daemon costs little.
	residentProbeTimeout time.Duration
	// residentWaitTimeout bounds the daemon probe that a person waits for; zero means
	// the default (residentWaitLimit).
	residentWaitTimeout time.Duration
	// residentRetryInterval is the pause before that probe is repeated; zero means the
	// default (residentProbeRetryInterval).
	residentRetryInterval time.Duration
	// The codexTurn fields change the waits of the Codex turn check in tests; zero
	// means the default (resident_codex_turns.go). codexTurnPollInterval replaces
	// the interval of both the wait and the final check.
	codexTurnWaitTimeout       time.Duration
	codexTurnUnreadableTimeout time.Duration
	codexTurnFinalTimeout      time.Duration
	codexTurnPollInterval      time.Duration
	// residentRestartTimeout bounds the daemon restart command; zero means the
	// default (residentRestartLimit). Tests shorten it to reach the timeout.
	residentRestartTimeout time.Duration
	// desktopApps lists a resident holder's desktop apps for the ChatGPT app
	// handling (docs/CLI.md § kae use Semantics, step 5); production sets it to
	// DesktopApps. Nil (none) on an App a test builds directly; tests through
	// Cmd* get the production seam and rely on TestMain's osascript/open guard.
	desktopApps func(adapter.ResidentHolder) []string
	// codexConversationsStay, when set, decides codexConversationsApart for one launch.
	codexConversationsStay *bool
	// chatGPTCodex is where the ChatGPT app has its own codex. Empty on an App a test
	// builds.
	chatGPTCodex []string
	// desktopGOOS overrides the platform the desktop-app controller acts on
	// (desktopapp.Controller.GOOS), so a test reaches the darwin path anywhere.
	// Empty in production.
	desktopGOOS string
	// assumeManagedLogins makes this App a platform where kae enrolls managed
	// Claude logins whatever Env.GOOS says (claudeManagedLoginPlatform), so a test
	// models a macOS managed login on its linux App. False in production.
	assumeManagedLogins bool
	// desktopQueryTimeout bounds one `is running` query; zero means the default
	// (desktopQueryLimit). Tests shorten it to reach the timeout.
	desktopQueryTimeout time.Duration
	// terminalIOForTest is read and written in place of the terminal's file
	// when openTerminal returns the file-less stand-in. Nil in production.
	terminalIOForTest io.ReadWriter
	// euidForTest replaces os.Geteuid for the probe's socket-owner check, which a
	// test cannot otherwise fail without a file owned by another user. Nil in
	// production.
	euidForTest func() int
	// lockWait is how long this command waits for a busy lock (waitForLocks);
	// lockWaitForTest, when not nil, replaces the wait of a command that waits.
	lockWait        lockWait
	lockWaitForTest *lockWait
	// sleepForTest replaces the waits of the reconcile (App.sleep), such as the one
	// for a desktop app to quit; a test advances its clock (Now) there instead of
	// sleeping. Nil in production.
	sleepForTest func(time.Duration)
	// Test seams for failures and pre-lock races that cannot be scheduled
	// deterministically around non-blocking flock acquisition. All are nil in
	// production.
	regenGlobalFragmentForTest          func(*state.State) error
	beforeAccountMutationLocksForTest   func()
	beforePinStoreLeaseForTest          func()
	codexSocketUnusedForTest            func(context.Context, string, string) bool
	afterAccountRmConfigEditForTest     func()
	beforeCodexRunCopyCheckForTest      func()
	beforeCodexConversationsMoveForTest func()
	afterCodexWriterLocksReleaseForTest func()
	beforeCodexAppLoginCommitForTest    func()
	beforeCodexAppLockCheckForTest      func()
	processBirthForTest                 func(pid int) (string, error)
	codexAppWarned                      map[string]bool // warnCodexAppOnce
	// refusalReported holds the per-directory stores whose un-harvested credential the
	// pin-level pass has already reported, so writeDirCredential's backstop does not say
	// it twice (markRefusalReported; docs/CLI.md § kae pin). Scoped to **one bind**: the
	// pass clears it when it starts, because an App outliving two binds would otherwise
	// carry a mark that silences the second one.
	refusalReported map[string]bool
}

// productionApp is the App factory Root hands every command. A command builds an
// App only through the factory it is given; in a test binary this one panics, so
// a test that calls Root, or code that names productionApp, cannot run real
// programs (tests pass testNewApp).
func productionApp(configPath string) *App {
	if testing.Testing() {
		panic("productionApp reached from a test: pass testNewApp to the command")
	}
	return newAppWithProc(configPath, runner.ProcLocal{})
}

// osHome is this process's home directory.
func osHome() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = os.Getenv("HOME")
	}
	return home
}

// osPaths is the kae layout of this process's environment, as newAppWithProc
// resolves it.
func osPaths() paths.Paths {
	return paths.Resolve(os.Getenv, osHome())
}

// newAppWithProc resolves the live environment and loads config, with the runner
// its adapters run programs through. A config problem is recorded in ConfigErr;
// diagnostic metadata listings and doctor can report it without requiring a
// usable config.
func newAppWithProc(configPath string, run proc.Runner) *App {
	home := osHome()
	p := osPaths()
	if configPath == "" {
		configPath = p.ConfigFile()
	}
	cfg, warnings, cfgErr := config.Load(configPath)
	if cfg == nil {
		cfg = config.Default()
	}
	app := &App{
		Paths:          p,
		Config:         cfg,
		ConfigPath:     configPath,
		ConfigWarnings: warnings,
		ConfigErr:      cfgErr,
		Env: adapter.Env{
			GOOS:      runtime.GOOS,
			Home:      home,
			Getenv:    claudeDriverGetenv(os.Getenv, cfg),
			Username:  osUsername(),
			LookupEnv: os.LookupEnv,
			LookPath:  exec.LookPath,
			WorkDir:   callerDir(),
			Proc:      run,
		},
		Now:         time.Now,
		usageClient: newUsageClient(),
		openTerminal: func() (*textui.Terminal, bool) {
			return textui.Open(os.Stdin, os.Getenv("TERM"))
		},
		desktopApps:       adapter.ResidentHolder.DesktopApps,
		chatGPTCodex:      []string{"/Applications/ChatGPT.app/Contents/Resources/codex-cli/bin/codex"},
		codexProcessFiles: readCodexProcessFiles,
	}
	app.claudeRenewal = app.localClaudeRenewalStores(ordinaryLoginUID, user.LookupId, keychain.ReadLoginSilently, app.Env.Keychain().ReadLoginThroughSecurity)
	return app
}

// terminal is the controlling terminal when kae may prompt on it. The caller
// closes it.
func (app *App) terminal() (*textui.Terminal, bool) {
	if app.openTerminal == nil {
		return nil, false
	}
	return app.openTerminal()
}

// osUsername resolves the OS account name for adapter.Env.Username and
// supplyUser. A lookup failure yields "": supplyUser then sets nothing and the
// adapter applies its own default rather than kae inventing a name.
func osUsername() string {
	u, err := user.Current()
	if err != nil {
		return ""
	}
	return u.Username
}

// supplyUser sets USER to name in kae's own environment when macOS kae was
// started with it absent or empty, and reports whether it did.
// Claude names its keychain item after USER alone and, without it, uses a fixed
// name instead of the OS one, so a claude that kae starts would miss the item
// kae and a claude of an ordinary terminal use (docs/ADAPTERS.md § Credential
// storage resolution). root calls it before anything else, so it reaches every
// child, also of a command that builds no App (the claude entry).
func supplyUser(goos, name string) bool {
	return goos == "darwin" && name != "" && os.Getenv("USER") == "" && os.Setenv("USER", name) == nil
}

// claudeDriverGetenv wraps a Getenv so the persisted [tools.claude] driver
// option acts as a fallback for KAE_CLAUDE_DRIVER. The real env var always
// wins: the config value is read only when the variable is unset, keeping the
// ephemeral override the primary surface. A nil config leaves Getenv untouched.
func claudeDriverGetenv(inner func(string) string, cfg *config.Config) func(string) string {
	if cfg == nil {
		return inner
	}
	configured := cfg.Tools[constants.ToolClaude].Driver
	if configured == "" {
		return inner
	}
	return func(key string) string {
		if key == constants.EnvKaeClaudeDriver {
			if v := inner(key); v != "" {
				return v
			}
			return configured
		}
		return inner(key)
	}
}

// requireConfig converts a deferred config error into a command error.
func (app *App) requireConfig() error {
	if app.ConfigErr != nil {
		return errInvalidConfig(app.ConfigPath, app.ConfigErr)
	}
	return nil
}

// requireConfigFile is requireConfig plus a check that config.toml exists on
// disk, so config mutations never materialize a file from the editor on empty
// content. Fails with a kae init pointer when absent.
func (app *App) requireConfigFile() error {
	if err := app.requireConfig(); err != nil {
		return err
	}
	if _, err := os.Stat(app.ConfigPath); os.IsNotExist(err) {
		return app.errConfigNotFound()
	}
	return nil
}

// errInvalidConfig is the error for a config.toml that failed to load; path is shown as given.
func errInvalidConfig(path string, err error) *cmdError {
	return errf(constants.ExitInvalidConfig, "invalid config %s: %v", path, err)
}

// errConfigNotFound is the error for a config mutation that needs config.toml on disk.
func (app *App) errConfigNotFound() *cmdError {
	return errf(constants.ExitNotFound, "config %s not found; run: kae init", app.displayPath(app.ConfigPath))
}

// secretBackend resolves the configured secret backend.
func (app *App) secretBackend() (secret.Backend, error) {
	return app.secretBackendForConfig(app.Config)
}

func (app *App) secretBackendForConfig(cfg *config.Config) (secret.Backend, error) {
	if app.backendForTest != nil {
		return app.backendForTest, nil
	}
	be, err := secret.Resolve(cfg.Security.SecretBackend, app.Env.GOOS, secret.Stores{
		Dir: app.Paths.SecretsDir(), LookPath: app.Env.LookPath, Run: app.Env.Proc,
	})
	if err != nil {
		return nil, err
	}
	return be, nil
}

// enabledTools returns the canonical-order tools enabled in config.
func (app *App) enabledTools() []string {
	tools := []string{}
	for _, tool := range constants.Tools {
		if app.Config.ToolEnabled(tool) {
			tools = append(tools, tool)
		}
	}
	return tools
}

// Lock names that are not tool ids. They live in the same directory as the
// per-tool locks, so a tool id equal to one of these would silently share that
// tool's lock with an unrelated critical section — guarded by
// TestNonToolLockNamesDoNotCollideWithTools.
const (
	lockNameState           = "state"
	lockNameIsolationPrefix = "isolation-"
)

// acquireLocks takes per-tool locks in canonical order; on failure it
// releases everything taken so far.
func (app *App) acquireLocks(tools []string) ([]*lock.Lock, error) {
	wanted := map[string]bool{}
	for _, tool := range tools {
		wanted[tool] = true
	}
	locks := []*lock.Lock{}
	for _, tool := range constants.Tools {
		if !wanted[tool] {
			continue
		}
		l, err := app.acquireNamedLock(tool,
			"another kae process is switching %s; retry shortly", tool)
		if err != nil {
			releaseLocks(locks)
			return nil, err
		}
		locks = append(locks, l)
	}
	return locks, nil
}

func releaseLocks(locks []*lock.Lock) {
	for _, l := range locks {
		l.Release()
	}
}

// The lock-busy refusals that more than one site raises.
const (
	busyRecordingState  = "another kae process is recording state; retry shortly"
	busyCompletionFiles = "another kae process is updating completion files; retry shortly"
)

// acquireNamedLock takes one advisory lock under the runtime lock dir, turning
// a busy lock into the shared lock_busy exit code with the caller's wording.
func (app *App) acquireNamedLock(name, busyFormat string, args ...any) (*lock.Lock, error) {
	return app.acquireNamed(lock.Acquire, name, busyFormat, args...)
}

// acquireNamedSharedLock is the shared-holder counterpart to acquireNamedLock.
// Several isolated children can share a prepared store, while setup or rename
// takes the exclusive side.
func (app *App) acquireNamedSharedLock(name, busyFormat string, args ...any) (*lock.Lock, error) {
	return app.acquireNamed(lock.AcquireShared, name, busyFormat, args...)
}

// acquireNamed is the body both wrappers share: acquire takes the exclusive or shared side.
func (app *App) acquireNamed(acquire func(dir, name string) (*lock.Lock, error), name, busyFormat string, args ...any) (*lock.Lock, error) {
	l, err := acquire(app.Paths.LocksDir(), name)
	if err != nil {
		if errors.Is(err, lock.ErrBusy) {
			return nil, errf(constants.ExitLockBusy, busyFormat, args...)
		}
		return nil, err
	}
	return l, nil
}

func isolationLifecycleLockName(tool string) string {
	return lockNameIsolationPrefix + tool
}

// acquireIsolationLifecycleReaders takes the shared side in canonical tool order.
// `run -i` holds it for the child lifetime. `use -i` and account rename take the
// exclusive side, while several isolated children may keep running concurrently.
func (app *App) acquireIsolationLifecycleReaders(tools []string) ([]*lock.Lock, error) {
	return app.acquireIsolationLifecycleLocks(tools, true)
}

func (app *App) acquireIsolationLifecycleWriters(tools []string) ([]*lock.Lock, error) {
	return app.acquireIsolationLifecycleLocks(tools, false)
}

func (app *App) acquireIsolationLifecycleLocks(tools []string, shared bool) ([]*lock.Lock, error) {
	wanted := map[string]bool{}
	for _, tool := range tools {
		wanted[tool] = true
	}
	locks := []*lock.Lock{}
	for _, tool := range constants.Tools {
		if !wanted[tool] {
			continue
		}
		var (
			l   *lock.Lock
			err error
		)
		if shared {
			l, err = app.acquireNamedSharedLock(isolationLifecycleLockName(tool),
				"another kae process is changing %s isolated account paths; retry shortly", tool)
		} else {
			l, err = app.acquireNamedLock(isolationLifecycleLockName(tool),
				"another kae process is using or changing %s isolated account paths; stop it or retry after it exits", tool)
		}
		if err != nil {
			releaseLocks(locks)
			return nil, err
		}
		locks = append(locks, l)
	}
	return locks, nil
}

// acquireConfigLock takes the shared config lock so config.toml edits do not
// race other kae processes. Released by the caller.
func (app *App) acquireConfigLock() (*lock.Lock, error) {
	path, err := filepath.EvalSymlinks(app.ConfigPath)
	if os.IsNotExist(err) {
		path = app.ConfigPath
	} else if err != nil {
		return nil, err
	}
	held, err := lock.Acquire(filepath.Dir(path), filepath.Base(path))
	if errors.Is(err, lock.ErrBusy) {
		return nil, errf(constants.ExitLockBusy, "another kae process is editing the config; retry shortly")
	}
	return held, err
}

// mutateState is the single seam for state.json writes: take the state lock,
// re-read the file, apply mutate, save. It returns the state as written, so a
// caller can act on the values it just recorded.
//
// It exists because the per-tool locks do not cover this file, so a copy loaded
// earlier in the command can already be stale — see docs/ARCHITECTURE.md
// ("Locking") for the lost update it closes. Two rules follow for callers: a
// *decision* about the state must be made inside mutate, not from a copy read
// before the lock; and a busy lock fails loudly, at once or after the wait of a
// command that waits (waitForLocks), which is safe here because the critical
// section is one read plus one atomic write and a switch that reaches it has a
// backup to restore from.
func (app *App) mutateState(mutate func(*state.State)) (*state.State, error) {
	return app.mutateStateChecked(func(st *state.State) error {
		mutate(st)
		return nil
	})
}

// mutateStateChecked is mutateState's error-returning form. The callback runs
// while state.lock is held; returning an error skips the state save. It exists
// for account removal, whose config edit must stay between its state preflight
// and state save without releasing and reacquiring the state lock.
func (app *App) mutateStateChecked(mutate func(*state.State) error) (*state.State, error) {
	l, err := app.acquireStateLock()
	if err != nil {
		return nil, err
	}
	defer l.Release()
	st, err := app.loadState()
	if err != nil {
		return nil, err
	}
	if err := mutate(st); err != nil {
		return nil, err
	}
	st.UpdatedAt = app.Now().UTC()
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		return nil, err
	}
	return st, nil
}

// inspectState runs a read-only decision while holding the state lock. A caller
// that acts on the answer afterwards must keep the outer lock that excludes every
// writer of the field it inspected; account rename does that with the tool and
// isolation lifecycle locks. Unlike mutateState this never writes, including on
// a refusal path.
func (app *App) inspectState(inspect func(*state.State) error) error {
	l, err := app.acquireStateLock()
	if err != nil {
		return err
	}
	defer l.Release()
	st, err := app.loadState()
	if err != nil {
		return err
	}
	return inspect(st)
}

// mutateSyncedAndFragment keeps preparation, the state record, and the fragment
// generated from it in one state critical section. prepare may be nil. Holding
// the lock before prepare ensures a busy state writer cannot be discovered only
// after prepare has materialized an isolated home or refreshed a snapshot.
//
// State and fragment cannot be one filesystem transaction. If fragment
// regeneration returns an error, this restores the pre-mutation state while the
// same lock is held; both individual file writes are atomic. A process crash
// between the two writes remains detectable as a derived-fragment mismatch.
func (app *App) mutateSyncedAndFragment(prepare func() error, mutate func(*state.State) bool) (*state.State, error) {
	regen := app.regenGlobalFragment
	if app.regenGlobalFragmentForTest != nil {
		regen = app.regenGlobalFragmentForTest
	}
	return app.mutateSyncedWithRegenerator(prepare, mutate, regen)
}

func (app *App) mutateSyncedWithRegenerator(prepare func() error, mutate func(*state.State) bool, regen func(*state.State) error) (*state.State, error) {
	l, err := app.acquireStateLock()
	if err != nil {
		return nil, err
	}
	defer l.Release()
	previous, err := app.loadState()
	if err != nil {
		return nil, err
	}
	if _, err := app.globalFragmentConsistent(previous); err != nil {
		return nil, err
	}
	if prepare != nil {
		if err := prepare(); err != nil {
			return nil, err
		}
	}
	st := cloneState(previous)
	changed := mutate(st)
	// A global managed-login record belongs to the synced account it names. Drop
	// it here, where every synced write passes, so a later selection of that
	// account cannot silently re-apply an opt-in made for an earlier one.
	if dropStaleGlobalManagedBinding(st) {
		changed = true
	}
	if !changed {
		consistent, _ := app.globalFragmentConsistent(st)
		if consistent {
			return st, nil
		}
		if err := regen(st); err != nil {
			return nil, l10n.Errorf("reconcile global mise fragment: %w", err)
		}
		return st, nil
	}
	st.UpdatedAt = app.Now().UTC()
	if err := saveSyncedStateAndFragment(previous, st,
		func(value *state.State) error { return state.Save(app.Paths.StateFile(), value) }, regen); err != nil {
		return nil, err
	}
	return st, nil
}

func cloneState(src *state.State) *state.State {
	dst := *src
	dst.Active = make(map[string]string, len(src.Active))
	for tool, accountName := range src.Active {
		dst.Active[tool] = accountName
	}
	dst.Synced = make(map[string]string, len(src.Synced))
	for tool, accountName := range src.Synced {
		dst.Synced[tool] = accountName
	}
	dst.ClaudeManagedBindings = maps.Clone(src.ClaudeManagedBindings)
	return &dst
}

// saveSyncedStateAndFragment is split out so the double-failure branch is
// deterministic to test. The production caller supplies atomic state and
// fragment writers and holds state.lock for the whole call.
func saveSyncedStateAndFragment(previous, next *state.State,
	save func(*state.State) error, regenerate func(*state.State) error,
) error {
	if err := save(next); err != nil {
		return err
	}
	if err := regenerate(next); err != nil {
		if restoreErr := save(previous); restoreErr != nil {
			return l10n.Errorf("regenerate global mise fragment: %w; restoring previous state also failed: %v", err, restoreErr)
		}
		return l10n.Errorf("regenerate global mise fragment (previous state restored): %w", err)
	}
	return nil
}

// editConfig applies mutate to config.toml through the comment-preserving
// editor, writes it back atomically, and reloads app.Config. The caller holds
// the config lock. This is the single config-mutation seam shared by
// account rm/rename and the kae profile commands.
func (app *App) editConfig(mutate func(*config.Editor)) error {
	return app.editConfigChecked(mutate, nil)
}

var errConfigEditedDuringSave = l10n.Errorf("configuration changed while saving")

func (app *App) editConfigChecked(mutate func(*config.Editor), check func(*config.Config) error) error {
	data, err := os.ReadFile(app.ConfigPath)
	if err != nil {
		return l10n.Errorf("read config for edit: %w", err)
	}
	if check != nil {
		info, err := os.Lstat(app.ConfigPath)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errConfigEditedDuringSave
		}
		current, _, err := config.Decode(data)
		if err != nil {
			return err
		}
		if err := check(current); err != nil {
			return err
		}
	}
	ed, err := config.NewEditor(data)
	if err != nil {
		return err
	}
	mutate(ed)
	out, err := ed.Bytes()
	if err != nil {
		return err
	}
	cfg, _, err := config.Decode(out)
	if err != nil {
		return err
	}
	if check != nil {
		latest, err := os.ReadFile(app.ConfigPath)
		if err != nil {
			return err
		}
		if !bytes.Equal(latest, data) {
			return errConfigEditedDuringSave
		}
	}
	if err := patch.WriteFileAtomic(app.ConfigPath, out, 0o600); err != nil {
		return l10n.Errorf("write config: %w", err)
	}
	app.Config = cfg
	return nil
}

// cmdError carries a deterministic exit code with its message, an l10n.Error:
// rendered English by Error() and localized only by a human sink (finish).
type cmdError struct {
	exit         int
	msg          *l10n.Error
	reason       string
	codexStartup *codexStartupFailure
	codexInUse   bool // another process uses the Codex login this launch needs
	// bindingUnchanged: a bind stopped before it touched the binding.
	bindingUnchanged bool
	// laterSaved: a capture was refused, because the saved login is later.
	laterSaved bool
	conflicts  []reloginSettingsConflict
	account    string // names the commands that clear conflicts
	relogin    []string
	recapture  *claudeRecapture
	// accountChoice is what a kae use refused for (accountChoiceError).
	accountChoice *claudeAccountChoice
	// resumeChoice is what a Claude resume refused for
	// (checkResumeAccountChoice).
	resumeChoice *claudeResumeChoice
	// unverifiedCodexVersion is the running Codex version that a relogin refused.
	unverifiedCodexVersion string
}

func (e *cmdError) Error() string { return e.msg.Error() }

// Unwrap returns every cause the format wrapped with %w (l10n.Error.Unwrap);
// exitOf still takes the exit code from the outermost cmdError, never from a
// cause.
func (e *cmdError) Unwrap() []error { return e.msg.Unwrap() }

// MessageFormat makes cmdError an l10n.Message.
func (e *cmdError) MessageFormat() (string, []any) { return e.msg.MessageFormat() }

// errf builds a cmdError. It hands its unchanged format and args to l10n.Errorf,
// which forwards them to fmt.Errorf, so errf stays a `go vet` printf wrapper
// that accepts %w.
func errf(exit int, format string, args ...any) *cmdError {
	return &cmdError{exit: exit, msg: l10n.Errorf(format, args...)}
}

func (e *cmdError) beforeBindingChange() *cmdError {
	e.bindingUnchanged = true
	return e
}

func (e *cmdError) forCodexInUse() *cmdError {
	e.codexInUse = true
	return e
}

func (e *cmdError) withReason(reason string) *cmdError {
	e.reason = reason
	return e
}

// withClaudeRelogin names the Claude re-login that clears the error, carried
// as the JSON report's relogin_command (claudeReloginArgv).
func (e *cmdError) withClaudeRelogin(account string) *cmdError {
	e.relogin = claudeReloginArgv(account)
	return e
}

// withClaudeRecapture names the login that clears an error no re-login clears,
// carried as the JSON report's recapture (claudeRecaptureRemedy).
func (e *cmdError) withClaudeRecapture(recapture claudeRecapture) *cmdError {
	e.recapture = &recapture
	return e
}

// exitOf maps an error to its deterministic exit code.
func exitOf(err error) int {
	var ce *cmdError
	switch {
	case err == nil:
		return constants.ExitOK
	case errors.As(err, &ce):
		return ce.exit
	case errors.Is(err, artifact.ErrUnsafe):
		return constants.ExitUnsafeRefused
	case errors.Is(err, installation.ErrUnsafe), errors.Is(err, integration.ErrUnsafe), errors.Is(err, integration.ErrChanged):
		return constants.ExitUnsafeRefused
	case errors.Is(err, adapter.ErrUnsupported):
		return constants.ExitUnsupported
	case errors.Is(err, secret.ErrUnavailable):
		return constants.ExitSecretStore
	case errors.Is(err, lock.ErrBusy):
		return constants.ExitLockBusy
	case errors.Is(err, os.ErrPermission):
		return constants.ExitPermission
	default:
		return constants.ExitError
	}
}

// errorReport is the JSON error contract.
type errorReport struct {
	SchemaVersion  int                       `json:"schema_version"`
	OK             bool                      `json:"ok"`
	ErrorCode      constants.ReportErrorCode `json:"error_code"`
	Message        string                    `json:"message"`
	Reason         string                    `json:"reason,omitempty"`
	PreservationID string                    `json:"preservation_id,omitempty"`
	CodexStartup   *codexStartupFailure      `json:"codex_startup,omitempty"`
	Conflicts      []reloginSettingsConflict `json:"conflicts,omitempty"`
	ReloginCommand []string                  `json:"relogin_command,omitempty"`
	Recapture      *claudeRecapture          `json:"recapture,omitempty"`
	AccountChoice  *claudeAccountChoice      `json:"account_choice,omitempty"`
	// ResumeAccountChoice is the resume preview's account_choice of a refused
	// Claude resume.
	ResumeAccountChoice *claudeResumeChoice `json:"resume_account_choice,omitempty"`
	// LiveState is what a failed shared switch left (liveStateError), absent when
	// kae cannot tell.
	LiveState constants.LiveState `json:"live_state,omitempty"`
	// UnverifiedCodexVersion is that of managedCodexReloginReport, for a refused apply.
	UnverifiedCodexVersion string `json:"unverified_codex_version,omitempty"`
}

// finish reports err in the requested format and returns the exit code.
func finish(opts commonOpts, err error) int {
	return finishWithPreservation(opts, err, "")
}

func finishWithPreservation(opts commonOpts, err error, preservationID string) int {
	if err == nil {
		return constants.ExitOK
	}
	exit := exitOf(err)
	var classified *cmdError
	isClassified := errors.As(err, &classified)
	if opts.Format == formatJSON {
		var reason string
		var startup *codexStartupFailure
		var conflicts []reloginSettingsConflict
		var relogin []string
		var recapture *claudeRecapture
		var choice *claudeAccountChoice
		var resumeChoice *claudeResumeChoice
		var codexVersion string
		if isClassified {
			reason = classified.reason
			startup = classified.codexStartup
			conflicts = classified.conflicts
			relogin = classified.relogin
			recapture = classified.recapture
			choice = classified.accountChoice
			resumeChoice = classified.resumeChoice
			codexVersion = classified.unverifiedCodexVersion
		}
		if reason == "" && exit == constants.ExitLockBusy {
			reason = opts.lockBusyReason
		}
		encodeJSON(errorReport{
			SchemaVersion:          constants.SchemaVersion,
			OK:                     false,
			ErrorCode:              constants.ErrorCode(exit),
			Message:                err.Error(),
			Reason:                 reason,
			PreservationID:         preservationID,
			CodexStartup:           startup,
			Conflicts:              conflicts,
			ReloginCommand:         relogin,
			Recapture:              recapture,
			AccountChoice:          choice,
			ResumeAccountChoice:    resumeChoice,
			LiveState:              liveStateOf(err),
			UnverifiedCodexVersion: codexVersion,
		})
		return exit
	}
	fmt.Fprintln(os.Stderr, "kae:", l10n.Render(err))
	if isClassified {
		printReloginConflictHints(os.Stderr, classified.account, classified.conflicts)
		printAccountChoiceHints(os.Stderr, classified.accountChoice)
		if rc := classified.resumeChoice; rc != nil {
			printAccountChoiceHints(os.Stderr, &claudeAccountChoice{Pairs: rc.Pairs, ApproveCommand: rc.ApproveCommand})
		}
	}
	if preservationID != "" {
		infof("Restore the previous shared-config login with: kae preservation restore %s", preservationID)
	}
	return exit
}

// commonOpts are flags shared by every structured command.
type commonOpts struct {
	Format     string
	DryRun     bool
	Yes        bool
	NoColor    bool
	ConfigPath string
	// IdentityOverride carries `kae add --identity <value>`: the login identity
	// to record when auto-detection is unavailable. Empty for every other command.
	IdentityOverride string
	// Full carries `--full` / `-f` of status, accounts and ls: the account
	// tables keep their Identity and Driver columns (printAccountTable). False
	// for every other command.
	Full bool
	// NoRestart carries `--no-restart` (kae use, add and rollback): a resident
	// daemon not using the account the command leaves live gets a warning instead of a restart.
	// ResidentHook marks the hook shape (`kae use --auto`), which only warns too,
	// even with --yes (docs/CLI.md § kae use Semantics, **Resident processes
	// (codex)**). Both are false for every other command.
	NoRestart    bool
	ResidentHook bool
	// Force carries kae use --force and kae run --resume --force;
	// CheckConversations marks a kae use run, the only one
	// checkClaudeAccountChoice checks.
	Force              bool
	CheckConversations bool
	RunNoPrompt        bool
	RunExec            bool
	// RunResume is the conversation ID of the short form kae run --resume
	// <uuid> <tool> <account>, the only launch that checkResumeAccountChoice checks
	// for Claude and resumeInCopy for Codex.
	RunResume string
	// switchRecord pins --switch-on-exit and --headless to the original shared record.
	switchRecord string
	headless     bool
	// RunManagedLogin carries kae run -i --managed-login: the Claude child reads
	// the account's selected managed login instead of the account store.
	RunManagedLogin  bool
	RunTerminalLocal bool
	RunPassEnv       []string
	lockBusyReason   string
}

// parseCommon parses the flag portion of a command line (positionals are
// separated beforehand by splitArgs) and normalizes --json into Format.
// extra, when non-nil, registers command-specific flags on the same set.
func parseCommon(name string, args []string, withDryRun bool, extra func(*flag.FlagSet)) (commonOpts, bool) {
	return parseCommonWithFlagErrors(name, args, withDryRun, false, extra)
}

func parseCommonWithFlagErrors(name string, args []string, withDryRun, jsonErrors bool, extra func(*flag.FlagSet)) (commonOpts, bool) {
	var opts commonOpts
	fs := newFlagSet(name)
	jsonFlag := registerCommonFlags(fs, &opts, withDryRun)
	if extra != nil {
		extra(fs)
	}
	help := snapshotFlags(fs) // before the wrappers hide the Values' types
	failed := recordSetFailures(fs)
	if err := fs.Parse(args); err != nil {
		if jsonErrors && !errors.Is(err, flag.ErrHelp) {
			finish(commonOpts{Format: formatJSON}, errf(constants.ExitUsage, "invalid command-line flags"))
			return opts, false
		}
		reportParseError(fs, args, err, *failed, help)
		return opts, false
	}
	if *jsonFlag {
		opts.Format = formatJSON
	}
	if opts.Format != formatText && opts.Format != formatJSON {
		if jsonErrors {
			finish(commonOpts{Format: formatJSON}, errf(constants.ExitUsage, "invalid command-line flags"))
			return opts, false
		}
		usageError("unsupported format: %s", opts.Format)
		return opts, false
	}
	return opts, true
}

// registerCommonFlags registers the flags every command accepts (format/json/
// yes/no-color/config, plus dry-run when withDryRun) on fs and returns the
// --json shorthand pointer. Shared by parseCommon (the real parse) and
// flagSetFor (the completion-backend flag enumerator), so the flag set listed by
// `kae __complete flags` never drifts from what the parser accepts.
func registerCommonFlags(fs *flag.FlagSet, opts *commonOpts, withDryRun bool) *bool {
	fs.StringVar(&opts.Format, "format", formatText, "output format: text or json")
	jsonFlag := fs.Bool("json", false, "shorthand for --format json")
	fs.BoolVar(&opts.Yes, "yes", false, "answer confirmations yes without asking")
	fs.BoolVar(&opts.NoColor, "no-color", false, "disable color in human text output")
	fs.StringVar(&opts.ConfigPath, "config", "", "explicit config file path")
	if withDryRun {
		fs.BoolVar(&opts.DryRun, "dry-run", false, "print planned actions without writing")
	}
	return jsonFlag
}

// registerScopeFlags registers the environment selector flags shared by
// `kae use` and `kae pin`: -s/--shared (the default) and -i/--isolated. The
// help text is generic because it only surfaces on a flag parse error; the
// hand-written help in printHelp documents the per-verb meaning.
func registerScopeFlags(fs *flag.FlagSet, shared, isolated *bool) {
	fs.BoolVar(shared, "shared", false, "shared environment (default)")
	fs.BoolVar(shared, "s", false, "alias for --shared")
	fs.BoolVar(isolated, "isolated", false, "isolated environment")
	fs.BoolVar(isolated, "i", false, "alias for --isolated")
}

// registerProfileFlag registers the --profile flag and its -P short form,
// shared by bare `kae use`, `kae run`, and `kae mise init`.
func registerProfileFlag(fs *flag.FlagSet, p *string) {
	fs.StringVar(p, "profile", "", "profile to resolve (default: $KAE_PROFILE, then config default_profile)")
	fs.StringVar(p, "P", "", "alias for --profile")
}

// resolveScope validates the mutually-exclusive scope flags and reports the
// selected environment. ok is false (and a usage error already emitted) when
// both are set; shared is the default, so isolatedMode echoes isolated.
func resolveScope(shared, isolated bool) (isolatedMode, ok bool) {
	if shared && isolated {
		usageError("--shared and --isolated are mutually exclusive")
		return false, false
	}
	return isolated, true
}
