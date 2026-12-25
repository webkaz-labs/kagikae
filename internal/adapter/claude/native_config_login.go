package claude

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// ErrNativeConfigLoginExpired means Claude reported a passed login deadline.
var ErrNativeConfigLoginExpired = l10n.Errorf("managed Claude login expired")

// ErrNativeConfigLoginTimeout means Claude did not report its sign-in status within
// nativeConfigLoginLimit, which says nothing about the login.
var ErrNativeConfigLoginTimeout = l10n.Errorf("Claude did not report its sign-in status in time")

const nativeConfigLoginLimit = 8 * time.Second

// CheckNativeConfigLogin reads the provider's sign-in status for the selected
// managed directory without importing or refreshing its credential.
func CheckNativeConfigLogin(ctx context.Context, binary string, env adapter.Env, home string) (LoginDeadline, error) {
	deadline, err := nativeConfigStatusDeadline(ctx, binary, env, home, func(ctx context.Context) error {
		return CheckNativeConfigStore(ctx, env, home)
	})
	if err != nil {
		return LoginDeadline{}, err
	}
	if !deadline.Latest.IsZero() && !deadline.Latest.After(time.Now()) {
		return deadline, ErrNativeConfigLoginExpired
	}
	return deadline, nil
}

// NativeConfigLoginDeadline observes the verified store's official subscription deadline.
func NativeConfigLoginDeadline(ctx context.Context, binary string, env adapter.Env, home, loginKeychain string) (LoginDeadline, error) {
	if env.GOOS != "darwin" || loginKeychain == "" {
		return LoginDeadline{}, errBrowserLogin
	}
	return nativeConfigStatusDeadline(ctx, binary, env, home, func(ctx context.Context) error {
		return checkNativeConfigStore(ctx, env, home, loginKeychain)
	})
}

// ObserveNativeConfigLoginDeadline uses the caller's selected-store check around official auth status.
func ObserveNativeConfigLoginDeadline(ctx context.Context, binary string, env adapter.Env, home string, verifyStore func(context.Context) error) (LoginDeadline, error) {
	if env.GOOS != "darwin" || verifyStore == nil {
		return LoginDeadline{}, errBrowserLogin
	}
	return nativeConfigStatusDeadline(ctx, binary, env, home, verifyStore)
}

func nativeConfigStatusDeadline(ctx context.Context, binary string, env adapter.Env, home string, verifyStore func(context.Context) error) (LoginDeadline, error) {
	if !filepath.IsAbs(binary) || !filepath.IsAbs(env.Home) || !filepath.IsAbs(home) {
		return LoginDeadline{}, errBrowserLogin
	}
	if err := adapter.CheckBrowserLoginAuthorization(ctx); err != nil {
		return LoginDeadline{}, err
	}
	candidate, err := openPrivateClaudeNativeConfig(home)
	if err != nil {
		return LoginDeadline{}, err
	}
	defer candidate.Close()
	child := []string{
		"HOME=" + env.Home, "PATH=/usr/bin:/bin", "CLAUDE_CONFIG_DIR=" + home,
		"DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1", "DISABLE_AUTOUPDATER=1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "LANG=en_US.UTF-8",
	}
	child = appendClaudeSessionEnv(child, env)
	if err := verifyStore(ctx); err != nil {
		return LoginDeadline{}, err
	}
	// A renewal this check started finishes under its guard.
	deadline, _, err := nativeConfigLoginDeadline(ctx, binary, home, home, child)
	signedOut := errors.As(err, new(signedOutError))
	if err != nil && !signedOut {
		return LoginDeadline{}, err
	}
	// A sign-out is reported only for the directory the check started with.
	if !sameClaudeNativeConfig(candidate, home) {
		return LoginDeadline{}, errBrowserLogin
	}
	if signedOut {
		return LoginDeadline{}, err
	}
	return deadline, verifyStore(ctx)
}

