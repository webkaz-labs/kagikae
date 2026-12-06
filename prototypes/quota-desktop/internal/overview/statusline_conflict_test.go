package overview

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestClaudeStatuslineConflictProjections(t *testing.T) {
	const short = `{"id":"five_hour","minutes":300,"used_percent":89,"resets_at":"2026-11-16T10:00:00Z"}`
	const week = `{"id":"seven_day","minutes":10080,"used_percent":34,"resets_at":"2026-11-20T00:00:00Z"}`
	const conflict = `,"window_conflicts":[{"id":"five_hour","reason":"statusline_conflict","resets_at":"2026-11-16T10:00:00Z"}]`
	const history = `"quota_history":[{"id":"five_hour","minutes":300,"latest_resets_at":"2026-11-16T10:00:00Z","trend":[{"observed_at":"2026-11-16T08:58:00Z","used_percent":89}]}],`
	for _, ingress := range []string{"inventory", "watch"} {
		t.Run(ingress, func(t *testing.T) {
			a := testApp()
			a.Japanese, a.live, a.managementCLI = true, true, true
			a.Accounts = nil
			a.menuBarQuotaPrefs = &MenuBarQuotaPreferences{}
			a.menuBarQuotaTarget = menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: "claude", Account: "main"}
			project := func(windows, conflicts, source string) {
				t.Helper()
				delivery, state := `"delivery":"local_file","time_basis":"unknown"`, "unavailable"
				if source == "cache" {
					delivery, state = `"delivery":"cache_replay","time_basis":"unknown"`, "cache_replay"
					if ingress == "watch" {
						delivery, state = `"delivery":"remote_response","time_basis":"client_response","at":"2026-11-16T09:00:00Z"`, "sampled"
					}
				}
				row := `{"tool":"claude","account":"main","active":true,"quota_generation":"2026-11-01T00:00:00Z",` + history +
					`"state":"` + state + `","forecasts":[],"usage":{"source":"` + source + `","observed_at":"2026-11-16T09:00:00Z",` +
					`"observation":{` + delivery + `},"windows":[` + windows + `]` + conflicts + `}}`
				raw := []byte(`{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-16T09:00:00Z","global_isolated":[],"selection_state":"known","accounts":[` + row + `]}`)
				if ingress == "watch" {
					snapshot, err := decodeQuota(raw)
					if err != nil || snapshot.validLocalOnly() != (source == "local") {
						t.Fatalf("watch: %v, local %t", err, snapshot.validLocalOnly())
					}
					a.applyQuota(snapshot)
				} else {
					result, err := decodeAccountInventory(raw)
					if err != nil {
						t.Fatal(err)
					}
					a.replaceOverview(result.accounts)
				}
			}
			partial := strings.Replace(short, "89", "12", 1)
			fallback := `,"statusline_fallback":{"observed_at":"2026-11-16T07:30:00Z","window":` + strings.Replace(week, "34", "29", 1) + `}`
			project(partial, fallback, "cache")
			mixed := a.Accounts[0]
			tray := a.MenuBarQuota()
			if len(currentWindows(mixed, testNow)) != 1 || tray.Periods != [2]MenuBarQuotaGauge{{true, 12}, {true, 29}} ||
				tray.PeriodPrevious != [2]bool{false, true} || !strings.Contains(tray.Description, a.text("sourceLocal")) {
				t.Fatalf("cold mixed projection: %+v, %+v", mixed, tray)
			}
			mixedDetails := ui.NewTesterWith(func(c *ui.Context) { a.detail(c, &mixed, testNow, true) }, 360, 620, ui.TesterOptions{Now: testNow})
			if !strings.Contains(strings.Join(mixedDetails.Texts(), " "), "7d 29% · "+a.text("sourceLocal")) {
				t.Fatalf("missing local evidence: %v", mixedDetails.Texts())
			}
			project(short+","+week, "", "local")
			for _, windows := range []string{"", week} {
				project(windows, conflict, "local")
				row := a.Accounts[0]
				status := a.MenuBarQuota()
				tt := ui.NewTesterWith(a.View, 360, 620, ui.TesterOptions{Now: testNow})
				disc := accountDisclosure(t, tt, "claude / main")
				if strings.Contains(strings.Join(tt.Texts(), " "), "不一致") || !tt.HasText("—") || !tt.HasText("1時間") || !strings.Contains(disc.Description, "ステータスライン") || strings.Contains(disc.Description, "89%") ||
					tt.HasText("89%") || !tt.HasText("34%") ||
					status.Periods[0].Known || status.Periods[1].Known != (windows != "") || !strings.Contains(status.Description, "5h") ||
					!strings.Contains(status.Description, a.text("statuslineConflictHint")) || !a.needsReadingRefresh(row, testNow) || len(a.limitEvents(testNow)) != 0 {
					t.Fatalf("overview/tray conflict presentation: %v, %+v, %v", tt.Texts(), status, disc.Description)
				}
				if windows == "" {
					previous := a.previousOverview
					if previous == nil || len(previous.Records) != 1 || len(previous.Records[0].Windows) != 1 ||
						previous.Records[0].Windows[0].ID != "seven_day" {
						t.Fatalf("previous overview must retain only the undisputed weekly record: %+v", previous)
					}
				}
				detail := ui.NewTesterWith(func(c *ui.Context) { a.detail(c, &row, testNow, true) }, 360, 620, ui.TesterOptions{Now: testNow})
				text := strings.Join(detail.Texts(), " ")
				if !detail.HasText("—") || !detail.HasText("1時間") || strings.Contains(text, "不一致") || strings.Contains(text, "89%") {
					t.Fatalf("detail reclaimed a conflicted window: %v", detail.Texts())
				}
			}
			a.Now = func() time.Time { return testNow.Add(time.Hour) }
			expired := a.MenuBarQuota()
			if expired.Periods[0].Known || strings.Contains(expired.Description, a.text("statuslineConflictHint")) || !expired.Periods[1].Known {
				t.Fatalf("expired conflict: %+v", expired)
			}
			a.Now = func() time.Time { return testNow }
			project(strings.Replace(short, "89", "48", 1)+","+week, "", "cache")
			if gauge := a.MenuBarQuota().Periods[0]; !gauge.Known || gauge.Used != 48 {
				t.Fatalf("new provider response did not restore 5h: %+v", gauge)
			}
			project(week, conflict, "local")
			nextReset := strings.Replace(short, "10:00:00Z", "15:00:00Z", 1)
			project(nextReset+","+week, "", "local")
			if gauge := a.MenuBarQuota().Periods[0]; !gauge.Known || gauge.Used != 89 {
				t.Fatalf("new statusline window did not restore 5h: %+v", gauge)
			}
		})
	}
}

