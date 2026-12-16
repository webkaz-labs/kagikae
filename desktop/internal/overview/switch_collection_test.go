package overview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// Stop acknowledgement is deliberately distinct from actual process exit.
type delayedWatch struct {
	*fakeWatch
	exited chan struct{}
}

func (p *delayedWatch) Wait() runner.WatchResult { <-p.exited; return p.result }

func waitSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatal(what)
	}
}

func TestSwitchCollectionDrainAndGenerations(t *testing.T) {
	for _, outcome := range []string{"success", "failure", "unknown"} {
		t.Run(outcome, func(t *testing.T) {
			queue := make(chan func(), 32)
			started, finish := make(chan struct{}), make(chan struct{})
			a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				if strings.Join(request.Args, " ") != "use -s --json --no-restart codex side" {
					t.Error(request.Args)
				}
				close(started)
				<-finish
				switch outcome {
				case "failure":
					return runner.ReadResult{ExitCode: 1, Stdout: []byte(`{"schema_version":1,"ok":false,"error_code":"lock_busy"}`)}, nil
				case "unknown":
					return runner.ReadResult{}, errors.New("inert failure")
				default:
					return runner.ReadResult{Stdout: []byte(switchJSON(false, false))}, nil
				}
			})
			a.Publish = func(fn func()) { queue <- fn }
			old := &delayedWatch{fakeWatch: newFakeWatch(), exited: make(chan struct{})}
			next := newFakeWatch()
			processes := make(chan runner.WatchProcess, 4)
			starts := 0
			c, _ := NewCollector(a.Switcher.binary, func(string) (runner.WatchProcess, error) {
				starts++
				var p runner.WatchProcess = old
				if starts > 1 {
					p = next
				}
				processes <- p
				return p, nil
			}, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("collection clear overlapped Apply")
				return runner.ReadResult{}, nil
			})
			prefs := CollectionPreferences{filepath.Join(t.TempDir(), "collection.json")}
			if err := prefs.Save(true); err != nil {
				t.Fatal(err)
			}
			if err := a.ConfigureCollection(c, prefs); err != nil {
				t.Fatal(err)
			}
			a.StartCollection()
			<-processes
			for _, row := range a.Accounts {
				if row.key() == "claude/main" && row.Usage != nil {
					row.Usage.ObservedAt = testNow.Add(time.Second)
				}
			}
			old.lines <- quotaFixture(t)
			lateSnapshot := receiveUpdate(t, queue)
			target, ok := a.switchTarget()
			if !ok {
				t.Fatal("missing target")
			}
			a.switchPlan = &switchOutcome{Target: target, Confirmed: true, Preview: true}
			a.applySwitch()
			waitSignal(t, old.stopped, "watch not asked to stop")
			if a.CanQuit() || !a.switchApplying || a.collectionState != "switchPaused" {
				t.Fatal("drain was outside mutation boundary")
			}
			select {
			case <-started:
				t.Fatal("Apply ran before actual watch exit")
			default:
			}
			generation := a.collectionGeneration
			a.SetCollectionEnabled(false)
			a.SetCollectionEnabled(true)
			a.ClearCollection()
			a.StartCollection()
			a.refresh(false)
			a.refresh(true)
			a.readManagement()
			a.previewSwitch()
			a.applySwitch()
			if !a.collectionEnabled || a.collectionGeneration != generation || a.loading || a.managementLoading || a.collectionBusy || !a.live {
				t.Fatal("handler guard allowed overlap")
			}
			a.CloseOverview()
			a.CloseManagement()
			a.SetManagementAccount("claude/main")
			a.setSwitchRestart(true)
			if a.switchRestartAccount != "" {
				t.Fatal("policy retargeted")
			}
			close(old.exited)
			waitSignal(t, started, "Apply did not follow child exit")
			lateTerminal := receiveUpdate(t, queue)
			close(finish)
			receiveUpdate(t, queue)()
			if a.switchResult == nil || a.switchResult.Target != target || !a.CanQuit() {
				t.Fatal("immutable result lost")
			}
			select {
			case <-processes:
			case <-time.After(3 * time.Second):
				t.Fatal("watch did not resume")
			}
			if a.collectionState != "starting" || a.numericForecast(a.Accounts[0], Window{}, a.Now()) != "" {
				t.Fatal("restart retained estimate")
			}
			for _, row := range a.Accounts {
				if row.Active || row.Credential != "" || !row.ReloginBy.IsZero() || row.GlobalMode != "unknown" {
					t.Fatal("inferred selection/auth")
				}
			}
			publishSnapshot := func(snapshot quotaSnapshot, received func() bool) {
				t.Helper()
				data, err := json.Marshal(snapshot)
				if err != nil {
					t.Fatal(err)
				}
				next.lines <- data
				drainCollection(t, queue, received)
			}
			retained, err := decodeQuota(quotaFixture(t))
			if err != nil {
				t.Fatal(err)
			}
			retained.ObservedAt = testNow.Add(time.Second)
			row := &retained.Accounts[0]
			row.State, row.Forecasts = "request_failed", []Forecast{}
			row.Usage.ObservedAt = testNow.Add(-time.Minute)
			row.Usage.Observation = &Observation{Delivery: "cache_replay", TimeBasis: "unknown", ClaudeProviderReceivedAt: quotaRecordTime{testNow.Add(-time.Minute + 100*time.Millisecond)}}
			row.Usage.Windows[0].ResetsAt = testNow.Add(time.Hour)
			// The first report after the switch applies its CLI-selected replacement at once.
			row.QuotaGeneration = quotaRecordTime{testNow.Add(-time.Hour)}
			replacement := Window{ID: "five_hour", Minutes: 300, Used: 63, ResetsAt: row.Usage.Windows[0].ResetsAt}
			row.QuotaPreviousPeriods = quotaPreviousPeriods{{Window: replacement, ObservedAt: testNow.Add(-30 * time.Second), Supersedes: supersedesCacheReplay}}
			publishSnapshot(retained, func() bool { return a.collectionState == "collecting" })
			if len(a.Accounts) != 1 || !a.readingStale(a.Accounts[0], retained.ObservedAt) || !a.overviewNeedsRead(retained.ObservedAt) {
				t.Fatal("failed replacement probe made cached usage current")
			}
			if period, ok := a.Accounts[0].rememberedPeriod("five_hour"); !ok || !period.supersedesReplay || period.Window != replacement ||
				len(a.Accounts[0].rememberedPeriods) != 1 {
				t.Fatalf("first post-switch report hid the CLI-selected replacement: %+v", a.Accounts[0].rememberedPeriods)
			}
			row.QuotaPreviousPeriods = nil
			row.State = "sampled"
			row.Usage.ObservedAt = retained.ObservedAt
			row.Usage.Observation = &Observation{Delivery: "remote_response", TimeBasis: "client_response", At: testNow.Add(-time.Second)}
			seconds := int64(300)
			row.Forecasts = []Forecast{{ID: "five_hour", Minutes: 300, State: "numeric", Basis: "client_response", ResetsAt: row.Usage.Windows[0].ResetsAt, SecondsToLimit: &seconds}}
			publishSnapshot(retained, func() bool { return a.Accounts[0].QuotaState == "sampled" })
			if got := a.numericForecast(a.Accounts[0], row.Usage.Windows[0], retained.ObservedAt); got != "" {
				t.Fatalf("replacement envelope revived a pre-switch forecast: %q", got)
			}
			row.Usage.Observation.At = retained.ObservedAt
			publishSnapshot(retained, func() bool { return a.Accounts[0].Usage.Observation.At.Equal(retained.ObservedAt) })
			if got := a.numericForecast(a.Accounts[0], row.Usage.Windows[0], retained.ObservedAt); got == "" {
				t.Fatal("post-switch response did not restore its conditional forecast")
			}
			before := append([]Account(nil), a.Accounts...)
			lateSnapshot()
			lateTerminal()
			if !reflect.DeepEqual(before, a.Accounts) || a.collectionState != "collecting" {
				t.Fatal("old generation revived")
			}
			select {
			case <-processes:
				t.Fatal("duplicate watcher")
			default:
			}
			if enabled, err := prefs.Load(); !enabled || err != nil {
				t.Fatal("temporary pause changed preference")
			}
			a.Close()
		})
	}
}

