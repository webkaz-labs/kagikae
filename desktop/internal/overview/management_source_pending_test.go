package overview

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func TestConnectedManagementDoesNotFallBackToDemoBeforeFirstReading(t *testing.T) {
	for _, failed := range []bool{false, true} {
		name := "pending"
		if failed {
			name = "failed"
		}
		t.Run(name, func(t *testing.T) {
			calls := 0
			reader, err := NewReader("/fixture/kae", func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				calls++
				return runner.ReadResult{}, errors.New("fixture unavailable")
			})
			if err != nil {
				t.Fatal(err)
			}
			a := testApp()
			a.Reader = reader
			published := make(chan func(), 1)
			a.Publish = func(fn func()) { published <- fn }
			a.ConfigureOverview(reader)
			a.DemoSource = func(context.Context) ([]Account, error) { return demo(testNow), nil }
			if failed {
				a.refresh(true)
				receiveUpdate(t, published)()
			}
			if !a.managementIsCLI() || !a.cliIntent || a.live {
				t.Fatal("connected source was not retained before a successful reading")
			}

			a.setManagementSection(managementSettings)
			tt := ui.NewTester(a.ManagementView, 450, 650)
			if !a.managementLoading || !tt.HasText(a.text("readingManagement")) {
				t.Fatal("App settings did not automatically load CLI locations")
			}
			receiveUpdate(t, published)()
			tt.Frame()
			if !tt.HasText(a.text("unavailable")) {
				t.Fatal("App settings did not show the failed CLI location read")
			}
			if err := tt.Click(a.text("refreshManagement")); err != nil {
				t.Fatal(err)
			}
			if !tt.HasText(a.text("readingManagement")) || !tt.HasText(a.text("unavailable")) {
				t.Fatal("explicit retry did not keep the prior result during the next read")
			}
			receiveUpdate(t, published)()
			tt.Frame()
			for _, section := range []string{"managementSessions", "managementProject", "managementSettings"} {
				openManagementTab(t, tt, a, section)
				for _, fixture := range []string{"~/code/side-project", "~/.config/kagikae/config.toml", "~/.claude/projects/-code-side-project"} {
					if tt.HasText(fixture) {
						t.Fatalf("synthetic management data appeared in connected %s view: %s", section, fixture)
					}
				}
			}
			if !tt.HasText(a.text("liveCompact")) || !tt.HasText(a.text("projectPlacesNeedDirectory")) || a.managementLoading {
				t.Fatal("connected management did not show its source and pending project selection", tt.Texts())
			}
			wantCalls := 4
			if failed {
				wantCalls++
			}
			if calls != wantCalls {
				t.Fatalf("management navigation invoked an extra CLI read: %d", calls)
			}

			a.refresh(false)
			receiveUpdate(t, published)()
			tt.Frame()
			if a.managementIsCLI() || a.cliIntent || !tt.HasText(a.text("managementDemo")) || len(a.Accounts) == 0 {
				t.Fatal("explicit demo selection did not restore labelled synthetic management", tt.Texts())
			}
		})
	}
}

func TestPendingConnectedSettingsShowCLIAsOverviewSource(t *testing.T) {
	reader, err := NewReader(filepath.Join(t.TempDir(), "kae"), func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		if req.Args[1] == "account" {
			t.Error("opening settings read the overview accounts")
		}
		return runner.ReadResult{}, errRead
	})
	if err != nil {
		t.Fatal(err)
	}
	a := testApp()
	a.ConfigureOverview(reader)
	tt := ui.NewTester(a.ManagementView, 450, 650)
	openManagementTab(t, tt, a, "managementSettings")
	if !tt.HasText(a.text("overviewSource")) || !tt.HasText(a.text("liveCompact")) || tt.HasText(a.text("demoCompact")) {
		t.Fatal("management settings contradicted the pending CLI overview source", tt.Texts())
	}
}

func TestManagementProjectUsesSelectedToolAfterOpeningApp(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "side-project")
	a := testApp()
	a.live, a.selected, a.Project = true, "claude/main", project
	a.Manage = func() {}
	updates := make(chan func(), 1)
	a.Publish = func(fn func()) { updates <- fn }
	var locationDir string
	reader, err := NewReader(filepath.Join(root, "kae"), func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		if slices.Equal(req.Args, []string{"ls", "claude", "--places-only", "--json"}) {
			locationDir = req.Dir
		}
		return runner.ReadResult{}, errRead
	})
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	t.Cleanup(a.Close)
	a.ManagementTool = "claude" // the places tool chosen earlier
	a.requestAppSettings()
	tt := ui.NewTester(a.ManagementView, 820, 650)
	if a.ManagementAccount != a.selected || a.managementTool() != "claude" {
		t.Fatal("opening Settings did not inherit the selected overview account or kept the chosen tool")
	}
	receiveUpdate(t, updates)()
	tt.Frame()
	if locationDir != project {
		t.Fatalf("Tool places used %q, want selected project %q", locationDir, project)
	}
	a.requestManagement(managementProject)
	tt.Frame()
	if a.ManagementAccount != a.selected || a.managementTool() != "claude" || a.managementLoading {
		t.Fatal("opening Project after Settings did not keep the account, tool and same-scope reading")
	}
}

