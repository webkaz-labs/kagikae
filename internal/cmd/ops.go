package cmd

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// action is the JSON shape of one planned/performed artifact write.
type action struct {
	Kind    string `json:"kind"`
	Target  string `json:"target"`
	Pointer string `json:"pointer,omitempty"`
}

func (app *App) actionsOf(specs []artifact.Spec) []action {
	actions := make([]action, 0, len(specs))
	for _, sp := range specs {
		target := sp.Target
		if sp.Kind != constants.KindKeychain {
			target = app.displayPath(target)
		}
		actions = append(actions, action{Kind: sp.Kind, Target: target, Pointer: sp.Pointer})
	}
	return actions
}

// resolveToolArg resolves a tool-position argument, accepting any unambiguous
// prefix of a known tool id (cl→claude, cod→codex, cu→cursor, cop→copilot,
// o→opencode, a→agy). It is input-only sugar: the canonical name is returned
// and stored, never the prefix. An exact match wins immediately; an ambiguous
// prefix (c, co) is a usage error naming the candidates; an unmatched input is
// returned unchanged so the downstream unknown-tool error fires. The ambiguity
// set is computed from constants.Tools, so a new tool self-adjusts it.
func resolveToolArg(input string) (string, error) {
	if constants.IsTool(input) {
		return input, nil
	}
	matches := toolPrefixMatches(input)
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return input, nil // unknown; validateToolAccount emits the unknown-tool error
	default:
		return "", errf(constants.ExitUsage,
			"ambiguous tool prefix %q (matches: %s)", input, l10n.List(matches))
	}
}

// toolPrefixMatches is every tool whose name starts with prefix, in canonical
// order: the one prefix rule resolveToolArg and `kae ls` targets share.
func toolPrefixMatches(prefix string) []string {
	var matches []string
	for _, t := range constants.Tools {
		if strings.HasPrefix(t, prefix) {
			matches = append(matches, t)
		}
	}
	return matches
}

// canonicalToolAccount resolves a tool-position prefix alias to its canonical
// id (resolveToolArg) and validates the tool/account pair, returning the
// canonical tool to store. Use it at command entry points that take a <tool>
// <account> pair so a prefix like "cl" never reaches a data path.
func canonicalToolAccount(tool, name string) (string, error) {
	canonical, err := resolveToolArg(tool)
	if err != nil {
		return "", err
	}
	if err := validateToolAccount(canonical, name); err != nil {
		return "", err
	}
	return canonical, nil
}

// validateTool checks a CLI-provided tool id, naming the successor for a
// removed tool. Split from validateToolAccount so `kae add <tool>` (auto-detect,
// no name yet) can validate the tool without a name.
func validateTool(tool string) error {
	if !constants.IsTool(tool) {
		if successor, removed := constants.RemovedTools[tool]; removed {
			return errf(constants.ExitUsage,
				"%s was removed in v0.6.0; use %s instead (captured %s accounts on disk are left unchanged)",
				tool, successor, tool)
		}
		return errf(constants.ExitUsage, "unknown tool %q (tools: %s)%s", tool, l10n.List(constants.Tools), didYouMean(tool, constants.Tools))
	}
	return nil
}

// validateToolAccount checks a CLI-provided tool and account name.
func validateToolAccount(tool, name string) error {
	if err := validateTool(tool); err != nil {
		return err
	}
	if !config.ValidName(name) {
		return errf(constants.ExitUsage, "invalid account name %q (allowed: [a-zA-Z0-9._-], max 64 chars)", name)
	}
	return nil
}

// toolPlan is one tool's resolved switch/capture plan.
type toolPlan struct {
	Tool    string
	Account string
	Driver  string
	// Identity is the raw detected login identity to persist in the snapshot.
	// Set by the capture/login paths from resolveAccount, and empty when
	// undetectable. The run paths leave it empty, so a recapture has to fill it or
	// persistSnapshot blanks the field — which is what `run -s` did until v0.17.0.
	//
	// **Each recapture fills it from the snapshot it is rewriting, and those are not the
	// same object.** On `run -s` that is this plan's own account, so `plan.Meta.Identity`.
	// On the switch-away path it is the *previously active* account, which
	// recaptureActiveBeforeSwitch loads for itself — `plan.Meta` there is the switch
	// **target**, and carrying its identity would file one account's identity under
	// another's name, the mislabel every guard on that path exists to prevent.
	Identity string
	Specs    []artifact.Spec
	// Meta is a captured snapshot, populated by loadPlansWithSnapshots for switch and run —
	// but it means different things to the two, and the difference is load-bearing. On the
	// run paths it is the account being run as, so it is the pre-child baseline both
	// recapture guards compare against. On a switch it is the **target**: the guards there
	// are handed the separately loaded active account instead, and Meta feeds only the
	// switch-time freshness warning.
	Meta     account.Account
	Warnings []message
	// Reference is the managed login generation a claude switch points the user
	// settings at instead of copying the snapshot's credential; "" for a plan that
	// copies (docs/CLI.md § kae use Semantics).
	Reference string
}

