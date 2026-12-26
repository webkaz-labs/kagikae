package overview

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"maps"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const (
	pinApplied       = "applied"
	pinRefused       = "refused"
	pinIndeterminate = "indeterminate"
)

// pinApplyOutcome is what a guarded re-bind reported. Busy marks a refusal over a lock:
// another kae holds the project or, for claude, another kae or an open conversation
// holds the account.
type pinApplyOutcome struct {
	State   string
	Busy    bool
	Warning bool
}

func (s *Switcher) applyPin(ctx context.Context, target pinPreviewTarget, plan pinPreview) pinApplyOutcome {
	result := pinApplyOutcome{State: pinIndeterminate}
	if !target.eligible() || !pinReviewDigest.MatchString(plan.ReviewDigest) || ctx.Err() != nil {
		return result
	}
	raw, ok := s.runGuardedPin(ctx, target.directory, "pin", "--json", "--expect-plan", plan.ReviewDigest, target.tool, target.account)
	result.Warning = raw.Warning
	if ok {
		result.State, result.Busy = decodePinApply(raw, target, plan)
	}
	return result
}

// runGuardedPin runs one guarded kae pin apply in dir without a deadline of
// its own. ok is false when the run failed, was canceled or printed more than
// a report.
func (s *Switcher) runGuardedPin(ctx context.Context, dir string, args ...string) (raw runner.ReadResult, ok bool) {
	raw, err := s.run(ctx, runner.ReadRequest{Binary: s.binary, Dir: dir, Args: args})
	return raw, err == nil && ctx.Err() == nil && len(raw.Stdout) <= 1<<20
}

// jsonStringIs reports whether value is the JSON string expected.
func jsonStringIs(value jsontext.Value, expected string) bool {
	var decoded string
	return json.Unmarshal(value, &decoded) == nil && decoded == expected
}

// guardedPinFailure reads a guarded apply that did not apply: a failing exit,
// ok false, a request scope that matches or was never established, a known
// error code with a message, and none of absent (the members only an applied
// report has). failed is false for any other report; code is the error code.
func guardedPinFailure(exit int, ok, scopeMatches, scopeOmitted bool, errorCode, message jsontext.Value, absent ...jsontext.Value) (code string, failed bool) {
	if exit <= 0 || ok || !scopeMatches && !scopeOmitted {
		return "", false
	}
	for _, value := range absent {
		if value != nil {
			return "", false
		}
	}
	var text string
	if json.Unmarshal(errorCode, &code) != nil || switchErrorCode(code) == "" || json.Unmarshal(message, &text) != nil || text == "" {
		return "", false
	}
	return code, true
}

func decodePinApply(raw runner.ReadResult, target pinPreviewTarget, plan pinPreview) (state string, busy bool) {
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
		return pinIndeterminate, false
	}
	matchingScope := jsonStringIs(report.Directory, target.directory) && jsonStringIs(report.Tool, target.tool) &&
		jsonStringIs(report.Account, target.account) && jsonStringIs(report.Mode, target.mode)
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
			return pinApplied, false
		}
	}
	// A refusal can arrive before the CLI has established any request scope.
	scopeOmitted := report.Directory == nil && report.Tool == nil && report.Account == nil && report.Mode == nil
	if code, failed := guardedPinFailure(raw.ExitCode, *report.OK, matchingScope, scopeOmitted, report.ErrorCode, report.Message, report.Binding); failed &&
		report.Outcome == pinRefused {
		return pinRefused, code == "lock_busy"
	}
	return pinIndeterminate, false
}
