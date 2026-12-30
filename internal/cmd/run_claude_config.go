package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

func (app *App) runClaudeSharedConfig(ctx context.Context, opts commonOpts, target runTarget, child []string, relink bool) int {
	home := app.Paths.ClaudeSharedRunDir(target.Account)
	if relink && opts.DryRun {
		_, selected, err := app.selectedClaudeLoginHome(target.Account)
		if err != nil {
			return finish(opts, err)
		}
		if selected != "" {
			home = selected
		}
		return app.runClaudeRelink(ctx, opts, target.Account, home)
	}
	if warnings := (claudeadapter.Claude{}).CredentialOverrideWarnings(app.Env); !relink && len(warnings) > 0 {
		for _, warning := range warnings {
			warnMessage(warning)
		}
		return finish(opts, errf(constants.ExitUnsafeRefused, "remove the Claude authentication overrides before using --shared-config"))
	}
	if !relink && filepath.Base(child[0]) == "claude" {
		var err error
		child, err = claudeSharedRunArgs(child)
		if err != nil {
			return finish(opts, err)
		}
	}
	lifecycle, err := app.acquireIsolationLifecycleReaders([]string{constants.ToolClaude})
	if err != nil {
		return finish(opts, err)
	}
	defer releaseLocks(lifecycle)
	launch, err := app.acquireClaudeLaunchLeases(ctx, target.Account, relink)
	if err != nil {
		return finish(opts, err)
	}
	defer launch.release()
	nativeApp, runLeases, prepare, parallel := launch.native, launch.leases, launch.prepare, launch.parallel
	if opts.headless {
		conversation, err := nativeApp.acquireClaudeDataLease(ctx, claudeHeadlessLeasePrefix, strings.ToLower(opts.RunResume), false, false)
		if err != nil {
			return finish(opts, err)
		}
		defer conversation.Close()
		lifecycle = append(lifecycle, conversation)
	}

	// Resolved under the account's native lease, which a rename of the
	// account holds exclusively: a renamed account's login stays where its
	// earlier name made it (docs/ADAPTERS.md § Managed login source).
	nativeShared, selected, err := nativeApp.selectedClaudeLoginHome(target.Account)
	if err != nil {
		return finish(opts, err)
	}
	if selected != "" {
		if relink {
			return nativeApp.runClaudeRelink(ctx, opts, target.Account, selected)
		}
		return nativeApp.runClaudeNativeConfig(ctx, opts, target, child, app.Paths.DataDir, nativeShared, selected, lifecycle, runLeases, prepare, parallel)
	}
	if err := nativeApp.checkClaudeConfiguredData(app.Paths.DataDir); err != nil {
		return finish(opts, err)
	}
	if relink {
		return app.runClaudeRelink(ctx, opts, target.Account, home)
	}
	entry := app.isolationEntryFor(target, home)
	be, err := app.secretBackend()
	if err != nil {
		return finish(opts, err)
	}
	if prepare {
		if err := app.prepareClaudeSharedRun(ctx, be, entry, opts.RunNoPrompt); err != nil {
			return finish(opts, err)
		}
	}
	if prepare && parallel {
		if err := downgradeClaudeRunLeases(target.Account, runLeases...); err != nil {
			return finish(opts, err)
		}
		selected, err := nativeApp.selectedClaudeNativeHome(nativeShared)
		if err != nil {
			return finish(opts, err)
		}
		if selected != "" {
			return finish(opts, errf(constants.ExitLockBusy, claudePreparationBusy, target.Account))
		}
	}
	// Conversion can momentarily release the flock. Validate under the shared
	// lock we will keep, including if another writer finished during conversion.
	result, err := app.prepareClaudeSharedSettings(ctx, home, entry.CredDir, checkClaudeLinks)
	if err != nil {
		return finish(opts, err)
	}
	if len(result.Items) > 0 && opts.Format != formatJSON {
		notef("Claude account %s has local shared-settings overrides (%s); to back them up and relink, run: kae run --relink-shared-config claude %s",
			target.Account, l10n.List(result.Items), target.Account)
	}
	if err := validateClaudeSharedSettings(ctx, home, app.Env.Home); err != nil {
		return finish(opts, err)
	}
	ownerCheck := claudeVerifyOwner
	if parallel {
		ownerCheck = claudeVerifyCurrent
	}
	err = app.checkClaudeRunLogin(ctx, be, entry, opts.RunNoPrompt, ownerCheck)
	if err := nativeApp.claudeLaunchLoginError(target.Account, "", err); err != nil {
		return finish(opts, err)
	}
	if err := app.carryClaudeRunSettings(ctx, target.Account, home); err != nil {
		return finish(opts, err)
	}
	if opts.RunNoPrompt {
		if err := verifyClaudeRunTrust(ctx, home); err != nil {
			return finish(opts, err)
		}
	}
	if err := nativeApp.checkClaudeConfiguredData(app.Paths.DataDir); err != nil {
		return finish(opts, err)
	}
	env := []string{entry.EnvVar + "=" + home, entry.CredEnvVar + "=" + entry.CredDir, runAccountEnv([]runTarget{target})}
	env = append(env, app.claudeLoginBrowserEnv(target.Tool, target.Account)...)
	if child, err = app.withCredentialSettings(child, entry.CredDir); err != nil {
		return finish(opts, err)
	}
	locks := append(lifecycle, runLeases...)
	if !opts.RunExec {
		ctx = runner.WithRunLocks(ctx, locks...)
	}
	if err := app.checkClaudeResumeLaunch(ctx, opts, target.Account); err != nil {
		return finish(opts, err)
	}
	return launchSharedConfigChild(ctx, opts, constants.ToolClaude, env, locks, child)
}

// claudeLaunchLeases is what a Claude shared-config launch holds while its child
// runs after the claude isolation lifecycle reader: the account's run lock and
// native lease. prepare reports that both leases are exclusive, so the launch may
// prepare the home; native is app scoped to the canonical data directory.
type claudeLaunchLeases struct {
	native            *App
	leases            []*lock.Lock
	prepare, parallel bool
}

