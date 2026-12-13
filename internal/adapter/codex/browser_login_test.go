package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
)

// The replies browserLoginFixture prints, by method.
const (
	loginInitializeResult = `{}`
	// config/read
	loginConfigKeyring = `{"config":{"cli_auth_credentials_store":"keyring","chatgpt_base_url":"https://chatgpt.com/backend-api/"}}`
	loginConfigFile    = `{"config":{"cli_auth_credentials_store":"file","chatgpt_base_url":"https://chatgpt.com/backend-api/"}}`
	// account/read, before and after the login
	loginAccountOccupied    = `{"account":{"type":"chatgpt"}}`
	loginAccountEmpty       = `{"account":null,"workspaceRouting":null}`
	loginAccountNoWorkspace = `{"account":{"type":"chatgpt"},"userId":"fixture-user","workspaceRouting":null}`
	loginAccount            = `{"account":{"type":"chatgpt"},"userId":"fixture-user","workspaceRouting":{"chatgptAccountId":"fixture-workspace","backendOrigin":"https://chatgpt.com"}}`
	// account/login/start; loginDeviceCodeFormat is a printf format taking the
	// verification URL and the user code.
	loginDeviceCodeFormat = `{"type":"chatgptDeviceCode","loginId":"fixture-login","verificationUrl":"%s","userCode":"%s"}`
	loginStartForeignURL  = `{"type":"chatgpt","loginId":"fixture-login","authUrl":"https://example.com/private"}`
	loginStart            = `{"type":"chatgpt","loginId":"fixture-login","authUrl":"` + browserLoginFixtureURL + `"}`
	// account/login/completed params
	loginOtherSucceeded = `{"loginId":"other-login","success":true,"error":null}`
	loginFailed         = `{"loginId":"fixture-login","success":false,"error":"PRIVATE"}`
	loginOtherFailed    = `{"loginId":"other-login","success":false,"error":"PRIVATE"}`
	loginSucceeded      = `{"loginId":"fixture-login","success":true,"error":null}`
)

const browserLoginFixtureURL = "https://auth.openai.com/oauth/authorize?redirect_uri=http%3A%2F%2Flocalhost%3A1455%2Fauth%2Fcallback&state=fixture"