// planTool resolves adapter, driver, and artifact specs for one tool.
func (app *App) planTool(ctx context.Context, tool, accountName string) (toolPlan, error) {
	plan := toolPlan{Tool: tool, Account: accountName, Warnings: []message{}}
	ad, err := adapter.ForTool(tool)
	if err != nil {
		return plan, err
	}
	info, err := ad.Detect(ctx, app.Env)
	if err != nil {
		return plan, err
	}
	plan.Driver = info.Driver
	plan.Warnings = append(plan.Warnings, info.Warnings...)
	specs, err := ad.Artifacts(ctx, app.Env)
	if err != nil {
		return plan, err
	}
	plan.Specs = specs
	return plan, nil
}

// resolveSwitchTargets is resolveTargets for the operations that write a tool's
// live credential from a profile (use, bare use, use --auto, run -s). A profile
// target whose adapter declares its switching unsupported as a whole is dropped
// with a warning and the rest applies; an explicit tool/account is returned
// untouched, so it reaches planTool and exits 5.
func (app *App) resolveSwitchTargets(ctx context.Context, form oneToolForm, target, name string) ([]runTarget, string, error) {
	targets, profileName, err := app.resolveTargets(form, target, name)
	if err != nil || profileName == "" {
		return targets, profileName, err
	}
	targets, err = app.dropUnsupportedTargets(ctx, targets)
	return targets, profileName, err
}

// dropUnsupportedTargets removes the targets whose tool is unsupported as a whole
// (adapter.IsToolUnsupported) and warns once per tool, before anything is written.
// The warning never changes the exit code; a profile with nothing left to apply
// exits 5.
func (app *App) dropUnsupportedTargets(ctx context.Context, targets []runTarget) ([]runTarget, error) {
	kept := make([]runTarget, 0, len(targets))
	for _, tgt := range targets {
		if err := app.toolUnsupported(ctx, tgt.Tool); err != nil {
			app.warnSkippedTool(tgt.Tool, err)
			continue
		}
		kept = append(kept, tgt)
	}
	if len(kept) == 0 {
		return nil, errf(constants.ExitUnsupported, "no tool in this profile can be switched; nothing to apply")
	}
	return kept, nil
}

// toolUnsupported returns the whole-tool refusal of tool's adapter, or nil.
func (app *App) toolUnsupported(ctx context.Context, tool string) error {
	ad, err := adapter.ForTool(tool)
	if err != nil {
		return nil
	}
	if _, err := ad.Artifacts(ctx, app.Env); adapter.IsToolUnsupported(err) {
		return err
	}
	return nil
}

// warnSkippedTool says once per run that a tool is left out; bare use resolves
// its targets twice and must not repeat it.
func (app *App) warnSkippedTool(tool string, cause error) {
	if app.skippedWarned[tool] {
		return
	}
	if app.skippedWarned == nil {
		app.skippedWarned = map[string]bool{}
	}
	app.skippedWarned[tool] = true
	warnf("skipping %s, which cannot be switched here (%v); the other tools are applied", tool, cause)
}

// withoutUnsupportedTools drops from a backup the tools unsupported as a whole,
// so a rollback never writes their stores, and warns once per tool. A backup left
// with no tool exits 5.
func (app *App) withoutUnsupportedTools(ctx context.Context, meta backup.Meta) (backup.Meta, error) {
	skipped := map[string]bool{}
	for _, tool := range meta.Tools {
		if err := app.toolUnsupported(ctx, tool); err != nil {
			skipped[tool] = true
			warnf("skipping %s in backup %s, which cannot be restored here (%v); the other tools are restored", tool, meta.ID, err)
		}
	}
	if len(skipped) == 0 {
		return meta, nil
	}
	kept := meta
	kept.Tools = nil
	kept.ActiveBefore = map[string]string{}
	kept.Artifacts = nil
	for _, tool := range meta.Tools {
		if !skipped[tool] {
			kept.Tools = append(kept.Tools, tool)
			if acct, ok := meta.ActiveBefore[tool]; ok {
				kept.ActiveBefore[tool] = acct
			}
		}
	}
	for _, rec := range meta.Artifacts {
		if !skipped[rec.Tool] {
			kept.Artifacts = append(kept.Artifacts, rec)
		}
	}
	if len(kept.Tools) == 0 {
		return meta, errf(constants.ExitUnsupported, "no tool in backup %s can be restored; nothing to roll back", meta.ID)
	}
	return kept, nil
}

