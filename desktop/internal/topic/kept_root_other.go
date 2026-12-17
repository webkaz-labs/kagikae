//go:build !darwin && !linux

package topic

// Ownership of a directory cannot be checked here, so nothing is swept.
func sweepStaleRoots(string, string) {}
