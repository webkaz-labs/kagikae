package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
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

// A repeated prepare, as after a CLI or Desktop restart, keeps the saved
// approval while everything it was approved for still holds. Anything else
// starts the intentional prepare, which replaces it after a new approval.
func TestOrdinaryCodexPrepareKeepsMatchingApproval(t *testing.T) {
	type prepared struct {
		app      *App
		livePath string
		ordinary preparedCodexStore
		first    managedCodexReloginReport
		pending  preparedCodexLogin
		raw      []byte
	}
	setup := func(t *testing.T) prepared {
		t.Helper()
		ctx := t.Context()
		app, livePath, _, _ := ordinaryCodexBrowserLoginFixture(t)
		reviewOrdinaryCodexChromeForTest(t, app)
		now := app.Now()
		app.Now = func() time.Time { return now }
		approved := runningCodexLoginFixture(now, now.Add(time.Hour), "approved-grant", "fixture-approved-refresh")
		first, err := app.ordinaryCodexBrowserLogin(ctx, "main", constants.ReloginPrepare, ordinaryCodexStagingFixture(t, app, approved))
		if err != nil || !first.ExpiresAt.Equal(now.Add(30*time.Minute)) || first.retained {
			t.Fatalf("first prepare = %+v, err = %v", first, err)
		}
		ordinary, err := app.preparedCodexStoreForScope("main", true)
		if err != nil {
			t.Fatal(err)
		}
		pending, err := ordinary.read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		raw, _, err := ordinary.backend.Get(ctx, ordinary.key)
		if err != nil {
			t.Fatal(err)
		}
		return prepared{app: app, livePath: livePath, ordinary: ordinary, first: first, pending: pending, raw: raw}
	}

	t.Run("unchanged approval keeps its ID and deadline without Chrome", func(t *testing.T) {
		p := setup(t)
		later := p.app.Now().Add(20 * time.Minute)
		p.app.Now = func() time.Time { return later }
		backend := p.app.backendForTest
		previewBackend := &countingBackend{Backend: testBackend(t, p.app), gets: map[string]int{}}
		p.app.backendForTest = previewBackend
		exit, raw := captureStdout(t, func() int {
			return cmdRelogin(t.Context(), []string{"codex", "main", "--scope", "global", "--dry-run", "--json"}, func(string) *App { return p.app })
		})
		p.app.backendForTest = backend
		mustExit(t, constants.ExitOK, exit, raw)
		if len(previewBackend.gets) != 0 {
			t.Fatal("the preview read the secret store")
		}
		// The command builds the real browser stager; reaching it fails the test.
		exit, raw = captureStdout(t, func() int {
			return cmdRelogin(t.Context(), []string{"codex", "main", "--scope", "global", "--json", "--browser-login", "prepare"}, func(string) *App { return p.app })
		})
		mustExit(t, constants.ExitOK, exit, raw)
		var report managedCodexReloginReport
		if err := json.Unmarshal([]byte(raw), &report); err != nil || report.Status != constants.ReloginStatusPrepared ||
			report.Scope != constants.ReloginScopeGlobal || report.PreparedID != p.first.PreparedID ||
			!report.ExpiresAt.Equal(p.pending.ExpiresAt) || strings.Contains(raw, "fixture-approved-refresh") {
			t.Fatalf("repeated prepare did not keep the approval: %s, decode err = %v", raw, err)
		}
		if got, _, err := p.ordinary.backend.Get(t.Context(), p.ordinary.key); err != nil || !bytes.Equal(got, p.raw) {
			t.Fatalf("repeated prepare rewrote the approval, err = %v", err)
		}
		exit, raw = captureStdout(t, func() int {
			return cmdRelogin(t.Context(), []string{"codex", "main", "--scope", "global", "--json", "--browser-login", "apply:" + p.first.PreparedID}, func(string) *App { return p.app })
		})
		mustExit(t, constants.ExitUnsafeRefused, exit, raw)
		if !strings.Contains(raw, constants.ReloginReasonOrdinaryApplyPending) {
			t.Fatalf("the kept approval is not awaiting application: %s", raw)
		}
	})

	// A busy capture or state lock, before the target check or during reuse, is
	// reported as lock_busy without Chrome and leaves the approval in place.
	for _, tc := range []struct {
		name, lock, action string
		atReuse, malformed bool
	}{
		{name: "state lock before the target check", lock: lockNameState, action: constants.ReloginPrepare},
		{name: "capture lock before the target check", lock: constants.ToolCodex, action: constants.ReloginPrepare},
		{name: "state lock before the apply check", lock: lockNameState, action: constants.ReloginApply},
		{name: "state lock during reuse", lock: lockNameState, action: constants.ReloginPrepare, atReuse: true},
		{name: "capture lock during reuse", lock: constants.ToolCodex, action: constants.ReloginPrepare, atReuse: true},
		{name: "state lock during malformed approval read", lock: lockNameState, action: constants.ReloginPrepare, atReuse: true, malformed: true},
	} {
		t.Run("busy "+tc.name, func(t *testing.T) {
			p := setup(t)
			if tc.malformed {
				p.raw = []byte("{")
				if err := p.ordinary.backend.Set(t.Context(), p.ordinary.key, p.raw); err != nil {
					t.Fatal(err)
				}
			}
			var writer *lock.Lock
			hold := func() {
				if writer == nil {
					var err error
					if writer, err = lock.Acquire(p.app.Paths.LocksDir(), tc.lock); err != nil {
						t.Fatal(err)
					}
				}
			}
			t.Cleanup(func() {
				if writer != nil {
					writer.Release()
				}
			})
			if tc.atReuse {
				p.app.backendForTest = approvalGetObserver{Backend: testBackend(t, p.app), onGet: func(key string) {
					if key == p.ordinary.key {
						hold()
					}
				}}
			} else {
				hold()
			}
			_, err := p.app.ordinaryCodexBrowserLogin(t.Context(), "main", tc.action, func(context.Context, string) (managedBrowserCredential, error) {
				t.Fatal("a busy lock started a new approval")
				return managedBrowserCredential{}, nil
			})
			if exitOf(err) != constants.ExitLockBusy {
				t.Fatalf("err = %v, want lock_busy", err)
			}
			writer.Release()
			writer = nil
			if got, _, err := p.ordinary.backend.Get(t.Context(), p.ordinary.key); err != nil || !bytes.Equal(got, p.raw) {
				t.Fatalf("the approval changed, err = %v", err)
			}
		})
	}

	// The deadline and the Chrome review are checked after the capture read, so
	// a change during that read cannot return the earlier approval's ID.
	for _, tc := range []struct {
		name          string
		change        func(t *testing.T, p prepared)
		reviewRefused bool
	}{
		{name: "clock passes the deadline", change: func(t *testing.T, p prepared) {
			expired := p.pending.ExpiresAt
			p.app.Now = func() time.Time { return expired }
		}},
		{name: "Chrome profile mapping changes", change: func(t *testing.T, p prepared) {
			writeFile(t, p.app.ConfigPath, strings.Replace(fixtureMappedChromeConfig, "Profile 2", "Profile 3", 1))
		}, reviewRefused: true},
	} {
		t.Run(tc.name+" during the capture read", func(t *testing.T) {
			p := setup(t)
			capture := account.SecretRef(constants.ToolCodex, "main", "auth")
			armed, changed := false, false
			p.app.backendForTest = approvalGetObserver{Backend: testBackend(t, p.app), onGet: func(key string) {
				switch {
				case key == p.ordinary.key:
					armed = true
				case key == capture && armed && !changed:
					changed = true
					tc.change(t, p)
				}
			}}
			// Reaching the browser stage shows that the intentional prepare took over.
			errNewApproval := errors.New("fixture: new approval requested")
			report, err := p.app.ordinaryCodexBrowserLogin(t.Context(), "main", constants.ReloginPrepare, func(context.Context, string) (managedBrowserCredential, error) {
				return managedBrowserCredential{}, errNewApproval
			})
			// A profile that left the explicit review refuses before Chrome opens.
			var refusal *cmdError
			refused := errors.As(err, &refusal) && refusal.reason == constants.ReloginReasonBrowserProfileChanged
			if !changed || tc.reviewRefused != refused || !tc.reviewRefused && !errors.Is(err, errNewApproval) ||
				report.PreparedID != "" || report.retained {
				t.Fatalf("a change during the capture read returned the earlier approval, report = %+v, err = %v", report, err)
			}
		})
	}

	// A configuration that moves from the reviewed profile A to the approval's
	// profile B while kae reads the secret store cannot select B's approval:
	// the explicit review refuses before Chrome opens.
	for _, slowKey := range []string{"approval", "capture"} {
		t.Run("reviewed profile replaced during the "+slowKey+" read", func(t *testing.T) {
			p := setup(t)
			profileB := strings.Replace(fixtureMappedChromeConfig, "Profile 2", "Profile 3", 1)
			if err := os.MkdirAll(filepath.Join(p.app.Env.Home, "Library", "Application Support", "Google", "Chrome", "Profile 3"), 0o700); err != nil {
				t.Fatal(err)
			}
			profileA := readFile(t, p.app.ConfigPath)
			writeConfigFile(t, p.app, profileB)
			p.pending.BrowserReview = previewOrdinaryCodexChromeReviewForTest(t, p.app)
			writeConfigFile(t, p.app, profileA)
			if !validDedicatedChromeHex(p.pending.BrowserReview, 32) || p.pending.BrowserReview == p.app.Env.Getenv(reviewedChromeProfileEnv) {
				t.Fatalf("the fixture did not give profile B its own review: %q vs %q", p.pending.BrowserReview, p.app.Env.Getenv(reviewedChromeProfileEnv))
			}
			setOrdinaryApprovalForTest(t, p.ordinary, p.pending)
			slow := p.ordinary.key
			if slowKey == "capture" {
				slow = account.SecretRef(constants.ToolCodex, "main", "auth")
			}
			armed, changed := slowKey == "approval", false
			p.app.backendForTest = approvalGetObserver{Backend: testBackend(t, p.app), onGet: func(key string) {
				if key == p.ordinary.key {
					armed = true
				}
				if key == slow && armed && !changed {
					changed = true
					writeFile(t, p.app.ConfigPath, profileB)
				}
			}}
			report, err := p.app.ordinaryCodexBrowserLogin(t.Context(), "main", constants.ReloginPrepare, func(context.Context, string) (managedBrowserCredential, error) {
				t.Fatal("a replaced reviewed profile opened Chrome")
				return managedBrowserCredential{}, nil
			})
			var refusal *cmdError
			if !changed || !errors.As(err, &refusal) || refusal.reason != constants.ReloginReasonBrowserProfileChanged ||
				report.PreparedID != "" || report.retained {
				t.Fatalf("report = %+v, err = %v", report, err)
			}
		})
	}

	for _, tc := range []struct {
		name   string
		change func(t *testing.T, p prepared)
	}{
		{name: "expired", change: func(t *testing.T, p prepared) {
			expired := p.pending.ExpiresAt
			p.app.Now = func() time.Time { return expired }
		}},
		{name: "live login changed", change: func(t *testing.T, p prepared) {
			now := p.app.Now()
			writeFile(t, p.livePath, string(runningCodexLoginFixture(now, now.Add(time.Hour), "live-grant", "fixture-rotated-refresh")))
		}},
		{name: "another Chrome review", change: func(t *testing.T, p prepared) {
			p.pending.BrowserReview = strings.Repeat("c", 32)
			setOrdinaryApprovalForTest(t, p.ordinary, p.pending)
		}},
		{name: "grant of the live login", change: func(t *testing.T, p prepared) {
			now := p.app.Now()
			p.pending.Credential = runningCodexLoginFixture(now, now.Add(time.Hour), "live-grant", "fixture-rotated-refresh")
			setOrdinaryApprovalForTest(t, p.ordinary, p.pending)
		}},
		{name: "expired credential", change: func(t *testing.T, p prepared) {
			now := p.app.Now()
			p.pending.Credential = runningCodexLoginFixture(now.Add(-2*time.Hour), now.Add(-time.Minute), "approved-grant", "fixture-approved-refresh")
			setOrdinaryApprovalForTest(t, p.ordinary, p.pending)
		}},
		{name: "another user", change: func(t *testing.T, p prepared) {
			now := p.app.Now()
			other, _ := quotaLiveLogin("user-fixture-other", "user-fixture-other", officialQuotaFixtureWorkspace, now.Add(time.Hour))
			p.pending.Credential = bytes.Replace(other, []byte(`"tokens":{`), []byte(`"tokens":{"login_owner_id":"approved-grant","refresh_token":"fixture-approved-refresh",`), 1)
			setOrdinaryApprovalForTest(t, p.ordinary, p.pending)
		}},
		{name: "invalid ID", change: func(t *testing.T, p prepared) {
			p.pending.PreparedID = "not-an-id"
			setOrdinaryApprovalForTest(t, p.ordinary, p.pending)
		}},
		{name: "unreadable approval", change: func(t *testing.T, p prepared) {
			if err := p.ordinary.backend.Set(t.Context(), p.ordinary.key, []byte("{")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name+" starts a new approval", func(t *testing.T) {
			p := setup(t)
			tc.change(t, p)
			now := p.app.Now()
			replacement := runningCodexLoginFixture(now, now.Add(time.Hour), "second-grant", "fixture-second-refresh")
			report, err := p.app.ordinaryCodexBrowserLogin(t.Context(), "main", constants.ReloginPrepare, ordinaryCodexStagingFixture(t, p.app, replacement))
			if err != nil || report.retained || report.PreparedID == p.first.PreparedID || !validDedicatedChromeHex(report.PreparedID, 16) ||
				!report.ExpiresAt.Equal(now.Add(30*time.Minute)) {
				t.Fatalf("prepare = %+v, err = %v", report, err)
			}
			if pending, err := p.ordinary.read(t.Context()); err != nil || pending.PreparedID != report.PreparedID || !bytes.Equal(pending.Credential, replacement) {
				t.Fatalf("the new approval was not saved, err = %v", err)
			}
		})
	}
}

func setOrdinaryApprovalForTest(t *testing.T, store preparedCodexStore, pending preparedCodexLogin) {
	t.Helper()
	raw, err := jsonv2.Marshal(pending)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.backend.Set(t.Context(), store.key, raw); err != nil {
		t.Fatal(err)
	}
}

// previewOrdinaryCodexChromeReviewForTest returns the Chrome review the
// ordinary preview reports for the current configuration.
func previewOrdinaryCodexChromeReviewForTest(t *testing.T, app *App) string {
	t.Helper()
	exit, raw := captureStdout(t, func() int {
		return cmdRelogin(t.Context(), []string{"codex", "main", "--scope", "global", "--dry-run", "--json"}, func(string) *App { return app })
	})
	mustExit(t, constants.ExitOK, exit, raw)
	var preview reloginPreview
	if err := json.Unmarshal([]byte(raw), &preview); err != nil {
		t.Fatalf("ordinary preview = %s, err = %v", raw, err)
	}
	return preview.ChromeReviewID
}

// reviewOrdinaryCodexChromeForTest runs the ordinary preview and passes its
// Chrome review to later commands, as Desktop and the CLI guidance do.
func reviewOrdinaryCodexChromeForTest(t *testing.T, app *App) {
	t.Helper()
	exit, raw := captureStdout(t, func() int {
		return cmdRelogin(t.Context(), []string{"codex", "main", "--scope", "global", "--dry-run", "--json"}, func(string) *App { return app })
	})
	mustExit(t, constants.ExitOK, exit, raw)
	var preview reloginPreview
	if err := json.Unmarshal([]byte(raw), &preview); err != nil || !validDedicatedChromeHex(preview.ChromeReviewID, 32) {
		t.Fatalf("ordinary preview = %s, err = %v", raw, err)
	}
	getenv := app.Env.Getenv
	app.Env.Getenv = func(name string) string {
		if name == reviewedChromeProfileEnv {
			return preview.ChromeReviewID
		}
		return getenv(name)
	}
}

type approvalGetObserver struct {
	secret.Backend
	onGet func(key string)
}

func (b approvalGetObserver) Get(ctx context.Context, key string) ([]byte, bool, error) {
	b.onGet(key)
	return b.Backend.Get(ctx, key)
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
