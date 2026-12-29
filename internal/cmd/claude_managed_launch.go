package cmd

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const (
	claudeNativeSelectorName = "active"
	claudeNativeStorePrefix  = "store-"
	claudeNativeStoreNameLen = len(claudeNativeStorePrefix) + 32
)

func claudeNativeStoreRoot(sharedHome string) string {
	return filepath.Join(sharedHome, ".native-login")
}

func (app *App) selectedClaudeNativeHome(sharedHome string) (string, error) {
	generation, err := app.selectedClaudeNativeGeneration(sharedHome)
	return generation.path, err
}

func (app *App) selectedClaudeNativeGeneration(sharedHome string) (guardedSourceRoot, error) {
	selection, err := app.claudeNativeSelection(sharedHome)
	return selection.generation, err
}

const claudeReloginSelectorAbsent = "absent"

type claudeNativeStoreSelection struct {
	generation    guardedSourceRoot
	reviewID      string
	selectedAt    time.Time
	selectorInode uint64
}

func (app *App) claudeNativeSelection(sharedHome string) (claudeNativeStoreSelection, error) {
	root := claudeNativeStoreRoot(sharedHome)
	refusal := errf(constants.ExitUnsafeRefused, "cannot verify the selected Claude login directory")
	relative, err := filepath.Rel(app.Paths.DataDir, root)
	if err != nil || !filepath.IsLocal(relative) {
		return claudeNativeStoreSelection{}, refusal
	}
	dataDir, err := app.claudeNativeDataDir()
	if errors.Is(err, os.ErrNotExist) {
		return claudeNativeStoreSelection{reviewID: claudeReloginSelectorAbsent}, nil
	}
	if err != nil {
		return claudeNativeStoreSelection{}, refusal
	}
	dir, err := app.openClaudeNativeRoot(dataDir, relative, false)
	if errors.Is(err, os.ErrNotExist) {
		return claudeNativeStoreSelection{reviewID: claudeReloginSelectorAbsent}, nil
	}
	if err != nil {
		return claudeNativeStoreSelection{}, refusal
	}
	defer dir.Close()
	selectorID, err := claudeReloginSelectorID(dir, filepath.Join(dataDir, relative))
	if err != nil {
		return claudeNativeStoreSelection{}, refusal
	}

	const flags = unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	fd, err := unix.Openat(int(dir.Fd()), claudeNativeSelectorName, flags, 0)
	if errors.Is(err, os.ErrNotExist) {
		return claudeNativeStoreSelection{reviewID: selectorID}, nil
	}
	if err != nil {
		return claudeNativeStoreSelection{}, refusal
	}
	selector := os.NewFile(uintptr(fd), claudeNativeSelectorName)
	defer selector.Close()
	const selectorSize = claudeNativeStoreNameLen + 1
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Mode != unix.S_IFREG|0o600 ||
		int(stat.Uid) != os.Geteuid() || stat.Nlink != 1 || stat.Size != int64(selectorSize) {
		return claudeNativeStoreSelection{}, refusal
	}
	data, err := io.ReadAll(io.LimitReader(selector, int64(selectorSize+1)))
	if err != nil || len(data) != selectorSize || data[selectorSize-1] != '\n' {
		return claudeNativeStoreSelection{}, refusal
	}
	name := string(data[:claudeNativeStoreNameLen])
	if !validClaudeNativeStoreName(name) {
		return claudeNativeStoreSelection{}, refusal
	}
	selected, err := openClaudeNativeDir(int(dir.Fd()), name)
	if err != nil {
		return claudeNativeStoreSelection{}, refusal
	}
	defer selected.Close()
	var info unix.Stat_t
	if !statPrivateClaudeNativeDir(selected, &info) {
		return claudeNativeStoreSelection{}, refusal
	}
	var current unix.Stat_t
	if unix.Fstatat(int(dir.Fd()), claudeNativeSelectorName, &current, unix.AT_SYMLINK_NOFOLLOW) != nil ||
		!sameQuotaSourceFile(stat, current) {
		return claudeNativeStoreSelection{}, refusal
	}
	return claudeNativeStoreSelection{
		generation:    guardedSourceRoot{path: filepath.Join(dataDir, relative, name), dir: info},
		reviewID:      selectorID,
		selectedAt:    time.Unix(stat.Mtim.Sec, stat.Mtim.Nsec).UTC(),
		selectorInode: stat.Ino,
	}, nil
}

func (app *App) claudeSharedLoginAt(ctx context.Context, capture account.Account, now time.Time) time.Time {
	at := app.matchingClaudeLoginSelection(ctx, capture).selectedAt
	if at.After(now) {
		return time.Time{}
	}
	return at
}

