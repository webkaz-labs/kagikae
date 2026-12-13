package cmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/preservation"
	"github.com/webkaz-labs/kagikae/internal/state"
)

func TestManagedCodexReloginKeepsOtherStoresAndPreservesPriorLogin(t *testing.T) {
	for _, tc := range []struct {
		mode string
		code int
	}{
		{"apply", constants.ExitOK},
		{"missing server directory", constants.ExitOK},
		{"orphaned engine", constants.ExitLockBusy},
		{"replaced reference", constants.ExitLockBusy},
		{"runtime directory reappeared", constants.ExitLockBusy},
		{"other runtime holds store lease", constants.ExitLockBusy},
		{"apply-missing-auth", constants.ExitOK},
		{"lease-busy", constants.ExitLockBusy},
		{"upstream-commit-busy", constants.ExitLockBusy},
		{"upstream-target-commit-busy", constants.ExitLockBusy},
		{"global-alias", constants.ExitUnsafeRefused},
		{"global-auth-alias", constants.ExitUnsafeRefused},
		{"keychain-capture", constants.ExitUnsafeRefused},
		{"redirected-auth-lock", constants.ExitUnsafeRefused},
		{"redirected-auth-json-lock", constants.ExitUnsafeRefused},
		{"changed-live", constants.ExitUnsafeRefused},
		{"changed-on-sync", constants.ExitUnsafeRefused},
		{"driver-changed-on-sync", constants.ExitUnsafeRefused},
		{"cancel", constants.ExitUnsafeRefused},
		{"wrong-account", constants.ExitUnsafeRefused},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Chdir(t.TempDir())
			app := testApp(t, nil)
			configureBrowserVerificationFixture(t, app)
			writeFile(t, app.ConfigPath, fixtureMappedChromeConfig)
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			captured := app.codexBrowserCapture(t.Context(), "main")
			if tc.mode == "keychain-capture" {
				dir := app.Paths.AccountDir(constants.ToolCodex, "main")
				metadata, found, err := account.Load(dir)
				if err != nil || !found {
					t.Fatal("could not read fixture metadata")
				}
				entry := metadata.Artifacts["auth"]
				entry.Kind = constants.KindKeychain
				metadata.Artifacts["auth"] = entry
				if err := account.Save(dir, metadata); err != nil {
					t.Fatal(err)
				}
			}
			home := app.codexSharedRunHome("main")
			live := filepath.Join(home, codexSharedAuthFile)
			global := filepath.Join(app.Env.Home, ".codex", "auth.json")
			refPath := filepath.Join(home, codexTUIReference)
			var reference string
			switch tc.mode {
			case "missing server directory", "orphaned engine", "replaced reference", "runtime directory reappeared", "other runtime holds store lease":
				var socket string
				socket, reference = seedMissingCodexRuntime(t, home)
				if tc.mode == "other runtime holds store lease" {
					other := *app
					other.Paths.RuntimeDir = t.TempDir()
					fence, err := other.lockCodexStoreFence(t.Context(), "main")
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(fence.lease.Release)
					t.Cleanup(fence.close)
				}
				app.codexSocketUnusedForTest = func(_ context.Context, path, _ string) bool {
					if tc.mode == "other runtime holds store lease" {
						t.Fatal("probe reached an occupied store")
					}
					if path != socket {
						t.Fatalf("looked up another server: %q", path)
					}
					if tc.mode == "replaced reference" {
						reference = strings.Replace(reference, strings.Repeat("a", 64), strings.Repeat("b", 64), 1)
						writeFile(t, refPath, reference)
					}
					if tc.mode == "runtime directory reappeared" {
						if err := os.Mkdir(filepath.Dir(socket), 0o700); err != nil {
							t.Fatal(err)
						}
						t.Cleanup(func() { _ = os.Remove(filepath.Dir(socket)) })
					}
					return tc.mode != "orphaned engine"
				}
			}
			writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
			if tc.mode != "apply-missing-auth" {
				writeFile(t, live, string(captured))
			}
			switch tc.mode {
			case "changed-on-sync", "driver-changed-on-sync", "redirected-auth-json-lock":
				syncBefore := patch.SyncFile
				t.Cleanup(func() { patch.SyncFile = syncBefore })
				patch.SyncFile = func(file *os.File) error {
					if strings.HasPrefix(file.Name(), ".kae-auth-") {
						switch tc.mode {
						case "driver-changed-on-sync":
							if err := os.WriteFile(filepath.Join(home, codexSharedConfigFile), []byte("cli_auth_credentials_store = \"keyring\"\n"), 0o600); err != nil {
								return err
							}
						case "redirected-auth-json-lock":
							if err := os.Symlink(global, filepath.Join(home, "auth.json.lock")); err != nil {
								return err
							}
						case "changed-on-sync":
							if err := os.WriteFile(live, []byte("external-change-canary"), 0o600); err != nil {
								return err
							}
						}
					}
					return syncBefore(file)
				}
			}
			switch tc.mode {
			case "global-alias":
				if err := os.Symlink(home, filepath.Dir(global)); err != nil {
					t.Fatal(err)
				}
			case "global-auth-alias":
				if err := os.Mkdir(filepath.Dir(global), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(live, global); err != nil {
					t.Fatal(err)
				}
			default:
				writeFile(t, global, "synthetic-global-canary")
			}
			if tc.mode == "redirected-auth-lock" {
				if err := os.Symlink(global, filepath.Join(home, "auth.lock")); err != nil {
					t.Fatal(err)
				}
			}
			if tc.mode == "upstream-commit-busy" || tc.mode == "upstream-target-commit-busy" {
				lockName := "auth.lock"
				mode := os.FileMode(0o644)
				if tc.mode == "upstream-target-commit-busy" {
					lockName = "auth.json.lock"
					mode = 0o600
				}
				native, err := os.OpenFile(filepath.Join(home, lockName), os.O_RDWR|os.O_CREATE, mode)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = native.Close() })
				if err := unix.Flock(int(native.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
					t.Fatal(err)
				}
			}
			if tc.mode == "lease-busy" {
				busy, err := lock.AcquireShared(app.Paths.LocksDir(), codexSharedRunLockName("main"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(busy.Release)
			}
			browserUser := officialQuotaFixtureUser
			if tc.mode == "wrong-account" {
				browserUser = officialQuotaFixtureOtherUser
			}
			next, _ := quotaLiveLogin(browserUser, browserUser, officialQuotaFixtureWorkspace, app.Now().Add(time.Hour))
			next = bytes.Replace(next, []byte(`"account_id":`), []byte(`"refresh_token":"fixture-renewed","account_id":`), 1)
			var stagedRoot string
			report, err := app.reloginManagedCodex(t.Context(), "main",
				func(ctx context.Context, binary, temp string, env []string, opener func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
					stagedRoot = temp
					if tc.mode == "lease-busy" || tc.mode == "global-alias" || tc.mode == "global-auth-alias" || tc.mode == "keychain-capture" || tc.mode == "redirected-auth-lock" ||
						tc.mode == "orphaned engine" || tc.mode == "replaced reference" || tc.mode == "runtime directory reappeared" {
						t.Fatal("ineligible store reached login")
					}
					if l, err := lock.Acquire(app.Paths.LocksDir(), codexSharedRunLockName("main")); err == nil {
						l.Release()
						t.Fatal("another managed launch could start during approval")
					}
					if tc.mode == "cancel" {
						return codex.OfficialQuotaPrincipal{}, context.Canceled
					}
					if tc.mode == "changed-live" {
						if err := os.WriteFile(live, []byte("external-change-canary"), 0o600); err != nil {
							t.Fatal(err)
						}
					}
					if err := os.WriteFile(filepath.Join(temp, "codex", "auth.json"), next, 0o600); err != nil {
						t.Fatal(err)
					}
					user, _ := adapter.NewResidentAccount(browserUser)
					workspace, _ := adapter.NewResidentAccount(officialQuotaFixtureWorkspace)
					return codex.OfficialQuotaPrincipal{User: user, Workspace: workspace}, nil
				})
			if tc.code == constants.ExitOK && err != nil || tc.code != constants.ExitOK && (err == nil || exitOf(err) != tc.code) {
				t.Fatalf("verification outcome = %v, want exit %d", err, tc.code)
			}
			if tc.mode == "missing server directory" {
				if _, err := os.Lstat(refPath); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("stale reference remained: %v", err)
				}
			} else if reference != "" && readFile(t, refPath) != reference {
				t.Fatal("an unverified or replaced reference changed")
			}
			want := captured
			switch tc.mode {
			case "apply", "missing server directory":
				want = next
				if report.Scope != constants.ReloginScopeSharedRun || report.PreservationID == "" {
					t.Fatal("missing scoped preservation receipt")
				}
				_, prior, err := app.preservationStore(testBackend(t, app)).Load(t.Context(), report.PreservationID)
				if err != nil || !bytes.Equal(prior, captured) {
					t.Fatal("original login was not preserved")
				}
			case "apply-missing-auth":
				want = next
				if report.PreservationID != "" {
					t.Fatal("created a preservation record for an absent credential")
				}
			case "changed-live", "changed-on-sync":
				want = []byte("external-change-canary")
			case "upstream-commit-busy", "upstream-target-commit-busy":
				if stagedRoot == "" || report.PreservationID != "" {
					t.Fatal("expected the upstream lock to block applying the staged login")
				}
			case "wrong-account":
				var refusal *cmdError
				if !errors.As(err, &refusal) || refusal.reason != constants.ReloginReasonOwnershipMismatch {
					t.Fatalf("expected ownership mismatch, got %v", err)
				}
				records, err := preservation.ListRecords(app.Paths.PreservationsDir())
				if err != nil || len(records) != 0 || report.PreservationID != "" {
					t.Fatalf("expected no preservation record or receipt, got %d records, receipt present: %t, error: %v", len(records), report.PreservationID != "", err)
				}
				if _, err := os.Lstat(stagedRoot); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("the temporary browser store was not removed")
				}
			}
			if readFile(t, live) != string(want) || !bytes.Equal(app.codexBrowserCapture(t.Context(), "main"), captured) {
				t.Fatal("incorrect credential change")
			}
			if tc.mode != "global-alias" && tc.mode != "global-auth-alias" && readFile(t, global) != "synthetic-global-canary" {
				t.Fatal("global credential changed")
			}
		})
	}
}

