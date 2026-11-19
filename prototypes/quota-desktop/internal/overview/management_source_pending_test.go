package overview

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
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
			published := make(chan struct{}, 1)
			a.Publish = func(fn func()) {
				fn()
				published <- struct{}{}
			}
			a.ConfigureOverview(reader)
			a.DemoSource = func(context.Context) ([]Account, error) { return demo(testNow), nil }
			if failed {
				a.refresh(true)
				select {
				case <-published:
				case <-time.After(2 * time.Second):
					t.Fatal("failed CLI read did not publish its result")
				}
			}
			if !a.managementIsCLI() || !a.cliIntent || a.live {
				t.Fatal("connected source was not retained before a successful reading")
			}

			tt := ui.NewTester(a.ManagementView, 450, 650)
			for _, section := range []string{"managementApp", "managementProject", "managementTool"} {
				openManagementTab(t, tt, a, section)
				for _, fixture := range []string{"~/code/side-project", "~/.config/kagikae/config.toml", "~/.claude/projects/-code-side-project"} {
					if tt.HasText(fixture) {
						t.Fatalf("synthetic management data appeared in connected %s view: %s", section, fixture)
					}
				}
			}
			if !tt.HasText(a.text("liveCompact")) || !tt.HasText(a.text("readManagement")) {
				t.Fatal("connected management did not show its source and explicit read state", tt.Texts())
			}
			wantCalls := 0
			if failed {
				wantCalls = 1
			}
			if calls != wantCalls {
				t.Fatalf("management navigation invoked an extra CLI read: %d", calls)
			}

			a.refresh(false)
			select {
			case <-published:
			case <-time.After(2 * time.Second):
				t.Fatal("explicit demo read did not publish its result")
			}
			tt.Frame()
			if a.managementIsCLI() || a.cliIntent || !tt.HasText(a.text("managementDemo")) || len(a.Accounts) == 0 {
				t.Fatal("explicit demo selection did not restore labelled synthetic management", tt.Texts())
			}
		})
	}
}

func TestPendingConnectedSettingsShowCLIAsOverviewSource(t *testing.T) {
	reader, err := NewReader(filepath.Join(t.TempDir(), "kae"), func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Fatal("opening settings should not run CLI")
		return runner.ReadResult{}, errRead
	})
	if err != nil {
		t.Fatal(err)
	}
	a := testApp()
	a.ConfigureOverview(reader)
	tt := ui.NewTester(a.ManagementView, 450, 650)
	openManagementTab(t, tt, a, "managementApp")
	if !tt.HasText(a.text("overviewSource")) || !tt.HasText(a.text("liveCompact")) || tt.HasText(a.text("demoCompact")) {
		t.Fatal("management settings contradicted the pending CLI overview source", tt.Texts())
	}
}
