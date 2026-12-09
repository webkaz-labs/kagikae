package main

import (
	"slices"
	"testing"

	"github.com/egoist/mygo"
)

type recordedFlyout struct {
	visible bool
	calls   []string
}

func (f *recordedFlyout) IsVisible() bool { return f.visible }

func (f *recordedFlyout) SetAnchor(anchor mygo.Rectangle) {
	if anchor != (mygo.Rectangle{}) {
		f.calls = append(f.calls, "SetAnchor(non-zero)")
		return
	}
	f.calls = append(f.calls, "SetAnchor")
}

func (f *recordedFlyout) Show() {
	f.calls = append(f.calls, "Show")
	f.visible = true
}

func TestShowTrayFlyoutPlacesHiddenFlyoutBeforeShowing(t *testing.T) {
	for _, tc := range []struct {
		name    string
		visible bool
		want    []string
	}{
		{name: "hidden reopen", visible: false, want: []string{"SetAnchor", "Show"}},
		{name: "already visible", visible: true, want: []string{"Show"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &recordedFlyout{visible: tc.visible}
			showTrayFlyout(f)
			if !slices.Equal(f.calls, tc.want) {
				t.Fatalf("calls = %v, want %v", f.calls, tc.want)
			}
		})
	}
}
