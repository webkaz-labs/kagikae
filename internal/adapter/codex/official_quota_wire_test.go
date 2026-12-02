package codex

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"errors"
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

func TestManagedCodexRefreshRecordsBeforeRequest(t *testing.T) {
	const principal = `{"account":{"type":"chatgpt"},"userId":"fixture-user","workspaceRouting":{"chatgptAccountId":"fixture-workspace","backendOrigin":"https://chatgpt.com"}}`
	const stored = `{"tokens":{"login_owner_id":"managed"}}`
	for _, tc := range []struct {
		name, active    string
		record, revoked bool
		want            []int
	}{
		{"different active login", "other", true, false, []int{1, 2, 3}},
		{"record failure", "managed", false, false, []int{1, 2, 3, 0}},
		{"authorization changed during recording", "managed", true, true, []int{1, 2, 3, 0}},
		{"recorded", "managed", true, false, []int{1, 2, 3, 0, 4, 5}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []int
			call := func(id int, _ ...string) (jsontext.Value, error) {
				got = append(got, id)
				switch id {
				case 2, 4:
					return jsontext.Value(principal), nil
				case 3, 5:
					return jsontext.Value(`{"activeSessionId":"` + tc.active + `"}`), nil
				default:
					return jsontext.Value(`{}`), nil
				}
			}
			authorized := true
			_, err := exchangeManagedCodexRefresh(t.Context(), call, false, []byte(stored),
				func(OfficialQuotaPrincipal) bool { return authorized }, nil, func(context.Context) bool {
					got = append(got, 0)
					authorized = !tc.revoked
					return tc.record
				})
			if !slices.Equal(got, tc.want) || (err == nil) != (tc.active == "managed" && tc.record && !tc.revoked) {
				t.Fatalf("exchange steps = %v, error = %v, want steps %v", got, err, tc.want)
			}
		})
	}
}

const officialQuotaFixture = `#!/bin/sh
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
printf '%s\n' '{"id":1,"result":{}}'
expect initialized '{"method":"initialized"}'
expect before '{"id":2,"method":"account/read","params":{"refreshToken":false}}'
printf '%s\n' '{"method":"account/updated","params":{"type":"chatgpt"},"metadata":{"source":"fixture"}}'
printf '%s\n' '{"jsonrpc":"2.0","id":2,"result":{"account":{"type":"chatgpt"},"userId":"trial-user","workspaceRouting":{"chatgptAccountId":"trial-workspace","backendOrigin":"https://chatgpt.com"}}}'
expect quota '{"id":3,"method":"account/rateLimits/read"}'
if [ "$KAE_FIXTURE_MODE" = stall ]; then
    IFS= read -r request
    exit 83
fi
printf '%s\n' '{"id":3,"result":{"accountId":"trial-workspace","rateLimits":{"primary":{"usedPercent":47,"windowDurationMins":300,"resetsAt":1800000000}}}}'
expect after '{"id":4,"method":"account/read","params":{"refreshToken":false}}'
printf '%s\n' '{"id":4,"result":{"account":{"type":"chatgpt"},"userId":"trial-user","workspaceRouting":{"chatgptAccountId":"trial-workspace","backendOrigin":"https://chatgpt.com"}}}'
if [ "$KAE_FIXTURE_MODE" = duplicate ]; then
    printf '%s\n' '{"id":4,"result":{"fixture":"PRIVATE"}}'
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
	}{
		{"success", "", "initialize\ninitialized\nbefore\nquota\nafter\neof\n", true, true},
		{"authorization rejected", "", "initialize\ninitialized\nbefore\n", false, false},
		{"duplicate final reply", "duplicate", "initialize\ninitialized\nbefore\nquota\nafter\n", true, false},
		{"stalled quota response", "stall", "initialize\ninitialized\nbefore\nquota\n", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workdir := t.TempDir()
			timeout := 3 * time.Second
			if tc.mode == "stall" {
				timeout = 500 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(t.Context(), timeout)
			defer cancel()
			env := []string{"HOME=" + workdir, "XDG_CONFIG_HOME=" + workdir, "KAE_FIXTURE_MODE=" + tc.mode}
			calls := 0
			result, err := ReadOfficialCodexQuota(ctx, binary, workdir, env, func(before OfficialQuotaPrincipal) bool {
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
				if err != nil || len(result) != 1 || result[0].UsedPercent != 47 {
					t.Fatal("the complete owned exchange failed")
				}
			} else if err != errOfficialCodexQuota || result != nil {
				t.Fatal("the failed exchange exposed a result or diagnostic")
			}
			data, err := os.ReadFile(filepath.Join(workdir, "requests"))
			if err != nil {
				t.Fatal("fixture ran no requests", err)
			}
			// On malformed output the child may exit before cancellation reaches it.
			if string(data) != tc.requests && (tc.mode != "duplicate" || string(data) != tc.requests+"eof\n") {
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
