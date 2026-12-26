package cmd

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex/codextest"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
)

const stockBrowserFixtureOwner = "10000000-0000-4000-8000-000000000001"

// kae applies no login to a running Codex of these versions: one newer than every
// verified release, and a pre-release.
const (
	unverifiedStockVersion    = "0.999.0"
	unverifiedStockPrerelease = "0.181.0-alpha.1"
)

// unverifiedVersionOf is the version that a mode of serveStockBrowserFixture reports,
// "" for a verified one.
func unverifiedVersionOf(mode string) string {
	switch mode {
	case "unsupported":
		return unverifiedStockVersion
	case "prerelease":
		return unverifiedStockPrerelease
	}
	return ""
}

func TestPreparedCodexReloginAppliesToVerifiedStockServer(t *testing.T) {
	for _, tc := range []struct {
		name, mode string
		exit       int
		consumed   bool
	}{
		{"same owner and exact acknowledgement", "confirmed", constants.ExitOK, true},
		{"same owner on stock 0.173.0", "confirmed-0.173.0", constants.ExitOK, true},
		{"same owner on stock 0.180.0", "confirmed-0.180.0", constants.ExitOK, true},
		{"unconfirmed acknowledgement consumes approval", "stale", constants.ExitAuthMissing, true},
		{"cancellation before consumption keeps approval", "cancel-before-consume", constants.ExitCancelled, false},
		{"unsupported stock version keeps approval", "unsupported", constants.ExitLockBusy, false},
		{"pre-release keeps approval", "prerelease", constants.ExitLockBusy, false},
		{"legacy login without an owner keeps approval for idle apply", "legacy", constants.ExitLockBusy, false},
		{"stale preparation never reaches the peer", "", constants.ExitUnsafeRefused, false},
		{"changed Chrome review leaves prior login in place", "changed-chrome", constants.ExitUnsafeRefused, false},
		{"replaced approval leaves prior login in place", "changed-preparation", constants.ExitUnsafeRefused, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			app := testApp(t, nil)
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			base := app.Now()
			capture := runningCodexLoginFixture(base.Add(-2*time.Hour), base.Add(time.Hour), "saved", "fixture-saved-token")
			backend := testBackend(t, app)
			if err := backend.Set(ctx, account.SecretRef(constants.ToolCodex, "main", "auth"), capture); err != nil {
				t.Fatal(err)
			}
			oldExpiry, newExpiry := base.Add(time.Hour), base.Add(2*time.Hour)
			before := runningCodexLoginFixture(base.Add(-time.Hour), oldExpiry, stockBrowserFixtureOwner, "fixture-live-token")
			if tc.mode == "legacy" {
				var err error
				before, err = patch.DeletePointer(before, "/tokens/login_owner_id")
				if err != nil {
					t.Fatal(err)
				}
			}
			staged := runningCodexLoginFixture(base, newExpiry, "10000000-0000-4000-8000-000000000002", "fixture-replacement-token")
			_, oldAccess := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, oldExpiry)
			_, newAccess := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, newExpiry)
			home := app.codexSharedRunHome("main")
			target := filepath.Join(home, codexSharedAuthFile)
			writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
			writeFile(t, target, string(before))
			lease := holdQuotaFixtureLease(t, app, codexSharedRunLockName("main"))

			store, pending := preparedCodexFixture(t, app, capture, staged)
			if tc.mode == "" {
				pending.ExpiresAt = base
			}
			if tc.mode == "changed-chrome" {
				pending.BrowserReview = strings.Repeat("a", 64)
			}
			if tc.mode == "changed-preparation" {
				pending.PreparedID = strings.Repeat("a", 32)
			}
			savePreparedCodexFixture(t, store, pending)

			wantPeer := tc.mode != "" && tc.mode != "legacy" && tc.mode != "changed-chrome" && tc.mode != "changed-preparation"
			peer := make(chan error, 1)
			var accepts atomic.Int32
			socket, _ := wsrpctest.ServeEach(t, func(wire *wsrpctest.Peer) {
				accepts.Add(1)
				if !wantPeer {
					return
				}
				peer <- serveStockBrowserFixture(wire, tc.mode, oldAccess, newAccess, func() error {
					if _, found, err := store.backend.Get(ctx, store.key); err != nil || found {
						return errors.New("prepared login survived the native commit")
					}
					return nil
				})
			})
			mode := constants.RunConnectionTerminalLocal
			route := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), mode)
			observeOfficialQuotaFixtureTerminal(t, app, mode, runner.CodexAppServerGeneration(route, os.Getpid()))

			applyCtx := ctx
			if tc.mode == "changed-preparation" {
				applyCtx = context.WithValue(ctx, reviewedPreparedCodexLoginKey{}, strings.Repeat("b", 32))
			}
			if tc.mode == "cancel-before-consume" {
				var cancel context.CancelFunc
				applyCtx, cancel = context.WithCancel(ctx)
				defer cancel()
				app.backendForTest = preservationWriteObserver{Backend: backend, observe: cancel}
			}
			exit, stdout, stderr := captureBoth(t, func() int {
				return runPreparedCodexRelogin(applyCtx, app, commonOpts{Format: formatJSON}, "main", constants.ReloginApply)
			})
			if exit != tc.exit {
				t.Fatalf("prepared apply exit = %d, want %d", exit, tc.exit)
			}
			var report struct {
				Method         string `json:"method"`
				Status         string `json:"status"`
				PreservationID string `json:"preservation_id"`
				Reason         string `json:"reason"`
				Message        string `json:"message"`
				CodexVersion   string `json:"unverified_codex_version"`
			}
			if err := json.Unmarshal([]byte(stdout), &report); err != nil {
				t.Fatal("prepared apply did not report a JSON result")
			}
			unverified := unverifiedVersionOf(tc.mode)
			if unverified != "" {
				for _, want := range []string{"Codex " + unverified, "stays saved until " + pending.ExpiresAt.Local().Format(time.Kitchen), "kae relogin codex main --browser-login apply"} {
					if !strings.Contains(report.Message, want) {
						t.Fatalf("refusal %q does not say %q", report.Message, want)
					}
				}
			}
			if report.CodexVersion != unverified {
				t.Fatalf("unverified_codex_version = %q, want %q", report.CodexVersion, unverified)
			}
			if tc.mode == "stale" {
				noOutput := []string{oldAccess, newAccess, "fixture-live-token", "fixture-replacement-token"}
				for _, credential := range noOutput {
					if strings.Contains(stdout+stderr, credential) {
						t.Fatal("unconfirmed adoption exposed credential data")
					}
				}
				if report.Reason != constants.ReloginReasonManagedReauthUnconfirmed || report.PreservationID == "" {
					t.Fatal("unconfirmed adoption did not report its reason and preservation ID")
				}
			}
			if tc.mode == "changed-preparation" && report.Reason != constants.ReloginReasonBrowserProfileChanged {
				t.Fatal("replaced approval did not require a fresh review")
			}
			if tc.mode == "cancel-before-consume" && report.Reason != constants.ReloginReasonPreparedRetryable {
				t.Fatal("confirmed cancellation before consumption did not report a retryable reason")
			}
			if wantPeer {
				select {
				case peerErr := <-peer:
					if peerErr != nil {
						t.Fatal(peerErr)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("resident exchange did not finish")
				}
			} else if accepts.Load() != 0 {
				t.Fatal("ineligible approval initiated a resident exchange")
			}
			if _, found, err := store.backend.Get(ctx, store.key); err != nil || found == tc.consumed {
				t.Fatalf("prepared approval presence = %v, error = %v", found, err)
			}
			after := []byte(readFile(t, target))
			if !tc.consumed {
				if !bytes.Equal(after, before) || (tc.mode != "cancel-before-consume" && report.PreservationID != "") {
					t.Fatal("preflight refusal changed the managed store")
				}
				if unverified != "" {
					// The refusal names this command for after the clients closed.
					lease.Release()
					if err := os.Remove(filepath.Join(home, codexTUIReference)); err != nil {
						t.Fatal(err)
					}
					exit, stdout, _ := captureBoth(t, func() int {
						return runPreparedCodexRelogin(ctx, app, commonOpts{Format: formatJSON}, "main", constants.ReloginApply)
					})
					if exit != constants.ExitOK || !strings.Contains(stdout, `"status": "applied"`) || !strings.Contains(readFile(t, target), newAccess) {
						t.Fatalf("closing the clients did not let the approval apply: exit %d, %s", exit, stdout)
					}
				}
				return
			}
			if (report.Method == constants.ReloginMethodAppServerReauth && report.Status == constants.ReloginStatusApplied) != (tc.exit == constants.ExitOK) ||
				report.PreservationID == "" || !bytes.Contains(after, []byte(stockBrowserFixtureOwner)) ||
				!bytes.Contains(after, []byte(newAccess)) {
				t.Fatal("expected persisted owner-preserving replacement and acknowledgement-dependent status")
			}
			_, saved, err := app.preservationStore(backend).Load(ctx, report.PreservationID)
			if err != nil || !bytes.Equal(saved, before) || !bytes.Equal(app.sharedCodexCapture(ctx, "main"), capture) {
				t.Fatal("prior login or saved capture was not preserved")
			}
		})
	}
}