// refreshPlan re-resolves a plan's driver and artifact specs after a child process
// ran, keeping the account, identity and snapshot the caller already resolved.
//
// A child can move the tool's credential between the stores it supports: codex
// under `cli_auth_credentials_store = "auto"` creates its keychain item and deletes
// `auth.json` on its first save, and a login flow does it on purpose. Every read
// and write kae then makes through the specs it resolved *before* the child lands
// on a store the tool no longer reads — the recapture reports "logged out during
// the run" and keeps a stale snapshot, the login comparison reports "auth
// unchanged" and captures nothing, and the restore writes a file nothing reads
// while reporting success. All three are one cause: specs older than the child.
//
// A resolution failure keeps the pre-child specs and **warns**: they are the best
// answer left, and failing here would abort a restore that is better attempted —
// but they may be stale, so "restored the previous state" would be a claim kae
// cannot support. The child can even be what broke resolution (a codex config the
// adapter now refuses, `ephemeral` say), which is exactly when silence would be
// worst.
func (app *App) refreshPlan(ctx context.Context, plan toolPlan) toolPlan {
	fresh, err := app.planTool(ctx, plan.Tool, plan.Account)
	if err != nil {
		warnf("could not re-resolve %s's credential store after the child (%v); "+
			"continuing with the store resolved before it, which may no longer be the one %s reads",
			plan.Tool, err, plan.Tool)
		return plan
	}
	fresh.Identity, fresh.Meta = plan.Identity, plan.Meta
	return fresh
}

// loadState reads state.json.
func (app *App) loadState() (*state.State, error) {
	return state.Load(app.Paths.StateFile())
}

// activeAccounts is the recorded active account per tool, for a read-only report
// that only words a remedy by it. An unreadable state reads as none active, which
// selects the non-active remedy rather than failing the report.
func (app *App) activeAccounts() map[string]string {
	return activeOf(app.loadState())
}

// activeOf is activeAccounts for a state the caller has already loaded.
func activeOf(st *state.State, err error) map[string]string {
	if err != nil || st.Active == nil {
		return map[string]string{}
	}
	return st.Active
}

// saveActive records the switched accounts and recomputes the matching profile,
// against the state on disk at save time (see mutateState).
// explicitProfile overrides recomputation (used by switch all).
func (app *App) saveActive(updates map[string]string, explicitProfile string) error {
	return app.saveActiveWith(updates, explicitProfile, nil)
}

// saveActiveWith is saveActive that also applies also, when not nil, in the
// same state write (the switch's session adoption receipts).
func (app *App) saveActiveWith(updates map[string]string, explicitProfile string, also func(*state.State)) error {
	_, err := app.mutateState(func(st *state.State) {
		if also != nil {
			also(st)
		}
		maps.Copy(st.Active, updates)
		if name, changed := updates[constants.ToolClaude]; changed {
			app.recordClaudeSharedSelection(st, name)
		}
		st.ActiveProfile = explicitProfile
		if explicitProfile == "" {
			st.ActiveProfile = app.Config.MatchProfile(st.Active)
		}
	})
	return err
}

// pruneBackups trims the backup directory to the configured keep count, under a
// lock. The directory is **global** while the tool locks are per tool, so two
// switches on different tools prune it at the same time: each lists the same
// newest-first set, and each deletes from its own tail — which can delete a
// backup the other just created and shifted out of the window, and reports a
// spurious failure when they both delete the same one. Pruning is bookkeeping,
// so a busy lock is skipped rather than escalated: the other process is doing
// exactly this work.
func (app *App) pruneBackups(ctx context.Context, be secret.Backend) {
	// The busy message is never printed (a busy lock returns silently below), but
	// it is the error's text wherever the error is inspected.
	l, err := app.acquireNamedLock("backups", "another kae process is pruning backups; retry shortly")
	if err != nil {
		// Only a *busy* lock is someone else doing this work. Anything else — an
		// unwritable lock dir, a full disk — means nothing will prune, ever, and
		// silence there is the one asymmetry in an otherwise fail-loud path.
		if exitOf(err) != constants.ExitLockBusy {
			warnf("could not take the backup lock: %v", err)
		}
		return
	}
	defer l.Release()
	// backup_keep counts undo targets (isUndoTarget, shared with the bare-rollback default
	// because the two rules are coupled). A preserved copy is retained beside them without
	// consuming a slot, or a declined run would evict the backup that is the actual undo
	// target — it is written last, so it sorts newest.
	if _, err := backup.Prune(
		ctx, be, app.Paths.BackupsDir(), app.Config.Security.BackupKeep, isUndoTarget,
	); err != nil {
		warnf("backup pruning failed: %v", err)
	}
}

