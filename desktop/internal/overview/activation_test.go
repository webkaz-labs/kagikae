package overview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func TestMenuBarRecoveryJoinsPendingAccountInventory(t *testing.T) {
	a := testApp()
	t.Cleanup(a.Close)
	updates := make(chan func(), 2)
	a.Publish = func(fn func()) { updates <- fn }
	called := make(chan runner.ReadRequest, 2)
	release := make(chan struct{})
	reader, err := NewReader(filepath.Join(t.TempDir(), "kae"), func(ctx context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		called <- request
		select {
		case <-release:
			return runner.ReadResult{Stdout: []byte(accountJSON)}, nil
		case <-ctx.Done():
			return runner.ReadResult{}, ctx.Err()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	a.overviewStarted = true
	a.collectionState = "stopped"
	a.readAccountInventory(true)
	select {
	case read := <-called:
		if !reflect.DeepEqual(read.Args, []string{"ls", "account", "--cached-only", "--json"}) {
			t.Fatalf("unexpected Account read: %v", read.Args)
		}
	case <-time.After(time.Second):
		t.Fatal("Account did not start a cached-only read")
	}
	a.RefreshMenuBarQuota()
	if a.accountInventory.cancel == nil || a.loading {
		t.Fatal("tray restarted the pending Account inventory read")
	}
	close(release)
	receiveUpdate(t, updates)()
	if !a.live || len(a.Accounts) == 0 {
		t.Fatal("shared read did not publish the result")
	}
}

func TestOverviewStartupWithoutPanel(t *testing.T) {
	for _, mode := range []string{"watch", "stopped", "prefs-failed", "unavailable", "local-unsupported", "local-starting", "demo"} {
		t.Run(mode, func(t *testing.T) {
			a := testApp()
			queue := make(chan func(), 16)
			a.Publish = func(fn func()) { queue <- fn }
			calls := make(chan runner.ReadRequest, 4)
			release := make(chan struct{})
			a.Reader, _ = NewReader("/tmp/kae", func(ctx context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				calls <- request
				select {
				case <-release:
				case <-ctx.Done():
					return runner.ReadResult{}, ctx.Err()
				}
				return runner.ReadResult{Stdout: []byte(accountJSON)}, nil
			})
			expectCachedRead := func() {
				t.Helper()
				select {
				case request := <-calls:
					if !reflect.DeepEqual(request.Args, []string{"ls", "account", "--cached-only", "--json"}) {
						t.Errorf("overview read = %v, want cached-only account listing", request.Args)
					}
				case <-time.After(time.Second):
					t.Fatal("no saved overview read")
				}
			}
			p := newFakeWatch()
			starts := make(chan struct{}, 4)
			newCollector := NewCollector
			if mode == "local-unsupported" || mode == "local-starting" {
				newCollector = NewLocalCollector
			}
			if mode == "local-unsupported" {
				p.result = runner.WatchResult{Warning: true, Failed: true}
			}
			c, _ := newCollector("/tmp/kae", func(string) (runner.WatchProcess, error) {
				starts <- struct{}{}
				if mode == "unavailable" {
					return nil, errors.New("CANARY")
				}
				if mode == "local-unsupported" {
					p.RequestStop()
				}
				return p, nil
			}, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("unexpected mutation")
				return runner.ReadResult{}, errRead
			})
			prefs := CollectionPreferences{Path: filepath.Join(t.TempDir(), "collection.json")}
			if mode == "stopped" {
				if err := prefs.Save(false); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "prefs-failed" {
				if err := os.WriteFile(prefs.Path, []byte("invalid"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if mode != "demo" {
				a.ConfigureOverview(a.Reader)
				_ = a.ConfigureCollection(c, prefs)
			}
			a.StartOverview()
			a.StartOverview()
			if mode == "demo" {
				if len(a.Accounts) != 5 || a.cliIntent {
					t.Fatal("demo changed source")
				}
				select {
				case <-starts:
					t.Fatal("demo started watch")
				case <-calls:
					t.Fatal("demo read CLI")
				default:
				}
				close(release)
				a.Close()
				return
			}
			if len(a.Accounts) != 0 || a.live || !a.cliIntent {
				t.Fatal("connected startup retained demo")
			}
			if mode == "watch" {
				select {
				case <-starts:
				case <-time.After(time.Second):
					t.Fatal("watch did not start")
				}
				if !a.overviewPending {
					t.Fatal("first watch not pending")
				}
				snapshot, _ := decodeQuota(quotaFixture(t))
				snapshot.Phase = "baseline"
				snapshot.Accounts[0].State = "pending"
				snapshot.Accounts[0].Forecasts = []Forecast{}
				raw, _ := json.Marshal(snapshot)
				p.lines <- raw
				drainCollection(t, queue, func() bool { return a.live })
				if a.collectionState != "starting" || len(a.Accounts) != 1 || a.overviewPending {
					t.Fatal("baseline not accepted before completion")
				}
				a.ReadInitialOverviewFallback()
				if a.loading {
					t.Fatal("accepted baseline started a cached fallback")
				}
				view := ui.NewTester(a.View, 450, 500)
				if err := view.Click(a.text("refreshLive")); err != nil {
					t.Fatal(err)
				}
				expectCachedRead()
				close(release)
				lateManualResult := receiveUpdate(t, queue)

				snapshot.Phase = "complete"
				snapshot.Accounts[0].State = "sampled"
				raw, _ = json.Marshal(snapshot)
				p.lines <- raw
				drainCollection(t, queue, func() bool { return a.collectionState == "collecting" })
				lateManualResult()
				if a.loading || len(a.Accounts) != 1 || a.Accounts[0].QuotaState != "sampled" {
					t.Fatal("late manual listing replaced the scheduled watch result")
				}
				select {
				case <-calls:
					t.Fatal("parallel startup listing")
				default:
				}
			} else {
				if mode == "unavailable" || mode == "local-unsupported" {
					drainCollection(t, queue, func() bool { return a.collectionState == "unavailable" })
				}
				if mode == "local-starting" {
					a.refresh(true)
				}
				expectCachedRead()
				if !a.loading {
					t.Fatal("delayed read not pending")
				}
				close(release)
				drainCollection(t, queue, func() bool { return !a.loading })
				if !a.live || len(a.Accounts) != 4 {
					t.Fatal("saved overview missing")
				}
				if mode == "stopped" {
					a.refresh(true)
					expectCachedRead()
					drainCollection(t, queue, func() bool { return !a.loading })
				}
				if mode != "unavailable" && mode != "local-unsupported" && mode != "local-starting" {
					select {
					case <-starts:
						t.Fatal("stopped started watch")
					default:
					}
				}
				if mode == "stopped" && a.collectionState != "stopped" || mode == "prefs-failed" && a.collectionState != "prefsFailed" {
					t.Fatal("saved stop changed")
				}
			}
			a.Close()
		})
	}
}

func TestInitialOverviewFallbackRendersSavedReadingsUntilWatchArrives(t *testing.T) {
	a := testApp()
	defer a.Close()
	queue := make(chan func(), 4)
	a.Publish = func(fn func()) { queue <- fn }
	calls := make(chan runner.ReadRequest, 2)
	reader, err := NewReader("/tmp/kae", func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		calls <- request
		return runner.ReadResult{Stdout: []byte(accountJSON)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	a.overviewStarted = true
	a.collectionState = "starting"
	a.ReadInitialOverviewFallback()
	a.ReadInitialOverviewFallback()
	drainCollection(t, queue, func() bool { return !a.loading })
	select {
	case request := <-calls:
		if !reflect.DeepEqual(request.Args, []string{"ls", "account", "--cached-only", "--json"}) {
			t.Fatal(request.Args)
		}
	default:
		t.Fatal("startup fallback did not request saved readings")
	}
	if !a.live || a.overviewPending || len(a.Accounts) != 4 || a.collectionState != "starting" {
		t.Fatal("startup fallback did not replace the waiting state with saved readings")
	}
	snapshot, _ := decodeQuota(quotaFixture(t))
	a.applyQuota(snapshot)
	a.ReadInitialOverviewFallback()
	if a.loading || len(calls) != 0 || len(a.Accounts) != 1 || a.Accounts[0].Usage.Windows[0].Used != 30 {
		t.Fatal("warmup fallback was repeated or displaced the watch result")
	}
}

func TestOverviewActivationCoalescesAndWatchWins(t *testing.T) {
	a := testApp()
	queue := make(chan func(), 8)
	a.Publish = func(fn func()) { queue <- fn }
	requests := make(chan runner.ReadRequest, 8)
	replies := make(chan runner.ReadResult, 8)
	reader, _ := NewReader("/tmp/kae", func(ctx context.Context, r runner.ReadRequest) (runner.ReadResult, error) {
		requests <- r
		select {
		case reply := <-replies:
			return reply, nil
		case <-ctx.Done():
			return runner.ReadResult{}, ctx.Err()
		}
	})
	a.ConfigureOverview(reader)
	a.overviewStarted = true
	a.ActivateOverview()
	a.ActivateOverview()
	select {
	case r := <-requests:
		if !reflect.DeepEqual(r.Args, []string{"ls", "account", "--cached-only", "--json"}) {
			t.Fatal(r)
		}
	case <-time.After(time.Second):
		t.Fatal("no activation read")
	}
	replies <- runner.ReadResult{Stdout: []byte(accountJSON)}
	late := receiveUpdate(t, queue)
	snapshot, _ := decodeQuota(quotaFixture(t))
	a.applyQuota(snapshot)
	a.collectionState = "collecting"
	late()
	if len(a.Accounts) != 1 || a.Accounts[0].Usage.Windows[0].Used != 30 || a.loading {
		t.Fatal("late foreground replaced watch")
	}
	// Fresh envelope with absent usage still revalidates, after the attempt throttle.
	a.Now = func() time.Time { return snapshot.ObservedAt.Add(time.Minute) }
	a.accountObservedAt = a.Now()
	a.Accounts[0].Usage.Windows = append(a.Accounts[0].Usage.Windows, Window{
		ID: "seven_day", Minutes: 10080, Used: 50, ResetsAt: a.Now().Add(24 * time.Hour),
	})
	key := a.Accounts[0].key()
	a.openDetail(key)
	if a.loading {
		t.Fatal("opening detail for a current reading triggered a refresh")
	}
	a.back()
	a.Accounts[0].Usage = nil
	a.renewalPresented = true
	a.ConfigureAutomaticRenewal(runner.SwitchRun(reader.run))
	a.openDetail(key)
	select {
	case r := <-requests:
		if !reflect.DeepEqual(r.Args, []string{"ls", "account", "--cached-only", "--json"}) {
			t.Fatal(r)
		}
	case <-time.After(time.Second):
		t.Fatal("opening detail for a missing reading did not request refresh")
	}
	replies <- runner.ReadResult{Stdout: []byte(`{"schema_version":1,"accounts":[]}`)}
	drainCollection(t, queue, func() bool { return !a.loading })
	if a.automaticRenewal.request != nil || a.claudeRenewal.request != nil {
		t.Fatal("opening quota detail requested automatic renewal status")
	}
	a.ConfigureAutomaticRenewal(nil)
	if !a.live || len(a.Accounts) != 0 || a.failed {
		t.Fatal("empty successful projection not accepted")
	}
	a.ActivateOverview()
	select {
	case <-requests:
		t.Fatal("show/focus not coalesced")
	default:
	}
	a.refresh(false)
	drainCollection(t, queue, func() bool { return !a.loading })
	a.Now = func() time.Time { return testNow.Add(2 * time.Minute) }
	a.ActivateOverview()
	select {
	case <-requests:
		t.Fatal("explicit demo reread CLI")
	default:
	}
	a.Close()
}

func TestOverviewFreshnessUsesActualReading(t *testing.T) {
	for _, mode := range []string{"fresh", "missing", "claude-weekly-only", "claude-zero", "codex-weekly-only", "unknown-time", "old", "reset-at", "reset-before", "future-time", "old-envelope"} {
		t.Run(mode, func(t *testing.T) {
			a := testApp()
			a.live = true
			a.accountObservedAt = testNow
			a.Accounts = a.Accounts[:1]
			row := &a.Accounts[0]
			row.Usage.ObservedAt = testNow
			switch mode {
			case "missing":
				row.Usage = nil
			case "claude-weekly-only", "codex-weekly-only":
				row.Usage.Windows = row.Usage.Windows[1:]
				if mode == "codex-weekly-only" {
					row.Tool = "codex"
				}
			case "claude-zero":
				row.Usage.Windows[0].Used = 0
				row.Usage.Windows[0].ResetsAt = time.Time{}
			case "unknown-time":
				row.Usage.ObservedAt = time.Time{}
			case "old":
				row.Usage.ObservedAt = testNow.Add(-10 * time.Minute)
			case "reset-at":
				row.Usage.Windows[0].ResetsAt = testNow
			case "reset-before":
				row.Usage.Windows[0].ResetsAt = testNow.Add(-time.Second)
			case "future-time":
				row.Usage.ObservedAt = testNow.Add(time.Second)
			case "old-envelope":
				a.accountObservedAt = testNow.Add(-10 * time.Minute)
			}
			withCLIDeadlines(row.Usage, testNow)
			needsRead := mode != "fresh" && mode != "claude-zero" && mode != "codex-weekly-only"
			if got := a.overviewNeedsRead(testNow); got != needsRead {
				t.Fatalf("account reading: got %t", got)
			}
			a.sharedClaudeUsage = row.Usage
			a.Accounts = nil
			// A missing shared reading is normal when Claude has no statusline sample.
			if got := a.overviewNeedsRead(testNow); got != (needsRead && mode != "missing" && mode != "claude-weekly-only") {
				t.Fatalf("shared Claude reading: got %t", got)
			}
		})
	}
}

func TestWarmOverviewRevalidatesInactiveCodexRollout(t *testing.T) {
	for _, tc := range []struct {
		name, recorded string
		recheck        bool
		delay          time.Duration
	}{
		{"old rollout", "2026-11-16T23:00:00Z", true, time.Minute},
		{"recent rollout", "2026-11-17T00:13:00Z", false, 5 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			t.Cleanup(a.Close)
			now := mustQuotaTestTime(t, "2026-11-17T00:15:00Z")
			a.Now = func() time.Time { return now }
			a.ConfigureMenuBarQuota(MenuBarQuotaPreferences{Path: filepath.Join(t.TempDir(), "menu-bar.json")})
			a.setMenuBarQuotaTarget(menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: "codex", Account: "main"})
			updates := make(chan func(), 2)
			a.Publish = func(fn func()) { updates <- fn }
			observation := fmt.Sprintf(`{"delivery":"cache_replay","time_basis":"unknown","recorded_at":%q}`, tc.recorded)
			account := fmt.Sprintf(quotaRecordAccount, "codex", "cache_replay", "cache", "2026-11-17T00:14:00Z", observation)
			reader, err := NewReader(filepath.Join(t.TempDir(), "kae"), func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				if !reflect.DeepEqual(request.Args, []string{"ls", "account", "--cached-only", "--json"}) {
					t.Errorf("unexpected overview read: %v", request.Args)
				}
				return runner.ReadResult{Stdout: cliJSON(t, []byte(`{"schema_version":1,"accounts":[`+account+`]}`))}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			a.ConfigureOverview(reader)
			a.StartOverview()
			receiveUpdate(t, updates)()
			if !a.live || len(a.Accounts) != 1 || a.Accounts[0].Active {
				t.Fatal("overview did not load the inactive account")
			}
			reopenedAt := now.Add(tc.delay)
			a.Now = func() time.Time { return reopenedAt }
			tray := a.MenuBarQuota()
			if tray.Account != "codex/main" || !tray.Periods[0].Known || tray.NeedsRead != tc.recheck ||
				!strings.Contains(tray.Description, "Recorded at "+mustQuotaTestTime(t, tc.recorded).Local().Format(localDateTimeSeconds)) {
				t.Errorf("fixed account tray reading: %+v", tray)
			}
			a.ActivateOverview()
			if a.loading != tc.recheck {
				t.Fatalf("warm overview rechecking = %t, want %t", a.loading, tc.recheck)
			}
			if tc.recheck {
				receiveUpdate(t, updates)()
				return
			}
			account = strings.Replace(account, `"used_percent":100`, `"used_percent":65`, 1)
			a.HideOverview()
			a.OpenOverview()
			a.ActivateOverview()
			if !a.loading || a.replacingOverview() {
				t.Fatal("reopening must recheck the CLI without replacing the visible reading")
			}
			receiveUpdate(t, updates)()
			if got := a.MenuBarQuota().Periods[0]; !got.Known || got.Used != 65 {
				t.Fatalf("reopening missed the updated local measurement: %+v", got)
			}
		})
	}
}

func TestOverviewInitialFailuresNeverUseDemo(t *testing.T) {
	for _, test := range []struct {
		name, payload string
		failAfterRead bool
		readDemoFirst bool
	}{
		{"first failure", "CANARY", false, false},
		{"first failure after demo reading", "CANARY", false, true},
		{"empty success", `{"schema_version":1,"accounts":[]}`, false, false},
		{"failure after empty success", `{"schema_version":1,"accounts":[]}`, true, false},
		{"failure after account success", accountJSON, true, false},
	} {
		for _, japanese := range []bool{false, true} {
			name := test.name + "/en"
			if japanese {
				name = test.name + "/ja"
			}
			t.Run(name, func(t *testing.T) {
				a := testApp()
				a.Japanese = japanese
				queue := make(chan func(), 2)
				a.Publish = func(fn func()) { queue <- fn }
				if test.readDemoFirst {
					a.refresh(false)
					drainCollection(t, queue, func() bool { return !a.loading })
					if a.accountObservedAt.IsZero() {
						t.Fatal("demo reading did not establish its own observation time")
					}
				}
				calls := 0
				reader, _ := NewReader("/tmp/kae", func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
					calls++
					if !reflect.DeepEqual(request.Args, []string{"ls", "account", "--cached-only", "--json"}) {
						t.Error("unexpected reading", request.Args)
					}
					if calls > 1 {
						return runner.ReadResult{Stdout: []byte("CANARY")}, errors.New("CANARY")
					}
					return runner.ReadResult{Stdout: []byte(test.payload)}, nil
				})
				a.ConfigureOverview(reader)
				a.StartOverview()
				drainCollection(t, queue, func() bool { return !a.loading })
				wantCalls := 1
				if test.failAfterRead {
					before, _ := json.Marshal(a.Accounts)
					observedAt := a.accountObservedAt
					a.Now = func() time.Time { return testNow.Add(time.Minute) }
					a.readForeground(true)
					drainCollection(t, queue, func() bool { return !a.loading })
					after, _ := json.Marshal(a.Accounts)
					if !reflect.DeepEqual(before, after) || a.accountObservedAt != observedAt || !a.live {
						t.Fatal("failed refresh changed retained CLI data, source or observation time")
					}
					wantCalls++
				}
				tt := ui.NewTester(a.View, 450, 500)
				if calls != wantCalls || a.overviewPending || tt.HasText(a.text("demoCompact")) || strings.Contains(strings.Join(tt.Texts(), " "), "CANARY") {
					t.Fatal(tt.Texts())
				}
				failed := test.payload == "CANARY" || test.failAfterRead
				if a.failed != failed || failed && tt.HasText(a.text("empty")) {
					t.Fatal("failed reading and successful empty inventory were confused")
				}
				if !failed && !tt.HasText(a.text("empty")) {
					t.Fatal("valid empty shown as failure")
				}
				if failed {
					initial := "Account information could not be read. Retry when ready."
					if japanese {
						initial = "アカウント情報を取得できませんでした。再取得してください。"
					}
					if tt.HasText(initial) != !test.failAfterRead || tt.HasText(a.text("failure")) != test.failAfterRead {
						t.Fatal("failure message misrepresented previous CLI results", tt.Texts())
					}
					name := "readCompact"
					if a.live {
						name = "refreshLive"
					}
					if _, ok := tt.AccessByRole(ui.RoleButton, a.text(name)); !ok {
						t.Fatal("existing manual retry is unavailable")
					}
				}
				a.Close()
			})
		}
	}
}

func TestForegroundPendingCompletionCannotCrossLifecycle(t *testing.T) {
	for _, boundary := range []string{"stop", "clear", "demo", "switch", "close"} {
		t.Run(boundary, func(t *testing.T) {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(switchJSON(false, false))}, nil
			})
			queue := make(chan func(), 16)
			a.Publish = func(fn func()) { queue <- fn }
			reader, _ := NewReader("/tmp/kae", func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(accountJSON)}, nil
			})
			a.ConfigureOverview(reader)
			a.overviewStarted = true
			c, _ := NewCollector("/tmp/kae", func(string) (runner.WatchProcess, error) { t.Error("unexpected watch restart"); return nil, errRead }, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"ok":true}`)}, nil
			})
			prefs := CollectionPreferences{Path: filepath.Join(t.TempDir(), "collection.json")}
			if err := prefs.Save(false); err != nil {
				t.Fatal(err)
			}
			if err := a.ConfigureCollection(c, prefs); err != nil {
				t.Fatal(err)
			}
			a.ActivateOverview()
			late := receiveUpdate(t, queue)
			a.previousOverview = &PreviousOverviewSnapshot{ObservedAt: testNow, Records: []PreviousOverviewRecord{{Tool: "codex", Name: "side"}}}
			before := len(a.Accounts)
			switch boundary {
			case "stop":
				a.SetCollectionEnabled(false)
			case "clear":
				a.ClearCollection()
			case "demo":
				a.refresh(false)
			case "switch":
				a.CloseOverview()
				target, ok := a.switchTarget()
				if !ok {
					t.Fatal("missing switch target")
				}
				a.switchPlan = &switchOutcome{Target: target, Confirmed: true}
				a.applySwitch()
			case "close":
				a.Close()
			}
			late()
			if (a.loading && boundary != "demo") || len(a.Accounts) != before {
				t.Fatal("late foreground callback survived lifecycle boundary")
			}
			if boundary == "clear" || boundary == "switch" || boundary == "demo" {
				if a.previousOverview != nil {
					t.Fatal("history survived invalidation")
				}
			}
			if boundary == "stop" || boundary == "clear" {
				drainCollection(t, queue, func() bool { return !a.collectionBusy })
			}
			if boundary == "switch" {
				drainCollection(t, queue, func() bool { return !a.switchApplying })
			}
			if boundary == "demo" {
				drainCollection(t, queue, func() bool { return !a.loading })
			}
			a.Close()
		})
	}
}

func TestActivationFailureThrottlesAttemptsAndRecovers(t *testing.T) {
	a := testApp()
	queue := make(chan func(), 4)
	a.Publish = func(fn func()) { queue <- fn }
	calls := make(chan struct{}, 4)
	payload := "CANARY"
	reader, _ := NewReader("/tmp/kae", func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		calls <- struct{}{}
		return runner.ReadResult{Stdout: []byte(payload)}, nil
	})
	a.ConfigureOverview(reader)
	a.StartOverview()
	drainCollection(t, queue, func() bool { return !a.loading })
	waitSignal(t, calls, "missing initial attempt")
	a.Now = func() time.Time { return testNow.Add(29 * time.Second) }
	a.ActivateOverview()
	select {
	case <-calls:
		t.Fatal("failed attempt not throttled")
	default:
	}
	payload = accountJSON
	a.Now = func() time.Time { return testNow.Add(30 * time.Second) }
	a.ActivateOverview()
	drainCollection(t, queue, func() bool { return !a.loading })
	waitSignal(t, calls, "failure never recovered")
	if a.failed || !a.live || len(a.Accounts) != 4 {
		t.Fatal("activation retry did not recover")
	}
	a.Close()
}

type refreshableFakeWatch struct {
	*fakeWatch
	refreshes int
}

func (p *refreshableFakeWatch) RequestRefresh() bool {
	p.refreshes++
	return true
}

func TestLocalOverviewRefreshUsesTheRunningWatch(t *testing.T) {
	a := testApp()
	queue := make(chan func(), 8)
	a.Publish = func(fn func()) { queue <- fn }
	listing := func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("local refresh launched a separate account listing")
		return runner.ReadResult{}, errRead
	}
	reader, err := NewReader("/tmp/kae", listing)
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	p := &refreshableFakeWatch{fakeWatch: newFakeWatch()}
	collector, err := NewLocalCollector("/tmp/kae", func(string) (runner.WatchProcess, error) {
		return p, nil
	}, listing)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ConfigureCollection(collector, CollectionPreferences{filepath.Join(t.TempDir(), "prefs.json")}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)

	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Phase = "complete"
	snapshot.ObservedAt = testNow
	snapshot.SelectionState = "known"
	snapshot.Isolated = &[]isolatedSelection{}
	snapshot.Selection = &[]globalSelection{{Tool: "claude", Mode: "shared", Account: "main"}}
	local := withCLIDeadlines(&Reading{
		Source: "local", Observation: &Observation{Delivery: "local_file", TimeBasis: "unknown"}, ObservedAt: testNow.Add(-time.Minute),
		Windows: []Window{
			{ID: "five_hour", Minutes: 300, Used: 42, ResetsAt: testNow.Add(time.Hour)},
			{ID: "seven_day", Minutes: 10080, Used: 15, ResetsAt: testNow.Add(24 * time.Hour)},
		},
	}, testNow)
	active, inactive := true, false
	snapshot.Accounts = []quotaAccount{
		{Tool: "claude", Name: "main", Active: &active, State: "unavailable", Forecasts: []Forecast{}, Usage: local},
		{Tool: "claude", Name: "side", Active: &inactive, State: "unavailable", Forecasts: []Forecast{}, Usage: local},
	}
	deliver := func() {
		t.Helper()
		raw, err := json.Marshal(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		p.lines <- raw
		receiveUpdate(t, queue)()
	}

	a.StartOverview()
	deliver()
	if a.collectionState != "collecting" || a.overviewNeedsRead(testNow) {
		t.Fatalf("want a running watch with current readings, got %s", a.collectionState)
	}
	a.OpenOverview()
	a.OpenOverview()
	a.ActivateOverview()
	if p.refreshes != 1 || !a.loading {
		t.Fatal("overlapping foreground refreshes did not coalesce into one request to the owned watch")
	}

	active, inactive = false, true
	(*snapshot.Selection)[0].Account = "side"
	snapshot.Accounts[1].Usage = nil
	deliver()
	main, side := a.Accounts[0], a.Accounts[1]
	if a.loading || main.Active || !side.Active || side.Usage != nil || main.Usage == nil || main.Usage.Windows[0].Used != 42 {
		t.Fatalf("refresh moved the old reading: main=%+v side=%+v", main, side)
	}

	a.refresh(true)
	if p.refreshes != 2 || !a.loading {
		t.Fatal("manual refresh did not request a current watch snapshot")
	}
	local.ObservedAt = testNow
	local.Windows[0].Used = 55
	snapshot.Accounts[0].Usage = nil
	snapshot.Accounts[1].Usage = local
	deliver()
	main, side = a.Accounts[0], a.Accounts[1]
	if a.loading || main.Usage != nil || side.Usage == nil || side.Usage.Windows[0].Used != 55 {
		t.Fatalf("refresh missed newly available usage: main=%+v side=%+v", main, side)
	}

	a.RefreshMenuBarQuota()
	if p.refreshes != 2 {
		t.Fatal("tray requested an unmarked refresh from an external CLI")
	}
	snapshot.RefreshProjection = true
	deliver()
	snapshot.RefreshProjection = false
	a.RefreshMenuBarQuota()
	if p.refreshes != 3 || a.loading {
		t.Fatal("tray did not request the marked watch without starting a foreground read")
	}
	a.Switcher, err = NewSwitcher("/tmp/kae", func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		raw := strings.Replace(switchToolJSON("claude", true, false), `"account":"side"`, `"account":"main"`, 1)
		return runner.ReadResult{Stdout: []byte(raw)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !a.startQuickSwitch("claude/main") {
		t.Fatal("could not start a switch during the tray read")
	}
	receiveUpdate(t, queue)()
	plan := a.switchPlan
	if plan == nil || !plan.Confirmed {
		t.Fatal("tray read blocked the switch preview")
	}
	deliver()
	if a.switchPlan != plan {
		t.Fatal("scheduled snapshot invalidated a matching switch preview")
	}
	snapshot.RefreshProjection = true
	deliver()
	if a.loading || a.switchPlan != plan {
		t.Fatal("requested snapshot invalidated a matching switch preview or started a foreground read")
	}

	snapshot.Accounts[0].Usage = local
	deliver()
	if a.overviewNeedsRead(testNow) {
		t.Fatal("expected both accounts to have current readings before hiding")
	}
	a.HideOverview()
	a.ActivateOverview()
	a.RestoreHiddenOverview()
	a.OpenOverview()
	if p.refreshes != 4 || !a.loading || a.switchPlan != plan {
		t.Fatal("restoring through focus should request one check and keep the existing switch preview")
	}
	local.Windows[0].Used = 57
	deliver()
	if a.loading || a.switchPlan != plan || a.Accounts[1].Usage.Windows[0].Used != 57 {
		t.Fatal("restoring missed the updated usage or discarded a matching switch preview")
	}
}

func TestCachedOverviewRestoreRevalidatesSwitchPreview(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("reopening must not rerun the switch command")
		return runner.ReadResult{}, errRead
	})
	t.Cleanup(a.Close)
	updates := make(chan func(), 1)
	a.Publish = func(fn func()) { updates <- fn }
	const accountInventory = `{"schema_version":1,"accounts":[{"tool":"codex","account":"main"},{"tool":"codex","account":"side"}],"global_selection":[{"tool":"codex","mode":"shared","account":%q}]}`
	selected := "main"
	reader, err := NewReader(a.Switcher.binary, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{Stdout: fmt.Appendf(nil, accountInventory, selected)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	a.overviewStarted = true
	a.collectionState = "stopped"
	setFixtureSwitchSelection(a.Accounts, "codex", "main", switchShared)
	target := switchTarget{Tool: "codex", Account: "side"}
	plan := &switchOutcome{Target: target, Confirmed: true, Preview: true}
	a.quickSwitchTarget, a.switchPlan = &target, plan
	a.HideOverview()
	a.RestoreHiddenOverview()
	a.ActivateOverview()
	if !a.loading || a.replacingOverview() || a.switchPlan != plan {
		t.Fatal("restoring should recheck in the background without discarding the preview")
	}
	receiveUpdate(t, updates)()
	if a.switchPlan != plan || a.loading {
		t.Fatal("unchanged cached selection did not preserve its preview")
	}
	selected = "side"
	a.OpenOverview()
	receiveUpdate(t, updates)()
	if a.switchPlan != nil || !a.quickSwitchReviewStale {
		t.Fatal("changed cached selection did not invalidate and explain its preview")
	}
}

func TestMarkedQuotaProjectionDoesNotCheckRenewal(t *testing.T) {
	a := testApp()
	reader, err := NewReader("/tmp/kae", func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("quota projection started a separate reader")
		return runner.ReadResult{}, errRead
	})
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	a.Publish = func(func()) {}
	a.ConfigureAutomaticRenewal(func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errRead
	})
	a.renewalPresented = true
	if !a.automaticRenewalAvailable() {
		t.Fatal("fixture must have a configured renewal reader")
	}
	a.applyQuota(quotaSnapshot{Phase: "complete", RefreshProjection: true})
	if !a.renewalReadAt.IsZero() || a.automaticRenewal.request != nil || a.claudeRenewal.request != nil {
		t.Fatal("requested quota snapshot started renewal status reads")
	}
}

func TestWatchOverviewRefreshKeepsForecastUntilOriginalDeadline(t *testing.T) {
	a := testApp()
	queue := make(chan func(), 4)
	a.Publish = func(fn func()) { queue <- fn }
	listing := func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("manual refresh launched a separate account listing")
		return runner.ReadResult{}, errRead
	}
	watch := &refreshableFakeWatch{fakeWatch: newFakeWatch()}
	collector, err := NewCollector("/tmp/kae", func(string) (runner.WatchProcess, error) {
		return watch, nil
	}, listing)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ConfigureCollection(collector, CollectionPreferences{filepath.Join(t.TempDir(), "prefs.json")}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)

	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Phase = "complete"
	responseAt := snapshot.Accounts[0].Usage.Observation.At
	seconds := int64(60)
	snapshot.Accounts[0].Forecasts[0].SecondsToLimit = &seconds
	initial := responseAt.Add(40 * time.Second)
	view := newOverviewClockTester(a, initial)
	a.StartOverview()
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	watch.lines <- raw
	receiveUpdate(t, queue)()
	view.Frame()
	row := a.Accounts[0]
	estimate := a.numericForecast(row, row.Usage.Windows[0], initial)
	hasEstimate := func() bool {
		return strings.Contains(accountDisclosure(t, a.Japanese, view, "claude / main").Description, estimate)
	}
	if estimate == "" || !hasEstimate() {
		t.Fatal("fixture omitted the forecast from the account description")
	}
	a.refresh(true)
	view.Frame()
	if watch.refreshes != 1 || !a.loading || !hasEstimate() || a.readingStale(row, initial) ||
		!strings.Contains(a.quotaRowUpdate(row, initial).text(testSeparator(a.Japanese)), a.text("quotaRowRefreshing")) {
		t.Fatal("a read-only refresh hid the current forecast or lost its update status")
	}
	if _, ok := view.AccessByRole(ui.RoleStatus, a.text("loadingWatchRefresh")); !ok || view.HasText(a.text("loading")) {
		t.Fatal("watch refresh status mislabeled held readings")
	}
	view.Advance(20 * time.Second)
	if hasEstimate() || !a.loading {
		t.Fatal("the pending read extended the forecast deadline")
	}
	if got := a.forecastUnavailableReason(row, row.Usage.Windows[0], a.Now()); got != a.text("forecastEstimateElapsed") {
		t.Fatalf("pending watch refresh mislabeled the expired estimate: %s", got)
	}
	a.failWatchRefresh()
	view.Frame()
	if a.watchRefreshPending || a.loading || !a.failed || !a.readingStale(row, a.Now()) {
		t.Fatal("failed refresh treated held readings as current")
	}
}