func (app *App) matchingClaudeLoginSelection(ctx context.Context, capture account.Account) claudeNativeStoreSelection {
	if capture.Tool != constants.ToolClaude || capture.ClaudeIdentityDigest == "" || app.Env.GOOS != "darwin" || ctx.Err() != nil {
		return claudeNativeStoreSelection{}
	}
	shared, err := app.claudeLoginHome(capture.Name)
	if err != nil {
		return claudeNativeStoreSelection{}
	}
	selection, err := app.claudeNativeSelection(shared)
	if err != nil || selection.generation.path == "" {
		return claudeNativeStoreSelection{}
	}
	data, identity, err := readClaudeGenerationConfig(ctx, &selection.generation)
	if err != nil || claudeadapter.NativeConfigWorkspaceDigestFromJSON(data) != capture.ClaudeIdentityDigest {
		return claudeNativeStoreSelection{}
	}
	currentCapture, err := app.readAccountMetadata(ctx, capture.Tool, capture.Name)
	if err != nil || !sameClaudeRenewalCapture(capture, currentCapture) {
		return claudeNativeStoreSelection{}
	}
	current, err := app.claudeNativeSelection(shared)
	if err != nil || current.reviewID != selection.reviewID || current.selectorInode != selection.selectorInode ||
		current.generation.path != selection.generation.path || !selection.generation.matches(current.generation.dir) ||
		!current.selectedAt.Equal(selection.selectedAt) || !identity.current(ctx) {
		return claudeNativeStoreSelection{}
	}
	return selection
}

// readClaudeGenerationConfig reads a selected generation's configuration file
// through its verified root. The returned source rechecks the file with
// current.
func readClaudeGenerationConfig(ctx context.Context, generation *guardedSourceRoot) ([]byte, quotaSourceFile, error) {
	source := quotaSourceFile{root: generation, maxBytes: claudeadapter.BrowserLoginIdentityLimit}
	data, err := source.readInParent(ctx, filepath.Join(generation.path, claudeRunConfigName), false, &generation.dir)
	return data, source, err
}

func validClaudeNativeStoreName(name string) bool {
	return len(name) == claudeNativeStoreNameLen && strings.HasPrefix(name, claudeNativeStorePrefix) &&
		!strings.ContainsFunc(name[len(claudeNativeStorePrefix):], func(r rune) bool {
			return !strings.ContainsRune("0123456789abcdef", r)
		})
}

func (app *App) openClaudeNativeRoot(dataDir, relative string, create bool) (*os.File, error) {
	// DataDir can live beneath a configured filesystem alias. Below that
	// anchor every component of the selected path must be a real directory.
	dir, err := openClaudeNativeDir(unix.AT_FDCWD, dataDir)
	if err != nil {
		return nil, err
	}
	if app.claudeNativeData != nil {
		var stat unix.Stat_t
		if unix.Fstat(int(dir.Fd()), &stat) != nil || !app.claudeNativeData.matches(stat) {
			dir.Close()
			return nil, quotaSourceBindingChanged
		}
	}
	for part := range strings.SplitSeq(relative, string(filepath.Separator)) {
		next, err := openClaudeNativeDir(int(dir.Fd()), part)
		if create && errors.Is(err, os.ErrNotExist) {
			err = unix.Mkdirat(int(dir.Fd()), part, 0o700)
			if err == nil || errors.Is(err, os.ErrExist) {
				next, err = openClaudeNativeDir(int(dir.Fd()), part)
			}
		}
		dir.Close()
		if err != nil {
			return nil, err
		}
		dir = next
	}
	return dir, nil
}