// ObserveDefaultLoginDeadline reads Claude's ordinary status from a neutral cwd.
// A caller must verify the default login route before and after the command.
func ObserveDefaultLoginDeadline(ctx context.Context, binary string, env adapter.Env) (LoginDeadline, error) {
	if env.GOOS != "darwin" || !filepath.IsAbs(binary) || !filepath.IsAbs(env.Home) {
		return LoginDeadline{}, errBrowserLogin
	}
	work, err := runner.NewKeptWork(os.TempDir(), ordinaryStatusWorkPrefix)
	if err != nil {
		return LoginDeadline{}, errBrowserLogin
	}
	child := appendClaudeSessionEnv([]string{
		"HOME=" + env.Home, "PATH=/usr/bin:/bin", "LANG=en_US.UTF-8",
		"DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1", "DISABLE_AUTOUPDATER=1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
	}, env)
	deadline, running, err := nativeConfigLoginDeadline(ctx, binary, work, filepath.Join(env.Home, ".claude"), child)
	// A client still running keeps its work directory; a later check removes it once stale.
	if !running {
		os.RemoveAll(work)
	}
	return deadline, err
}

// OrdinaryLoginRevision reads the metadata of the default Claude item.
func OrdinaryLoginRevision(ctx context.Context, env adapter.Env, loginKeychain string) (keychain.LoginItemRevision, error) {
	if env.GOOS != "darwin" || loginKeychain == "" || ctx.Err() != nil {
		return keychain.LoginItemRevision{}, errBrowserLogin
	}
	return keychain.ObserveLoginItemRevision(loginKeychain, KeychainService, keychainAccount(env))
}

var (
	ErrOrdinaryLoginRead      = l10n.Errorf("ordinary Claude login could not be read silently")
	ErrOrdinaryLoginUnmatched = l10n.Errorf("ordinary Claude login could not be matched to the saved credential")
)

// ReadOrdinaryLoginDeadlineSilently reads the deadline from the default item.
// Only the parsed date leaves this process. A locked or inaccessible item
// returns an error without prompting or changing Keychain settings.
func ReadOrdinaryLoginDeadlineSilently(ctx context.Context, env adapter.Env, loginKeychain string, capture []byte) (LoginDeadline, error) {
	if env.GOOS != "darwin" || loginKeychain == "" || ctx.Err() != nil {
		return LoginDeadline{}, ErrOrdinaryLoginRead
	}
	raw, found, err := keychain.ReadLoginSilently(loginKeychain, KeychainService, keychainAccount(env))
	defer clear(raw)
	if err != nil || !found || ctx.Err() != nil {
		return LoginDeadline{}, ErrOrdinaryLoginRead
	}
	return ordinaryLoginDeadline(raw, capture)
}

func ordinaryLoginDeadline(raw, capture []byte) (LoginDeadline, error) {
	if live := ordinaryRefreshToken(raw); live == "" || live != ordinaryRefreshToken(capture) {
		return LoginDeadline{}, ErrOrdinaryLoginUnmatched
	}
	info := (Claude{}).Freshness(raw)
	if !info.Known || !info.HasRefresh || info.Revoked {
		return LoginDeadline{}, ErrOrdinaryLoginUnmatched
	}
	return LoginDeadline{Latest: info.RefreshExpiresAt, Reported: true}, nil
}

// SameRefreshToken reports whether two Claude credentials, each a whole store or the
// inner OAuth object, carry one refresh token: copies of one login, of which the first to
// refresh signs the other out. A payload without a readable token answers false. The
// tokens never leave this process.
func SameRefreshToken(a, b []byte) bool {
	token := ordinaryRefreshToken(a)
	return token != "" && token == ordinaryRefreshToken(b)
}

func ordinaryRefreshToken(data []byte) string {
	fields, valid := decodeOAuthCredential(data)
	var token string
	if !valid || json.Unmarshal(fields["refreshToken"], &token) != nil || !nativeRenewalToken(token) {
		return ""
	}
	return token
}

// CheckNativeConfigStore checks the scoped credential's location without reading its contents.
func CheckNativeConfigStore(ctx context.Context, env adapter.Env, home string) error {
	return checkNativeConfigStore(ctx, env, home, "")
}

func NativeConfigStoreRevision(ctx context.Context, env adapter.Env, home, loginKeychain string) (keychain.LoginItemRevision, error) {
	if env.GOOS != "darwin" || loginKeychain == "" || ctx.Err() != nil || !safeNativeConfigCredential(home, true, true) {
		return keychain.LoginItemRevision{}, errBrowserLogin
	}
	if err := adapter.CheckBrowserLoginAuthorization(ctx); err != nil {
		return keychain.LoginItemRevision{}, err
	}
	revision, err := keychain.ObserveLoginItemRevision(loginKeychain, NativeConfigKeychainNamespace(home), keychainAccount(env))
	if err != nil || ctx.Err() != nil {
		return keychain.LoginItemRevision{}, errBrowserLogin
	}
	return revision, nil
}

