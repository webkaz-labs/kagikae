package overview

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// The Project page binds a folder that has no binding of its own through
// kae pin --dry-run --json -s|-i <profile> and its guarded apply,
// kae pin --json --expect-plan <digest> -s|-i <profile>. docs/CLI.md
// § kae pin and mise init Semantics owns what they do; this file reads their
// reports (pin_create_preview_report and pin_create_apply_report in
// internal/reportschema/kae-1.json) and takes any other shape for a failure.

// pinCreateRequest is one first binding the page asks about: the folder the
// CLI runs in, the profile and the mode.
type pinCreateRequest struct{ directory, profile, mode string }

func (r pinCreateRequest) eligible() bool {
	return absolutePath(r.directory) && validProfileName(r.profile) && (r.mode == "shared" || r.mode == "isolated")
}

// modeFlag passes the mode explicitly to both the preview and the apply, so
// the two always name the same one.
func (r pinCreateRequest) modeFlag() string {
	if r.mode == "isolated" {
		return "-i"
	}
	return "-s"
}

// The tool results and write kinds of a first binding preview.
const (
	pinCreateBind         = "bind"
	pinCreateNoSavedLogin = "no_saved_login"
	pinCreateNotSupported = "not_supported"
	pinCreateKeptAbove    = "kept_above"
)

var pinCreateWriteKinds = []string{"record", "store", "credential_store", "companion_config", "fragment", "store_link"}

// pinCreatePlace is what applies to a tool: the binding of directory with
// account, or the tool's usual home when directory is empty.
type pinCreatePlace struct{ directory, account string }

type pinCreateTool struct {
	tool, account, result, store string
	now, after                   pinCreatePlace
}

type pinCreateAbove struct {
	directory, profile, mode string
	accounts                 map[string]string
}

type pinCreateKept struct{ name, directory string }

type pinCreateWrite struct{ path, kind string }

// pinCreatePlan is a decoded first binding preview. directory is the folder
// as the CLI records it, which can spell the requested one differently.
type pinCreatePlan struct {
	directory, profile, mode string
	tools                    []pinCreateTool
	above                    *pinCreateAbove
	companionEnv             []string
	companionKept            []pinCreateKept
	writes                   []pinCreateWrite
	gitExclude, gitFile      string
	digest                   string
	warning                  bool
}

// The message keys of a check that gave no plan.
const (
	pinCreateNeedsNewerCLI     = "pinCreateNeedsNewerCLI"
	pinCreateProfileMissing    = "pinCreateProfileMissing"
	pinCreateCannotBind        = "pinCreateCannotBind"
	pinCreateCheckFailed       = "pinCreateCheckFailed"
	pinCreateRefusedChanged    = "pinCreateRefusedChanged"
	pinCreateRefusedBusy       = "pinCreateRefusedBusy"
	pinCreateRefusedClaudeBusy = "pinCreateRefusedClaudeBusy"
	pinCreateRefusedOther      = "pinCreateRefusedOther"
)

