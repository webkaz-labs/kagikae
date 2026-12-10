package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func TestOfficialClaudeQuotaCommand(t *testing.T) {
	home := t.TempDir()
	binary := filepath.Join(home, "claude")
	if err := os.WriteFile(binary, []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		"HOME": home, "PATH": home, "USER": "fixture-user", "LOGNAME": "fixture-user", "SHELL": "/bin/sh",
		"XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_STATE_HOME": filepath.Join(home, "state"),
		"XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_RUNTIME_DIR": filepath.Join(home, "runtime"),
		"SECURITYSESSIONID": "fixture-session", "__CF_USER_TEXT_ENCODING": "fixture-encoding",
		"CLAUDE_CONFIG_DIR": "private-project", "CLAUDE_CODE_OAUTH_TOKEN": "private-secret",
		"CLAUDE_CODE_TMPDIR": filepath.Join(home, "ordinary-claude-temp"),
		"ANTHROPIC_BASE_URL": "https://private-gateway.invalid", "HTTPS_PROXY": "https://private-proxy.invalid",
	} {
		t.Setenv(key, value)
	}

	var invocations, guarded int
	var work string
	var version, resetOverride string
	var authMethod, provider string
	var sdk, fail bool
	original, originalGuarded := runner.RunOwnedStdio, runner.RunLeasedStdioToCompletion
	t.Cleanup(func() { runner.RunOwnedStdio, runner.RunLeasedStdioToCompletion = original, originalGuarded })
	fake := func(ctx context.Context, executable, dir string, env, args []string, exchange func(io.WriteCloser, io.Reader) error) error {
		invocations++
		work = dir
		if executable != binary || !filepath.IsAbs(work) || work == home {
			t.Error("the child must start from a neutral directory with an absolute binary")
		}
		wantEnv := []string{
			"HOME=" + home, "PATH=" + home, "TMPDIR=" + dir,
			"CLAUDE_CODE_TMPDIR=" + dir,
			"DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1", "LANG=en_US.UTF-8",
			"USER=fixture-user", "LOGNAME=fixture-user", "SHELL=/bin/sh",
			"__CF_USER_TEXT_ENCODING=fixture-encoding", "SECURITYSESSIONID=fixture-session",
			"XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_DATA_HOME=" + filepath.Join(home, "data"),
			"XDG_STATE_HOME=" + filepath.Join(home, "state"),
		}
		if invocations == 3 && sdk {
			wantEnv = append(wantEnv, "CLAUDE_CODE_ENTRYPOINT=sdk-ts")
		}
		if !slices.Equal(env, wantEnv) {
			t.Error("unexpected child environment")
		}
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 20*time.Second {
			t.Error("child runs without a bounded deadline")
		}
		var wire, wantInput string
		switch invocations {
		case 1:
			if !slices.Equal(args, []string{"--version"}) {
				t.Fatalf("wrong version argv: %v", args)
			}
			wire = version + " (Claude Code)\n"
			if fail && version == "2.1.338" {
				_ = exchange(&officialQuotaTestPipe{}, strings.NewReader(wire))
				return errors.New("private-version-error")
			}
		case 2:
			if !slices.Equal(args, []string{"auth", "status", "--json"}) {
				t.Fatalf("wrong auth argv: %v", args)
			}
			wire = `{"loggedIn":true,"authMethod":"` + authMethod +
				`","apiProvider":"` + provider + `","subscriptionType":"pro","mail":"private-mail"}`
		case 3:
			want := []string{
				"--print", "--verbose", "--output-format", "stream-json", "--no-session-persistence",
				"--setting-sources", "", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
				"--tools", "", "--no-chrome",
			}
			if sdk {
				want = append(want, "--input-format", "stream-json")
				wantInput = `{"type":"control_request","request_id":"initialize","request":{"subtype":"initialize","hooks":{}}}` + "\n" +
					`{"type":"control_request","request_id":"usage","request":{"subtype":"get_usage","skip_behaviors":true}}` + "\n"
				wire = `{"type":"control_response","response":{"subtype":"success","request_id":"initialize","response":{"accountInfo":"private-account"}}}` + "\n"
				meters := `{"five_hour":{"utilization":33,"resets_at":"2099-01-01T00:00:00Z"},"seven_day":{"utilization":44.5,"resets_at":"2099-01-07T00:00:00Z"}}`
				if fail {
					meters = "null"
				}
				wire += `{"type":"control_response","response":{"subtype":"success","request_id":"usage","response":{"rate_limits_available":true,"subscription_type":"pro","session":"private-session","rate_limits":` + meters + `}}}`
			} else {
				want = append(want, "--", "/usage")
				wire = `{"type":"assistant","session_id":"private-session","message":"private-transcript","usage_report":{"rate_limits":{"limits":[{"kind":"session","percent":33,"resets_at":"2099-01-01T00:00:00Z"}]}}}`
			}
			if !slices.Equal(args, want) {
				t.Fatalf("wrong quota argv: %v", args)
			}
			if fail && !sdk {
				return errors.New("private-child-error")
			}
			if resetOverride != "" {
				wire = strings.Replace(wire, `"2099-01-01T00:00:00Z"`, resetOverride, 1)
			}
		default:
			t.Fatalf("unexpected invocation: %v", args)
		}
		var input officialQuotaTestPipe
		err := exchange(&input, strings.NewReader(wire))
		if input.String() != wantInput {
			t.Fatal("unexpected child input")
		}
		return err
	}
	// Only --version, which never renews, may run as an owned child; every
	// later client may renew the login and must outlive the read.
	runner.RunOwnedStdio = func(ctx context.Context, executable, dir string, env, args []string, exchange func(io.WriteCloser, io.Reader) error) error {
		if !slices.Equal(args, []string{"--version"}) {
			t.Fatalf("a client that can renew ran without the completion guard: %v", args)
		}
		return fake(ctx, executable, dir, env, args, exchange)
	}
	runner.RunLeasedStdioToCompletion = claudeGuardedFake(t, func(ctx context.Context, executable, dir string, env, args []string, exchange func(io.WriteCloser, io.Reader) error) error {
		guarded++
		// The status check has its own time, apart from the version check's.
		if ctx.Err() != nil {
			t.Fatalf("guarded client %v started with an ended context", args)
		}
		return fake(ctx, executable, dir, env, args, exchange)
	})

	for _, tc := range []struct {
		name, version, authMethod, provider string
		sdk, fail                           bool
		invocations                         int
		resetOverride, reason               string
	}{
		{"previous verified release", "2.1.327", "claude.ai", "firstParty", false, false, 3, "", ""},
		{"structured usage command", "2.1.330", "claude.ai", "firstParty", false, false, 3, "", ""},
		{"stock macOS release", "2.1.332", "claude.ai", "firstParty", true, false, 3, "", ""},
		{"newer verified macOS release", "2.1.337", "claude.ai", "firstParty", true, false, 3, "", ""},
		{"minimum forward-compatible release", "2.1.339", "claude.ai", "firstParty", true, false, 3, "", ""},
		{"release above the minimum", "2.1.340", "claude.ai", "firstParty", true, false, 3, "", ""},
		{"release above the minimum without meters", "2.1.340", "claude.ai", "firstParty", true, true, 3, "", constants.QuotaClaudeReadingUnavailable},
		{"newer SDK returned no meters", "2.1.337", "claude.ai", "firstParty", true, true, 3, "", constants.QuotaClaudeReadingUnavailable},
		{"unknown five-hour reset", "2.1.337", "claude.ai", "firstParty", true, false, 3, "null", ""},
		{"elapsed five-hour reset", "2.1.337", "claude.ai", "firstParty", true, false, 3, `"2000-01-01T00:00:00Z"`, ""},
		{"unrepresentable UTC reset", "2.1.337", "claude.ai", "firstParty", true, false, 3, `"9999-12-31T23:30:00-01:00"`, ""},
		{"unverified intermediate release", "2.1.331", "", "", false, false, 1, "", constants.QuotaClaudeVersionUnsupported},
		{"unverified newer release", "2.1.338", "", "", false, false, 1, "", constants.QuotaClaudeVersionUnsupported},
		{"gateway", "2.1.330", "claude.ai", "bedrock", false, false, 2, "", constants.QuotaClaudeLoginUnavailable},
		{"API key", "2.1.330", "api_key", "firstParty", false, false, 2, "", constants.QuotaClaudeLoginUnavailable},
		{"child failure", "2.1.330", "claude.ai", "firstParty", false, true, 3, "", constants.QuotaClaudeReadingUnavailable},
		{"malformed version output", "private-version", "", "", false, false, 1, "", constants.QuotaClaudeClientUnavailable},
		{"version command failed after printing a release", "2.1.338", "", "", false, true, 1, "", constants.QuotaClaudeClientUnavailable},
		{"all windows elapsed", "2.1.330", "claude.ai", "firstParty", false, false, 3, `"2000-01-01T00:00:00Z"`, constants.QuotaClaudeReadingUnavailable},
		{"missing executable", "", "", "", false, false, 0, "", constants.QuotaClaudeClientUnavailable},
		{"temporary directory unavailable", "", "", "", false, false, 0, "", constants.QuotaClaudeSetupFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			version, authMethod, provider, sdk, fail, invocations, guarded = tc.version, tc.authMethod, tc.provider, tc.sdk, tc.fail, 0, 0
			resetOverride = tc.resetOverride
			if tc.invocations == 0 {
				missing := filepath.Join(home, "private-missing")
				if tc.reason == constants.QuotaClaudeSetupFailed {
					t.Setenv("TMPDIR", missing)
				} else {
					t.Setenv("PATH", missing)
				}
			}
			code, stdout, stderr := captureBoth(t, func() int {
				return CmdQuota(context.Background(), []string{"claude", "--json"})
			})
			if invocations != tc.invocations || (code == 0) != (tc.reason == "") {
				t.Fatalf("exit=%d calls=%d want %d calls", code, invocations, tc.invocations)
			}
			if invocations != 0 && guarded != invocations-1 {
				t.Fatalf("%d of %d clients after --version ran under the completion guard", guarded, invocations-1)
			}
			if strings.Contains(stdout+stderr, "private-") {
				t.Fatal("official quota leaked child data")
			}
			if _, err := os.Stat(work); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("neutral work directory was left behind: %v", err)
			}
			if tc.reason != "" {
				var got errorReport
				if json.Unmarshal([]byte(stdout), &got) != nil || code != constants.ExitError || got.ErrorCode != constants.ErrorCode(code) || got.Reason != tc.reason {
					t.Fatalf("exit=%d unexpected failure: %s", code, stdout)
				}
			}
			if code == 0 {
				var got map[string]any
				err := json.Unmarshal([]byte(stdout), &got)
				short := map[string]any{"id": "five_hour", "used_percent": float64(33), "minutes": float64(300)}
				var windows []any
				switch resetOverride {
				case "":
					short["resets_at"] = "2099-01-01T00:00:00Z"
					windows = append(windows, short)
				case "null":
					windows = append(windows, short)
				}
				if sdk {
					windows = append(windows, map[string]any{"id": "seven_day", "used_percent": 44.5, "minutes": float64(10080), "resets_at": "2099-01-07T00:00:00Z"})
				}
				received, _ := got["received_at"].(string)
				_, timeErr := time.Parse(time.RFC3339, received)
				if err != nil || timeErr != nil || len(got) != 4 || got["schema_version"] != float64(1) || got["tool"] != "claude" || !reflect.DeepEqual(got["windows"], windows) {
					t.Fatalf("unexpected detached schema: %s", stdout)
				}
			}
		})
	}
}
