package overview

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"maps"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

const (
	pinApplied       = "applied"
	pinRefused       = "refused"
	pinIndeterminate = "indeterminate"
)

type pinApplyOutcome struct {
	State   string
	Warning bool
}

func (s *Switcher) applyPin(ctx context.Context, target pinPreviewTarget, plan pinPreview) pinApplyOutcome {
	result := pinApplyOutcome{State: pinIndeterminate}
	if !target.eligible() || !pinReviewDigest.MatchString(plan.ReviewDigest) || ctx.Err() != nil {
		return result
	}
	raw, err := s.run(ctx, runner.ReadRequest{
		Binary: s.binary,
		Dir:    target.directory,
		Args:   []string{"pin", "--json", "--expect-plan", plan.ReviewDigest, target.tool, target.account},
	})
	result.Warning = raw.Warning
	if err == nil && ctx.Err() == nil && len(raw.Stdout) <= 1<<20 {
		result.State = decodePinApply(raw, target, plan)
	}
	return result
}

func decodePinApply(raw runner.ReadResult, target pinPreviewTarget, plan pinPreview) string {
	var report struct {
		Schema    int            `json:"schema_version"`
		OK        *bool          `json:"ok"`
		Outcome   string         `json:"outcome"`
		Directory jsontext.Value `json:"directory"`
		Tool      jsontext.Value `json:"tool"`
		Account   jsontext.Value `json:"account"`
		Mode      jsontext.Value `json:"mode"`
		Binding   jsontext.Value `json:"binding"`
		ErrorCode jsontext.Value `json:"error_code"`
		Message   jsontext.Value `json:"message"`
	}
	if json.Unmarshal(raw.Stdout, &report, json.RejectUnknownMembers(true)) != nil || report.Schema != 1 || report.OK == nil {
		return pinIndeterminate
	}
	matches := func(value jsontext.Value, expected string) bool {
		var decoded string
		return json.Unmarshal(value, &decoded) == nil && decoded == expected
	}
	matchingScope := matches(report.Directory, target.directory) && matches(report.Tool, target.tool) &&
		matches(report.Account, target.account) && matches(report.Mode, target.mode)
	if report.Outcome == pinApplied && raw.ExitCode == 0 && *report.OK && matchingScope &&
		report.ErrorCode == nil && report.Message == nil {
		var binding struct {
			Profile  *string           `json:"profile"`
			Mode     string            `json:"mode"`
			Accounts map[string]string `json:"accounts"`
		}
		if json.Unmarshal(report.Binding, &binding, json.RejectUnknownMembers(true)) == nil &&
			binding.Profile != nil && *binding.Profile == plan.AfterProfile &&
			binding.Mode == target.mode && binding.Accounts[target.tool] == target.account &&
			maps.Equal(binding.Accounts, plan.AfterAccounts) {
			return pinApplied
		}
	}
	// A refusal can arrive before the CLI has established any request scope.
	scopeOmitted := report.Directory == nil && report.Tool == nil && report.Account == nil && report.Mode == nil
	if report.Outcome == pinRefused && raw.ExitCode > 0 && !*report.OK && report.Binding == nil &&
		(matchingScope || scopeOmitted) {
		var code, message string
		if json.Unmarshal(report.ErrorCode, &code) == nil && switchErrorCode(code) != "" &&
			json.Unmarshal(report.Message, &message) == nil && message != "" {
			return pinRefused
		}
	}
	return pinIndeterminate
}