// browserLoginFixture prints every reply through the reply helpers
// (app_server_schema_test.go).
var browserLoginFixture = `#!/bin/sh
[ "$#" -eq 11 ] &&
[ "$1" = app-server ] && [ "$2" = --listen ] && [ "$3" = stdio:// ] &&
[ "$4" = -c ] && [ "$5" = 'chatgpt_base_url="https://chatgpt.com/backend-api/"' ] &&
[ "$6" = -c ] && [ "$7" = analytics.enabled=false ] &&
[ "$8" = -c ] && [ "$9" = 'cli_auth_credentials_store="file"' ] &&
[ "${10}" = -c ] && [ "${11}" = features.secret_auth_storage=false ] &&
[ . -ef "$HOME" ] && [ . -ef "$CODEX_HOME" ] &&
[ "${KAE_MODERN_AMBIENT_TEST-absent}" = absent ] || exit 81
expect() {
    IFS= read -r request && [ "$request" = "$1" ] || exit 82
}
expect '{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae_browser_login","version":"0.1.0"},"capabilities":{"experimentalApi":true}}}'
` + replyLine(`"id":1`, "initialize_result", loginInitializeResult) + `
expect '{"method":"initialized"}'
expect '{"id":2,"method":"config/read","params":{"includeLayers":false}}'
if [ "$KAE_FIXTURE_MODE" = managed-store ]; then
    ` + replyLine(`"id":2`, "config_read_result", loginConfigKeyring) + `
    if IFS= read -r request; then
        : > unexpected
    fi
    exit 0
fi
` + replyLine(`"id":2`, "config_read_result", loginConfigFile) + `
expect '{"id":3,"method":"account/read","params":{"refreshToken":false}}'
if [ "$KAE_FIXTURE_MODE" = occupied ]; then
    ` + replyLine(`"id":3`, "account_read_result", loginAccountOccupied) + `
    if IFS= read -r request; then
        : > unexpected
    fi
    exit 0
fi
` + replyLine(`"id":3`, "account_read_result", loginAccountEmpty) + `
if [ "$KAE_FIXTURE_LOGIN_TYPE" = device-code ]; then
    expect '{"id":4,"method":"account/login/start","params":{"type":"chatgptDeviceCode"}}'
    case "$KAE_FIXTURE_MODE" in
        rejected-url) address="https://auth.openai.com/codex/device?extra=bad" ;;
        *) address="https://auth.openai.com/codex/device" ;;
    esac
    case "$KAE_FIXTURE_MODE" in
        success-5) code='A2C4-12345' ;;
        escape-code) code='ABCD-1234\u001b[2J' ;;
        long-code) code='ABCD-123456' ;;
        *) code='ABCD-1234' ;;
    esac
    ` + formatReplyLine(`"id":4`, "login_start_result", loginDeviceCodeFormat, "https://auth.openai.com/codex/device", "ABCD-1234") + ` "$address" "$code"
else
    expect '{"id":4,"method":"account/login/start","params":{"type":"chatgpt"}}'
    if [ "$KAE_FIXTURE_MODE" = rejected-url ]; then
        ` + replyLine(`"id":4`, "login_start_result", loginStartForeignURL) + `
        exit 0
    fi
    ` + replyLine(`"id":4`, "login_start_result", loginStart) + `
fi
case "$KAE_FIXTURE_MODE" in
    wrong-id)
        ` + noticeLine("account/login/completed", "login_completed_params", loginOtherSucceeded) + `
        ` + noticeLine("account/login/completed", "login_completed_params", loginFailed) + `
        if IFS= read -r request; then
            : > unexpected
        fi
        exit 0
        ;;
    provider-failure)
        ` + noticeLine("account/login/completed", "login_completed_params", loginFailed) + `
        exit 0
        ;;
esac
` + noticeLine("account/login/completed", "login_completed_params", loginOtherFailed) + `
` + noticeLine("account/login/completed", "login_completed_params", loginSucceeded) + `
expect '{"id":5,"method":"account/read","params":{"refreshToken":false}}'
if [ "${KAE_FIXTURE_CHECK_WAIT-}" = yes ] && [ ! -f wait-finished ]; then
    : > early-readback
    exit 84
fi
if [ "$KAE_FIXTURE_MODE" = unknown-workspace ]; then
    ` + replyLine(`"id":5`, "account_read_result", loginAccountNoWorkspace) + `
else
    ` + replyLine(`"id":5`, "account_read_result", loginAccount) + `
fi
if IFS= read -r request; then
    : > unexpected
    exit 83
fi
`

func TestVerifyBrowserLogin(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(binary, []byte(browserLoginFixture), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAE_MODERN_AMBIENT_TEST", "present")
	for _, tc := range []struct {
		mode      string
		open      bool
		succeeds  bool
		cancelled bool
	}{
		{mode: "success", open: true, succeeds: true},
		{mode: "occupied"},
		{mode: "managed-store"},
		{mode: "busy-callback"},
		{mode: "rejected-url"},
		{mode: "wrong-id", open: true},
		{mode: "provider-failure", open: true},
		{mode: "unknown-workspace", open: true},
		{mode: "callback-races-cancellation", open: true, cancelled: true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			workdir := t.TempDir()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			env := []string{"HOME=" + workdir, "CODEX_HOME=" + workdir, "KAE_FIXTURE_MODE=" + tc.mode, "KAE_FIXTURE_CHECK_WAIT=yes"}
			ctx = adapter.WithBrowserLoginWaitFinished(ctx, func() {
				if err := os.WriteFile(filepath.Join(workdir, "wait-finished"), nil, 0o600); err != nil {
					t.Error(err)
				}
			})
			originalProbe := browserLoginCallbackAvailable
			t.Cleanup(func() { browserLoginCallbackAvailable = originalProbe })
			browserLoginCallbackAvailable = func(context.Context) bool { return tc.mode != "busy-callback" }
			openCount := 0
			principal, err := VerifyBrowserLogin(ctx, binary, workdir, env, func(_ context.Context, address string) error {
				openCount++
				if address != browserLoginFixtureURL {
					t.Error("the browser opener did not receive the original URL")
				}
				if tc.cancelled {
					cancel()
				}
				return nil
			})
			if openCount > 1 || (openCount == 1) != tc.open {
				t.Errorf("browser opened %d times", openCount)
			}
			if tc.succeeds {
				user, _ := adapter.NewResidentAccount("fixture-user")
				workspace, _ := adapter.NewResidentAccount("fixture-workspace")
				if err != nil || !principal.User.Same(user) || !principal.Workspace.Same(workspace) {
					t.Fatal("the complete owned login did not establish the principal")
				}
			} else if err != errBrowserLogin || principal != (OfficialQuotaPrincipal{}) {
				t.Fatalf("failed browser login returned a principal or an unsafe error")
			}
			if _, err := os.Stat(filepath.Join(workdir, "unexpected")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("the App Server received a request after a refusal")
			}
			if _, err := os.Stat(filepath.Join(workdir, "early-readback")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("the account read began before the browser wait ended")
			}
		})
	}
}

