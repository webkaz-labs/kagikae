package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestManagedCodexReceiptOrdinaryUsage(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	capturedAt := now.Add(-time.Hour)
	windows := []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 10, ResetsAt: now.Add(time.Hour)}}
	receipt := func(received time.Time, ordinary codex.OrdinaryUsage) managedCodexReceipt {
		return newManagedCodexReceipt(capturedAt, received, codex.OfficialQuota{Windows: windows, OrdinaryUsage: ordinary})
	}
	denied := receipt(now.Add(-10*time.Minute), codex.OrdinaryUsageDenied)
	carried := denied.merge(receipt(now, codex.OrdinaryUsageUnknown), now)
	allowed := denied.merge(newManagedCodexReceipt(capturedAt, now, codex.OfficialQuota{OrdinaryUsage: codex.OrdinaryUsageAllowed}), now)
	recaptured := receipt(now.Add(-time.Minute), codex.OrdinaryUsageUnknown)
	recaptured.CapturedAt = capturedAt.Add(time.Minute)
	for _, tc := range []struct {
		name       string
		got        managedCodexReceipt
		capturedAt time.Time
		at         time.Time
		want       bool
	}{
		{"explicit denial", denied, capturedAt, now, true},
		{"older server keeps the earlier denial", carried, capturedAt, now, true},
		{"explicit allowance recovers without a new window", allowed, capturedAt, now, false},
		{"earlier denial cannot replace a later allowance", allowed.merge(denied, now), capturedAt, now, false},
		{"new capture drops the denial", denied.merge(recaptured, now), recaptured.CapturedAt, now, false},
		{"denial belongs to another capture", denied, capturedAt.Add(time.Minute), now, false},
		{"window replay expiry does not recover", carried, capturedAt, now.Add(managedCodexReceiptLifetime), true},
		{"a window reset does not recover", denied, capturedAt, windows[0].ResetsAt, true},
		{"no denial recorded", receipt(now.Add(-time.Minute), codex.OrdinaryUsageUnknown), capturedAt, now, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := !tc.got.ordinaryUsageDeniedAt(tc.capturedAt, tc.at).IsZero(); got != tc.want {
				t.Fatalf("denied = %v, want %v (receipt %+v)", got, tc.want, tc.got)
			}
		})
	}
	for name, at := range map[string]time.Time{"before capture": capturedAt.Add(-time.Second), "in the future": now.Add(time.Second)} {
		invalid := newManagedCodexReceipt(capturedAt, at, codex.OfficialQuota{OrdinaryUsage: codex.OrdinaryUsageDenied})
		if !invalid.ordinaryUsageDeniedAt(capturedAt, now).IsZero() {
			t.Errorf("%s: a denial outside the receipt interval was accepted", name)
		}
	}
	if !allowed.ReceivedAt.Equal(denied.ReceivedAt) || len(allowed.Windows) != len(denied.Windows) {
		t.Fatal("permission-only recovery changed the earlier measurement")
	}
}