func TestReviewedSwitchRestoresGlobalMenuBarQuota(t *testing.T) {
	for _, restartFails := range []bool{false, true} {
		t.Run(fmt.Sprintf("watch startup fails=%t", restartFails), func(t *testing.T) {
			a, now := menuBarQuotaFixture(t, menuBarQuotaTarget{Mode: menuBarQuotaActive, Tool: "codex"})
			t.Cleanup(a.Close)
			a.ManagementAccount = "codex/side"
			queue := make(chan func(), 8)
			a.Publish = func(fn func()) { queue <- fn }
			binary := filepath.Join(t.TempDir(), "kae")
			a.Switcher, _ = NewSwitcher(binary, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				if strings.Join(request.Args, " ") != "use -s --json --no-restart codex side" {
					t.Errorf("unexpected global switch: %v", request.Args)
				}
				return runner.ReadResult{Stdout: []byte(switchJSON(false, false))}, nil
			})
			fiveHour := 34
			reader, _ := NewReader(binary, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				if strings.Join(request.Args, " ") != "ls account --cached-only --json" {
					t.Errorf("unexpected readback: %v", request.Args)
				}
				return runner.ReadResult{Stdout: fmt.Appendf(nil, `{"schema_version":1,"global_isolated":[],"global_selection":[{"tool":"codex","mode":"shared","account":"side"}],"accounts":[{"tool":"codex","account":"main","active":false},{"tool":"codex","account":"side","active":true,"usage":{"source":"cache","observed_at":%q,"observation":{"delivery":"cache_replay","time_basis":"unknown"},"windows":[{"id":"five_hour","minutes":300,"used_percent":%d,"resets_at":%q},{"id":"seven_day","minutes":10080,"used_percent":68,"resets_at":%q}]}}]}`,
					now.Format(time.RFC3339), fiveHour, now.Add(time.Hour).Format(time.RFC3339), now.Add(24*time.Hour).Format(time.RFC3339))}, nil
			})
			a.ConfigureOverview(reader)
			if restartFails {
				collector, _ := NewCollector(binary, func(string) (runner.WatchProcess, error) { return nil, errRead }, reader.run)
				prefs := CollectionPreferences{Path: filepath.Join(t.TempDir(), "collection.json")}
				if err := prefs.Save(true); err != nil {
					t.Fatal(err)
				}
				if err := a.ConfigureCollection(collector, prefs); err != nil {
					t.Fatal(err)
				}
			}
			target, ok := a.switchTarget()
			if !ok {
				t.Fatal("missing switch target")
			}
			a.switchPlan = &switchOutcome{Target: target, Confirmed: true}
			a.applySwitch()
			receiveUpdate(t, queue)()
			if a.MenuBarQuota().Account != "" || a.globalSwitchSelected(Account{Tool: "codex", Name: "side"}) {
				t.Fatal("the execution report was presented as a confirmed selection")
			}
			if restartFails {
				receiveUpdate(t, queue)()
				a.showQuickSwitchOperation()
				a.readQuickSwitchResult()
				if !a.trayQuotaPending {
					t.Fatal("an explicit read cancelled the automatic readback")
				}
				a.backFromQuickSwitch()
			}
			drainCollection(t, queue, func() bool { return a.MenuBarQuota().Account == "codex/side" })
			status := a.MenuBarQuota()
			if status.Periods != [2]MenuBarQuotaGauge{{Known: true, Used: 34}, {Known: true, Used: 68}} {
				t.Fatalf("wrong gauges after selection readback: %+v", status)
			}
			view := ui.NewTester(a.View, 450, 500)
			if node := accountDisclosure(t, a.Japanese, view, "codex / side"); !strings.Contains(node.Name, a.text("activeCompact")) {
				t.Fatal("the confirmed selection did not appear in the overview", node)
			}
			if restartFails {
				fiveHour = 38
				a.showQuickSwitchOperation()
				a.readQuickSwitchResult()
				receiveUpdate(t, queue)()
				if a.quickSwitchReadStatus != "quickSwitchSelectionMatches" || a.MenuBarQuota().Periods[0].Used != 38 {
					t.Fatal("explicit recovery refreshed the result without republishing the global gauge", a.MenuBarQuota())
				}
			}
		})
	}
}

