//go:build !darwin

package claude

// testProcess has no managed-store processes to act as off darwin.
func testProcess() (int, bool) { return 0, false }
