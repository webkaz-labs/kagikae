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
	const conflict = `,"window_conflicts":[{"id":"five_hour","reason":"statusline_conflict","resets_at":"2026-11-16T10:00:00Z","last_callback":{"used_percent":48,"observed_at":"2026-11-16T08:12:00Z"}}]`
	const history = `"quota_history":[{"id":"five_hour","minutes":300,"latest_resets_at":"2026-11-16T10:00:00Z","trend":[{"observed_at":"2026-11-16T08:58:00Z","used_percent":89}]}],`
	for _, ingress := range []string{"inventory", "watch"} {
		t.Run(ingress, func(t *testing.T) {
			a := testApp()
			a.Japanese, a.live, a.managementCLI = true, true, true
			a.Accounts = nil
			a.menuBarQuotaPrefs = &MenuBarQuotaPreferences{}
			a.menuBarQuotaTarget = menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: "claude", Account: "main"}
			project := func(windows, detail, source, observedAt string, liveResponse bool) {
				t.Helper()
				delivery, state := `"delivery":"local_file","time_basis":"unknown"`, "unavailable"
				if source == "cache" {
					delivery, state = `"delivery":"cache_replay","time_basis":"unknown"`, "cache_replay"
					if ingress == "watch" && liveResponse {
						delivery, state = `"delivery":"remote_response","time_basis":"client_response","at":"`+observedAt+`"`, "sampled"
					}
				}
				row := `{"tool":"claude","account":"main","active":true,"quota_generation":"2026-11-01T00:00:00Z",` + history +
					`"state":"` + state + `","forecasts":[],"usage":{"source":"` + source + `","observed_at":"` + observedAt + `",` +
					`"observation":{` + delivery + `},"windows":[` + windows + `]` + detail + `}}`
				raw := []byte(`{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-16T09:00:00Z","global_isolated":[],"selection_state":"known","accounts":[` + row + `]}`)
				if ingress == "watch" {
					snapshot, err := decodeQuota(cliJSON(t, raw))
					if err != nil || snapshot.validLocalOnly() != (state != "sampled") {
						t.Fatalf("watch: %v, local %t", err, snapshot.validLocalOnly())
					}
					a.applyQuota(snapshot)
				} else {
					result, err := decodeAccountInventory(cliJSON(t, raw))
					if err != nil {
						t.Fatal(err)
					}
					a.replaceOverview(result.accounts)
				}
			}
			partial := strings.Replace(short, "89", "12", 1)
			fallback := `,"statusline_fallback":{"observed_at":"2026-11-16T07:30:00Z","window":` + strings.Replace(week, "34", "29", 1) + `}`
			project(partial, fallback, "cache", "2026-11-16T09:00:00Z", true)
			mixed := a.Accounts[0]
			tray := a.MenuBarQuota()
			if len(currentWindows(mixed, testNow)) != 1 || tray.Periods != [2]MenuBarQuotaGauge{{true, 12}, {true, 29}} ||
				tray.PeriodPrevious != [2]bool{false, true} || !strings.Contains(tray.Description, a.text("sourceLocal")) {
				t.Fatalf("cold mixed projection: %+v, %+v", mixed, tray)
			}
			mixedDetails := ui.NewTesterWith(func(c *ui.Context) { a.detail(c, &mixed, testNow, true) }, 360, 620, ui.TesterOptions{Now: testNow})
			if !strings.Contains(strings.Join(mixedDetails.Texts(), " "), ("7d 29%"+a.separator())+a.text("sourceLocal")) {
				t.Fatalf("missing local evidence: %v", mixedDetails.Texts())
			}
			replay := `,"previous_verified":true` + strings.Replace(fallback, "07:30:00Z", "08:58:00Z", 1)
			project(partial, replay, "cache", "2026-11-16T08:48:00Z", false)
			mixed = a.Accounts[0]
			tray = a.MenuBarQuota()
			if tray.Periods != [2]MenuBarQuotaGauge{{true, 12}, {true, 29}} ||
				tray.PeriodPrevious != [2]bool{true, false} ||
				!a.displayWindowStale(mixed, mixed.Usage.Windows[0], testNow) ||
				a.displayWindowStale(mixed.statuslinePeriod().localAccount(mixed), mixed.statuslinePeriod().Window, testNow) {
				t.Fatalf("aged mixed projection did not keep the periods independent: %+v, %+v", mixed, tray)
			}
			unknownReset := strings.Replace(replay, `,"resets_at":"2026-11-20T00:00:00Z"`, "", 1)
			project(partial, unknownReset, "cache", "2026-11-16T08:48:00Z", false)
			if tray := a.MenuBarQuota(); tray.Periods != [2]MenuBarQuotaGauge{{true, 12}, {true, 29}} ||
				tray.PeriodPrevious != [2]bool{true, false} || !a.Accounts[0].statuslinePeriod().Window.ResetsAt.IsZero() {
				t.Fatalf("missing weekly reset hid a reading or added a reset: %+v", tray)
			}
			project(short+","+week, "", "local", "2026-11-16T09:00:00Z", false)
			for _, windows := range []string{"", week} {
				project(windows, conflict, "local", "2026-11-16T09:00:00Z", false)
				row := a.Accounts[0]
				status := a.MenuBarQuota()
				tt := ui.NewTesterWith(a.View, 360, 620, ui.TesterOptions{Now: testNow})
				disc := accountDisclosure(t, tt, "claude / main")
				if strings.Contains(strings.Join(tt.Texts(), " "), "不一致") || !tt.HasText("前回 48%") || !tt.HasText("1 時間") || !strings.Contains(disc.Description, "ステータスライン") || strings.Contains(disc.Description, "89%") ||
					tt.HasText("89%") || !tt.HasText("34%") ||
					status.Periods[0].Known || status.Periods[1].Known != (windows != "") || !strings.Contains(status.Description, "5h") ||
					!strings.Contains(status.Description, a.text("statuslineConflictHint")) || !a.needsReadingRefresh(row, testNow) || len(a.limitEvents(testNow)) != 0 ||
					!strings.Contains(status.Description, a.text("previousReading")+" 48%") || !strings.Contains(disc.Description, a.text("previousReading")+" 48%") {
					t.Fatalf("overview/tray conflict presentation: %v, %+v, %v", tt.Texts(), status, disc.Description)
				}
				previousBounds, previousOK := tt.Find("前回 48%")
				resetBounds, resetOK := tt.Find("1 時間")
				weekBounds, weekOK := tt.Find("7d")
				if !previousOK || !resetOK || !weekOK || resetBounds.W <= 0 ||
					resetBounds.X+resetBounds.W > previousBounds.X || previousBounds.X+previousBounds.W > weekBounds.X ||
					previousBounds.Y >= resetBounds.Y+resetBounds.H || resetBounds.Y >= previousBounds.Y+previousBounds.H {
					t.Fatalf("compact quota slot did not fit: previous=%+v reset=%+v week=%+v", previousBounds, resetBounds, weekBounds)
				}
				if windows == "" {
					previous := a.previousOverview
					if previous == nil || len(previous.Records) != 1 || len(previous.Records[0].Windows) != 1 ||
						previous.Records[0].Windows[0].ID != "seven_day" {
						t.Fatalf("previous overview must retain only the undisputed weekly record: %+v", previous)
					}
				}
				detail := ui.NewTesterWith(func(c *ui.Context) { a.detail(c, &row, testNow, true) }, 360, 620, ui.TesterOptions{Now: testNow})
				if err := detail.Click(a.text("accountReadingDetails")); err != nil {
					t.Fatal(err)
				}
				detail.Advance(250 * time.Millisecond)
				text := strings.Join(detail.Texts(), " ")
				if !detail.HasText("前回 48%") || !detail.HasText("1 時間") || strings.Contains(text, "不一致") || strings.Contains(text, "89%") ||
					!strings.Contains(text, a.text("previousReading")+" 48%") || !strings.Contains(text, time.Date(2026, 11, 16, 8, 12, 0, 0, time.UTC).Local().Format("01/02 15:04")) {
					t.Fatalf("detail reclaimed a conflicted window: %v", detail.Texts())
				}
			}
			for _, invalidTime := range []string{"2026-10-31T08:12:00Z", "2026-11-16T09:12:00Z"} {
				project(week, strings.Replace(conflict, "2026-11-16T08:12:00Z", invalidTime, 1), "local", "2026-11-16T09:00:00Z", false)
				tt := ui.NewTesterWith(a.View, 360, 620, ui.TesterOptions{Now: testNow})
				if !tt.HasText(a.text("missingValue")) || tt.HasText("前回 48%") || !tt.HasText("1 時間") {
					t.Fatalf("invalid prior observation %s: %v", invalidTime, tt.Texts())
				}
			}
			a.Now = func() time.Time { return testNow.Add(time.Hour) }
			expired := a.MenuBarQuota()
			if expired.Periods[0].Known || strings.Contains(expired.Description, a.text("statuslineConflictHint")) || !expired.Periods[1].Known {
				t.Fatalf("expired conflict: %+v", expired)
			}
			a.Now = func() time.Time { return testNow }
			project(strings.Replace(short, "89", "48", 1)+","+week, "", "cache", "2026-11-16T09:00:00Z", true)
			if gauge := a.MenuBarQuota().Periods[0]; !gauge.Known || gauge.Used != 48 {
				t.Fatalf("new provider response did not restore 5h: %+v", gauge)
			}
			project(week, conflict, "local", "2026-11-16T09:00:00Z", false)
			nextReset := strings.Replace(short, "10:00:00Z", "15:00:00Z", 1)
			project(nextReset+","+week, "", "local", "2026-11-16T09:00:00Z", false)
			if gauge := a.MenuBarQuota().Periods[0]; !gauge.Known || gauge.Used != 89 {
				t.Fatalf("new statusline window did not restore 5h: %+v", gauge)
			}
		})
	}
}

