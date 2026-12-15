package cmd

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/testutil/secrettest"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// Contract: docs/CLI.md § Watch stream. A completed scheduled tick names why
// a managed-store read could not start, without any opt-in, and keeps the
// cooldown untouched so the next tick tries again.
func TestQuotaWatchExplainsManagedStoreThatCouldNotStart(t *testing.T) {
	for _, tc := range []struct {
		name                            string
		readErr, revisionErr            error
		noClient, readerBusy, loginBusy bool
		savedExpired                    bool
		want                            string
	}{
		{name: "client could not be verified", readErr: claude.ErrQuotaClientUnavailable, want: constants.QuotaClaudeStoreClientUnavailable},
		{name: "unsupported client version", readErr: claude.ErrQuotaVersionUnsupported, want: constants.QuotaClaudeStoreClientUnavailable},
		{name: "version check timed out", readErr: claude.ErrQuotaClientTimeout, want: constants.QuotaClaudeStoreClientTimeout},
		{name: "worker refused the login Keychain item", readErr: claude.ErrStoreQuotaKeychainUnverified, want: constants.QuotaClaudeStoreKeychainUnverified},
		{name: "other failure before the client started", readErr: errors.New("quota unavailable /private/canary-path"), want: constants.QuotaClaudeStoreNotStarted},
		{name: "store read outranks an expired saved token", readErr: errors.New("quota unavailable"), savedExpired: true, want: constants.QuotaClaudeStoreNotStarted},
		{name: "executable not found", noClient: true, want: constants.QuotaClaudeStoreClientUnavailable},
		{name: "login Keychain revision unreadable", revisionErr: errors.New("item not found"), want: constants.QuotaClaudeStoreKeychainUnverified},
		{name: "earlier worker holds the read lease", readerBusy: true, want: constants.QuotaClaudeStoreReadBusy},
		{name: "re-login holds the managed-login lease", loginBusy: true, want: constants.QuotaClaudeStoreLoginBusy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, capture, _ := claudeStoreQuotaFixture(t, true)
			now := app.Now()
			app.Now = func() time.Time { return now }
			if tc.savedExpired {
				ref := account.SecretRef(constants.ToolClaude, capture.Name, credentialArtifactName(constants.ToolClaude))
				payload := endOfLifeClaudeCred(now.Add(-48*time.Hour), time.Hour, quotaTokenCanary)
				if err := testBackend(t, app).Set(t.Context(), ref, []byte(payload)); err != nil {
					t.Fatal(err)
				}
			}
			if tc.noClient {
				app.Env.LookPath = func(string) (string, error) { return "", os.ErrNotExist }
			}
			stubSettledClaudeRevision(t, now, tc.revisionErr)
			stubStoreClaudeQuota(t, func(string, string) (claude.StoreQuota, error) { return claude.StoreQuota{}, tc.readErr })
			if tc.readerBusy || tc.loginBusy {
				pinned, err := app.withCanonicalClaudeData(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				kind := claude.NativeLeasePrefix
				if tc.readerBusy {
					kind = claude.StoreQuotaLeasePrefix
				}
				held, err := pinned.acquireClaudeDataLease(t.Context(), kind, capture.Name, false, false)
				if err != nil || held == nil {
					t.Fatalf("could not hold the lease: %v", err)
				}
				t.Cleanup(held.Release)
			}
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Error("store route sent a direct provider request")
				return nil, errors.New("unexpected request")
			})}
			collector := newQuotaCollector(app)
			for tick := range 2 {
				report, samples, err := collector.tickWithUsage(t.Context(), false, nil)
				if err != nil || len(report.Accounts) != 1 || len(samples) != 0 {
					t.Fatalf("tick %d: rows=%+v samples=%d err=%v", tick, report.Accounts, len(samples), err)
				}
				row := report.Accounts[0]
				if row.State != constants.QuotaWatchUnavailable || row.UnavailableReason != tc.want || row.RequestAuthentication != "" {
					t.Fatalf("tick %d: state=%q reason=%q, want unavailable/%q", tick, row.State, row.UnavailableReason, tc.want)
				}
				now = now.Add(time.Minute)
			}
		})
	}
}

