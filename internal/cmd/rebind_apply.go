package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"maps"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
)

type rebindApplyReport struct {
	SchemaVersion int                       `json:"schema_version"`
	OK            bool                      `json:"ok"`
	Outcome       constants.RebindOutcome   `json:"outcome"`
	Directory     string                    `json:"directory,omitempty"`
	Tool          string                    `json:"tool,omitempty"`
	Account       string                    `json:"account,omitempty"`
	Mode          constants.PinMode         `json:"mode,omitempty"`
	ErrorCode     constants.ReportErrorCode `json:"error_code,omitempty"`
	Message       string                    `json:"message,omitempty"`
	Binding       *bindingResult            `json:"binding,omitempty"`
}

type bindingResult struct {
	Profile  string                           `json:"profile"`
	Mode     constants.PinMode                `json:"mode"`
	Accounts reportschema.Map[string, string] `json:"accounts"`
}

func guardedPin(ctx context.Context, opts commonOpts, parsed *flag.FlagSet, positionals []string, expected string, newApp func(string) *App) int {
	if opts.Format != formatJSON {
		return finish(opts, errf(constants.ExitUsage,
			"usage: %s", toolName+" pin --json --expect-plan <digest> [-s|-i] <profile> | "+toolName+" pin --json --expect-plan <digest> <tool> <account>"))
	}
	if len(positionals) == 1 {
		return guardedPinCreate(ctx, opts, parsed, positionals[0], expected, newApp)
	}
	incompatible := false
	parsed.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "dry-run", "no-link", "shared", "s", "isolated", "i", "tree", "t":
			incompatible = true
		}
	})
	if incompatible || len(positionals) != 2 {
		return refuseRebind(rebindApplyReport{}, constants.ExitUsage,
			"guarded re-bind requires --json --expect-plan and one tool and account, without preview or layout flags")
	}
	return runGuardedRebind(ctx, func() *App { return newApp(opts.ConfigPath) }, positionals[0], positionals[1], expected)
}