func openClaudeNativeDir(parent int, name string) (*os.File, error) {
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func privateClaudeNativeDir(dir *os.File) bool {
	var stat unix.Stat_t
	return statPrivateClaudeNativeDir(dir, &stat)
}

func statPrivateClaudeNativeDir(dir *os.File, stat *unix.Stat_t) bool {
	return unix.Fstat(int(dir.Fd()), stat) == nil &&
		stat.Mode == unix.S_IFDIR|0o700 && int(stat.Uid) == os.Geteuid()
}

func claudeNativeRoutingOverride(env adapter.Env) bool {
	return env.IsSet(isolationEnvVar(constants.ToolClaude)) ||
		env.IsSet(claudeadapter.EnvSecureStorageDir) ||
		env.Getenv(claudeadapter.EnvCustomOAuthURL) != "" ||
		env.Getenv("ANTHROPIC_BASE_URL") != "" ||
		env.Getenv("CLAUDE_CODE_SIMPLE") != "" ||
		env.Getenv("CLAUDE_CODE_USE_ANTHROPIC_AWS") != "" ||
		env.Getenv("CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD") != "" ||
		env.Getenv("CLAUDE_CODE_USE_MANTLE") != "" ||
		env.IsSet(claudeadapter.EnvOAuthRefreshToken) ||
		env.IsSet(claudeadapter.EnvOAuthScopes)
}

func checkClaudeNativePolicy(goos string) error {
	switch goos {
	case "darwin":
		return refuseClaudeNativePolicy(
			"/Library/Application Support/ClaudeCode",
			"/Library/Managed Preferences/com.anthropic.claudecode.plist",
		)
	case "linux":
		return refuseClaudeNativePolicy("/etc/claude-code")
	default:
		return errf(constants.ExitUnsupported, "the selected Claude login is unsupported on this platform")
	}
}

func refuseClaudeNativePolicy(paths ...string) error {
	for _, path := range paths {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return errf(constants.ExitUnsafeRefused, "cannot verify Claude shared-config routing with system-managed Claude settings")
		}
	}
	return nil
}

func checkClaudeNativeFiles(home string) error {
	const credentialFile = ".credentials.json"
	for _, name := range []string{claudeRunConfigName, credentialFile} {
		var stat unix.Stat_t
		err := unix.Lstat(filepath.Join(home, name), &stat)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG ||
			int(stat.Uid) != os.Geteuid() || stat.Nlink != 1 || stat.Mode&0o022 != 0 ||
			(name == credentialFile && stat.Mode != unix.S_IFREG|0o600) {
			return errf(constants.ExitUnsafeRefused, "unsafe private Claude login file")
		}
	}
	return nil
}

func claudeNativeConfigGetenv(home string) func(string) string {
	return func(key string) string {
		if key == isolationEnvVar(constants.ToolClaude) {
			return home
		}
		return ""
	}
}

func (app *App) verifyClaudeNativeOwner(ctx context.Context, name, home string) error {
	if _, err := app.claudeNativeDataDir(); err != nil {
		return app.claudeRunLoginError(constants.RunAuthUnverified, name)
	}
	if err := checkClaudeNativeFiles(home); err != nil {
		return err
	}
	return app.verifyClaudeHomeOwner(ctx, name, home)
}

// verifyClaudeHomeOwner compares the identity file in a Claude configuration
// directory with the saved account.
func (app *App) verifyClaudeHomeOwner(ctx context.Context, name, home string) error {
	expected, err := app.savedClaudeIdentityDigest(ctx, name)
	if err != nil {
		return err
	}
	return app.claudeHomeNames(name, home, expected)
}

// claudeHomeNames compares the identity file in a Claude configuration
// directory with the saved account's digest.
func (app *App) claudeHomeNames(name, home, expected string) error {
	actual := claudeadapter.NativeConfigWorkspaceDigest(home)
	if actual == "" {
		return app.claudeRunLoginError(constants.RunAuthUnverified, name)
	}
	if actual != expected {
		return credentialUnconfirmed(constants.ToolClaude, name)
	}
	return nil
}

// claudeIdentityRead says whether reading a saved Claude identity may open
// the secret backend.
type claudeIdentityRead uint8

const (
	// claudeIdentityRecorded reads only the digest the capture's metadata
	// records, so a preview never opens the backend.
	claudeIdentityRecorded claudeIdentityRead = iota
	// claudeIdentityWithBackend also reads the snapshot of a capture that
	// records no digest.
	claudeIdentityWithBackend
)

// savedClaudeIdentity is the workspace digest of claude/name's capture. saved
// is false when kae has no readable capture of that name; digest is "" when
// the capture's identity is out of read's reach or missing.
func (app *App) savedClaudeIdentity(ctx context.Context, name string, read claudeIdentityRead) (digest string, saved bool) {
	acc, err := app.readAccountMetadata(ctx, constants.ToolClaude, name)
	if err != nil || acc.Name != name || acc.Tool != constants.ToolClaude || acc.CapturedAt.IsZero() {
		return "", false
	}
	if acc.ClaudeIdentityDigest == "" && read == claudeIdentityRecorded {
		return "", true
	}
	return app.claudeSnapshotIdentityDigest(ctx, acc), true
}

