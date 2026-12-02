package cmd

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

func TestPreparedCodexReloginKeepsTheCurrentLoginUntilApply(t *testing.T) {
	for _, test := range []struct {
		name   string
		action string
		exit   int
	}{
		{"apply after closing clients", constants.ReloginApply, constants.ExitOK},
		{"named update after closing clients", constants.ReloginApply, constants.ExitOK},
		{"changed live credential", constants.ReloginApply, constants.ExitUnsafeRefused},
		{"expired preparation", constants.ReloginApply, constants.ExitUnsafeRefused},
		{"expires during preservation", constants.ReloginApply, constants.ExitUnsafeRefused},
		{"discard while in use", constants.ReloginDiscard, constants.ExitOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			app := testApp(t, nil)
			configureBrowserVerificationFixture(t, app)
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			old := app.sharedCodexCapture(t.Context(), "main")
			home := app.codexSharedRunHome("main")
			path := filepath.Join(home, codexSharedAuthFile)
			writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
			writeFile(t, path, string(old))
			held, err := lock.AcquireShared(app.Paths.LocksDir(), codexSharedRunLockName("main"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(held.Release)
			staged := runningCodexLoginFixture(app.Now(), app.Now().Add(time.Hour), "new-grant", "fixture-new-token")
			browserCalls := 0
			run := func(_ context.Context, _, temp string, _ []string, _ func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
				browserCalls++
				if err := os.WriteFile(filepath.Join(temp, "codex", codexSharedAuthFile), staged, 0o600); err != nil {
					return codex.OfficialQuotaPrincipal{}, err
				}
				user, _ := adapter.NewResidentAccount(officialQuotaFixtureUser)
				workspace, _ := adapter.NewResidentAccount(officialQuotaFixtureWorkspace)
				return codex.OfficialQuotaPrincipal{User: user, Workspace: workspace}, nil
			}
			report, err := app.preparedCodexRelogin(t.Context(), "main", constants.ReloginPrepare, run)
			if err != nil || report.Status != constants.ReloginStatusPrepared {
				t.Fatalf("prepare status = %q, %v", report.Status, err)
			}
			assertLive := func(want []byte) {
				t.Helper()
				actual, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(actual, want) {
					t.Fatalf("unexpected managed credential, read error: %v", err)
				}
			}
			assertLive(old)
			if _, err := app.preparedCodexRelogin(t.Context(), "main", constants.ReloginApply, run); exitOf(err) != constants.ExitLockBusy {
				t.Fatalf("active apply = %v, want busy", err)
			}
			assertLive(old)
			if test.action == constants.ReloginApply {
				held.Release()
			}
			if test.name == "apply after closing clients" || test.name == "named update after closing clients" {
				backend := testBackend(t, app)
				key, err := app.preparedCodexSecretKey("main")
				if err != nil {
					t.Fatal(err)
				}
				opts := commonOpts{Format: formatJSON}
				runCommand := func(ctx context.Context) int {
					if test.name == "named update after closing clients" {
						return runManagedCodexRelogin(ctx, app, opts, "main")
					}
					return runPreparedCodexRelogin(ctx, app, opts, "main", constants.ReloginApply)
				}
				assertFailure := func(ctx context.Context, wantExit int, reason string) errorReport {
					t.Helper()
					exit, raw := captureStdout(t, func() int { return runCommand(ctx) })
					mustExit(t, wantExit, exit, raw)
					var reply errorReport
					if err := json.Unmarshal([]byte(raw), &reply); err != nil || reply.OK ||
						reply.SchemaVersion != constants.SchemaVersion || reply.ErrorCode != constants.ErrorCode(wantExit) ||
						reply.Reason != reason || strings.Contains(raw, "fixture-new-token") {
						t.Fatal("apply did not report the expected redacted failure")
					}
					assertLive(old)
					if _, found, err := backend.Get(t.Context(), key); err != nil || !found {
						t.Fatal("failed idle apply did not retain the approval")
					}
					return reply
				}
				app.backendForTest = preparedReadFailure{Backend: backend, key: key}
				assertFailure(t.Context(), constants.ExitSecretStore, constants.ReloginReasonPreparedRetryable)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				app.backendForTest = preservationWriteObserver{Backend: backend, observe: cancel}
				assertFailure(ctx, constants.ExitCancelled, constants.ReloginReasonPreparedRetryable)
				app.backendForTest = backend

				syncFile := patch.SyncFile
				func() {
					defer func() { patch.SyncFile = syncFile }()
					patch.SyncFile = func(file *os.File) error {
						if strings.HasPrefix(file.Name(), ".kae-auth-") {
							return io.ErrUnexpectedEOF
						}
						return syncFile(file)
					}
					reply := assertFailure(t.Context(), constants.ExitSecretStore, "")
					_, payload, err := app.preservationStore(backend).Load(t.Context(), reply.PreservationID)
					if err != nil || !bytes.Equal(payload, old) {
						t.Fatal("idle write failure did not report a valid preservation receipt")
					}
				}()
			}
			expected := old
			if test.name == "changed live credential" {
				expected = runningCodexLoginFixture(app.Now(), app.Now().Add(time.Hour), "other-grant", "fixture-other-token")
				writeFile(t, path, string(expected))
			}
			if test.name == "expired preparation" {
				later := app.Now().Add(preparedCodexLoginLifetime)
				app.Now = func() time.Time { return later }
			}
			if test.name == "expires during preservation" {
				later := app.Now().Add(preparedCodexLoginLifetime)
				app.backendForTest = preservationWriteObserver{
					Backend: testBackend(t, app),
					observe: func() { app.Now = func() time.Time { return later } },
				}
			}
			report, err = app.preparedCodexRelogin(t.Context(), "main", test.action, run)
			if exitOf(err) != test.exit {
				t.Fatalf("prepared %s = %v, want exit %d", test.action, err, test.exit)
			}
			if test.exit == constants.ExitOK && test.action == constants.ReloginApply {
				if report.Status != constants.ReloginStatusApplied || report.PreservationID == "" {
					t.Fatalf("unexpected apply report: %+v", report)
				}
				expected = staged
			}
			assertLive(expected)
			if test.exit == constants.ExitOK {
				held.Release()
				if _, err := app.preparedCodexRelogin(t.Context(), "main", constants.ReloginApply, run); exitOf(err) != constants.ExitNotFound {
					t.Fatalf("applied or discarded preparation was still usable: %v", err)
				}
			}
			if browserCalls != 1 {
				t.Fatalf("browser called %d times, want 1", browserCalls)
			}
		})
	}
}

type preparedReadFailure struct {
	secret.Backend
	key string
}

func (b preparedReadFailure) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if key == b.key {
		return nil, false, secret.ErrUnavailable
	}
	return b.Backend.Get(ctx, key)
}