// release closes the leases in the reverse order of acquireClaudeLaunchLeases.
func (l claudeLaunchLeases) release() {
	for i := len(l.leases) - 1; i >= 0; i-- {
		l.leases[i].Close()
	}
}

// acquireClaudeLaunchLeases takes the leases of a shared-config launch of account
// (docs/ADAPTERS.md § Claude shared-config launch). The caller holds the claude
// isolation lifecycle reader, which comes first in the global lock order
// (docs/ARCHITECTURE.md § Locking). It prefers the exclusive side for preparation
// and, unless exclusive asks for it alone, falls back to the shared side when
// another launch of the account holds the native lease. kae run -s takes the same
// leases for its claude child after its tool locks (run_claude_reference.go).
func (app *App) acquireClaudeLaunchLeases(ctx context.Context, account string, exclusive bool) (claudeLaunchLeases, error) {
	nativeApp, err := app.withCanonicalClaudeData(ctx)
	if err != nil {
		return claudeLaunchLeases{}, err
	}
	parallel := app.claudeRunAllowsParallel()
	runLock, prepare, err := app.acquireClaudeSharedRun(ctx, account, exclusive || !parallel)
	if err != nil {
		return claudeLaunchLeases{}, err
	}
	native, err := nativeApp.acquireClaudeNativeLease(ctx, account, !prepare, false)
	if err != nil && exitOf(err) == constants.ExitLockBusy && prepare && parallel && !exclusive {
		native, err = nativeApp.acquireClaudeNativeLease(ctx, account, true, false)
		if err == nil {
			prepare = false
			if downgradeErr := runLock.Downgrade(); downgradeErr != nil {
				native.Close()
				err = errf(constants.ExitLockBusy, claudePreparationBusy, account)
			}
		}
	}
	if err != nil {
		runLock.Close()
		return claudeLaunchLeases{}, err
	}
	return claudeLaunchLeases{native: nativeApp, leases: []*lock.Lock{runLock, native}, prepare: prepare, parallel: parallel}, nil
}

func claudeSharedRunArgs(child []string) ([]string, error) {
	var settingsSeen bool
	var precedingOptionMayTakeValue bool
	for i := 1; i < len(child); i++ {
		if claudeShortBundleContainsLongOption(child[i]) {
			return nil, errf(constants.ExitUsage, "Claude long options and the prompt separator must be separate arguments")
		}
		if child[i] == "--" {
			// A preceding option may consume the delimiter as its value.
			if precedingOptionMayTakeValue {
				for _, arg := range child[i+1:] {
					if claudeSettingsFlag(arg) || claudeShortBundleContainsLongOption(arg) {
						return nil, errf(constants.ExitUsage, "Claude settings flags must precede the prompt separator")
					}
				}
			}
			break
		}
		flag, value, inline := strings.Cut(child[i], "=")
		switch flag {
		case "--setting-sources":
			return nil, errf(constants.ExitUnsupported, "Claude --setting-sources is unsupported for this kae launch")
		case "--settings":
			if settingsSeen {
				return nil, errf(constants.ExitUsage, "Claude --settings may be specified only once for this kae launch")
			}
			if precedingOptionMayTakeValue {
				return nil, errf(constants.ExitUsage, "Claude --settings must follow a complete argument")
			}
			end := i + 1
			if !inline && end < len(child) && !strings.HasPrefix(child[end], "-") {
				value = child[end]
				end++
			}
			if strings.TrimSpace(value) == "" {
				return nil, errf(constants.ExitUsage, "Claude --settings requires JSON or a settings file")
			}
			settings, err := claudeRunPermissionSettings(value)
			if err != nil {
				return nil, err
			}
			// Claude receives the bytes we checked even when the caller supplied a path.
			child = slices.Replace(slices.Clone(child), i, end, flag, settings)
			settingsSeen = true
			i++
		default:
			mayTakeValue, requiresValue := claudeOptionArity(flag)
			precedingOptionMayTakeValue = !inline && mayTakeValue
			if !inline && requiresValue && i+1 < len(child) {
				if claudeSettingsFlag(child[i+1]) {
					return nil, errf(constants.ExitUsage, "Claude --settings must follow a complete argument")
				}
				i++
				precedingOptionMayTakeValue = false
			}
		}
	}
	return child, nil
}

func claudeOptionArity(arg string) (mayConsumeOption, requiresValue bool) {
	// Boolean and optional-value options cannot consume the next option token.
	switch arg {
	case "--allow-dangerously-skip-permissions", "--ax-screen-reader", "--background", "--bare", "--bg",
		"--brief", "--chrome", "--cloud", "--continue", "--dangerously-skip-permissions", "--debug", "--desktop",
		"--disable-slash-commands", "--exclude-dynamic-system-prompt-sections", "--fork-session",
		"--forward-subagent-text", "--from-pr", "--help", "--ide", "--include-hook-events", "--include-partial-messages",
		"--no-chrome", "--no-session-persistence", "--print", "--prompt-suggestions", "--remote-control",
		"--replay-user-messages", "--restricted", "--resume", "--safe-mode", "--strict-mcp-config",
		"--teleport", "--tmux", "--verbose", "--version", "--worktree":
		return false, false
	case "--add-dir", "--agent", "--agents", "--allowedTools", "--allowed-tools", "--append-system-prompt",
		"--append-system-prompt-file", "--autocompact", "--betas", "--debug-file", "--disallowedTools",
		"--disallowed-tools", "--effort", "--environment", "--fallback-model", "--file", "--input-format",
		"--json-schema", "--max-budget-usd", "--mcp-config", "--model", "--name", "--output-format",
		"--permission-mode", "--permission-prompts", "--plugin-dir", "--plugin-url",
		"--remote-control-session-name-prefix", "--session-id", "--system-prompt", "--system-prompt-file",
		"--system-prompt-snapshot", "--tools":
		return true, true
	}
	short, option := strings.CutPrefix(arg, "-")
	if !option {
		return false, false
	}
	for i, r := range short {
		switch r {
		case 'c', 'h', 'p', 'v':
			continue
		case 'd', 'r', 'w':
			return false, false
		case 'n':
			separate := i == len(short)-1
			return separate, separate
		default:
			return true, false
		}
	}
	return false, false
}

