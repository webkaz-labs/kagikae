package main

import (
	"testing"

	"github.com/egoist/mygo"
)

// TestManagementWindowOptionsPlaceTrafficLights pins the placement that makes
// the title-bar band 52pt, so the header row centres on the window controls.
func TestManagementWindowOptionsPlaceTrafficLights(t *testing.T) {
	tr := func(en, _ string) string { return en }
	for _, tc := range []struct {
		goos string
		want *mygo.Point
	}{
		{"darwin", &mygo.Point{X: 19, Y: 19}},
		{"linux", nil},
		{"windows", nil},
	} {
		opts := managementWindowOptions(tc.goos, nil, tr, true, mygo.VibrancyNone)
		got := opts.TrafficLightPosition
		if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
			t.Errorf("%s: TrafficLightPosition = %v, want %v", tc.goos, got, tc.want)
		}
		if hidden := opts.TitleBarStyle == mygo.TitleBarHiddenInset; hidden != (tc.goos == "darwin") {
			t.Errorf("%s: hidden inset title bar = %v", tc.goos, hidden)
		}
	}
}
