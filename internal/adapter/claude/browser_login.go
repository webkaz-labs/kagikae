package claude

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const (
	browserLoginURLLimit = 4096
	// BrowserLoginIdentityLimit bounds reads of the Claude login identity file.
	BrowserLoginIdentityLimit = 8 << 20
)

var (
	errBrowserLogin = l10n.Errorf("Claude browser login could not be verified")
	// ErrBrowserLoginCleanup means the disposable file store could not be cleared.
	ErrBrowserLoginCleanup = l10n.Errorf("Claude temporary browser login could not be removed")
	// ErrBrowserLoginVersion distinguishes upstream incompatibility from approval failure.
	ErrBrowserLoginVersion = l10n.Errorf("browser login verification requires Claude Code %d.%d.%d or later",
		minimumClaudeRelease[0], minimumClaudeRelease[1], minimumClaudeRelease[2])
)

// BrowserLoginIdentity describes the freshly authenticated account.
type BrowserLoginIdentity struct {
	Email string
	// WorkspaceDigest covers the provider account, email, and organization.
	WorkspaceDigest string
	// user and organization are set with WorkspaceDigest.
	user, organization string
}

// VerifyBrowserLogin opens Claude's official login for a disposable macOS
// store and returns identity from that store. The caller compares it with
// the registered account. This operation mints a provider login.
func VerifyBrowserLogin(ctx context.Context, binary string, env adapter.Env, open func(context.Context, string) error) (identity BrowserLoginIdentity, err error) {
	if env.GOOS != "darwin" || !filepath.IsAbs(binary) || open == nil || ctx.Err() != nil {
		return BrowserLoginIdentity{}, errBrowserLogin
	}
	root, err := os.MkdirTemp("", "kae-claude-browser-")
	if err != nil {
		return BrowserLoginIdentity{}, errBrowserLogin
	}
	defer func() {
		if errors.Is(err, ErrBrowserLoginCleanup) {
			return
		}
		if removeErr := os.RemoveAll(root); removeErr != nil {
			identity, err = BrowserLoginIdentity{}, ErrBrowserLoginCleanup
		}
	}()
	work, err := filepath.EvalSymlinks(root)
	if err != nil || strings.ContainsRune(work, os.PathListSeparator) {
		return BrowserLoginIdentity{}, errBrowserLogin
	}
	config := filepath.Join(work, "config")
	credentials := filepath.Join(work, "credentials")
	for _, dir := range []string{"home", "config", "credentials", "xdg-config", "xdg-data", "xdg-state", "xdg-cache", "xdg-runtime"} {
		if err := os.Mkdir(filepath.Join(work, dir), 0o700); err != nil {
			return BrowserLoginIdentity{}, errBrowserLogin
		}
	}
	// For the verified CLI version, an ordinary nonzero write exit triggers
	// its native file fallback. No Keychain operation runs in this child.
	const unavailable = `#!/bin/sh
case "$1" in
    find-generic-password|delete-generic-password) exit 44 ;;
    *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(work, "security"), []byte(unavailable), 0o700); err != nil {
		return BrowserLoginIdentity{}, errBrowserLogin
	}
	child := claudeBrowserChildEnv(work, filepath.Join(work, "home"), config, credentials)
	ctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()

	if err := checkClaudeBrowserVersion(ctx, binary, work, child); err != nil {
		return BrowserLoginIdentity{}, err
	}
	if err := runClaudeBrowserLogin(ctx, binary, work, child, open); err != nil {
		return BrowserLoginIdentity{}, browserLoginProcessError(err)
	}
	statusCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	// A client still writing the private directory keeps it in place.
	status, finished, err := claudeAuthStatus(statusCtx, binary, work, child)
	if err != nil {
		return BrowserLoginIdentity{}, browserLoginProcessError(err)
	}
	if !finished {
		return BrowserLoginIdentity{}, ErrBrowserLoginCleanup
	}
	if _, err := parseOfficialQuotaLogin(status, config, false); err != nil {
		return BrowserLoginIdentity{}, errBrowserLogin
	}
	if ctx.Err() != nil || !privateClaudeBrowserCredential(config, credentials) {
		return BrowserLoginIdentity{}, errBrowserLogin
	}
	return readClaudeBrowserIdentity(config)
}

func checkClaudeBrowserVersion(ctx context.Context, binary, work string, child []string) error {
	versionCtx, stop := context.WithTimeout(ctx, 6*time.Second)
	defer stop()
	var versionMismatch bool
	err := runner.RunOwnedStdioGroup(versionCtx, binary, work, child, []string{"--version"}, func(in io.WriteCloser, out io.Reader) error {
		if err := in.Close(); err != nil {
			return errBrowserLogin
		}
		version, err := io.ReadAll(io.LimitReader(out, 256))
		if err != nil || len(version) == 256 {
			return errBrowserLogin
		}
		release, isClaude := claudeVersionRelease(string(version))
		versionMismatch = !isClaude || !supportsClaudeRelease(release)
		return nil
	})
	if err != nil {
		return browserLoginProcessError(err)
	}
	if versionMismatch {
		return ErrBrowserLoginVersion
	}
	return nil
}

func browserLoginProcessError(err error) error {
	if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
		return ErrBrowserLoginCleanup
	}
	return errBrowserLogin
}

func claudeBrowserChildEnv(work, userHome, config, credentials string) []string {
	path := "/usr/bin:/bin"
	if credentials != "" {
		path = work + ":" + path
	}
	child := []string{
		"HOME=" + userHome, "PATH=" + path, "TMPDIR=" + work,
		"CLAUDE_CONFIG_DIR=" + config,
		"DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1", "DISABLE_AUTOUPDATER=1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "LANG=en_US.UTF-8",
		"XDG_CONFIG_HOME=" + filepath.Join(work, "xdg-config"),
		"XDG_DATA_HOME=" + filepath.Join(work, "xdg-data"),
		"XDG_STATE_HOME=" + filepath.Join(work, "xdg-state"),
		"XDG_CACHE_HOME=" + filepath.Join(work, "xdg-cache"),
		"XDG_RUNTIME_DIR=" + filepath.Join(work, "xdg-runtime"),
	}
	if credentials != "" {
		child = append(child, EnvSecureStorageDir+"="+credentials)
	}
	return child
}

func privateClaudeBrowserCredential(config, credentials string) bool {
	found := false
	for _, dir := range []string{config, credentials} {
		info, err := os.Lstat(filepath.Join(dir, ".credentials.json"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || found || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 ||
			info.Size() <= 0 || info.Size() > BrowserLoginIdentityLimit {
			return false
		}
		found = true
	}
	return found
}

func runClaudeBrowserLogin(ctx context.Context, binary, work string, child []string, open func(context.Context, string) error) error {
	const opener = `#!/bin/sh
[ "$#" -eq 1 ] || exit 1
[ "${#1}" -le 4096 ] || exit 1
printf '%s\000' "$1" > "$KAE_CLAUDE_BROWSER_PIPE"
`
	pipe := filepath.Join(work, "browser-url")
	script := filepath.Join(work, "open-browser")
	if err := unix.Mkfifo(pipe, 0o600); err != nil {
		return errBrowserLogin
	}
	if err := os.WriteFile(script, []byte(opener), 0o700); err != nil {
		return errBrowserLogin
	}
	read, err := os.OpenFile(pipe, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return errBrowserLogin
	}
	defer read.Close()
	// Hold a writer so a read before Claude opens the FIFO waits for its URL.
	hold, err := os.OpenFile(pipe, os.O_WRONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return errBrowserLogin
	}
	defer hold.Close()
	// Darwin excludes FIFOs from Go's poller. A blocking reader wakes when the
	// bounded child returns and we close the writer.
	if err := unix.SetNonblock(int(read.Fd()), false); err != nil {
		return errBrowserLogin
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	opened := make(chan bool, 1)
	groups := make(chan int, 1)
	env := append(child, "BROWSER="+script, "KAE_CLAUDE_BROWSER_PIPE="+pipe)
	if err := adapter.CheckBrowserLoginAuthorization(ctx); err != nil {
		return err
	}
	go func() {
		message, err := bufio.NewReaderSize(read, browserLoginURLLimit+1).ReadSlice(0)
		if err != nil || !validClaudeBrowserLoginURL(string(message[:len(message)-1])) {
			cancel()
			opened <- false
			return
		}
		var group int
		select {
		case group = <-groups:
		case <-ctx.Done():
			opened <- false
			return
		}
		browserCtx, stop := context.WithTimeout(runner.WithOwnedLoginGroup(ctx, group), 25*time.Second)
		defer stop()
		ok := open(browserCtx, string(message[:len(message)-1])) == nil && browserCtx.Err() == nil
		if !ok {
			cancel()
		}
		opened <- ok
	}()
	release := func() {}
	err = runner.RunOwnedStdioGroup(ctx, binary, work, env, []string{"auth", "login", "--claudeai"}, func(_ io.WriteCloser, out io.Reader) error {
		group := runner.OwnedOutputProcessGroup(out)
		if group > 0 {
			// Claude keeps waiting for the approval after its input ends.
			stop, err := runner.StopGroupWithCaller(group)
			if err != nil {
				return errBrowserLogin
			}
			release = stop
		}
		groups <- group
		// CLI can keep a manual-code prompt open during browser approval.
		written, err := io.Copy(io.Discard, io.LimitReader(out, officialQuotaOutputLimit+1))
		if err != nil || written > officialQuotaOutputLimit {
			return errBrowserLogin
		}
		return nil
	})
	release()
	close(groups)
	_ = hold.Close()
	if err != nil {
		cancel()
	}
	ok := <-opened
	adapter.NotifyBrowserLoginWaitFinished(ctx)
	if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
		return err
	}
	if !ok || err != nil || ctx.Err() != nil {
		return errBrowserLogin
	}
	return nil
}

func validClaudeBrowserLoginURL(raw string) bool {
	if len(raw) > browserLoginURLLimit || strings.ContainsFunc(raw, invalidBrowserLoginRune) {
		return false
	}
	auth, err := url.Parse(raw)
	if err != nil || !IsBrowserLoginURL(auth) || auth.User != nil || strings.Contains(raw, "#") {
		return false
	}
	query, err := url.ParseQuery(auth.RawQuery)
	redirects := query["redirect_uri"]
	if err != nil || len(redirects) != 1 || strings.ContainsFunc(redirects[0], invalidBrowserLoginRune) || strings.Contains(redirects[0], "#") {
		return false
	}
	callback, err := url.Parse(redirects[0])
	if err != nil || callback.Scheme != "http" || callback.User != nil || callback.RawQuery != "" || callback.ForceQuery {
		return false
	}
	host, port, err := net.SplitHostPort(callback.Host)
	if err != nil || callback.Host != net.JoinHostPort(host, port) {
		return false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n > 0 && (host == "localhost" || host == "127.0.0.1" || host == "::1")
}

// IsBrowserLoginURL identifies official Claude authorization endpoints.
func IsBrowserLoginURL(link *url.URL) bool {
	if link.Scheme != "https" {
		return false
	}
	switch link.Host {
	case "claude.ai", "claude.com", "platform.claude.com", "console.anthropic.com":
		return link.EscapedPath() == "/cai/oauth/authorize" || link.EscapedPath() == "/oauth/authorize"
	default:
		return false
	}
}

func invalidBrowserLoginRune(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r)
}

func readClaudeBrowserIdentity(config string) (BrowserLoginIdentity, error) {
	parent, err := unix.Open(config, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return BrowserLoginIdentity{}, errBrowserLogin
	}
	defer unix.Close(parent)
	fd, err := unix.Openat(parent, ".claude.json", unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return BrowserLoginIdentity{}, errBrowserLogin
	}
	file := os.NewFile(uintptr(fd), ".claude.json")
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > BrowserLoginIdentityLimit {
		return BrowserLoginIdentity{}, errBrowserLogin
	}
	body, err := io.ReadAll(io.LimitReader(file, BrowserLoginIdentityLimit+1))
	if err != nil || len(body) > BrowserLoginIdentityLimit {
		return BrowserLoginIdentity{}, errBrowserLogin
	}
	return parseClaudeBrowserIdentity(body)
}

func parseClaudeBrowserIdentity(body []byte) (BrowserLoginIdentity, error) {
	var doc struct {
		OAuthAccount jsontext.Value `json:"oauthAccount"`
	}
	var account struct {
		Email        string         `json:"emailAddress"`
		User         jsontext.Value `json:"accountUuid"`
		Organization jsontext.Value `json:"organizationUuid"`
	}
	if json.Unmarshal(body, &doc) != nil || json.Unmarshal(doc.OAuthAccount, &account) != nil ||
		account.Email == "" || len(account.Email) > 320 || strings.ContainsFunc(account.Email, invalidBrowserLoginRune) {
		return BrowserLoginIdentity{}, errBrowserLogin
	}
	identity := BrowserLoginIdentity{Email: account.Email}
	var user, organization string
	if json.Unmarshal(account.User, &user) == nil && json.Unmarshal(account.Organization, &organization) == nil &&
		user != "" && organization != "" &&
		!strings.ContainsFunc(user, invalidBrowserLoginRune) &&
		!strings.ContainsFunc(organization, invalidBrowserLoginRune) {
		identity.WorkspaceDigest = OAuthIdentityDigest(doc.OAuthAccount)
		identity.user, identity.organization = user, organization
	}
	return identity, nil
}