// A listing and a watch evaluate the same stored receipt: a verified denial
// overrides spare percentages until an explicit allowance or a new capture.
func TestCodexOrdinaryUsageDenialAcrossPickAndWatch(t *testing.T) {
	app := testApp(t, nil)
	const name = "main"
	capturedAt := app.Now().UTC()
	quotaTestAccount(t, app, constants.ToolCodex, name, "")
	now := capturedAt.Add(2 * time.Minute)
	app.Now = func() time.Time { return now }
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("the decision made a provider request")
		return nil, nil
	})}
	windows := []usagelimit.Window{
		{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 10, ResetsAt: now.Add(time.Hour)},
		{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 20, ResetsAt: now.Add(24 * time.Hour)},
	}
	pick := func(t *testing.T) quotaPickExplanation {
		t.Helper()
		report, err := app.listQuotaAccounts(t.Context(), constants.ToolCodex, true)
		if err != nil {
			t.Fatal(err)
		}
		result := report.pick(true)
		if len(result.Explanations) != 1 {
			t.Fatalf("explanations = %+v", result.Explanations)
		}
		row := result.Explanations[0]
		if (result.Status == constants.QuotaPickSelected) != (constants.QuotaPickStatus(row.Reason) == constants.QuotaPickSelected) {
			t.Fatalf("status %s disagrees with reason %s", result.Status, row.Reason)
		}
		return row
	}
	watch := func(t *testing.T) quotaLaunchAccount {
		t.Helper()
		collector := &quotaCollector{app: app, reportLaunchCandidates: true}
		stored, _ := app.loadManagedCodexReceipts(t.Context())
		report := quotaSnapshot{
			// The watch's display fallback supplies the windows; the decision
			// reads the denial from the stored receipt itself.
			managedFallback:    map[toolAccount]managedCodexReceipt{{constants.ToolCodex, name}: stored[name]},
			managedCodexStored: stored,
			Phase:              constants.QuotaPhaseComplete, ObservedAt: now,
			Accounts: []quotaAccount{{
				Tool: constants.ToolCodex, Account: name, generation: accountGeneration(capturedAt),
				launchEvidence: &quotaLaunchEvidence{capturedAt: capturedAt},
			}},
		}
		collector.projectLaunchCandidates(&report, now)
		return report.LaunchCandidates.Tools[0].Accounts[0]
	}
	steps := []struct {
		name     string
		ordinary codex.OrdinaryUsage
		reason   string
	}{
		{"older server", codex.OrdinaryUsageUnknown, string(constants.QuotaPickSelected)},
		{"verified denial", codex.OrdinaryUsageDenied, constants.QuotaPickOrdinaryUsageDenied},
		{"unavailable after the denial", codex.OrdinaryUsageUnknown, constants.QuotaPickOrdinaryUsageDenied},
		{"verified recovery", codex.OrdinaryUsageAllowed, string(constants.QuotaPickSelected)},
	}
	var deniedAt time.Time
	for i, step := range steps {
		received := now.Add(time.Duration(i-len(steps)) * time.Second)
		if step.ordinary == codex.OrdinaryUsageDenied {
			deniedAt = received
		}
		app.rememberManagedCodexReceipts(t.Context(), map[string]managedCodexReceipt{
			name: newManagedCodexReceipt(capturedAt, received, codex.OfficialQuota{Windows: windows, OrdinaryUsage: step.ordinary}),
		}, now)
		t.Run(step.name, func(t *testing.T) {
			listed, advised := pick(t), watch(t)
			var wantPermissionAt time.Time
			if step.reason == constants.QuotaPickOrdinaryUsageDenied {
				wantPermissionAt = deniedAt
			}
			if !listed.PermissionObservedAt.Equal(wantPermissionAt) || !advised.PermissionObservedAt.Equal(wantPermissionAt) {
				t.Fatalf("permission observation: pick %v, watch %v; want %v", listed.PermissionObservedAt, advised.PermissionObservedAt, wantPermissionAt)
			}
			if listed.Reason != step.reason || advised.Reason != step.reason ||
				advised.Eligible != (constants.QuotaPickStatus(step.reason) == constants.QuotaPickSelected) || listed.LimitingWindow != advised.LimitingWindow {
				t.Fatalf("pick reason %q, watch reason %q eligible %v; want %q", listed.Reason, advised.Reason, advised.Eligible, step.reason)
			}
			if step.reason == constants.QuotaPickOrdinaryUsageDenied &&
				(listed.MinRemainingPercent != 0 || len(listed.RequiredWindows) != 0 || !advised.ValidUntil.IsZero() || len(advised.Windows) != 2) {
				t.Fatalf("denied row kept eligibility details: pick %+v, watch %+v", listed.quotaPickFinding, advised)
			}
		})
	}
}

