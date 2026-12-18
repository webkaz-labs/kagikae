package overview

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestManagementHeaderCentredOnWindowControls pins the back control and the
// heading to the centre of the native window controls: Height/2 of the
// title-bar band that macOS reports with the traffic lights placed by
// newManagementWindow (desktop/tray.go).
func TestManagementHeaderCentredOnWindowControls(t *testing.T) {
	bar := ui.TitleBar{Height: 52, Left: 79, Bottom: 33}
	a, _ := managementNavigationFixture(t)
	a.setManagementSection(managementAccount)
	a.ReturnOverview = func() {}
	tt := ui.NewTesterWith(a.ManagementView, 820, 650, ui.TesterOptions{})
	tt.SetTitleBar(bar)
	back, ok := tt.AccessByRole(ui.RoleButton, a.text("managementOverview"))
	heading, headingOK := tt.AccessByRole(ui.RoleHeading, a.managementHeading(true))
	if !ok || !headingOK {
		t.Fatal("missing header controls", tt.Texts())
	}
	want := float64(bar.Height) / 2
	for name, b := range map[string]struct{ Y, H float32 }{"back": {back.Bounds.Y, back.Bounds.H}, "heading": {heading.Bounds.Y, heading.Bounds.H}} {
		if got := float64(b.Y) + float64(b.H)/2; math.Abs(got-want) > 1 {
			t.Errorf("%s centre %.1f, want %.1f", name, got, want)
		}
	}
}