func claudeSettingsFlag(arg string) bool {
	flag, _, _ := strings.Cut(arg, "=")
	return flag == "--settings" || flag == "--setting-sources"
}

func claudeShortBundleContainsLongOption(arg string) bool {
	short, ok := strings.CutPrefix(arg, "-")
	if !ok || strings.HasPrefix(short, "-") {
		return false
	}
	// Claude can parse the suffix after boolean short switches as a long option.
	return strings.HasPrefix(strings.TrimLeft(short, "chpv"), "-")
}

const claudeRunPermissionSettingsLimit = 64 << 10

func claudeRunPermissionSettings(value string) (string, error) {
	refusal := errf(constants.ExitUnsafeRefused, "Claude --settings with --shared-config requires valid permission rules")
	if len(value) > claudeRunPermissionSettingsLimit {
		return "", refusal
	}
	data := []byte(strings.Trim(value, " \t\r\n"))
	if len(data) == 0 || data[0] != '{' {
		var err error
		data, err = readClaudeSettingsFile(value, claudeRunPermissionSettingsLimit)
		if err != nil {
			return "", errf(constants.ExitUnsafeRefused, "cannot read Claude --settings file")
		}
	}
	if len(data) > claudeRunPermissionSettingsLimit || !utf8.Valid(data) {
		return "", refusal
	}
	if _, err := patch.ParseJSONPointerDocument(data); err != nil {
		return "", refusal
	}
	var settings map[string]json.RawMessage
	if json.Unmarshal(data, &settings) != nil || len(settings) != 1 || !validClaudeRunPermissions(settings["permissions"]) {
		return "", refusal
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		return "", refusal
	}
	return compact.String(), nil
}