func checkNativeConfigStore(ctx context.Context, env adapter.Env, home, loginKeychain string) error {
	var found bool
	if env.GOOS == "darwin" {
		var err error
		securityEnv := appendClaudeSessionEnv([]string{"HOME=" + env.Home, "LANG=en_US.UTF-8"}, env)
		found, err = nativeConfigKeychainExists(ctx, securityEnv, NativeConfigKeychainNamespace(home), keychainAccount(env), loginKeychain)
		if err != nil {
			return err
		}
	}
	if !safeNativeConfigCredential(home, found, loginKeychain != "") {
		return errBrowserLogin
	}
	return nil
}

func appendClaudeSessionEnv(child []string, env adapter.Env) []string {
	for _, key := range []string{"USER", "LOGNAME", "SECURITYSESSIONID", "__CF_USER_TEXT_ENCODING"} {
		if value := env.Getenv(key); value != "" {
			child = append(child, key+"="+value)
		}
	}
	return child
}

// checkNativeConfigLogin reports runner.ErrOwnedGroupStillRunning while the
// client may still write the staged directory.
func checkNativeConfigLogin(ctx context.Context, binary, work, home string, child []string) error {
	deadline, running, err := nativeConfigLoginDeadline(ctx, binary, work, home, child)
	if running {
		return runner.ErrOwnedGroupStillRunning
	}
	if err == nil && !deadline.Latest.IsZero() && !deadline.Latest.After(time.Now()) {
		return ErrNativeConfigLoginExpired
	}
	return err
}

// nativeConfigLoginDeadline returns once the status JSON arrives. running
// reports that the client may still write work and home, whatever the error.
func nativeConfigLoginDeadline(ctx context.Context, binary, work, home string, child []string) (deadline LoginDeadline, running bool, err error) {
	return nativeConfigLoginDeadlineWithin(ctx, nativeConfigLoginLimit, binary, work, home, child)
}

func nativeConfigLoginDeadlineWithin(parent context.Context, limit time.Duration, binary, work, home string, child []string) (deadline LoginDeadline, running bool, err error) {
	ctx, stop := context.WithTimeout(parent, limit)
	defer stop()
	if err := adapter.CheckBrowserLoginAuthorization(ctx); err != nil {
		return LoginDeadline{}, false, err
	}
	// A renewal this status check starts runs to completion under its guard.
	status, finished, err := claudeAuthStatus(ctx, binary, work, child)
	running = claudeClientRunning(finished, err)
	if err != nil {
		// A client may print a signed-out status and then exit non-zero.
		if _, parsed := parseOfficialQuotaLogin(status, home, true); errors.As(parsed, new(signedOutError)) {
			return LoginDeadline{}, running, parsed
		}
		if parent.Err() == nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return LoginDeadline{}, running, ErrNativeConfigLoginTimeout
		}
		return LoginDeadline{}, running, err
	}
	deadline, err = parseOfficialQuotaLogin(status, home, true)
	return deadline, running, err
}

// StageNativeConfigLogin signs Claude into an empty private directory at its
// final path. The caller owns the directory and must discard it after calling
// cleanup if the login is not selected. A cleanup error means it must be kept.
func StageNativeConfigLogin(ctx context.Context, binary string, env adapter.Env, home string, open func(context.Context, string) error) (BrowserLoginIdentity, func(context.Context) error, error) {
	return stageNativeConfigLogin(ctx, binary, env, home, "", open)
}

func StageNativeConfigLoginForRenewal(ctx context.Context, binary string, env adapter.Env, home, loginKeychain string, open func(context.Context, string) error) (BrowserLoginIdentity, func(context.Context) error, error) {
	if loginKeychain == "" {
		return BrowserLoginIdentity{}, nil, errBrowserLogin
	}
	return stageNativeConfigLogin(ctx, binary, env, home, loginKeychain, open)
}