// createBackup snapshots the live values of every plan into one backup.
func (app *App) createBackup(ctx context.Context, be secret.Backend, plans []toolPlan, st *state.State, reason string) (backup.Meta, error) {
	id := backup.NewID(app.Paths.BackupsDir(), app.Now())
	meta := backup.Meta{
		SchemaVersion: constants.SchemaVersion,
		ID:            id,
		CreatedAt:     app.Now().UTC(),
		Reason:        reason,
		Tools:         []string{},
		ActiveBefore:  map[string]string{},
		Artifacts:     []backup.ArtifactRecord{},
	}
	for _, plan := range plans {
		meta.Tools = append(meta.Tools, plan.Tool)
		if current, ok := st.Active[plan.Tool]; ok {
			meta.ActiveBefore[plan.Tool] = current
		}
		for _, sp := range plan.Specs {
			value, err := artifact.ReadLive(ctx, app.Env.Keychain(), sp)
			if err != nil {
				return meta, l10n.Errorf("backup %s: %w", plan.Tool, err)
			}
			ref := backup.SecretRef(id, plan.Tool, sp.Name)
			if value.Present {
				if err := be.Set(ctx, ref, value.Data); err != nil {
					return meta, l10n.Errorf("store backup payload: %w", err)
				}
			}
			meta.Artifacts = append(meta.Artifacts, backup.ArtifactRecord{
				Tool: plan.Tool, Name: sp.Name, Kind: sp.Kind,
				Target: sp.Target, Pointer: sp.Pointer,
				KeychainAccount:      sp.KeychainAccount,
				KeychainMatchAccount: sp.KeychainMatchAccount,
				JSONC:                sp.JSONC,
				SecretRef:            ref, Present: value.Present,
			})
		}
	}
	// Every backup that covers claude records the reference, so a rollback to it
	// writes back what it found; a claude backup without the field predates it.
	if slices.Contains(meta.Tools, constants.ToolClaude) {
		meta.ClaudeUserSettings = app.claudeUserSettingsForBackup()
	}
	if err := backup.Save(app.Paths.BackupsDir(), meta); err != nil {
		return meta, l10n.Errorf("save backup metadata: %w", err)
	}
	return meta, nil
}

// applyBackup restores live state from a backup, optionally limited to the given
// tools (nil = all).
//
// It resolves today's specs **itself** rather than taking them from the caller.
// The restore has to know where each credential lives *now* — a child process can
// move it between a tool's stores (restoreSpec) — and threading that in made it a
// thing five call sites could forget: four of them did, which silently restored the
// pre-fix behaviour of writing a store nothing reads and reporting success. Derived
// here it cannot be forgotten. It is also safe to derive: only the tool moves its
// own store, never kae, so a resolution taken now cannot disagree with one taken a
// moment earlier in the same command, and a tool that fails to resolve falls back
// to its records exactly as before.
//
// degradeLostIdentity is the caller's separate decision about a payload that has
// gone missing from the secret store: a rollback lets an identity-only artifact
// degrade to absent (losing it is safe and self-correcting), while a caller
// restoring a backup it just created treats any missing payload as a hard error,
// because it wrote them moments ago.
func (app *App) applyBackup(ctx context.Context, be secret.Backend, meta backup.Meta, only map[string]bool, degradeLostIdentity bool) error {
	current, unresolved := app.currentSpecs(ctx, meta)
	// A tool whose declaration cannot be resolved gets no moved-store check at all:
	// restoreSpec falls back to the record, which is the pre-fix behaviour. Say so
	// before writing, because the alternative is reporting "previous state restored"
	// with the one check that would have caught a moved store silently skipped — and
	// a child rewriting config.toml (to `ephemeral`, say) is a way to *cause* this.
	for _, u := range unresolved {
		if only != nil && !only[u.Tool] {
			continue
		}
		warnf("could not resolve where %s keeps its credential now (%v), so this restore "+
			"writes the store the backup recorded without checking whether %s has moved it",
			u.Tool, u.Err, u.Tool)
	}
	for _, rec := range meta.Artifacts {
		if only != nil && !only[rec.Tool] {
			continue
		}
		if err := app.restoreRecord(ctx, be, current, rec, degradeLostIdentity); err != nil {
			return err
		}
	}
	if meta.ClaudeUserSettings != nil && (only == nil || only[constants.ToolClaude]) {
		return app.restoreClaudeUserSettingsRef(ctx, *meta.ClaudeUserSettings, false)
	}
	return nil
}

// restoreOwnBackup is applyBackup for a transaction that never writes the Claude
// user settings reference (kae run -s, kae add) restoring the backup it just took:
// the reference stays as it is, and only a rollback to that backup writes back the
// value it recorded (docs/DATA-MODEL.md § Backups).
func (app *App) restoreOwnBackup(ctx context.Context, be secret.Backend, meta backup.Meta, only map[string]bool) error {
	meta.ClaudeUserSettings = nil
	return app.applyBackup(ctx, be, meta, only, false)
}

// restoreRecord writes one backed-up artifact back to its live location.
func (app *App) restoreRecord(ctx context.Context, be secret.Backend, current map[string][]artifact.Spec, rec backup.ArtifactRecord, degradeLostIdentity bool) error {
	value, err := storedValue(ctx, be, rec.SecretRef, rec.Present,
		degradeLostIdentity && isIdentityOnly(current, rec.Tool, rec.Name), func() error {
			return errf(constants.ExitNotFound, "backup payload %s is missing from the secret store", rec.SecretRef)
		})
	if err != nil {
		return err
	}
	sp, warning, err := restoreSpec(current, rec)
	if err != nil {
		return err
	}
	if !warning.Empty() {
		warnMessage(warning)
	}
	if err := app.applyLive(ctx, sp, value); err != nil {
		return l10n.Errorf("restore %s/%s: %w", rec.Tool, rec.Name, err)
	}
	return nil
}

