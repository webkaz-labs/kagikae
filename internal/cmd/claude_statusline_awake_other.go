//go:build !darwin

package cmd

import "time"

// platformAwakeSince is unknown off macOS, where the automatic Claude job does
// not run.
func platformAwakeSince() time.Time { return time.Time{} }
