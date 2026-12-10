package cmd

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

const statuslineInputByteLimit = 1 << 20

type claudeLaunchTime struct {
	earliest time.Time
	latest   time.Time
}

func CmdStatusline(ctx context.Context, args []string) int {
	if len(args) != 1 || args[0] != constants.ToolClaude {
		return cmdClaudeLaunchDiagnostic(ctx, args)
	}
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
	env := adapter.Env{Home: home, Getenv: os.Getenv, LookupEnv: os.LookupEnv}
	p, now, parsed := paths.Resolve(env.Getenv, home), time.Now(), claudeadapter.ParseStatuslineInput(input)
	summary, err := claudeParsedStatusline(ctx, p, env, parsed, now)
	// After the summary is decided and before it is printed; it changes neither.
	recordClaudeStatuslineSession(p, env, parsed, now)
	if err != nil {
		return finish(commonOpts{}, err)
	}
	if summary != "" {
		fmt.Fprintln(os.Stdout, summary)
	}
	return constants.ExitOK
}

func claudeStatusline(ctx context.Context, p paths.Paths, env adapter.Env, input []byte, now time.Time) (string, error) {
	return claudeParsedStatusline(ctx, p, env, claudeadapter.ParseStatuslineInput(input), now)
}

func claudeParsedStatusline(ctx context.Context, p paths.Paths, env adapter.Env, input claudeadapter.StatuslineInput, now time.Time) (string, error) {
	var held *lock.Lock
	defer func() { held.Release() }()
	return formatStatuslineInput(input, now, func() claudeadapter.StatuslineDestination {
		var attribution claudeLaunchReport
		attribution, held = claudeLaunchAttribution(ctx, p, env, "", os.Getppid(), now, claudeAncestorStartedAt)
		return claudeadapter.StatuslineDestination{Dir: attribution.dir, Owner: attribution.digest, Generation: attribution.generation, Current: func() bool {
			current, found, err := account.Load(attribution.dir)
			return err == nil && found && current.Tool == constants.ToolClaude && current.Name == attribution.Account &&
				current.CapturedAt.Equal(attribution.generation) && (current.ClaudeIdentityDigest == "" || current.ClaudeIdentityDigest == attribution.digest)
		}}
	})
}

// recordClaudeStatuslineSession keeps the session's last window value for
// session adoption (docs/CLI.md § Claude statusline input) when the callback
// comes from the real-home shared store. Failures are silent: the statusline's
// output and exit code never depend on it.
func recordClaudeStatuslineSession(p paths.Paths, env adapter.Env, input claudeadapter.StatuslineInput, now time.Time) {
	if input.SessionID == "" || !claudeRealHomeSharedSession(p, env) {
		return
	}
	_ = claudeadapter.RecordStatuslineSession(p.StateDir, input.SessionID, input.Session, now)
}

// claudeRealHomeSharedSession reports a direct shared launch (which has no
// credential directory) with no authentication override, whose
// CLAUDE_CONFIG_DIR is unset or names the real-home ~/.claude.
func claudeRealHomeSharedSession(p paths.Paths, env adapter.Env) bool {
	if !(claudeadapter.Claude{}).CanAttributeLocalLogin(env) {
		return false
	}
	if _, scope := claudeScopedStatuslineAccount(p, env); scope != constants.ClaudeLaunchScopeDirectShared {
		return false
	}
	dir := env.Getenv(isolationEnvVar(constants.ToolClaude))
	return dir == "" || filepath.IsAbs(dir) && filepath.Clean(dir) == filepath.Join(env.Home, ".claude")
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

func claudeScopedStatuslineAccount(p paths.Paths, env adapter.Env) (string, string) {
	credDir := env.Getenv(credentialEnvVar(constants.ToolClaude))
	scope := env.Getenv(constants.EnvKaeClaudeRunAccount)
	name, _, _ := strings.Cut(scope, ":")
	if config.ValidName(name) && scope == claudeRunScope(name, env.Getenv) {
		return name, constants.ClaudeLaunchScopeTemporaryShared
	}
	if credDir == "" {
		return "", constants.ClaudeLaunchScopeDirectShared
	}
	name = filepath.Base(credDir)
	if p.CredStoreDir(constants.ToolClaude, name) != credDir {
		return "", constants.ClaudeLaunchScopeUnmanaged
	}
	return name, constants.ClaudeLaunchScopeAccountStore
}

func claudeStatuslineAccount(ctx context.Context, p paths.Paths, name, configPath string) (string, string, time.Time) {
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
	home := app.Env.Getenv(isolationEnvVar(constants.ToolClaude))
	if name == "" || (home != "" && !filepath.IsAbs(home)) || app.isKaeManagedHomeOverride(home) ||
		app.Env.Getenv(credentialEnvVar(constants.ToolClaude)) != "" {
		st.ClaudeSharedSelection = nil
		return
	}
	at, bootID := claudeSelectionClock(app.Now())
	st.ClaudeSharedSelection = &state.ClaudeSharedSelection{Scope: claudeRunScope(name, app.Env.Getenv), At: at, BootID: bootID}
}

func (app *App) beginTemporaryClaudeSelection(before *state.State) (func(), error) {
	name := before.Active[constants.ToolClaude]
	if sel := before.ClaudeSharedSelection; sel == nil || sel.Scope != claudeRunScope(name, app.Env.Getenv) {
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
		// An unclosed interval vetoes future direct observations until the next selection.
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
	if !config.ValidName(name) || selection.At.IsZero() || selection.Scope != claudeRunScope(name, env.Getenv) {
		return "", nil, constants.ClaudeLaunchReasonSelectionUnavailable
	}
	clock, bootID := claudeSelectionClock(now)
	start := startedAt(ctx, parent)
	if bootID != selection.BootID || !start.earliest.After(selection.At) || start.earliest.After(clock) ||
		slices.ContainsFunc(selection.Temporary, func(run state.ClaudeTemporaryRun) bool {
			return !start.latest.Before(run.From) && (run.To.IsZero() || !start.earliest.After(run.To))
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

func formatClaudeStatusline(input []byte, now time.Time, destination func() claudeadapter.StatuslineDestination) (string, error) {
	return formatStatuslineInput(claudeadapter.ParseStatuslineInput(input), now, destination)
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
