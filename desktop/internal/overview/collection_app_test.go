package overview

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func TestCodexLiveFileSettingsShowRecordedSelection(t *testing.T) {
	a := testApp()
	a.Collector = &Collector{startCodexLiveFile: func(string) (runner.WatchProcess, error) {
		t.Fatal("rendering settings must not start a watch")
		return nil, errRead
	}}
	a.setManagementSection(managementSettings)
	tt := ui.NewTester(a.ManagementView, 480, 560)
	const absent = "No global isolated Codex account selected"
	const present = "Recorded isolated selection · main"
	const unknown = "Global selection/mode unknown"
	for _, tc := range []struct {
		isolated []isolatedSelection
		want     string
		enabled  bool
	}{
		{isolated: []isolatedSelection{}},
		{isolated: []isolatedSelection{}, want: absent, enabled: true},
		{isolated: []isolatedSelection{{Tool: "codex", Account: "main", Home: "/code/main-app"}}, want: present, enabled: true},
		{want: unknown, enabled: true},
	} {
		snapshot := quotaSnapshot{SelectionState: "unknown", ObservedAt: testNow}
		if tc.isolated != nil {
			snapshot.SelectionState, snapshot.Isolated = "known", &tc.isolated
		}
		a.applyQuota(snapshot)
		a.Collector.selectCodexLiveFile(tc.enabled)
		tt.Frame()
		for _, label := range []string{absent, present, unknown} {
			if _, ok := tt.AccessByRole(ui.RoleStatus, label); ok != (label == tc.want) {
				t.Fatalf("selection %q, trial %t: wrong visibility for %q", snapshot.SelectionState, tc.enabled, label)
			}
		}
	}
}

func TestSharedCodexCollectionKeepsChosenAccountAndOtherRows(t *testing.T) {
	a := testApp()
	a.Collector = &Collector{startCodexSharedFile: func(string, string) (runner.WatchProcess, error) {
		t.Fatal("choosing an account must not start collection")
		return nil, errRead
	}}
	a.setManagementSection(managementSettings)
	setAccount := func(active string) {
		isolated := []isolatedSelection{}
		account := func(name string) quotaAccount {
			selected := name == active
			return quotaAccount{Tool: "codex", Name: name, Active: &selected, State: "unavailable"}
		}
		a.applyQuota(quotaSnapshot{
			SelectionState: "known", Isolated: &isolated, ObservedAt: testNow,
			Accounts: []quotaAccount{account("main"), account("side")},
		})
	}
	setAccount("main")
	tt := ui.NewTester(a.ManagementView, 480, 560)
	label := fmt.Sprintf(a.text("collectionCodexSharedFile"), "main")
	choice, hasChoice := tt.AccessByRole(ui.RoleCheckBox, label)
	resume, hasResume := tt.AccessByRole(ui.RoleButton, a.text("collectionStart"))
	if !hasChoice || !hasResume || choice.Bounds.Y >= resume.Bounds.Y {
		t.Fatal("shared source must be visible before the collection action", choice, resume)
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	setAccount("side")
	tt.Frame()
	if node, ok := tt.AccessByRole(ui.RoleCheckBox, label); !ok || !node.Checked || node.Disabled {
		t.Fatal("selection change must leave the explicit choice visible until cleared")
	}
	if _, ok := tt.AccessByRole(ui.RoleAlert, a.text("collectionCodexSharedSelectionChanged")); !ok {
		t.Fatal("selection warning must appear with collection details closed")
	}
	if len(a.Accounts) != 2 || !a.Accounts[1].Active || a.Accounts[1].QuotaState != "" {
		t.Fatal("the other account must stay visible without a watcher error")
	}
}

func TestCodexLiveFileChoiceAppliesOnResume(t *testing.T) {
	a := testApp()
	prefs := CollectionPreferences{filepath.Join(t.TempDir(), "collection.json")}
	if err := prefs.Save(false); err != nil {
		t.Fatal(err)
	}
	queue := make(chan func(), 8)
	a.Publish = func(fn func()) { queue <- fn }
	started := make(chan string, 2)
	start := func(name string) runner.WatchStart {
		return func(string) (runner.WatchProcess, error) {
			started <- name
			return newFakeWatch(), nil
		}
	}
	collector, err := NewCollector("/tmp/kae", start("saved"), func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("source choice invoked an unrelated read")
		return runner.ReadResult{}, errRead
	})
	if err != nil {
		t.Fatal(err)
	}
	collector.startCodexLiveFile = start("live")
	if err := a.ConfigureCollection(collector, prefs); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	a.setManagementSection(managementSettings)
	tt := ui.NewTester(a.ManagementView, 480, 560)
	label := a.text("collectionCodexLiveFile")
	waitForSettings := func() {
		for a.collectionBusy {
			receiveUpdate(t, queue)()
		}
		tt.Frame()
	}
	for _, trial := range []bool{true, false} {
		if tt.HasText(a.text("collectionCodexLiveFileStopFirst")) {
			t.Fatal("stop guidance is visible while the source is editable")
		}
		if node, ok := tt.AccessByRole(ui.RoleCheckBox, label); !ok || node.Disabled || node.Checked == trial {
			t.Fatal("unexpected stopped control state", node)
		}
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		persisted, err := prefs.Load()
		if len(started) != 0 || err != nil || persisted != !trial {
			t.Fatal("the choice alone started collection or changed its preference", err)
		}
		for i := 0; i < 3 && !tt.Focused(a.text("collectionStart")); i++ {
			tt.Key(0, ui.KeyTab)
		}
		if !tt.Focused(a.text("collectionStart")) {
			t.Fatal("resume was unreachable from the source choice", tt.Texts())
		}
		tt.Key(0, ui.KeyEnter)
		waitForSettings()
		if !tt.HasText(a.text("collectionCodexLiveFileStopFirst")) {
			t.Fatal("disabled source has no visible stop guidance")
		}
		if !tt.Focused(a.text("collectionStop")) {
			t.Fatal("resume lost keyboard focus after changing to Stop")
		}
		select {
		case got := <-started:
			if (got == "live") != trial {
				t.Fatalf("started %s, wanted live=%t", got, trial)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("resume did not start a watch")
		}
		if node, ok := tt.AccessByRole(ui.RoleCheckBox, label); !ok || !node.Disabled || node.Checked != trial {
			t.Fatal("source remained editable during collection or lost its state", node)
		}
		if trial {
			if err := tt.Click(a.text("sourceChoiceDemo")); err != nil {
				t.Fatal(err)
			}
			for a.loading {
				receiveUpdate(t, queue)()
			}
		} else {
			if err := tt.Click(a.text("collectionStop")); err != nil {
				t.Fatal(err)
			}
		}
		waitForSettings()
	}
}

func TestLocalCollectionKeepsManualReadsLocalAndRejectsProviderStream(t *testing.T) {
	a := testApp()
	a.Japanese = true
	queue := make(chan func(), 8)
	a.Publish = func(fn func()) { queue <- fn }
	binary := filepath.Join(t.TempDir(), "kae")
	reader, err := NewReader(binary, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		if request.Binary != binary {
			t.Errorf("unexpected reader binary: %q", request.Binary)
		}
		var body string
		switch {
		case slices.Equal(request.Args, []string{"ls", "account", "--cached-only", "--json"}):
			body = accountJSON
		case slices.Equal(request.Args, []string{"ls", "pin", "--json"}):
			body = `{"schema_version":1,"bound_directories":[]}`
		case slices.Equal(request.Args, []string{"ls", "kae", "--json"}):
			body = `{"schema_version":1,"tool":"kae","places":[]}`
		default:
			t.Errorf("non-local read: %v", request.Args)
		}
		return runner.ReadResult{Stdout: []byte(body)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	p := newFakeWatch()
	collector, err := NewLocalCollector(binary, func(string) (runner.WatchProcess, error) { return p, nil },
		func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
			t.Error("local collection attempted to clear history")
			return runner.ReadResult{}, nil
		})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	if err := collector.Clear(context.Background()); err == nil {
		t.Fatal("local collector allowed clearing history")
	}
	if err := a.ConfigureCollection(collector, CollectionPreferences{filepath.Join(t.TempDir(), "collection.json")}); err != nil {
		t.Fatal(err)
	}
	a.refresh(true)
	receiveUpdate(t, queue)()
	if !a.live || a.failed || len(a.Accounts) != 4 {
		t.Fatal("manual local read did not populate the overview")
	}

	snapshot := `{
		"schema_version":1,"event":"snapshot","phase":"complete",
		"observed_at":"2026-11-17T00:00:00Z","selection_state":"known","global_isolated":[],
		"accounts":[
			{"tool":"claude","account":"main","active":true,"state":"unavailable","forecasts":[]},
			{"tool":"codex","account":"main","active":true,"state":"unavailable","forecasts":[],
			 "usage":{"source":"local","observed_at":"2026-11-17T00:00:00Z",
			 "observation":{"delivery":"local_file","time_basis":"unknown"},
			 "windows":[{"id":"five_hour","minutes":300,"used_percent":36,"resets_at":"2026-11-17T02:00:00Z"}]}},
			{"tool":"codex","account":"side","active":false,"state":"cache_replay","forecasts":[],
			 "usage":{"source":"cache","observed_at":"2026-11-17T00:00:00Z",
			 "observation":{"delivery":"cache_replay","time_basis":"unknown"},
			 "windows":[{"id":"five_hour","minutes":300,"used_percent":45,"resets_at":"2026-11-17T02:00:00Z"}]}}
		]}`
	a.Now = func() time.Time { return time.Date(2026, 11, 17, 0, 1, 0, 0, time.UTC) }
	a.StartOverview()
	p.lines <- cliJSON(t, []byte(snapshot))
	receiveUpdate(t, queue)()
	if a.collectionState != "collecting" || len(a.Accounts) != 3 || a.Accounts[1].Usage == nil ||
		a.Accounts[1].Usage.Source != "local" || a.Accounts[2].Usage == nil || a.Accounts[2].Usage.Source != "cache" {
		t.Fatal("watch lost local or cache provenance")
	}
	if a.overviewSourceLabel() != a.text("localQuotaCompact") || a.forecastEmptyState(a.Now(), false) != "forecastLocalEmpty" {
		t.Fatal("overview and outlook did not identify local mode")
	}
	list := ui.NewTester(a.View, 450, 580)
	listText := strings.Join(list.Texts(), "\n")
	for _, want := range []struct{ name, timeLabel string }{{"codex / main", "ファイル更新"}, {"codex / side", "記録"}} {
		row := accountDisclosure(t, a.Japanese, list, want.name)
		if !strings.Contains(row.Description, want.timeLabel) {
			t.Fatalf("local account %s lacked its source-specific time label: %q", want.name, row.Description)
		}
		listText += "\n" + row.Description
	}
	for _, key := range []string{"quotaRowUnavailable", "quotaRowReplay"} {
		if strings.Contains(listText, a.text(key)) {
			t.Fatalf("local rows showed provider status %q", a.text(key))
		}
	}
	reading := &a.Accounts[1]
	fileTime := "ファイル更新 " + reading.Usage.ObservedAt.Local().Format("01/02 15:04")
	for i := 0; i < 25 && !list.Focused(accountDisclosure(t, a.Japanese, list, "codex / main").Name); i++ {
		list.Key(0, ui.KeyTab)
	}
	if !list.Focused(accountDisclosure(t, a.Japanese, list, "codex / main").Name) {
		t.Fatal("keyboard could not reach the local account row")
	}
	list.Key(0, ui.KeyEnter)
	openAccountReadingDetails(t, a, list)
	if !list.HasText(a.text("sourceLocal")) || !list.HasText(windowName(reading.Usage.Windows[0])+"、残り 64%") {
		t.Fatal("local account details lost source or usage")
	}
	if !list.HasText(fileTime) || !list.HasText(a.text("ageUnknown")) {
		t.Fatal("keyboard-opened details did not show that the reading time is unknown")
	}
	writeTestPNG(t, os.Getenv("KAE_QUOTA_STATE_RENDERS"), "local-file-evidence-ja", list.Image())
	for _, key := range []string{"quotaRowUnavailable", "responseTimeUnknown", "quotaObservationDetails"} {
		if list.HasText(a.text(key)) {
			t.Fatalf("local details showed provider status %q", a.text(key))
		}
	}
	a.setManagementSection(managementSettings)
	settings := ui.NewTester(a.ManagementView, 450, 500)
	receiveUpdate(t, queue)()
	settings.Frame()
	if settings.HasText(a.text("collectionLocalPolicy")) || settings.HasText(a.text("collectionClear")) {
		t.Fatal("local-only settings initially show the policy or a history deletion control")
	}
	if err := settings.Click(a.text("collectionDetails")); err != nil {
		t.Fatal(err)
	}
	if !settings.HasText(a.text("collectionLocalPolicy")) || settings.HasText(a.text("collectionClear")) {
		t.Fatal("local-only settings incorrectly offer history deletion")
	}

	provider := strings.Replace(string(quotaFixture(t)), `"event":"snapshot"`, `"event":"snapshot","phase":"complete"`, 1)
	p.lines <- []byte(provider)
	receiveUpdate(t, queue)()
	if a.collectionState != "unavailable" || !a.collectionWarning || len(a.Accounts) != 3 || len(a.Accounts[0].Forecasts) != 0 {
		t.Fatal("a provider-capable snapshot replaced local readings")
	}
}

func TestCodexQuotaRecordTimeJapaneseNarrowLayout(t *testing.T) {
	const fileTime = "2026-11-17T00:00:00Z"
	for _, tc := range []struct {
		name, recordTime    string
		stale, displayStale bool
	}{
		{"fresh", "2026-11-16T23:59:12.345Z", false, false},
		{"recheck after unrelated append", "2026-11-16T23:50:12.345Z", true, false},
		{"stale after unrelated append", "2026-11-16T23:00:12.345Z", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observation := fmt.Sprintf(`{"delivery":"local_file","time_basis":"unknown","recorded_at":%q}`, tc.recordTime)
			account := fmt.Sprintf(quotaRecordAccount, "codex", "unavailable", "local", fileTime, observation)
			snapshot, err := decodeQuota(cliJSON(t, quotaRecordSnapshot(account)))
			if err != nil || !snapshot.validLocalOnly() {
				t.Fatalf("invalid local quota fixture: %v", err)
			}
			a := testApp()
			a.Japanese = true
			a.Collector = &Collector{localOnly: true}
			a.collectionState = "collecting"
			now := snapshot.ObservedAt.Add(time.Minute)
			a.Now = func() time.Time { return now }
			a.applyQuota(snapshot)
			row := a.Accounts[0]
			// The CLI times a recheck from the record time, as the display does.
			if stale(row, now) != tc.stale || a.readingStale(row, now) != tc.stale ||
				(len(a.limitEvents(now)) == 0) != tc.stale {
				t.Fatalf("the CLI deadline from the record time did not decide the recheck, the display and the outlook (want stale=%t)", tc.stale)
			}

			list := ui.NewTester(func(c *ui.Context) { a.accountRow(c, row, now, 0) }, 360, 500)
			recorded := mustQuotaTestTime(t, tc.recordTime).Local()
			short := "記録時刻 " + recorded.Format("01/02 15:04")
			node := accountDisclosure(t, a.Japanese, list, "codex / main")
			_, hasIndicator := list.Find(short + testSeparator(a.Japanese) + a.text("stale"))
			if !strings.Contains(node.Description, "記録時刻 ") || hasIndicator != tc.displayStale {
				t.Fatalf("unexpected account row evidence: %+v; %v", node, list.Texts())
			}
			a.openDetail(row.key())
			details := ui.NewTester(a.View, 360, 500)
			openAccountReadingDetails(t, a, details)
			scrollToDetailItem(t, a, details, a.text("sourceLocal"))
			file := mustQuotaTestTime(t, fileTime).Local()
			node, ok := details.AccessByRole(ui.RoleText, short)
			wantHelp := "記録時刻 " + recorded.Local().Format("2006-01-02 15:04:05.999999999") + "、ファイル更新 " + file.Local().Format("2006-01-02 15:04:05.999999999")
			if !ok || node.Offscreen || node.Description != wantHelp || strings.Contains(strings.Join(details.Texts(), "\n"), "取得時刻不明") {
				t.Fatalf("unexpected account detail evidence: %+v; %v", node, details.Texts())
			}
			if tc.displayStale {
				directory := os.Getenv("KAE_QUOTA_STATE_RENDERS")
				writeTestPNG(t, directory, "codex-quota-record-time-list-ja", list.Image())
				writeTestPNG(t, directory, "codex-quota-record-time-detail-ja", details.Image())
			}
		})
	}
}

func drainCollection(t *testing.T, queue <-chan func(), until func() bool) {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for !until() {
		select {
		case fn := <-queue:
			fn()
		case <-deadline.C:
			t.Fatal("collection callback did not finish")
		}
	}
}

// A snapshot that names a cursor account leaves no cursor row.
func TestApplyQuotaDropsHiddenTools(t *testing.T) {
	a := testApp()
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	hidden := snapshot.Accounts[0]
	hidden.Tool = "cursor"
	snapshot.Accounts = append(snapshot.Accounts, hidden)
	a.applyQuota(snapshot)
	if len(a.Accounts) != 1 || a.Accounts[0].Tool != "claude" {
		t.Fatalf("rows after the snapshot: %+v", a.Accounts)
	}
}

func TestCollectionAppLifecyclePreferencesAndSourceGuard(t *testing.T) {
	a := testApp()
	queue := make(chan func(), 32)
	a.Publish = func(fn func()) { queue <- fn }
	processes := make(chan *fakeWatch, 4)
	c, err := NewCollector("/tmp/kae", func(string) (runner.WatchProcess, error) { p := newFakeWatch(); processes <- p; return p, nil }, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"ok":true}`)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	prefs := CollectionPreferences{filepath.Join(t.TempDir(), "collection.json")}
	if err := a.ConfigureCollection(c, prefs); err != nil {
		t.Fatal(err)
	}
	a.StartCollection()
	p := <-processes
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	a.Now = func() time.Time { return snapshot.ObservedAt }
	p.lines <- quotaAuthFixture(t, `,"credential":"expiring","relogin_by":"2026-11-18T00:00:00Z"`)
	drainCollection(t, queue, func() bool { return a.live })
	if len(a.Accounts) != 1 || a.Accounts[0].Credential != "expiring" || a.collectionState != "collecting" {
		t.Fatal("watch lost saved authentication or source")
	}
	p.lines <- quotaAuthFixture(t, `,"credential":"stale"`)
	paused := receiveUpdate(t, queue)
	a.switchApplying = true
	paused()
	a.switchApplying = false
	if a.Accounts[0].Credential != "expiring" {
		t.Fatal("late authentication applied while switch was paused")
	}
	a.CloseOverview()
	a.CloseManagement()
	select {
	case <-p.stopped:
		t.Fatal("view close stopped collection")
	default:
	}
	// Queue a valid old-source event, then choose demo before applying it.
	p.lines <- quotaAuthFixture(t, `,"credential":"stale"`)
	var late func()
	select {
	case late = <-queue:
	case <-time.After(3 * time.Second):
		t.Fatal("no late event")
	}
	a.setManagementSection(managementSettings)
	settings := ui.NewTester(a.ManagementView, 560, 650)
	if err := settings.Click(a.text("sourceChoiceDemo")); err != nil {
		t.Fatal(err)
	}
	late()
	drainCollection(t, queue, func() bool { return !a.loading })
	if a.live || len(a.Accounts) != 4 {
		t.Fatal("late watch snapshot revived live source")
	}
	a.SetCollectionEnabled(false)
	drainCollection(t, queue, func() bool { return !a.collectionBusy })
	if enabled, err := prefs.Load(); enabled || err != nil {
		t.Fatal("stop choice not saved")
	}
	settings.Frame()
	if err := settings.Click(a.text("collectionStart")); err != nil {
		t.Fatal(err)
	}
	p2 := <-processes
	drainCollection(t, queue, func() bool { return !a.collectionBusy })
	p2.lines <- quotaFixture(t)
	drainCollection(t, queue, func() bool { return a.collectionState == "collecting" })
	if a.Accounts[0].Credential != "" || !a.Accounts[0].ReloginBy.IsZero() {
		t.Fatal("old stream retained earlier authentication")
	}
	p2.lines <- quotaAuthFixture(t, `,"credential":"stale"`)
	late = receiveUpdate(t, queue)
	settings.Frame()
	if err := settings.Click(a.text("collectionStop")); err != nil {
		t.Fatal(err)
	}
	drainCollection(t, queue, func() bool { return !a.collectionBusy })
	a.SetCollectionEnabled(true)
	p3 := <-processes
	drainCollection(t, queue, func() bool { return !a.collectionBusy })
	p3.lines <- quotaAuthFixture(t, `,"credential":"ok","relogin_by":"2026-12-01T00:00:00Z"`)
	drainCollection(t, queue, func() bool { return a.collectionState == "collecting" })
	late()
	if a.Accounts[0].Credential != "ok" || a.Accounts[0].ReloginBy.Format(time.RFC3339) != "2026-12-01T00:00:00Z" {
		t.Fatal("old generation replaced fresh saved authentication")
	}
	a.ClearCollection()
	drainCollection(t, queue, func() bool { return !a.collectionBusy })
	if a.collectionState != "cleared" || len(a.Accounts[0].Forecasts) != 0 {
		t.Fatal("clear result not reflected")
	}
	if raw, err := os.ReadFile(prefs.Path); err != nil || string(raw) != "{\"enabled\":false}\n" {
		t.Fatal("saved authentication entered collection preferences", err)
	}
	a.Close()
	select {
	case <-p3.stopped:
	default:
		t.Fatal("quit returned before signal")
	}
	a2 := testApp()
	if err := a2.ConfigureCollection(c, prefs); err != nil || a2.collectionEnabled {
		t.Fatal("restart did not preserve stop")
	}
}

func TestCollectionClearFailureAndUnsupportedKeepManual(t *testing.T) {
	a := testApp()
	queue := make(chan func(), 8)
	a.Publish = func(fn func()) { queue <- fn }
	c, _ := NewCollector("/tmp/kae", func(string) (runner.WatchProcess, error) { return nil, errors.New("CANARY") }, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"ok":false,"message":"CANARY"}`)}, nil
	})
	if err := a.ConfigureCollection(c, CollectionPreferences{filepath.Join(t.TempDir(), "collection.json")}); err != nil {
		t.Fatal(err)
	}
	a.StartCollection()
	drainCollection(t, queue, func() bool { return a.collectionState == "unavailable" })
	if !strings.Contains(a.collectionStatus(), "unavailable") || strings.Contains(a.collectionStatus(), "CANARY") {
		t.Fatal(a.collectionStatus())
	}
	a.LiveSource = func(context.Context) ([]Account, error) { return []Account{{Tool: "claude", Name: "main"}}, nil }
	a.refresh(true)
	drainCollection(t, queue, func() bool { return !a.loading })
	if !a.live {
		t.Fatal("manual compatibility lost")
	}
	a.ClearCollection()
	drainCollection(t, queue, func() bool { return !a.collectionBusy })
	if a.collectionState != "clearFailed" || strings.Contains(a.collectionStatus(), "CANARY") {
		t.Fatal("false clear success")
	}
	a.Close()
}

