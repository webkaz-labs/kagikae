package overview

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"regexp"
	"strings"
	"time"
)

type pinPreview struct {
	BeforeProfile string
	AfterProfile  string
	AfterAccounts map[string]string
	CompanionEnv  []string
	ReviewDigest  string
	Warning       bool
}

type pinPreviewTarget struct {
	directory, tool, account, beforeAccount, mode, beforeProfile string
}

var (
	pinCompanionEnvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	pinReviewDigest     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func pinAccountName(name string) bool {
	return len(name) <= 64 && safeName.MatchString(name) && name != "." && name != ".."
}

func pinModeBindsTool(mode, tool string) bool {
	if tool == "claude" {
		return mode == "shared" || mode == "isolated" || mode == "tree"
	}
	return tool == "codex" && (mode == "shared" || mode == "isolated")
}

func (target pinPreviewTarget) eligible() bool {
	return absolutePath(target.directory) && pinModeBindsTool(target.mode, target.tool) &&
		pinAccountName(target.account) && !strings.HasPrefix(target.account, "-") && pinAccountName(target.beforeAccount)
}

func (r *Reader) previewPin(ctx context.Context, target pinPreviewTarget, beforeAccounts map[string]string) (pinPreview, error) {
	if !target.eligible() || beforeAccounts[target.tool] != target.beforeAccount {
		return pinPreview{}, errRead
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	result, err := r.read(ctx, target.directory, "pin", "--dry-run", "--json", target.tool, target.account)
	if err != nil {
		return pinPreview{}, errRead
	}
	preview, err := decodePinPreview(result.Stdout, target, beforeAccounts)
	if err != nil {
		return pinPreview{}, errRead
	}
	preview.Warning = result.Warning
	return preview, nil
}

func decodePinPreview(raw []byte, target pinPreviewTarget, beforeAccounts map[string]string) (pinPreview, error) {
	var report struct {
		Schema        int               `json:"schema_version"`
		OK            bool              `json:"ok"`
		DryRun        bool              `json:"dry_run"`
		Directory     string            `json:"directory"`
		Tool          string            `json:"tool"`
		Account       string            `json:"account"`
		BeforeAccount string            `json:"before_account"`
		Mode          string            `json:"mode"`
		BeforeProfile *string           `json:"before_profile"`
		AfterProfile  *string           `json:"after_profile"`
		AfterAccounts map[string]string `json:"after_accounts"`
		CompanionEnv  []string          `json:"companion_env"`
		ReviewDigest  jsontext.Value    `json:"review_digest"`
	}
	if json.Unmarshal(raw, &report, json.RejectUnknownMembers(true)) != nil ||
		report.Schema != 1 || !report.OK || !report.DryRun ||
		report.Directory != target.directory || report.Tool != target.tool || report.Account != target.account ||
		report.BeforeAccount != target.beforeAccount || report.Mode != target.mode ||
		report.BeforeProfile == nil || *report.BeforeProfile != target.beforeProfile || report.AfterProfile == nil ||
		len(report.AfterAccounts) != len(beforeAccounts) || report.CompanionEnv == nil {
		return pinPreview{}, errRead
	}
	var digest string
	if report.ReviewDigest != nil {
		if json.Unmarshal(report.ReviewDigest, &digest) != nil || !pinReviewDigest.MatchString(digest) {
			return pinPreview{}, errRead
		}
	}
	for _, name := range []string{*report.BeforeProfile, *report.AfterProfile} {
		if name != "" && (len(name) > 64 || !safeName.MatchString(name)) {
			return pinPreview{}, errRead
		}
	}
	for tool, before := range beforeAccounts {
		if tool == target.tool {
			before = target.account
		}
		if !pinModeBindsTool(target.mode, tool) || !pinAccountName(before) || report.AfterAccounts[tool] != before {
			return pinPreview{}, errRead
		}
	}
	if *report.AfterProfile == "" && len(report.CompanionEnv) > 0 {
		return pinPreview{}, errRead
	}
	envNames := make(map[string]bool, len(report.CompanionEnv))
	for _, name := range report.CompanionEnv {
		if !pinCompanionEnvName.MatchString(name) || envNames[name] {
			return pinPreview{}, errRead
		}
		envNames[name] = true
	}
	return pinPreview{
		BeforeProfile: *report.BeforeProfile, AfterProfile: *report.AfterProfile,
		AfterAccounts: report.AfterAccounts, CompanionEnv: report.CompanionEnv, ReviewDigest: digest,
	}, nil
}
