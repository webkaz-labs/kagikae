package cmd

// On macOS a claude switch applies by reference: it points the real user settings
// at the target account's managed login instead of copying the snapshot's
// credential (docs/CLI.md § kae use Semantics, docs/ADAPTERS.md § User settings
// reference). Where kae cannot enroll a managed login (claudeManagedLoginPlatform)
// it copies the snapshot as every other tool does.

import (
	"context"

	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// referenceApplyPlan is what a plan writes and backs up: a reference plan keeps
// only its identity artifacts, since the user settings reference stands in for
// the credential. A copying plan is returned as it is.
func referenceApplyPlan(plan toolPlan) toolPlan {
	if plan.Reference == "" {
		return plan
	}
	narrowed := plan
	narrowed.Specs = nil
	for _, sp := range plan.Specs {
		if sp.IdentityOnly {
			narrowed.Specs = append(narrowed.Specs, sp)
		}
	}
	return narrowed
}

// planClaudeReferences resolves, on a platform with managed logins, the selected
// managed login of every claude plan and checks that it signs in as the account
// and that kae may write the user settings, before anything is locked or written.
// A selected login kae recorded as rejected is a warning of the plan.
// A capture that records no identity digest is left to the check under the lease,
// so a preview never opens the secret backend.
func (app *App) planClaudeReferences(ctx context.Context, plans []toolPlan) error {
	if !app.claudeManagedLoginPlatform() {
		return nil
	}
	for i, plan := range plans {
		if plan.Tool != constants.ToolClaude {
			continue
		}
		entry, err := app.resolveClaudeAdoption(ctx, plan.Account, claudeIdentityRecorded)
		if err != nil {
			return err
		}
		if _, err := app.planClaudeUserSettingsWrite(entry.dir); err != nil {
			return err
		}
		plans[i].Reference = entry.dir
		if app.selectedClaudeLoginRejected(ctx, plan.Meta) {
			plans[i].Warnings = append(plans[i].Warnings, claudeLoginRejectedMessage(plan.Account))
		}
	}
	return nil
}

// adoptClaudeReferences takes each reference plan's leases of claudeManagedAdoption, one of
// which a selection change holds exclusively, and resolves and checks the generation
// again under it, so the re-render of a selection change cannot run between this
// check and the write. It then checks whose credential the generation holds
// (confirmClaudeLoginOwner), unless ctx says not to (withClaudeOwnerUnchecked); one it
// cannot confirm is a warning of the plan. The returned release ends the leases.
func (app *App) adoptClaudeReferences(ctx context.Context, plans []toolPlan) (func(), error) {
	var releases []func()
	release := func() {
		for _, r := range releases {
			r()
		}
	}
	for i, plan := range plans {
		if plan.Reference == "" {
			continue
		}
		entry, done, err := app.claudeManagedAdoption(ctx, plan.Account)
		if err != nil {
			release()
			return nil, err
		}
		releases = append(releases, done)
		plans[i].Reference = entry.dir
		// Here and not in claudeManagedAdoption, which restores use too: a restore
		// goes back to the recorded login whoever it belongs to.
		confirmed := false
		if !claudeOwnerUnchecked(ctx) {
			unconfirmed, err := app.confirmClaudeLoginOwner(ctx, plan.Account, entry.dir)
			if err != nil {
				release()
				return nil, err
			}
			if confirmed = unconfirmed.Empty(); !confirmed {
				plans[i].Warnings = append(plans[i].Warnings, unconfirmed)
			}
		}
		plans[i].KeepIdentity = !confirmed && app.onlyTraceOfAnotherClaudeLogin(plan.Account)
	}
	return release, nil
}

// globalLoginUnread reports whether a switch leaves the global login item out of its
// recaptures (docs/CLI.md § kae use Semantics): a reference plan whose user settings
// already name a login. Ordinary claude then reads that login, not the global item,
// and ~/.claude.json names the account the reference selects, so neither says whose
// login the global item holds. An absent entry or the empty value a restore writes
// selects the global item, which is then live; a settings file kae cannot read
// counts as naming a login.
func (app *App) globalLoginUnread(plan toolPlan) bool {
	if plan.Reference == "" {
		return false
	}
	ref, err := app.readClaudeUserSettingsRef()
	return err != nil || ref.Value != ""
}

// applyPlan writes plan's artifacts, unless it keeps the live identity, and, for a
// reference plan, then points the user settings at its generation.
func (app *App) applyPlan(ctx context.Context, be secret.Backend, plan toolPlan) error {
	if !plan.KeepIdentity {
		if err := app.applySnapshot(ctx, be, plan); err != nil {
			return err
		}
	}
	if plan.Reference == "" {
		return nil
	}
	return app.writeClaudeUserSettingsRef(plan.Account, plan.Reference)
}

// claudeUserSettingsForBackup is the reference as a backup records it; Unread when
// kae cannot read the settings, so the backup restores no reference.
func (app *App) claudeUserSettingsForBackup() *backup.SettingsRef {
	ref, err := app.readClaudeUserSettingsRef()
	if err != nil {
		return &backup.SettingsRef{Unread: true}
	}
	return &ref
}

// restoreClaudeUserSettingsRef writes recorded back as the reference. A running
// Claude keeps the last value of a removed entry, so an entry recorded as absent
// comes back as the empty value, which selects the ordinary login; an absent entry
// that is still absent, and an entry that still holds the recorded value, are left
// alone, so a switch that failed before writing it checks nothing more. A recorded
// generation of an account's managed
// login comes back as the generation the account selects now, resolved and checked
// under the same shared leases as a switch does: a relogin since the backup has
// moved the selection, often because the recorded one expired. An account with no
// selection stops the restore with managed_login_required. onlyKae leaves a value kae
// did not write as it is instead of refusing.
func (app *App) restoreClaudeUserSettingsRef(ctx context.Context, recorded backup.SettingsRef, onlyKae bool) error {
	if recorded.Unread {
		return nil
	}
	current, err := app.readClaudeUserSettingsRef()
	if err != nil {
		if onlyKae {
			return nil
		}
		return err
	}
	if current.Present && recorded.Present && current.Value == recorded.Value {
		return nil
	}
	want := ""
	if recorded.Present {
		want = recorded.Value
	}
	account := app.claudeManagedLineAccount(want)
	if account != "" {
		entry, release, err := app.claudeManagedAdoption(ctx, account)
		if err != nil {
			return err
		}
		defer release()
		want = entry.dir
	}
	alreadyAbsent := !current.Present && !recorded.Present
	alreadyWanted := current.Present && current.Value == want
	if alreadyAbsent || alreadyWanted {
		return nil
	}
	if onlyKae {
		st, err := app.loadState()
		if err != nil || !claudeUserSettingsRefOwned(app.Paths, st, current) {
			return nil
		}
	}
	return app.writeClaudeUserSettingsValue(account, want)
}

// claudeManagedLineAccount is the account whose managed login generation value
// names, "" for any other value.
func (app *App) claudeManagedLineAccount(value string) string {
	return claudeManagedLineAccountIn(app.Paths, claudeLoginStateForDisplay(app.Paths), value)
}

// claudeManagedLineAccountIn is claudeManagedLineAccount through the login places
// st records, for a caller that already holds st.
func claudeManagedLineAccountIn(p paths.Paths, st *state.State, value string) string {
	if value == "" {
		return ""
	}
	place := claudeManagedLinePlace(p, value)
	if place == "" {
		return ""
	}
	return claudeLoginOwner(st, place)
}

// claudeReferenceAction is the report's action for the user settings entry a
// reference plan writes.
func (app *App) claudeReferenceAction() action {
	return action{Kind: constants.KindJSONPointer, Target: app.displayPath(app.claudeUserSettingsPath()), Pointer: claudeUserSettingsCredentialPointer}
}

// noteClaudeReferenceRevision records the item revision of home, the generation a
// reference plan wrote, as observer saw it after the write. It is a record only.
func (app *App) noteClaudeReferenceRevision(ctx context.Context, account, home, observer string) {
	proof := app.beginClaudeLaunchDeadline(ctx, app.Paths.DataDir, account, home)
	if proof == nil {
		return
	}
	app.noteClaudeManagedRevision(account, home, observer, proof.revision)
}