func TestVerifyDeviceCodeLogin(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(binary, []byte(browserLoginFixture), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode     string
		code     string
		succeeds bool
	}{
		{mode: "success", code: "ABCD-1234", succeeds: true},
		{mode: "success-5", code: "A2C4-12345", succeeds: true},
		{mode: "rejected-url"},
		{mode: "escape-code"},
		{mode: "long-code"},
		{mode: "occupied"},
		{mode: "managed-store"},
		{mode: "wrong-id", code: "ABCD-1234"},
		{mode: "unknown-workspace", code: "ABCD-1234"},
		{mode: "cancelled", code: "ABCD-1234"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			probe := browserLoginCallbackAvailable
			t.Cleanup(func() { browserLoginCallbackAvailable = probe })
			browserLoginCallbackAvailable = func(context.Context) bool {
				t.Error("device login tried to reserve the local callback port")
				return false
			}
			workdir := t.TempDir()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			env := []string{"HOME=" + workdir, "CODEX_HOME=" + workdir, "KAE_FIXTURE_MODE=" + tc.mode, "KAE_FIXTURE_LOGIN_TYPE=device-code"}
			openCount := 0
			principal, err := VerifyDeviceCodeLogin(ctx, binary, workdir, env, func(_ context.Context, address, code string) error {
				openCount++
				if address != "https://auth.openai.com/codex/device" || code != tc.code {
					t.Error("unexpected device challenge")
				}
				if tc.mode == "cancelled" {
					cancel()
				}
				return nil
			})
			if openCount > 1 || (openCount == 1) != (tc.code != "") {
				t.Errorf("device challenge presented %d times", openCount)
			}
			if tc.succeeds {
				user, _ := adapter.NewResidentAccount("fixture-user")
				workspace, _ := adapter.NewResidentAccount("fixture-workspace")
				if err != nil || !principal.User.Same(user) || !principal.Workspace.Same(workspace) {
					t.Fatal("the completed device login did not establish the principal")
				}
			} else if err != errDeviceCodeLogin || principal != (OfficialQuotaPrincipal{}) {
				t.Fatal("failed device login returned a principal or an unsafe error")
			}
			if _, err := os.Stat(filepath.Join(workdir, "unexpected")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("the App Server received a request after a refusal")
			}
		})
	}
}

func TestBrowserLoginURL(t *testing.T) {
	for _, tc := range []struct {
		name string
		url  string
		want bool
	}{
		{"observed authorization host", browserLoginFixtureURL, true},
		{"documented authorization host", "https://chatgpt.com/oauth/authorize?redirect_uri=http%3A%2F%2F127.0.0.1%3A1455%2Fauth%2Fcallback", true},
		{"alternate scheme", "http://auth.openai.com/oauth/authorize?redirect_uri=http%3A%2F%2Flocalhost%3A1455%2Fauth%2Fcallback", false},
		{"alternate host", "https://auth.openai.com.example/oauth/authorize?redirect_uri=http%3A%2F%2Flocalhost%3A1455%2Fauth%2Fcallback", false},
		{"alternate path", "https://auth.openai.com/redirect?redirect_uri=http%3A%2F%2Flocalhost%3A1455%2Fauth%2Fcallback", false},
		{"remote callback", "https://auth.openai.com/oauth/authorize?redirect_uri=http%3A%2F%2Fexample.com%3A1455%2Fauth%2Fcallback", false},
		{"duplicate callback", browserLoginFixtureURL + "&redirect_uri=http%3A%2F%2Fexample.com%3A1455%2Fauth%2Fcallback", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := validBrowserLoginURL(tc.url); got != tc.want {
				t.Errorf("approved = %v, want %v", got, tc.want)
			}
		})
	}
}
