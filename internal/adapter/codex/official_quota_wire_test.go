package codex

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
)

// The replies the managed refresh fake answers with;
// TestAppServerFixturesMatchSchema validates each against the App Server schema.
const (
	// account/read
	managedPrincipal        = `{"account":{"type":"chatgpt"},"userId":"fixture-user","workspaceRouting":{"chatgptAccountId":"fixture-workspace","backendOrigin":"https://chatgpt.com"}}`
	managedSignedOutAccount = `{"account":null,"requiresOpenaiAuth":true}`
	// accountSession/list
	managedSignedOutSessions = `{"activeSessionId":null,"sessions":[]}`
)

// managedSession is an accountSession/list reply naming one active session.
func managedSession(owner, user, workspace string) string {
	return fmt.Sprintf(`{"activeSessionId":%q,"sessions":[{"sessionId":%q,"isActive":true,"userId":%q,"selectedWorkspaceAccountId":%q}]}`,
		owner, owner, user, workspace)
}

func TestManagedCodexRefreshRecordsBeforeRequest(t *testing.T) {
	const user, workspace, grant = "fixture-user", "fixture-workspace", "managed"
	claims := ownerClaims{user: user, workspace: workspace}
	bearer := makeJWT(`{"exp":1800000000,"https://api.openai.com/auth":{"chatgpt_user_id":"fixture-user","chatgpt_account_id":"fixture-workspace"}}`)
	stored := fmt.Appendf(nil, `{"auth_mode":"chatgpt","tokens":{"id_token":%q,"access_token":%q,"account_id":%q,"login_owner_id":%q}}`, claims.jwt(), bearer, workspace, grant)
	session := func(owner, user, workspace string) jsontext.Value {
		return jsontext.Value(managedSession(owner, user, workspace))
	}
	active := session(grant, user, workspace)
	signedOut := jsontext.Value(managedSignedOutSessions)
	signedOutAccount := jsontext.Value(managedSignedOutAccount)
	for _, tc := range []struct {
		name                   string
		initial, before, after jsontext.Value
		account                jsontext.Value
		beginFails, revoked    bool
		want                   []int
		wantOK                 bool
		signIn                 managedRefreshSignIn
	}{
		{name: "different active login", initial: session("other", user, workspace), want: []int{1, 7}},
		{name: "different user in the same organization", initial: session(grant, "other-user", workspace), want: []int{1, 7}},
		{name: "different organization", initial: session(grant, user, "other-workspace"), want: []int{1, 7}},
		{name: "owner without identity", initial: jsontext.Value(`{"activeSessionId":"managed","sessions":[]}`), want: []int{1, 7}},
		{name: "owner changed during account read", before: session("other", user, workspace), want: []int{1, 7, 2, 3}},
		{name: "signed out confirmed", initial: signedOut, account: signedOutAccount, want: []int{1, 7, 2}, wantOK: true, signIn: managedSignInBeforeRefresh},
		{name: "signed out during account read", before: signedOut, account: signedOutAccount, want: []int{1, 7, 2, 3}, wantOK: true, signIn: managedSignInBeforeRefresh},
		{name: "signed out contradicts cached account", account: signedOutAccount, want: []int{1, 7, 2, 3}},
		{name: "record failure", beginFails: true, want: []int{1, 7, 2, 3, 0}},
		{name: "authorization changed during recording", revoked: true, want: []int{1, 7, 2, 3, 0}},
		{name: "changed cached owner after refresh", after: session(grant, "other-user", workspace), want: []int{1, 7, 2, 3, 0, 4, 5}},
		{name: "recorded", after: active, want: []int{1, 7, 2, 3, 0, 4, 5}, wantOK: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []int
			call := func(id int, _ ...string) (jsontext.Value, error) {
				got = append(got, id)
				switch id {
				case 2:
					if tc.account != nil {
						return tc.account, nil
					}
					return jsontext.Value(managedPrincipal), nil
				case 4:
					return jsontext.Value(managedPrincipal), nil
				case 7:
					if tc.initial != nil {
						return tc.initial, nil
					}
					return active, nil
				case 3:
					if tc.before != nil {
						return tc.before, nil
					}
					return active, nil
				case 5:
					return tc.after, nil
				default:
					return jsontext.Value(`{}`), nil
				}
			}
			authorized := true
			signIn, err := exchangeManagedCodexRefresh(t.Context(), call, false, stored,
				func(OfficialQuotaPrincipal) bool { return authorized }, nil, func(context.Context) bool {
					got = append(got, 0)
					authorized = !tc.revoked
					return !tc.beginFails
				})
			if !slices.Equal(got, tc.want) || (err == nil) != tc.wantOK || signIn != tc.signIn {
				t.Fatalf("exchange steps = %v, error = %v, sign-in = %v; want steps %v and sign-in %v", got, err, signIn, tc.want, tc.signIn)
			}
		})
	}
}