func TestManagedCodexCredentialRefusesReplacedTargetCommitLock(t *testing.T) {
	path := filepath.Join(runHomeClassificationPath(t.TempDir()), "auth.json")
	writeFile(t, path, "prior-login")
	var observed quotaSourceFile
	if _, err := observed.read(t.Context(), path, true); err != nil {
		t.Fatal(err)
	}
	lockPath := path + ".lock"
	err := writeManagedCodexCredential(t.Context(), &observed, []byte("new-login"), func() error {
		if err := os.Rename(lockPath, lockPath+".old"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return os.WriteFile(lockPath, nil, 0o600)
	})
	if !errors.Is(err, errPreservationMappingChanged) || readFile(t, path) != "prior-login" {
		t.Fatalf("the writer did not refuse a replaced target lock: %v", err)
	}
}

func seedMissingCodexRuntime(t *testing.T, home string) (socket, reference string) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "kae-codex-tui-")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	socket = filepath.Join(dir, "app.sock")
	reference = socket + "\n" + strings.Repeat("a", 64) + "\n" + constants.RunConnectionTerminalLocal
	writeFile(t, filepath.Join(home, codexTUIReference), reference)
	return socket, reference
}

func TestNamedCodexReloginTargetsSharedConfigWithGlobalAccount(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("browser relogin is supported on macOS")
	}
	app := testApp(t, nil)
	t.Chdir(t.TempDir())
	isolateProcessEnv(t, app)
	writeConfigFile(t, app, applyFixtureConfig)
	saveReloginPreviewFixture(t, app, constants.ToolCodex, &state.State{
		SchemaVersion: constants.SchemaVersion, Active: map[string]string{constants.ToolCodex: "main"},
	})
	exit, output, _ := captureBoth(t, func() int {
		return cmdRelogin(t.Context(), []string{"codex", "main", "--json"}, testNewApp)
	})
	if exit != constants.ExitNotFound || !strings.Contains(output, `"reason": "scope_unavailable"`) ||
		!strings.Contains(output, "run kae relogin codex") {
		t.Fatalf("global-only account did not receive alternate login instructions: %d %s", exit, output)
	}
	home := app.codexSharedRunHome("main")
	writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
	held, err := lock.Acquire(app.Paths.LocksDir(), codexSharedRunLockName("main"))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	for _, tc := range []struct {
		args  []string
		code  int
		field string
	}{
		{[]string{"codex", "main", "--json"}, constants.ExitLockBusy, `"error_code": "lock_busy"`},
		{[]string{"codex", "main", "--scope", "shared-config", "--json"}, constants.ExitLockBusy, `"error_code": "lock_busy"`},
		{[]string{"codex", "main", "--scope", "global", "--json"}, constants.ExitUsage, `"error_code": "usage"`},
		{[]string{"codex", "main", "--dry-run", "--json"}, constants.ExitUsage, `"reason": "ambiguous_scope"`},
	} {
		exit, output, _ := captureBoth(t, func() int { return cmdRelogin(t.Context(), tc.args, testNewApp) })
		if exit != tc.code || !strings.Contains(output, tc.field) {
			t.Fatalf("named relogin did not reach the scoped preflight: %d %s", exit, output)
		}
	}
}