// rollbackTo restores a backup and then removes every identity-only artifact it
// has no record of. The two are one transaction: they leave the live state in a
// single consistent shape only together, so a caller must not record success (or
// update state.json) unless both landed. Restoring alone can leave a stale
// identity cache naming the account the rollback just left, and a partial
// rollback would put the live credential on one account while kae records
// another — the next switch-away recapture would then file that credential into
// the wrong account's snapshot. Failing between the two therefore surfaces as
// "the rollback failed", so the caller restores its pre-rollback backup.
//
// The cleanup lives here rather than inside applyBackup because only a rollback
// can be handed a backup that predates an artifact; applyBackup's other callers
// restore a backup they just created and would gain a surprising delete pass.
func (app *App) rollbackTo(ctx context.Context, be secret.Backend, meta backup.Meta, current map[string][]artifact.Spec) error {
	if err := app.applyBackup(ctx, be, meta, nil, true); err != nil {
		return err
	}
	if err := app.clearUnrecordedIdentity(ctx, meta, current); err != nil {
		return l10n.Errorf("clear a stale identity cache: %w", err)
	}
	// A claude backup without the field predates it, when every transaction covering
	// claude wrote the global login item this restore put back, which ordinary claude
	// reads only while the user settings name no other login: point a reference kae
	// wrote back at the ordinary login (docs/DATA-MODEL.md § Backups).
	if meta.ClaudeUserSettings == nil && slices.Contains(meta.Tools, constants.ToolClaude) {
		return app.restoreClaudeUserSettingsRef(ctx, backup.SettingsRef{}, true)
	}
	return nil
}

// storedValue reads one artifact payload from the secret backend. A payload that
// is simply gone degrades to absent for an identity-only artifact — losing it is
// safe and it must never block the credential recorded beside it — and is a hard
// error otherwise, where removing a credential would log the user out. missing
// builds that error, so each caller keeps its own wording and exit code.
func storedValue(ctx context.Context, be secret.Backend, ref string, present, identityOnly bool, missing func() error) (artifact.Value, error) {
	if !present {
		return artifact.Value{}, nil
	}
	data, found, err := be.Get(ctx, ref)
	if err != nil {
		return artifact.Value{}, l10n.Errorf("read payload %s: %w", ref, err)
	}
	switch {
	case found:
		return artifact.Value{Data: data, Present: true}, nil
	case identityOnly:
		return artifact.Value{}, nil
	default:
		return artifact.Value{}, missing()
	}
}

// restoreSpec resolves the spec a backup record must be written through.
//
// By default that is the record's own: `specFromRecord` rebuilds the store the
// payload came from, so the payload's shape is the recorded kind's by
// construction. But a tool can move its credential between the stores it supports
// while kae is not looking — codex under `cli_auth_credentials_store = "auto"`
// creates its keychain item and deletes `auth.json` on its first save — and then
// writing the recorded store puts the credential where nothing reads it while kae
// reports the restore as successful.
//
// So when today's declaration disagrees about *where* the artifact lives, the
// payload follows the tool: a whole-document payload is written through today's
// spec, which for codex is the same bytes in either store. A move between shapes
// that are not interchangeable (a whole document and a JSON pointer value) cannot
// be redirected, and is refused exactly as the equivalent snapshot transition is
// (checkPayloadShape).
//
// **A redirect only ever writes; it never deletes.** An absent record restores as
// "logged out", and redirecting that would delete the store the tool moved to —
// a credential this backup has no copy of, and on the paths that need the redirect
// most, one nothing else has a copy of either: a login flow that failed after
// creating the credential but before kae captured it reaches this exact case, and
// deleting there destroys the login the user just performed. So an absent record
// keeps the recorded spec, which removes the abandoned store (inert) and leaves the
// live one alone, with a warning that the restore was partial. Leaving a credential
// kae cannot account for is recoverable; deleting it is not.
//
// Only a change of **kind** redirects. A record naming the same kind is restored as
// recorded even when today's spec points elsewhere: a different `CODEX_HOME` (or
// `CLAUDE_CONFIG_DIR`) resolves a different item of the same service, and that is
// another home's credential store — not a place this backup belongs.
//
// current is nil only where no declaration was resolved; the record then stands
// alone, which is the pre-fix behaviour.
//
// The returned warning is non-empty when the restore is knowingly partial. It is
// returned rather than printed so the caller that performs the write emits it once,
// immediately before that write — the pre-rollback capture resolves the same spec
// and must not print it a second time.
func restoreSpec(current map[string][]artifact.Spec, rec backup.ArtifactRecord) (sp artifact.Spec, warning message, err error) {
	for _, live := range current[rec.Tool] {
		if live.Name != rec.Name || live.Kind == rec.Kind {
			continue
		}
		if !rec.Present {
			return specFromRecord(rec), msgf(
				"%s moved its credential to %s %q, which this backup has no record of; "+
					"kae left it in place rather than deleting a credential it has no copy of, so %s "+
					"stays logged in as whatever wrote it",
				rec.Tool, live.Kind, live.Target, rec.Tool,
			), nil
		}
		if artifact.WholeDocument(live.Kind) != artifact.WholeDocument(rec.Kind) {
			return artifact.Spec{}, message{}, errf(constants.ExitUnsafeRefused,
				"%s/%s was backed up from %s %q but %s now keeps it in %s %q, and the two "+
					"payload shapes are not interchangeable; run: kae use %s <account> instead",
				rec.Tool, rec.Name, rec.Kind, rec.Target, rec.Tool, live.Kind, live.Target, rec.Tool)
		}
		return live, message{}, nil
	}
	return specFromRecord(rec), message{}, nil
}