func TestStatuslineConflictWireScope(t *testing.T) {
	const marker = `{"id":"five_hour","reason":"statusline_conflict","resets_at":"2026-11-16T10:00:00Z"}`
	const short = `{"id":"five_hour","minutes":300,"used_percent":48}`
	const weekly = `{"id":"seven_day","minutes":10080,"used_percent":34}`
	for _, tc := range []struct {
		name, tool, conflict, windows string
		valid                         bool
	}{
		{"partial provider response", "claude", marker, weekly, true},
		{"conflict and same percentage", "claude", marker, short, false},
		{"conflict belongs to Claude", "codex", marker, "", false},
		{"duplicate", "claude", marker + "," + marker, "", false},
		{"other reason", "claude", strings.Replace(marker, "statusline_conflict", "unknown", 1), "", false},
		{"missing reset", "claude", `{"id":"five_hour","reason":"statusline_conflict"}`, "", false},
		{"other id", "claude", strings.Replace(marker, "five_hour", "other", 1), "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(`{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-16T09:00:00Z","selection_state":"unknown","accounts":[{"tool":"` + tc.tool + `","account":"main","state":"sampled","forecasts":[],"usage":{"source":"cache","observed_at":"2026-11-16T09:00:00Z","observation":{"delivery":"remote_response","time_basis":"client_response","at":"2026-11-16T09:00:00Z"},"windows":[` + tc.windows + `],"window_conflicts":[` + tc.conflict + `]}}]}`)
			watch, watchErr := decodeQuota(raw)
			_, listErr := decodeAccountInventory(raw)
			if (watchErr == nil) != tc.valid || (listErr == nil) != tc.valid || tc.valid && watch.validLocalOnly() {
				t.Fatalf("watch=%v list=%v local=%t", watchErr, listErr, watch.validLocalOnly())
			}
		})
	}
}

func TestStatuslineFallbackRequiresMeasuredPercentage(t *testing.T) {
	for _, tc := range []struct {
		name, usedField string
		valid           bool
	}{
		{"zero", `,"used_percent":0`, true},
		{"absent", "", false},
		{"null", `,"used_percent":null`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(`{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-16T09:00:00Z","selection_state":"unknown","accounts":[{"tool":"claude","account":"main","state":"sampled","forecasts":[],"usage":{"source":"cache","observed_at":"2026-11-16T09:00:00Z","observation":{"delivery":"remote_response","time_basis":"client_response","at":"2026-11-16T09:00:00Z"},"windows":[{"id":"five_hour","minutes":300,"used_percent":12}],"statusline_fallback":{"observed_at":"2026-11-16T08:00:00Z","window":{"id":"seven_day","minutes":10080` + tc.usedField + `}}}}]}`)
			_, watchErr := decodeQuota(raw)
			_, listErr := decodeAccountInventory(raw)
			if (watchErr == nil) != tc.valid || (listErr == nil) != tc.valid {
				t.Fatalf("watch=%v list=%v, valid=%t", watchErr, listErr, tc.valid)
			}
		})
	}
}