// The replies officialQuotaFixture prints, by method.
const (
	quotaInitializeResult = `{}`
	// account/read, before and after the quota read. quotaExtraResult is a
	// failure-path fixture: a second reply to the last read, which the exchange
	// refuses.
	quotaTrialAccount    = `{"account":{"type":"chatgpt"},"userId":"trial-user","workspaceRouting":{"chatgptAccountId":"trial-workspace","backendOrigin":"https://chatgpt.com"}}`
	quotaSwitchedAccount = `{"account":{"type":"chatgpt"},"userId":"other-user","workspaceRouting":{"chatgptAccountId":"trial-workspace","backendOrigin":"https://chatgpt.com"}}`
	quotaExtraResult     = `{"fixture":"PRIVATE"}`
	// quotaUpdatedNotice is a notification the exchange skips unread.
	quotaUpdatedNotice = `{"method":"account/updated","params":{"type":"chatgpt"},"metadata":{"source":"fixture"}}`
	// account/rateLimits/read
	quotaTrialLimits = `{"accountId":"trial-workspace","rateLimits":{"primary":{"usedPercent":47,"windowDurationMins":300,"resetsAt":1800000000}}}`
	quotaTrialDenied = `{"ordinaryUsageAllowed":false,"accountId":"trial-workspace","rateLimits":{"primary":{"usedPercent":47,"windowDurationMins":300,"resetsAt":1800000000}}}`
)

// savesOnceReleased waits for the file release, which stands for the provider's
// answer, and exits without saving if the server's input ends first.
const savesOnceReleased = `
    exec 3<&0
    { /bin/cat <&3; : > input-ended; } >/dev/null &
    while [ ! -e release ]; do
        [ ! -e input-ended ] || exit 83
        /bin/sleep 0.02
    done
`

// officialQuotaFixture prints every reply through the reply helpers
// (app_server_schema_test.go).
var officialQuotaFixture = `#!/bin/sh
[ "$#" -eq 7 ] &&
[ "$1" = app-server ] && [ "$2" = --listen ] && [ "$3" = stdio:// ] &&
[ "$4" = -c ] && [ "$5" = 'chatgpt_base_url="https://chatgpt.com/backend-api/"' ] &&
[ "$6" = -c ] && [ "$7" = analytics.enabled=false ] &&
[ "${KAE_AMBIENT_TEST-unset}" = unset ] && [ . -ef "$HOME" ] &&
[ . -ef "$XDG_CONFIG_HOME" ] || exit 81
printf '%s\n' "$$" > pid
expect() {
    IFS= read -r request && [ "$request" = "$2" ] || exit 82
    printf '%s\n' "$1" >> requests
}
expect initialize '{"id":1,"method":"initialize","params":{"clientInfo":{"name":"kagikae_quota_probe","version":"0.1.0"}}}'
` + replyLine(`"id":1`, "initialize_result", quotaInitializeResult) + `
expect initialized '{"method":"initialized"}'
expect before '{"id":2,"method":"account/read","params":{"refreshToken":false}}'
` + unvalidatedLine(quotaUpdatedNotice) + `
` + replyLine(`"jsonrpc":"2.0","id":2`, "account_read_result", quotaTrialAccount) + `
expect quota '{"id":3,"method":"account/rateLimits/read"}'
if [ "$KAE_FIXTURE_MODE" = stall ]; then
` + savesOnceReleased + `
    printf '%s\n' saved >> requests
    exit 0
fi
case "$KAE_FIXTURE_MODE" in
denied*) ` + replyLine(`"id":3`, "rate_limits_read_result", quotaTrialDenied) + ` ;;
*) ` + replyLine(`"id":3`, "rate_limits_read_result", quotaTrialLimits) + ` ;;
esac
expect after '{"id":4,"method":"account/read","params":{"refreshToken":false}}'
if [ "$KAE_FIXTURE_MODE" = denied-switched ]; then
    ` + replyLine(`"id":4`, "account_read_result", quotaSwitchedAccount) + `
else
    ` + replyLine(`"id":4`, "account_read_result", quotaTrialAccount) + `
fi
if [ "$KAE_FIXTURE_MODE" = duplicate ]; then
    ` + unvalidatedLine(`{"id":4,"result":`+quotaExtraResult+`}`) + `
fi
printf '%s\n' 'PRIVATE' >&2
if IFS= read -r request; then
    exit 84
fi
printf '%s\n' eof >> requests
`