// isIdentityOnly answers whether a recorded artifact is identity-only according
// to *today's* adapter, not according to the record. Whether losing an artifact
// is survivable is policy, and policy belongs to the code: an old backup must not
// pin a decision kae has since changed. An unresolvable tool answers false, so
// the fail-loud path stays the default.
func isIdentityOnly(current map[string][]artifact.Spec, tool, name string) bool {
	for _, sp := range current[tool] {
		if sp.Name == name {
			return sp.IdentityOnly
		}
	}
	return false
}

// currentSpecs resolves each of a backup's tools once. A rollback needs today's
// declaration twice over — to complete the pre-rollback backup and to clear an
// identity artifact the backup never recorded — and resolving it per pass would
// mean two chances to disagree plus two warnings about the same adapter. A tool
// that cannot be resolved is absent from the map and returned in unresolved; the
// caller warns once and proceeds with the records alone.
func (app *App) currentSpecs(ctx context.Context, meta backup.Meta) (specs map[string][]artifact.Spec, unresolved []toolResolveError) {
	specs = make(map[string][]artifact.Spec, len(meta.Tools))
	for _, tool := range meta.Tools {
		ad, err := adapter.ForTool(tool)
		if err == nil {
			var got []artifact.Spec
			if got, err = ad.Artifacts(ctx, app.Env); err == nil {
				specs[tool] = got
				continue
			}
		}
		unresolved = append(unresolved, toolResolveError{Tool: tool, Err: err})
	}
	return specs, unresolved
}

// toolResolveError names a tool whose current specs could not be resolved, with
// the reason to report. An error is not proof that nothing is live — an
// unsupported platform looks the same as a bad KAE_CLAUDE_DRIVER on a working
// one — so callers warn rather than assume.
type toolResolveError struct {
	Tool string
	Err  error
}

// restorableActiveAccount returns the account meta records as active for tool,
// but only if a snapshot by that name is still captured.
//
// A backup's `active_before` keeps the name it had at capture time, and a later
// `kae account rm` / `kae account rename` invalidates it — so every consumer of
// that value has to ask this question, which is why the predicate lives here
// rather than at either call site. It shaped only a hint string for a long time
// while `kae rollback` wrote the same value into `state.Active` unguarded, leaving
// a tool active on an account that was gone.
//
// An unreadable snapshot answers false, like an absent one: kae cannot confirm
// the account either way, and recording a name it cannot resolve is precisely the
// state doctor's active_orphan exists to report.
func (app *App) restorableActiveAccount(meta backup.Meta, tool string) (string, bool) {
	acct, ok := meta.ActiveBefore[tool]
	if !ok || acct == "" {
		return "", false
	}
	if _, found, err := account.Load(app.Paths.AccountDir(tool, acct)); err != nil || !found {
		return "", false
	}
	return acct, true
}

// reapplyHint names the command that redoes what an unresolved tool skipped.
// It points at re-applying the account rather than re-running the rollback: the
// rollback succeeds and then prunes, so its own id may already be gone, while
// `kae use` reaches the same work from the snapshot side.
func (app *App) reapplyHint(meta backup.Meta, tool string) message {
	if acct, ok := app.restorableActiveAccount(meta, tool); ok {
		return msgf("re-apply it; run: kae use %s %s", tool, acct)
	}
	return msgf("re-apply the %s account you want; run: kae use %s <account> (kae accounts lists them)", tool, tool)
}

// clearUnrecordedIdentity removes every identity-only artifact the backup has no
// record of. It cannot be restored, and leaving today's copy in place would keep
// claude's identity cache naming the account the rollback just left — the
// mislabelling the artifact exists to prevent. Removal is the same fallback
// applySnapshot uses: the tool rebuilds it from the restored credential.
//
// Only a rollback needs this. Every other applyBackup caller restores a meta it
// created moments earlier from today's specs, so nothing is ever unrecorded
// there, and a delete pass would be a surprising duty for a recovery path.
func (app *App) clearUnrecordedIdentity(ctx context.Context, meta backup.Meta, current map[string][]artifact.Spec) error {
	recorded := make(map[string]bool, len(meta.Artifacts))
	for _, rec := range meta.Artifacts {
		recorded[rec.Tool+"/"+rec.Name] = true
	}
	for _, tool := range meta.Tools {
		for _, sp := range current[tool] {
			if !sp.IdentityOnly || recorded[tool+"/"+sp.Name] {
				continue
			}
			if err := app.applyLive(ctx, sp, artifact.Value{}); err != nil {
				return l10n.Errorf("clear %s/%s: %w", tool, sp.Name, err)
			}
		}
	}
	return nil
}

