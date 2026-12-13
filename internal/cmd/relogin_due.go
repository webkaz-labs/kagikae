package cmd

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
)

type reloginDueReport struct {
	SchemaVersion int                              `json:"schema_version"`
	Accounts      reportschema.List[reloginDueRow] `json:"accounts"`
}

type reloginDueRow struct {
	Tool          string                `json:"tool"`
	Account       string                `json:"account"`
	Credential    string                `json:"snapshot_credential"`
	ReloginBy     time.Time             `json:"snapshot_relogin_by,omitzero"`
	ScopeState    string                `json:"scope_state"`
	Scope         string                `json:"scope,omitempty"`
	Occupancy     string                `json:"occupancy,omitempty"`
	ChromeProfile *reloginChromeProfile `json:"chrome_profile,omitempty"`
}

func runReloginDue(ctx context.Context, app *App, opts commonOpts) int {
	if err := app.requireConfig(); err != nil {
		return finish(opts, err)
	}
	captured, err := app.reloginDueAccounts(ctx, false)
	if err != nil {
		return finish(opts, err)
	}
	credentials := app.capturedCredentialStates(ctx, captured)
	report := reloginDueReport{
		SchemaVersion: constants.SchemaVersion,
		Accounts:      make([]reloginDueRow, 0, len(captured)),
	}
	for _, acc := range captured {
		if err := ctx.Err(); err != nil {
			return finish(opts, err)
		}
		credential := credentials[toolAccount{acc.Tool, acc.Name}]
		if credential.State == constants.CredentialOK {
			continue
		}
		row := reloginDueRow{
			Tool: acc.Tool, Account: acc.Name, Credential: cmp.Or(string(credential.State), constants.ReloginDueUnknown),
			ReloginBy: credential.ReloginBy, ChromeProfile: app.reloginChromeProfile(acc.Tool, acc.Name),
		}
		target, err := app.resolveReloginTarget(ctx, acc.Tool, acc.Name, "")
		switch exitOf(err) {
		case constants.ExitOK:
			row.ScopeState, row.Scope = constants.ReloginDueScopeResolved, target.scope
			row.Occupancy = constants.ReloginOccupancyUnknown
			if app.reloginOccupancyEvidence(ctx, acc.Tool, acc.Name, target) != "" {
				row.Occupancy = constants.ReloginOccupancyInUse
			}
		case constants.ExitNotFound:
			row.ScopeState = constants.ReloginDueScopeAbsent
		case constants.ExitUsage:
			row.ScopeState = constants.ReloginDueScopeAmbiguous
		default:
			row.ScopeState = constants.ReloginDueScopeUnverified
		}
		report.Accounts = append(report.Accounts, row)
	}
	if err := ctx.Err(); err != nil {
		return finish(opts, err)
	}
	byUrgency := []string{string(constants.CredentialStale), string(constants.CredentialExpiring), constants.ReloginDueUnknown}
	slices.SortStableFunc(report.Accounts, func(a, b reloginDueRow) int {
		return cmp.Compare(slices.Index(byUrgency, a.Credential), slices.Index(byUrgency, b.Credential))
	})
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	report.print(opts)
	return constants.ExitOK
}

func (app *App) reloginDueAccounts(ctx context.Context, watching bool, tools ...string) ([]account.Account, error) {
	dataRoot, err := app.claudeNativeDataDir()
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errf(constants.ExitError, "cannot read accounts for relogin review")
	}
	if len(tools) == 0 {
		tools = []string{constants.ToolClaude, constants.ToolCodex}
	}
	var captured []account.Account
	for _, tool := range tools {
		toolDir := filepath.Join(dataRoot, "accounts", tool)
		entries, err := os.ReadDir(toolDir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, errf(constants.ExitError, "cannot read accounts for relogin review")
		}
		for _, entry := range entries {
			name := entry.Name()
			if !entry.IsDir() || !config.ValidFileName(name) {
				continue
			}
			metadata := quotaSourceFile{root: app.claudeNativeData}
			raw, err := metadata.read(ctx, filepath.Join(toolDir, name, "account.toml"), true)
			if errors.Is(err, fs.ErrNotExist) || watching && errors.Is(err, quotaSourceBindingChanged) {
				continue
			}
			if err != nil {
				return nil, errf(constants.ExitUnsafeRefused, "cannot verify the account inventory for relogin review")
			}
			acc, err := account.DecodeMetadata(raw)
			if err != nil || acc.Tool != tool || acc.Name != name || validateAccountSecretRefs(acc, tool, name) != nil ||
				slices.ContainsFunc(acc.ArtifactNames(), func(artifactName string) bool { return !config.ValidFileName(artifactName) }) {
				return nil, errf(constants.ExitUnsafeRefused, "cannot verify the account inventory for relogin review")
			}
			captured = append(captured, acc)
		}
	}
	return captured, nil
}

func (report reloginDueReport) print(opts commonOpts) {
	reportf("Saved logins to review: %d", len(report.Accounts))
	if len(report.Accounts) == 0 {
		return
	}
	rows := make([][]string, 0, len(report.Accounts))
	for _, row := range report.Accounts {
		credential := l10n.Sprintf("Unknown")
		switch constants.CredentialState(row.Credential) {
		case constants.CredentialStale:
			credential = l10n.Sprintf("saved login stale")
		case constants.CredentialExpiring:
			credential = l10n.Sprintf("Expiring")
		}
		deadline := "-"
		if !row.ReloginBy.IsZero() {
			deadline = row.ReloginBy.Local().Format("2006-01-02 15:04 MST")
		}
		scope := row.Scope
		switch row.ScopeState {
		case constants.ReloginDueScopeAbsent:
			scope = l10n.Sprintf("No matching store")
		case constants.ReloginDueScopeAmbiguous:
			scope = l10n.Sprintf("Multiple matching stores")
		case constants.ReloginDueScopeUnverified:
			scope = l10n.Sprintf("Store unverified")
		}
		switch row.Occupancy {
		case constants.ReloginOccupancyInUse:
			scope += " · " + l10n.Sprintf("In use")
		case constants.ReloginOccupancyUnknown:
			scope += " · " + l10n.Sprintf("Use unknown")
		}
		profile := "-"
		if row.ChromeProfile != nil {
			if row.ChromeProfile.Dedicated {
				profile = l10n.Sprintf("Dedicated Chrome profile")
			} else {
				profile = row.ChromeProfile.Alias + " (" + row.ChromeProfile.Directory + ")"
			}
			switch row.ChromeProfile.DirectoryStatus {
			case constants.ReloginChromeDirectoryMissing:
				profile += " · " + l10n.Sprintf("Directory missing")
			case constants.ReloginChromeUnverified:
				profile += " · " + l10n.Sprintf("Directory unverified")
			case constants.ReloginChromeUnsupported:
				profile += " · " + l10n.Sprintf("Directory check requires macOS")
			}
		}
		rows = append(rows, []string{row.Tool + "/" + row.Account, credential, deadline, scope, profile})
	}
	printTable([]string{l10n.Sprintf("Account"), l10n.Sprintf("Saved login"), l10n.Sprintf("Saved expiry estimate"), l10n.Sprintf("Store"), l10n.Sprintf("Chrome profile")}, rows, colorEnabled(opts.NoColor))
}