func TestOfficialCodexQuotaOwnedProcess(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(binary, []byte(officialQuotaFixture), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAE_AMBIENT_TEST", "present")
	for _, tc := range []struct {
		name, mode, requests string
		authorizes, succeeds bool
		ordinary             OrdinaryUsage
	}{
		{"success", "", "initialize\ninitialized\nbefore\nquota\nafter\neof\n", true, true, OrdinaryUsageUnknown},
		{"verified denial", "denied", "initialize\ninitialized\nbefore\nquota\nafter\neof\n", true, true, OrdinaryUsageDenied},
		{"denial with changed account", "denied-switched", "initialize\ninitialized\nbefore\nquota\nafter\n", true, false, OrdinaryUsageUnknown},
		{"authorization rejected", "", "initialize\ninitialized\nbefore\n", false, false, OrdinaryUsageUnknown},
		{"duplicate final reply", "duplicate", "initialize\ninitialized\nbefore\nquota\nafter\n", true, false, OrdinaryUsageUnknown},
		{"renewal outlasts the read", "stall", "initialize\ninitialized\nbefore\nquota\nsaved\n", true, false, OrdinaryUsageUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workdir := t.TempDir()
			timeout := 3 * time.Second
			if tc.mode == "stall" {
				timeout = 500 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(t.Context(), timeout)
			defer cancel()
			if tc.mode == "stall" {
				// The provider answers after kae has given up, with time for a
				// closed input to reach the server first.
				context.AfterFunc(ctx, func() {
					time.Sleep(300 * time.Millisecond)
					_ = os.WriteFile(filepath.Join(workdir, "release"), nil, 0o600)
				})
			}
			env := []string{"HOME=" + workdir, "XDG_CONFIG_HOME=" + workdir, "KAE_FIXTURE_MODE=" + tc.mode}
			calls := 0
			result, err := ReadOfficialCodexQuota(ctx, binary, workdir, env, nil, func(before OfficialQuotaPrincipal) bool {
				calls++
				user, _ := adapter.NewResidentAccount("trial-user")
				workspace, _ := adapter.NewResidentAccount("trial-workspace")
				if !before.User.Same(user) || !before.Workspace.Same(workspace) {
					t.Error("authorization did not receive the first account")
				}
				return tc.authorizes
			})
			if calls != 1 {
				t.Errorf("authorization ran %d times", calls)
			}
			if tc.succeeds {
				if err != nil || len(result.Windows) != 1 || result.Windows[0].UsedPercent != 47 || result.OrdinaryUsage != tc.ordinary {
					t.Fatalf("the complete owned exchange returned %+v, %v", result, err)
				}
			} else if err != errOfficialCodexQuota || result.Windows != nil || result.OrdinaryUsage != OrdinaryUsageUnknown {
				t.Fatal("the failed exchange exposed a result or diagnostic")
			}
			data, err := os.ReadFile(filepath.Join(workdir, "requests"))
			if err != nil {
				t.Fatal("fixture ran no requests", err)
			}
			// The final refusal can race the fixture observing the input close.
			lateEOF := (tc.mode == "duplicate" || tc.mode == "denied-switched") && string(data) == tc.requests+"eof\n"
			if string(data) != tc.requests && !lateEOF {
				t.Fatalf("requests %q, want %q", data, tc.requests)
			}
			data, err = os.ReadFile(filepath.Join(workdir, "pid"))
			if err != nil {
				t.Fatal("fixture PID not recorded", err)
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil {
				t.Fatal(err)
			}
			if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
				t.Fatal("the owned child was not reaped", err)
			}
		})
	}
}

func TestOfficialCodexQuotaWireRejectsAmbiguityAndExcess(t *testing.T) {
	notice := `{"method":"note","params":"` + strings.Repeat("x", officialCodexQuotaFrameLimit/2) + "\"}\n"
	for _, tc := range []struct {
		name, frame string
	}{
		{"duplicate id", "{\"id\":1,\"id\":1,\"result\":{}}\n"},
		{"duplicate result", "{\"id\":1,\"result\":{},\"result\":{}}\n"},
		{"nested duplicate", "{\"id\":1,\"result\":{\"x\":1,\"x\":2}}\n"},
		{"alias id", "{\"ID\":1,\"result\":{}}\n"},
		{"aliased notification id", "{\"method\":\"note\",\"ID\":1}\n{\"id\":1,\"result\":{}}\n"},
		{"aliased notification result", "{\"method\":\"note\",\"Result\":{}}\n{\"id\":1,\"result\":{}}\n"},
		{"unknown reply key", "{\"id\":1,\"result\":{},\"metadata\":{}}\n"},
		{"wrong id", "{\"id\":2,\"result\":{}}\n"},
		{"string id", "{\"id\":\"1\",\"result\":{}}\n"},
		{"fractional id", "{\"id\":1.0,\"result\":{}}\n"},
		{"invalid result", "{\"id\":1,\"result\":null}\n"},
		{"rpc failure", "{\"id\":1,\"error\":{\"message\":\"PRIVATE\"}}\n"},
		{"mixed success and error", "{\"id\":1,\"result\":{},\"error\":null}\n"},
		{"server request", "{\"id\":1,\"method\":\"account/login/start\"}\n"},
		{"malformed json", "{\"id\":1,\"result\":{}} {}\n"},
		{"incomplete frame", `{"id":1,"result":{}}`},
		{"frame too large", strings.Repeat(" ", officialCodexQuotaFrameLimit+1) + "\n"},
		{"total too large", strings.Repeat(notice, 4) + "{\"id\":1,\"result\":{}}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget := &io.LimitedReader{R: strings.NewReader(tc.frame), N: officialCodexQuotaTotalLimit + 1}
			wire := officialQuotaWire{output: bufio.NewReaderSize(budget, officialCodexQuotaFrameLimit+1), budget: budget}
			if result, err := wire.receive("1"); err != errOfficialCodexQuota || result != nil {
				t.Fatal("invalid frame exposed a result or diagnostic")
			}
		})
	}
}
