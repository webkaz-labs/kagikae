//go:build !darwin

package claude

// Only macOS records were observed (docs/ADAPTERS.md § Verified Upstream
// Versions); elsewhere the registry reads as unsupported.
const registryPIDDomain = ""

var processStart processStartFunc