func TestSwitchCollectionStoppedChoiceAndReverseExclusion(t *testing.T) {
	queue := make(chan func(), 8)
	calls := make(chan struct{}, 2)
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		calls <- struct{}{}
		return runner.ReadResult{Stdout: []byte(switchJSON(false, false))}, nil
	})
	a.Publish = func(fn func()) { queue <- fn }
	c, _ := NewCollector(a.Switcher.binary, func(string) (runner.WatchProcess, error) {
		t.Error("stopped choice started watch")
		return nil, errRead
	}, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) { return runner.ReadResult{}, nil })
	prefs := CollectionPreferences{filepath.Join(t.TempDir(), "collection.json")}
	if err := prefs.Save(false); err != nil {
		t.Fatal(err)
	}
	if err := a.ConfigureCollection(c, prefs); err != nil {
		t.Fatal(err)
	}
	reading := withCLIDeadlines(&Reading{Source: "cache", ObservedAt: testNow, Windows: []Window{{ID: "five_hour", Minutes: 300, Used: 100, ResetsAt: testNow.Add(time.Hour)}}}, testNow)
	a.Accounts = []Account{{Tool: "codex", Name: "main", Usage: reading}, {Tool: "codex", Name: "side", Usage: cloneReading(reading)}}
	a.accountObservedAt = testNow
	a.foregroundAttempt = testNow
	if a.overviewNeedsRead(testNow) || a.readingStale(a.Accounts[0], testNow) {
		t.Fatal("fixture should start with fresh cached usage")
	}
	futureReading := a.Accounts[1].Usage
	futureReading.ObservedAt = testNow.Add(2 * time.Minute)
	withCLIDeadlines(futureReading, testNow)
	shared := cloneReading(futureReading)
	shared.Source = "local"
	a.sharedClaudeUsage = shared
	futureReading.Source = "local"
	futureReading.Observation = &Observation{Delivery: "local_file", TimeBasis: "unknown", RecordedAt: quotaRecordTime{testNow.Add(time.Minute)}}
	unknownRecord := cloneReading(futureReading)
	unknownRecord.Observation.RecordedAt = quotaRecordTime{}
	a.Accounts = append(a.Accounts, Account{Tool: "codex", Name: "alt", Usage: unknownRecord})
	target, _ := a.switchTarget()
	a.switchPlan = &switchOutcome{Target: target, Confirmed: true}
	a.collectionBusy = true
	a.applySwitch()
	a.previewSwitch()
	a.refresh(false)
	a.refresh(true)
	a.readManagement()
	if a.switchApplying || a.switchPreviewing || a.loading || a.managementLoading || a.switchPlan == nil {
		t.Fatal("collection busy allowed overlap")
	}
	select {
	case <-calls:
		t.Fatal("switch ran while collection busy")
	default:
	}
	// Controls expose the same exclusion as their direct handlers.
	a.setManagementSection(managementAccount)
	tt := ui.NewTester(a.ManagementView, 820, 1100)
	if err := tt.Click(a.text("switchConfirm")); err != nil {
		t.Fatal(err)
	}
	if a.switchApplying {
		t.Fatal("disabled Apply executed")
	}
	a.collectionBusy = false
	a.applySwitch()
	rolledBack := testNow.Add(-time.Minute)
	a.Now = func() time.Time { return rolledBack }
	a.Reader, _ = NewReader(a.Switcher.binary, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errRead
	})
	receiveUpdate(t, queue)()
	if a.switchResult == nil || !a.CanQuit() {
		t.Fatal("stopped collection prevented switch")
	}
	if row := a.Accounts[0]; !strings.Contains(a.summary(row, rolledBack), "Stale reading") ||
		!row.Usage.ObservedAt.Equal(testNow) || !a.overviewNeedsRead(rolledBack) {
		t.Fatalf("pre-switch reading looked current before readback: %q", a.summary(row, rolledBack))
	}
	if !a.readingStale(a.Accounts[1], futureReading.ObservedAt) {
		t.Fatal("a pre-switch reading with a future file time became current")
	}
	drainCollection(t, queue, func() bool { return !a.loading })
	a.Now = func() time.Time { return testNow }
	fileTimeOnly := cloneReading(futureReading)
	fileTimeOnly.Observation.RecordedAt = quotaRecordTime{}
	list := struct {
		Schema   int       `json:"schema_version"`
		Accounts []Account `json:"accounts"`
	}{1, []Account{{Tool: "codex", Name: "main", Usage: reading}, {Tool: "codex", Name: "side", Usage: fileTimeOnly}, {Tool: "codex", Name: "alt", Usage: unknownRecord}}}
	reader, err := NewReader(a.Switcher.binary, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		if strings.Join(request.Args, " ") != "ls account --cached-only --json" {
			t.Errorf("unexpected readback arguments: %v", request.Args)
		}
		raw, err := json.Marshal(list)
		return runner.ReadResult{Stdout: raw}, err
	})
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	a.overviewStarted = true
	a.ActivateOverview()
	receiveUpdate(t, queue)()
	if !a.readingStale(a.Accounts[0], testNow) || !a.overviewNeedsRead(testNow) {
		t.Fatal("a cached readback promoted the same pre-switch observation")
	}
	fresh := cloneReading(reading)
	fresh.ObservedAt = testNow.Add(30 * time.Second)
	withCLIDeadlines(fresh, fresh.ObservedAt)
	list.Accounts[0].Usage = fresh
	a.Now = func() time.Time { return fresh.ObservedAt }
	a.ActivateOverview()
	receiveUpdate(t, queue)()
	if a.readingStale(a.Accounts[0], fresh.ObservedAt) || !a.overviewNeedsRead(fresh.ObservedAt) {
		t.Fatal("new observation did not refresh while old usage still needs revalidation")
	}
	if !a.readingStale(a.Accounts[1], fileTimeOnly.ObservedAt) {
		t.Fatal("losing the optional recording time made the old file current")
	}
	withNewRecord := a.Accounts[1]
	withNewRecord.Usage = cloneReading(fileTimeOnly)
	withNewRecord.Usage.Observation.RecordedAt = quotaRecordTime{fileTimeOnly.ObservedAt}
	withCLIDeadlines(withNewRecord.Usage, fileTimeOnly.ObservedAt)
	if a.readingStale(withNewRecord, fileTimeOnly.ObservedAt) {
		t.Fatal("an unchanged file time blocked a new precise record")
	}
	withRestoredTime := a.Accounts[2]
	withRestoredTime.Usage = cloneReading(futureReading)
	if !a.readingStale(withRestoredTime, futureReading.ObservedAt) {
		t.Fatal("restoring the optional recording time made the old file current")
	}
	a.Accounts[1].Usage = cloneReading(fresh)
	a.Accounts[2].Usage = cloneReading(fresh)
	a.sharedClaudeUsage = shared
	if !a.overviewNeedsRead(shared.ObservedAt) {
		t.Fatal("stale shared usage did not request foreground revalidation")
	}
	if enabled, err := prefs.Load(); enabled || err != nil {
		t.Fatal("stopped choice lost")
	}
	a.Close()
}