// Contract: docs/CLI.md § Watch stream, ranks 4 and 5. When the saved access
// token has expired and the managed store cannot start, the scheduled row names
// why the store could not start. Rows without a store and gap refreshes, which
// omit store reasons, still name the expiry.
func TestQuotaWatchNamesStoreReasonOverExpiredSavedToken(t *testing.T) {
	for _, tc := range []struct {
		name     string
		storeOn  bool
		noLogin  bool
		goos     string
		gapsOnly bool
		want     string
	}{
		{name: "managed store off", want: constants.QuotaClaudeStoreDisabled},
		{name: "no selected managed login", storeOn: true, noLogin: true, want: constants.QuotaClaudeStoreLoginUnavailable},
		{name: "no managed store outside macOS", storeOn: true, noLogin: true, goos: "linux", want: constants.QuotaSavedAccessExpired},
		{name: "gap refresh omits the store reason", storeOn: true, noLogin: true, gapsOnly: true, want: constants.QuotaSavedAccessExpired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, capture, home := claudeStoreQuotaFixture(t, tc.storeOn)
			now := app.Now()
			app.Now = func() time.Time { return now }
			if tc.goos != "" {
				app.Env.GOOS = tc.goos
			}
			if tc.noLogin {
				writeFile(t, filepath.Join(home, ".claude.json"), `{}`)
			}
			ref := account.SecretRef(constants.ToolClaude, capture.Name, credentialArtifactName(constants.ToolClaude))
			payload := endOfLifeClaudeCred(now.Add(-48*time.Hour), time.Hour, quotaTokenCanary)
			if err := testBackend(t, app).Set(t.Context(), ref, []byte(payload)); err != nil {
				t.Fatal(err)
			}
			stubStoreClaudeQuota(t, func(string, string) (claude.StoreQuota, error) {
				t.Error("client started without a managed store")
				return claude.StoreQuota{}, errors.New("unexpected read")
			})
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Error("expired saved token sent a provider request")
				return nil, errors.New("unexpected request")
			})}
			report, _, err := newQuotaCollector(app).collectUsage(t.Context(), false, tc.gapsOnly, nil)
			if err != nil || len(report.Accounts) != 1 {
				t.Fatalf("rows=%+v err=%v", report.Accounts, err)
			}
			if row := report.Accounts[0]; row.State != constants.QuotaWatchUnavailable || row.UnavailableReason != tc.want {
				t.Fatalf("state=%q reason=%q, want unavailable/%q", row.State, row.UnavailableReason, tc.want)
			}
		})
	}
}

// The store read itself reports why it did not start when the tick's budget
// had run out or the selected login changed before the client started.
func TestClaudeStoreQuotaReadReportsWhyItDidNotStart(t *testing.T) {
	t.Run("budget used", func(t *testing.T) {
		app, capture, _ := claudeStoreQuotaFixture(t, true)
		stubStoreClaudeQuota(t, func(string, string) (claude.StoreQuota, error) {
			t.Fatal("client started after the budget ran out")
			return claude.StoreQuota{}, nil
		})
		probe := app.claudeStoreQuotaProbe(t.Context(), capture)
		if probe == nil {
			t.Fatal("eligible registration has no store probe")
		}
		ended, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancel()
		if _, ok, started, failure := probe.read(ended); ok || started || failure != claudeStoreQuotaDeferred {
			t.Fatalf("ok=%v started=%v failure=%d", ok, started, failure)
		}
	})
	t.Run("login removed", func(t *testing.T) {
		app, capture, home := claudeStoreQuotaFixture(t, true)
		stubStoreClaudeQuota(t, func(string, string) (claude.StoreQuota, error) {
			t.Fatal("client started without a selected login")
			return claude.StoreQuota{}, nil
		})
		probe := app.claudeStoreQuotaProbe(t.Context(), capture)
		if probe == nil {
			t.Fatal("eligible registration has no store probe")
		}
		writeFile(t, filepath.Join(home, ".claude.json"), `{}`)
		if _, ok, started, failure := probe.read(t.Context()); ok || started || failure != claudeStoreQuotaLoginUnavailable {
			t.Fatalf("ok=%v started=%v failure=%d", ok, started, failure)
		}
	})
	// The selection now names another account, so no verified managed login
	// belongs to the registration.
	t.Run("another account selected", func(t *testing.T) {
		app, capture, home := claudeStoreQuotaFixture(t, true)
		now := app.Now()
		stubSettledClaudeRevision(t, now, nil)
		stubStoreClaudeQuota(t, func(string, string) (claude.StoreQuota, error) {
			t.Fatal("client started for another owner")
			return claude.StoreQuota{}, nil
		})
		probe := app.claudeStoreQuotaProbe(t.Context(), capture)
		if probe == nil {
			t.Fatal("eligible registration has no store probe")
		}
		writeFile(t, filepath.Join(home, ".claude.json"), `{"oauthAccount":`+claudeOAuthAccount("fixture-side", "you@example.com")+`}`)
		if _, ok, started, failure := probe.read(t.Context()); ok || started || failure != claudeStoreQuotaLoginUnavailable {
			t.Fatalf("ok=%v started=%v failure=%d", ok, started, failure)
		}
	})
}