// specFromRecord rebuilds the artifact spec a backup record was captured from
// (including the keychain account, so a rollback recreates an item under the
// tool's own account, not the generic fallback). IdentityOnly is deliberately
// not recorded — see isIdentityOnly.
//
// A legacy record's `keychain_replace` (codex keyring, written before the item
// was known to be account-scoped) restores as account-scoped: its recorded
// account is the one the item had, and the flag's own semantics — delete every
// item of the service, then write — is what removed another CODEX_HOME's login.
func specFromRecord(rec backup.ArtifactRecord) artifact.Spec {
	return artifact.Spec{
		Name: rec.Name, Kind: rec.Kind, Target: rec.Target,
		Pointer: rec.Pointer, KeychainAccount: rec.KeychainAccount,
		KeychainMatchAccount: rec.KeychainMatchAccount || rec.KeychainReplace,
		JSONC:                rec.JSONC,
	}
}

// plansFromBackupMeta rebuilds per-tool artifact plans from backup records so a
// rollback can itself be backed up before it overwrites live state. Artifacts
// current declares but the backup has no record of are added, so one introduced
// after the backup was taken is still captured before the rollback clears it —
// otherwise rolling back the rollback could not put it back.
//
// Each record is captured through **the spec the rollback will act on**
// (restoreSpec), never one merely resolved beside it. That pairing is the whole
// safety property: what the pre-rollback backup records is exactly what the
// rollback then overwrites, so rolling back the rollback puts it back. Resolving
// the two independently is what breaks it — preferring today's spec by name alone
// once made this capture a *different* codex home's item from the one the restore
// deleted. A spec restoreSpec refuses is captured from the record; the rollback
// refuses it too, so nothing is overwritten either way.
func plansFromBackupMeta(meta backup.Meta, current map[string][]artifact.Spec) []toolPlan {
	specsByTool := map[string][]artifact.Spec{}
	order := []string{}
	for _, rec := range meta.Artifacts {
		if _, seen := specsByTool[rec.Tool]; !seen {
			order = append(order, rec.Tool)
		}
		sp, _, err := restoreSpec(current, rec)
		if err != nil {
			sp = specFromRecord(rec)
		}
		specsByTool[rec.Tool] = append(specsByTool[rec.Tool], sp)
	}
	for _, tool := range order {
		recorded := make(map[string]bool, len(specsByTool[tool]))
		for _, sp := range specsByTool[tool] {
			recorded[sp.Name] = true
		}
		for _, sp := range current[tool] {
			if !recorded[sp.Name] {
				specsByTool[tool] = append(specsByTool[tool], sp)
			}
		}
	}
	plans := make([]toolPlan, 0, len(order))
	for _, tool := range order {
		plans = append(plans, toolPlan{Tool: tool, Specs: specsByTool[tool]})
	}
	return plans
}

// Error convention in this file: use errf only where a specific stable exit
// code applies (not_found, auth_missing, ...); an l10n.Errorf wrap attaches
// none, so exitOf reads the code of the cause it wraps, or the general error.

// restoredFromBackup ends the error of an operation that failed and was rolled back from
// its backup; each caller supplies the constant head naming the operation.
const restoredFromBackup = " failed, previous state restored from backup %s: %v"

// doubleFailure reports the catastrophic case: the primary operation failed
// AND restoring from the backup failed too. The manual escape hatch is
// always the same. op names the operation as a message (msgf("apply %s", tool)),
// so it renders in the selected language inside the error.
func doubleFailure(op message, opErr, restoreErr error, backupID string) error {
	return errf(exitOf(opErr),
		"%s failed (%v) and restore also failed (%v); run: kae rollback --to %s",
		op, opErr, restoreErr, backupID)
}

// loadPlansWithSnapshots resolves adapter plans for the targets and loads
// each captured account snapshot, failing before anything is written when a
// target was never captured.
func (app *App) loadPlansWithSnapshots(ctx context.Context, targets []runTarget) ([]toolPlan, error) {
	plans := make([]toolPlan, 0, len(targets))
	for _, tgt := range targets {
		plan, err := app.planTool(ctx, tgt.Tool, tgt.Account)
		if err != nil {
			return nil, l10n.Errorf("%s: %w", tgt.Tool, err)
		}
		acc, found, err := account.Load(app.Paths.AccountDir(tgt.Tool, tgt.Account))
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, errUncapturedWithRemedy(tgt.Tool, tgt.Account)
		}
		plan.Meta = acc
		plans = append(plans, plan)
	}
	return plans, nil
}