func TestSwitchOSCloseDoesNotWaitOrRestart(t *testing.T) {
	for _, stage := range []string{"executing", "publishing"} {
		t.Run(stage, func(t *testing.T) {
			started, finish := make(chan struct{}), make(chan struct{})
			entered, release := make(chan struct{}), make(chan struct{})
			callback := make(chan func(), 1)
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				close(started)
				<-finish
				return runner.ReadResult{Stdout: []byte(switchJSON(false, false))}, nil
			})
			a.Publish = func(fn func()) { callback <- fn; close(entered); <-release }
			c, _ := NewCollector(a.Switcher.binary, func(string) (runner.WatchProcess, error) { t.Error("closed app restarted watch"); return nil, errRead }, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) { return runner.ReadResult{}, nil })
			if err := a.ConfigureCollection(c, CollectionPreferences{filepath.Join(t.TempDir(), "collection.json")}); err != nil {
				t.Fatal(err)
			}
			target, _ := a.switchTarget()
			a.switchPlan = &switchOutcome{Target: target, Confirmed: true}
			a.applySwitch()
			waitSignal(t, started, "Apply not started")
			if stage == "publishing" {
				close(finish)
				waitSignal(t, entered, "publisher not entered")
			}
			done := make(chan struct{})
			go func() { a.Close(); close(done) }()
			waitSignal(t, done, "Close waited for Apply or main-thread publisher")
			if stage == "executing" {
				close(finish)
				waitSignal(t, entered, "late publisher not entered")
			}
			(<-callback)()
			close(release)
			if a.switchResult != nil || a.collectionState != "switchPaused" {
				t.Fatal("late result mutated closed app")
			}
		})
	}
}

