package overview

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func TestManagementCollectionFeedbackSurvivesDeleteConfirmation(t *testing.T) {
	for _, outcome := range []string{"cleared", "clearFailed", "save-warning"} {
		t.Run(outcome, func(t *testing.T) {
			a := testApp()
			a.management = &managementResult{PinsState: "available", KaeState: "available", ObservedAt: a.Now()}
			a.ReturnOverview = func() { t.Error("history confirmation returned to the overview") }
			queue := make(chan func(), 16)
			a.Publish = func(fn func()) { queue <- fn }
			a.Reader, _ = NewReader("/tmp/kae", func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("opening management or settings repeated an existing CLI inventory read")
				return runner.ReadResult{}, errRead
			})
			p := &delayedWatch{fakeWatch: newFakeWatch(), exited: make(chan struct{})}
			started := make(chan struct{})
			clearCalls := 0
			c, _ := NewCollector("/tmp/kae", func(string) (runner.WatchProcess, error) {
				close(started)
				return p, nil
			}, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				clearCalls++
				select {
				case <-p.exited:
				default:
					t.Error("history clear ran before owned child exit")
				}
				if !reflect.DeepEqual(req.Args, []string{"quota", "clear", "--yes", "--json"}) {
					t.Error(req.Args)
				}
				if outcome == "clearFailed" {
					return runner.ReadResult{}, fmt.Errorf("CANARY private diagnostic")
				}
				return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"ok":true}`)}, nil
			})
			if err := a.ConfigureCollection(c, CollectionPreferences{filepath.Join(t.TempDir(), "collection.json")}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				select {
				case <-p.exited:
				default:
					close(p.exited)
				}
				a.Close()
			})
			a.StartCollection()
			waitSignal(t, started, "fake watch did not start")
			if outcome == "save-warning" {
				if err := os.Mkdir(a.collectionPrefs.Path, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			tt := ui.NewTester(a.ManagementView, 560, 500)
			openManagementTab(t, tt, a, "managementSettings")
			if err := tt.Click(a.text("collectionDetails")); err != nil {
				t.Fatal(err)
			}
			for _, cancelKey := range []ui.Key{ui.KeyEscape, ui.KeyEnter} {
				if err := tt.Click(a.text("collectionClear")); err != nil {
					t.Fatal(err)
				}
				if !tt.Focused(a.text("cancelSettings")) || !a.confirmClearHistory {
					t.Fatal("clear did not require confirmation with Cancel focused")
				}
				tt.Key(0, cancelKey)
				if a.confirmClearHistory || clearCalls != 0 || a.collectionBusy || !a.collectionEnabled {
					t.Fatal("canceling history deletion changed collection")
				}
				tt.KeyRepeat(0, ui.KeyEnter)
				if a.confirmClearHistory || clearCalls != 0 || a.collectionBusy || !a.collectionEnabled {
					t.Fatal("holding Enter after cancellation reopened the dialog or changed collection")
				}
			}
			if err := tt.Click(a.text("collectionClear")); err != nil {
				t.Fatal(err)
			}
			writeTestPNG(t, os.Getenv("KAE_INLINE_SETTINGS_RENDER_DIR"), "confirm-"+outcome, tt.Image())
			if err := tt.Click(a.text("deleteHistory")); err != nil {
				t.Fatal(err)
			}
			waitSignal(t, p.stopped, "clear did not request owned watch stop")
			if _, ok := tt.AccessByRole(ui.RoleStatus, a.text("collection_clearing")); !ok || clearCalls != 0 {
				t.Fatal("confirmation dismissal hid in-progress collection operation or cleared before exit")
			}
			close(p.exited)
			drainCollection(t, queue, func() bool { return !a.collectionBusy })
			tt.Frame()
			role := ui.RoleStatus
			wantState := outcome
			if outcome == "save-warning" {
				wantState = "cleared"
			}
			if outcome != "cleared" {
				role = ui.RoleAlert
			}
			if _, ok := tt.AccessByRole(role, a.collectionStatus()); !ok || a.collectionState != wantState || a.collectionWarning != (outcome == "save-warning") || clearCalls != 1 || a.collectionEnabled || strings.Contains(strings.Join(tt.Texts(), "\n"), "CANARY") {
				t.Fatal("terminal collection feedback missing, unsafe or resumed collection", tt.Texts())
			}
		})
	}
}

func TestManagementRoutineReadAndOptionalEvidenceHaveSeparateScopes(t *testing.T) {
	var commands []string
	a := sessionApp(t, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		commands = append(commands, strings.Join(req.Args, " "))
		raw := pinJSON
		if req.Args[1] == "kae" {
			raw = kaeJSON
		}
		return runner.ReadResult{Stdout: []byte(fixtureJSON(raw, filepath.Dir(req.Binary)))}, nil
	})
	updates := make(chan func(), 2)
	a.Publish = func(fn func()) { updates <- fn }
	truncated := false
	a.sessions = &sessionReport{ObservedAt: testNow, State: "available", Truncated: &truncated}
	for i := range 32 {
		a.sessions.Sessions = append(a.sessions.Sessions, sessionRow{ThreadID: fmt.Sprintf("thread-%d", i), Status: "idle"})
	}
	tt := ui.NewTester(a.ManagementView, 820, 650)
	status, reading := tt.AccessByRole(ui.RoleStatus, a.text("readingManagement"))
	read, hasRead := tt.AccessByRole(ui.RoleButton, a.text("refreshProject"))
	if !reading || status.Bounds.H > 1 || !hasRead || !read.Disabled || !strings.Contains(read.Description, a.text("readingManagement")) ||
		tt.HasText(a.text("switchTitle")) || hasPanelHeading(tt, a.text("sessionsTitle")) {
		t.Fatalf("automatic read status=%t refresh=%+v texts=%v", reading, read, tt.Texts())
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	openManagementTab(t, tt, a, "managementAccount")
	if !tt.HasText(a.text("switchTitle")) || tt.HasText(a.text("system")) {
		t.Fatal("account switch is missing or app settings leak into account scope")
	}
	openManagementTab(t, tt, a, "managementSessions")
	_, readPresent := tt.Access(a.text("refreshProject"))
	_, settingsPresent := tt.Access(a.text("system"))
	if !tt.HasText(a.sessionActionsLabel()) || readPresent || settingsPresent {
		t.Fatal("session connection is missing or other controls leak into tool scope")
	}
	openManagementTab(t, tt, a, "managementSettings")
	if !tt.HasText(a.text("settingsLocation")) || tt.HasText(a.text("switchTitle")) || hasPanelHeading(tt, a.text("sessionsTitle")) {
		t.Fatal("app locations are missing or share space with optional operation evidence")
	}
	if !reflect.DeepEqual(commands, []string{"ls pin --json", "ls kae --json"}) || !tt.HasText("Choose an absolute directory in Project to see tool locations.") {
		t.Fatal("blank-project reading did not preserve independent inventories and explain skipped places", commands, tt.Texts())
	}
}

// hasPanelHeading reports a panel headed title; the navigation's labels can
// share the words.
func hasPanelHeading(tt *ui.Tester, title string) bool {
	for _, node := range tt.AccessAll() {
		if node.Role == ui.RoleHeading && node.Level == 2 && node.Name == title {
			return true
		}
	}
	return false
}

func TestManagementCollectionStatusViews(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, dark := range []bool{false, true} {
			for _, scale := range []float32{1, 1.5} {
				name := fmt.Sprintf("management-ja%v-dark%v-scale%.1f", japanese, dark, scale)
				t.Run(name, func(t *testing.T) {
					a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
						t.Error("render/navigation invoked CLI")
						return runner.ReadResult{}, errRead
					})
					a.Japanese = japanese
					a.Collector = &Collector{}
					a.collectionState, a.collectionWarning = "clearFailed", true
					tt := ui.NewTesterWith(a.ManagementView, 560, 500, ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{TextScale: scale}})
					status, ok := tt.AccessByRole(ui.RoleAlert, a.collectionStatus())
					if !ok || status.Offscreen || status.Bounds.X < 0 || status.Bounds.X+status.Bounds.W > 560 || status.Bounds.Y+status.Bounds.H > 500 {
						t.Fatal("persistent status or warning outside minimum management window", status)
					}
					for _, label := range []string{a.text("project"), a.text("refreshProject"), a.text("managementSettings")} {
						control, ok := tt.Access(label)
						if !ok || control.Bounds.X < 0 || control.Bounds.X+control.Bounds.W > 560 {
							t.Fatal("routine control overflows minimum management width", label, control)
						}
					}
					writeTestPNG(t, os.Getenv("KAE_OTHER_OPS_RENDER_DIR"), name+"-top", tt.Image())
					tt.Scroll(300, 450, 0, 1200)
					after, ok := tt.AccessByRole(ui.RoleAlert, a.collectionStatus())
					if !ok || after.Bounds != status.Bounds || after.Offscreen {
						t.Fatal("scroll moved collection feedback out of management header")
					}
					writeTestPNG(t, os.Getenv("KAE_OTHER_OPS_RENDER_DIR"), name+"-scrolled", tt.Image())
				})
			}
		}
	}
}

func TestManagementOperationAvailableAcrossTabs(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("operation navigation invoked the CLI")
		return runner.ReadResult{}, errRead
	})
	a.ManagementTool = "claude"
	a.Manage = func() {}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.managementCancel, a.managementLoading = cancel, true
	generation := a.managementGeneration
	a.switchApplying = true
	a.switchRunningTarget = switchTarget{Tool: "codex", Account: "side"}
	overview := ui.NewTester(a.View, 450, 500)
	if err := overview.Click(a.text("settingsAction")); err != nil {
		t.Fatal(err)
	}
	if a.ManagementTool != "claude" || a.managementSection != managementSettings {
		t.Fatal("opening app settings discarded management context")
	}
	chooseOverviewCommand(t, overview, a, a.text("managementProject"))
	if a.managementSection != managementProject || a.ManagementTool != "claude" || !a.managementLoading || a.managementGeneration != generation || ctx.Err() != nil {
		t.Fatal("opening Project changed the selected tool or cancelled the existing read")
	}
	tt := ui.NewTester(a.ManagementView, 560, 500)
	if a.CanQuit() {
		t.Fatal("app settings navigation changed the active execution")
	}
	if err := tt.Click(a.text("switchApplying")); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("codex / side") || !tt.HasText("Global / shared") {
		t.Fatal("operation link lost the running target")
	}
	openManagementTab(t, tt, a, "managementProject")
	a.ShowManagementOperation()
	tt.Frame()
	status, ok := tt.AccessByRole(ui.RoleStatus, a.text("switchApplying"))
	if !ok || status.Offscreen || !tt.HasText("codex / side") || !tt.HasText("Global / shared") {
		t.Fatal("opening management for blocked Quit hid the running operation")
	}
}

func TestCollectionForecastHelp(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		a := testApp()
		a.Japanese, a.live, a.collectionEnabled = true, true, enabled
		a.Collector = &Collector{}
		a.collectionState = "stopped"
		action := "collectionStart"
		if enabled {
			a.collectionState, action = "collecting", "collectionStop"
		}
		a.setManagementSection(managementSettings)
		tt := ui.NewTesterWith(a.ManagementView, 360, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5, HighContrast: true}})
		label, limit, policy := a.text("collectionDetails"), a.text("conditionalPace"), a.text("collectionPolicy")
		help, ok := tt.AccessByRole(ui.RoleDisclosure, label)
		if !ok || !help.Focusable || help.Expanded || help.Description != limit || tt.HasText(limit) ||
			!tt.HasText(a.collectionStatus()) || tt.HasText(policy) || !tt.HasText(a.text(action)) || tt.HasText(a.text("collectionClear")) {
			t.Fatal("collection controls or forecast limit missing", help)
		}
		for i := 0; i < 24 && !help.Focused; i++ {
			tt.Key(0, ui.KeyTab)
			help, _ = tt.AccessByRole(ui.RoleDisclosure, label)
		}
		if !help.Focused {
			t.Fatal("help unreachable by keyboard")
		}
		tt.Key(0, ui.KeySpace)
		help, _ = tt.AccessByRole(ui.RoleDisclosure, label)
		if !help.Expanded || !tt.HasText(limit) || !tt.HasText(policy) || !tt.HasText(a.text("collectionClear")) {
			t.Fatal("collection policy or forecast limit missing on activation", help)
		}
		tt.Key(0, ui.KeyTab)
		if !tt.Focused(a.text("collectionClear")) {
			t.Fatal("Tab did not enter the expanded collection details")
		}
		tt.Key(0, ui.KeyEscape)
		help, _ = tt.AccessByRole(ui.RoleDisclosure, label)
		if help.Expanded || !help.Focused || tt.HasText(limit) || tt.HasText(policy) || a.collectionEnabled != enabled || a.collectionBusy || a.confirmClearHistory {
			t.Fatal("dismissal lost focus or changed collection", help)
		}
	}
}
