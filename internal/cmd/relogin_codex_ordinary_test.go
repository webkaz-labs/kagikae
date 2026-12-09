package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
)

func TestOrdinaryCodexBrowserLoginStagesSeparateApproval(t *testing.T) {
	ctx := t.Context()
	app, livePath, saved, live := ordinaryCodexBrowserLoginFixture(t)
	invoke := func(action ...string) (int, string) {
		return captureStdout(t, func() int {
			args := append([]string{"codex", "main", "--scope", "global", "--json"}, action...)
			return cmdRelogin(ctx, args, func(string) *App { return app })
		})
	}
	backend := app.backendForTest
	previewBackend := &countingBackend{Backend: testBackend(t, app), gets: map[string]int{}}
	app.backendForTest = previewBackend
	exit, raw := invoke("--dry-run")
	app.backendForTest = backend
	mustExit(t, constants.ExitOK, exit, raw)
	if len(previewBackend.gets) != 0 {
		t.Fatal("ordinary preview read the credential backend")
	}
	for _, name := range []string{constants.ToolCodex, lockNameState} {
		if _, err := os.Lstat(lock.Path(app.Paths.LocksDir(), name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("ordinary preview created a lock: %v", err)
		}
	}
	var preview reloginPreview
	if err := json.Unmarshal([]byte(raw), &preview); err != nil || preview.Scope != constants.ReloginScopeGlobal ||
		!validDedicatedChromeHex(preview.ChromeReviewID, 32) || preview.ApplySupported || preview.ChromeProfile == nil ||
		preview.ChromeProfile.Directory != "Profile 2" {
		t.Fatalf("ordinary preview did not report the reviewed Chrome selection and apply availability, decode err = %v", err)
	}
	getenv := app.Env.Getenv
	app.Env.Getenv = func(name string) string {
		if name == reviewedChromeProfileEnv {
			return preview.ChromeReviewID
		}
		return getenv(name)
	}

	managed, err := app.preparedCodexStore("main")
	if err != nil {
		t.Fatal(err)
	}
	managedRaw, err := json.Marshal(preparedCodexLogin{
		PreparedID: strings.Repeat("a", 32), ExpiresAt: app.Now().Add(time.Hour), Credential: saved,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := managed.set(ctx, managedRaw); err != nil {
		t.Fatal(err)
	}
	ordinary, err := app.preparedCodexStoreForScope("main", true)
	if err != nil {
		t.Fatal(err)
	}
	exit, raw = invoke("--browser-login", "apply")
	mustExit(t, constants.ExitNotFound, exit, raw)
	if !strings.Contains(raw, `"reason": "prepared_login_unavailable"`) ||
		!strings.Contains(raw, "--scope global --browser-login prepare") {
		t.Fatal("missing approval did not suggest the ordinary preparation command")
	}

	const newRefresh = "fixture-approved-refresh"
	newLogin := runningCodexLoginFixture(app.Now(), app.Now().Add(time.Hour), "approved-grant", newRefresh)
	stage := ordinaryCodexStagingFixture(t, app, newLogin)
	report, err := app.ordinaryCodexBrowserLogin(ctx, "main", constants.ReloginPrepare, stage)
	if err != nil || report.Scope != constants.ReloginScopeGlobal || report.Status != constants.ReloginStatusPrepared ||
		!validDedicatedChromeHex(report.PreparedID, 16) || report.PreservationID != "" {
		t.Fatalf("ordinary prepare report = %+v, err = %v", report, err)
	}
	pending, err := ordinary.read(ctx)
	if err != nil || pending.PreparedID != report.PreparedID || !pending.ExpiresAt.Equal(app.Now().Add(30*time.Minute)) ||
		pending.BrowserReview != preview.ChromeReviewID || !bytes.Equal(pending.Credential, newLogin) {
		t.Fatalf("ordinary approval did not retain the reviewed selection, ID and deadline, err = %v", err)
	}
	assertLiveAndSaved := func() {
		t.Helper()
		if got := readFile(t, livePath); got != string(live) || !bytes.Equal(app.codexBrowserCapture(ctx, "main"), saved) {
			t.Fatal("the ordinary live login or its saved capture changed")
		}
	}
	assertLiveAndSaved()
	pendingRaw, found, err := ordinary.backend.Get(ctx, ordinary.key)
	if err != nil || !found {
		t.Fatalf("ordinary approval missing, err = %v", err)
	}
	exit, raw = invoke("--browser-login", "apply:"+report.PreparedID)
	mustExit(t, constants.ExitUnsafeRefused, exit, raw)
	var refusal errorReport
	if err := json.Unmarshal([]byte(raw), &refusal); err != nil || refusal.OK ||
		refusal.Reason != constants.ReloginReasonOrdinaryApplyPending || strings.Contains(raw, newRefresh) {
		t.Fatalf("unexpected ordinary apply refusal, reason = %q, decode err = %v", refusal.Reason, err)
	}
	if got, found, err := ordinary.backend.Get(ctx, ordinary.key); err != nil || !found || !bytes.Equal(got, pendingRaw) {
		t.Fatalf("refused apply changed the ordinary approval, err = %v", err)
	}
	assertLiveAndSaved()

	// A stale client's ID cannot remove the approval saved now.
	exit, raw = invoke("--browser-login", constants.ReloginDiscard+":"+strings.Repeat("b", 32))
	mustExit(t, constants.ExitUnsafeRefused, exit, raw)
	if err := json.Unmarshal([]byte(raw), &refusal); err != nil || refusal.Reason != constants.ReloginReasonPreparedChanged {
		t.Fatalf("stale discard did not report a different approval, reason = %q, decode err = %v", refusal.Reason, err)
	}
	if got, found, err := ordinary.backend.Get(ctx, ordinary.key); err != nil || !found || !bytes.Equal(got, pendingRaw) {
		t.Fatalf("stale discard changed the ordinary approval, err = %v", err)
	}
	exit, raw = invoke("--browser-login", constants.ReloginDiscard+":"+report.PreparedID)
	mustExit(t, constants.ExitOK, exit, raw)
	if !strings.Contains(raw, `"status": "discarded"`) || !strings.Contains(raw, `"scope": "global"`) {
		t.Fatalf("reviewed discard did not report the discarded ordinary approval: %s", raw)
	}
	if got, found, err := managed.backend.Get(ctx, managed.key); err != nil || !found || !bytes.Equal(got, managedRaw) {
		t.Fatalf("ordinary approval operations changed the managed approval, err = %v", err)
	}
	// Repeating a discard whose response was lost reports the absence.
	exit, raw = invoke("--browser-login", constants.ReloginDiscard+":"+report.PreparedID)
	mustExit(t, constants.ExitNotFound, exit, raw)
	if err := json.Unmarshal([]byte(raw), &refusal); err != nil || refusal.Reason != constants.ReloginReasonPreparedUnavailable {
		t.Fatalf("repeated discard did not report the missing approval, reason = %q, decode err = %v", refusal.Reason, err)
	}
	exit, raw = invoke("--browser-login", constants.ReloginDiscard)
	mustExit(t, constants.ExitOK, exit, raw)
	if got, found, err := managed.backend.Get(ctx, managed.key); err != nil || !found || !bytes.Equal(got, managedRaw) {
		t.Fatalf("ordinary approval operations changed the managed approval, err = %v", err)
	}
	if _, err := ordinary.read(ctx); exitOf(err) != constants.ExitNotFound {
		t.Fatalf("ordinary approval still available after discard, err = %v", err)
	}
	assertLiveAndSaved()
}

func TestOrdinaryCodexBrowserLoginRefusesCopiesAndChangedTarget(t *testing.T) {
	for _, tc := range []struct {
		name, grant, refresh           string
		changeLive, changeSavedCapture bool
	}{
		{name: "same user with the live grant", grant: "live-grant", refresh: "fixture-rotated-refresh"},
		{name: "same user with the saved refresh token", grant: "approved-grant", refresh: "fixture-saved-refresh"},
		{name: "live changes after browser verification", grant: "approved-grant", refresh: "fixture-approved-refresh", changeLive: true},
		{name: "capture changes after browser verification", grant: "approved-grant", refresh: "fixture-approved-refresh", changeSavedCapture: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			app, livePath, saved, live := ordinaryCodexBrowserLoginFixture(t)
			approved := runningCodexLoginFixture(app.Now(), app.Now().Add(time.Hour), tc.grant, tc.refresh)
			replacement := runningCodexLoginFixture(app.Now(), app.Now().Add(time.Hour), "replacement-grant", "fixture-replacement-refresh")
			stage := ordinaryCodexStagingFixture(t, app, approved)
			verified := false
			_, err := app.ordinaryCodexBrowserLogin(ctx, "main", constants.ReloginPrepare, func(ctx context.Context, name string) (managedBrowserCredential, error) {
				result, err := stage(ctx, name)
				if err != nil {
					return result, err
				}
				verified = true
				if tc.changeLive {
					writeFile(t, livePath, string(replacement))
					live = replacement
				}
				if tc.changeSavedCapture {
					ref := account.SecretRef(constants.ToolCodex, "main", "auth")
					if err := testBackend(t, app).Set(ctx, ref, replacement); err != nil {
						t.Fatal(err)
					}
					saved = replacement
				}
				return result, nil
			})
			var refusal *cmdError
			if !verified || exitOf(err) != constants.ExitUnsafeRefused || !errors.As(err, &refusal) ||
				refusal.reason != constants.ReloginReasonPreparedUnavailable {
				t.Fatalf("prepare did not refuse after successful browser verification, verified = %t, err = %v", verified, err)
			}
			ordinary, err := app.preparedCodexStoreForScope("main", true)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ordinary.read(ctx); exitOf(err) != constants.ExitNotFound {
				t.Fatalf("refused approval was staged, err = %v", err)
			}
			if got := readFile(t, livePath); got != string(live) || !bytes.Equal(app.codexBrowserCapture(ctx, "main"), saved) {
				t.Fatal("the ordinary live login or its saved capture changed after refusal")
			}
		})
	}
}

func TestOrdinaryCodexBrowserLoginReportsUnconfirmedPreparation(t *testing.T) {
	ctx := t.Context()
	app, livePath, saved, _ := ordinaryCodexBrowserLoginFixture(t)
	const approvedRefresh = "fixture-approved-refresh"
	approved := runningCodexLoginFixture(app.Now(), app.Now().Add(time.Hour), "approved-grant", approvedRefresh)
	rotated := runningCodexLoginFixture(app.Now(), app.Now().Add(time.Hour), "live-grant", "fixture-rotated-refresh")
	ordinary, err := app.preparedCodexStoreForScope("main", true)
	if err != nil {
		t.Fatal(err)
	}
	app.backendForTest = approvalSetObserver{Backend: ordinary.backend, key: ordinary.key, onSet: func() {
		writeFile(t, livePath, string(rotated))
	}}
	_, err = app.ordinaryCodexBrowserLogin(ctx, "main", constants.ReloginPrepare, ordinaryCodexStagingFixture(t, app, approved))
	exit, raw := captureStdout(t, func() int { return finish(commonOpts{Format: formatJSON}, err) })
	mustExit(t, constants.ExitSecretStore, exit, raw)
	var refusal errorReport
	if err := json.Unmarshal([]byte(raw), &refusal); err != nil || refusal.OK ||
		refusal.Reason != "ordinary_login_preparation_unconfirmed" ||
		!strings.Contains(refusal.Message, "--scope global --browser-login discard") || strings.Contains(raw, approvedRefresh) {
		t.Fatalf("wrong unconfirmed preparation report, reason = %q, decode err = %v", refusal.Reason, err)
	}
	pending, err := ordinary.read(ctx)
	if err != nil || !bytes.Equal(pending.Credential, approved) {
		t.Fatalf("unconfirmed preparation lost the staged approval, err = %v", err)
	}
	if readFile(t, livePath) != string(rotated) || !bytes.Equal(app.codexBrowserCapture(ctx, "main"), saved) {
		t.Fatal("unconfirmed preparation changed live or captured credentials")
	}
}

type approvalSetObserver struct {
	secret.Backend
	key   string
	onSet func()
}

func (b approvalSetObserver) Set(ctx context.Context, key string, value []byte) error {
	if err := b.Backend.Set(ctx, key, value); err != nil {
		return err
	}
	if key == b.key {
		b.onSet()
	}
	return nil
}

func ordinaryCodexBrowserLoginFixture(t *testing.T) (app *App, livePath string, saved, live []byte) {
	t.Helper()
	app = newQuotaSourceApp(t, map[string]string{"PATH": "/fixture/bin"})
	configureBrowserVerificationFixture(t, app)
	writeConfigFile(t, app, fixtureMappedChromeConfig)
	captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
	saved = runningCodexLoginFixture(app.Now(), app.Now().Add(time.Hour), "saved-grant", "fixture-saved-refresh")
	live = runningCodexLoginFixture(app.Now(), app.Now().Add(time.Hour), "live-grant", "fixture-live-refresh")
	ref := account.SecretRef(constants.ToolCodex, "main", "auth")
	if err := testBackend(t, app).Set(t.Context(), ref, saved); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(app.Paths.StateFile(), &state.State{
		SchemaVersion: constants.SchemaVersion,
		Active:        map[string]string{constants.ToolCodex: "main"},
	}); err != nil {
		t.Fatal(err)
	}
	livePath = filepath.Join(app.Env.Home, ".codex", "auth.json")
	writeFile(t, livePath, string(live))
	return app, livePath, saved, live
}

func ordinaryCodexStagingFixture(t *testing.T, app *App, approved []byte) codexBrowserStaging {
	t.Helper()
	var workdir string
	t.Cleanup(func() {
		if _, err := os.Lstat(workdir); workdir == "" || !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the isolated browser fixture did not run or its temporary store survived, err = %v", err)
		}
	})
	return app.codexBrowserStager(func(_ context.Context, binary, root string, env []string, _ func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
		workdir = root
		isolatedHome := filepath.Join(root, "codex")
		if binary != "/fixture/bin/codex" || root == app.Env.Home ||
			!slices.Contains(env, "HOME="+root) || !slices.Contains(env, "CODEX_HOME="+isolatedHome) {
			t.Fatal("the browser verification fixture did not get the isolated Codex home")
		}
		writeFile(t, filepath.Join(isolatedHome, "auth.json"), string(approved))
		user, _ := adapter.NewResidentAccount(officialQuotaFixtureUser)
		workspace, _ := adapter.NewResidentAccount(officialQuotaFixtureWorkspace)
		return codex.OfficialQuotaPrincipal{User: user, Workspace: workspace}, nil
	}, true)
}