func TestPreparedCodexReloginFollowsAccountCleanup(t *testing.T) {
	for _, operation := range []string{"failed rename", "rename", "remove"} {
		t.Run(operation, func(t *testing.T) {
			app := testApp(t, nil)
			ctx := t.Context()
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			key, err := app.preparedCodexSecretKey("main")
			if err != nil {
				t.Fatal(err)
			}
			backend := testBackend(t, app)
			if err := backend.Set(ctx, key, []byte("pending fixture")); err != nil {
				t.Fatal(err)
			}

			opts := commonOpts{Format: formatText}
			if operation == "remove" {
				_, err = buildAccountRm(ctx, app, opts, constants.ToolCodex, "main", true)
			} else {
				if operation == "failed rename" {
					app.backendForTest = setFailBackend{Backend: backend, failFor: "/side/"}
				}
				_, err = buildAccountRename(ctx, app, opts, constants.ToolCodex, "main", "side")
			}
			wantRetained := operation == "failed rename"
			if (err != nil) != wantRetained {
				t.Fatalf("%s: unexpected result %v", operation, err)
			}
			if _, found, err := backend.Get(ctx, key); err != nil || found != wantRetained {
				t.Fatalf("preparation found = %v, error = %v; want found = %v", found, err, wantRetained)
			}
		})
	}
}

func TestPreparedCodexReloginRejectsIncompatibleArguments(t *testing.T) {
	for _, args := range [][]string{
		{"codex", "--browser-login", "apply"},
		{"codex", "main", "--browser-login", "apply", "--scope", "global"},
		{"codex", "main", "--browser-login", "apply", "--dry-run"},
		{"codex", "main", "--browser-login", "apply", "--verify-browser"},
	} {
		code, out := captureStdout(t, func() int {
			return CmdRelogin(t.Context(), append(args, "--json"))
		})
		mustExit(t, constants.ExitUsage, code, out)
	}
}