func TestManagementGlobalUsesCurrentTool(t *testing.T) {
	a := testApp()
	a.Reader, _ = NewReader(filepath.Join(t.TempDir(), "kae"), func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errRead
	})
	a.live = true
	a.ManagementAccount = "claude/main"
	a.SessionTool = "codex"
	for _, tc := range []struct {
		mode, isolated  string
		active, missing bool
	}{
		{mode: "shared", active: true},
		{mode: "isolated", isolated: "side", active: true},
		{mode: "unknown"},
		{mode: "unknown", active: true},
		{missing: true},
	} {
		a.Accounts = []Account{{Tool: "claude", Name: "main", Active: true, GlobalMode: "isolated", IsolatedAccount: "main"}}
		if !tc.missing {
			a.Accounts = append(a.Accounts, Account{Tool: "codex", Name: "side", Active: tc.active, GlobalMode: tc.mode, IsolatedAccount: tc.isolated})
		}
		mode, shared, isolated := a.managementGlobal(a.sessionTool())
		wantMode := tc.mode
		if tc.missing {
			wantMode = "unknown"
		}
		wantShared := a.text("globalUnknown")
		if tc.active {
			wantShared = "side"
		}
		if mode != wantMode || shared != wantShared || isolated != tc.isolated {
			t.Fatalf("current-tool projection: %q %q %q", mode, shared, isolated)
		}
		if tc.missing {
			continue
		}
		// The details of a Codex account state Codex's selection.
		a.SetManagementAccount("codex/side")
		a.setManagementSection(managementAccount)
		tt := ui.NewTester(a.ManagementView, 820, 1000)
		if tc.mode == "isolated" && !tt.HasText(a.text("isolatedGlobal")+": side") {
			t.Fatal("selected other tool supplied isolation")
		}
		a.ManagementAccount, a.SessionTool = "claude/main", "codex"
	}
}

