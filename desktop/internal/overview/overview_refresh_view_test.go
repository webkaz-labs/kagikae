package overview

import (
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestOverviewRefreshStatusKeepsLayout(t *testing.T) {
	app := testApp()
	app.Japanese = true
	view := ui.NewTesterWith(app.View, 450, 620, ui.TesterOptions{
		Dark: true, Preferences: ui.Preferences{ReduceMotion: true},
	})
	label := app.text("refresh")
	button, ok := view.AccessByRole(ui.RoleButton, label)
	if !ok {
		t.Fatal("missing refresh button")
	}
	list, ok := view.AccessByRole(ui.RoleList, app.text("accounts"))
	if !ok {
		t.Fatal("missing account list")
	}
	for _, state := range []struct {
		key     string
		role    ui.Role
		loading bool
		failed  bool
	}{
		{key: "loading", role: ui.RoleStatus, loading: true},
		{key: "failure", role: ui.RoleAlert, failed: true},
	} {
		app.loading, app.failed = state.loading, state.failed
		view.Frame()
		got, ok := view.AccessByRole(ui.RoleButton, label)
		if !ok || got.Bounds != button.Bounds {
			t.Fatalf("%s changed the refresh button: %+v", state.key, got)
		}
		target, ok := view.AccessByRole(ui.RoleList, app.text("accounts"))
		if !ok || target.Bounds != list.Bounds {
			t.Fatalf("%s shifted the list: %v -> %v", state.key, list.Bounds, target.Bounds)
		}
		status := app.text(state.key)
		if _, found := view.AccessByRole(state.role, status); !found || got.Description != status+"\n"+button.Description {
			t.Fatalf("%s should precede one copy of the refresh help: %q", state.key, got.Description)
		}
		writeTestPNG(t, os.Getenv("KAE_REFRESH_RENDER_DIR"), "refresh-"+state.key, view.Image())
		view.Move(got.Bounds.X+got.Bounds.W/2, got.Bounds.Y+got.Bounds.H/2)
		view.Advance(time.Second)
		if !view.HasText(status) {
			t.Fatalf("%s reason is missing on hover", state.key)
		}
		view.Move(0, 0)
	}
}
