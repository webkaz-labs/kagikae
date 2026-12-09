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
		return managedCodexReceipt{CapturedAt: capturedAt, ReceivedAt: received, Windows: windows, ordinaryUsage: ordinary}
	}
	denied := receipt(now.Add(-10*time.Minute), codex.OrdinaryUsageDenied).withOrdinaryUsage(managedCodexReceipt{})
	carried := receipt(now, codex.OrdinaryUsageUnknown).withOrdinaryUsage(denied)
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
		{"older server keeps the earlier denial", receipt(now.Add(-time.Minute), codex.OrdinaryUsageUnknown).withOrdinaryUsage(denied), capturedAt, now, true},
		{"explicit allowance recovers", receipt(now.Add(-time.Minute), codex.OrdinaryUsageAllowed).withOrdinaryUsage(denied), capturedAt, now, false},
		{"new capture drops the denial", recaptured.withOrdinaryUsage(denied), recaptured.CapturedAt, now, false},
		{"denial belongs to another capture", denied, capturedAt.Add(time.Minute), now, false},
		{"denial at the receipt lifetime", denied, capturedAt, denied.OrdinaryUsageDeniedAt.Add(managedCodexReceiptLifetime), false},
		{"a window reset does not recover", denied, capturedAt, windows[0].ResetsAt, true},
		{"a carried denial ends seven days after the denying response", carried, capturedAt, denied.OrdinaryUsageDeniedAt.Add(managedCodexReceiptLifetime), false},
		{"a carried denial before that point", carried, capturedAt, denied.OrdinaryUsageDeniedAt.Add(managedCodexReceiptLifetime - time.Second), true},
		{"no denial recorded", receipt(now.Add(-time.Minute), codex.OrdinaryUsageUnknown).withOrdinaryUsage(managedCodexReceipt{}), capturedAt, now, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.got.ordinaryUsageDenied(tc.capturedAt, tc.at); got != tc.want {
				t.Fatalf("denied = %v, want %v (receipt %+v)", got, tc.want, tc.got)
			}
		})
	}
	forged := denied
	forged.OrdinaryUsageDeniedAt = capturedAt.Add(-time.Second)
	future := denied
	future.OrdinaryUsageDeniedAt = denied.ReceivedAt.Add(time.Second)
	for name, r := range map[string]managedCodexReceipt{"before capture": forged, "after the response": future} {
		if r.ordinaryUsageDenied(capturedAt, now) {
			t.Errorf("%s: a denial outside the receipt interval was accepted", name)
		}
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
		if (result.Status == constants.QuotaPickSelected) != (row.Reason == constants.QuotaPickSelected) {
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
			managedFallback: map[toolAccount]managedCodexReceipt{{constants.ToolCodex, name}: stored[name]},
			Phase:           constants.QuotaPhaseComplete, ObservedAt: now,
			Accounts: []quotaAccount{{
				Tool: constants.ToolCodex, Account: name, generation: accountGeneration(capturedAt),
				launchEvidence: &quotaLaunchEvidence{capturedAt: capturedAt},
			}},
		}
		collector.projectLaunchCandidates(t.Context(), &report, now)
		return report.LaunchCandidates.Tools[0].Accounts[0]
	}
	steps := []struct {
		name     string
		ordinary codex.OrdinaryUsage
		reason   string
	}{
		{"older server", codex.OrdinaryUsageUnknown, constants.QuotaPickSelected},
		{"verified denial", codex.OrdinaryUsageDenied, constants.QuotaPickOrdinaryUsageDenied},
		{"unavailable after the denial", codex.OrdinaryUsageUnknown, constants.QuotaPickOrdinaryUsageDenied},
		{"verified recovery", codex.OrdinaryUsageAllowed, constants.QuotaPickSelected},
	}
	for i, step := range steps {
		received := now.Add(time.Duration(i-len(steps)) * time.Second)
		app.rememberManagedCodexReceipts(t.Context(), map[string]managedCodexReceipt{
			name: {CapturedAt: capturedAt, ReceivedAt: received, Windows: windows, ordinaryUsage: step.ordinary},
		}, now)
		t.Run(step.name, func(t *testing.T) {
			listed, advised := pick(t), watch(t)
			if listed.Reason != step.reason || advised.Reason != step.reason ||
				advised.Eligible != (step.reason == constants.QuotaPickSelected) || listed.LimitingWindow != advised.LimitingWindow {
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
		name, field string
		reason      string
		denied      bool
	}{
		{"explicit denial", `"ordinaryUsageAllowed":false,`, constants.QuotaPickOrdinaryUsageDenied, true},
		{"explicit allowance", `"ordinaryUsageAllowed":true,`, constants.QuotaPickSelected, false},
		{"unavailable", `"ordinaryUsageAllowed":null,`, constants.QuotaPickSelected, false},
		{"older server", "", constants.QuotaPickSelected, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, map[string]string{
				constants.QuotaManagedCodexServerEnv: "1", constants.QuotaManagedLoginEnv: "1", constants.QuotaLaunchCandidatesEnv: "1",
			})
			writeFile(t, app.ConfigPath, "version = 1\nautomatic_login_maintenance = true\n")
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			now := app.Now().Add(time.Hour)
			app.Now = func() time.Time { return now }
			payload, _ := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, now.Add(time.Hour))
			if err := testBackend(t, app).Set(t.Context(), account.SecretRef(constants.ToolCodex, "main", "auth"), payload); err != nil {
				t.Fatal(err)
			}
			home := app.codexSharedRunHome("main")
			writeFile(t, filepath.Join(home, "auth.json"), string(payload))
			holdQuotaFixtureLease(t, app, "codex-shared-run-main")
			quota := fmt.Sprintf(`{%s"accountId":%q,"rateLimits":{"primary":{"usedPercent":10,"windowDurationMins":300,"resetsAt":%d},"secondary":{"usedPercent":20,"windowDurationMins":10080,"resetsAt":%d}}}`,
				tc.field, officialQuotaFixtureWorkspace, now.Add(time.Hour).Unix(), now.Add(24*time.Hour).Unix())
			socket, done := serveManagedCodexWatch(t, officialQuotaFixturePrincipal(officialQuotaFixtureUser), quota, false)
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
			if candidate.Reason != tc.reason || candidate.Eligible == tc.denied || report.Accounts[0].Usage == nil ||
				len(report.Accounts[0].Usage.Windows) != 2 {
				t.Fatalf("candidate %+v, usage %+v; want reason %s with both windows displayed", candidate, report.Accounts[0].Usage, tc.reason)
			}
			stored, _ := app.loadManagedCodexReceipts(t.Context())
			if got := stored["main"].OrdinaryUsageDeniedAt; got.IsZero() == tc.denied || tc.denied && !got.Equal(stored["main"].ReceivedAt) {
				t.Fatalf("stored denial %v, received %v; want denied=%v", got, stored["main"].ReceivedAt, tc.denied)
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
	denial := managedCodexReceipt{CapturedAt: capturedAt, ReceivedAt: deniedAt, Windows: windows, ordinaryUsage: codex.OrdinaryUsageDenied}
	app.rememberManagedCodexReceipts(t.Context(), map[string]managedCodexReceipt{"main": denial, "side": {CapturedAt: capturedAt, ReceivedAt: deniedAt, Windows: windows}}, deniedAt)
	afterReset := deniedAt.Add(2 * time.Hour)
	later := managedCodexReceipt{CapturedAt: capturedAt, ReceivedAt: afterReset, Windows: []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 1, ResetsAt: afterReset.Add(5 * time.Hour)}}}
	app.rememberManagedCodexReceipts(t.Context(), map[string]managedCodexReceipt{"main": later}, afterReset)
	stored, ok := app.loadManagedCodexReceipts(t.Context())
	if !ok || !stored["main"].ordinaryUsageDenied(capturedAt, afterReset) || !stored["main"].OrdinaryUsageDeniedAt.Equal(deniedAt) {
		t.Fatalf("denial lost across the reset: %+v", stored["main"])
	}
	if _, kept := stored["side"]; kept {
		t.Fatal("a reset receipt without a denial was retained")
	}
}