// checkPayloadShape refuses to apply a snapshot whose payload has the other shape
// from what the destination spec expects (artifact.WholeDocument), because one of
// those transitions corrupts silently rather than failing: applying a
// whole-document payload through a pointer spec nests it under its own key
// (`{"claudeAiOauth":{"claudeAiOauth":…}}`), which claude reads as a malformed
// credential. The reverse writes an inner object as a whole document.
//
// The spec comes from the *current* environment while the payload was captured
// under an earlier one, which is how the two can disagree: switching claude's
// driver between capture and apply (KAE_CLAUDE_DRIVER, or [tools.claude] driver)
// is enough. A KindFile/KindKeychain transition is allowed — both are whole
// documents, which is what makes codex's auth.json and its keyring item the same
// bytes.
//
// An empty storedKind is a snapshot from before the kind was recorded, or an
// identity artifact absent from an older snapshot: nothing to compare, so nothing
// to refuse. The rollback path needs no such check at all — specFromRecord
// rebuilds the spec *from the backup record*, so its kind is the one its payload
// was captured under by construction.
//
// It lives here rather than in the artifact package because the refusal is a
// command-level decision: it reads account metadata, carries an exit code, and
// names the recapture that fixes it. Only the shape classification belongs to
// artifact, and that is where it is.
func checkPayloadShape(tool, accountName, artName, storedKind, destKind string) error {
	if storedKind == "" || artifact.WholeDocument(storedKind) == artifact.WholeDocument(destKind) {
		return nil
	}
	return errf(constants.ExitUnsafeRefused,
		"account %s/%s captured %s as %q but this environment resolves it as %q, "+
			"and the two payload shapes are not interchangeable; under the current driver, %s",
		tool, accountName, artName, storedKind, destKind, verifiedCaptureRemedy(tool, accountName))
}

// snapshotValues resolves every stored payload and raises every snapshot-level
// refusal without touching the live store. buildSwitch uses it as a transaction
// preflight before taking a backup or recapturing the active account; applySnapshot
// keeps using it immediately before its write loop for callers with different
// transaction boundaries.
func snapshotValues(ctx context.Context, be secret.Backend, plan toolPlan) ([]artifact.Value, error) {
	values := make([]artifact.Value, len(plan.Specs))
	for i, sp := range plan.Specs {
		metaArt, ok := plan.Meta.Artifacts[sp.Name]
		if !ok && !sp.IdentityOnly {
			return nil, errf(constants.ExitUnsafeRefused,
				"snapshot %s/%s lacks artifact %s; %s",
				plan.Tool, plan.Account, sp.Name, verifiedCaptureRemedy(plan.Tool, plan.Account))
		}
		// An identity-only artifact missing from an older snapshot applies as absent:
		// metaArt is the zero value, so Present=false removes it live (claude's
		// /oauthAccount identity cache is then refetched from the token).
		//
		// A keychain account recorded in the snapshot is deliberately *not* restored
		// over the spec's. Where a keychain item lives is the adapter's answer for
		// the current environment; the snapshot's is the answer for the environment
		// it was captured in, and applying that one is how kae writes an item the
		// tool never reads (a snapshot taken under one CODEX_HOME applied under
		// another).
		// The snapshot's bytes and the freshly resolved spec must agree on payload
		// shape. They can disagree because the spec comes from the *current*
		// environment while the payload was captured under an earlier one — switching
		// claude's driver between the two is enough — and one of those transitions
		// corrupts silently instead of failing (checkPayloadShape). Refusing before
		// ApplyLive keeps every caller from making a partial live change.
		if err := checkPayloadShape(plan.Tool, plan.Account, sp.Name, metaArt.Kind, sp.Kind); err != nil {
			return nil, err
		}
		value, err := storedValue(ctx, be, metaArt.SecretRef, metaArt.Present, sp.IdentityOnly, func() error {
			return errf(constants.ExitUnsafeRefused,
				"snapshot payload %s is missing; %s",
				metaArt.SecretRef, verifiedCaptureRemedy(plan.Tool, plan.Account))
		})
		if err != nil {
			return nil, err
		}
		values[i] = value
	}
	return values, nil
}

// applySnapshot applies one captured account to the live state.
//
// Every artifact is resolved and every refusal raised *before* the first live
// write. A snapshot can legitimately lack an artifact today's adapter declares —
// it was captured by an older kae, before that artifact was switched — and
// resolving one spec at a time meant the refusal landed after the earlier specs
// had already been written, leaving the tool with a credential set from two
// accounts until the caller's restore undid it. The same ordering covers the
// payload-shape refusal and a missing stored payload.
func (app *App) applySnapshot(ctx context.Context, be secret.Backend, plan toolPlan) error {
	values, err := snapshotValues(ctx, be, plan)
	if err != nil {
		return err
	}
	for i, sp := range plan.Specs {
		if err := app.applyLive(ctx, sp, values[i]); err != nil {
			return err
		}
	}
	return nil
}
