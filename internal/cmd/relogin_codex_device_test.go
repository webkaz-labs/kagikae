package cmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/preservation"
)

func TestManagedCodexDeviceCodeRelogin(t *testing.T) {
	for _, tc := range []struct {
		name           string
		credentialUser string
		principalUser  string
		reason         string
		exit           int
	}{
		{"apply", officialQuotaFixtureUser, officialQuotaFixtureUser, "", constants.ExitOK},
		{"lease-busy", officialQuotaFixtureUser, officialQuotaFixtureUser, "", constants.ExitLockBusy},
		{"resident-daemon", officialQuotaFixtureUser, officialQuotaFixtureUser, constants.ReloginReasonUnavailable, constants.ExitLockBusy},
		{"wrong-account", officialQuotaFixtureOtherUser, officialQuotaFixtureOtherUser, constants.ReloginReasonOwnershipMismatch, constants.ExitUnsafeRefused},
		{"wrong-credential", officialQuotaFixtureOtherUser, officialQuotaFixtureUser, constants.ReloginReasonDeviceCodeVerificationFailed, constants.ExitUnsafeRefused},
		{"cancelled", officialQuotaFixtureUser, officialQuotaFixtureUser, constants.ReloginReasonDeviceCodeVerificationFailed, constants.ExitUnsafeRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			app := testApp(t, nil)
			app.Env.LookPath = func(string) (string, error) { return "/fixture/bin/codex", nil }
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			prior := app.sharedCodexCapture(t.Context(), "main")
			home := app.codexSharedRunHome("main")
			auth := filepath.Join(home, codexSharedAuthFile)
			global := filepath.Join(app.Env.Home, ".codex", "auth.json")
			writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
			writeFile(t, auth, string(prior))
			writeFile(t, global, "synthetic-global-canary")
			if tc.name == "resident-daemon" {
				writeFile(t, filepath.Join(home, "app-server-control", "app-server-control.sock"), "")
			}
			if tc.name == "lease-busy" {
				lease, err := lock.AcquireShared(app.Paths.LocksDir(), codexSharedRunLockName("main"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(lease.Release)
			}
			reported, _ := quotaLiveLogin(tc.principalUser, tc.principalUser, officialQuotaFixtureWorkspace, app.Now().Add(time.Hour))
			principal, ok := (codex.Codex{}).CapturedQuotaPrincipal(reported)
			if !ok {
				t.Fatal("fixture does not contain a principal")
			}
			next, _ := quotaLiveLogin(tc.credentialUser, tc.credentialUser, officialQuotaFixtureWorkspace, app.Now().Add(time.Hour))
			next = bytes.Replace(next, []byte(`"account_id":`), []byte(`"refresh_token":"fixture-device-renewed","account_id":`), 1)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var isolated string
			report, err := app.reloginManagedCodexDeviceCode(ctx, "main", func(_ context.Context, _ string, workdir string, _ []string) (codex.OfficialQuotaPrincipal, error) {
				isolated = workdir
				if tc.exit == constants.ExitLockBusy {
					t.Error("busy store started device approval")
				}
				if err := os.WriteFile(filepath.Join(workdir, "codex", "auth.json"), next, 0o600); err != nil {
					t.Fatal(err)
				}
				if tc.name == "cancelled" {
					cancel()
				}
				return principal, nil
			})
			if got := exitOf(err); got != tc.exit {
				t.Fatalf("exit = %d, want %d: %v", got, tc.exit, err)
			}
			if tc.reason != "" {
				var commandErr *cmdError
				if !errors.As(err, &commandErr) || commandErr.reason != tc.reason {
					t.Fatalf("unexpected refusal: %v", err)
				}
			}
			records, err := preservation.ListRecords(app.Paths.PreservationsDir())
			if err != nil {
				t.Fatal(err)
			}
			want := prior
			if tc.exit == constants.ExitOK {
				want = next
				if report.Method != constants.ReloginMethodDeviceCode || report.Scope != constants.ReloginScopeSharedRun || len(records) != 1 || report.PreservationID == "" {
					t.Fatal("missing device-code method or preservation receipt")
				}
				_, saved, err := app.preservationStore(testBackend(t, app)).Load(t.Context(), report.PreservationID)
				if err != nil || !bytes.Equal(saved, prior) {
					t.Fatal("the original scoped login was not preserved")
				}
			} else if len(records) != 0 {
				t.Fatal("a refused device login preserved or wrote credentials")
			}
			if got, err := os.ReadFile(auth); err != nil || !bytes.Equal(got, want) {
				t.Fatal("unexpected shared-config login after device approval")
			}
			if got, err := os.ReadFile(global); err != nil || string(got) != "synthetic-global-canary" {
				t.Fatal("device approval modified the global login")
			}
			if got := app.sharedCodexCapture(t.Context(), "main"); !bytes.Equal(got, prior) {
				t.Fatal("device approval replaced the registered capture")
			}
			if isolated != "" {
				if _, err := os.Stat(isolated); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("temporary credential store was not removed")
				}
			}
		})
	}
}