// preparedCodexFixture returns the unsaved approval that holds staged and applies to the
// current login of codex/main, with its store.
func preparedCodexFixture(t *testing.T, app *App, capture, staged []byte) (preparedCodexStore, preparedCodexLogin) {
	t.Helper()
	origin, spec, err := app.codexSharedStoreOrigin(t.Context(), "main")
	if err != nil {
		t.Fatal(err)
	}
	observed, err := readPreservationObservation(t.Context(), app.Env.Keychain(), origin, spec)
	if err != nil {
		t.Fatal(err)
	}
	store, err := app.preparedCodexStore("main")
	if err != nil {
		t.Fatal(err)
	}
	return store, preparedCodexLogin{
		Identity: preparedCodexIdentityOf(observed, capture), ExpiresAt: app.Now().Add(preparedCodexLoginLifetime), Credential: staged,
	}
}

func savePreparedCodexFixture(t *testing.T, store preparedCodexStore, pending preparedCodexLogin) {
	t.Helper()
	raw, err := json.Marshal(pending)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.backend.Set(t.Context(), store.key, raw); err != nil {
		t.Fatal(err)
	}
}

func TestNamedCodexReloginAppliesBrowserApprovalOnVerifiedStockServer(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode string
		exit int
	}{
		{"confirmed adoption", "confirmed", constants.ExitOK},
		{"already loaded skips forced refresh", "already-loaded", constants.ExitOK},
		{"cached owner after rejected refresh", "cached-rejected", constants.ExitOK},
		{"unsupported version stages instead", "unsupported", constants.ExitOK},
		{"pre-release stages instead", "prerelease", constants.ExitOK},
		{"absent version neither writes nor stages", "malformed", constants.ExitAuthMissing},
		{"stale cached token stops without staging", "stale", constants.ExitAuthMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			app := testApp(t, nil)
			configureBrowserVerificationFixture(t, app)
			writeFile(t, app.ConfigPath, fixtureMappedChromeConfig)
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			capture := runningCodexLoginFixture(app.Now().Add(-2*time.Hour), app.Now().Add(-time.Minute), "saved", "fixture-saved-token")
			if err := testBackend(t, app).Set(ctx, account.SecretRef(constants.ToolCodex, "main", "auth"), capture); err != nil {
				t.Fatal(err)
			}
			before := runningCodexLoginFixture(app.Now().Add(-time.Hour), app.Now().Add(-time.Minute), stockBrowserFixtureOwner, "fixture-live-token")
			stageExpiry := app.Now().Add(time.Hour)
			staged := runningCodexLoginFixture(app.Now(), stageExpiry, "10000000-0000-4000-8000-000000000002", "fixture-replacement-token")
			_, oldAccess := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, app.Now().Add(-time.Minute))
			_, newAccess := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, stageExpiry)
			expected, _ := (codex.Codex{}).CapturedQuotaPrincipal(capture)
			replacement, ok := (codex.Codex{}).ManagedBrowserReplacement(before, staged, expected, app.Now())
			if !ok {
				t.Fatal("could not construct an eligible stock browser fixture")
			}
			home := app.codexSharedRunHome("main")
			target := filepath.Join(home, codexSharedAuthFile)
			writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
			writeFile(t, target, string(before))
			holdQuotaFixtureLease(t, app, codexSharedRunLockName("main"))

			verdicts := make(chan error, 3)
			socket, _ := wsrpctest.ServeEach(t, func(peer *wsrpctest.Peer) {
				verdicts <- serveStockBrowserFixture(peer, tc.mode, oldAccess, newAccess, func() error {
					data, err := os.ReadFile(target)
					if err != nil {
						return err
					}
					if !bytes.Equal(data, replacement) {
						return errors.New("reload requested before the owner-preserving replacement was persisted")
					}
					locks, err := app.acquireLocks([]string{constants.ToolCodex})
					if err != nil {
						return fmt.Errorf("tool lock spans acknowledgement: %w", err)
					}
					releaseLocks(locks)
					return nil
				})
			})
			mode := constants.RunConnectionTerminalLocal
			route := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), mode)
			observeOfficialQuotaFixtureTerminal(t, app, mode, runner.CodexAppServerGeneration(route, os.Getpid()))

			approvals := 0
			approve := func(_ context.Context, _, temp string, _ []string, _ func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
				approvals++
				user, _ := adapter.NewResidentAccount(officialQuotaFixtureUser)
				workspace, _ := adapter.NewResidentAccount(officialQuotaFixtureWorkspace)
				return codex.OfficialQuotaPrincipal{User: user, Workspace: workspace},
					os.WriteFile(filepath.Join(temp, "codex", codexSharedAuthFile), staged, 0o600)
			}
			report, err := app.reloginManagedCodex(ctx, "main", approve)
			if exitOf(err) != tc.exit || approvals != 1 {
				t.Fatalf("relogin report = %+v, error = %v, approvals = %d", report, err, approvals)
			}
			for range 2 {
				select {
				case fixtureErr := <-verdicts:
					if fixtureErr != nil {
						t.Fatal(fixtureErr)
					}
				case <-ctx.Done():
					t.Fatal("fixture did not observe both stock exchanges")
				}
			}
			store, storeErr := app.preparedCodexStore("main")
			if storeErr != nil {
				t.Fatal(storeErr)
			}
			pending, pendingErr := store.read(ctx)
			if unverified := unverifiedVersionOf(tc.mode); unverified != "" {
				if report.Status != constants.ReloginStatusPrepared || pendingErr != nil || report.PreservationID != "" ||
					readFile(t, target) != string(before) {
					t.Fatalf("unsupported route did not retain the existing login and prepare staged approval: %+v, error = %v", report, pendingErr)
				}
				// The same command while the clients are still open keeps the approval and
				// says the same, with the deadline of the first.
				saved := app.Now()
				app.Now = func() time.Time { return saved.Add(10 * time.Minute) }
				again, err := app.reloginManagedCodex(ctx, "main", approve)
				if err != nil || approvals != 1 {
					t.Fatalf("repeated relogin: error = %v, approvals = %d", err, approvals)
				}
				if err := <-verdicts; err != nil {
					t.Fatal(err)
				}
				for _, report := range []managedCodexReloginReport{report, again} {
					_, stdout, _ := captureBoth(t, func() int { return finishManagedCodexRelogin(commonOpts{Format: formatText}, report, nil) })
					if report.UnverifiedCodexVersion != unverified || report.PreparedID != pending.PreparedID || !report.ExpiresAt.Equal(pending.ExpiresAt) ||
						!strings.Contains(stdout, "Codex "+unverified) || !strings.Contains(stdout, "run kae relogin codex main to apply it") ||
						!strings.Contains(stdout, "until "+pending.ExpiresAt.Local().Format(time.Kitchen)) {
						t.Fatalf("saved approval does not name the running version and the deadline: %+v, %q", report, stdout)
					}
				}
				return
			}
			if tc.mode == "malformed" {
				if !preparedCodexUnavailable(pendingErr) || report.PreservationID != "" || readFile(t, target) != string(before) {
					t.Fatal("ambiguous server performed a write or staged an approval")
				}
				return
			}
			if !preparedCodexUnavailable(pendingErr) || report.PreservationID == "" || readFile(t, target) != string(replacement) {
				t.Fatalf("expected guarded replacement and no automatic retry: %+v, pending error = %v", report, pendingErr)
			}
			_, saved, loadErr := app.preservationStore(testBackend(t, app)).Load(ctx, report.PreservationID)
			if loadErr != nil || !bytes.Equal(saved, before) || !bytes.Equal(app.sharedCodexCapture(ctx, "main"), capture) {
				t.Fatalf("previous login and registered capture must be retained: %v", loadErr)
			}
			exit, stdout, stderr := captureBoth(t, func() int {
				return finishManagedCodexRelogin(commonOpts{Format: formatJSON}, report, err)
			})
			if exit != tc.exit || strings.Contains(stdout+stderr, oldAccess) || strings.Contains(stdout+stderr, newAccess) {
				t.Fatal("result exposed credential data or changed the exit status")
			}
			if tc.exit == constants.ExitOK {
				if report.Method != constants.ReloginMethodAppServerReauth || report.Status != constants.ReloginStatusApplied {
					t.Fatalf("confirmed adoption was not reported: %+v", report)
				}
			} else if !strings.Contains(stdout, `"reason": "managed_reauth_unconfirmed"`) ||
				!strings.Contains(stdout, `"preservation_id": "`+report.PreservationID+`"`) {
				t.Fatalf("missing unconfirmed status or preservation receipt: %s", stdout)
			}
		})
	}
}

