package cmd

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"errors"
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

func TestPreparedCodexStoreRefusesChangedFileParent(t *testing.T) {
	ctx := t.Context()
	app := testApp(t, nil)
	captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
	store, held, err := app.lockPreparedCodexStore(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	defer store.close()
	parent, ok := secret.FileBackendParent(store.backend, store.key)
	if !ok {
		t.Fatal("the fixture must use the file backend")
	}
	if err := store.set(ctx, []byte("initial-approval")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(parent, parent+"-previous"); err != nil {
		t.Fatal(err)
	}
	if err := store.backend.Set(ctx, store.key, []byte("replacement-approval")); err != nil {
		t.Fatal(err)
	}
	if err := store.delete(ctx); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("delete with changed parent = %v, want a refusal", err)
	}
	if err := store.set(ctx, []byte("unexpected")); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("set with changed parent = %v, want a refusal", err)
	}
	if _, err := store.read(ctx); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("read with changed parent = %v, want a refusal", err)
	}
	payload, found, err := store.backend.Get(ctx, store.key)
	if err != nil || !found || string(payload) != "replacement-approval" {
		t.Fatal("the replacement store was modified")
	}
	if err := os.Rename(parent, parent+"-replacement"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(parent+"-previous", parent); err != nil {
		t.Fatal(err)
	}
	syncFile := patch.SyncFile
	defer func() { patch.SyncFile = syncFile }()
	var swapped bool
	patch.SyncFile = func(file *os.File) error {
		if strings.HasPrefix(filepath.Base(file.Name()), ".kae-secret-") {
			swapped = true
			if err := os.Rename(parent, parent+"-previous"); err != nil {
				return err
			}
			if err := os.Rename(parent+"-replacement", parent); err != nil {
				return err
			}
		}
		return syncFile(file)
	}
	if err := store.set(ctx, []byte("write-in-progress")); !swapped || exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("approval parent changed during the write: swapped=%t err=%v", swapped, err)
	}
	payload, found, err = store.backend.Get(ctx, store.key)
	if err != nil || !found || string(payload) != "replacement-approval" {
		t.Fatal("a write in progress modified the replacement store")
	}
}

