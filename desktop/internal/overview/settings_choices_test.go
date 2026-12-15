package overview

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func TestOverviewSourceIsALabelledChoice(t *testing.T) {
	a, calls := managementNavigationFixture(t)
	a.Manage = func() {}
	a.ReturnOverview = func() {}
	a.Japanese = true
	a.cliIntent = true
	a.requestAppSettings()
	tt := ui.NewTester(a.ManagementView, 450, 650)
	cli, hasCLI := tt.AccessByRole(ui.RoleButton, "CLI の記録")
	demo, hasDemo := tt.AccessByRole(ui.RoleButton, "架空のデモ")
	if !hasCLI || !hasDemo || cli.Current != ui.CurrentItem || demo.Current != ui.CurrentNone {
		t.Fatalf("the source must be two named buttons with the CLI selected: %+v %+v", cli, demo)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "架空のデモに切替"); ok {
		t.Fatal("the demo return action shows while the CLI is the source")
	}
	// Neither an arrow key nor pressing the selected source switches it: a switch discards readings.
	for i := 0; i < 40 && !tt.Focused("CLI の記録"); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused("CLI の記録") {
		t.Fatal("source choice not reachable by Tab")
	}
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyEnter)
	if !a.cliIntent {
		t.Fatal("an arrow key or pressing the selected source switched it")
	}
	if calls.Load() != 0 {
		t.Fatal("showing the choice issued a CLI request")
	}
	if err := tt.Click("架空のデモ"); err != nil {
		t.Fatal(err)
	}
	if a.cliIntent {
		t.Fatal("pressing the demo button did not switch to the demo")
	}
}

func TestDemoOverviewWithACLIManagementReadingCanReturnToTheDemo(t *testing.T) {
	a, _ := managementNavigationFixture(t)
	a.Manage = func() {}
	a.ReturnOverview = func() {}
	a.Japanese = true
	a.cliIntent, a.live, a.managementCLI = false, false, true
	a.requestAppSettings()
	tt := ui.NewTester(a.ManagementView, 450, 650)
	if demo, ok := tt.AccessByRole(ui.RoleButton, "架空のデモ"); !ok || demo.Current != ui.CurrentItem {
		t.Fatal("the demo should be the selected source", demo)
	}
	if err := tt.Click("架空のデモに切替"); err != nil {
		t.Fatal("no labelled way back to the demo while management holds a CLI reading:", err)
	}
	if a.managementCLI {
		t.Fatal("the demo return did not clear the management CLI reading")
	}
}

func TestMenuBarQuotaChoicesSayWhatTheyShow(t *testing.T) {
	for _, tc := range []struct {
		language string
		japanese bool
		helps    []string
	}{
		{"en", false, []string{
			"Shows only the logo, with no gauge.",
			"Shows the quota of the chosen tool's current global account.",
			"Shows the quota of one chosen account; a global switch does not change it.",
		}},
		{"ja", true, []string{
			"ロゴだけを表示します。利用枠のゲージは出しません。",
			"選んだツールで、現在グローバルに使っているアカウントの利用枠を表示します。",
			"選んだ 1 つのアカウントの利用枠を表示します。グローバルの切替では変わりません。",
		}},
	} {
		for _, size := range []struct {
			width int
			scale float32
		}{{820, 1}, {360, 1}, {450, 1.5}} {
			t.Run(fmt.Sprint(tc.japanese, size.width, size.scale), func(t *testing.T) {
				a, _ := managementNavigationFixture(t)
				a.Manage = func() {}
				a.ReturnOverview = func() {}
				a.Japanese = tc.japanese
				a.ConfigureMenuBarQuota(MenuBarQuotaPreferences{Path: filepath.Join(t.TempDir(), "menu-bar.json")})
				a.requestAppSettings()
				tt := ui.NewTesterWith(a.ManagementView, size.width, 900, ui.TesterOptions{Preferences: ui.Preferences{TextScale: size.scale}})
				for _, help := range tc.helps {
					if !tt.HasText(help) {
						t.Fatalf("the choices omit %q", help)
					}
				}
				name := fmt.Sprintf("settings-%s-%d-%.1f", tc.language, size.width, size.scale)
				writeTestPNG(t, os.Getenv("KAE_SETTINGS_CHOICES_RENDER_DIR"), name, tt.Image())
			})
		}
	}
}

func TestFailedCLIReadCanBeRetriedFromTheSourceChoice(t *testing.T) {
	for _, tc := range []struct {
		japanese bool
		retry    string
		cli      string
	}{{false, "Read CLI", "CLI reading"}, {true, "CLI から取得", "CLI の記録"}} {
		t.Run(fmt.Sprint(tc.japanese), func(t *testing.T) {
			a := testApp()
			a.Japanese = tc.japanese
			queue := make(chan func(), 16)
			a.Publish = func(fn func()) { queue <- fn }
			calls := 0
			reader, _ := NewReader("/tmp/kae", func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				calls++
				return runner.ReadResult{}, errors.New("read failed")
			})
			a.ConfigureOverview(reader)
			a.StartOverview()
			drainCollection(t, queue, func() bool { return !a.loading })
			if calls != 1 || !a.failed || a.live || !a.cliIntent {
				t.Fatalf("the first read should fail with the CLI still chosen: calls=%d failed=%v", calls, a.failed)
			}
			a.Manage = func() {}
			a.ReturnOverview = func() {}
			a.requestAppSettings()
			tt := ui.NewTester(a.ManagementView, 450, 650)
			if cli, ok := tt.AccessByRole(ui.RoleButton, tc.cli); !ok || cli.Current != ui.CurrentItem {
				t.Fatal("the CLI choice should stay selected after a failed read")
			}
			drainCollection(t, queue, func() bool { return !a.loading })
			before := calls
			if err := tt.Click(tc.retry); err != nil {
				t.Fatal("no labelled retry beside the source choice:", err)
			}
			drainCollection(t, queue, func() bool { return !a.loading })
			if calls <= before {
				t.Fatalf("retry did not read again: calls before=%d after=%d", before, calls)
			}
		})
	}
}
