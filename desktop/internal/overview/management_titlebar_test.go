package overview

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestManagementHeaderCentredOnWindowControls pins the header's vertical
// centre to the centre of the native window controls, which sit in the
// title-bar band of bar.Height (ui.TitleBar): the back control and the
// heading share that centre line.
func TestManagementHeaderCentredOnWindowControls(t *testing.T) {
	for _, bar := range []ui.TitleBar{
		{Height: 52, Left: 79, Bottom: 33}, // macOS hiddenInset with TrafficLightPosition
		{Height: 40, Left: 80, Bottom: 26},
		{Height: 32, Right: 138, Bottom: 32},
	} {
		a, _ := managementNavigationFixture(t)
		a.setManagementSection(managementAccount)
		a.ReturnOverview = func() {}
		tt := ui.NewTesterWith(a.ManagementView, 820, 650, ui.TesterOptions{})
		tt.SetTitleBar(bar)
		back, ok := tt.AccessByRole(ui.RoleButton, a.text("managementOverview"))
		heading, headingOK := tt.AccessByRole(ui.RoleHeading, a.managementHeading(true))
		if !ok || !headingOK {
			t.Fatal("missing header controls", bar, tt.Texts())
		}
		want := float64(bar.Height) / 2
		for name, b := range map[string]struct{ Y, H float32 }{"back": {back.Bounds.Y, back.Bounds.H}, "heading": {heading.Bounds.Y, heading.Bounds.H}} {
			got := float64(b.Y) + float64(b.H)/2
			if math.Abs(got-want) > 1 {
				t.Errorf("%s centre %.1f, want %.1f (bar %+v, bounds %+v)", name, got, want, bar, b)
			}
		}
	}
}