func TestSwitchRejectsLateAccountAndManagementReads(t *testing.T) {
	queue := make(chan func(), 8)
	accountStarted, managementStarted := make(chan struct{}), make(chan struct{})
	applyStarted, finish := make(chan struct{}), make(chan struct{})
	a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		preview := strings.Contains(strings.Join(request.Args, " "), "--dry-run")
		if !preview {
			close(applyStarted)
			<-finish
		}
		return runner.ReadResult{Stdout: []byte(switchJSON(preview, false))}, nil
	})
	a.Publish = func(fn func()) { queue <- fn }
	root := t.TempDir()
	a.Reader, _ = NewReader(filepath.Join(root, "kae"), func(ctx context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		if strings.Join(request.Args, " ") == "ls account --json" {
			close(accountStarted)
			<-ctx.Done()
			return runner.ReadResult{Stdout: []byte(fixtureJSON(accountJSON, root))}, nil
		}
		if strings.Join(request.Args, " ") == "ls pin --json" {
			close(managementStarted)
			<-ctx.Done()
		}
		return runner.ReadResult{}, ctx.Err()
	})
	// A closed overview releases its read lifetime before a new preview can run.
	a.refresh(true)
	waitSignal(t, accountStarted, "account read not started")
	a.CloseOverview()
	lateAccount := receiveUpdate(t, queue)
	a.readManagement()
	waitSignal(t, managementStarted, "management read not started")
	a.previewSwitch()
	receiveUpdate(t, queue)()
	if a.switchPlan == nil || !a.switchPlan.Confirmed {
		t.Fatal("missing preview")
	}
	a.managementSettingsReading = &managementResult{KaeState: "available"}
	a.applySwitch()
	waitSignal(t, applyStarted, "Apply not started")
	lateManagement := receiveUpdate(t, queue)
	close(finish)
	receiveUpdate(t, queue)()
	before := append([]Account(nil), a.Accounts...)
	lateAccount()
	lateManagement()
	if !reflect.DeepEqual(a.Accounts, before) || a.management != nil || a.managementSettingsReading != nil || !a.trayQuotaPending || a.managementLoading {
		t.Fatal("old read restored pre-Apply projection")
	}
	a.Close()
}
