package claude

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// minimumClaudeRelease is the oldest Claude Code release whose renewal,
// browser login and managed-store quota behaviour kae verified in confined
// trials (docs/ADAPTERS.md § Verified Upstream Versions). Later releases are
// accepted without a trial; kae doctor warns about them (TrialRelease).
var minimumClaudeRelease = [...]uint64{2, 1, 339}

// TrialRelease is minimumClaudeRelease as Claude Code prints it: the release
// those paths were last trialed on.
func TrialRelease() string {
	return fmt.Sprintf("%d.%d.%d", minimumClaudeRelease[0], minimumClaudeRelease[1], minimumClaudeRelease[2])
}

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
