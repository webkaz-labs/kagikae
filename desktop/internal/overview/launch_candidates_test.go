package overview

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestLaunchAdviceWatchLifecycle(t *testing.T) {
	const candidate = `{"evaluated_at":"2026-11-16T09:00:00Z","tools":[{"tool":"codex","status":"selected","accounts":[{"account":"main","eligible":true,"reason":"selected","quota_generation":"2026-11-01T00:00:00Z","valid_until":"2026-11-16T09:00:15Z","source":"remote","observed_at":"2026-11-16T08:59:00Z","required_windows":["five_hour","seven_day"],"limiting_window":"seven_day","min_remaining_percent":50,"windows":[{"id":"five_hour","minutes":300,"used_percent":20,"remaining_percent":80,"resets_at":"2026-11-16T09:00:15Z"},{"id":"seven_day","minutes":10080,"used_percent":50,"remaining_percent":50,"resets_at":"2026-11-22T00:00:00Z"}]}]}]}`
	const watch = `{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-16T09:00:00Z","selection_state":"unknown","accounts":[{"tool":"codex","account":"main","quota_generation":"2026-11-01T00:00:00Z","state":"cache_replay","credential":"ok","forecasts":[],"usage":{"source":"cache","observed_at":"2026-11-16T08:59:00Z","windows":[{"id":"five_hour","minutes":300,"used_percent":20,"resets_at":"2026-11-16T09:00:15Z"},{"id":"seven_day","minutes":10080,"used_percent":50,"resets_at":"2026-11-22T00:00:00Z"}]}}]}`
	decode := func(extension string) quotaSnapshot {
		t.Helper()
		raw := watch
		if extension != "" {
			raw = strings.TrimSuffix(raw, "}") + `,"launch_candidates":` + extension + "}"
		}
		s, err := decodeQuota([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	app := testApp()
	app.applyQuota(decode(""))
	view := ui.NewTester(app.View, 360, 620)
	baseline := accountDisclosure(t, app.Japanese, view, "codex / main")
	app.applyQuota(decode(candidate))
	view.Frame()
	r := app.Accounts[0]
	advice := r.currentLaunchAdvice(testNow)
	if advice == nil || app.overviewFrameDelay(testNow) > 15*time.Second || r.currentLaunchAdvice(testNow.Add(15*time.Second)) != nil {
		t.Fatal("candidate validity deadline")
	}
	renderDir := os.Getenv("KAE_QUOTA_STATE_RENDERS")
	row := accountDisclosure(t, app.Japanese, view, "codex / main")
	if row.Bounds != baseline.Bounds || !strings.Contains(row.Name, "50%") || !strings.Contains(row.Name, app.text("launchCandidate")) {
		t.Fatalf("missing candidate in %q", row.Name)
	}
	writeTestPNG(t, renderDir, "launch-candidate-360", view.Image())
	detail := app.launchAdviceText(advice, shortForm)
	providerReading := app.text("launchProviderReading") + " " + testNow.Add(-time.Minute).Local().Format("01/02 15:04")
	if err := view.Click(row.Name); err != nil || !view.HasText(detail) || !strings.Contains(detail, providerReading) {
		t.Fatal("candidate evidence missing from details", err)
	}
	writeTestPNG(t, renderDir, "launch-candidate-detail-360", view.Image())
	weeklyOnly := strings.NewReplacer(`"five_hour",`, "", `{"id":"five_hour","minutes":300,"used_percent":20,"remaining_percent":80,"resets_at":"2026-11-16T09:00:15Z"},`, "").Replace(candidate)
	app.applyQuota(decode(weeklyOnly))
	if app.Accounts[0].currentLaunchAdvice(testNow) == nil {
		t.Fatal("native rejected the producer's applicable weekly window")
	}
	// The 2026-12-11 acceptance shape: a five-hour window at 0% without a reset has not started.
	notStarted := strings.Replace(candidate, `"used_percent":20,"remaining_percent":80,"resets_at":"2026-11-16T09:00:15Z"`, `"used_percent":0,"remaining_percent":100`, 1)
	app.applyQuota(decode(notStarted))
	if app.Accounts[0].currentLaunchAdvice(testNow) == nil {
		t.Fatal("native rejected a five-hour window that has not started")
	}
	for _, bad := range []string{
		strings.Replace(candidate, `,"resets_at":"2026-11-16T09:00:15Z"}`, "}", 1),
		strings.Replace(candidate, `"used_percent":20,"remaining_percent":80`, `"used_percent":100,"remaining_percent":0`, 1),
		strings.Replace(candidate, `"remaining_percent":80`, `"remaining_percent":100`, 1),
		strings.Replace(candidate, `"min_remaining_percent":50`, `"min_remaining_percent":25`, 1),
		"", `{"future":true}`, strings.Replace(candidate, "2026-11-01", "2026-11-02", 1), strings.Replace(candidate, `"eligible":true,`, "", 1), strings.Replace(candidate, `"selected"`, `"no_eligible_account"`, 1),
	} {
		app.applyQuota(decode(candidate))
		app.applyQuota(decode(bad))
		if row := app.Accounts[0]; row.currentLaunchAdvice(testNow) != nil || row.Credential != "ok" {
			t.Fatal("invalid or absent extension affected account evidence", bad)
		}
	}
	app.applyQuota(decode(candidate))
	snapshot := decode(candidate)
	snapshot.RefreshProjection = true
	app.applyQuota(snapshot)
	if app.Accounts[0].currentLaunchAdvice(testNow) == nil {
		t.Fatal("foreground refresh lost recomputed advice")
	}
	app.requestWatchInventoryConfirmation()
	if app.Accounts[0].currentLaunchAdvice(testNow) != nil {
		t.Fatal("inventory conflict retained candidate")
	}
}

func TestLaunchAdviceToolRecheck(t *testing.T) {
	const generationField = `"quota_generation":"2026-11-01T00:00:00Z"`
	exhausted := func(name, at string) string {
		return `{"account":"` + name + `",` + generationField + `,"reason":"exhausted","eligible":false,"source":"remote","observed_at":"2026-11-16T08:59:00Z","required_windows":["seven_day"],"limiting_window":"seven_day","windows":[{"id":"seven_day","minutes":10080,"used_percent":100,"remaining_percent":0,"resets_at":"` + at + `"}],"recheck_at":"` + at + `"}`
	}
	wire := `{"evaluated_at":"2026-11-16T09:00:00Z","tools":[{"tool":"codex","status":"no_eligible_account","recheck_at":"2026-11-16T09:30:00Z","recheck_timing":"incomplete","accounts":[` + exhausted("main", "2026-11-16T10:00:00Z") + "," + exhausted("alt", "2026-11-16T09:30:00Z") + `,{"account":"side","reason":"unknown","eligible":false,"source":"unknown","windows":[]},{"account":"beta",` + generationField + `,"eligible":false,"reason":"missing_reset","source":"remote","windows":[{"id":"seven_day","minutes":10080,"used_percent":100,"remaining_percent":0}],"required_windows":["seven_day"],"limiting_window":"seven_day"}]}]}`
	generation := quotaRecordTime{time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)}
	s := quotaSnapshot{Phase: "complete", ObservedAt: testNow, LaunchCandidates: []byte(wire), Accounts: []quotaAccount{{Tool: "codex", Name: "main", QuotaGeneration: generation}, {Tool: "codex", Name: "alt", QuotaGeneration: generation}, {Tool: "codex", Name: "beta", QuotaGeneration: generation}, {Tool: "codex", Name: "side"}}}
	s.LaunchCandidates = []byte(strings.Replace(wire, "09:30:00", "09:15:00", 1))
	if s.launchAdvice(testNow) != nil {
		t.Fatal("accepted a tool recheck without a matching account")
	}
	s.LaunchCandidates = []byte(wire)
	rows := s.launchAdvice(testNow)
	main := Account{QuotaGeneration: generation, launchAdvice: rows[[2]string{"codex", "main"}]}
	side := Account{launchAdvice: rows[[2]string{"codex", "side"}]}
	a := testApp()
	r := main.currentLaunchAdvice(testNow)
	if r == nil || side.currentLaunchAdvice(testNow) != nil || main.currentLaunchAdvice(testNow.Add(30*time.Minute)) != nil {
		t.Fatal("recheck or generation boundary")
	}
	detail := a.launchAdviceDetail(r)
	for _, part := range []string{a.text("launchTimingIncomplete"), "codex", r.toolRecheck.Local().Format(localDateTimeMinutes), r.RecheckAt.Local().Format(localDateTimeMinutes)} {
		if !strings.Contains(detail, part) {
			t.Fatalf("missing %s in %s", part, detail)
		}
	}
}

func TestLaunchAdviceOrdinaryUsageDenied(t *testing.T) {
	const denied = `{"evaluated_at":"2026-11-16T09:00:00Z","tools":[{"tool":"codex","status":"no_eligible_account","accounts":[{"account":"main","quota_generation":"2026-11-01T00:00:00Z","eligible":false,"reason":"ordinary_usage_denied","permission_observed_at":"2026-11-16T08:58:00Z","source":"remote","observed_at":"2026-11-16T08:59:00Z","windows":[{"id":"five_hour","minutes":300,"used_percent":20,"remaining_percent":80,"resets_at":"2026-11-16T12:00:00Z"},{"id":"seven_day","minutes":10080,"used_percent":50,"remaining_percent":50,"resets_at":"2026-11-22T00:00:00Z"}]}]}]}`
	generation := quotaRecordTime{time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)}
	s := quotaSnapshot{Phase: "complete", ObservedAt: testNow, LaunchCandidates: []byte(denied), Accounts: []quotaAccount{{Tool: "codex", Name: "main", QuotaGeneration: generation}}}
	row := Account{QuotaGeneration: generation, launchAdvice: s.launchAdvice(testNow)[[2]string{"codex", "main"}]}
	advice := row.currentLaunchAdvice(testNow)
	a := testApp()
	if advice == nil || *advice.Eligible {
		t.Fatal("native dropped or misread the provider denial", advice)
	}
	detail := a.launchAdviceDetail(advice)
	permissionTime := a.text("quotaAppServerReceived") + " " + testNow.Add(-2*time.Minute).Local().Format(localDateTimeMinutes)
	if !strings.Contains(detail, permissionTime) || !strings.Contains(detail, a.text("launchReason_ordinary_usage_denied")) ||
		strings.Contains(detail, testNow.Add(-time.Minute).Local().Format(localDateTimeMinutes)) {
		t.Fatal("native did not show the denial's own observation", detail)
	}
	for _, bad := range []string{
		strings.Replace(denied, `"eligible":false`, `"eligible":true`, 1),
		strings.Replace(denied, "2026-11-16T08:58:00Z", "2026-11-16T09:01:00Z", 1),
	} {
		s.LaunchCandidates = []byte(bad)
		if rows := s.launchAdvice(testNow); len(rows) != 0 {
			t.Fatal("native accepted a denial with invalid evidence", rows)
		}
	}
	checked := fmt.Sprintf(a.text("launchChecked"), testNow.Local().Format(localDateTimeMinutes))
	windowTime := testNow.Add(-time.Minute).Local().Format(localDateTimeMinutes)
	undatedReport := strings.Replace(denied, `"permission_observed_at":"2026-11-16T08:58:00Z",`, "", 1)
	for _, reason := range []string{"ordinary_usage_denied", "blocked", "statusline_conflict"} {
		s.LaunchCandidates = []byte(strings.Replace(undatedReport, `"ordinary_usage_denied"`, `"`+reason+`"`, 1))
		undated := s.launchAdvice(testNow)[[2]string{"codex", "main"}]
		if undated == nil || *undated.Eligible {
			t.Fatalf("%s lost the reason or changed eligibility: %+v", reason, undated)
		}
		if detail := a.launchAdviceDetail(undated); !strings.Contains(detail, checked) || strings.Contains(detail, windowTime) {
			t.Fatalf("%s lost the reason or used the unrelated quota window time: %+v", reason, undated)
		}
	}
}
