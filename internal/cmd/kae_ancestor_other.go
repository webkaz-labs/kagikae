//go:build !darwin

package cmd

// The Claude session registry is read on macOS only, so no session asks.
func startedUnderKae(int) bool { return false }
