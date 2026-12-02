package claude

import (
	"context"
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

// CheckNativeConfigLogin reads the provider's sign-in status for the selected
// managed directory without importing or refreshing its credential.
func CheckNativeConfigLogin(ctx context.Context, binary string, env adapter.Env, home string) error {
	if !filepath.IsAbs(binary) || !filepath.IsAbs(env.Home) || !filepath.IsAbs(home) {
		return errBrowserLogin
	}
	candidate, err := openPrivateClaudeNativeConfig(home)
	if err != nil {
		return err
	}
	defer candidate.Close()
	child := []string{
		"HOME=" + env.Home, "PATH=/usr/bin:/bin", "CLAUDE_CONFIG_DIR=" + home,
		"DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1", "DISABLE_AUTOUPDATER=1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "LANG=en_US.UTF-8",
	}
	child = appendClaudeSessionEnv(child, env)
	if err := CheckNativeConfigStore(ctx, env, home); err != nil {
		return err
	}
	if err := checkNativeConfigLogin(ctx, binary, home, home, child); err != nil {
		return err
	}
	if !sameClaudeNativeConfig(candidate, home) {
		return errBrowserLogin
	}
	return CheckNativeConfigStore(ctx, env, home)
}

// CheckNativeConfigStore checks the scoped credential's location without reading its contents.
func CheckNativeConfigStore(ctx context.Context, env adapter.Env, home string) error {
	var found bool
	if env.GOOS == "darwin" {
		var err error
		securityEnv := appendClaudeSessionEnv([]string{"HOME=" + env.Home, "LANG=en_US.UTF-8"}, env)
		found, err = nativeConfigKeychainExists(ctx, securityEnv, NativeConfigKeychainNamespace(home), keychainAccount(env))
		if err != nil {
			return err
		}
	}
	if !safeNativeConfigCredential(home, found) {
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

func checkNativeConfigLogin(ctx context.Context, binary, work, home string, child []string) error {
	ctx, stop := context.WithTimeout(ctx, 8*time.Second)
	defer stop()
	expired := false
	err := runner.RunOwnedStdioGroup(ctx, binary, work, child, []string{"auth", "status", "--json"}, func(in io.WriteCloser, out io.Reader) error {
		if err := in.Close(); err != nil {
			return err
		}
		statusErr := readOfficialQuotaLoginAt(out, home, time.Now())
		expired = errors.Is(statusErr, ErrNativeConfigLoginExpired)
		return statusErr
	})
	if expired && !errors.Is(err, runner.ErrOwnedGroupStillRunning) {
		return ErrNativeConfigLoginExpired
	}
	return err
}

// StageNativeConfigLogin signs Claude into an empty private directory at its
// final path. The caller owns the directory and must discard it after calling
// cleanup if the login is not selected. A cleanup error means it must be kept.
func StageNativeConfigLogin(ctx context.Context, binary string, env adapter.Env, home string, open func(context.Context, string) error) (identity BrowserLoginIdentity, cleanup func(context.Context) error, err error) {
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

	// Match Claude's account derivation even when the isolated user home
	// changes a runtime's fallback lookup.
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
	found, err := nativeConfigKeychainExists(ctx, securityEnv, service, account)
	if err != nil || found {
		return BrowserLoginIdentity{}, nil, errBrowserLogin
	}
	cleanup = nativeConfigKeychainCleanup(securityEnv, service, account)
	if err := runClaudeBrowserLogin(ctx, binary, work, child, open); err != nil {
		if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
			return BrowserLoginIdentity{}, blockedNativeConfigCleanup, ErrBrowserLoginCleanup
		}
		return BrowserLoginIdentity{}, cleanup, errBrowserLogin
	}
	found, err = nativeConfigKeychainExists(ctx, securityEnv, service, account)
	if err != nil || !safeNativeConfigCredential(home, found) || !sameClaudeNativeConfig(candidate, home) {
		return BrowserLoginIdentity{}, cleanup, errBrowserLogin
	}
	if err := checkNativeConfigLogin(ctx, binary, work, home, child); err != nil {
		if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
			return BrowserLoginIdentity{}, blockedNativeConfigCleanup, ErrBrowserLoginCleanup
		}
		if errors.Is(err, ErrNativeConfigLoginExpired) {
			return BrowserLoginIdentity{}, cleanup, ErrNativeConfigLoginExpired
		}
		return BrowserLoginIdentity{}, cleanup, errBrowserLogin
	}
	found, err = nativeConfigKeychainExists(ctx, securityEnv, service, account)
	if err != nil || !safeNativeConfigCredential(home, found) || !sameClaudeNativeConfig(candidate, home) {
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

func nativeConfigKeychainExists(ctx context.Context, env []string, service, account string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	_, stderr, code := runner.RunWithEnv(ctx, env, "/usr/bin/security", "find-generic-password", "-s", service, "-a", account)
	if code == 0 && ctx.Err() == nil {
		return true, nil
	}
	if ctx.Err() == nil && strings.Contains(stderr, keychain.NotFoundMarker) {
		return false, nil
	}
	return false, errBrowserLogin
}

func nativeConfigKeychainCleanup(env []string, service, account string) func(context.Context) error {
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
		_, stderr, code := runner.RunWithEnv(ctx, env, "/usr/bin/security", "delete-generic-password", "-s", service, "-a", account)
		if ctx.Err() != nil || (code != 0 && !strings.Contains(stderr, keychain.NotFoundMarker)) {
			return ErrBrowserLoginCleanup
		}
		removed = true
		return nil
	}
}

func blockedNativeConfigCleanup(context.Context) error {
	return ErrBrowserLoginCleanup
}

func safeNativeConfigCredential(home string, keychainPresent bool) bool {
	var stat unix.Stat_t
	err := unix.Lstat(filepath.Join(home, ".credentials.json"), &stat)
	if errors.Is(err, os.ErrNotExist) {
		return keychainPresent
	}
	return err == nil && !keychainPresent && stat.Mode == unix.S_IFREG|0o600 && int(stat.Uid) == os.Geteuid() &&
		stat.Nlink == 1 && stat.Size > 0 && stat.Size <= browserLoginIdentityLimit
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