func TestClaudeStatuslineFallbackTakesPriorityOverQuotaHistory(t *testing.T) {
	const short = `{"id":"five_hour","minutes":300,"used_percent":21,"resets_at":"2026-11-16T10:00:00Z"}`
	const weekly = `{"id":"seven_day","minutes":10080,"used_percent":34,"resets_at":"2026-11-16T09:00:20Z"}`
	const history = `"quota_history":[{"id":"seven_day","minutes":10080,"latest_resets_at":"2026-11-16T09:00:20Z","trend":[{"observed_at":"2026-11-16T08:58:00Z","used_percent":41}]}]`
	const fallback = `"statusline_fallback":{"observed_at":"2026-11-16T08:55:00Z","window":` + weekly + `}`
	const account = `"tool":"claude","account":"main","active":true,"quota_generation":"2026-11-01T00:00:00Z","forecasts":[]`

	for _, ingress := range []struct {
		name, marker, delivery, state string
	}{
		{"reopen", "", `"delivery":"cache_replay","time_basis":"unknown"`, "cache_replay"},
		{"manual refresh", `"refresh_projection":true,`, `"delivery":"cache_replay","time_basis":"unknown"`, "cache_replay"},
		{"scheduled", "", `"delivery":"remote_response","time_basis":"client_response","at":"2026-11-16T08:59:00Z"`, "sampled"},
	} {
		t.Run(ingress.name, func(t *testing.T) {
			a := testApp()
			a.live, a.managementCLI = true, true
			a.Accounts = nil
			a.menuBarQuotaPrefs = &MenuBarQuotaPreferences{}
			a.menuBarQuotaTarget = menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: "claude", Account: "main"}

			usage := `"usage":{"source":"cache","observed_at":"2026-11-16T08:59:00Z","observation":{` + ingress.delivery +
				`},"windows":[` + short + `],` + fallback + `}`
			row := account + `,"state":"` + ingress.state + `",` + history + `,` + usage
			raw := []byte(`{"schema_version":1,"event":"snapshot","phase":"complete",` + ingress.marker +
				`"observed_at":"2026-11-16T09:00:00Z","global_isolated":[],"selection_state":"known","accounts":[{` + row + `}]}`)
			if ingress.name == "reopen" {
				inventory, err := decodeAccountInventory(raw)
				if err != nil {
					t.Fatal(err)
				}
				a.applyAccountInventory(inventory, testNow)
			} else {
				snapshot, err := decodeQuota(raw)
				if err != nil {
					t.Fatal(err)
				}
				a.applyQuota(snapshot)
			}
			if tray := a.MenuBarQuota(); tray.Periods != [2]MenuBarQuotaGauge{{true, 21}, {true, 34}} ||
				!strings.Contains(tray.Description, a.text("sourceLocal")+a.separator()+a.exactMinuteTime(testNow.Add(-5*time.Minute))) {
				t.Fatalf("tray dropped the selected statusline fallback: %+v", tray)
			}
			view := ui.NewTesterWith(a.View, 450, 620, ui.TesterOptions{Now: testNow})
			if description := accountDisclosure(t, view, "claude / main").Description; !strings.Contains(description, ("7d 34%"+a.separator())+a.text("sourceLocal")) ||
				!view.HasText("34%") || view.HasText("41%") {
				t.Fatalf("overview replaced the selected statusline fallback: %s, %v", description, view.Texts())
			}
			if delay := a.overviewFrameDelay(testNow); delay != 20*time.Second {
				t.Fatalf("overview redraw should follow the statusline reset: %v", delay)
			}
			reset := testNow.Add(20 * time.Second)
			a.Now = func() time.Time { return reset }
			view = ui.NewTesterWith(a.View, 450, 620, ui.TesterOptions{Now: reset})
			if view.HasText("34%") || !view.HasText("21%") {
				t.Fatalf("only the weekly reading should reset: %v", view.Texts())
			}
			f := a.Accounts[0].Usage.StatuslineFallback
			f.ObservedAt = testNow.Add(-readingFreshness + 10*time.Second)
			withCLIDeadlines(a.Accounts[0].Usage, testNow)
			if delay := a.overviewFrameDelay(testNow); delay != 10*time.Second {
				t.Fatalf("overview redraw should show when the statusline reading needs refresh: %v", delay)
			}
			f.ObservedAt = testNow.Add(-quotaDisplayFreshness + 15*time.Second)
			withCLIDeadlines(a.Accounts[0].Usage, testNow)
			if delay := a.overviewFrameDelay(testNow); delay != 15*time.Second {
				t.Fatalf("overview redraw should follow the statusline observation's display expiry: %v", delay)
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
			watch, watchErr := decodeQuota(cliJSON(t, raw))
			list, listErr := decodeAccountInventory(cliJSON(t, raw))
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
			if tc.windows == "" {
				a.live = true
				a.Now = func() time.Time { return now }
				a.applyQuota(watch)
				row = a.Accounts[0]
				want := ("7d 61%" + a.separator()) + a.text("sourceLocal") + a.separator() + f.ObservedAt.Local().Format("01/02 15:04")
				view := ui.NewTesterWith(func(c *ui.Context) { a.accountRow(c, row, now, 0) }, 360, 600, ui.TesterOptions{Now: now})
				label := accountDisclosure(t, view, "claude / main")
				if label.Name != ("claude / main"+a.separator()+"7d 61%"+a.separator())+a.text("sourceLocal")+a.separator()+a.exactMinuteTime(f.ObservedAt) || !view.HasText("61%") || strings.Contains(label.Description, "61%") {
					t.Errorf("overview should describe the meter once: name %q, description %q, view %v", label.Name, label.Description, view.Texts())
				}
				update := a.quotaRowUpdate(row, now)
				if update.reason != a.text("quotaRetainedLocal") || update.recordingTime != a.text("quotaFileUpdated")+" "+f.ObservedAt.Local().Format("01/02 15:04") {
					t.Errorf("watch status omitted the retained local reading or changed its timestamp: %+v", update)
				}
				detail := ui.NewTesterWith(func(c *ui.Context) { a.detail(c, &row, now, true) }, 360, 620, ui.TesterOptions{Now: now})
				if err := detail.Click(a.text("accountReadingDetails")); err != nil {
					t.Fatal(err)
				}
				detail.Advance(250 * time.Millisecond)
				if detail.HasText(a.text("noReading")) || detail.HasText(a.text("noReadingHint")) ||
					!detail.HasText(want+a.separator()+a.text("recordedReset")+" "+shortResetLiteral(a, f.Window.ResetsAt)) || !detail.HasText(update.text()) {
					t.Errorf("detail missed or contradicted the statusline reading: %v", detail.Texts())
				}
				if got := a.summary(row, f.Window.ResetsAt); got != a.text("noReading") {
					t.Errorf("summary kept a fallback past its reset: %q", got)
				}
				if tc.conflict == "" {
					primary := *row.Usage
					primary.Windows = []Window{{ID: "five_hour", Minutes: 300, Used: 22, ResetsAt: now.Add(-time.Minute)}}
					row.Usage = &primary
					detail = ui.NewTesterWith(func(c *ui.Context) { a.detail(c, &row, now, true) }, 360, 620, ui.TesterOptions{Now: now})
					if !detail.HasText(a.text("previousReading")+(a.separator()+"5h 22%")) || !detail.HasText(want+a.separator()+a.text("recordedReset")+" "+shortResetLiteral(a, f.Window.ResetsAt)) {
						t.Errorf("open fallback hid the elapsed sibling: %v", detail.Texts())
					}
				}
			}
			if tc.name == "partial local callback" {
				f.ObservedAt = now.Add(-time.Minute)
				withCLIDeadlines(row.Usage, now)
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

// An unconfirmed early reset in the CLI's shape keeps the watch snapshot and
// the inventory readable; the window stays out of the current meters like a
// statusline conflict (PRODUCT.md § Early provider resets).
func TestEarlyResetConflictKeepsTheOverviewReadable(t *testing.T) {
	const week = `{"id":"seven_day","minutes":10080,"used_percent":34,"resets_at":"2026-11-20T00:00:00Z"}`
	const history = `"quota_history":[{"id":"five_hour","minutes":300,"latest_resets_at":"2026-11-16T10:00:00Z","trend":[{"observed_at":"2026-11-16T08:58:00Z","used_percent":89}]}],`
	const early = `,"window_conflicts":[{"id":"five_hour","reason":"early_reset_unconfirmed","resets_at":"2026-11-16T12:00:00Z",` +
		`"stale_reading":{"used_percent":89,"resets_at":"2026-11-16T09:00:30Z","observed_at":"2026-11-16T08:12:00Z"},` +
		`"unconfirmed_reading":{"used_percent":0,"observed_at":"2026-11-16T08:58:00Z"}}]`
	row := `{"tool":"claude","account":"main","active":true,"quota_generation":"2026-11-01T00:00:00Z",` + history +
		`"state":"unavailable","forecasts":[],"usage":{"source":"local","observed_at":"2026-11-16T09:00:00Z",` +
		`"observation":{"delivery":"local_file","time_basis":"unknown"},"windows":[` + week + `]` + early + `}}`
	raw := []byte(`{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":"2026-11-16T09:00:00Z","global_isolated":[],"selection_state":"known","accounts":[` + row + `]}`)
	snapshot, err := decodeQuota(cliJSON(t, raw))
	if err != nil || len(snapshot.Accounts) != 1 {
		t.Fatalf("watch snapshot: %+v %v", snapshot, err)
	}
	// The stale provider reading keeps the period's place, and the unconfirmed
	// value and its reason are in the details (PRODUCT.md § Early provider
	// resets).
	a := testApp()
	a.Japanese, a.live, a.managementCLI = true, true, true
	a.Accounts = nil
	a.menuBarQuotaPrefs = &MenuBarQuotaPreferences{}
	a.menuBarQuotaTarget = menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: "claude", Account: "main"}
	a.applyQuota(snapshot)
	tt := ui.NewTesterWith(a.View, 360, 620, ui.TesterOptions{Now: testNow})
	const unconfirmed = "リセットされた可能性 0%（未確認: 提供元の新しい値を未取得）"
	if hint := a.statuslineConflictHint(a.Accounts[0], "five_hour", testNow); !tt.HasText("古い値 89%") ||
		!strings.Contains(hint, "古い値 89%") || !strings.Contains(hint, unconfirmed) {
		t.Fatalf("early-reset display: texts=%v hint=%q", tt.Texts(), hint)
	}
	// The stale reading resets before every other deadline of the row, so
	// the menu bar and the overview frame change first at that reset.
	staleReset := time.Date(2026, 11, 16, 9, 0, 30, 0, time.UTC)
	if status := a.MenuBarQuota(); status.Periods[0].Known || !strings.Contains(status.Description, "リセットされた可能性") ||
		!status.NextChange.Equal(staleReset) {
		t.Fatalf("menu bar: %+v", status)
	}
	if delay := a.overviewFrameDelay(testNow); delay != staleReset.Sub(testNow) {
		t.Fatalf("overview frame delay = %v, want %v", delay, staleReset.Sub(testNow))
	}
	if p := a.overviewPeriod(a.Accounts[0], Window{ID: "five_hour", Minutes: 300}, false, false, testNow); p.value != "古い値 89%" ||
		p.countdown != staleReset.Sub(testNow) || p.secondary != "リセットされた可能性 0%（未確認）" || !tt.HasText(p.secondary) {
		t.Fatalf("the stale reading did not count down to its own reset: %+v", p)
	}
	afterStale := staleReset.Add(time.Minute)
	if p := a.overviewPeriod(a.Accounts[0], Window{ID: "five_hour", Minutes: 300}, false, false, afterStale); p.value == "古い値 89%" ||
		!strings.Contains(p.description, "古い値のリセット日時を過ぎました") {
		t.Fatalf("the stale reading outlived its reset: %+v", p)
	}
	if _, err := decodeAccountInventory(cliJSON(t, raw)); err != nil {
		t.Fatalf("inventory: %v", err)
	}
	if _, ok := messages["launchReason_early_reset_unconfirmed"]; !ok {
		t.Fatal("the reason has no launch text")
	}
}

func TestEarlyResetConflictRejectsUnusableReadings(t *testing.T) {
	now := time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC)
	used := func(v float64) *float64 { return &v }
	valid := func() windowConflict {
		return windowConflict{
			ID: "five_hour", Reason: "early_reset_unconfirmed", ResetsAt: now.Add(3 * time.Hour),
			StaleReading: &staleReading{UsedPercent: used(89), ResetsAt: now.Add(time.Hour), ObservedAt: now.Add(-time.Hour)},
			Unconfirmed:  &callbackReading{UsedPercent: used(0), ObservedAt: now.Add(-time.Minute)},
		}
	}
	for name, edit := range map[string]func(*windowConflict){
		"valid":                     func(*windowConflict) {},
		"other reason":              func(c *windowConflict) { c.Reason = "statusline_conflict" },
		"stale reset passed":        func(c *windowConflict) { c.StaleReading.ResetsAt = now },
		"stale reset not earlier":   func(c *windowConflict) { c.StaleReading.ResetsAt = c.ResetsAt },
		"future stale observation":  func(c *windowConflict) { c.StaleReading.ObservedAt = now.Add(time.Second) },
		"missing unconfirmed value": func(c *windowConflict) { c.Unconfirmed.UsedPercent = nil },
		"percentage out of range":   func(c *windowConflict) { c.StaleReading.UsedPercent = used(101) },
	} {
		c := valid()
		edit(&c)
		if _, _, ok := c.earlyReset(now); ok != (name == "valid") {
			t.Errorf("%s: ok=%v", name, ok)
		}
	}
	// The display changes first at the stale reading's reset, then at the
	// conflict's own.
	c := valid()
	if next := c.nextChange(now); !next.Equal(c.StaleReading.ResetsAt) {
		t.Errorf("next change before the stale reset = %v", next)
	}
	if next := c.nextChange(c.StaleReading.ResetsAt); !next.Equal(c.ResetsAt) {
		t.Errorf("next change after the stale reset = %v", next)
	}
}
