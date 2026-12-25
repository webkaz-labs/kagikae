package claude

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

func TestCheckNativeConfigLogin(t *testing.T) {
	for _, tc := range []struct {
		name         string
		mutate       func(map[string]any)
		noFile       bool
		wantErr      bool
		wantDeadline string
		reported     bool
	}{
		{name: "first-party selected store"},
		{name: "undated login", mutate: func(status map[string]any) { status["loginExpiresAt"] = nil }, reported: true},
		{name: "other store", mutate: func(status map[string]any) {
			status["configDirectory"] = "/other/config"
		}, wantErr: true},
		{name: "missing config directory", mutate: func(status map[string]any) {
			delete(status, "configDirectory")
		}, wantErr: true},
		{name: "status without a local credential", noFile: true, wantErr: true},
		{name: "other authentication", mutate: func(status map[string]any) {
			status["authMethod"] = "api_key"
		}, wantErr: true},
		{name: "expired login", mutate: func(status map[string]any) {
			status["loginExpiresAt"] = "2001-01-01T00:00:00Z"
		}, wantErr: true, reported: true, wantDeadline: "2001-01-01T00:00:00Z"},
		{name: "not signed in", mutate: func(status map[string]any) {
			status["loggedIn"] = false
		}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(home, 0o700); err != nil {
				t.Fatal(err)
			}
			binary := filepath.Join(home, "claude")
			if !tc.noFile {
				if err := os.WriteFile(filepath.Join(home, ".credentials.json"), []byte("fictional login"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			status := map[string]any{
				"loggedIn": true, "authMethod": "claude.ai", "apiProvider": "firstParty",
				"subscriptionType": "fixture", "configDirectory": home,
			}
			if tc.mutate != nil {
				tc.mutate(status)
			}
			response, err := json.Marshal(status)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(home, "status.json"), response, 0o600); err != nil {
				t.Fatal(err)
			}
			const fixture = `#!/bin/sh
[ "$*" = 'auth status --json' ] || exit 2
[ "$CLAUDE_CONFIG_DIR" = "$PWD" ] || exit 3
[ -z "${CLAUDE_SECURESTORAGE_CONFIG_DIR+x}${ANTHROPIC_API_KEY+x}" ] || exit 4
exec /bin/cat status.json
`
			if err := os.WriteFile(binary, []byte(fixture), 0o700); err != nil {
				t.Fatal(err)
			}
			env := adapter.Env{Home: home, Getenv: func(key string) string {
				if key == EnvSecureStorageDir || key == "ANTHROPIC_API_KEY" {
					return "excluded"
				}
				return ""
			}}
			date, err := CheckNativeConfigLogin(t.Context(), binary, env, home)
			if date.Reported != tc.reported || tc.wantDeadline == "" && !date.Latest.IsZero() || tc.wantDeadline != "" && date.Latest.Format(time.RFC3339) != tc.wantDeadline {
				t.Fatalf("official deadline = %v, error = %v", date, err)
			}
			if tc.name == "expired login" && !errors.Is(err, ErrNativeConfigLoginExpired) {
				t.Fatalf("expected expired login, got %v", err)
			}
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, want error %t", err, tc.wantErr)
			}
		})
	}
}

func TestObserveDefaultLoginDeadline(t *testing.T) {
	for _, tc := range []struct {
		name     string
		redirect bool
	}{
		{name: "ordinary user settings"},
		{name: "reported config redirect", redirect: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			binary := filepath.Join(home, "claude")
			config := filepath.Join(home, ".claude")
			if tc.redirect {
				config = filepath.Join(home, "another-home")
			}
			want := time.Date(2026, time.December, 16, 21, 20, 0, 0, time.UTC)
			raw, err := json.Marshal(map[string]any{
				"loggedIn": true, "authMethod": "claude.ai", "apiProvider": "firstParty",
				"subscriptionType": "fixture", "configDirectory": config,
				"loginExpiresAt": want, "email": "you@example.com",
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(home, "status.json"), raw, 0o600); err != nil {
				t.Fatal(err)
			}
			const fixture = `#!/bin/sh
[ "$*" = 'auth status --json' ] || exit 2
[ "$PWD" != "$HOME" ] && [ "$PWD" != "$HOME/.claude" ] || exit 3
[ -z "${CLAUDE_CONFIG_DIR+x}${CLAUDE_SECURESTORAGE_CONFIG_DIR+x}${ANTHROPIC_API_KEY+x}" ] || exit 4
exec /bin/cat "$HOME/status.json"
`
			if err := os.WriteFile(binary, []byte(fixture), 0o700); err != nil {
				t.Fatal(err)
			}
			env := adapter.Env{GOOS: "darwin", Home: home, Getenv: func(key string) string {
				switch key {
				case "CLAUDE_CONFIG_DIR", EnvSecureStorageDir, "ANTHROPIC_API_KEY":
					return "excluded"
				}
				return ""
			}}
			result, err := ObserveDefaultLoginDeadline(t.Context(), binary, env)
			if tc.redirect {
				if err == nil || result.Reported {
					t.Fatalf("accepted the redirected store: %+v, %v", result, err)
				}
			} else if err != nil || !result.Reported || !result.Latest.Equal(want) {
				t.Fatalf("did not report the official estimate: %+v, %v", result, err)
			}
		})
	}
}