// Rows of every tool that formed no request name the reason by default.
func TestQuotaWatchExplainsRowsWithoutARequest(t *testing.T) {
	codex := func(t *testing.T) *App {
		app := testApp(t, nil)
		quotaTestAccount(t, app, constants.ToolCodex, "main", "")
		return app
	}
	for _, tc := range []struct {
		name, tool     string
		setup          func(t *testing.T) *App
		want           string
		wantGeneration bool
	}{
		{name: "managed store off without a saved copy", tool: constants.ToolClaude, setup: func(t *testing.T) *App {
			app, _, _ := claudeStoreQuotaFixture(t, false)
			return app
		}, want: constants.QuotaClaudeStoreDisabled},
		// The tick admits no request, so the unconfirmed read failure gives way
		// to the store's own reason.
		{name: "unreadable saved Claude copy while the managed store is off", tool: constants.ToolClaude, setup: func(t *testing.T) *App {
			app, _, _ := claudeStoreQuotaFixture(t, false)
			app.backendForTest = secrettest.FailingBackend{MemBackend: secrettest.NewMem(), GetErr: errors.New("PRIVATE-KEYCHAIN-ERROR")}
			return app
		}, want: constants.QuotaClaudeStoreDisabled},
		{name: "unreadable saved Codex credential", tool: constants.ToolCodex, setup: func(t *testing.T) *App {
			app := codex(t)
			app.backendForTest = secrettest.FailingBackend{MemBackend: secrettest.NewMem(), GetErr: errors.New("PRIVATE-KEYCHAIN-ERROR")}
			return app
		}, want: constants.QuotaSavedCredentialUnreadable, wantGeneration: true},
		{name: "missing saved Codex credential", tool: constants.ToolCodex, setup: func(t *testing.T) *App {
			app := codex(t)
			app.backendForTest = secrettest.NewMem()
			return app
		}, want: constants.QuotaSavedCredentialMissing},
		{name: "expired saved Codex credential", tool: constants.ToolCodex, setup: func(t *testing.T) *App {
			app := codex(t)
			payload, _ := quotaLiveLogin("fixture-person", "fixture-person", "fixture-workspace", app.Now().Add(-time.Hour))
			if err := testBackend(t, app).Set(t.Context(), account.SecretRef(constants.ToolCodex, "main", "auth"), payload); err != nil {
				t.Fatal(err)
			}
			return app
		}, want: constants.QuotaSavedAccessExpired},
		{name: "Codex capture moved during the tick", tool: constants.ToolCodex, setup: func(t *testing.T) *App {
			app := codex(t)
			if err := os.Rename(app.Paths.AccountDir(constants.ToolCodex, "main"), app.Paths.AccountDir(constants.ToolCodex, "side")); err != nil {
				t.Fatal(err)
			}
			return app
		}, want: constants.QuotaCaptureUnverified},
		{name: "Codex secret store unavailable", tool: constants.ToolCodex, setup: func(t *testing.T) *App {
			app := codex(t)
			unavailableSecretBackend(t, app)
			return app
		}, want: constants.QuotaSavedCredentialUnreadable, wantGeneration: true},
		{name: "Claude secret store unavailable without a managed store", tool: constants.ToolClaude, setup: func(t *testing.T) *App {
			app, _, _ := claudeStoreQuotaFixture(t, false)
			unavailableSecretBackend(t, app)
			return app
		}, want: constants.QuotaSavedCredentialUnreadable, wantGeneration: true},
		// The store's own reason ranks below an unopened secret store.
		{name: "Claude secret store unavailable with no selected login", tool: constants.ToolClaude, setup: func(t *testing.T) *App {
			app, _, home := claudeStoreQuotaFixture(t, true)
			unavailableSecretBackend(t, app)
			writeFile(t, filepath.Join(home, ".claude.json"), `{}`)
			return app
		}, want: constants.QuotaSavedCredentialUnreadable, wantGeneration: true},
		{name: "tool without a quota source", tool: constants.ToolCursor, setup: func(t *testing.T) *App {
			app := testApp(t, nil)
			acc := account.Account{Version: 1, Tool: constants.ToolCursor, Name: "main", CapturedAt: app.Now().UTC()}
			if err := account.Save(app.Paths.AccountDir(constants.ToolCursor, "main"), acc); err != nil {
				t.Fatal(err)
			}
			unavailableSecretBackend(t, app)
			return app
		}, want: constants.QuotaSourceUnsupported},
		{name: "unreadable usage cache", tool: constants.ToolCodex, setup: func(t *testing.T) *App {
			app := codex(t)
			writeFile(t, app.Paths.UsageCacheFile(), "{not json")
			return app
		}, want: constants.QuotaUsageCacheUnreadable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := tc.setup(t)
			app.usageClient = nil
			collector := newQuotaCollector(app)
			report, _, err := collector.tickWithUsage(t.Context(), false, nil)
			if err != nil {
				t.Fatal(err)
			}
			var row *quotaAccount
			for i := range report.Accounts {
				if report.Accounts[i].Tool == constants.ToolName(tc.tool) {
					row = &report.Accounts[i]
				}
			}
			if row == nil || row.State != constants.QuotaWatchUnavailable || row.UnavailableReason != tc.want ||
				tc.wantGeneration != (row.QuotaGeneration != "") {
				t.Fatalf("row = %+v, want unavailable/%q", row, tc.want)
			}
		})
	}
}