func TestLocalStatuslineOmittedPeriodWireAndAge(t *testing.T) {
	const week = `{"id":"seven_day","minutes":10080,"used_percent":61,"resets_at":"2026-11-16T11:00:00Z"}`
	const short = `{"id":"five_hour","minutes":300,"used_percent":22,"resets_at":"2026-11-16T10:00:00Z"}`
	const otherConflict = `{"id":"five_hour","reason":"statusline_conflict","resets_at":"2026-11-16T10:00:00Z"}`
	const localObservation = `{"delivery":"local_file","time_basis":"unknown"}`
	const recorded = "2026-11-16T07:30:00.123Z"
	for _, tc := range []struct {
		name, windows, conflict, fallback, observation string
		ok                                             bool
	}{
		{"partial local callback", short, "", week, localObservation, true},
		{"local fallback alone", "", "", week, localObservation, true},
		{"separate conflict", "", otherConflict, week, localObservation, true},
		{"same window conflict", "", otherConflict, short, localObservation, false},
		{"same primary", short, "", short, localObservation, false},
		{"missing deadline", short, "", strings.Replace(week, `,"resets_at":"2026-11-16T11:00:00Z"`, "", 1), localObservation, false},
		{"wrong delivery", short, "", week, `{"delivery":"cache_replay","time_basis":"unknown"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(`{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-16T09:00:00Z","selection_state":"unknown","accounts":[{"tool":"claude","account":"main","state":"unavailable","forecasts":[],"usage":{"source":"local","observed_at":"2026-11-16T08:58:00Z","observation":` +
				tc.observation + `,"windows":[` + tc.windows + `],"window_conflicts":[` + tc.conflict + `],"statusline_fallback":{"prior_callback":true,"observed_at":"` + recorded + `","window":` + tc.fallback + `}}}]}`)
			watch, watchErr := decodeQuota(raw)
			list, listErr := decodeAccountInventory(raw)
			if (watchErr == nil) != tc.ok || (listErr == nil) != tc.ok {
				t.Fatalf("watch=%v list=%v, valid=%t", watchErr, listErr, tc.ok)
			}
			if !tc.ok {
				return
			}
			row := list.accounts[0]
			now := watch.ObservedAt
			f := row.statuslinePeriod()
			a := &App{}
			if !watch.validLocalOnly() || f == nil || f.ObservedAt.Format(time.RFC3339Nano) != recorded ||
				!a.displayWindowStale(f.localAccount(row), f.Window, now) ||
				len(currentWindows(row, now)) != len(row.Usage.Windows) ||
				(len(row.Usage.Windows) == 1 && a.displayWindowStale(row, row.Usage.Windows[0], now)) {
				t.Fatalf("fallback did not retain independent age: %+v", row.Usage)
			}
			if tc.name == "partial local callback" {
				f.ObservedAt = now.Add(-time.Minute)
				a.live = true
				a.Now = func() time.Time { return now }
				a.Accounts = []Account{row}
				a.menuBarQuotaPrefs = &MenuBarQuotaPreferences{}
				a.menuBarQuotaTarget = menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: "claude", Account: "main"}
				if tray := a.MenuBarQuota(); !tray.Periods[1].Known || !tray.NeedsRead || !a.needsReadingRefresh(row, now) {
					t.Fatalf("fresh fallback suppressed a gap or lost its gauge: %+v", tray)
				}
				atReset := f.Window.ResetsAt
				a.Now = func() time.Time { return atReset }
				detail := ui.NewTesterWith(func(c *ui.Context) { a.detail(c, &row, atReset, true) }, 360, 620, ui.TesterOptions{Now: atReset})
				missing := overviewMissingPeriods(row, currentWindows(row, atReset), atReset)
				if tray := a.MenuBarQuota(); tray.Periods[1].Known || !slices.Contains(missing, "seven_day") ||
					strings.Contains(strings.Join(detail.Texts(), " "), "61%") {
					t.Fatalf("expired fallback percentage stayed visible: %+v, %v", tray, detail.Texts())
				}
				a.Now = func() time.Time { return now }
				f.PriorCallback = false
				row.Usage.Source = "cache"
				row.Usage.Observation.Delivery = "cache_replay"
				if tray := a.MenuBarQuota(); !tray.Periods[1].Known || tray.NeedsRead || a.needsReadingRefresh(row, now) {
					t.Fatalf("existing conflict fallback freshness policy changed: %+v", tray)
				}
			}
		})
	}
}