// previewPinCreate reads the plan of binding request's folder. problem is the
// message key of why there is none, or "".
func (r *Reader) previewPinCreate(ctx context.Context, request pinCreateRequest) (plan pinCreatePlan, problem string) {
	if !request.eligible() {
		return pinCreatePlan{}, pinCreateCheckFailed
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	result, err := r.read(ctx, request.directory, "pin", "--dry-run", "--json", request.modeFlag(), request.profile)
	if err != nil {
		if ctx.Err() != nil {
			return pinCreatePlan{}, pinCreateCheckFailed
		}
		return pinCreatePlan{}, pinCreatePreviewProblem(result.ExitCode)
	}
	plan, ok := decodePinCreatePreview(result.Stdout, request)
	if !ok {
		return pinCreatePlan{}, pinCreateCheckFailed
	}
	plan.warning = result.Warning
	return plan, ""
}

// pinCreatePreviewProblem reads the exit of a preview that gave no report: a
// CLI without the profile form of the preview answers with its usage error.
func pinCreatePreviewProblem(exit int) string {
	switch exit {
	case 64:
		return pinCreateNeedsNewerCLI
	case 7:
		return pinCreateProfileMissing
	case 10:
		return pinCreateCannotBind
	}
	return pinCreateCheckFailed
}

type pinCreateWirePlace struct {
	Source    string  `json:"source"`
	Directory *string `json:"directory"`
	Account   *string `json:"account"`
}

func (p pinCreateWirePlace) decode() (pinCreatePlace, bool) {
	switch p.Source {
	case "binding":
		if p.Directory == nil || p.Account == nil || !absolutePath(*p.Directory) || !pinAccountName(*p.Account) {
			return pinCreatePlace{}, false
		}
		return pinCreatePlace{directory: *p.Directory, account: *p.Account}, true
	case "home":
		return pinCreatePlace{}, p.Directory == nil && p.Account == nil
	}
	return pinCreatePlace{}, false
}

// decodePinCreatePreview accepts a schema-1 preview of request whose rows
// agree with what each result says about the tool.
func decodePinCreatePreview(raw []byte, request pinCreateRequest) (pinCreatePlan, bool) {
	var report struct {
		Schema    int    `json:"schema_version"`
		OK        bool   `json:"ok"`
		DryRun    bool   `json:"dry_run"`
		Directory string `json:"directory"`
		Profile   string `json:"profile"`
		Mode      string `json:"mode"`
		Tools     []struct {
			Tool    string             `json:"tool"`
			Account *string            `json:"account"`
			Result  string             `json:"result"`
			Store   *string            `json:"store"`
			Now     pinCreateWirePlace `json:"now"`
			After   pinCreateWirePlace `json:"after"`
		} `json:"tools"`
		Governing *struct {
			Directory string            `json:"directory"`
			Profile   *string           `json:"profile"`
			Mode      *string           `json:"mode"`
			Accounts  map[string]string `json:"accounts"`
		} `json:"governing_binding"`
		CompanionEnv  []string `json:"companion_env"`
		CompanionKept []struct {
			Name      string `json:"name"`
			Directory string `json:"directory"`
		} `json:"companion_env_kept"`
		Writes []struct {
			Path string `json:"path"`
			Kind string `json:"kind"`
		} `json:"writes"`
		GitExclude *struct {
			State string  `json:"state"`
			File  *string `json:"file"`
		} `json:"git_exclude"`
		ReviewDigest string `json:"review_digest"`
	}
	if json.Unmarshal(raw, &report, json.RejectUnknownMembers(true)) != nil || report.Schema != 1 || !report.OK || !report.DryRun ||
		!absolutePath(report.Directory) || report.Profile != request.profile || report.Mode != request.mode ||
		report.Tools == nil || report.CompanionEnv == nil || report.CompanionKept == nil || report.Writes == nil ||
		report.GitExclude == nil || !pinReviewDigest.MatchString(report.ReviewDigest) {
		return pinCreatePlan{}, false
	}
	if report.Directory != request.directory && !sameFolder(report.Directory, request.directory) {
		return pinCreatePlan{}, false
	}
	plan := pinCreatePlan{directory: report.Directory, profile: report.Profile, mode: report.Mode, digest: report.ReviewDigest}
	for _, row := range report.Tools {
		now, nowOK := row.Now.decode()
		after, afterOK := row.After.decode()
		tool := pinCreateTool{tool: row.Tool, result: row.Result, now: now, after: after}
		if !nowOK || !afterOK || !validProfileName(row.Tool) || slices.ContainsFunc(plan.tools, func(t pinCreateTool) bool { return t.tool == row.Tool }) {
			return pinCreatePlan{}, false
		}
		if row.Account != nil {
			tool.account = *row.Account
		}
		if row.Store != nil {
			tool.store = *row.Store
		}
		bound := pinCreatePlace{directory: report.Directory, account: tool.account}
		var valid bool
		switch row.Result {
		case pinCreateBind, pinCreateNoSavedLogin:
			valid = row.Account != nil && validProfileName(tool.account) && (tool.store == "new" || tool.store == "existing") && after == bound
		case pinCreateNotSupported:
			valid = row.Account != nil && validProfileName(tool.account) && row.Store == nil && after == now
		case pinCreateKeptAbove:
			valid = row.Account == nil && row.Store == nil && now.directory != "" && after == now
		}
		if !valid {
			return pinCreatePlan{}, false
		}
		plan.tools = append(plan.tools, tool)
	}
	if g := report.Governing; g != nil {
		above := &pinCreateAbove{directory: g.Directory, accounts: g.Accounts}
		if g.Profile != nil {
			above.profile = *g.Profile
		}
		if g.Mode != nil {
			above.mode = *g.Mode
		}
		if !absolutePath(g.Directory) || g.Profile == nil || above.profile != "" && !validProfileName(above.profile) ||
			g.Mode != nil && !slices.Contains([]string{"shared", "isolated", "tree"}, above.mode) || g.Accounts == nil {
			return pinCreatePlan{}, false
		}
		for tool, account := range g.Accounts {
			if !validProfileName(tool) || !pinAccountName(account) {
				return pinCreatePlan{}, false
			}
		}
		plan.above = above
	}
	for _, name := range report.CompanionEnv {
		if !pinCompanionEnvName.MatchString(name) || slices.Contains(plan.companionEnv, name) {
			return pinCreatePlan{}, false
		}
		plan.companionEnv = append(plan.companionEnv, name)
	}
	for _, kept := range report.CompanionKept {
		if !pinCompanionEnvName.MatchString(kept.Name) || !absolutePath(kept.Directory) {
			return pinCreatePlan{}, false
		}
		plan.companionKept = append(plan.companionKept, pinCreateKept{name: kept.Name, directory: kept.Directory})
	}
	for _, write := range report.Writes {
		if !absolutePath(write.Path) || !slices.Contains(pinCreateWriteKinds, write.Kind) {
			return pinCreatePlan{}, false
		}
		plan.writes = append(plan.writes, pinCreateWrite{path: write.Path, kind: write.Kind})
	}
	exclude := report.GitExclude
	switch {
	case exclude.State == "will_record" && exclude.File != nil && absolutePath(*exclude.File):
		plan.gitFile = *exclude.File
	case (exclude.State == "no_repository" || exclude.State == "unknown") && exclude.File == nil:
	default:
		return pinCreatePlan{}, false
	}
	plan.gitExclude = exclude.State
	return plan, true
}

// The outcomes of a guarded first binding.
const (
	pinCreateOutcomeApplied       = "applied"
	pinCreateOutcomeRefused       = "refused"
	pinCreateOutcomeNotBound      = "not_bound"
	pinCreateOutcomeIndeterminate = "indeterminate"
)

// pinCreateOutcome is what the guarded apply reported. reason is the message
// key of a refusal; gitExclude is the applied report's git_exclude.
type pinCreateOutcome struct {
	state, reason, gitExclude string
	warning                   bool
}

// applyPinCreate binds request's folder as plan reviewed it. It runs without
// a deadline, like the rebind's apply: a cut-off write would leave its result
// unknown.
func (s *Switcher) applyPinCreate(ctx context.Context, request pinCreateRequest, plan pinCreatePlan) pinCreateOutcome {
	outcome := pinCreateOutcome{state: pinCreateOutcomeIndeterminate}
	if !request.eligible() || plan.profile != request.profile || plan.mode != request.mode ||
		!pinReviewDigest.MatchString(plan.digest) || ctx.Err() != nil {
		return outcome
	}
	raw, ok := s.runGuardedPin(ctx, request.directory, "pin", "--json", "--expect-plan", plan.digest, request.modeFlag(), request.profile)
	outcome.warning = raw.Warning
	if ok {
		outcome.state, outcome.reason, outcome.gitExclude = decodePinCreateApply(raw, plan)
	}
	return outcome
}

// decodePinCreateApply reads a guarded first binding's report. Anything it
// cannot match to the plan is indeterminate.
func decodePinCreateApply(raw runner.ReadResult, plan pinCreatePlan) (state, reason, gitExclude string) {
	var report struct {
		Schema     int            `json:"schema_version"`
		OK         *bool          `json:"ok"`
		Outcome    string         `json:"outcome"`
		Directory  jsontext.Value `json:"directory"`
		Profile    jsontext.Value `json:"profile"`
		Mode       jsontext.Value `json:"mode"`
		ErrorCode  jsontext.Value `json:"error_code"`
		Message    jsontext.Value `json:"message"`
		Binding    jsontext.Value `json:"binding"`
		GitExclude jsontext.Value `json:"git_exclude"`
	}
	if json.Unmarshal(raw.Stdout, &report, json.RejectUnknownMembers(true)) != nil || report.Schema != 1 || report.OK == nil {
		return pinCreateOutcomeIndeterminate, "", ""
	}
	scope := jsonStringIs(report.Directory, plan.directory) && jsonStringIs(report.Profile, plan.profile) && jsonStringIs(report.Mode, plan.mode)
	if report.Outcome == pinCreateOutcomeApplied && raw.ExitCode == 0 && *report.OK && scope && report.ErrorCode == nil && report.Message == nil {
		var binding struct {
			Profile  string            `json:"profile"`
			Mode     string            `json:"mode"`
			Accounts map[string]string `json:"accounts"`
		}
		var exclude string
		if json.Unmarshal(report.Binding, &binding, json.RejectUnknownMembers(true)) == nil &&
			binding.Profile == plan.profile && binding.Mode == plan.mode && plan.bindsAccounts(binding.Accounts) &&
			json.Unmarshal(report.GitExclude, &exclude) == nil && slices.Contains([]string{"recorded", "not_recorded", "no_repository"}, exclude) {
			return pinCreateOutcomeApplied, "", exclude
		}
		return pinCreateOutcomeIndeterminate, "", ""
	}
	// A refusal can arrive before the CLI has established the request.
	omitted := report.Directory == nil && report.Profile == nil && report.Mode == nil
	code, failure := guardedPinFailure(raw.ExitCode, *report.OK, scope, omitted, report.ErrorCode, report.Message, report.Binding, report.GitExclude)
	switch {
	case failure && report.Outcome == pinCreateOutcomeRefused:
		return pinCreateOutcomeRefused, pinCreateRefusalReason(code, plan), ""
	case failure && report.Outcome == pinCreateOutcomeNotBound && scope:
		return pinCreateOutcomeNotBound, "", ""
	}
	return pinCreateOutcomeIndeterminate, "", ""
}

// bindsAccounts reports whether accounts binds every tool the plan binds to
// its account and names only valid accounts.
func (plan pinCreatePlan) bindsAccounts(accounts map[string]string) bool {
	if accounts == nil {
		return false
	}
	for tool, account := range accounts {
		if !validProfileName(tool) || !pinAccountName(account) {
			return false
		}
	}
	for _, tool := range plan.tools {
		if tool.binds() && accounts[tool.tool] != tool.account {
			return false
		}
	}
	return true
}

// binds reports whether the plan writes a binding of the tool, with or without a login.
func (t pinCreateTool) binds() bool {
	return t.result == pinCreateBind || t.result == pinCreateNoSavedLogin
}

// pinCreateRefusalReason is the message key of a refused apply of plan. An open
// conversation can keep only a bind of claude waiting.
func pinCreateRefusalReason(code string, plan pinCreatePlan) string {
	switch code {
	case "unsafe_refused":
		return pinCreateRefusedChanged
	case "lock_busy":
		if slices.ContainsFunc(plan.tools, func(t pinCreateTool) bool { return t.tool == "claude" && t.binds() }) {
			return pinCreateRefusedClaudeBusy
		}
		return pinCreateRefusedBusy
	case "not_found":
		return pinCreateProfileMissing
	}
	return pinCreateRefusedOther
}