// unavailableSecretBackend makes the app's secret store impossible to open.
func unavailableSecretBackend(t *testing.T, app *App) {
	t.Helper()
	app.backendForTest = nil
	app.Config.Security.SecretBackend = secret.BackendLibsecret
	lookPath := app.Env.LookPath
	app.Env.LookPath = func(name string) (string, error) {
		if name == "secret-tool" {
			return "", os.ErrNotExist
		}
		return lookPath(name)
	}
	if _, err := app.secretBackend(); !errors.Is(err, secret.ErrUnavailable) {
		t.Fatalf("fixture backend should be unavailable, got %v", err)
	}
}

// A provider answer whose windows have all reset names that answer, and the reason goes
// with the row when its scope change makes it credential_changed.
func TestQuotaWatchExplainsAnAnswerWithoutWindows(t *testing.T) {
	app := testApp(t, nil)
	now := app.Now()
	app.Now = func() time.Time { return now }
	ref := account.SecretRef(constants.ToolClaude, "main", credentialArtifactName(constants.ToolClaude))
	saveQuotaWatchClaudeCapture(t, app, "main", ref)
	be := testBackend(t, app)
	if err := be.Set(t.Context(), ref, []byte(endOfLifeClaudeCred(now, 24*time.Hour, quotaTokenCanary))); err != nil {
		t.Fatal(err)
	}
	body := quotaResponse(constants.ToolClaude, 20, now.Add(time.Hour), false)
	elapsed := func() string { return quotaResponse(constants.ToolClaude, 20, now.Add(-time.Hour), false) }
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	collector := newQuotaCollector(app)
	for _, step := range []struct {
		name                 string
		elapsed              bool
		token, state, reason string
	}{
		{"reading", false, quotaTokenCanary, string(constants.QuotaSampled), ""},
		{"answer without windows", true, quotaTokenCanary, string(constants.QuotaWatchUnavailable), constants.QuotaNoWindows},
		{"new credential answers without windows", true, quotaTokenCanary + "-renewed", string(constants.QuotaCredentialChanged), ""},
	} {
		if step.elapsed {
			body = elapsed()
		}
		if err := be.Set(t.Context(), ref, []byte(endOfLifeClaudeCred(now, 24*time.Hour, step.token))); err != nil {
			t.Fatal(err)
		}
		report, _, err := collector.tickWithUsage(t.Context(), false, nil)
		if err != nil || len(report.Accounts) != 1 {
			t.Fatalf("%s: rows=%+v err=%v", step.name, report.Accounts, err)
		}
		if row := report.Accounts[0]; row.State != constants.QuotaWatchState(step.state) || row.UnavailableReason != step.reason {
			t.Fatalf("%s: state=%q reason=%q, want %q/%q", step.name, row.State, row.UnavailableReason, step.state, step.reason)
		}
		now = now.Add(usageReadingTTL + time.Minute)
	}
}

