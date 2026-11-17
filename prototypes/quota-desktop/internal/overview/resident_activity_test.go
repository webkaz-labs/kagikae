package overview

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func TestResidentActivityExplicitEntryAndReturn(t *testing.T) {
	for _, ja := range []bool{false, true} {
		for _, dark := range []bool{false, true} {
			a := New(ja)
			opened, closed := 0, 0
			a.OpenActivity = func() { opened++ }
			a.CloseActivity = func() { closed++ }
			tt := ui.NewTesterWith(a.View, 360, 650, ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{TextScale: 1.5}})
			if opened != 0 {
				t.Fatal("render opened source")
			}
			if err := tt.Click(a.text("activityAction")); err != nil {
				t.Fatal(err)
			}
			if opened != 1 {
				t.Fatal("explicit action did not open")
			}
			selected, filter, scroll := a.selected, a.filter, a.listScroll
			a.RestoreActivityFocus()
			tt.Frame()
			if !tt.Focused(a.text("activityAction")) || a.selected != selected || a.filter != filter || a.listScroll != scroll {
				t.Fatal("return lost overview context")
			}
			a.switchApplying = true
			a.requestActivity()
			if opened != 1 {
				t.Fatal("opened during apply")
			}
			a.Close()
			if closed != 1 {
				t.Fatal("quit did not dispose activity")
			}
		}
	}
}

func TestResidentActivityDrainsBeforeApply(t *testing.T) {
	drained := make(chan struct{})
	switched := make(chan bool, 1)
	queue := make(chan func(), 1)
	a := switchApp(t, func(_ context.Context, _ runner.ReadRequest) (runner.ReadResult, error) {
		select {
		case <-drained:
			switched <- true
		default:
			switched <- false
		}
		return runner.ReadResult{Stdout: []byte(switchJSON(false, false))}, nil
	})
	a.Publish = func(fn func()) { queue <- fn }
	opened := 0
	a.OpenActivity = func() { opened++ }
	a.CloseActivity = func() {
		a.requestActivity()
		close(drained)
	}
	target, ok := a.switchTarget()
	if !ok {
		t.Fatal("missing switch target")
	}
	a.switchPlan = &switchOutcome{Target: target, Confirmed: true, Preview: true}
	a.applySwitch()
	if !<-switched {
		t.Fatal("switch started before activity drained")
	}
	if opened != 0 {
		t.Fatal("activity opened inside Apply boundary")
	}
	receiveUpdate(t, queue)()
}

func TestResidentActivityEscapeReturnsAfterDetails(t *testing.T) {
	a := NewCurrentActivityPreview(false)
	returns := 0
	a.ReturnOverview = func() { returns++ }
	a.selected = &activitySelection{}
	tt := ui.NewTester(a.View, 360, 650)
	tt.Key(0, ui.KeyEscape)
	if a.selected != nil || returns != 0 {
		t.Fatal("detail Escape skipped back")
	}
	tt.Key(0, ui.KeyEscape)
	if returns != 1 {
		t.Fatal("context Escape did not return")
	}
}

func TestResidentActivityRequiresNativeEntry(t *testing.T) {
	a := New(false)
	if a.ActivityEnabled() {
		t.Fatal("offline app offered a no-op activity entry")
	}
	a.OpenActivity = func() {}
	if !a.ActivityEnabled() {
		t.Fatal("native entry unavailable")
	}
}