// The verified App Server watch carries the response's value into the
// stored receipt and the launch candidates of the same snapshot.
func TestQuotaWatchManagedCodexOrdinaryUsage(t *testing.T) {
	for _, tc := range []struct {
		name, field, rateLimits string
		denied, recover         bool
	}{
		{"explicit denial with current windows", `"ordinaryUsageAllowed":false`, "", true, false},
		{"explicit denial with no windows", `"ordinaryUsageAllowed":false`, `{"primary":null,"secondary":null}`, true, false},
		{"explicit allowance with no windows", `"ordinaryUsageAllowed":true`, `{"primary":null,"secondary":null}`, false, true},
		{"explicit allowance with an elapsed window", `"ordinaryUsageAllowed":true`, `{"primary":{"usedPercent":10,"windowDurationMins":300,"resetsAt":%d}}`, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, map[string]string{
				constants.QuotaManagedCodexServerEnv: "1", constants.QuotaManagedLoginEnv: "1", constants.QuotaLaunchCandidatesEnv: "1",
			})
			writeFile(t, app.ConfigPath, "version = 1\nautomatic_login_maintenance = true\n")
			capturedAt := app.Now().UTC()
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			now := capturedAt.Add(time.Hour)
			app.Now = func() time.Time { return now }
			payload, _ := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, now.Add(time.Hour))
			if err := testBackend(t, app).Set(t.Context(), account.SecretRef(constants.ToolCodex, "main", "auth"), payload); err != nil {
				t.Fatal(err)
			}
			home := app.codexSharedRunHome("main")
			writeFile(t, filepath.Join(home, "auth.json"), string(payload))
			holdQuotaFixtureLease(t, app, "codex-shared-run-main")
			if tc.recover {
				old := newManagedCodexReceipt(capturedAt, now.Add(-11*time.Minute), codex.OfficialQuota{OrdinaryUsage: codex.OrdinaryUsageDenied})
				app.rememberManagedCodexReceipts(t.Context(), map[string]managedCodexReceipt{"main": old}, now)
			}
			limits := tc.rateLimits
			if limits == "" {
				limits = fmt.Sprintf(`{"primary":{"usedPercent":10,"windowDurationMins":300,"resetsAt":%d},"secondary":{"usedPercent":20,"windowDurationMins":10080,"resetsAt":%d}}`, now.Add(time.Hour).Unix(), now.Add(24*time.Hour).Unix())
			} else if strings.Contains(limits, "%d") {
				limits = fmt.Sprintf(limits, now.Add(-time.Second).Unix())
			}
			quota := fmt.Sprintf(`{%s,"accountId":%q,"rateLimits":%s}`, tc.field, officialQuotaFixtureWorkspace, limits)
			socket, done := serveManagedCodexWatch(t, officialQuotaFixturePrincipal(officialQuotaFixtureUser), quota, tc.rateLimits != "")
			current := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), constants.RunConnectionTerminalLocal)
			observeOfficialQuotaFixtureTerminal(t, app, constants.RunConnectionTerminalLocal, runner.CodexAppServerGeneration(current, os.Getpid()))
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Fatal("the verified App Server reading was followed by a saved GET")
				return nil, nil
			})}
			ticks := make(chan time.Time)
			close(ticks)
			code, stdout, _ := captureBoth(t, func() int {
				return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, ticks, quotaFlags{includeLocalUsage: true}, nil)
			})
			requireManagedCodexWatchExchange(t, done)
			stream := json.NewDecoder(strings.NewReader(stdout))
			var baseline, report quotaSnapshot
			if code != constants.ExitOK || stream.Decode(&baseline) != nil || stream.Decode(&report) != nil || report.LaunchCandidates == nil {
				t.Fatalf("invalid watch output, exit=%d: %s", code, stdout)
			}
			candidate := report.LaunchCandidates.Tools[0].Accounts[0]
			gotUsage := report.Accounts[0].Usage
			if (candidate.Reason == constants.QuotaPickOrdinaryUsageDenied) != tc.denied || candidate.Eligible ||
				(tc.rateLimits == "") != (gotUsage != nil && len(gotUsage.Windows) == 2) {
				t.Fatalf("candidate %+v, usage %+v; want denied %v", candidate, gotUsage, tc.denied)
			}
			stored, _ := app.loadManagedCodexReceipts(t.Context())
			if got := stored["main"].OrdinaryUsage; !got.valid(capturedAt) || !got.ObservedAt.Equal(now) || *got.Allowed == tc.denied {
				t.Fatalf("stored permission = %+v; want denied=%v", got, tc.denied)
			}
			cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
			entry, _ := cache.byAccount(constants.ToolCodex, "main")
			if (entry.ProbedAt != nil) != (tc.rateLimits != "") {
				t.Fatal("only a response without a current measurement needs a failed-probe cooldown")
			}
		})
	}
}