func runGuardedRebind(ctx context.Context, load func() *App, tool, accountName, expected string) int {
	if !validReviewDigest(expected) {
		return refuseRebind(rebindApplyReport{}, constants.ExitUsage, "invalid re-bind review digest")
	}

	// A stale or misdirected preview should not even create a lock file in
	// the common case. Only a second check under the existing lock is authoritative.
	app := load()
	precheck, err := app.planRebind(ctx, tool, accountName)
	if err != nil {
		return refuseRebind(rebindApplyReport{}, exitOf(err), "could not confirm the reviewed directory re-bind")
	}
	plan := precheck.Report
	reply := rebindApplyReport{Directory: plan.Directory, Tool: plan.Tool, Account: plan.Account, Mode: plan.Mode}
	if plan.ReviewDigest != expected {
		return refuseRebind(reply, constants.ExitUnsafeRefused, "directory re-bind plan changed; preview again")
	}

	pinLock, err := app.acquirePinLock(plan.Directory)
	if err != nil {
		return refuseRebind(reply, exitOf(err), "could not lock the reviewed directory")
	}
	defer pinLock.Release()

	lockedApp := load()
	reviewed, err := lockedApp.planRebind(ctx, tool, accountName)
	if err != nil || reviewed.Report.ReviewDigest != expected ||
		reviewed.Report.Directory != plan.Directory || lockedApp.Paths.LocksDir() != app.Paths.LocksDir() {
		return refuseRebind(reply, constants.ExitUnsafeRefused, "directory re-bind plan changed; preview again")
	}
	// The preview reads no secret backend, so a capture without a recorded
	// identity digest is checked here, before anything is written. The
	// adoption checks again under the native lease.
	if plan.Tool == constants.ToolClaude && claudeManagedLinePlace(lockedApp.Paths, reviewed.TargetCredential) != "" {
		entry, err := lockedApp.resolveClaudeAdoption(ctx, plan.Account, claudeIdentityWithBackend)
		if err != nil {
			return refuseRebind(reply, exitOf(err), err.Error())
		}
		if entry.dir != reviewed.TargetCredential {
			return refuseRebind(reply, constants.ExitUnsafeRefused, "directory re-bind plan changed; preview again")
		}
	}
	preparation, err := lockedApp.acquireClaudeStorePreparation(ctx, runTarget{Tool: plan.Tool, Account: plan.Account})
	if err != nil {
		return refuseRebind(reply, exitOf(err), "could not prepare the reviewed account's credential store")
	}
	defer preparation.Release()
	// From here, even an error can follow a persistent write.
	if err := lockedApp.recordPinnedDir(paths.PinID(plan.Directory), plan.Directory); err != nil {
		return uncertainRebind(reply, exitOf(err))
	}
	ctx = context.WithValue(ctx, rebindCaptureCheckKey{}, true)
	if err := lockedApp.applyRebind(ctx, plan.Tool, plan.Account, plan.Directory, reviewed.Previous, false, &reviewed); err != nil {
		// The bind stopped before it touched the binding (refuseLeavingUnattributedStore).
		var refusal *cmdError
		if errors.As(err, &refusal) && refusal.reason == constants.ReloginReasonOwnershipUnverified {
			return refuseRebind(reply, exitOf(err), err.Error())
		}
		return uncertainRebind(reply, exitOf(err))
	}
	binding, exists, err := readFragmentWith(plan.Directory, func(content string) (fragmentInfo, error) {
		if content != reviewed.Fragment {
			return fragmentInfo{}, errf(constants.ExitUnsafeRefused, "invalid directory binding metadata")
		}
		return parseRebindPreviewBinding(content)
	})
	if err != nil || !exists || binding.Mode != string(plan.Mode) || binding.Profile != plan.AfterProfile ||
		!maps.Equal(binding.Accounts, plan.AfterAccounts) ||
		binding.HomeDirs[plan.Tool] != reviewed.TargetHome || binding.CredDirs[plan.Tool] != reviewed.TargetCredential {
		return uncertainRebind(reply, constants.ExitError)
	}
	reply.SchemaVersion, reply.OK, reply.Outcome = constants.SchemaVersion, true, constants.RebindOutcomeApplied
	reply.Binding = &bindingResult{Mode: reportedPinMode(binding.Mode), Profile: binding.Profile, Accounts: binding.Accounts}
	return encodeJSON(reply)
}

func refuseRebind(report rebindApplyReport, exit int, message string) int {
	report.Outcome = constants.RebindOutcomeRefused
	return finishRebindApply(report, exit, message)
}

func uncertainRebind(report rebindApplyReport, exit int) int {
	report.Outcome = constants.RebindOutcomeIndeterminate
	return finishRebindApply(report, exit, "directory re-bind may have made changes; read the binding before retrying")
}

func finishRebindApply(report rebindApplyReport, exit int, message string) int {
	return finishGuardedApply(&report, exit, message)
}

func (r *rebindApplyReport) setFailure(exit int, message string) {
	r.SchemaVersion = constants.SchemaVersion
	r.ErrorCode, r.Message = constants.ErrorCode(exit), message
}

// validReviewDigest reports whether expected has the shape of a review digest a
// preview prints: hexadecimal SHA-256.
func validReviewDigest(expected string) bool {
	if len(expected) != 2*sha256.Size {
		return false
	}
	_, err := hex.DecodeString(expected)
	return err == nil
}

// guardedFailure is a guarded apply's report that can carry a failure.
type guardedFailure interface {
	setFailure(exit int, message string)
}

// finishGuardedApply prints a guarded apply's failure report and returns its exit
// code; a failure never exits 0.
func finishGuardedApply(report guardedFailure, exit int, message string) int {
	if exit == constants.ExitOK {
		exit = constants.ExitError
	}
	report.setFailure(exit, message)
	if encodeJSON(report) != constants.ExitOK {
		return constants.ExitError
	}
	return exit
}
