package claude

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const fixtureBrowserAuthorize = "https://claude.ai/oauth/authorize?redirect_uri=http%3A%2F%2F127.0.0.1%3A43123%2Fcallback"

func TestClaudeBrowserLoginURL(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		url  string
		want bool
	}{
		{"provider", fixtureBrowserAuthorize, true},
		{"loopback-v6", "https://platform.claude.com/cai/oauth/authorize?redirect_uri=" + url.QueryEscape("http://[::1]:43123/callback"), true},
		{"non-provider", "https://example.com/oauth/authorize?redirect_uri=" + url.QueryEscape("http://localhost:43123/callback"), false},
		{"explicit-port", "https://claude.ai:443/oauth/authorize?redirect_uri=" + url.QueryEscape("http://localhost:43123/callback"), false},
		{"wrong-path", "https://claude.ai/login?redirect_uri=" + url.QueryEscape("http://localhost:43123/callback"), false},
		{"external-callback", "https://claude.ai/oauth/authorize?redirect_uri=" + url.QueryEscape("http://example.com:43123/callback"), false},
		{"missing-port", "https://claude.ai/oauth/authorize?redirect_uri=" + url.QueryEscape("http://localhost/callback"), false},
		{"duplicate-callback", fixtureBrowserAuthorize + "&redirect_uri=" + url.QueryEscape("http://localhost:43123/callback"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := validClaudeBrowserLoginURL(tc.url); got != tc.want {
				t.Errorf("authorize URL accepted = %v, want %v", got, tc.want)
			}
		})
	}
}

// loginWatched reports whether the watcher of group runs: its last argument is the
// group, and pgrep exits 1 for no match.
func loginWatched(t *testing.T, group int) bool {
	t.Helper()
	err := exec.Command("pgrep", "-f", fmt.Sprintf("read -r _.* sh %d$", group)).Run()
	if exit := (*exec.ExitError)(nil); err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		t.Fatal(err)
	}
	return err == nil
}

func TestClaudeBrowserLoginHandoff(t *testing.T) {
	for _, tc := range []struct {
		name      string
		child     string
		openError error
		wantCalls int
		wantErr   bool
	}{
		{"approval", "[[ $# -eq 3 ]] || exit 2\nif read -r -t 0; then exit 3; fi\n\"$BROWSER\" '" + fixtureBrowserAuthorize + "'\n", nil, 1, false},
		{"no delegate", "exit 0\n", nil, 0, true},
		{"rejected URL", "\"$BROWSER\" https://example.com/\n", nil, 0, true},
		{"opener failure", "\"$BROWSER\" '" + fixtureBrowserAuthorize + "'\n", errors.New("sensitive opener error"), 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			binary := filepath.Join(dir, "claude")
			if err := os.WriteFile(binary, []byte("#!/bin/bash\n"+tc.child), 0o700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			calls, group := 0, 0
			err := runClaudeBrowserLogin(ctx, binary, dir, []string{"PATH=/usr/bin:/bin"}, func(browserCtx context.Context, got string) error {
				calls++
				group = runner.OwnedLoginGroup(browserCtx)
				start, ok := browserCtx.Deadline()
				if !ok || time.Until(start) < 22*time.Second {
					t.Error("official opener does not allow the full background browser observation")
				}
				if got != fixtureBrowserAuthorize {
					t.Error("opener received an unexpected URL")
				}
				return tc.openError
			})
			if calls != tc.wantCalls || (err != nil) != tc.wantErr || ctx.Err() != nil {
				t.Errorf("opens = %d, error = %v, context = %v; want opens = %d, error = %v and completion before deadline",
					calls, err, ctx.Err(), tc.wantCalls, tc.wantErr)
			}
			if tc.wantErr && !errors.Is(err, errBrowserLogin) {
				t.Error("failure did not use the generic browser login error")
			}
			if calls > 0 && loginWatched(t, group) {
				t.Error("the watcher of the ended login still runs")
			}
		})
	}
}