func TestStageNativeConfigLogin(t *testing.T) {
	for _, tc := range []struct {
		name, loginMode  string
		preexistingFile  bool
		preexistingItem  bool
		writerStillAlive bool
		statusRunning    bool
		wantOpen         bool
		wantCleanup      bool
		wantErr          error
	}{
		{name: "native item", loginMode: "keychain", wantOpen: true, wantCleanup: true},
		{name: "private file fallback", loginMode: "file", wantOpen: true, wantCleanup: true},
		{name: "both backends populated", loginMode: "dual", wantOpen: true, wantCleanup: true, wantErr: errBrowserLogin},
		{name: "no selected credential", loginMode: "absent", wantOpen: true, wantCleanup: true, wantErr: errBrowserLogin},
		{name: "existing directory contents", preexistingFile: true, wantErr: errBrowserLogin},
		{name: "existing keychain item", preexistingItem: true, wantErr: errBrowserLogin},
		{name: "incomplete identity", loginMode: "partial", wantOpen: true, wantCleanup: true, wantErr: errBrowserLogin},
		{name: "writer not stopped", writerStillAlive: true, wantCleanup: true, wantErr: ErrBrowserLoginCleanup},
		{name: "status client still running", loginMode: "keychain", statusRunning: true, wantOpen: true, wantCleanup: true, wantErr: ErrBrowserLoginCleanup},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("TMPDIR", root)
			home := filepath.Join(root, "candidate")
			if err := os.Mkdir(home, 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.preexistingFile {
				if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte("{}"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			binary := filepath.Join(root, "claude")
			fixture := `#!/bin/sh
[ "$HOME" = "${CLAUDE_CONFIG_DIR%/*}" ] || exit 2
[ "$XDG_CONFIG_HOME" = "$PWD/xdg-config" ] || exit 3
[ "$PATH" = "/usr/bin:/bin" ] || exit 4
[ "$USER" = "main" ] || exit 5
[ -z "${CLAUDE_SECURESTORAGE_CONFIG_DIR+x}${CLAUDE_CODE_CUSTOM_OAUTH_URL+x}${ANTHROPIC_API_KEY+x}" ] || exit 6
case "$*" in
    --version) printf '%s\n' '2.1.339 (Claude Code)' ;;
    "auth login --claudeai")
        umask 077
        case '` + tc.loginMode + `' in
            file|dual) printf '%s' '{"claudeAiOauth":{"accessToken":"fixture"}}' > "$CLAUDE_CONFIG_DIR/.credentials.json" ;;
        esac
        case '` + tc.loginMode + `' in
            partial) identity='"emailAddress":"you@example.com","accountUuid":"fixture-account"' ;;
            *) identity='"emailAddress":"you@example.com","accountUuid":"fixture-account","organizationUuid":"fixture-org"' ;;
        esac
        printf '{"oauthAccount":{%s}}' "$identity" > "$CLAUDE_CONFIG_DIR/.claude.json"
        "$BROWSER" '` + fixtureBrowserAuthorize + `'
        ;;
    "auth status --json")
        printf '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"fixture","configDirectory":"%s"}\n' "$CLAUDE_CONFIG_DIR"
        ;;
    *) exit 7 ;;
esac
`
			if err := os.WriteFile(binary, []byte(fixture), 0o700); err != nil {
				t.Fatal(err)
			}
			env := adapter.Env{GOOS: "darwin", Home: root, Username: "main", Getenv: func(key string) string {
				switch key {
				case EnvSecureStorageDir, EnvCustomOAuthURL, "CLAUDE_CONFIG_DIR", "ANTHROPIC_API_KEY":
					return "excluded"
				default:
					return ""
				}
			}}
			fake := &runnertest.Fake{Code: 44, Stderr: keychain.NotFoundMarker}
			if tc.preexistingItem {
				fake.Code, fake.Stderr = 0, ""
			}
			if tc.writerStillAlive {
				orig := runner.RunOwnedStdioGroup
				t.Cleanup(func() { runner.RunOwnedStdioGroup = orig })
				runner.RunOwnedStdioGroup = func(ctx context.Context, binary, dir string, env, args []string, exchange func(io.WriteCloser, io.Reader) error) error {
					if slices.Equal(args, []string{"auth", "login", "--claudeai"}) {
						return runner.ErrOwnedGroupStillRunning
					}
					return orig(ctx, binary, dir, env, args, exchange)
				}
			}
			if tc.statusRunning {
				statusClientKeepsRunning(t)
			}
			sum := sha256.Sum256([]byte(home))
			service := fmt.Sprintf("Claude Code-credentials-%x", sum[:4])
			checkArgs := func(verb string) {
				t.Helper()
				if fake.Name != "/usr/bin/security" || !slices.Equal(fake.Args, []string{verb, "-s", service, "-a", "main"}) {
					t.Errorf("keychain probe was not scoped to the candidate: %s %v", fake.Name, fake.Args)
				}
			}
			originalRun := runner.RunWithEnv
			t.Cleanup(func() { runner.RunWithEnv = originalRun })
			runner.RunWithEnv = func(ctx context.Context, req runner.Request) (string, string, int) {
				childEnv, cmd, args := req.Env, req.Name, req.Args
				if !slices.Contains(childEnv, "HOME="+root) || !slices.Contains(childEnv, "USER=main") {
					t.Fatal("Keychain did not receive the same HOME and user as the provider")
				}
				res := fake.Run(ctx, runner.Command(runner.SystemDir, cmd, args...))
				return res.Stdout, res.Stderr, res.Code
			}
			runner.With(fake, func() {
				opened := false
				identity, cleanup, err := StageNativeConfigLogin(t.Context(), binary, env, home, func(_ context.Context, url string) error {
					opened = true
					if url != fixtureBrowserAuthorize {
						t.Error("unexpected browser URL")
					}
					checkArgs("find-generic-password")
					if tc.loginMode != "file" && tc.loginMode != "absent" {
						fake.Code, fake.Stderr = 0, ""
					}
					return nil
				})
				if opened != tc.wantOpen || (cleanup != nil) != tc.wantCleanup || !errors.Is(err, tc.wantErr) {
					t.Fatalf("opened = %t, cleanup = %t, err = %v", opened, cleanup != nil, err)
				}
				if tc.wantErr == nil && (identity.Email != "you@example.com" || identity.WorkspaceDigest == "") {
					t.Fatal("verified identity evidence was missing")
				}
				if tc.wantErr != nil && identity != (BrowserLoginIdentity{}) {
					t.Fatal("refusal returned identity")
				}
				if tc.preexistingFile {
					if fake.Name != "" {
						t.Fatalf("an occupied directory reached Keychain: %s", fake.Name)
					}
					return
				}
				checkArgs("find-generic-password")
				if cleanup == nil {
					return
				}
				if tc.writerStillAlive || tc.statusRunning {
					if err := cleanup(t.Context()); !errors.Is(err, ErrBrowserLoginCleanup) {
						t.Fatalf("cleanup after unconfirmed writer termination: %v", err)
					}
					checkArgs("find-generic-password")
					// The client may still write both directories.
					work, err := filepath.Glob(filepath.Join(root, "kae-claude-native-browser-*"))
					if _, homeErr := os.Stat(home); err != nil || len(work) != 1 || homeErr != nil {
						t.Fatalf("a running client's directories were removed: %v, %v", work, homeErr)
					}
					return
				}
				if err := cleanup(t.Context()); err != nil {
					t.Fatal(err)
				}
				checkArgs("delete-generic-password")
				if _, err := os.Stat(home); err != nil {
					t.Fatal("cleanup did not leave the candidate directory for the caller:", err)
				}
			})
		})
	}
}

// The removal addresses one item: that of the directory, for the Claude user, in the
// login Keychain the caller names. It proves that the item is gone.
func TestRemoveNativeConfigLogin(t *testing.T) {
	const loginKeychain = "/fixture/login.keychain-db"
	home := filepath.Join(t.TempDir(), "store")
	sum := sha256.Sum256([]byte(home))
	item := []string{"-s", fmt.Sprintf("Claude Code-credentials-%x", sum[:4]), "-a", "main"}
	find := append([]string{"find-generic-password"}, item...)
	remove := append(append([]string{"delete-generic-password"}, item...), loginKeychain)
	for _, tc := range []struct {
		name           string
		present, stays bool
		elsewhere      bool
		want           [][]string
		wantErr        bool
	}{
		{name: "present", present: true, want: [][]string{remove, find}},
		{name: "already gone", want: [][]string{find}},
		{name: "still there after the removal", present: true, stays: true, want: [][]string{remove}, wantErr: true},
		{name: "only in another Keychain", elsewhere: true, want: [][]string{find}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lookup, run := hasLoginKeychainItem, runner.RunWithEnv
			t.Cleanup(func() { hasLoginKeychainItem, runner.RunWithEnv = lookup, run })
			present := tc.present
			hasLoginKeychainItem = func(path, service, account string) (bool, error) {
				if path != loginKeychain || service != item[1] || account != item[3] {
					t.Errorf("looked up %s for %s in %s", service, account, path)
				}
				return present, nil
			}
			var got [][]string
			runner.RunWithEnv = func(_ context.Context, req runner.Request) (string, string, int) {
				if req.Name != "/usr/bin/security" || req.Dir != runner.SystemDir {
					t.Errorf("unexpected command %s in %s", req.Name, req.Dir)
				}
				got = append(got, req.Args)
				if req.Args[0] == "delete-generic-password" {
					present = tc.stays
					return "", "", 0
				}
				if tc.elsewhere {
					return "", "", 0
				}
				return "", keychain.NotFoundMarker, 44
			}
			env := adapter.Env{GOOS: "darwin", Home: t.TempDir(), Username: "main", Getenv: func(string) string { return "" }}
			if err := RemoveNativeConfigLogin(t.Context(), env, home, loginKeychain); (err != nil) != tc.wantErr {
				t.Fatalf("err = %v", err)
			}
			if !slices.EqualFunc(got, tc.want, slices.Equal) {
				t.Fatalf("security ran with %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNativeConfigCredentialOwner(t *testing.T) {
	const config = `{"oauthAccount":{"emailAddress":"you@example.com","accountUuid":"user","organizationUuid":"org"}}`
	item := func(user, organization string) []byte {
		return fmt.Appendf(nil, `{"claudeAiOauth":{"accessToken":"a","refreshToken":"r","expiresAt":1,"scopes":["user:inference"],"accountUuid":%q,"organizationUuid":%q}}`, user, organization)
	}
	for _, tc := range []struct {
		name       string
		config     string
		credential []byte
		expected   string
		want       adapter.OwnerVerdict
	}{
		{name: "same user and organization", config: config, credential: item("user", "org"), want: adapter.OwnerSame},
		{name: "another organization", config: config, credential: item("user", "other"), want: adapter.OwnerDifferent},
		{name: "another user", config: config, credential: item("other", "org"), want: adapter.OwnerDifferent},
		{name: "item without identifiers", config: config, credential: []byte(`{"claudeAiOauth":{"accessToken":"a","scopes":["user:inference"]}}`), want: adapter.OwnerUnknown},
		{name: "malformed item", config: config, credential: []byte(`{"claudeAiOauth":`), want: adapter.OwnerUnknown},
		{name: "ill-typed identifier", config: config, credential: []byte(`{"claudeAiOauth":{"accessToken":"a","scopes":["user:inference"],"accountUuid":1,"organizationUuid":"org"}}`), want: adapter.OwnerUnknown},
		{name: "configuration names another workspace", config: config, credential: item("user", "org"), expected: "other-digest", want: adapter.OwnerDifferent},
		{name: "configuration without organization", config: `{"oauthAccount":{"emailAddress":"you@example.com","accountUuid":"user"}}`, credential: item("user", "org"), want: adapter.OwnerUnknown},
		{name: "no configuration", credential: item("user", "org"), want: adapter.OwnerUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			if tc.config != "" {
				if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(tc.config), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			expected := tc.expected
			if expected == "" {
				expected = OAuthIdentityDigest([]byte(`{"emailAddress":"you@example.com","accountUuid":"user","organizationUuid":"org"}`))
			}
			if got := NativeConfigCredentialOwner(home, expected, tc.credential); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// Copies of one login carry one refresh token, whichever shape holds them; a payload
// without a readable token is no evidence of a shared login.
func TestSameRefreshToken(t *testing.T) {
	inner := `{"accessToken":"a","refreshToken":"rt-one","expiresAt":1}`
	for _, tc := range []struct {
		name string
		a, b string
		want bool
	}{
		{"one login, store and snapshot shapes", `{"claudeAiOauth":` + inner + `}`, inner, true},
		{"another login", inner, `{"refreshToken":"rt-two"}`, false},
		{"no token on either side", `{"accessToken":"a"}`, `{"accessToken":"a"}`, false},
		{"not JSON", "x", "x", false},
	} {
		if got := SameRefreshToken([]byte(tc.a), []byte(tc.b)); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