// The human watch explains the reason in a short phrase and leaks neither the
// failure text nor the managed store path.
func TestQuotaWatchTextExplainsReasonWithoutLeaks(t *testing.T) {
	app, capture, home := claudeStoreQuotaFixture(t, true)
	now := app.Now()
	app.Now = func() time.Time { return now }
	stubSettledClaudeRevision(t, now, nil)
	stubStoreClaudeQuota(t, func(string, string) (claude.StoreQuota, error) {
		return claude.StoreQuota{}, errors.New("PRIVATE-STORE-ERROR " + home)
	})
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("unexpected request")
	})}
	collector := newQuotaCollector(app)
	report, _, err := collector.tickWithUsage(t.Context(), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, out := captureStdout(t, func() int {
		printQuotaSnapshot(report)
		return 0
	})
	if !strings.Contains(out, "claude/"+capture.Name+": ") || !strings.Contains(out, "managed Claude quota read could not start") {
		t.Fatalf("missing reason phrase: %s", out)
	}
	if strings.Contains(out, "PRIVATE-STORE-ERROR") || strings.Contains(out, home) || strings.Contains(out, constants.QuotaClaudeStoreNotStarted) {
		t.Fatalf("text watch leaked the failure: %s", out)
	}
}

// A reason describes the unavailable outcome; a later projection that
// replays or samples the row drops it, or a strict consumer would reject the
// snapshot (docs/CLI.md § Watch stream).
func TestQuotaReasonFollowsTheRowState(t *testing.T) {
	received := time.Date(2026, time.June, 12, 1, 0, 0, 0, time.UTC)
	key := toolAccount{constants.ToolCodex, "main"}
	receipt := managedCodexReceipt{
		CapturedAt: received.Add(-time.Hour), ReceivedAt: received,
		Windows: []usagelimit.Window{{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 51}},
	}
	generation := accountGeneration(receipt.CapturedAt)
	unavailable := func() quotaAccount {
		return quotaAccount{
			Tool: constants.ToolName(key.tool), Account: key.account, generation: generation,
			State: constants.QuotaWatchUnavailable, UnavailableReason: constants.QuotaSavedCredentialUnreadable,
		}
	}
	t.Run("managed receipt replay", func(t *testing.T) {
		report := quotaSnapshot{
			ObservedAt:      received.Add(time.Minute),
			managedFallback: map[toolAccount]managedCodexReceipt{key: receipt},
			Accounts:        []quotaAccount{unavailable()},
		}
		report.projectManagedCodexFallback()
		if row := report.Accounts[0]; row.State != constants.QuotaCacheReplay || row.UnavailableReason != "" {
			t.Fatalf("state=%q reason=%q", row.State, row.UnavailableReason)
		}
	})
	t.Run("managed App Server reading", func(t *testing.T) {
		r := managedCodexQuotaReading{generation: generation, view: usageView{
			Source: constants.UsageSourceAppServer, ObservedAt: received, ResponseAt: received,
			Delivery: constants.UsageDeliveryRemoteResponse, Windows: receipt.Windows,
		}}
		row := unavailable()
		r.project(&row, received.Add(time.Second), false, true)
		if row.State != constants.QuotaSampled || row.UnavailableReason != "" {
			t.Fatalf("state=%q reason=%q", row.State, row.UnavailableReason)
		}
	})
}