func TestQuotaProjectionAndConditionalEstimate(t *testing.T) {
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	a := testApp()
	a.applyQuota(snapshot)
	a.collectionState = "collecting"
	row := a.Accounts[0]
	w := row.Usage.Windows[0]
	now := snapshot.ObservedAt
	if got := a.numericForecast(row, w, now); got != "Limit ~1h" {
		t.Fatal(got)
	}
	for _, change := range []string{"expired", "future", "future-observation", "reversed-observation", "old-observation", "clock-reversed", "reached", "stopped", "basis", "cache", "reset", "elapsed"} {
		t.Run(change, func(t *testing.T) {
			copy := row
			copy.Forecasts = append([]Forecast(nil), row.Forecasts...)
			usage := *row.Usage
			observation := *usage.Observation
			usage.Observation = &observation
			copy.Usage = &usage
			window := w
			at := now
			a.collectionState = "collecting"
			switch change {
			case "expired":
				at = now.Add(15 * time.Minute)
			case "future":
				at = now.Add(-time.Second)
			case "future-observation":
				observation.At = now.Add(time.Second)
			case "reversed-observation":
				copy.QuotaObservedAt = now.Add(-time.Second)
			case "old-observation":
				observation.At = now.Add(-15 * time.Minute)
			case "clock-reversed":
				copy.Forecasts[0].State = "clock_reversed"
				copy.Forecasts[0].SecondsToLimit = nil
			case "reached":
				window.Used = 100
			case "stopped":
				a.collectionState = "stopped"
			case "basis":
				observation.TimeBasis = "unknown"
			case "cache":
				observation.Delivery = "cache_replay"
			case "reset":
				window.ResetsAt = window.ResetsAt.Add(time.Minute)
			case "elapsed":
				short := int64(30)
				copy.Forecasts[0].SecondsToLimit = &short
				at = now.Add(time.Minute)
			}
			if got := a.numericForecast(copy, window, at); got != "" {
				t.Fatal("invented estimate", got)
			}
		})
	}
	// Shared recorded main and independently selected side must remain distinct.
	snapshot.Isolated = &[]isolatedSelection{{Tool: "claude", Account: "side", Home: "/tmp/isolated"}}
	a.applyQuota(snapshot)
	if a.Accounts[0].GlobalMode != "isolated" || a.activeLabel(a.Accounts[0]) != a.text("sharedRecorded") {
		t.Fatal("isolated conflated with shared")
	}
	snapshot.SelectionState = "unknown"
	snapshot.Isolated = nil
	snapshot.Accounts[0].Active = nil
	a.applyQuota(snapshot)
	if globalMarked(a.Accounts[0]) || a.Accounts[0].GlobalMode != "unknown" {
		t.Fatal("unknown selection inferred active")
	}
}