func stageNativeConfigLogin(ctx context.Context, binary string, env adapter.Env, home, loginKeychain string, open func(context.Context, string) error) (identity BrowserLoginIdentity, cleanup func(context.Context) error, err error) {
	if env.GOOS != "darwin" || !filepath.IsAbs(binary) || !filepath.IsAbs(env.Home) || !filepath.IsAbs(home) || env.Getenv == nil || open == nil || ctx.Err() != nil {
		return BrowserLoginIdentity{}, nil, errBrowserLogin
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()

	root, err := os.MkdirTemp("", "kae-claude-native-browser-")
	if err != nil {
		return BrowserLoginIdentity{}, nil, errBrowserLogin
	}
	defer func() {
		if errors.Is(err, ErrBrowserLoginCleanup) {
			return
		}
		if os.RemoveAll(root) != nil {
			identity, err = BrowserLoginIdentity{}, ErrBrowserLoginCleanup
		}
	}()
	work, resolveErr := filepath.EvalSymlinks(root)
	if resolveErr != nil {
		return BrowserLoginIdentity{}, nil, errBrowserLogin
	}
	for _, dir := range []string{"xdg-config", "xdg-data", "xdg-state", "xdg-cache", "xdg-runtime"} {
		if err := os.Mkdir(filepath.Join(work, dir), 0o700); err != nil {
			return BrowserLoginIdentity{}, nil, errBrowserLogin
		}
	}

	// The client gets the account kae checks and cleans up as its USER. Where
	// macOS gives no name for the user, kae has none in its own environment, and a
	// client without USER would save the login under a fixed name of its own, out
	// of the cleanup's reach.
	account := keychainAccount(env)
	storeEnv := env
	storeEnv.Getenv = func(key string) string {
		switch key {
		case "CLAUDE_CONFIG_DIR":
			return home
		case "USER":
			return account
		case "LOGNAME", "SECURITYSESSIONID", "__CF_USER_TEXT_ENCODING":
			return env.Getenv(key)
		default:
			return ""
		}
	}
	service, _ := keychainService(storeEnv)
	child := appendClaudeSessionEnv(claudeBrowserChildEnv(work, env.Home, home, ""), storeEnv)
	securityEnv := appendClaudeSessionEnv([]string{"HOME=" + env.Home, "LANG=en_US.UTF-8"}, storeEnv)
	candidate, err := openPrivateClaudeNativeConfig(home)
	if err != nil {
		return BrowserLoginIdentity{}, nil, err
	}
	defer candidate.Close()

	if err := checkClaudeBrowserVersion(ctx, binary, work, child); err != nil {
		if errors.Is(err, ErrBrowserLoginCleanup) {
			return BrowserLoginIdentity{}, blockedNativeConfigCleanup, err
		}
		return BrowserLoginIdentity{}, nil, err
	}
	entries, err := candidate.Readdirnames(1)
	if len(entries) != 0 || !errors.Is(err, io.EOF) || !sameClaudeNativeConfig(candidate, home) {
		return BrowserLoginIdentity{}, nil, errBrowserLogin
	}
	found, err := nativeConfigKeychainExists(ctx, securityEnv, service, account, loginKeychain)
	if err != nil || found {
		return BrowserLoginIdentity{}, nil, errBrowserLogin
	}
	cleanup = nativeConfigKeychainCleanup(securityEnv, service, account, loginKeychain)
	if err := runClaudeBrowserLogin(ctx, binary, work, child, open); err != nil {
		var denied *adapter.BrowserLoginAuthorizationError
		if errors.As(err, &denied) {
			return BrowserLoginIdentity{}, nil, denied
		}
		if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
			return BrowserLoginIdentity{}, blockedNativeConfigCleanup, ErrBrowserLoginCleanup
		}
		if loginKeychain != "" {
			itemFound, probeErr := nativeConfigKeychainExists(ctx, securityEnv, service, account, loginKeychain)
			_, fileErr := os.Lstat(filepath.Join(home, ".credentials.json"))
			if probeErr == nil && !itemFound && errors.Is(fileErr, os.ErrNotExist) && sameClaudeNativeConfig(candidate, home) {
				// The worker can discard the directory without deleting a Keychain item.
				return BrowserLoginIdentity{}, nil, errBrowserLogin
			}
		}
		return BrowserLoginIdentity{}, cleanup, errBrowserLogin
	}
	found, err = nativeConfigKeychainExists(ctx, securityEnv, service, account, loginKeychain)
	if err != nil || !safeNativeConfigCredential(home, found, loginKeychain != "") || !sameClaudeNativeConfig(candidate, home) {
		return BrowserLoginIdentity{}, cleanup, errBrowserLogin
	}
	if err := checkNativeConfigLogin(ctx, binary, work, home, child); err != nil {
		var denied *adapter.BrowserLoginAuthorizationError
		if errors.As(err, &denied) {
			return BrowserLoginIdentity{}, cleanup, denied
		}
		if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
			return BrowserLoginIdentity{}, blockedNativeConfigCleanup, ErrBrowserLoginCleanup
		}
		if errors.Is(err, ErrNativeConfigLoginExpired) {
			return BrowserLoginIdentity{}, cleanup, ErrNativeConfigLoginExpired
		}
		return BrowserLoginIdentity{}, cleanup, errBrowserLogin
	}
	found, err = nativeConfigKeychainExists(ctx, securityEnv, service, account, loginKeychain)
	if err != nil || !safeNativeConfigCredential(home, found, loginKeychain != "") || !sameClaudeNativeConfig(candidate, home) {
		return BrowserLoginIdentity{}, cleanup, errBrowserLogin
	}
	identity, err = readClaudeBrowserIdentity(home)
	if err != nil || identity.WorkspaceDigest == "" || ctx.Err() != nil {
		return BrowserLoginIdentity{}, cleanup, errBrowserLogin
	}
	return identity, cleanup, nil
}