// The stored record keeps a denial through a reset of all its windows, so the
// next unavailable response can still carry it forward.
func TestRememberManagedCodexReceiptsKeepsDenialAcrossReset(t *testing.T) {
	app := testApp(t, nil)
	capturedAt := app.Now().UTC()
	deniedAt := capturedAt.Add(time.Minute)
	windows := []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 10, ResetsAt: deniedAt.Add(time.Hour)}}
	denial := newManagedCodexReceipt(capturedAt, deniedAt, codex.OfficialQuota{Windows: windows, OrdinaryUsage: codex.OrdinaryUsageDenied})
	app.rememberManagedCodexReceipts(t.Context(), map[string]managedCodexReceipt{"main": denial, "side": {CapturedAt: capturedAt, ReceivedAt: deniedAt, Windows: windows}}, deniedAt)
	afterReset := deniedAt.Add(2 * time.Hour)
	later := managedCodexReceipt{CapturedAt: capturedAt, ReceivedAt: afterReset, Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 1, ResetsAt: afterReset.Add(5 * time.Hour)}}}
	app.rememberManagedCodexReceipts(t.Context(), map[string]managedCodexReceipt{"main": later}, afterReset)
	stored, ok := app.loadManagedCodexReceipts(t.Context())
	if !ok || !stored["main"].ordinaryUsageDeniedAt(capturedAt, afterReset).Equal(deniedAt) {
		t.Fatalf("denial lost across the reset: %+v", stored["main"])
	}
	if _, kept := stored["side"]; kept {
		t.Fatal("a reset receipt without a denial was retained")
	}
}

func TestManagedCodexPermissionSurvivesClockRollbackAndWindowExpiry(t *testing.T) {
	app := testApp(t, nil)
	capturedAt := app.Now().UTC()
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	newer := capturedAt.Add(4 * time.Minute)
	older := capturedAt.Add(2 * time.Minute)
	measured := []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 10, ResetsAt: newer.Add(time.Hour)}}
	denial := newManagedCodexReceipt(capturedAt, newer, codex.OfficialQuota{Windows: measured, OrdinaryUsage: codex.OrdinaryUsageDenied})
	app.rememberManagedCodexReceipts(t.Context(), map[string]managedCodexReceipt{"main": denial}, newer)
	unknown := newManagedCodexReceipt(capturedAt, older, codex.OfficialQuota{Windows: measured})
	for _, label := range []string{"side", "main"} {
		app.rememberManagedCodexReceipts(t.Context(), map[string]managedCodexReceipt{label: unknown}, older)
		stored, ok := app.loadManagedCodexReceipts(t.Context())
		if !ok || !stored["main"].ordinaryUsageDeniedAt(capturedAt, older).IsZero() || !stored["main"].ordinaryUsageDeniedAt(capturedAt, newer).Equal(newer) {
			t.Fatalf("write for %s during rollback changed the newer permission: %+v", label, stored["main"])
		}
		if !stored["main"].ReceivedAt.Equal(newer) {
			t.Fatal("an older write replaced the newer window observation")
		}
	}
	afterExpiry := newer.Add(managedCodexReceiptLifetime)
	measured[0].ResetsAt = afterExpiry.Add(time.Hour)
	unknown = newManagedCodexReceipt(capturedAt, afterExpiry, codex.OfficialQuota{Windows: measured})
	app.rememberManagedCodexReceipts(t.Context(), map[string]managedCodexReceipt{"main": unknown}, afterExpiry)
	stored, ok := app.loadManagedCodexReceipts(t.Context())
	if !ok || !stored["main"].ordinaryUsageDeniedAt(capturedAt, afterExpiry).Equal(newer) || !stored["main"].ReceivedAt.Equal(afterExpiry) {
		t.Fatalf("new windows changed the last explicit permission: %+v", stored["main"])
	}
}
