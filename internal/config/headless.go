package config

import (
	"slices"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

func (t Tool) validHeadless(tool string) bool {
	if t.HeadlessResume == "" && len(t.HeadlessPairs) == 0 && t.HeadlessThread == "" {
		return true
	}
	if tool != constants.ToolClaude && tool != constants.ToolCodex {
		return false
	}
	for _, pair := range t.HeadlessPairs {
		from, to, ok := strings.Cut(pair, ">")
		if !ok || !ValidFileName(from) || !ValidFileName(to) || from == to {
			return false
		}
	}
	switch t.HeadlessResume {
	case "", "same":
		return true
	case "explicit":
		return len(t.HeadlessPairs) == 1 && t.HeadlessThread != ""
	case "allowed":
		return len(t.HeadlessPairs) > 0 && t.HeadlessThread == ""
	default:
		return false
	}
}

// AllowsHeadless uses the recorded creator. The UUID has already passed run's validation.
func (t Tool) AllowsHeadless(from, to, id string) bool {
	if !ValidFileName(from) || !ValidFileName(to) || id == "" {
		return false
	}
	if from == to {
		return true
	}
	return slices.Contains(t.HeadlessPairs, from+">"+to) &&
		(t.HeadlessResume == "allowed" && t.HeadlessThread == "" || t.HeadlessResume == "explicit" && len(t.HeadlessPairs) == 1 && t.HeadlessThread == id)
}
