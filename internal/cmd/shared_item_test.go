package cmd

import "testing"

// The rule both shared-config launches and the resume preview decide by.
func TestSharedItemReadTarget(t *testing.T) {
	for _, tc := range []struct {
		name   string
		denied bool
		source sharedSource
		dest   sharedDest
		want   sharedTarget
	}{
		{"linked source", false, sharedSourceAvailable, sharedDestLink, sharedTargetShared},
		{"source to link", false, sharedSourceAvailable, sharedDestMissing, sharedTargetShared},
		{"local copy", false, sharedSourceAvailable, sharedDestLocal, sharedTargetAccount},
		{"local copy of a denied item", true, sharedSourceAvailable, sharedDestLocal, sharedTargetAccount},
		{"local copy of a missing source", false, sharedSourceMissing, sharedDestLocal, sharedTargetAccount},
		{"denied link", true, sharedSourceAvailable, sharedDestLink, sharedTargetNone},
		{"denied without an entry", true, sharedSourceAvailable, sharedDestMissing, sharedTargetNone},
		{"link to a missing source", false, sharedSourceMissing, sharedDestLink, sharedTargetNone},
		{"private source", false, sharedSourcePrivate, sharedDestMissing, sharedTargetNone},
		{"link to a private source", false, sharedSourcePrivate, sharedDestLink, sharedTargetNone},
	} {
		if got := sharedItemReadTarget(tc.denied, tc.source, tc.dest); got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
		}
	}
}