func TestForecastExplanationLocalSuppression(t *testing.T) {
	for _, tc := range []struct {
		name, en, ja string
		// attention is the i18n key of the short word the detail keeps visible.
		attention string
	}{
		{"stopped", "No numerical estimate while collection is inactive", "計測していないため数値の予測は表示しません", "forecastAttentionNotCollecting"},
		{"demo", "No numerical estimate while collection is inactive", "計測していないため数値の予測は表示しません", "forecastAttentionNotCollecting"},
		{"loading", "Refreshing readings; no numerical estimate", "記録を更新中のため数値の予測は表示しません", "forecastAttentionRefreshing"},
		{"failed", "Reading failed; no numerical estimate", "記録の取得に失敗したため数値の予測は表示しません", "forecastAttentionReadFailed"},
		{"pending", "Refreshing readings; no numerical estimate", "記録を更新中のため数値の予測は表示しません", "forecastAttentionRefreshing"},
		{"request_failed", "Reading failed; no numerical estimate", "記録の取得に失敗したため数値の予測は表示しません", "forecastAttentionReadFailed"},
		{"cache_replay", "No new provider response", "新しい応答なし", ""},
		{"unavailable", "Saved reading", "保存済みの記録", ""},
		{"cache", "Estimate expired or response time unavailable", "予測が古いか、応答時刻を確認できません", ""},
		{"stale", "Estimate expired or response time unavailable", "予測が古いか、応答時刻を確認できません", ""},
		{"future", "Estimate expired or response time unavailable", "予測が古いか、応答時刻を確認できません", ""},
		{"missing-timing", "Estimate expired or response time unavailable", "予測が古いか、応答時刻を確認できません", ""},
		{"elapsed", "Estimated time passed. Waiting for a new reading.", "予測時刻を経過。次の取得待ち", "forecastAttentionWaiting"},
		{"reset-first", "At this pace, reset comes first", "このペースでは先にリセットされる見込みです", ""},
		{"reset-first-old-period", "Reset continuity unknown", "リセットの連続性を確認できません", ""},
		{"reached", "Reached at observation", "観測時に上限到達", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot, err := decodeQuota(quotaFixture(t))
			if err != nil {
				t.Fatal(err)
			}
			a := testApp()
			a.applyQuota(snapshot)
			a.collectionState = "collecting"
			row := a.Accounts[0]
			w := row.Usage.Windows[0]
			now := snapshot.ObservedAt
			switch tc.name {
			case "stopped":
				a.collectionState = "stopped"
			case "demo":
				a.live = false
			case "loading":
				a.loading = true
			case "failed":
				a.failed = true
			case "request_failed", "unavailable", "cache_replay", "pending":
				row.QuotaState = tc.name
			case "cache":
				row.Usage.Observation.Delivery = "cache_replay"
			case "stale":
				now = now.Add(15 * time.Minute)
			case "future":
				now = now.Add(-time.Second)
			case "missing-timing":
				row.Usage.Observation = nil
			case "elapsed":
				seconds := int64(30)
				row.Forecasts[0].SecondsToLimit = &seconds
				now = now.Add(time.Minute)
			case "reset-first":
				row.Forecasts[0].State = "reset_first"
				a.collectionState = "stopped"
			case "reset-first-old-period":
				row.Forecasts[0].State = "reset_first"
				row.Forecasts[0].SecondsToLimit = nil
				w.ResetsAt = w.ResetsAt.Add(time.Hour)
			case "reached":
				row.Forecasts[0].State = "reached"
				w.Used = 100
				a.failed = true
			}
			for _, ja := range []bool{false, true} {
				a.Japanese = ja
				want := tc.en
				if ja {
					want = tc.ja
				}
				if got := a.numericForecast(row, w, now); got != "" {
					t.Fatalf("invented numeric forecast: %q", got)
				}
				wantAttention := ""
				if tc.attention != "" {
					wantAttention = a.text(tc.attention)
				}
				if got, attention := a.forecastUnavailable(row, w, now); got != want || attention != wantAttention {
					t.Fatalf("Japanese=%t: explanation=%q %q, want %q %q", ja, got, attention, want, wantAttention)
				}
			}
		})
	}
}