func TestDeviceCodeReloginNeedsExplicitCodexAccountAndTerminal(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	stdin, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	originalStdin := os.Stdin
	defer func() { os.Stdin = originalStdin }()
	os.Stdin = stdin
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"codex", "--device-code"}, "kae relogin codex <account> --device-code"},
		{[]string{"claude", "main", "--device-code"}, "kae relogin codex <account> --device-code"},
		{[]string{"codex", "main", "--device-code", "--scope=global"}, "kae relogin codex <account> --device-code"},
		{[]string{"codex", "main", "--device-code", "--browser-login=apply"}, "kae relogin codex <account> --device-code"},
		{[]string{"codex", "main", "--device-code", "--yes"}, "kae relogin codex <account> --device-code"},
		{[]string{"codex", "main", "--device-code"}, constants.ReloginReasonDeviceCodeTerminalRequired},
	} {
		code, stdout := captureStdout(t, func() int {
			return cmdRelogin(t.Context(), append([]string{"--json"}, tc.args...), testNewApp)
		})
		if code != constants.ExitUsage || !strings.Contains(stdout, tc.want) {
			t.Errorf("%v: exit %d, stdout %q", tc.args, code, stdout)
		}
	}
}

func TestDefaultCodexReloginDeviceCodeFallback(t *testing.T) {
	for _, test := range []struct {
		platform string
		reason   string
		profile  string
		want     bool
	}{
		{"darwin", constants.ReloginReasonBrowserProfileUnavailable, "", true},
		{"darwin", constants.ReloginReasonBrowserProfileUnavailable, "missing", true},
		{"darwin", constants.ReloginReasonBrowserProfileUnavailable, "unverified", false},
		{"darwin", constants.ReloginReasonBrowserProfileUnavailable, "present", false},
		{"linux", constants.ReloginReasonDeviceCodeRequired, "", true},
		{"linux", constants.ReloginReasonManagedRefreshUnconfirmed, "", false},
		{"darwin", constants.ReloginReasonBrowserVerificationFailed, "", false},
		{"darwin", constants.ReloginReasonOwnershipMismatch, "", false},
		{"darwin", constants.ReloginReasonUnavailable, "", false},
		{"other", constants.ReloginReasonDeviceCodeRequired, "", false},
	} {
		app := testApp(t, nil)
		app.Env.GOOS = test.platform
		if test.profile != "" {
			configureBrowserVerificationFixture(t, app)
			switch test.profile {
			case "missing":
				if err := os.Remove(filepath.Join(app.Env.Home, reloginChromeDataRoot, "Profile 2")); err != nil {
					t.Fatal(err)
				}
			case "unverified":
				app.Env.Home = "relative"
			}
		}
		err := errf(constants.ExitAuthMissing, "fixture result").withReason(test.reason)
		if got := app.defaultCodexReloginUsesDeviceCode("main", err); got != test.want {
			t.Errorf("%s/%s/%s device-code fallback = %v, want %v", test.platform, test.reason, test.profile, got, test.want)
		}
	}
}