func TestVerifyClaudeBrowserLoginRemovesFileStore(t *testing.T) {
	const fixtureIdentity = `{"oauthAccount":{"emailAddress":"you@example.com","accountUuid":"fixture-account","organizationUuid":"fixture-org"}}`
	for _, tc := range []struct {
		name, version, mode string
		cancel              bool
		missingLogin        bool
		statusRunning       bool
		statusDirectory     string
		wantErr             error
	}{
		{name: "2.1.339", version: "2.1.339 (Claude Code)", mode: "600"},
		{name: "later release", version: "2.2.0 (Claude Code)", mode: "600"},
		{name: "later patch compared as a number", version: "2.1.1000 (Claude Code)", mode: "600"},
		{name: "cancellation", version: "2.1.339 (Claude Code)", mode: "600", cancel: true, wantErr: errBrowserLogin},
		{name: "missing subscription", version: "2.1.339 (Claude Code)", mode: "600", missingLogin: true, wantErr: errBrowserLogin},
		{name: "missing reported config directory", version: "2.1.339 (Claude Code)", mode: "600", statusDirectory: "missing", wantErr: errBrowserLogin},
		{name: "different reported config directory", version: "2.1.339 (Claude Code)", mode: "600", statusDirectory: "other", wantErr: errBrowserLogin},
		{name: "unprotected store", version: "2.1.339 (Claude Code)", mode: "644", wantErr: errBrowserLogin},
		{name: "status client still running", version: "2.1.339 (Claude Code)", mode: "600", statusRunning: true, wantErr: ErrBrowserLoginCleanup},
		{name: "release before the minimum", version: "2.1.338 (Claude Code)", wantErr: ErrBrowserLoginVersion},
		{name: "earlier verified release", version: "2.1.332 (Claude Code)", wantErr: ErrBrowserLoginVersion},
		{name: "not a release", version: "2.1 (Claude Code)", wantErr: ErrBrowserLoginVersion},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.statusRunning {
				statusClientKeepsRunning(t)
			}
			dir := t.TempDir()
			storeMarker := filepath.Join(dir, "store")
			waitMarker := filepath.Join(dir, "wait-finished")
			binary := filepath.Join(dir, "claude")
			loggedIn := "true"
			if tc.missingLogin {
				loggedIn = "false"
			}
			statusDirectory := `',"configDirectory":"'"$CLAUDE_CONFIG_DIR"'"'`
			switch tc.statusDirectory {
			case "missing":
				statusDirectory = ""
			case "other":
				statusDirectory = `',"configDirectory":"'"$HOME"'"'`
			}
			script := `#!/bin/sh
printf '%s' "$PWD" > '` + storeMarker + `'
case "$*" in
    --version) printf '%s\n' '` + tc.version + `' ;;
    "auth login --claudeai")
        security find-generic-password >/dev/null 2>&1
        [ "$?" = 44 ] || exit 2
        security -i </dev/null >/dev/null 2>&1
        [ "$?" = 1 ] || exit 3
        printf '%s' '{"claudeAiOauth":{"accessToken":"fixture"}}' > "$CLAUDE_SECURESTORAGE_CONFIG_DIR/.credentials.json"
        chmod ` + tc.mode + ` "$CLAUDE_SECURESTORAGE_CONFIG_DIR/.credentials.json"
        printf '%s' '` + fixtureIdentity + `' > "$CLAUDE_CONFIG_DIR/.claude.json"
        "$BROWSER" '` + fixtureBrowserAuthorize + `'
        ;;
    "auth status --json")
        [ -f '` + waitMarker + `' ] || exit 3
        printf '%s\n' '{"loggedIn":` + loggedIn + `,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"fixture"'` + statusDirectory + `'}'
        ;;
    *) exit 2 ;;
esac
`
			if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			ctx = adapter.WithBrowserLoginWaitFinished(ctx, func() {
				if err := os.WriteFile(waitMarker, nil, 0o600); err != nil {
					t.Error(err)
				}
			})
			opened := false
			got, err := VerifyBrowserLogin(ctx, binary, adapter.Env{GOOS: "darwin"}, func(_ context.Context, url string) error {
				opened = true
				if url != fixtureBrowserAuthorize {
					t.Error("unexpected browser URL")
				}
				if tc.cancel {
					stop()
					return context.Canceled
				}
				return nil
			})
			if !errors.Is(err, tc.wantErr) || opened == errors.Is(tc.wantErr, ErrBrowserLoginVersion) {
				t.Fatalf("opened = %t, error = %v; want %v", opened, err, tc.wantErr)
			}
			if tc.wantErr == nil && (got.Email != "you@example.com" || got.WorkspaceDigest == "") {
				t.Fatal("identity evidence was not returned")
			}
			if tc.wantErr != nil && got != (BrowserLoginIdentity{}) {
				t.Fatal("failed verification returned identity")
			}
			store, readErr := os.ReadFile(storeMarker)
			if readErr != nil {
				t.Fatal(readErr)
			}
			// A client that may still write keeps the store for a later cleanup.
			if _, statErr := os.Stat(string(store)); errors.Is(statErr, os.ErrNotExist) == tc.statusRunning {
				t.Fatalf("temporary store kept = %v, want %v", statErr == nil, tc.statusRunning)
			}
			if tc.statusRunning {
				if err := os.RemoveAll(string(store)); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestClaudeBrowserLoginStopsWriterBeforeReturningOnCancellation(t *testing.T) {
	dir := t.TempDir()
	if err := unix.Mkfifo(filepath.Join(dir, "release"), 0o600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "claude")
	script := `#!/bin/sh
( read -r line < release; printf '%s' "$line" > late-credential ) </dev/null >/dev/null 2>&1 &
printf '%s' "$!" > writer-pid
"$BROWSER" '` + fixtureBrowserAuthorize + `'
read -r line
`
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var writerPID int
	err := runClaudeBrowserLogin(ctx, binary, dir, []string{"PATH=/usr/bin:/bin"}, func(context.Context, string) error {
		pid, readErr := os.ReadFile(filepath.Join(dir, "writer-pid"))
		if readErr != nil {
			t.Error(readErr)
		}
		writerPID, _ = strconv.Atoi(string(pid))
		cancel()
		return context.Canceled
	})
	if writerPID <= 1 || !errors.Is(err, errBrowserLogin) {
		t.Fatalf("writer-started = %t, cancellation result = %v", writerPID > 1, err)
	}
	if err := unix.Kill(writerPID, 0); err != unix.ESRCH {
		_ = unix.Kill(writerPID, unix.SIGKILL)
		t.Fatalf("writer can outlive cancellation: %v", err)
	}
}

// A run that fails before its exchange, as when the watcher cannot start, must not
// open the approval page even if Claude has already sent its URL.
func TestClaudeBrowserLoginOpensNoPageAfterAFailedStart(t *testing.T) {
	original := runner.RunOwnedStdioGroup
	t.Cleanup(func() { runner.RunOwnedStdioGroup = original })
	runner.RunOwnedStdioGroup = func(_ context.Context, _, _ string, env, _ []string, _ func(io.WriteCloser, io.Reader) error) error {
		for _, entry := range env {
			if pipe, ok := strings.CutPrefix(entry, "KAE_CLAUDE_BROWSER_PIPE="); ok {
				if err := os.WriteFile(pipe, []byte(fixtureBrowserAuthorize+"\x00"), 0o600); err != nil {
					t.Error(err)
				}
			}
		}
		return errors.New("fixture start failure")
	}
	for range 100 {
		err := runClaudeBrowserLogin(t.Context(), "/fixture/claude", t.TempDir(), nil, func(context.Context, string) error {
			t.Error("the approval page was opened")
			return nil
		})
		if !errors.Is(err, errBrowserLogin) {
			t.Fatalf("error = %v", err)
		}
	}
}

// browserLoginCallerEnv makes the test binary a caller of the login in the named
// directory, which a test can kill.
const browserLoginCallerEnv = "KAE_TEST_BROWSER_LOGIN_CALLER"

// browserLoginCaller prints the client's process group once the approval page is
// open and then waits for the approval.
func browserLoginCaller(dir string) int {
	_ = runClaudeBrowserLogin(context.Background(), filepath.Join(dir, "claude"), dir, []string{"PATH=/usr/bin:/bin"}, func(ctx context.Context, _ string) error {
		fmt.Println(runner.OwnedLoginGroup(ctx))
		<-ctx.Done()
		return ctx.Err()
	})
	return 1
}

// A killed kae must not leave the client and its children running.
func TestClaudeBrowserLoginEndsWithItsCaller(t *testing.T) {
	dir := t.TempDir()
	if err := unix.Mkfifo(filepath.Join(dir, "release"), 0o600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n\"$BROWSER\" '" + fixtureBrowserAuthorize + "'\nread -r line < release\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	caller := exec.Command(self)
	caller.Dir, caller.Env = dir, []string{browserLoginCallerEnv + "=" + dir}
	caller.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	output, err := caller.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := caller.Start(); err != nil {
		t.Fatal(err)
	}
	stop := sync.OnceFunc(func() {
		_ = unix.Kill(-caller.Process.Pid, unix.SIGKILL)
		_ = caller.Wait()
	})
	t.Cleanup(stop)
	var group int
	_, err = fmt.Fscan(output, &group)
	watched := loginWatched(t, group)
	stop()
	if err != nil || group <= 1 {
		t.Fatalf("the login did not reach its approval: group %d, %v", group, err)
	}
	if !watched {
		t.Error("loginWatched does not find the watcher of a login that waits")
	}
	for deadline := time.Now().Add(10 * time.Second); !errors.Is(unix.Kill(-group, 0), unix.ESRCH); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = unix.Kill(-group, unix.SIGKILL)
			t.Fatal("the client outlived its caller")
		}
	}
}

func TestReadClaudeBrowserIdentityOnlyProvesCompleteWorkspace(t *testing.T) {
	for _, tc := range []struct {
		name, identity string
		withWorkspace  bool
	}{
		{"complete", `{"emailAddress":"you@example.com","accountUuid":"fixture-account","organizationUuid":"fixture-org"}`, true},
		{"missing organization", `{"emailAddress":"you@example.com","accountUuid":"fixture-account"}`, false},
		{"missing account", `{"emailAddress":"you@example.com","organizationUuid":"fixture-org"}`, false},
		{"unrecognized organization", `{"emailAddress":"you@example.com","accountUuid":"fixture-account","organizationUuid":42}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := t.TempDir()
			err := os.WriteFile(filepath.Join(config, ".claude.json"), []byte(`{"oauthAccount":`+tc.identity+`}`), 0o600)
			if err != nil {
				t.Fatal(err)
			}
			got, err := readClaudeBrowserIdentity(config)
			if err != nil || got.Email != "you@example.com" || (got.WorkspaceDigest != "") != tc.withWorkspace {
				t.Fatalf("email match %t, workspace evidence %t, error %v", got.Email == "you@example.com", got.WorkspaceDigest != "", err)
			}
		})
	}
}
