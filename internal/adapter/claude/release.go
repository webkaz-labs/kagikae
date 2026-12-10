package claude

import (
	"slices"
	"strconv"
	"strings"
)

// minimumClaudeRelease is the oldest Claude Code release whose renewal,
// browser login and managed-store quota behaviour kae verified in confined
// trials (docs/ADAPTERS.md § Verified Upstream Versions). Later releases are
// accepted without a trial. upstream_version stays silent on patch releases,
// so a later 2.1.x release has no drift signal besides VerifiedOn's age.
var minimumClaudeRelease = [...]uint64{2, 1, 339}

// supportsClaudeRelease reports whether release, a bare major.minor.patch, is
// minimumClaudeRelease or later.
func supportsClaudeRelease(release string) bool {
	parts := strings.Split(release, ".")
	var version [len(minimumClaudeRelease)]uint64
	if len(parts) != len(version) {
		return false
	}
	for i, part := range parts {
		number, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return false
		}
		version[i] = number
	}
	return slices.Compare(version[:], minimumClaudeRelease[:]) >= 0
}

// claudeVersionRelease returns the release of a `claude --version` line.
func claudeVersionRelease(output string) (string, bool) {
	return strings.CutSuffix(strings.TrimSpace(output), " (Claude Code)")
}