func TestQuotaEstimateAgesFromResponse(t *testing.T) {
	for _, tc := range []struct {
		name          string
		used          float64
		seconds       int64
		snapshotDelay time.Duration
		displayDelay  time.Duration
		want          string
	}{
		// CLI observations at t0-20m: 59%, t0-10m: 79%, t0: 99%, with
		// reset at t0+2h, produce a 30-second estimate at the t0 response.
		{"elapsed-before-snapshot", 99, 30, time.Minute, time.Minute, ""},
		{"positive-after-delayed-snapshot", 30, 3600, 2 * time.Minute, 3 * time.Minute, "Limit ~57m"},
		{"older-than-ten-minutes", 30, 3600, 0, 11 * time.Minute, "Limit ~49m"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot, err := decodeQuota(quotaFixture(t))
			if err != nil {
				t.Fatal(err)
			}
			t0 := snapshot.ObservedAt
			snapshot.ObservedAt = t0.Add(tc.snapshotDelay)
			// A second period has already reset and cannot invalidate the five-hour response.
			snapshot.Accounts[0].Usage.Windows = append(snapshot.Accounts[0].Usage.Windows, Window{ID: "seven_day", Minutes: 10080, Used: 100, ResetsAt: t0})
			snapshot.Accounts[0].Usage.Windows[0].Used = tc.used
			snapshot.Accounts[0].Forecasts[0].SecondsToLimit = &tc.seconds
			a := testApp()
			a.applyQuota(snapshot)
			a.collectionState = "collecting"
			row := a.Accounts[0]
			if got := a.numericForecast(row, row.Usage.Windows[0], t0.Add(tc.displayDelay)); got != tc.want {
				t.Fatalf("estimate = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestOverviewRedrawsWhenForecastExpires(t *testing.T) {
	for _, tc := range []struct {
		name    string
		age     time.Duration
		seconds int64
		outlook bool
	}{
		{"elapsed estimate in overview", 10 * time.Second, 30, false},
		{"stale response in outlook", 14*time.Minute + 40*time.Second, 3600, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot, err := decodeQuota(quotaFixture(t))
			if err != nil {
				t.Fatal(err)
			}
			account := &snapshot.Accounts[0]
			responseAt := account.Usage.Observation.At
			snapshot.ObservedAt = responseAt.Add(5 * time.Second)
			window := account.Usage.Windows[0]
			account.Forecasts[0].SecondsToLimit = &tc.seconds
			if !tc.outlook {
				later := int64(200)
				weekly := Window{ID: "seven_day", Minutes: 10080, Used: 30, ResetsAt: window.ResetsAt}
				weeklyForecast := Forecast{
					ID: weekly.ID, Minutes: weekly.Minutes, State: "numeric",
					Basis: "client_response", SecondsToLimit: &later, ResetsAt: weekly.ResetsAt,
				}
				account.Usage.Windows = append([]Window{weekly}, account.Usage.Windows...)
				account.Forecasts = append([]Forecast{weeklyForecast}, account.Forecasts...)
			}
			a := testApp()
			a.applyQuota(snapshot)
			a.collectionState = "collecting"
			a.forecastOpen = tc.outlook
			initial := responseAt.Add(tc.age)
			tt := newOverviewClockTester(a, initial)
			row := a.Accounts[0]
			text := a.numericForecast(row, window, initial)
			hasEstimate := func() bool {
				if tc.outlook {
					return tt.HasText(text)
				}
				return strings.Contains(accountDisclosure(t, a.Japanese, tt, "claude / main").Description, text)
			}
			if text == "" || !hasEstimate() {
				t.Fatalf("expected a forecast in the active view: %v", tt.Texts())
			}
			tt.Advance(19 * time.Second)
			if !hasEstimate() {
				t.Fatal("forecast disappeared before its deadline")
			}
			tt.Advance(time.Second)
			if hasEstimate() {
				t.Fatal("forecast remained visible at its deadline without input")
			}
			if !a.Accounts[0].Usage.Observation.At.Equal(responseAt) {
				t.Fatal("a redraw must preserve the original response time")
			}
			if !tc.outlook {
				a.openDetail(row.key())
				tt.Frame()
				if !tt.HasText(a.text("forecastEstimateElapsed")) {
					t.Fatal("account details did not explain the elapsed estimate")
				}
				fresh, err := decodeQuota(quotaFixture(t))
				if err != nil {
					t.Fatal(err)
				}
				fresh.ObservedAt = a.Now()
				fresh.Accounts[0].Usage.ObservedAt = fresh.ObservedAt
				fresh.Accounts[0].Usage.Observation.At = fresh.ObservedAt
				a.applyQuota(fresh)
				tt.Frame()
				updated := a.Accounts[0]
				estimate := a.numericForecast(updated, updated.Usage.Windows[0], a.Now())
				if estimate == "" || !tt.HasText(estimate) || tt.HasText(a.text("forecastEstimateElapsed")) {
					t.Fatal("new response did not replace the waiting message with its estimate")
				}
			}
		})
	}
}

func TestOutlookRedrawsAtReachedWindowReset(t *testing.T) {
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	account := &snapshot.Accounts[0]
	reset := snapshot.ObservedAt.Add(30 * time.Second)
	account.Usage.Windows[0].Used = 100
	account.Usage.Windows[0].ResetsAt = reset
	account.Forecasts = nil
	account.Usage.Windows = append(account.Usage.Windows, Window{
		ID: "seven_day", Minutes: 10080, Used: 100, ResetsAt: reset.AddDate(0, 0, 1),
	})
	a := testApp()
	a.applyQuota(snapshot)
	a.collectionState = "collecting"
	a.forecastOpen = true
	tt := newOverviewClockTester(a, reset.Add(-20*time.Second))
	const short, week = "claude / main · 5h", "claude / main · 7d"
	tt.Advance(19 * time.Second)
	if !tt.HasText(short) || !tt.HasText(week) {
		t.Fatal("a reached window disappeared before its reset")
	}
	tt.Advance(time.Second)
	if tt.HasText(short) || !tt.HasText(week) {
		t.Fatalf("reset should remove only its own reached window without a refresh: %v", tt.Texts())
	}
}

func TestOutlookRedrawsWhenProviderReadingExpires(t *testing.T) {
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	account := &snapshot.Accounts[0]
	account.Usage.Windows = append(account.Usage.Windows, Window{
		ID: "seven_day", Minutes: 10080, Used: 100, ResetsAt: snapshot.ObservedAt.AddDate(0, 0, 1),
	})
	a := testApp()
	a.applyQuota(snapshot)
	a.collectionState = "collecting"
	a.forecastOpen = true
	tt := newOverviewClockTester(a, account.Usage.ObservedAt.Add(9*time.Minute+40*time.Second))
	const week, estimate = "claude / main · 7d", "claude / main · 5h"
	tt.Advance(19 * time.Second)
	if !tt.HasText(week) || !tt.HasText(estimate) {
		t.Fatal("outlook lost the reached window or numeric estimate before the reading expired", tt.Texts())
	}
	tt.Advance(time.Second)
	if tt.HasText(week) || !tt.HasText(estimate) {
		t.Fatal("reaching the reading age limit should immediately hide only the reached window", tt.Texts())
	}
}

func TestSharedClaudeWatchQuotaBecomesStaleWhenCollectionStops(t *testing.T) {
	a := testApp()
	a.Collector = &Collector{localOnly: true}
	reading := withCLIDeadlines(&Reading{
		Source: "local", ObservedAt: testNow,
		Observation: &Observation{Delivery: "local_file", TimeBasis: "unknown"},
		Windows:     []Window{{ID: "five_hour", Minutes: 300, Used: 100, ResetsAt: testNow.Add(time.Hour)}},
	}, testNow)
	a.applyQuota(quotaSnapshot{SharedClaudeUsage: reading, ObservedAt: testNow})
	a.Accounts = []Account{{Tool: "claude", Name: "main"}}
	a.collectionState = "collecting"
	meters := ui.NewTester(func(c *ui.Context) { a.accountRow(c, a.Accounts[0], testNow, 0) }, 450, 150)
	row := accountDisclosure(t, a.Japanese, meters, "claude / main")
	if !strings.Contains(row.Description, a.text("claudeSharedOnlyHint")) || meters.HasText("100%") {
		t.Fatal("an account without a reading should point to shared data without inheriting its percentage")
	}
	a.forecastOpen = true
	heading := a.text("sharedClaudeQuota")
	tt := ui.NewTester(a.View, 450, 650)
	if !tt.HasText(heading) || !tt.HasText(a.text("forecastNoAccountLimits")) {
		t.Fatal("collecting watch did not distinguish the shared limit from account limits in Outlook", tt.Texts())
	}
	if node, ok := tt.AccessByRole(ui.RoleHeading, heading); !ok ||
		!strings.Contains(node.Description, a.text("quotaFileUpdated")) || !strings.Contains(node.Description, a.text("ageUnknown")) {
		t.Fatal("shared reading did not distinguish file update from unknown measurement time")
	}
	for _, state := range []string{"stopped", "unavailable"} {
		a.collectionState = state
		a.forecastOpen = true
		tt.Frame()
		if tt.HasText(heading) || tt.HasText(a.text("forecastNoAccountLimits")) || !tt.HasText(a.text("forecastLocalNoCurrent")) {
			t.Fatalf("%s watch gave the wrong explanation for an empty Outlook: %v", state, tt.Texts())
		}
		a.forecastOpen = false
		tt.Frame()
		compact := a.text("sharedClaudeQuotaCompact")
		if !a.sharedClaudeOpen {
			if err := tt.Click(compact); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		if _, found := tt.AccessByRole(ui.RoleDisclosure, compact); !found || !tt.HasText(fmt.Sprintf(a.text("previousValue"), "100%")) {
			t.Fatalf("%s watch did not retain a stale shared record in overview", state)
		}
	}
	a.applyQuota(quotaSnapshot{ObservedAt: testNow})
	a.collectionState = "collecting"
	a.forecastOpen = true
	tt.Frame()
	if tt.HasText(heading) || a.sharedClaudeUsage != nil {
		t.Fatal("a new snapshot without shared quota kept the previous watch record")
	}
	// A fresh manual listing can still show the same record while watch is stopped.
	a.sharedClaudeUsage = reading
	a.collectionState = "stopped"
	a.forecastOpen = true
	tt.Frame()
	if !tt.HasText(heading) {
		t.Fatal("stopped watch suppressed a fresh manual reading")
	}

	belowLimit := *reading
	belowLimit.Windows = []Window{{ID: "five_hour", Minutes: 300, Used: 54, ResetsAt: testNow.Add(time.Hour)}}
	a.applyQuota(quotaSnapshot{SharedClaudeUsage: &belowLimit, ObservedAt: testNow})
	a.collectionState = "collecting"
	for _, accounts := range [][]Account{nil, {{Tool: "claude", Name: "main"}}} {
		a.Accounts = accounts
		tt.Frame()
		if !tt.HasText(a.text("forecastLocalEmpty")) || tt.HasText(heading) || tt.HasText(a.text("forecastLocalNoCurrent")) {
			t.Fatal("Outlook confused a current shared reading below the limit with missing records")
		}
	}
}

func TestSharedClaudeQuotaFollowsAccountsAndOpensOnDemand(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, width := range []int{360, 450} {
			a := testApp()
			a.Japanese = japanese
			a.live = true
			a.Accounts = []Account{{Tool: "claude", Name: "main"}}
			a.sharedClaudeUsage = &Reading{
				Source: "local", ObservedAt: testNow,
				Windows: []Window{{ID: "seven_day", Minutes: 10080, Used: 62, ResetsAt: testNow.Add(time.Hour)}},
			}
			view := ui.NewTester(a.View, width, 500)
			label := a.text("sharedClaudeQuotaCompact")
			row := accountDisclosure(t, a.Japanese, view, "claude / main")
			disclosure, ok := view.AccessByRole(ui.RoleDisclosure, label)
			if !ok || disclosure.Expanded || !strings.Contains(disclosure.Description, a.text("sharedClaudeQuotaExplanation")) ||
				disclosure.Bounds.W > 22 || disclosure.Bounds.Y+disclosure.Bounds.H > row.Bounds.Y ||
				view.HasText(a.text("sharedClaudeQuota")) || view.HasText("62%") {
				t.Fatal("shared quota displaced the account row or showed its usage before opening", view.Texts())
			}
			name := fmt.Sprintf("shared-quota-ja%t-%d", japanese, width)
			writeTestPNG(t, os.Getenv("KAE_SHARED_QUOTA_RENDER_DIR"), name+"-closed", view.Image())
			if err := view.Click(label); err != nil {
				t.Fatal(err)
			}
			view.Frame()
			if !view.HasText("62%") || !view.HasText(a.text("sharedClaudeQuota")) || accountDisclosure(t, a.Japanese, view, "claude / main").Name != row.Name {
				t.Fatal("revealing the shared reading changed the account's attribution", view.Texts())
			}
			writeTestPNG(t, os.Getenv("KAE_SHARED_QUOTA_RENDER_DIR"), name+"-open", view.Image())
		}
	}
}

func TestOverviewOnlyShowsDistinctSharedClaudeQuota(t *testing.T) {
	provider := func(a *App, owned *Reading) {
		setFixtureSwitchSelection(a.Accounts, "claude", "main", switchShared)
		owned.Source = "cache"
		owned.Observation = &Observation{
			Delivery: "remote_response", TimeBasis: "client_response", At: testNow, ClaudeProviderReceivedAt: quotaRecordTime{testNow},
		}
		a.sharedClaudeUsage.Windows[0].Used, owned.Windows[0].Used = 2, 2
		a.sharedClaudeUsage.Windows[1].Used, owned.Windows[1].Used = 73, 74
		owned.Windows[1].ResetsAt = owned.Windows[1].ResetsAt.Add(277 * time.Millisecond)
	}
	for _, test := range []struct {
		name  string
		edit  func(*App, *Reading)
		shown bool
	}{
		{name: "same two windows"},
		{name: "same windows in reverse order", edit: func(_ *App, owned *Reading) { slices.Reverse(owned.Windows) }},
		{name: "same seconds from an account cache with fractional resets", edit: func(_ *App, owned *Reading) {
			owned.Source = "cache"
			owned.Observation = &Observation{Delivery: "cache_replay", TimeBasis: "unknown"}
			owned.Windows[0].ResetsAt = owned.Windows[0].ResetsAt.Add(878347 * time.Microsecond)
			owned.Windows[1].ResetsAt = owned.Windows[1].ResetsAt.Add(878375 * time.Microsecond)
		}},
		{name: "cache response without local provenance", edit: func(_ *App, owned *Reading) {
			owned.Source = "cache"
			owned.Observation = &Observation{Delivery: "cache_replay", TimeBasis: "client_response", At: testNow}
		}, shown: true},
		{name: "different usage", edit: func(_ *App, owned *Reading) { owned.Windows[0].Used++ }, shown: true},
		{name: "selected provider covers both periods despite different usage", edit: provider},
		{name: "legacy live response cannot hide different usage", edit: func(a *App, owned *Reading) {
			provider(a, owned)
			owned.Observation.ClaudeProviderReceivedAt = quotaRecordTime{}
		}, shown: true},
		{name: "recent verified replay also covers the periods", edit: func(a *App, owned *Reading) {
			provider(a, owned)
			owned.Observation = &Observation{
				Delivery: "cache_replay", TimeBasis: "unknown", ClaudeProviderReceivedAt: quotaRecordTime{testNow},
			}
		}},
		{name: "replay without verified provider evidence", edit: func(a *App, owned *Reading) {
			provider(a, owned)
			owned.Observation = &Observation{Delivery: "cache_replay", TimeBasis: "unknown"}
		}, shown: true},
		{name: "stale verified replay with identical percentages", edit: func(a *App, owned *Reading) {
			provider(a, owned)
			owned.Windows[1].Used = a.sharedClaudeUsage.Windows[1].Used
			owned.Observation = &Observation{
				Delivery: "cache_replay", TimeBasis: "unknown",
				ClaudeProviderReceivedAt: quotaRecordTime{testNow.Add(-10 * time.Minute)},
			}
			owned.ObservedAt = owned.Observation.ClaudeProviderReceivedAt.Time
		}, shown: true},
		{name: "mixed replay has only one provider period", edit: func(a *App, owned *Reading) {
			provider(a, owned)
			owned.Observation = &Observation{
				Delivery: "cache_replay", TimeBasis: "unknown", ClaudeProviderReceivedAt: quotaRecordTime{testNow},
			}
			owned.StatuslineFallback = &statuslineFallback{Window: owned.Windows[1], ObservedAt: testNow}
			owned.Windows = owned.Windows[:1]
		}, shown: true},
		{name: "stale provider", edit: func(a *App, owned *Reading) {
			provider(a, owned)
			owned.Observation.At = testNow.Add(-10 * time.Minute)
			owned.Observation.ClaudeProviderReceivedAt = quotaRecordTime{owned.Observation.At}
			owned.ObservedAt = owned.Observation.At
		}, shown: true},
		{name: "provider response ahead of its watch snapshot", edit: func(a *App, owned *Reading) {
			provider(a, owned)
			a.Accounts[0].QuotaObservedAt = testNow.Add(-time.Second)
		}, shown: true},
		{name: "provider reading held after refresh failure", edit: func(a *App, owned *Reading) {
			provider(a, owned)
			a.failed = true
		}, shown: true},
		{name: "provider account inventory in conflict", edit: func(a *App, owned *Reading) {
			provider(a, owned)
			a.accountInventory.watchConflict = true
		}, shown: true},
		{name: "provider missing weekly period", edit: func(a *App, owned *Reading) {
			provider(a, owned)
			owned.Windows = owned.Windows[:1]
		}, shown: true},
		{name: "provider covers a different reset period", edit: func(a *App, owned *Reading) {
			provider(a, owned)
			owned.Windows[1].ResetsAt = owned.Windows[1].ResetsAt.Add(time.Second)
		}, shown: true},
		{name: "provider account selection unknown", edit: func(a *App, owned *Reading) {
			provider(a, owned)
			a.Accounts[1].cliSelection = nil
		}, shown: true},
		{name: "different reset second", edit: func(_ *App, owned *Reading) {
			owned.Windows[1].ResetsAt = owned.Windows[1].ResetsAt.Add(time.Second)
		}, shown: true},
		{name: "unmatched weekly window", edit: func(_ *App, owned *Reading) { owned.Windows = owned.Windows[:1] }, shown: true},
		{name: "unknown reset", edit: func(a *App, owned *Reading) {
			a.sharedClaudeUsage.Windows[0].ResetsAt, owned.Windows[0].ResetsAt = time.Time{}, time.Time{}
		}, shown: true},
		{name: "account filtered out", edit: func(a *App, _ *Reading) { a.accountQuery = "side" }, shown: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := testApp()
			a.live = true
			shared := &Reading{
				Source: "local", ObservedAt: testNow,
				Observation: &Observation{Delivery: "local_file", TimeBasis: "unknown"},
				Windows: []Window{
					{ID: "five_hour", Minutes: 300, Used: 20, ResetsAt: testNow.Add(time.Hour)},
					{ID: "seven_day", Minutes: 10080, Used: 88, ResetsAt: testNow.Add(24 * time.Hour)},
				},
			}
			owned := *shared
			owned.Windows = slices.Clone(shared.Windows)
			a.sharedClaudeUsage = shared
			a.Accounts = []Account{{Tool: "claude", Name: "main", Usage: &owned}, {Tool: "claude", Name: "side"}}
			if test.edit != nil {
				test.edit(a, &owned)
			}
			view := ui.NewTester(a.View, 450, 600)
			if _, shown := view.AccessByRole(ui.RoleDisclosure, a.text("sharedClaudeQuotaCompact")); shown != test.shown {
				t.Fatalf("unassigned record shown = %v, want %v", shown, test.shown)
			}
			if a.sharedClaudeUsage != shared || a.Accounts[1].Usage != nil {
				t.Fatal("overview changed the shared record or assigned it to an account")
			}
		})
	}
}

func TestSharedClaudeQuotaHasProviderFilterWithoutAnAccount(t *testing.T) {
	a := testApp()
	reading := &Reading{
		Source: "local", ObservedAt: testNow,
		Windows: []Window{{ID: "seven_day", Minutes: 10080, Used: 54, ResetsAt: testNow.Add(20 * time.Second)}},
	}
	snapshot := quotaSnapshot{
		SharedClaudeUsage: reading,
		ObservedAt:        testNow,
		Accounts:          []quotaAccount{{Tool: "codex", Name: "main"}},
	}
	a.applyQuota(snapshot)
	tt := newOverviewClockTester(a, testNow)
	heading := a.text("sharedClaudeQuota")
	if !tt.HasText(heading) {
		t.Fatal("All should show the shared reading")
	}
	if err := tt.Click("claude"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText(heading) || tt.HasText(a.text("empty")) || a.filter != "claude" || len(a.visibleAccounts()) != 0 {
		t.Fatal("Claude should show the shared reading without displaying or inventing an account")
	}
	if err := tt.Click("codex"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText(heading) || len(a.visibleAccounts()) != 1 {
		t.Fatal("Codex should show its account without the shared Claude reading")
	}
	if err := tt.Click("claude"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("codex") || a.filter != "claude" {
		t.Fatal("Tab from the selected Claude control should focus Codex")
	}
	a.Now = func() time.Time { return testNow.Add(20 * time.Second) }
	tt.Key(ui.Shift, ui.KeyTab)
	if _, exists := tt.AccessByRole(ui.RoleButton, "claude"); exists || a.filter != "" || tt.HasText(heading) || !tt.Focused(a.text("allCompact")) {
		t.Fatal("moving focus onto Claude at the last shared reset should return selection and focus to All")
	}
	reading.Windows[0].ResetsAt = testNow.Add(time.Hour)
	a.applyQuota(snapshot)
	tt.Frame()
	if err := tt.Click("claude"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("codex") {
		t.Fatal("Codex should be the next focus target")
	}
	snapshot.SharedClaudeUsage = nil
	a.applyQuota(snapshot)
	tt.Frame()
	if _, exists := tt.AccessByRole(ui.RoleButton, "claude"); exists || a.filter != "" || len(a.visibleAccounts()) != 1 || !tt.Focused("codex") {
		t.Fatal("removing the shared reading should return to All when Claude has no accounts")
	}
	snapshot.SharedClaudeUsage = reading
	a.applyQuota(snapshot)
	tt.Frame()
	if err := tt.Click("codex"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Shift, ui.KeyTab)
	if !tt.Focused("claude") || a.filter != "codex" {
		t.Fatal("keyboard traversal should focus Claude while leaving Codex selected")
	}
	snapshot.SharedClaudeUsage = nil
	a.applyQuota(snapshot)
	tt.Frame()
	if !tt.Focused("codex") || a.filter != "codex" {
		t.Fatal("a disappearing unselected filter should return focus to the selected filter")
	}
	snapshot.SharedClaudeUsage = reading
	a.applyQuota(snapshot)
	tt.Frame()
	if !tt.Focused("codex") || a.filter != "codex" {
		t.Fatal("a returning filter should leave the current focus and selection alone")
	}
}

func TestSharedClaudeQuotaRedrawsAtResetAndFreshnessBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name      string
		outlook   bool
		readingAt time.Duration
		resetsAt  time.Duration
	}{
		{name: "overview reset", readingAt: -time.Minute, resetsAt: 20 * time.Second},
		{name: "outlook reset", outlook: true, readingAt: -time.Minute, resetsAt: 20 * time.Second},
		{name: "outlook freshness", outlook: true, readingAt: -readingFreshness + 20*time.Second, resetsAt: time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.live = true
			a.forecastOpen = tc.outlook
			a.sharedClaudeUsage = withCLIDeadlines(&Reading{
				Source: "local", ObservedAt: testNow.Add(tc.readingAt),
				Observation: &Observation{Delivery: "local_file", TimeBasis: "unknown"},
				Windows:     []Window{{ID: "five_hour", Minutes: 300, Used: 100, ResetsAt: testNow.Add(tc.resetsAt)}},
			}, testNow)
			tt := newOverviewClockTester(a, testNow)
			heading := a.text("sharedClaudeQuota")
			if !tc.outlook {
				heading = a.text("sharedClaudeQuotaCompact")
			}
			shown := func() bool {
				if tc.outlook {
					return tt.HasText(heading)
				}
				_, found := tt.AccessByRole(ui.RoleDisclosure, heading)
				return found
			}
			tt.Advance(19 * time.Second)
			if !shown() {
				t.Fatal("shared limit disappeared before the boundary", tt.Texts())
			}
			if !tc.outlook {
				if err := tt.Click(heading); err != nil {
					t.Fatal(err)
				}
				if !tt.Focused(heading) {
					t.Fatal("disclosure did not take focus")
				}
			}
			tt.Advance(time.Second)
			if shown() {
				t.Fatal("shared limit remained after the boundary", tt.Texts())
			}
			if !tc.outlook {
				if a.focusTarget != overviewFilterKey || !tt.Focused(a.text("allCompact")) {
					t.Fatal("expired disclosure did not return focus to the filter")
				}
				a.sharedClaudeUsage.Windows[0].ResetsAt = testNow.Add(time.Hour)
				tt.Frame()
				if !shown() || tt.Focused(heading) || !tt.Focused(a.text("allCompact")) {
					t.Fatal("returning record reclaimed focus", tt.Texts())
				}
			}
		})
	}
}

func TestOutlookRedrawsWhenCodexQuotaRecordExpires(t *testing.T) {
	const fileTime = "2026-11-17T00:00:00Z"
	const mainRecord = "2026-11-16T23:53:00.123456789Z"
	const observation = `{"delivery":"local_file","time_basis":"unknown","recorded_at":%q}`
	main := fmt.Sprintf(quotaRecordAccount, "codex", "unavailable", "local", fileTime,
		fmt.Sprintf(observation, mainRecord))
	side := fmt.Sprintf(quotaRecordAccount, "codex", "unavailable", "local", fileTime,
		fmt.Sprintf(observation, "2026-11-16T23:59:12.345Z"))
	side = strings.Replace(side, `"account":"main"`, `"account":"side"`, 1)
	snapshot, err := decodeQuota(cliJSON(t, quotaRecordSnapshot(main+","+side)))
	if err != nil || !snapshot.validLocalOnly() {
		t.Fatalf("invalid local quota fixture: %v", err)
	}

	a := testApp()
	a.Collector = &Collector{localOnly: true}
	a.applyQuota(snapshot)
	a.collectionState = "collecting"
	a.forecastOpen = true
	initial := mustQuotaTestTime(t, "2026-11-17T00:02:40.123456789Z")
	tt := newOverviewClockTester(a, initial)

	const mainWindow, sideWindow = "codex / main · 5h", "codex / side · 5h"
	tt.Advance(20*time.Second - time.Nanosecond)
	if !tt.HasText(mainWindow) || !tt.HasText(sideWindow) {
		t.Fatalf("expected both reached windows before the recording expires: %v", tt.Texts())
	}
	if a.overviewNeedsRead(a.Now()) {
		t.Fatal("an unexpired recording should not trigger foreground revalidation")
	}
	tt.Advance(time.Nanosecond)
	if tt.HasText(mainWindow) || !tt.HasText(sideWindow) {
		t.Fatalf("recording expiry should remove only its own reached window: %v", tt.Texts())
	}
	if !a.overviewNeedsRead(a.Now()) {
		t.Fatal("a newer file timestamp masked the expired recording on foreground revalidation")
	}
	if got := a.Accounts[0].Usage.recordedAt(); !got.Equal(mustQuotaTestTime(t, mainRecord)) {
		t.Fatalf("redraw changed the original recording time: %v", got)
	}
}

func TestOutlookUsesPreciseCodexRecordExpiry(t *testing.T) {
	const recordTime = "2026-11-17T00:00:00.125Z"
	account := fmt.Sprintf(quotaRecordAccount, "codex", "unavailable", "local", "2026-11-17T00:00:00Z",
		fmt.Sprintf(`{"delivery":"local_file","time_basis":"unknown","recorded_at":%q}`, recordTime))
	snapshot, err := decodeQuota(cliJSON(t, quotaRecordSnapshot(account)))
	if err != nil || !snapshot.validLocalOnly() {
		t.Fatalf("invalid local quota fixture: %v", err)
	}
	a := testApp()
	a.Collector = &Collector{localOnly: true}
	a.applyQuota(snapshot)
	a.collectionState = "collecting"
	row := a.Accounts[0]
	fileExpiry := mustQuotaTestTime(t, "2026-11-17T00:10:00Z")
	// The CLI times both the recheck and the display from the precise record.
	if stale(row, fileExpiry) || a.readingStale(row, fileExpiry) || len(a.limitEvents(fileExpiry)) != 1 {
		t.Fatal("the rounded file time should not expire the reading before its record")
	}
	recordExpiry := mustQuotaTestTime(t, "2026-11-17T00:10:00.125Z")
	if !stale(row, recordExpiry) || !a.readingStale(row, recordExpiry) || len(a.limitEvents(recordExpiry)) != 0 {
		t.Fatal("the reached window should become stale at the precise record expiry")
	}
}

func newOverviewClockTester(a *App, initial time.Time) *ui.Tester {
	var tt *ui.Tester
	var start time.Time
	a.Now = func() time.Time {
		if tt == nil {
			return initial
		}
		return initial.Add(tt.Now().Sub(start))
	}
	tt = ui.NewTester(a.View, 450, 500)
	start = tt.Now()
	return tt
}

func TestForecastSyntheticViews(t *testing.T) {
	snapshot, err := decodeQuota(quotaAuthFixture(t, `,"credential":"expiring","relogin_by":"2026-11-18T00:00:00Z","relogin_warning_store":"saved_credential"`))
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Accounts[0].Usage.Windows = append(snapshot.Accounts[0].Usage.Windows, Window{ID: "seven_day", Minutes: 10080, Used: 70, ResetsAt: snapshot.ObservedAt.Add(24 * time.Hour)})
	snapshot.Accounts[0].Forecasts = append(snapshot.Accounts[0].Forecasts, Forecast{ID: "seven_day", Minutes: 10080, State: "insufficient_history"})
	first := &snapshot.Accounts[0]
	first.Usage.ObservedAt = first.Usage.Observation.At.Add(-time.Second)
	short := first.Usage.Windows[0]
	first.QuotaHistory = []Forecast{{
		ID: short.ID, Minutes: short.Minutes, ResetsAt: short.ResetsAt,
		Trend: forecastTrend{{at: first.Usage.Observation.At, used: short.Used}},
	}}
	for _, ja := range []bool{false, true} {
		for _, appearance := range []struct {
			dark  bool
			width int
			prefs ui.Preferences
		}{
			{dark: false, width: 450},
			{dark: true, width: 450},
			{dark: false, width: 360},
			{dark: true, width: 360},
			{dark: false, width: 360, prefs: ui.Preferences{TextScale: 1.5, HighContrast: true}},
		} {
			name := fmt.Sprintf("ja-%t-dark-%t-width-%d", ja, appearance.dark, appearance.width)
			if appearance.prefs.HighContrast {
				name += "-large-highcontrast"
			}
			t.Run(name, func(t *testing.T) {
				a := testApp()
				a.Japanese = ja
				a.Now = func() time.Time { return snapshot.ObservedAt }
				a.applyQuota(snapshot)
				a.collectionState = "collecting"
				reached := a.Accounts[0]
				reached.Tool, reached.Name, reached.Credential, reached.Active = "codex", "side", "stale", false
				usage := *reached.Usage
				usage.Windows = append([]Window(nil), usage.Windows[:1]...)
				usage.Windows[0].Used = 100
				reached.Usage = &usage
				a.Accounts = append(a.Accounts, reached, Account{Tool: "opencode", Name: "main"})
				tt := ui.NewTesterWith(a.View, appearance.width, 500, ui.TesterOptions{Dark: appearance.dark, Preferences: appearance.prefs})
				estimate := a.text("limitEstimate") + " ~1h"
				account := accountDisclosure(t, a.Japanese, tt, "claude / main")
				if badge, found := tt.Find(estimate); found && badge.Y >= account.Bounds.Y && badge.Y < account.Bounds.Y+account.Bounds.H {
					t.Fatal("forecast appeared inside a collapsed account row")
				}
				if tt.HasText(a.text("forecast_insufficient_history")) {
					t.Fatal("dedicated forecast row appeared in list")
				}
				if !strings.Contains(account.Description, "5h "+estimate) || strings.Contains(account.Description, "7d "+a.text("limitEstimate")) || !strings.Contains(account.Description, a.text("conditionalPace")) || !strings.Contains(account.Description, a.text("reset")) {
					t.Fatal("account accessibility forecast/reset evidence missing", account.Description)
				}
				limit := accountDisclosure(t, a.Japanese, tt, "codex / side")
				if strings.Contains(limit.Description, a.text("limitEstimate")) || !strings.Contains(limit.Name, "100%") || !strings.Contains(limit.Description, a.text("reset")) {
					t.Fatal("reached account accessibility invented ETA or lost reset", limit.Description)
				}
				resetLabel := a.text("resetHeading") + " " + a.localResetTime(usage.Windows[0].ResetsAt, false)
				if reset, found := tt.Find(resetLabel); !found || reset.X+reset.W > float32(appearance.width) ||
					reset.Y < limit.Bounds.Y || reset.Y+reset.H > limit.Bounds.Y+limit.Bounds.H ||
					!strings.Contains(limit.Description, a.text("reset")+" 2h0m") {
					t.Fatalf("reached account lost its labeled reset or accessible countdown: %+v", reset)
				}

				compactDeadline := a.text("savedAuthCompactExpiring") + " " + snapshot.Accounts[0].ReloginBy.Local().Format("01/02")
				if !tt.HasText(compactDeadline) || !strings.Contains(account.Description, a.text("savedAuthExpiring")) {
					t.Fatal("compact deadline or recorded expiry classification missing")
				}
				if tt.HasText(a.text("codexLoginUnverified")) || !strings.Contains(limit.Description, a.text("codexLoginUnverified")) ||
					!strings.Contains(limit.Description, a.text("authStale")) || tt.HasText(a.text("authUnknown")) {
					t.Fatal("Codex login status and saved expiry should stay separate")
				}
				writeTestPNG(t, os.Getenv("KAE_FORECAST_SYNTHETIC_RENDERS"), name, tt.Image())
				if err := tt.Click(accountDisclosure(t, a.Japanese, tt, "claude / main").Name); err != nil {
					t.Fatal(err)
				}
				badge, found := tt.Find(estimate + testSeparator(a.Japanese) + "5h")
				if !found || badge.X < 0 || badge.X+badge.W > float32(appearance.width) {
					t.Fatalf("expanded detail lost its 5h forecast action: %+v", badge)
				}
				shortLabel := ("5h" + testSeparator(a.Japanese)) + a.quotaCapacity(snapshot.Accounts[0].Usage.Windows[0], false)
				weeklyLabel := ("7d" + testSeparator(a.Japanese)) + a.quotaCapacity(snapshot.Accounts[0].Usage.Windows[1], false)
				fiveHour, shortOK := tt.AccessByRole(ui.RoleHeading, shortLabel)
				if _, table := tt.AccessByRole(ui.RoleTable, a.text("usageCurrentTitle")); !shortOK || fiveHour.Offscreen || table {
					t.Fatalf("the 5h period must lead, as a card and not a table: 5h=%+v table=%t", fiveHour.Bounds, table)
				}
				weekly := scrollToDetailItem(t, a, tt, weeklyLabel)
				fiveHour, _ = tt.AccessByRole(ui.RoleHeading, shortLabel)
				if !readsBefore(fiveHour.Bounds, weekly.Bounds) {
					t.Fatalf("the period reaching its limit before the reset must come first: 5h=%+v 7d=%+v", fiveHour.Bounds, weekly.Bounds)
				}
				if !strings.Contains(fiveHour.Description, a.text("forecastHistoryOne")) || tt.HasText(("5h"+testSeparator(a.Japanese)+"30% ")+a.text("used")) {
					t.Fatal("the existing quota reading should be a point in its card, without a second history row")
				}
				writeTestPNG(t, os.Getenv("KAE_WINDOW_DETAIL_RENDERS"), name, tt.Image())
				label := a.text("quotaObservationDetails")
				help, ok := tt.AccessByRole(ui.RoleDisclosure, label)
				if !ok || !help.Focusable || help.Expanded || tt.HasText(a.text("conditionalPace")) || !tt.HasText(a.text("forecast_insufficient_history")) {
					t.Fatal("forecast evidence or unavailable reason missing from detail", help)
				}
				for i := 0; i < 32 && !help.Focused; i++ {
					tt.Key(0, ui.KeyTab)
					help, _ = tt.AccessByRole(ui.RoleDisclosure, label)
				}
				if !help.Focused {
					t.Fatal("quota details not reachable by Tab")
				}
				tt.Key(0, ui.KeySpace)
				if !tt.HasText(a.text("conditionalPace")) {
					t.Fatal("details lost the estimate condition")
				}
				tt.Key(0, ui.KeyEscape)
				help, _ = tt.AccessByRole(ui.RoleDisclosure, label)
				if help.Expanded || !help.Focused || !a.detailOpen {
					t.Fatal("Escape left the account or lost disclosure focus", help)
				}
				openAccountReadingDetails(t, a, tt)
				responseAt := snapshot.Accounts[0].Usage.Observation.At.Local()
				short, exact := responseAt.Format("01/02 15:04"), responseAt.Format("2006-01-02 15:04:05")
				if !hasFact(tt, a.text("factResponse"), short) || !slices.ContainsFunc(tt.AccessAll(), func(item ui.AccessInfo) bool { return item.Name == short && item.Description == exact }) {
					t.Fatalf("reading details lost the response time or its exact form: %v", tt.Texts())
				}
			})
		}
	}
}

// usageStateRow is the contract account with a fresh provider response, its
// 5h and 7d usage, the 5h estimate in seconds after that response (0 for
// none) and the 7d forecast state.
func usageStateRow(short, week float64, shortETA int64) Account {
	row := contractRow()
	row.QuotaState, row.QuotaObservedAt = "sampled", testNow.Add(-time.Minute)
	row.Usage.Observation = &Observation{Delivery: "remote_response", TimeBasis: "client_response", At: testNow.Add(-2 * time.Minute)}
	row.Usage.Windows[0].Used, row.Usage.Windows[1].Used = short, week
	shortForecast := Forecast{ID: "five_hour", Minutes: 300, State: "insufficient_history", Basis: "client_response", ResetsAt: contractShortReset}
	if shortETA > 0 {
		shortForecast.State, shortForecast.SecondsToLimit = "numeric", &shortETA
	}
	row.Forecasts = []Forecast{shortForecast, {ID: "seven_day", Minutes: 10080, State: "insufficient_history", Basis: "client_response", ResetsAt: contractWeekReset}}
	return row
}

// readsBefore reports whether a reads before b: on an earlier line, or left of
// it on the same line, as when two period cards sit side by side.
func readsBefore(a, b ui.Rect) bool {
	if a.Y-b.Y < 1 && b.Y-a.Y < 1 {
		return a.X < b.X
	}
	return a.Y < b.Y
}

// TestAccountDetailUsageStates renders the account details' usage sections in
// the states of the usage-detail redesign, at both layouts and both
// languages. Times are left out of the expectations: they follow the local zone.
func TestAccountDetailUsageStates(t *testing.T) {
	type expect struct{ texts, headings, absent []string }
	for _, state := range []struct {
		name   string
		row    func() Account
		later  time.Duration
		charts bool
		// outlook opens the details from Outlook's selected 5h period.
		outlook bool
		en, ja  expect
	}{
		{
			name: "normal", row: func() Account { return usageStateRow(51.5, 30, 90*60) }, charts: true,
			en: expect{
				texts:    []string{"5h: Limit expected in about 1h28m, before the reset in 3h0m.", "in 3h0m", "Limit ~1h28m, if the current pace continues", "Not enough observations", "Previous pace: limit", "History (reset period)"},
				headings: []string{"5h · 48% left", "7d · 70% left"},
			},
			ja: expect{
				texts:    []string{"5h: 約 1h28m で上限に達する見込みです。リセットは 3h0m 後です。", "3h0m 後", "上限目安 ~1h28m（今のペースが続く場合）", "観測がまだ不足しています", "前回ペース:", "履歴（リセット期間）"},
				headings: []string{"5h、残り 48%", "7d、残り 70%"},
			},
		},
		{
			name: "from-outlook", row: func() Account { return usageStateRow(51.5, 30, 90*60) }, outlook: true, charts: true,
			en: expect{
				texts:    []string{"Limit ~1h28m"},
				headings: []string{"5h · 48% left · From outlook", "7d · 70% left"},
			},
			ja: expect{
				texts:    []string{"上限目安 ~1h28m"},
				headings: []string{"5h、残り 48%、見通しで選択", "7d、残り 70%"},
			},
		},
		{
			name: "near-limit", row: func() Account { return usageStateRow(92, 85, 22*60) },
			en: expect{
				texts:    []string{"5h: Limit expected in about 20m, before the reset in 3h0m.", "Near limit"},
				headings: []string{"5h · 8% left", "7d · 15% left"},
			},
			ja: expect{
				texts:    []string{"5h: 約 20m で上限に達する見込みです。リセットは 3h0m 後です。", "上限に近い"},
				headings: []string{"5h、残り 8%", "7d、残り 15%"},
			},
		},
		{
			name: "reached", row: func() Account { return usageStateRow(100, 70, 0) },
			en: expect{
				texts:    []string{"5h: Limit reached. Resets in 3h0m.", "Reached at observation"},
				headings: []string{"5h · 100%", "7d · 30% left"},
			},
			ja: expect{
				texts:    []string{"5h: 上限に達しています。リセットは 3h0m 後です。", "観測時に上限到達"},
				headings: []string{"5h、100%", "7d、残り 30%"},
			},
		},
		{
			name: "stale", row: func() Account { return usageStateRow(51.5, 30, 90*60) }, later: 2 * time.Hour,
			en: expect{
				texts:    []string{"Showing a stale reading.", "Prev.52%", "Recorded reset"},
				headings: []string{"5h · Prev.52%", "7d · Prev.30%"},
				absent:   []string{"Limit expected"},
			},
			ja: expect{
				texts:    []string{"古い記録を表示しています。", "前回 52%", "記録上のリセット"},
				headings: []string{"5h、前回 52%", "7d、前回 30%"},
				absent:   []string{"見込みです"},
			},
		},
		{
			// A stale reading stays in its original order: no near-limit tier.
			name: "stale-near-limit", row: func() Account { return usageStateRow(50, 90, 0) }, later: 2 * time.Hour,
			en: expect{
				texts:    []string{"Showing a stale reading.", "Prev.90%"},
				headings: []string{"5h · Prev.50%", "7d · Prev.90%"},
				absent:   []string{"Near limit"},
			},
			ja: expect{
				texts:    []string{"古い記録を表示しています。", "前回 90%"},
				headings: []string{"5h、前回 50%", "7d、前回 90%"},
				absent:   []string{"上限に近い"},
			},
		},
		{
			name: "no-estimate", row: func() Account { return usageStateRow(20, 10, 0) },
			en: expect{
				texts:    []string{"Not enough observations"},
				headings: []string{"5h · 80% left", "7d · 90% left"},
				absent:   []string{"Limit expected", "Limit reached", "Showing a stale reading.", "Learning"},
			},
			ja: expect{
				texts:    []string{"観測がまだ不足しています"},
				headings: []string{"5h、残り 80%", "7d、残り 90%"},
				absent:   []string{"見込みです", "上限に達しています", "古い記録を表示しています。", "観測中"},
			},
		},
	} {
		for _, japanese := range []bool{false, true} {
			for _, width := range []int{360, 460} {
				for _, scale := range []float32{1, 1.5} {
					name := fmt.Sprintf("%s-ja-%t-%d-%.1fx", state.name, japanese, width, scale)
					t.Run(name, func(t *testing.T) {
						a := testApp()
						a.Japanese, a.live, a.collectionState = japanese, true, "collecting"
						now := testNow.Add(state.later)
						a.Now = func() time.Time { return now }
						row := state.row()
						a.Accounts = []Account{row}
						if state.outlook {
							a.forecastDetail = forecastDetailRoute{account: row.key(), event: forecastEventKey(row.key(), row.Usage, row.Usage.Windows[0])}
						}
						if state.charts {
							a.quotaPeriod = &quotaPeriodFetch{key: quotaPeriodKey(row), accountKey: row.key(), generation: contractGeneration, series: contractSeries(t)}
						}
						want := state.en
						if japanese {
							want = state.ja
						}
						tt := ui.NewTesterWith(func(c *ui.Context) { a.detail(c, &row, now, false) }, width, 1400,
							ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale, ReduceMotion: true}})
						for _, text := range want.texts {
							if !tt.HasText(text) {
								t.Fatalf("missing %q: %q", text, tt.Texts())
							}
						}
						if state.outlook {
							if words := visibleWords(tt, a.text("forecastSelected")); words != 1 {
								t.Fatalf("%q is visible %d times: %q", a.text("forecastSelected"), words, tt.Texts())
							}
							// The estimate is text in the selected period's card: below its
							// heading and above History.
							estimate, found := tt.Find(want.texts[0])
							period, hasPeriod := tt.AccessByRole(ui.RoleHeading, want.headings[0])
							history, hasHistory := tt.AccessByRole(ui.RoleHeading, a.text("quotaPeriodTitle"))
							if !found || !hasPeriod || !hasHistory || estimate.Y <= period.Bounds.Y || estimate.Y >= history.Bounds.Y {
								t.Fatalf("the estimate %q is not between the period heading and History: %v %v %v", want.texts[0], estimate, period.Bounds, history.Bounds)
							}
						}
						for _, text := range want.absent {
							if tt.HasText(text) {
								t.Fatalf("unexpected %q: %q", text, tt.Texts())
							}
						}
						// Cards sit side by side on one line at standard size, so the
						// order is by line, then by column.
						previous := ui.Rect{X: -1, Y: -1}
						for _, heading := range want.headings {
							item, ok := tt.AccessByRole(ui.RoleHeading, heading)
							if !ok || !readsBefore(previous, item.Bounds) || item.Bounds.X+item.Bounds.W > float32(width) {
								t.Fatalf("period heading %q is missing, out of order or clipped: %+v", heading, item)
							}
							previous = item.Bounds
						}
						for _, section := range []string{"usageForecastTitle", "accountReadingDetails"} {
							if _, ok := tt.AccessByRole(ui.RoleHeading, a.text(section)); !ok {
								t.Fatalf("missing section heading %q", a.text(section))
							}
						}
						if _, table := tt.AccessByRole(ui.RoleTable, a.text("usageCurrentTitle")); table {
							t.Fatalf("Current usage drew a table at width %d and text scale %.1f", width, scale)
						}
						renders := os.Getenv("KAE_USAGE_DETAIL_RENDERS")
						if renders != "" {
							writeTestPNG(t, renders, name, tt.Image())
						}

						// The inset card at the lower edge of the account list.
						a.openDetail(row.key())
						inset := ui.NewTesterWith(a.View, width, 620, ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale, ReduceMotion: true}})
						if _, ok := inset.AccessByRole(ui.RoleHeading, want.headings[0]); !ok || !inset.HasText(want.texts[0]) {
							t.Fatalf("the inset card lost its first period or notice: %q", inset.Texts())
						}
						if renders != "" {
							writeTestPNG(t, renders, name+"-inset", inset.Image())
						}
					})
				}
			}
		}
	}
}