// Contract: discard:<id> removes only the reviewed managed approval. A stale
// ID leaves the current approval in place and a repeated discard reports it
// missing.
func TestPreparedCodexReviewedDiscardKeepsAnotherApproval(t *testing.T) {
	app := testApp(t, nil)
	captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
	store, held, err := app.lockPreparedCodexStore(t.Context(), "main")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	defer store.close()
	saved := strings.Repeat("a", 32)
	raw, err := json.Marshal(preparedCodexLogin{PreparedID: saved, ExpiresAt: app.Now().Add(-time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.set(t.Context(), raw); err != nil {
		t.Fatal(err)
	}
	reviewed := func(id string) context.Context {
		return context.WithValue(t.Context(), reviewedPreparedCodexLoginKey{}, id)
	}
	err = store.discard(reviewed(strings.Repeat("b", 32)))
	refusal, ok := errors.AsType[*cmdError](err)
	if !ok || refusal.exit != constants.ExitUnsafeRefused || refusal.reason != constants.ReloginReasonPreparedChanged {
		t.Fatalf("stale discard = %v, want a different approval", err)
	}
	if got, found, err := store.backend.Get(t.Context(), store.key); err != nil || !found || !bytes.Equal(got, raw) {
		t.Fatalf("stale discard changed the saved approval, err = %v", err)
	}
	// An expired approval is still removable by its own ID.
	if err := store.discard(reviewed(saved)); err != nil {
		t.Fatal(err)
	}
	if err := store.discard(reviewed(saved)); exitOf(err) != constants.ExitNotFound {
		t.Fatalf("repeated discard = %v, want not found", err)
	}
	for _, unreadable := range []string{`{`, `{"prepared_id":"invalid"}`} {
		if err := store.set(t.Context(), []byte(unreadable)); err != nil {
			t.Fatal(err)
		}
		err := store.discard(reviewed(saved))
		refusal, ok := errors.AsType[*cmdError](err)
		if !ok || refusal.exit != constants.ExitUnsafeRefused || refusal.reason != constants.ReloginReasonPreparedUnavailable {
			t.Fatalf("unreadable approval discard = %v, want an unconfirmed refusal", err)
		}
		if got, found, err := store.backend.Get(t.Context(), store.key); err != nil || !found || string(got) != unreadable {
			t.Fatalf("discard changed the unreadable approval, err = %v", err)
		}
	}
}

func TestPreparedCodexStoreRefusesChangedDataAlias(t *testing.T) {
	ctx := t.Context()
	app := testApp(t, nil)
	first, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	second := t.TempDir()
	alias := filepath.Join(t.TempDir(), "data")
	if err := os.Symlink(first, alias); err != nil {
		t.Fatal(err)
	}
	app.Paths.DataDir = alias
	store, held, err := app.lockPreparedCodexStore(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	defer store.close()
	if err := store.backend.Set(ctx, store.key, []byte("fixture-approval")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(second, alias); err != nil {
		t.Fatal(err)
	}
	other, err := app.preparedCodexStore("main")
	if err != nil || other.key == store.key {
		t.Fatal("the fixture needs two distinct approval keys")
	}
	if err := other.backend.Set(ctx, other.key, []byte("second-fixture-approval")); err != nil {
		t.Fatal(err)
	}
	if err := store.delete(ctx); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("delete after retargeting = %v, want a refusal", err)
	}
	for _, current := range []preparedCodexStore{store, other} {
		if _, found, err := current.backend.Get(ctx, current.key); err != nil || !found {
			t.Fatal("the refusal removed a stored approval")
		}
	}
}

func TestPreparedCodexReloginKeepsTheCurrentLoginUntilApply(t *testing.T) {
	applySaved := func(ctx context.Context, app *App, opts commonOpts, name string) int {
		return runPreparedCodexRelogin(ctx, app, opts, name, constants.ReloginApply)
	}
	for _, test := range []struct {
		name         string
		action       string
		exit         int
		initialApply func(context.Context, *App, commonOpts, string) int
	}{
		{"apply after closing clients", constants.ReloginApply, constants.ExitOK, applySaved},
		{"apply after server directory disappears", constants.ReloginApply, constants.ExitOK, nil},
		{"named update after closing clients", constants.ReloginApply, constants.ExitOK, runManagedCodexRelogin},
		{"changed live credential", constants.ReloginApply, constants.ExitUnsafeRefused, nil},
		{"expired preparation", constants.ReloginApply, constants.ExitUnsafeRefused, nil},
		{"expires during preservation", constants.ReloginApply, constants.ExitUnsafeRefused, nil},
		{"superseded during preservation", constants.ReloginApply, constants.ExitUnsafeRefused, nil},
		{"discard while in use", constants.ReloginDiscard, constants.ExitOK, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			app := testApp(t, nil)
			configureBrowserVerificationFixture(t, app)
			writeFile(t, app.ConfigPath, fixtureMappedChromeConfig)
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
			if err != nil || report.Status != constants.ReloginStatusPrepared || !validDedicatedChromeHex(report.PreparedID, 16) {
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
			if test.name == "apply after server directory disappears" {
				socket, _ := seedMissingCodexRuntime(t, home)
				app.codexSocketUnusedForTest = func(_ context.Context, target, _ string) bool {
					return target == socket
				}
			}
			if test.initialApply != nil {
				backend := testBackend(t, app)
				key, err := app.preparedCodexSecretKey("main")
				if err != nil {
					t.Fatal(err)
				}
				opts := commonOpts{Format: formatJSON}
				assertFailure := func(ctx context.Context, wantExit int, reason string) errorReport {
					t.Helper()
					exit, raw := captureStdout(t, func() int { return test.initialApply(ctx, app, opts, "main") })
					mustExit(t, wantExit, exit, raw)
					reply := decodeReport[errorReport](t, raw, "error_report")
					if reply.ErrorCode != constants.ErrorCode(wantExit) ||
						reply.Reason != reason || strings.Contains(raw, "fixture-new-token") {
						t.Fatal("apply did not report the expected redacted failure")
					}
					assertLive(old)
					if _, found, err := backend.Get(t.Context(), key); err != nil || !found {
						t.Fatal("failed idle apply did not retain the approval")
					}
					return reply
				}
				if test.name == "apply after closing clients" {
					id := strings.Repeat("0", 32)
					if report.PreparedID == id {
						id = strings.Repeat("1", 32)
					}
					stale := context.WithValue(t.Context(), reviewedPreparedCodexLoginKey{}, id)
					assertFailure(stale, constants.ExitUnsafeRefused, constants.ReloginReasonBrowserProfileChanged)

					commitLock, err := lock.Acquire(home, "auth.json")
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(commitLock.Release)
					assertFailure(t.Context(), constants.ExitLockBusy, "")
					commitLock.Release()
				}
				app.backendForTest = preparedReadFailure{Backend: backend, key: key}
				assertFailure(t.Context(), constants.ExitSecretStore, constants.ReloginReasonPreparedRetryable)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				app.backendForTest = preservationWriteObserver{Backend: backend, observe: cancel}
				assertFailure(ctx, constants.ExitCancelled, constants.ReloginReasonPreparedRetryable)
				app.backendForTest = nil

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
						t.Fatalf("idle write recovery receipt: present=%t load=%v payload_matches=%t error=%q", reply.PreservationID != "", err, bytes.Equal(payload, old), reply.Message)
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
			if test.name == "superseded during preservation" {
				store, err := app.preparedCodexStore("main")
				if err != nil {
					t.Fatal(err)
				}
				replacement, err := store.read(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				replacement.PreparedID = strings.Repeat("a", 32)
				if replacement.PreparedID == report.PreparedID {
					replacement.PreparedID = strings.Repeat("b", 32)
				}
				payload, err := json.Marshal(replacement)
				if err != nil {
					t.Fatal(err)
				}
				app.backendForTest = preservationWriteObserver{Backend: store.backend, observe: func() {
					if err := store.set(t.Context(), payload); err != nil {
						t.Fatal(err)
					}
				}}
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
	for _, operation := range []string{"failed rename", "rename", "remove", "remove leftovers"} {
		t.Run(operation, func(t *testing.T) {
			app := testApp(t, nil)
			ctx := t.Context()
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			key, err := app.preparedCodexSecretKey("main")
			if err != nil {
				t.Fatal(err)
			}
			ordinary, err := app.preparedCodexSecretKeyForScope("main", true)
			if err != nil || ordinary == key {
				t.Fatalf("ordinary approval must have a distinct key: %v", err)
			}
			backend := testBackend(t, app)
			for _, pending := range []string{key, ordinary} {
				if err := backend.Set(ctx, pending, []byte("pending fixture")); err != nil {
					t.Fatal(err)
				}
			}

			opts := commonOpts{Format: formatText}
			switch operation {
			case "remove leftovers":
				if err := os.RemoveAll(app.Paths.AccountDir(constants.ToolCodex, "main")); err != nil {
					t.Fatal(err)
				}
				fallthrough
			case "remove":
				_, err = buildAccountRm(ctx, app, opts, constants.ToolCodex, "main", true)
			default:
				if operation == "failed rename" {
					app.backendForTest = setFailBackend{Backend: backend, failFor: "/side/"}
				}
				_, err = buildAccountRename(ctx, app, opts, constants.ToolCodex, "main", "side")
			}
			wantRetained := operation == "failed rename"
			if (err != nil) != wantRetained {
				t.Fatalf("%s: unexpected result %v", operation, err)
			}
			for _, pending := range []string{key, ordinary} {
				if _, found, err := backend.Get(ctx, pending); err != nil || found != wantRetained {
					t.Fatalf("preparation found = %v, error = %v, want found = %v", found, err, wantRetained)
				}
			}
		})
	}
}

func TestPreparedCodexReloginRejectsIncompatibleArguments(t *testing.T) {
	for _, args := range [][]string{
		{"codex", "--browser-login", "apply"},
		{"codex", "main", "--browser-login", "apply", "--scope", "directory"},
		{"codex", "main", "--browser-login", "apply:", "--json"},
		{"codex", "main", "--browser-login", "apply:wrong", "--json"},
		{"codex", "main", "--browser-login", "apply", "--dry-run"},
		{"codex", "main", "--browser-login", "apply", "--verify-browser"},
	} {
		code, out := captureStdout(t, func() int {
			return cmdRelogin(t.Context(), append(args, "--json"), testNewApp)
		})
		mustExit(t, constants.ExitUsage, code, out)
	}
}