func TestManagementActivationRetriesEachTabAndKeepsPriorMetadata(t *testing.T) {
	for _, tc := range []struct {
		section managementSection
		name    string
		group   string
	}{
		{managementSettings, "settings", "kae"},
		{managementProject, "project", "pin"},
		{managementSettings, "places", "claude"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			a := testApp()
			a.live = true
			a.ManagementAccount = "claude/main"
			a.Project = filepath.Join(root, "side-project")
			a.managementSection = tc.section
			now := testNow
			a.Now = func() time.Time { return now }
			updates := make(chan func(), 1)
			a.Publish = func(fn func()) { updates <- fn }
			failing := true
			var calls []string
			reader, err := NewReader(filepath.Join(root, "kae"), func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				group := req.Args[1]
				calls = append(calls, group)
				want := []string{"ls", group, "--json"}
				dir := root
				if group == "claude" {
					want = []string{"ls", "claude", "--places-only", "--json"}
					dir = a.Project
				}
				if !slices.Equal(req.Args, want) || req.Dir != dir {
					t.Errorf("management request = %+v, want %v in %s", req, want, dir)
				}
				if failing {
					return runner.ReadResult{}, errRead
				}
				raw := map[string]string{"pin": pinJSON, "kae": kaeJSON, "claude": claudePlacesJSON}[group]
				return runner.ReadResult{Stdout: []byte(fixtureJSON(raw, root))}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			a.ConfigureOverview(reader)
			t.Cleanup(a.Close)
			view := ui.NewTester(a.ManagementView, 820, 650)
			complete := func() {
				t.Helper()
				receiveUpdate(t, updates)()
				view.Frame()
				// Settings and Project both read the selected directory's tool places.
				want := []string{"pin", "kae", "claude"}
				if !slices.Equal(calls, want) {
					t.Fatalf("read groups = %v, want %v", calls, want)
				}
				calls = nil
			}
			reading := func() *managementResult {
				if tc.section == managementSettings {
					return a.appManagementReading()
				}
				return a.management
			}
			state := func(result *managementResult) (string, time.Time) {
				switch tc.group {
				case "pin":
					return result.PinsState, result.retainedPinsAt
				case "kae":
					return result.KaeState, result.retainedKaeAt
				default:
					return result.PlacesState, result.retainedPlacesAt
				}
			}
			complete()
			first := reading()
			if got, _ := state(first); got != "unavailable" {
				t.Fatalf("failed first read state = %q", got)
			}
			a.ActivateManagement()
			view.Frame()
			if a.managementLoading {
				t.Fatal("immediate re-entry bypassed throttling")
			}

			failing = false
			now = now.Add(managementRevalidationInterval)
			a.ActivateManagement()
			view.Frame()
			if !a.managementLoading || reading() != first {
				t.Fatal("same-scope activation after initial failure did not retry in place")
			}
			a.ActivateManagement()
			view.Frame()
			complete()
			if got, _ := state(reading()); got != "available" {
				t.Fatalf("retry state = %q", got)
			}

			before := reading()
			failing = true
			now = now.Add(time.Second)
			view.Key(ui.Cmd, ui.KeyR)
			if !a.managementLoading || reading() != before {
				t.Fatal("Cmd+R did not keep the same tab's previous metadata pending")
			}
			complete()
			if got, retainedAt := state(reading()); got != "unavailable" || retainedAt != before.ObservedAt {
				t.Fatalf("failed refresh showed %q at %v, want unavailable with observation %v", got, retainedAt, before.ObservedAt)
			}
			switch tc.group {
			case "pin":
				if !reflect.DeepEqual(reading().Pins, before.Pins) {
					t.Fatal("failed refresh erased previous bindings")
				}
			case "kae":
				if !reflect.DeepEqual(reading().Kae, before.Kae) {
					t.Fatal("failed refresh erased previous locations")
				}
			case "claude":
				if !reflect.DeepEqual(reading().Places, before.Places) {
					t.Fatal("failed refresh erased previous tool places")
				}
			}
		})
	}
}