func serveStockBrowserFixture(peer *wsrpctest.Peer, mode, oldAccess, newAccess string, checkCommit func() error) error {
	if err := peer.Upgrade(); err != nil {
		return err
	}
	read := func() (string, error) {
		frame, err := peer.ReadFrame()
		if err != nil || frame.Op != wsrpctest.OpText {
			return "", fmt.Errorf("expected a text request: %v", err)
		}
		return string(frame.Payload), nil
	}
	expect := func(request string) error {
		got, err := read()
		if err != nil || !strings.Contains(got, request) {
			return fmt.Errorf("expected stock request %s: %v", request, err)
		}
		return nil
	}
	send := func(reply string) error { return peer.Send(wsrpctest.Text(reply)) }
	init, err := read()
	if err != nil || !strings.Contains(init, `"method":"initialize"`) {
		return errors.New("expected initialization")
	}
	hot := strings.Contains(init, `"name":"codex-backend"`)
	version := "0.172.0"
	if release, ok := strings.CutPrefix(mode, "confirmed-"); ok {
		version = release
	} else if unverified := unverifiedVersionOf(mode); unverified != "" {
		version = unverified
	}
	hello := `{"id":1,"result":` + fmt.Sprintf(codextest.RunningHelloFormat, version) + `}`
	if hot && mode == "malformed" {
		hello = `{"id":1,"result":{}}`
	}
	if err := send(hello); err != nil {
		return err
	}
	first, err := peer.ReadFrame()
	if hot && (unverifiedVersionOf(mode) != "" || mode == "malformed") && (errors.Is(err, io.EOF) || err == nil && first.Op == wsrpctest.OpClose) {
		return nil
	}
	if err != nil || first.Op != wsrpctest.OpText || !strings.Contains(string(first.Payload), `"method":"initialized"`) {
		return errors.New("expected initialized before stock request")
	}
	firstRequest, err := read()
	if err != nil {
		return err
	}
	principal := officialQuotaFixturePrincipal(officialQuotaFixtureUser)
	ownerReply := fixtureCodexActiveSession(stockBrowserFixtureOwner)
	if strings.Contains(firstRequest, `"id":7,"method":"accountSession/list"`) {
		if err := send(`{"id":7,"result":` + ownerReply + `}`); err != nil {
			return err
		}
		if err := expect(`"id":2,"method":"account/read","params":{"refreshToken":false}`); err != nil {
			return err
		}
		if err := send(`{"id":2,"result":` + principal + `}`); err != nil {
			return err
		}
		if err := expect(`"id":3,"method":"accountSession/list"`); err != nil {
			return err
		}
		if err := send(`{"id":3,"result":` + ownerReply + `}`); err != nil {
			return err
		}
		if err := expect(`"id":4,"method":"account/read","params":{"refreshToken":true}`); err != nil {
			return err
		}
		if mode == "cached-rejected" {
			return send(`{"id":4,"result":{"account":null,"requiresOpenaiAuth":true,"workspaceRouting":null}}`)
		}
		if err := send(`{"id":4,"result":` + principal + `}`); err != nil {
			return err
		}
		if err := expect(`"id":5,"method":"accountSession/list"`); err != nil {
			return err
		}
		if err := send(`{"id":5,"result":` + ownerReply + `}`); err != nil {
			return err
		}
		return nil
	}
	if strings.Contains(firstRequest, `"id":2,"method":"account/read"`) {
		return send(`{"id":2,"result":` + principal + `}`)
	}
	if unverifiedVersionOf(mode) != "" || !strings.Contains(firstRequest, `"id":2,"method":"accountSession/list"`) {
		return errors.New("unexpected stock browser-apply request")
	}
	if err := send(`{"id":2,"result":` + ownerReply + `}`); err != nil {
		return err
	}
	if mode == "cancel-before-consume" {
		frame, err := peer.ReadFrame()
		if errors.Is(err, io.EOF) || err == nil && frame.Op == wsrpctest.OpClose {
			return nil
		}
		return errors.New("cancelled apply continued to the acknowledgement request")
	}
	if err := expect(`"id":3,"method":"getAuthStatus","params":{"includeToken":true,"refreshToken":false}`); err != nil {
		return err
	}
	if err := checkCommit(); err != nil {
		return err
	}
	authStatus := func(id int, token string) string {
		return fmt.Sprintf(`{"id":%d,"result":`+codextest.RunningAuthStatusFormat+`}`, id, token)
	}
	if mode == "already-loaded" {
		if err := send(authStatus(3, newAccess)); err != nil {
			return err
		}
	} else {
		if err := send(authStatus(3, oldAccess)); err != nil {
			return err
		}
		if err := expect(`"id":4,"method":"getAuthStatus","params":{"includeToken":true,"refreshToken":true}`); err != nil {
			return err
		}
		token := newAccess
		if mode == "stale" {
			token = oldAccess
		}
		if err := send(authStatus(4, token)); err != nil {
			return err
		}
	}
	if mode == "stale" {
		frame, err := peer.ReadFrame()
		if !errors.Is(err, io.EOF) && (err != nil || frame.Op != wsrpctest.OpClose) {
			return errors.New("stale cached token did not stop the exchange")
		}
		return nil
	}
	if err := expect(`"id":5,"method":"accountSession/list"`); err != nil {
		return err
	}
	return send(`{"id":5,"result":` + ownerReply + `}`)
}