// The SDK's RunOnMain waits for the main-thread callback. Quit itself runs on
// that thread, so completion of worker I/O must precede publishing its result.
func TestCollectionQuitDoesNotWaitForMainThreadPublisher(t *testing.T) {
	for _, mode := range []string{"start-error", "stop-preferences", "clear"} {
		t.Run(mode, func(t *testing.T) {
			a := testApp()
			entered := make(chan struct{}, 4)
			release := make(chan struct{})
			a.Publish = func(func()) { entered <- struct{}{}; <-release }
			c, _ := NewCollector("/tmp/kae", func(string) (runner.WatchProcess, error) { return nil, errRead }, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"ok":true}`)}, nil
			})
			if err := a.ConfigureCollection(c, CollectionPreferences{filepath.Join(t.TempDir(), "collection.json")}); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "start-error":
				a.StartCollection()
			case "stop-preferences":
				a.SetCollectionEnabled(false)
			case "clear":
				a.ClearCollection()
			}
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("worker did not publish")
			}
			done := make(chan struct{})
			go func() { a.Close(); close(done) }()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				close(release)
				t.Fatal("quit waited for main-thread callback")
			}
			close(release)
		})
	}
}

func TestQuotaRowUpdateEvidence(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		japanese, dark, highContrast bool
		scale                        float32
	}{{"en-light", false, false, false, 1}, {"ja-dark", true, true, false, 1}, {"ja-highcontrast-large", true, false, true, 1.5}} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.live, a.Japanese, a.collectionState = true, tc.japanese, "collecting"
			a.Accounts = a.Accounts[:3]
			for i, state := range []string{"pending", "request_failed", "cache_replay"} {
				a.Accounts[i].QuotaState = state
				a.Accounts[i].Usage.ObservedAt = testNow.Add(-time.Duration(i+1) * time.Hour)
			}
			a.Accounts[2].Usage.Source = "local"
			a.Accounts[2].Usage.Observation = &Observation{Delivery: "local_file", TimeBasis: "unknown"}
			withAccountDeadlines(a.Accounts, testNow)
			tt := ui.NewTesterWith(a.View, 360, 640, ui.TesterOptions{Dark: tc.dark, Preferences: ui.Preferences{HighContrast: tc.highContrast, TextScale: tc.scale}})
			writeTestPNG(t, os.Getenv("KAE_QUOTA_STATE_RENDERS"), tc.name, tt.Image())
			for i, key := range []string{"quotaRowPending", "quotaRowFailed", "quotaRowReplay"} {
				row := a.Accounts[i]
				label := row.Tool + " / " + row.Name
				status := a.text(key)
				if key == "quotaRowReplay" {
					status = "No new provider response"
					if tc.japanese {
						status = "新しい応答なし"
					}
				}
				timeLabel := a.text("quotaRowReadingTime")
				if i == 2 {
					timeLabel = "File updated"
					if tc.japanese {
						timeLabel = "ファイル更新"
					}
				}
				want := status + testSeparator(a.Japanese) + timeLabel + " " + row.Usage.ObservedAt.Local().Format("01/02 15:04")
				node := accountDisclosure(t, a.Japanese, tt, label)
				indicator := want
				if key == "quotaRowReplay" {
					indicator += testSeparator(a.Japanese) + a.text("stale")
				}
				glyph, ok := tt.Find(indicator)
				if !strings.Contains(node.Description, want) || !ok || glyph.W != 14 {
					t.Fatalf("%s lacks its own update status and recording time: %q", label, node.Description)
				}
			}
			if tc.name == "en-light" {
				row := a.Accounts[0]
				want := ("Update pending" + testSeparator(a.Japanese) + "Recorded ") + row.Usage.ObservedAt.Local().Format("01/02 15:04")
				glyph, _ := tt.Find(want)
				tt.Move(glyph.X+glyph.W/2, glyph.Y+glyph.H/2)
				tt.Advance(time.Second)
				if strings.Count(strings.Join(tt.Texts(), "\n"), want) != 2 {
					t.Fatal("hovering over the glyph did not show its update evidence", tt.Texts())
				}
				tt.Move(0, 0)
				a.openDetail(row.key())
				tt.Frame()
				openAccountReadingDetails(t, a, tt)
				if _, ok := tt.AccessByRole(ui.RoleText, want); !ok {
					t.Fatal("expanded reading details did not show the update evidence", tt.Texts())
				}
				a.back()
			}
			a.Accounts[0].QuotaState = "sampled"
			a.Accounts[0].Usage.ObservedAt = testNow
			withCLIDeadlines(a.Accounts[0].Usage, testNow)
			a.accountPartial = true
			tt.Frame()
			first := a.Accounts[0]
			healthy := accountDisclosure(t, a.Japanese, tt, first.Tool+" / "+first.Name)
			if !strings.Contains(healthy.Description, testNow.Local().Format("2006-01-02 15:04")) {
				t.Fatal("fresh reading lacks its original recording time", healthy)
			}
			if update := a.quotaRowUpdate(first, testNow).text(testSeparator(a.Japanese)); update != "" || !tt.HasText(a.text("partial")) {
				t.Fatalf("aggregate warning became a row outcome: %q", update)
			}
			a.loading = true
			if !strings.HasPrefix(a.quotaRowUpdate(first, testNow).text(testSeparator(a.Japanese)), a.text("quotaRowRefreshing")) {
				t.Fatal("retained reading lacks the ongoing overview refresh context")
			}
			a.loading, a.failed = false, true
			if !strings.HasPrefix(a.quotaRowUpdate(first, testNow).text(testSeparator(a.Japanese)), a.text("quotaRowRefreshFailed")) || !strings.HasPrefix(a.quotaRowUpdate(a.Accounts[1], testNow).text(testSeparator(a.Japanese)), a.text("quotaRowFailed")) {
				t.Fatal("overview and account request failures lost their distinct scopes")
			}
			first.Usage = nil
			for _, loading := range []bool{false, true} {
				a.loading, a.failed = loading, !loading
				if got := a.quotaRowUpdate(first, testNow).text(testSeparator(a.Japanese)); got != "" {
					t.Fatalf("row without a reading repeated the overview status: %q", got)
				}
			}
			a.Accounts[1].Usage = nil
			if update := a.quotaRowUpdate(a.Accounts[1], testNow).text(testSeparator(a.Japanese)); update != a.text("quotaRowFailed") {
				t.Fatalf("missing reading acquired an observation time: %q", update)
			}
		})
	}
}

func TestQuotaFallbackWithoutForecasts(t *testing.T) {
	for _, tc := range []struct{ phase, state, collection, reason, attention string }{
		{"baseline", "pending", "starting", "forecast_refreshing", "forecastAttentionRefreshing"},
		{"complete", "sampled", "collecting", "forecastAppServerUnavailable", ""},
		{"complete", "request_failed", "collecting", "forecast_read_failed", "forecastAttentionReadFailed"},
		{"complete", "unavailable", "collecting", "quotaRetainedLocal", ""},
		{"complete", "cache_replay", "collecting", "quotaRowReplay", ""},
		{"complete", "cooldown", "collecting", "quotaRowCooldown", "forecastAttentionWaiting"},
		{"complete", "clock_reversed", "collecting", "forecast_clock_reversed", ""},
	} {
		t.Run(tc.phase+"-"+tc.state, func(t *testing.T) {
			snapshot, err := decodeQuota(quotaFixture(t))
			if err != nil {
				t.Fatal(err)
			}
			snapshot.Phase = tc.phase
			source := &snapshot.Accounts[0]
			source.State, source.Forecasts = tc.state, []Forecast{}
			if tc.state == "sampled" {
				source.Tool, source.Usage.Source = "codex", "app_server"
			} else {
				source.Usage.Source = "local"
				source.Usage.Observation = &Observation{Delivery: "local_file", TimeBasis: "unknown"}
			}
			a := testApp()
			a.applyQuota(snapshot)
			a.collectionState = tc.collection
			row := a.Accounts[0]
			if got := a.readingStale(row, snapshot.ObservedAt); got != (tc.phase == "baseline") {
				t.Fatalf("retained local reading freshness at publication: %v", got)
			}
			if tc.state == "unavailable" {
				if got := a.quotaRowUpdate(row, snapshot.ObservedAt).text(testSeparator(a.Japanese)); !strings.HasPrefix(got, a.text("quotaRetainedLocal")+" · ") {
					t.Fatalf("local record status = %q", got)
				}
				missing := row
				missing.Usage = nil
				if got := a.quotaRowUpdate(missing, snapshot.ObservedAt).text(testSeparator(a.Japanese)); got != a.text("quotaRowUnavailable") {
					t.Fatalf("missing quota status = %q", got)
				}
			}
			wantAttention := ""
			if tc.attention != "" {
				wantAttention = a.text(tc.attention)
			}
			if got, attention := a.forecastUnavailable(row, row.Usage.Windows[0], snapshot.ObservedAt); got != a.text(tc.reason) || attention != wantAttention {
				t.Fatalf("%s with empty forecasts: %q %q", tc.state, got, attention)
			}
			if tc.state == "sampled" {
				later := snapshot.ObservedAt.Add(forecastFreshness)
				if got := a.forecastUnavailableReason(row, row.Usage.Windows[0], later); got != a.text(tc.reason) {
					t.Fatalf("App Server reading turned into a warmup state after aging: %q", got)
				}
			}
			if tc.state == "cooldown" || tc.state == "clock_reversed" {
				if got := a.quotaRowUpdate(row, snapshot.ObservedAt).text(testSeparator(a.Japanese)); !strings.HasPrefix(got, a.text(tc.reason)+" · ") {
					t.Fatalf("%s with retained reading: %q", tc.state, got)
				}
				row.Usage = nil
				if got := a.quotaRowUpdate(row, snapshot.ObservedAt).text(testSeparator(a.Japanese)); got != a.text(tc.reason) {
					t.Fatalf("%s without retained reading: %q", tc.state, got)
				}
			}
		})
	}
}

func TestMissingCodexWindowIsExplainedOnlyInDetails(t *testing.T) {
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	short := snapshot.Accounts[0].Usage.Windows[0]
	weekly := Window{ID: "seven_day", Minutes: 10080, Used: 56, ResetsAt: snapshot.ObservedAt.Add(24 * time.Hour)}
	expired := short
	expired.ResetsAt = snapshot.ObservedAt.Add(-time.Minute)
	const missingShort = "この記録に 5h 枠のデータなし"
	const missingWeekly = "この記録に 7d 枠のデータなし"
	for _, tc := range []struct {
		name, tool, state, want string
		windows                 []Window
		retained                bool
	}{
		{"weekly only", "codex", "sampled", missingShort, []Window{weekly}, false},
		{"five hours only", "codex", "sampled", missingWeekly, []Window{short}, false},
		{"both", "codex", "sampled", "", []Window{short, weekly}, false},
		{"elapsed window was present", "codex", "sampled", "", []Window{expired, weekly}, false},
		{"retained projection", "codex", "sampled", missingShort, []Window{weekly}, true},
		{"cache replay", "codex", "cache_replay", "", []Window{weekly}, false},
		{"Claude response", "claude", "sampled", "", []Window{weekly}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.Japanese = true
			projected := snapshot
			if tc.retained {
				projected.Accounts = slices.Clone(snapshot.Accounts)
				projected.Accounts[0].SampledSnapshotAt = snapshot.ObservedAt
				projected.ObservedAt = snapshot.ObservedAt.Add(time.Minute)
			}
			a.Now = func() time.Time { return projected.ObservedAt }
			a.applyQuota(projected)
			a.collectionState = "collecting"
			row := &a.Accounts[0]
			reading := *row.Usage
			reading.Windows = tc.windows
			if tc.state == "cache_replay" {
				reading.Observation = &Observation{Delivery: "cache_replay", TimeBasis: "unknown"}
			}
			row.Tool, row.QuotaState, row.Usage, row.Forecasts = tc.tool, tc.state, &reading, nil
			view := ui.NewTester(a.View, 360, 520)
			if view.HasText(missingShort) || view.HasText(missingWeekly) {
				t.Fatal("the omitted period added text to the overview")
			}
			if err := view.Click(accountDisclosure(t, a.Japanese, view, tc.tool+" / main").Name); err != nil {
				t.Fatal(err)
			}
			for _, label := range []string{missingShort, missingWeekly} {
				if _, ok := view.AccessByRole(ui.RoleStatus, label); ok != (label == tc.want) {
					t.Fatalf("status %q present=%t; want %q", label, ok, tc.want)
				}
			}
		})
	}
}

func TestForecastOverviewShowsStatusBesideEstimateAtCompactWidth(t *testing.T) {
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	now := snapshot.ObservedAt.Add(time.Minute)
	a := testApp()
	a.Now = func() time.Time { return now }
	a.Japanese = true
	a.Collector = &Collector{}
	a.applyQuota(snapshot)
	a.collectionState = "collecting"
	row := &a.Accounts[0]
	weekly := now.Add(49 * time.Hour)
	row.Usage.Windows = append(row.Usage.Windows, Window{ID: "seven_day", Used: 45, Minutes: 10080, ResetsAt: weekly})
	row.Forecasts = append(row.Forecasts, Forecast{ID: "seven_day", Minutes: 10080, State: "insufficient_history", Basis: "client_response", ResetsAt: weekly})
	const width = 360
	view := ui.NewTester(a.View, width, 340)
	for _, tc := range []struct{ state, compact string }{
		{"insufficient_history", "7d 観測中"},
		{"flat", "7d 横ばい"},
		{"unstable", "7d ペース不明"},
		{"reset_continuity_unknown", "7d 周期未確認"},
		{"reset_first", "7d リセットが先"},
	} {
		row.Forecasts[1].State = tc.state
		view.Frame()
		short, shortOK := view.Find("5h")
		long, longOK := view.Find("7d")
		usage := usagePercent(row.Usage.Windows[0].Used)
		used, usedOK := view.Find(usage)
		bar, barOK := view.Find(row.key() + " 5h " + usage + " " + a.text("used"))
		account := accountDisclosure(t, a.Japanese, view, "claude / main")
		if !shortOK || !longOK || long.X <= short.X || long.X+long.W > width ||
			long.Y < account.Bounds.Y || long.Y+long.H > account.Bounds.Y+account.Bounds.H || !view.HasText("45%") ||
			view.HasText("上限目安 ~59m") || view.HasText(tc.compact) ||
			!strings.Contains(account.Description, tc.compact) || !strings.Contains(account.Description, "5h 上限目安 ~59m") {
			t.Fatalf("%s: compact overview lost a meter or its status: short=%+v long=%+v", tc.state, short, long)
		}
		if !usedOK || !barOK || used.X <= short.X || used.X+used.W > long.X || used.Y != short.Y ||
			bar.Y < used.Y+used.H || bar.X+bar.W > long.X || bar.Y+bar.H > account.Bounds.Y+account.Bounds.H {
			t.Fatalf("%s: compact meter lost its percentage or track alignment: used=%+v bar=%+v", tc.state, used, bar)
		}
		if err := view.Click(account.Name); err != nil {
			t.Fatal(err)
		}
		// At a compact width each period is a card: its estimate follows its
		// heading, before the next period. The 7d status stays in the overview
		// and the Forecast section.
		estimate := scrollToDetailItem(t, a, view, "上限目安 ~59m、5h").Bounds
		shortCard, ok := view.Find("5h、残り 70%")
		longCard, longOK := view.Find("7d、残り 55%")
		if !ok || !longOK || estimate.Y <= shortCard.Y || estimate.Y >= longCard.Y {
			t.Fatalf("%s: estimate %v is not in the 5h card %v before the 7d card %v", tc.state, estimate, shortCard, longCard)
		}
		view.Key(0, ui.KeyEscape)
	}
	row.Forecasts[1].State = "flat"
	row.Forecasts[1].ResetsAt = weekly.Add(time.Minute)
	view.Frame()
	account := accountDisclosure(t, a.Japanese, view, "claude / main")
	if err := view.Click(account.Name); err != nil {
		t.Fatal(err)
	}
	if view.HasText(a.text("forecast_flat")) || strings.Contains(account.Description, "7d 横ばい") {
		t.Fatal("overview applied a status from a different quota period")
	}
	view.Key(0, ui.KeyEscape)
	row.Forecasts[1].ResetsAt = weekly
	a.collectionState = "stopped"
	view.Frame()
	refresh, ok := view.AccessByRole(ui.RoleButton, a.text("refreshLive"))
	if view.HasText("7d 横ばい") || strings.Contains(accountDisclosure(t, a.Japanese, view, "claude / main").Description, "横ばい") ||
		!ok || !strings.Contains(refresh.Description, "計測を停止中") {
		t.Fatal("stopped collection showed a current forecast state")
	}
}

func TestQuotaReplayWindowShowsUpdateOutcome(t *testing.T) {
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	source := &snapshot.Accounts[0]
	source.State = "cache_replay"
	source.Usage.Observation.Delivery = "cache_replay"
	source.Forecasts[0].State = "insufficient_history"
	source.Forecasts[0].Basis = "unknown"
	source.Forecasts[0].SecondsToLimit = nil
	a := testApp()
	a.applyQuota(snapshot)
	a.collectionState = "collecting"
	tt := ui.NewTester(func(c *ui.Context) { a.quotaDetail(c, a.Accounts[0], snapshot.ObservedAt) }, 450, 500)
	if !tt.HasText("No new provider response") || tt.HasText(a.text("forecast_insufficient_history")) {
		t.Fatal("window did not report its latest update outcome", tt.Texts())
	}
}

func TestQuotaDetailOrdersPeriodsByObservedLimitThenExactEstimate(t *testing.T) {
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	now := snapshot.ObservedAt
	short := snapshot.Accounts[0].Usage.Windows[0]
	weekly := func(used float64) Window {
		return Window{ID: "seven_day", Minutes: 10080, Used: used, ResetsAt: now.Add(48 * time.Hour)}
	}
	hourly := func(used float64) Window {
		return Window{ID: "window_60", Minutes: 60, Used: used, ResetsAt: now.Add(time.Hour)}
	}
	numeric := func(w Window, seconds int64) Forecast {
		return Forecast{ID: w.ID, Minutes: w.Minutes, State: "numeric", Basis: "client_response", SecondsToLimit: &seconds, ResetsAt: w.ResetsAt}
	}
	usedShort := func(used float64) Window { w := short; w.Used = used; return w }
	full, otherFull := hourly(100), Window{ID: "window_120", Minutes: 120, Used: 100, ResetsAt: now.Add(90 * time.Minute)}
	for _, tc := range []struct {
		name      string
		windows   []Window
		forecasts []Forecast
		want      []Window
	}{
		{
			// Both ETAs round to the same display value. The seven-day period arrives first.
			name:      "observed limit, then exact estimate",
			windows:   []Window{short, weekly(40), full, otherFull},
			forecasts: []Forecast{numeric(short, 3630), numeric(weekly(40), 3610)},
			want:      []Window{full, otherFull, weekly(40), short},
		},
		{
			name:    "near limit, most used first",
			windows: []Window{usedShort(85), weekly(95), hourly(50)},
			want:    []Window{weekly(95), usedShort(85), hourly(50)},
		},
		{
			name:    "rough and numeric estimates by limit time",
			windows: []Window{short, weekly(40), hourly(50)},
			forecasts: []Forecast{numeric(short, 3600), {
				ID: "seven_day", Minutes: 10080, State: "unstable", Basis: "client_response", ResetsAt: weekly(40).ResetsAt,
				Rough: roughForecast{LimitAt: now.Add(30 * time.Minute), ResetAt: weekly(40).ResetsAt},
			}},
			want: []Window{weekly(40), short, hourly(50)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.applyQuota(snapshot)
			a.collectionState = "collecting"
			row := a.Accounts[0]
			row.Usage.Windows, row.Forecasts = slices.Clone(tc.windows), tc.forecasts
			tt := ui.NewTester(func(c *ui.Context) { a.quotaDetail(c, row, now) }, 360, 900)
			previousY := float32(-1)
			for _, w := range tc.want {
				value := "100%"
				if w.Used < 100 {
					value = fmt.Sprintf("%.0f%% left", 100-w.Used)
				}
				label := windowName(w) + " · " + value
				heading, ok := tt.Find(label)
				// The reset's short form is one text: the countdown, then the date.
				reset, hasReset := tt.Find(fmt.Sprintf("in %s", duration(w.ResetsAt.Sub(now))) + testListSeparator(false) + w.ResetsAt.Local().Format("01/02 Mon 15:04"))
				if !ok || heading.Y <= previousY || !hasReset || reset.Y <= heading.Y {
					t.Fatalf("period/reset order for %q: heading=%+v reset=%+v", label, heading, reset)
				}
				previousY = reset.Y
			}
			if !slices.Equal(row.Usage.Windows, tc.windows) {
				t.Fatal("detail order changed the original listing order")
			}
		})
	}
}

func TestManualQuotaDetailsKeepPeriodsWithoutForecastClaims(t *testing.T) {
	a := testApp()
	a.live = true
	row := Account{Tool: "claude", Name: "main", Usage: &Reading{Source: "local", ObservedAt: testNow, Windows: []Window{
		{ID: "five_hour", Minutes: 300, Used: 65, ResetsAt: testNow.Add(time.Hour)},
		{ID: "seven_day", Minutes: 10080, Used: 10},
	}}}
	a.Accounts = withAccountDeadlines([]Account{row}, testNow)
	a.openDetail(row.key())
	tt := ui.NewTester(a.View, 360, 640)
	for _, text := range []string{"5h · 35% left", "7d · 90% left", testNow.Add(time.Hour).Local().Format("01/02 Mon 15:04"), a.text("resetUnknown")} {
		if !tt.HasText(text) {
			t.Fatalf("manual detail lacks %q", text)
		}
	}
	for _, key := range []string{"forecast_insufficient_history", "conditionalPace", "responseTimeUnknown", "limitEstimate"} {
		if tt.HasText(a.text(key)) {
			t.Fatalf("manual detail invented %q", a.text(key))
		}
	}
}

func TestQuotaDetailFoldsMissingResponseTime(t *testing.T) {
	a := testApp()
	window := Window{ID: "five_hour", Minutes: 300, Used: 30, ResetsAt: testNow.Add(time.Hour)}
	reading := withCLIDeadlines(&Reading{ObservedAt: testNow, Windows: []Window{window}, Observation: &Observation{TimeBasis: "unknown"}}, testNow)
	row := Account{Tool: "claude", Name: "main", QuotaState: "sampled", Usage: reading}
	tt := ui.NewTester(func(c *ui.Context) { a.detail(c, &row, testNow, false) }, 360, 900)
	notice := a.text("responseTimeUnknown")
	help, ok := tt.Access(a.text("quotaObservationDetails"))
	if !ok || help.Expanded || help.Description != notice || tt.HasText(notice) {
		t.Fatalf("the unknown response time is not folded into the collapsed forecast help: %+v %v", help, tt.Texts())
	}
	if err := tt.Click(a.text("accountReadingDetails")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasText(notice) {
		t.Fatal("reading details lost the unknown response time", tt.Texts())
	}
	// Without a period there is no forecast to explain.
	row.Usage.Windows = nil
	tt.Frame()
	if _, ok := tt.Access(a.text("quotaObservationDetails")); ok || !tt.HasText(notice) || tt.HasText(a.text("conditionalPace")) {
		t.Fatal("a reading without periods offered forecast help or lost the notice", tt.Texts())
	}
}
