package overview

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func TestDirectWaitingDetailReturnsToVisibleSession(t *testing.T) {
	a := sessionApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errRead
	})
	defer a.Close()
	a.Japanese = true
	a.Manage = func() {}
	truncated := false
	a.sessions = &sessionReport{
		ObservedAt: a.Now(), State: "available", Truncated: &truncated,
		Sessions: []sessionRow{
			{ThreadID: "thread-main", Status: "active", ActiveFlags: []string{"waiting_on_approval", "waiting_on_user_input"}},
			{ThreadID: "thread-side", Status: "active", ActiveFlags: []string{"waiting_on_approval", "waiting_on_user_input"}},
			{ThreadID: "thread-alt", Status: "active", ActiveFlags: []string{"waiting_on_user_input"}},
		},
	}
	a.openSessionWaitRow("thread-alt", a.sessions, a.sessionGeneration)
	tt := ui.NewTesterWith(a.ManagementView, 560, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
	if a.sessionDetail.threadID != "thread-alt" || !tt.Focused(a.text("sessionDetailBack")) {
		t.Fatal("did not open the exact detail")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	target := a.text("sessionCWDUnknown") + " / thread-alt"
	row, ok := tt.AccessByRole(ui.RoleButton, target)
	t.Logf("return focus=%t row=%+v scroll=%.1f", tt.Focused(target), row.Bounds, a.managementScroll.Y)
	if !ok || !tt.Focused(target) || row.Offscreen || row.Bounds.Y < 0 || row.Bounds.Y+row.Bounds.H > 501 {
		t.Fatal("return focused a row outside the viewport")
	}
}