func openPrivateClaudeNativeConfig(home string) (*os.File, error) {
	realHome, err := filepath.EvalSymlinks(home)
	if err != nil || home != realHome {
		return nil, errBrowserLogin
	}
	fd, err := unix.Open(home, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errBrowserLogin
	}
	dir := os.NewFile(uintptr(fd), home)
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Mode != unix.S_IFDIR|0o700 || int(stat.Uid) != os.Geteuid() {
		dir.Close()
		return nil, errBrowserLogin
	}
	return dir, nil
}

func sameClaudeNativeConfig(candidate *os.File, home string) bool {
	pinned, err := candidate.Stat()
	if err != nil || pinned.Mode() != os.ModeDir|0o700 {
		return false
	}
	current, err := os.Lstat(home)
	return err == nil && os.SameFile(pinned, current)
}

// hasLoginKeychainItem looks an item up in the login Keychain. A variable so tests
// replace the Keychain.
var hasLoginKeychainItem = keychain.HasLoginItemSilently

func nativeConfigKeychainExists(ctx context.Context, env []string, service, account, loginKeychain string) (bool, error) {
	if loginKeychain != "" {
		found, err := hasLoginKeychainItem(loginKeychain, service, account)
		if err != nil || ctx.Err() != nil {
			return false, errBrowserLogin
		}
		if found {
			return true, nil
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	_, stderr, code := runner.RunWithEnv(ctx, runner.Request{Name: "/usr/bin/security", Args: []string{"find-generic-password", "-s", service, "-a", account}, Dir: runner.SystemDir, Env: runner.Environ(env...)})
	if code == 0 && ctx.Err() == nil {
		if loginKeychain != "" {
			// An ambient hit after an empty scoped search is unverified.
			return false, errBrowserLogin
		}
		return true, nil
	}
	if ctx.Err() == nil && strings.Contains(stderr, keychain.NotFoundMarker) {
		return false, nil
	}
	return false, errBrowserLogin
}

func nativeConfigKeychainCleanup(env []string, service, account, loginKeychain string) func(context.Context) error {
	var mu sync.Mutex
	removed := false
	return func(ctx context.Context) error {
		mu.Lock()
		defer mu.Unlock()
		if removed {
			return nil
		}
		ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		args := []string{"delete-generic-password", "-s", service, "-a", account}
		if loginKeychain != "" {
			found, err := nativeConfigKeychainExists(ctx, env, service, account, loginKeychain)
			if err != nil {
				return ErrBrowserLoginCleanup
			}
			if !found {
				removed = true
				return nil
			}
			args = append(args, loginKeychain)
		}
		if err := adapter.CheckBrowserLoginAuthorization(ctx); err != nil {
			return ErrBrowserLoginCleanup
		}
		_, stderr, code := runner.RunWithEnv(ctx, runner.Request{Name: "/usr/bin/security", Args: args, Dir: runner.SystemDir, Env: runner.Environ(env...)})
		if ctx.Err() != nil || (code != 0 && !strings.Contains(stderr, keychain.NotFoundMarker)) {
			return ErrBrowserLoginCleanup
		}
		if loginKeychain != "" {
			found, err := nativeConfigKeychainExists(ctx, env, service, account, loginKeychain)
			if err != nil || found {
				return ErrBrowserLoginCleanup
			}
		}
		removed = true
		return nil
	}
}

// RemoveNativeConfigLogin deletes the Keychain item of a staged login in home that no
// client uses any more, without a provider logout. An item already gone is not an error.
func RemoveNativeConfigLogin(ctx context.Context, env adapter.Env, home, loginKeychain string) error {
	if env.GOOS != "darwin" || loginKeychain == "" {
		return errBrowserLogin
	}
	securityEnv := appendClaudeSessionEnv([]string{"HOME=" + env.Home, "LANG=en_US.UTF-8"}, env)
	return nativeConfigKeychainCleanup(securityEnv, NativeConfigKeychainNamespace(home), keychainAccount(env), loginKeychain)(ctx)
}

func blockedNativeConfigCleanup(context.Context) error {
	return ErrBrowserLoginCleanup
}

func safeNativeConfigCredential(home string, keychainPresent, requireKeychain bool) bool {
	var stat unix.Stat_t
	err := unix.Lstat(filepath.Join(home, ".credentials.json"), &stat)
	if errors.Is(err, os.ErrNotExist) {
		return keychainPresent
	}
	return err == nil && !requireKeychain && !keychainPresent && stat.Mode == unix.S_IFREG|0o600 && int(stat.Uid) == os.Geteuid() &&
		stat.Nlink == 1 && stat.Size > 0 && stat.Size <= BrowserLoginIdentityLimit
}

// NativeConfigWorkspaceDigest reads only the selected directory's recorded
// workspace identity. It requires both the provider user and organization.
func NativeConfigWorkspaceDigest(home string) string {
	identity, err := readClaudeBrowserIdentity(home)
	if err != nil {
		return ""
	}
	return identity.WorkspaceDigest
}

// NativeConfigIdentity is the account the selected directory's configuration
// names. It is empty without both the provider user and organization.
func NativeConfigIdentity(home string) OAuthAccountIdentity {
	identity, err := readClaudeBrowserIdentity(home)
	if err != nil || identity.WorkspaceDigest == "" {
		return OAuthAccountIdentity{}
	}
	return OAuthAccountIdentity{User: identity.user, Email: identity.Email, Organization: identity.organization, Digest: identity.WorkspaceDigest}
}

// NativeConfigCredentialOwner compares the provider user and organization
// stored beside the selected login's grant with those recorded in the
// selected directory's configuration, from the same read that must match the
// expected workspace digest. Either side without both identifiers is Unknown;
// a configuration naming another workspace is Different.
func NativeConfigCredentialOwner(home, expected string, credential []byte) adapter.OwnerVerdict {
	identity, err := readClaudeBrowserIdentity(home)
	if err != nil || identity.WorkspaceDigest == "" || expected == "" {
		return adapter.OwnerUnknown
	}
	if identity.WorkspaceDigest != expected {
		return adapter.OwnerDifferent
	}
	stored, ok := ParseOAuthCredentialAttribution(credential)
	if !ok {
		return adapter.OwnerUnknown
	}
	if stored.User != identity.user || stored.Organization != identity.organization {
		return adapter.OwnerDifferent
	}
	return adapter.OwnerSame
}

// NativeConfigWorkspaceDigestFromJSON parses identity from a caller-verified config file.
func NativeConfigWorkspaceDigestFromJSON(data []byte) string {
	identity, err := parseClaudeBrowserIdentity(data)
	if err != nil {
		return ""
	}
	return identity.WorkspaceDigest
}

// NativeConfigKeychainNamespace returns the service suffix for an exact
// CLAUDE_CONFIG_DIR value or the same directory used as an explicit store.
func NativeConfigKeychainNamespace(home string) string {
	service, _ := keychainService(adapter.Env{Getenv: func(key string) string {
		if key == "CLAUDE_CONFIG_DIR" {
			return home
		}
		return ""
	}})
	return service
}