// savedClaudeIdentityDigest is the workspace digest of the saved account's
// captured identity, which a launch requires. The re-login compares with it too, so
// for a capture that records none the refusal names the capture. One that is recorded
// or whose record cannot be read may only be out of reach now, as with a busy secret
// backend, so that refusal names another try.
func (app *App) savedClaudeIdentityDigest(ctx context.Context, name string) (string, error) {
	expected, _ := app.savedClaudeIdentity(ctx, name, claudeIdentityWithBackend)
	if expected != "" {
		return expected, nil
	}
	if recorded, err := app.claudeCaptureRecordsIdentity(ctx, name); err != nil || recorded {
		return "", app.claudeRunLoginError(constants.RunAuthUnverified, name)
	}
	return "", app.claudeIdentityUnrecorded(constants.ExitAuthMissing, name).withReason(constants.RunAuthUnverified)
}

func (app *App) checkClaudeNativeRunLogin(ctx context.Context, configured, name, home, binary string) error {
	if err := app.verifyClaudeNativeOwner(ctx, name, home); err != nil {
		return err
	}
	evidence := app.beginClaudeLaunchDeadline(ctx, configured, name, home)
	deadline, err := claudeadapter.CheckNativeConfigLogin(ctx, binary, app.Env, home)
	observedAt := app.Now().UTC()
	if err != nil {
		return app.claudeRunStatusError(err, name)
	}
	if err := app.verifyClaudeNativeOwner(ctx, name, home); err != nil {
		return err
	}
	if evidence != nil {
		evidence.saveDeadline(ctx, app, configured, home, deadline, observedAt)
	}
	return nil
}

func (app *App) checkClaudeNativeLaunchEnvironment() error {
	if claudeNativeRoutingOverride(app.Env) || len((claudeadapter.Claude{}).CredentialOverrideWarnings(app.Env)) > 0 {
		return errf(constants.ExitUnsafeRefused, "remove the Claude authentication overrides before using --shared-config")
	}
	return app.checkClaudeNativeLaunchPolicy()
}

// checkClaudeNativeLaunchPolicy refuses system-managed settings and a
// substituted security command before Claude reads a selected login.
func (app *App) checkClaudeNativeLaunchPolicy() error {
	if err := checkClaudeNativePolicy(app.Env.GOOS); err != nil {
		return err
	}
	if app.Env.GOOS == "darwin" {
		security, err := app.Env.LookPath("security")
		if err != nil || security != "/usr/bin/security" {
			return errf(constants.ExitUnsafeRefused, "the selected Claude login requires /usr/bin/security on PATH")
		}
	}
	return nil
}

func (app *App) runClaudeNativeConfig(ctx context.Context, opts commonOpts, target runTarget, child []string,
	configuredData, sharedHome, home string, lifecycle, leases []*lock.Lock, prepare, parallel bool,
) int {
	if err := app.checkClaudeNativeLaunchEnvironment(); err != nil {
		return finish(opts, err)
	}
	if filepath.Base(child[0]) != toolBinary(constants.ToolClaude) || !claudeNativeForegroundArgs(child[1:]) {
		return finish(opts, errf(constants.ExitUnsupported, "the managed Claude login requires a foreground Claude Code session"))
	}
	binary, err := app.claudeNativeRunBinary(ctx, child[0])
	if err != nil {
		return finish(opts, err)
	}
	if err := app.prepareClaudeNativeHome(ctx, opts, target.Account, sharedHome, home, leases, prepare, parallel); err != nil {
		return finish(opts, err)
	}
	if opts.RunNoPrompt {
		if err := verifyClaudeRunTrust(ctx, home); err != nil {
			return finish(opts, err)
		}
	}
	// The owner first: the sign-in check records the deadline it reads as the account's.
	unconfirmed, err := app.confirmClaudeLoginOwner(ctx, target.Account, home)
	if opts.switchRecord != "" && !unconfirmed.Empty() {
		return finish(opts, switchHistoryError())
	}
	if err == nil {
		err = app.checkClaudeNativeRunLogin(ctx, configuredData, target.Account, home, binary)
	}
	if err := app.claudeLaunchLoginError(target.Account, home, err); err != nil {
		return finish(opts, err)
	}
	if !unconfirmed.Empty() {
		warnMessage(unconfirmed)
	}

	env := []string{
		isolationEnvVar(constants.ToolClaude) + "=" + home,
		runAccountEnv([]runTarget{target}),
		constants.EnvKaeClaudeRunAccount + "=" + claudeRunScope(target.Account, claudeNativeConfigGetenv(home)),
		"CLAUDE_CODE_DISABLE_AGENT_VIEW=1",
	}
	env = append(env, app.claudeLoginBrowserEnv(target.Tool, target.Account)...)
	locks := append(lifecycle, leases...)
	if !opts.RunExec {
		ctx = runner.WithRunLocks(ctx, locks...)
	}
	child, err = app.withCredentialSettings(child, home)
	if err != nil {
		return finish(opts, err)
	}
	if err := app.checkClaudeResumeLaunch(ctx, opts, target.Account); err != nil {
		return finish(opts, err)
	}
	return launchSharedConfigChild(ctx, opts, constants.ToolClaude, env, locks, append([]string{binary}, child[1:]...))
}