func validClaudeRunPermissions(data json.RawMessage) bool {
	var permissions map[string]json.RawMessage
	if json.Unmarshal(data, &permissions) != nil || permissions == nil {
		return false
	}
	for name, value := range permissions {
		switch name {
		case "allow", "ask", "deny":
			var rules []string
			if json.Unmarshal(value, &rules) != nil || rules == nil || slices.ContainsFunc(rules, func(rule string) bool {
				return !validClaudePermissionRule(rule)
			}) {
				return false
			}
		case "denyInsteadOfPrompting":
			if string(value) != "true" && string(value) != "false" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func validClaudePermissionRule(rule string) bool {
	name, selector, hasSelector := strings.Cut(strings.TrimSpace(rule), "(")
	if name == "" || strings.ContainsFunc(name, func(r rune) bool {
		return r == ')' || unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return false
	}
	return !hasSelector || (strings.HasSuffix(selector, ")") && !strings.ContainsRune(selector, 0))
}

func readClaudeSettingsFile(path string, limit int64) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, l10n.Errorf("invalid config file")
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if int64(len(data)) > limit {
		return nil, l10n.Errorf("invalid config file")
	}
	return data, err
}

func (app *App) prepareClaudeSharedRun(ctx context.Context, be secret.Backend, entry isolationEntry, strict bool) error {
	if _, err := app.prepareClaudeSharedSettings(ctx, entry.Dir, entry.CredDir, prepareClaudeLinks); err != nil {
		return err
	}
	if err := validateClaudeSharedSettings(ctx, entry.Dir, app.Env.Home); err != nil {
		return err
	}
	if err := app.materializeDirCredential(ctx, be, constants.ToolClaude, entry.Account, entry.Dir, false, dirCredentialClaudeSharedRun); err != nil {
		if exitOf(err) == constants.ExitAuthMissing {
			return app.claudeRunLoginError(constants.RunAuthMissing, entry.Account)
		}
		return err
	}
	if err := app.checkClaudeRunLogin(ctx, be, entry, strict, claudeSkipOwner); err != nil {
		return err
	}
	return app.inheritClaudeRunSettings(ctx, entry.Dir)
}

const (
	claudePreparationBusy = "Claude credential store preparation is busy for %s; retry shortly"
	claudeLinksBusy       = "the links to Claude's shared items (%s) are missing or out of date, and kae does not change them while another Claude conversation of this account runs; close this account's other Claude conversations, then run this again"
	// claudeSettingsWithdrawn names kinds of settings (claudeRunSettingKinds).
	claudeSettingsWithdrawn = "settings removed or turned off in your ordinary Claude (%s) stay in use while another Claude conversation of this account runs; close this account's other Claude conversations, then run this again"
	claudeStoreNeedsPrep    = "Claude's credential store or home for %s needs preparation; retry after the other runs exit"
)

func claudeSharedRunLockName(account string) string { return "claude-shared-run-" + account }

func (app *App) claudeRunAllowsParallel() bool {
	// Explicit macOS file mode cannot reliably refresh with separate config
	// and credential directories. See ADAPTERS.md § Claude shared-config launch.
	return app.Env.GOOS != "darwin" || app.Env.Getenv(constants.EnvKaeClaudeDriver) != constants.DriverValueFile
}

// acquireClaudeStorePreparation excludes active Claude launches before changing
// target's credential store.
func (app *App) acquireClaudeStorePreparation(ctx context.Context, target runTarget) (*lock.Lock, error) {
	if target.Tool != constants.ToolClaude || app.credStoreDir(target.Tool, target.Account) == "" {
		return nil, nil
	}
	held, _, err := app.acquireClaudeSharedRun(ctx, target.Account, true)
	return held, err
}

// claudeSharedRunBusy names both kinds of holder of an account's leases, because a
// refused acquisition cannot tell them apart.
const claudeSharedRunBusy = "claude/%s is in use; close its Claude conversations opened with kae run, or let another kae command on that account finish, then run this again"

// downgradeClaudeRunLeases keeps the shared side of each lease after
// preparation. Another writer that wins the conversion makes it lock_busy.
func downgradeClaudeRunLeases(account string, leases ...*lock.Lock) error {
	for _, lease := range leases {
		if err := lease.Downgrade(); err != nil {
			if errors.Is(err, lock.ErrBusy) {
				return errf(constants.ExitLockBusy, claudePreparationBusy, account)
			}
			return err
		}
	}
	return nil
}

// acquireClaudeSharedRun prefers the writer for preparation and falls back to a
// reader for launches that can use an already prepared home.
func (app *App) acquireClaudeSharedRun(ctx context.Context, account string, exclusive bool) (*lock.Lock, bool, error) {
	name := claudeSharedRunLockName(account)
	if exclusive {
		held, err := app.acquireNamedLock(name, claudeSharedRunBusy, account)
		return held, err == nil, err
	}
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		held, err := lock.Acquire(app.Paths.LocksDir(), name)
		if !errors.Is(err, lock.ErrBusy) {
			return held, err == nil, err
		}
		held, err = lock.AcquireShared(app.Paths.LocksDir(), name)
		if !errors.Is(err, lock.ErrBusy) {
			return held, false, err
		}
		if wait.Err() != nil {
			return nil, false, errf(constants.ExitLockBusy, claudePreparationBusy, account)
		}
		app.sleep(wait, 25*time.Millisecond)
	}
}

func (app *App) prepareClaudeIsolatedRun(ctx context.Context, be secret.Backend, target runTarget,
	lease *lock.Lock, prepare, parallel, fromProfile bool,
) (string, error) {
	entry := app.isolationEntryFor(target, app.Paths.GlobalIsolatedHomeDir(target.Tool, target.Account))
	if prepare {
		if _, err := app.prepareGlobalIsolatedHome(ctx, be, target.Tool, target.Account, fromProfile, dirCredentialClaudeIsolatedRun); err != nil {
			return "", l10n.Errorf("prepare isolated home for %s/%s: %w", target.Tool, target.Account, err)
		}
		if !parallel || !app.claudeIsolatedHomeReady(ctx, be, entry) {
			return entry.Dir, nil
		}
		if err := downgradeClaudeRunLeases(target.Account, lease); err != nil {
			return "", err
		}
	}
	// Flock conversion can release the writer before acquiring the reader.
	// Check the layout and login under the lease that will protect the child.
	if !app.claudeIsolatedHomeReady(ctx, be, entry) {
		return "", errf(constants.ExitLockBusy, claudeStoreNeedsPrep, target.Account)
	}
	return entry.Dir, nil
}

func (app *App) claudeIsolatedHomeReady(ctx context.Context, be secret.Backend, entry isolationEntry) bool {
	realHome, dataRoot, err := app.claudeSharedRoots()
	if err != nil || app.prepareClaudeSharedDirs(entry.Dir, entry.CredDir, realHome, dataRoot, false) != nil {
		return false
	}
	// Merely creating a shared-config home also creates the isolated parent.
	// Require its own identity file before skipping isolated preparation.
	if _, err := os.Lstat(filepath.Join(entry.Dir, ".claude.json")); err != nil {
		return false
	}
	// An older home can still hold a newer copy that needs migration.
	legacy, found, err := app.dirCredentialSpec(ctx, entry.Tool, credentialArtifactName(entry.Tool), bindDirs{Config: entry.Dir})
	if err != nil || !found {
		return false
	}
	if legacy.Kind == constants.KindKeychain {
		if exists, err := dirItemExists(ctx, app.Env.Keychain(), legacy); err != nil || exists {
			return false
		}
	} else if _, err := os.Lstat(legacy.Target); !os.IsNotExist(err) {
		return false
	}
	return app.checkClaudeRunLogin(ctx, be, entry, false, claudeVerifyPrepared) == nil
}

type claudeRunOwnerCheck uint8

const (
	claudeSkipOwner claudeRunOwnerCheck = iota
	claudeVerifyOwner
	claudeVerifyCurrent
	claudeVerifyPrepared
)

func (app *App) checkClaudeRunLogin(ctx context.Context, be secret.Backend, entry isolationEntry, strict bool, ownerCheck claudeRunOwnerCheck) error {
	dirs := bindDirs{Config: entry.Dir, Cred: entry.CredDir}
	specs, err := app.dirSpecs(ctx, constants.ToolClaude, dirs)
	if err != nil {
		return err
	}
	spec, ok := specByName(specs, credentialArtifactName(constants.ToolClaude))
	if !ok {
		return app.claudeRunLoginError(constants.RunAuthUnverified, entry.Account)
	}
	value, err := artifact.ReadLive(ctx, app.Env.Keychain(), spec)
	if err != nil {
		return app.claudeRunLoginError(constants.RunAuthUnverified, entry.Account)
	}
	if !value.Present {
		return app.claudeRunLoginError(constants.RunAuthMissing, entry.Account)
	}
	if ownerCheck != claudeSkipOwner {
		if err := app.verifyRunningClaudeLogin(ctx, be, entry.Account, dirs, specs, spec, value.Data, ownerCheck); err != nil {
			return err
		}
	}
	info := (claudeadapter.Claude{}).Freshness(value.Data)
	now := app.Now()
	if info.Revoked {
		return app.claudeRunLoginError(constants.RunAuthMissing, entry.Account)
	}
	if info.MissingAccess {
		info.ExpiresAt = time.Time{}
		if info.HasRefresh && !info.RefreshExpiresAt.IsZero() && !info.RefreshExpiresAt.After(now) {
			return app.claudeRunLoginError(constants.RunAuthExpired, entry.Account)
		}
	}
	if needsRelogin(info, now) {
		return app.claudeRunLoginError(constants.RunAuthExpired, entry.Account)
	}
	accessUsable := info.ExpiresAt.After(now)
	refreshUsable := info.HasRefresh && info.RefreshExpiresAt.After(now)
	if strict && !accessUsable && !refreshUsable {
		return app.claudeRunLoginError(constants.RunAuthUnverified, entry.Account)
	}
	return nil
}

func (app *App) verifyRunningClaudeLogin(ctx context.Context, be secret.Backend, name string, dirs bindDirs, specs []artifact.Spec, spec artifact.Spec, live []byte, ownerCheck claudeRunOwnerCheck) error {
	const tool = constants.ToolClaude
	if err := app.checkAttributedDirLayout(spec, tool, name, dirs.credDirOrConfig(), dirs.Config); err != nil {
		return err
	}
	acc, captured, kind, err := app.snapshotCredential(ctx, be, tool, name, spec.Name)
	if err != nil {
		if exitOf(err) == constants.ExitAuthMissing {
			return app.claudeRunLoginError(constants.RunAuthMissing, name)
		}
		return err
	}
	if err := checkPayloadShape(tool, name, spec.Name, kind, spec.Kind); err != nil {
		return err
	}
	sameCopy := bytes.Equal(live, captured)
	if dirIdentityConfirms(ctx, app.Env.Keychain(), be, specs, acc, dirs.Config).Conflicting ||
		(!sameCopy && !app.sharedStoreAttribution(ctx, be, tool, dirs.Cred, acc, attributionSource{Dir: dirs.Config}).Why.Empty()) {
		return credentialUnconfirmed(tool, name)
	}
	if !sameCopy && (ownerCheck == claudeVerifyCurrent || ownerCheck == claudeVerifyPrepared) {
		liveInfo, capturedInfo := freshnessOf(tool, live), freshnessOf(tool, captured)
		if (ownerCheck == claudeVerifyCurrent && supersedes(capturedInfo, liveInfo)) ||
			(ownerCheck == claudeVerifyPrepared && !supersedes(liveInfo, capturedInfo)) {
			return errf(constants.ExitLockBusy, claudeStoreNeedsPrep, name)
		}
	}
	return nil
}

// credentialUnconfirmed refuses a launch whose existing credential kae cannot
// attribute to the account.
func credentialUnconfirmed(tool, account string) *cmdError {
	return errf(constants.ExitUnsafeRefused, "kae cannot confirm the existing credential for %s/%s; the command was not started", tool, account)
}

// claudeRunLoginError refuses a launch of claude/account over its saved login,
// naming the re-login that clears it.
func (app *App) claudeRunLoginError(reason, account string) *cmdError {
	const tool = constants.ToolClaude
	argv, remedy := accountLogin(tool, account, app.loginRoute(tool, app.activeAccounts()[tool] == account))
	var err *cmdError
	switch reason {
	case constants.RunAuthMissing:
		err = errf(constants.ExitAuthMissing, "claude/%s has no usable saved login; the command was not started; %s", account, remedy)
	case constants.RunAuthExpired:
		err = errf(constants.ExitAuthMissing, "the saved login of claude/%s has expired; the command was not started; %s", account, remedy)
	default:
		err = errf(constants.ExitAuthMissing, "kae cannot verify the saved login of claude/%s; the command was not started; run it again, and if it still fails: %s", account, remedy)
	}
	err.reason, err.relogin = reason, argv
	return err
}

// claudeRunStatusError is the refusal for a failed read of Claude's own sign-in
// status. A read that ran out of time says nothing about the login, so it names
// no re-login.
func (app *App) claudeRunStatusError(err error, account string) *cmdError {
	switch {
	case errors.Is(err, claudeadapter.ErrNativeConfigLoginExpired):
		return app.claudeRunLoginError(constants.RunAuthExpired, account)
	case errors.Is(err, claudeadapter.ErrNativeConfigLoginTimeout):
		return errf(constants.ExitAuthMissing, "Claude did not report the sign-in status of claude/%s in time; the command was not started; run it again", account).
			withReason(constants.RunAuthUnverified)
	default:
		return app.claudeRunLoginError(constants.RunAuthUnverified, account)
	}
}

type claudeLinkAction uint8

const (
	prepareClaudeLinks claudeLinkAction = iota
	checkClaudeLinks
	previewClaudeRelink
	applyClaudeRelink
)

type claudeRelinkReport struct {
	SchemaVersion int                       `json:"schema_version"`
	OK            bool                      `json:"ok"`
	DryRun        bool                      `json:"dry_run"`
	Account       string                    `json:"account"`
	Items         reportschema.List[string] `json:"items"`
	BackupDir     string                    `json:"backup_dir,omitempty"`
}

func (app *App) runClaudeRelink(ctx context.Context, opts commonOpts, accountName, home string) int {
	if !dirExists(home) {
		return finish(opts, errf(constants.ExitNotFound, "no Claude shared-config directory for %s; run: kae run claude %s", accountName, accountName))
	}
	action := applyClaudeRelink
	if opts.DryRun {
		action = previewClaudeRelink
	}
	result, err := app.prepareClaudeSharedSettings(ctx, home, "", action)
	if err != nil {
		if result.BackupDir != "" {
			err = l10n.Errorf("Claude shared-config backups at %s: %w", result.BackupDir, err)
		}
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		result.SchemaVersion = constants.SchemaVersion
		result.OK, result.DryRun, result.Account = true, opts.DryRun, accountName
		return encodeJSON(result)
	}
	switch {
	case len(result.Items) == 0:
		reportf("Claude account %s has no local shared-settings overrides", accountName)
	case opts.DryRun:
		reportf("Would restore shared links for Claude account %s: %s", accountName, l10n.List(result.Items))
	default:
		reportf("Restored shared links for Claude account %s: %s", accountName, l10n.List(result.Items))
		if result.BackupDir != "" {
			reportf("Claude shared-config backups: %s", result.BackupDir)
		}
	}
	return constants.ExitOK
}

func validateClaudeSharedSettings(ctx context.Context, home, userHome string) error {
	return validateClaudeAuthSettings(ctx, home, userHome, claudeAuthShared, "")
}

type claudeAuthSettingsMode int

const (
	claudeAuthShared claudeAuthSettingsMode = iota
	claudeAuthNamedRelogin
	claudeAuthNative
	// claudeAuthFixedStore checks only the credential directory in the user
	// settings of a launch that keeps one account's store.
	claudeAuthFixedStore
)

// kaeRef is the real Claude user settings file while its credential directory
// entry holds a value kae wrote (App.claudeKaeReferenceFile), "" otherwise. That
// entry is not an override for a check whose launch takes its own credential
// directory through --settings or launches nothing; see checkClaudeAuthSettingsFiles.
func validateClaudeAuthSettings(ctx context.Context, home, userHome string, mode claudeAuthSettingsMode, kaeRef string) error {
	files := []string{
		filepath.Join(home, "settings.json"), filepath.Join(home, "settings.local.json"),
		filepath.Join(".claude", "settings.json"), filepath.Join(".claude", "settings.local.json"),
	}
	if cwd, err := cwdAbs(); err == nil {
		if root := gitRepositoryRoot(ctx, cwd); root != "" {
			localRoot := root
			if info, err := os.Stat(filepath.Join(root, ".git")); err == nil && !info.IsDir() {
				out, _, code := runner.Run(ctx, runner.Command(cwd, "git", "worktree", "list", "--porcelain", "-z"))
				first, _, _ := strings.Cut(out, "\x00")
				primary, found := strings.CutPrefix(first, "worktree ")
				if code == 0 && found && filepath.IsAbs(primary) && dirExists(primary) {
					localRoot = primary
				}
			}
			if !samePath(localRoot, cwd) && !samePath(localRoot, userHome) && ownedClaudeSettingsRoot(localRoot) {
				files = append(files, filepath.Join(localRoot, ".claude", "settings.local.json"))
			}
		}
	}
	return checkClaudeAuthSettingsFiles(ctx, mode, files[0], kaeRef, files...)
}

func validateClaudeAuthSettingsFiles(ctx context.Context, mode claudeAuthSettingsMode, kaeRef string, files ...string) error {
	return checkClaudeAuthSettingsFiles(ctx, mode, "", kaeRef, files...)
}

// checkClaudeUserSecureStorage refuses a fixed-store launch whose user settings
// name the credential directory. Claude Code applies that env over the
// launcher's CLAUDE_SECURESTORAGE_CONFIG_DIR, and an empty value selects the
// ordinary default login (observed with Claude Code 2.1.339 on 2026-12-10 and
// 2.1.346 on 2026-12-14).
func checkClaudeUserSecureStorage(ctx context.Context, home string) error {
	file := filepath.Join(home, "settings.json")
	return checkClaudeAuthSettingsFiles(ctx, claudeAuthFixedStore, file, "", file)
}

// userSettings names the file whose env Claude applies over the process for
// the credential directory; only that file's presence of the variable refuses
// a shared or fixed-store launch. A native or named-relogin check leaves out the
// credential directory entry of kaeRef, the reference kae wrote into the real
// user settings (docs/ADAPTERS.md § User settings reference), wherever a file
// reaches it: the caller's launch overrides it through --settings or launches
// nothing, and kae's homes hold a copy without it.
func checkClaudeAuthSettingsFiles(ctx context.Context, mode claudeAuthSettingsMode, userSettings, kaeRef string, files ...string) error {
	for _, file := range files {
		data, err := readClaudeAuthSettings(ctx, file, mode)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return errf(constants.ExitUnsafeRefused, "cannot check Claude authentication overrides in %s", file)
		}
		helper, _, parseErr := patch.GetPointerJSONC(data, "/apiKeyHelper")
		rawEnv, found, envErr := patch.GetPointerJSONC(data, "/env")
		var values map[string]string
		if parseErr != nil || envErr != nil || (found && json.Unmarshal(rawEnv, &values) != nil) {
			return errf(constants.ExitUnsafeRefused, "cannot check Claude authentication overrides in %s", file)
		}
		if kaeRef != "" && (mode == claudeAuthNative || mode == claudeAuthNamedRelogin) && sameSettingsFile(file, kaeRef) {
			delete(values, claudeadapter.EnvSecureStorageDir)
		}
		if _, present := values[claudeadapter.EnvSecureStorageDir]; present && file == userSettings &&
			(mode == claudeAuthShared || mode == claudeAuthFixedStore) {
			return errf(constants.ExitUnsafeRefused, "remove %s from the env in the Claude user settings; it overrides the credential directory selected for this launch",
				claudeadapter.EnvSecureStorageDir)
		}
		if mode == claudeAuthFixedStore {
			continue
		}
		env := adapter.Env{
			Getenv:    func(key string) string { return values[key] },
			LookupEnv: func(key string) (string, bool) { value, present := values[key]; return value, present },
		}
		override := (len(helper) > 0 && string(helper) != `""` && string(helper) != "null") ||
			len((claudeadapter.Claude{}).CredentialOverrideWarnings(env)) > 0 ||
			(mode == claudeAuthNative && (claudeNativeRoutingOverride(env) || env.IsSet("PATH") || env.IsSet("LOGNAME") || env.IsSet("SECURITYSESSIONID")))
		if mode != claudeAuthShared {
			for _, key := range []string{
				"CLAUDE_CONFIG_DIR", claudeadapter.EnvSecureStorageDir, claudeadapter.EnvCustomOAuthURL,
				claudeadapter.EnvOAuthRefreshToken, claudeadapter.EnvOAuthScopes, "HOME", "XDG_CONFIG_HOME", "USER",
			} {
				if _, present := values[key]; present {
					override = true
					break
				}
			}
			if override && mode == claudeAuthNamedRelogin {
				return errf(constants.ExitUnsafeRefused, "cannot start a named Claude relogin with authentication overrides in settings")
			}
		}
		if override {
			return errf(constants.ExitUnsafeRefused, "remove the Claude authentication override in %s before this kae command", file)
		}
	}
	return nil
}

func readClaudeAuthSettings(ctx context.Context, path string, mode claudeAuthSettingsMode) ([]byte, error) {
	if mode != claudeAuthNative {
		return readClaudeSettingsFile(path, quotaSourceFileLimit)
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	var source quotaSourceFile
	data, err := source.read(ctx, resolved, false)
	if err != nil {
		// The settings path existed when it was resolved.
		return nil, quotaSourceUnreadable
	}
	if current, err := filepath.EvalSymlinks(path); err != nil || current != resolved {
		return nil, quotaSourceBindingChanged
	}
	return data, nil
}

// sameSettingsFile reports whether file, relative to the working directory or
// absolute, is the settings file at path.
func sameSettingsFile(file, path string) bool {
	abs, err := filepath.Abs(file)
	return err == nil && samePath(abs, path)
}

func ownedClaudeSettingsRoot(root string) bool {
	for _, path := range []string{root, filepath.Join(root, ".git"), filepath.Join(root, ".claude")} {
		info, err := os.Lstat(path)
		if err != nil {
			return false
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || int(stat.Uid) != os.Geteuid() {
			return false
		}
	}
	return true
}

func (app *App) prepareClaudeSharedSettings(ctx context.Context, home, credentialDir string, action claudeLinkAction) (claudeRelinkReport, error) {
	if action == prepareClaudeLinks {
		if err := os.MkdirAll(app.Paths.DataDir, 0o700); err != nil {
			return claudeRelinkReport{}, l10n.Errorf("create shared-config store: %w", err)
		}
	}
	realHome, dataRoot, err := app.claudeSharedRoots()
	if err != nil {
		return claudeRelinkReport{}, err
	}
	if err := app.prepareClaudeSharedDirs(home, credentialDir, realHome, dataRoot, action == prepareClaudeLinks); err != nil {
		return claudeRelinkReport{}, err
	}
	return app.syncClaudeSharedLinks(ctx, home, realHome, dataRoot, action)
}

func (app *App) claudeSharedRoots() (string, string, error) {
	realHome, err := filepath.Abs(app.realToolHome(constants.ToolClaude))
	if err != nil {
		return "", "", err
	}
	realHome, err = preservationFileTarget(realHome)
	if err != nil {
		return "", "", err
	}
	dataRoot, err := app.claudeNativeDataDir()
	if err != nil {
		return "", "", err
	}
	return realHome, dataRoot, nil
}

func (app *App) prepareClaudeSharedDirs(home, credentialDir, realHome, dataRoot string, create bool) error {
	root, err := os.OpenRoot(app.Paths.DataDir)
	if err != nil {
		return err
	}
	defer root.Close()
	dirs := []string{home}
	if credentialDir != "" {
		dirs = append(dirs, credentialDir)
	}
	for _, dir := range dirs {
		relative, err := filepath.Rel(app.Paths.DataDir, dir)
		if err != nil {
			return err
		}
		if !filepath.IsLocal(relative) {
			relative, err = filepath.Rel(dataRoot, dir)
			if err != nil || !filepath.IsLocal(relative) {
				return errf(constants.ExitUnsafeRefused, "Claude's shared-config store overlaps the shared home or uses redirected paths")
			}
		}
		if create {
			if err := root.MkdirAll(relative, 0o700); err != nil {
				return l10n.Errorf("create shared-config store: %w", err)
			}
		}
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return err
		}
		if resolved != filepath.Join(dataRoot, relative) ||
			pathWithin(resolved, realHome) || pathWithin(realHome, resolved) {
			return errf(constants.ExitUnsafeRefused, "Claude's shared-config store overlaps the shared home or uses redirected paths")
		}
	}
	if credentialDir != "" {
		for _, file := range []string{filepath.Join(home, ".claude.json"), filepath.Join(credentialDir, ".credentials.json")} {
			if info, err := os.Lstat(file); err == nil && !info.Mode().IsRegular() {
				return errf(constants.ExitUnsafeRefused, "Claude's private shared-config file is not a regular file: %s", file)
			} else if err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}

// claudeSharedSettingNames are the items linked from the real home. The
// history item holds transcripts; the session registry item holds Claude's
// process records.
var claudeSharedSettingNames = []string{"settings.json", "settings.local.json", "CLAUDE.md", "keybindings.json", claudeadapter.HistoryItem, claudeadapter.SessionRegistryItem, "commands", "agents", "skills", "plugins", "rules"}

func (app *App) syncClaudeSharedLinks(ctx context.Context, home, realHome, dataRoot string, action claudeLinkAction) (claudeRelinkReport, error) {
	denied := app.bondDenylistItems(constants.ToolClaude)
	intended := map[string]bool{}
	result := claudeRelinkReport{Items: []string{}}
	for _, name := range claudeSharedSettingNames {
		if slices.Contains(denied, name) {
			continue
		}
		source := filepath.Join(realHome, name)
		sourceState, err := claudeSharedSourceState(source, dataRoot)
		if err == nil && sourceState == sharedSourceMissing && name == claudeadapter.HistoryItem && action == prepareClaudeLinks {
			if err := os.MkdirAll(source, 0o700); err != nil {
				return result, l10n.Errorf("create shared-config store: %w", err)
			}
			sourceState, err = claudeSharedSourceState(source, dataRoot)
		}
		if err == nil && sourceState == sharedSourceMissing && name == claudeadapter.HistoryItem && action == checkClaudeLinks {
			return result, errf(constants.ExitLockBusy, claudeLinksBusy, name)
		}
		if err != nil {
			return result, err
		}
		// A local copy of an unavailable source stays untouched here; only an
		// available source is linked or reported.
		if sourceState != sharedSourceAvailable {
			continue
		}
		destination := filepath.Join(home, name)
		if action == checkClaudeLinks && name == claudeUserSettingsName {
			if err := app.refreshClaudeSettingsCopy(source, destination); err != nil {
				return result, err
			}
		}
		exists, override, staleLink, err := claudeSharedEntry(source, destination)
		if err != nil {
			return result, err
		}
		if action == checkClaudeLinks && !exists {
			if err := app.addClaudeSharedLink(ctx, source, destination); err != nil {
				return result, err
			}
			if exists, override, staleLink, err = claudeSharedEntry(source, destination); err != nil {
				return result, err
			}
		}
		if action == checkClaudeLinks && (!exists || staleLink) {
			return result, errf(constants.ExitLockBusy, claudeLinksBusy, name)
		}
		dest := sharedDestMissing
		if exists {
			dest = sharedDestLink
			if override {
				dest = sharedDestLocal
			}
		}
		if sharedItemReadTarget(false, sourceState, dest) == sharedTargetAccount || (action != prepareClaudeLinks && (!exists || staleLink)) {
			result.Items = append(result.Items, name)
			if action == applyClaudeRelink {
				if !exists {
					if err := linkBindItem(constants.ToolClaude, source, destination); err != nil {
						return result, err
					}
					continue
				}
				if result.BackupDir == "" {
					result.BackupDir, err = os.MkdirTemp(filepath.Dir(home), ".shared-run-backup-")
					if err != nil {
						return result, l10n.Errorf("create shared-config backup directory: %w", err)
					}
				}
				if err := backupAndRelinkClaudeSetting(source, destination, filepath.Join(result.BackupDir, name)); err != nil {
					return result, err
				}
			}
		} else if action == prepareClaudeLinks {
			if err := linkBindItem(constants.ToolClaude, source, destination); err != nil {
				return result, err
			}
		}
		intended[name] = true
	}
	if action == previewClaudeRelink || action == applyClaudeRelink {
		return result, nil
	}
	stale, err := unintendedLinks(home, intended)
	if err != nil {
		return result, err
	}
	if action == checkClaudeLinks {
		if stale = slices.DeleteFunc(stale, claudeSettingsLinkTemp); len(stale) > 0 {
			return result, errf(constants.ExitLockBusy, claudeLinksBusy, l10n.List(stale))
		}
		return result, nil
	}
	return result, retractLinks(home, stale)
}

// addClaudeSharedLink creates the entry of a shared item the config directory lacks,
// beside a Claude that may run from it. It replaces nothing: an entry another launch or
// that Claude made meanwhile stays for the caller to judge. The user settings are
// placed under their writers' lock, as they may need kae's copy instead of a link.
func (app *App) addClaudeSharedLink(ctx context.Context, source, destination string) error {
	if filepath.Base(destination) != claudeUserSettingsName {
		if err := os.Symlink(source, destination); err != nil && !os.IsExist(err) {
			return l10n.Errorf("link item %s: %w", destination, err)
		}
		return nil
	}
	wait, cancel := context.WithTimeout(ctx, claudeConfigLockWait)
	defer cancel()
	var held *lock.Lock
	if err := retryWhile(wait, lock.ErrBusy, func() (err error) {
		held, err = lock.Acquire(app.Paths.LocksDir(), lockNameClaudeUserSettings)
		return err
	}); errors.Is(err, lock.ErrBusy) {
		return ctx.Err()
	} else if err != nil {
		return err
	}
	defer held.Close()
	if current, err := inspectClaudeSettingsPlace(destination); err != nil || current.kind != claudeSettingsMissing {
		return err
	}
	if err := placeClaudeSettings(source, destination); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

func claudeSharedEntry(source, destination string) (exists, override, staleLink bool, err error) {
	if filepath.Base(destination) == claudeUserSettingsName {
		// kae's copy of the user settings stands in for the link
		// (docs/ADAPTERS.md § User settings reference).
		current, err := inspectClaudeSettingsPlace(destination)
		if err != nil || current.kind == claudeSettingsMissing {
			return false, false, false, err
		}
		if current.kind == claudeSettingsLocal {
			return true, true, false, nil
		}
		stale, err := claudeSettingsPlaceStale(source, current)
		return true, false, stale, err
	}
	info, err := os.Lstat(destination)
	if os.IsNotExist(err) {
		return false, false, false, nil
	}
	if err != nil {
		return false, false, false, l10n.Errorf("stat link item %s: %w", destination, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return true, true, false, nil
	}
	target, err := os.Readlink(destination)
	return true, false, target != source, err
}

func backupAndRelinkClaudeSetting(source, destination, backup string) error {
	if err := os.Rename(destination, backup); err != nil {
		return l10n.Errorf("back up Claude shared-config override %s: %w", destination, err)
	}
	if err := linkBindItem(constants.ToolClaude, source, destination); err != nil {
		return err
	}
	return nil
}

func privateClaudeSharedTarget(resolved, dataRoot string) bool {
	switch filepath.Base(resolved) {
	case ".credentials.json", ".claude.json", "usage-exact.json":
		return true
	}
	return pathWithin(resolved, dataRoot)
}

// claudeSharedRunAccount returns the account whose shared-run home, or a
// generation under it, home names, accepting the configured data directory
// spelling and its canonical form.
func claudeSharedRunAccount(p paths.Paths, home string) string {
	account, _, _ := claudeSharedRunHome(p, filepath.Clean(home), func(root string) bool {
		if root == p.DataDir {
			return true
		}
		canonical, err := filepath.EvalSymlinks(p.DataDir)
		return err == nil && root == canonical
	})
	return account
}

// claudeSharedRunHome decomposes home — an account's shared-run home or a
// managed login generation under it — into the account and the shared-run
// home. dataDir decides which spellings of the data directory home may start
// with; it is the only part the callers vary.
func claudeSharedRunHome(p paths.Paths, home string, dataDir func(root string) bool) (account, shared string, ok bool) {
	shared = home
	if validClaudeNativeStoreName(filepath.Base(home)) {
		nativeRoot := filepath.Dir(home)
		shared = filepath.Dir(nativeRoot)
		if nativeRoot != claudeNativeStoreRoot(shared) {
			return "", "", false
		}
	}
	account = filepath.Base(filepath.Dir(shared))
	if !config.ValidName(account) {
		return "", "", false
	}
	relative, err := filepath.Rel(p.DataDir, p.ClaudeSharedRunDir(account))
	if err != nil || !filepath.IsLocal(relative) {
		return "", "", false
	}
	root, found := strings.CutSuffix(shared, string(filepath.Separator)+relative)
	if !found || !filepath.IsAbs(root) || !dataDir(root) {
		return "", "", false
	}
	return account, shared, true
}