// stubSettledClaudeRevision answers every login revision probe with one
// revision settled an hour before now, or with err.
func stubSettledClaudeRevision(t *testing.T, now time.Time, err error) {
	t.Helper()
	revision := keychain.LoginItemRevision{Identity: [32]byte{7}, Modified: now.Add(-time.Hour).Truncate(time.Second)}
	stubClaudeStoreRevision(t, func(int) (keychain.LoginItemRevision, error) { return revision, err })
}

// Every reason has its state, and every reason except the one the snapshot
// heading explains has a human phrase.
func TestQuotaReasonRulesCoverEveryReason(t *testing.T) {
	reasons := []string{
		constants.QuotaSavedAccessExpired, constants.QuotaSavedCredentialUnreadable, constants.QuotaSavedCredentialMissing,
		constants.QuotaSavedCredentialUnusable, constants.QuotaCaptureUnverified, constants.QuotaUsageCacheUnreadable,
		constants.QuotaSourceUnsupported, constants.QuotaNoWindows, constants.QuotaClaudeStoreDisabled,
		constants.QuotaClaudeStoreLoginUnavailable, constants.QuotaClaudeStoreReadBusy, constants.QuotaClaudeStoreLoginBusy,
		constants.QuotaClaudeStoreOwnerMismatch, constants.QuotaClaudeStoreKeychainUnverified, constants.QuotaClaudeStoreClientUnavailable,
		constants.QuotaClaudeStoreClientTimeout, constants.QuotaClaudeStoreDeferred, constants.QuotaClaudeStoreNotStarted,
		constants.QuotaClaudeCredentialFallback, constants.QuotaClaudeRevisionChanged, constants.QuotaClaudeWorkerWaitEnded,
	}
	if len(quotaReasonRules) != len(reasons) {
		t.Errorf("rules name %d reasons, the contract %d", len(quotaReasonRules), len(reasons))
	}
	for _, reason := range reasons {
		rule, ok := quotaReasonRules[reason]
		if !ok || rule.state != constants.QuotaWatchUnavailable && rule.state != constants.QuotaRequestFailed {
			t.Errorf("%s has no state rule", reason)
			continue
		}
		if phrase := quotaUnavailableReasonText(reason); (phrase == "") != (reason == constants.QuotaUsageCacheUnreadable) ||
			strings.Contains(phrase, reason) {
			t.Errorf("%s phrase = %q", reason, phrase)
		}
	}
	// A reason stays only on a row in its own state.
	for reason, rule := range quotaReasonRules {
		for _, state := range []string{string(constants.QuotaWatchUnavailable), string(constants.QuotaRequestFailed), string(constants.QuotaCredentialChanged), string(constants.QuotaSampled)} {
			row := quotaAccount{State: constants.QuotaWatchState(state), UnavailableReason: reason}
			if row.keepReasonWithState(); (row.UnavailableReason == reason) != (constants.QuotaWatchState(state) == rule.state) {
				t.Errorf("%s on a %s row kept=%v", reason, state, row.UnavailableReason == reason)
			}
		}
	}
	for failure, reason := range claudeStoreFailureReasons {
		if quotaReasonRules[reason].state != constants.QuotaWatchUnavailable {
			t.Errorf("store failure %d names %q outside the unavailable rules", failure, reason)
		}
	}
}