// prepareClaudeNativeHome prepares home, the selected generation of account's
// managed login under sharedHome, as a launch through it does, when prepare says
// the leases are exclusive, keeps their shared side after that when parallel, and
// then checks home's links, authentication settings and inherited settings under
// the leases it keeps, rendering a lagging copy of the user settings and adding
// what the real home gained on the way. A local override of a
// linked item is reported unless the output is JSON. kae run -s prepares its
// claude child's directory with it too (docs/ADAPTERS.md § Claude shared-config
// launch).
func (app *App) prepareClaudeNativeHome(ctx context.Context, opts commonOpts, account, sharedHome, home string,
	leases []*lock.Lock, prepare, parallel bool,
) error {
	if prepare {
		if err := app.verifyClaudeNativeOwner(ctx, account, home); err != nil {
			return err
		}
		if _, err := app.prepareClaudeSharedSettings(ctx, home, "", prepareClaudeLinks); err != nil {
			return err
		}
		if err := validateClaudeAuthSettings(ctx, home, app.Env.Home, claudeAuthNative, app.claudeKaeReferenceFile()); err != nil {
			return err
		}
		if err := app.inheritClaudeRunSettings(ctx, home); err != nil {
			return err
		}
	}
	if prepare && parallel {
		if err := downgradeClaudeRunLeases(account, leases...); err != nil {
			return err
		}
		current, err := app.selectedClaudeNativeHome(sharedHome)
		if err != nil {
			return err
		}
		if current != home {
			return errf(constants.ExitLockBusy, claudePreparationBusy, account)
		}
	}

	result, err := app.prepareClaudeSharedSettings(ctx, home, "", checkClaudeLinks)
	if err != nil {
		return err
	}
	if len(result.Items) > 0 && opts.Format != formatJSON {
		notef("Claude account %s has local shared-settings overrides (%s); to back them up and relink, run: kae run --relink-shared-config claude %s",
			account, l10n.List(result.Items), account)
	}
	if err := validateClaudeAuthSettings(ctx, home, app.Env.Home, claudeAuthNative, app.claudeKaeReferenceFile()); err != nil {
		return err
	}
	return app.carryClaudeRunSettings(ctx, account, home)
}

// claudeLaunchLoginError is the last check of a launch on home, the login it
// resolved for account ("" for the account's credential store), with checked, the
// result of its checks of that login. A relogin shares the account's leases with a
// launch, so it can select another login meanwhile; the launch then stops, whatever
// checked says about the replaced one, and the next one starts on the new login.
func (app *App) claudeLaunchLoginError(account, home string, checked error) error {
	_, current, err := app.selectedClaudeLoginHome(account)
	if err != nil {
		return cmp.Or(checked, err)
	}
	if current != home {
		return errf(constants.ExitLockBusy, "the login of claude/%s was just renewed; run this again to start with the new login", account)
	}
	return checked
}

func claudeNativeForegroundArgs(args []string) bool {
	var precedingOptionMayTakeValue bool
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" && !precedingOptionMayTakeValue {
			break
		}
		flag, _, inline := strings.Cut(arg, "=")
		switch flag {
		case "agents", "attach", "auth", "daemon", "rc", "remote-control", "respawn", "self-hosted-runner", "setup-token",
			"--bg", "--background", "--bare", "--tmux", "--desktop", "--cloud", "--remote", "--rc", "--remote-control", "--environment", "--teleport":
			return false
		}
		mayTakeValue, requiresValue := claudeOptionArity(flag)
		precedingOptionMayTakeValue = !inline && mayTakeValue
		if !inline && requiresValue && i+1 < len(args) {
			i++
			precedingOptionMayTakeValue = false
		}
	}
	return true
}

func (app *App) claudeNativeRunBinary(ctx context.Context, child string) (string, error) {
	lookup := app.Env.LookPath
	if child == toolBinary(constants.ToolClaude) {
		lookup = func(string) (string, error) { return app.claudeBrowserExecutable(ctx) }
	}
	binary, err := lookup(child)
	if err != nil || !filepath.IsAbs(binary) {
		return "", errf(constants.ExitUnsupported, "could not find the Claude executable")
	}
	return binary, nil
}
