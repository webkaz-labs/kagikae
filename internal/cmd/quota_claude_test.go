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
		"ANTHROPIC_BASE_URL": "https://private-gateway.invalid", "HTTPS_PROXY": "https://private-proxy.invalid",
	} {
		t.Setenv(key, value)
	}

	var invocations int
	var work string
	var unsupported, gateway, fail bool
	original := runner.RunOwnedStdio
	t.Cleanup(func() { runner.RunOwnedStdio = original })
	runner.RunOwnedStdio = func(ctx context.Context, executable, dir string, env, args []string, exchange func(io.WriteCloser, io.Reader) error) error {
		invocations++
		work = dir
		if executable != binary || !filepath.IsAbs(work) || work == home {
			t.Error("the child must start from a neutral directory with an absolute binary")
		}
		wantEnv := []string{
			"HOME=" + home, "PATH=" + home, "TMPDIR=" + dir,
			"DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1", "LANG=en_US.UTF-8",
			"USER=fixture-user", "LOGNAME=fixture-user", "SHELL=/bin/sh",
			"__CF_USER_TEXT_ENCODING=fixture-encoding", "SECURITYSESSIONID=fixture-session",
			"XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_DATA_HOME=" + filepath.Join(home, "data"),
			"XDG_STATE_HOME=" + filepath.Join(home, "state"),
		}
		if !slices.Equal(env, wantEnv) {
			t.Error("unexpected child environment")
		}
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 20*time.Second {
			t.Error("child runs without a bounded deadline")
		}
		var wire string
		switch invocations {
		case 1:
			if !slices.Equal(args, []string{"--version"}) {
				t.Fatalf("wrong version argv: %v", args)
			}
			wire = "2.1.327 (Claude Code)\n"
			if unsupported {
				wire = "2.1.326 (Claude Code)\n"
			}
		case 2:
			if !slices.Equal(args, []string{"auth", "status", "--json"}) {
				t.Fatalf("wrong auth argv: %v", args)
			}
			if gateway {
				wire = `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"bedrock","subscriptionType":"pro","mail":"private-mail"}`
			} else {
				wire = `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"pro","mail":"private-mail"}`
			}
		case 3:
			want := []string{
				"--print", "--verbose", "--output-format", "stream-json", "--no-session-persistence",
				"--setting-sources", "", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
				"--tools", "", "--no-chrome", "--", "/usage",
			}
			if !slices.Equal(args, want) {
				t.Fatalf("wrong quota argv: %v", args)
			}
			if fail {
				return errors.New("private-child-error")
			}
			wire = `{"type":"assistant","session_id":"private-session","message":"private-transcript","usage_report":{"rate_limits":{"limits":[{"kind":"session","percent":33,"resets_at":"2099-01-01T00:00:00Z"}]}}}`
		default:
			t.Fatalf("unexpected invocation: %v", args)
		}
		return exchange(&officialQuotaTestPipe{}, strings.NewReader(wire))
	}

	for _, tc := range []struct {
		name                       string
		unsupported, gateway, fail bool
		invocations                int
	}{
		{"current login", false, false, false, 3},
		{"unsupported client", true, false, false, 1},
		{"gateway", false, true, false, 2},
		{"child failure", false, false, true, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			unsupported, gateway, fail, invocations = tc.unsupported, tc.gateway, tc.fail, 0
			code, stdout, stderr := captureBoth(t, func() int {
				return CmdQuota(context.Background(), []string{"claude", "--json"})
			})
			if invocations != tc.invocations || (code == 0) != (!tc.unsupported && !tc.gateway && !tc.fail) {
				t.Fatalf("exit=%d calls=%d want %d calls", code, invocations, tc.invocations)
			}
			if strings.Contains(stdout+stderr, "private-") {
				t.Fatal("official quota leaked child data")
			}
			if _, err := os.Stat(work); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("neutral work directory was left behind: %v", err)
			}
			if code == 0 {
				var got map[string]any
				err := json.Unmarshal([]byte(stdout), &got)
				windows := []any{map[string]any{"id": "five_hour", "used_percent": float64(33), "minutes": float64(300), "resets_at": "2099-01-01T00:00:00Z"}}
				received, _ := got["received_at"].(string)
				_, timeErr := time.Parse(time.RFC3339, received)
				if err != nil || timeErr != nil || len(got) != 4 || got["schema_version"] != float64(1) || got["tool"] != "claude" || !reflect.DeepEqual(got["windows"], windows) {
					t.Fatalf("unexpected detached schema: %s", stdout)
				}
			}
		})
	}
}
