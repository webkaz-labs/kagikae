package cmd

import (
	"context"
	"crypto/sha256"
	"os"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// runRebind re-binds one tool's credential inside a bound directory to a
// different account without changing the sharing set:
//
//	kae pin <tool> <account>
//
// Valid only inside a directory bound with `kae pin` (it reads the kae-owned
// fragment). Two env entries move on different rules: the **config** entry is
// repointed only in isolated mode, where the dir is re-keyed to the new account,
// because a shared or tree dir is account-agnostic; the **credential** entry moves
// in **every** mode, because the account is what selects that store.
// rebindFragment owns that asymmetry and says why — do not restate it here. The
// fragment's account record and KAE_PROFILE are recomputed (the latter goes empty
// when the new account set matches no named profile). Sessions and settings are
// never disturbed.
func runRebind(ctx context.Context, app *App, opts commonOpts, tool, accountName string, noLink bool) int {
	tool, info, err := app.rebindTarget(tool, accountName, readDirFragment)
	if err != nil {
		return finish(opts, err)
	}

	absDir, err := cwdAbs()
	if err != nil {
		return finish(opts, err)
	}
	pinLock, err := app.acquirePinLock(absDir)
	if err != nil {
		return finish(opts, err)
	}
	defer pinLock.Release()
	preparation, err := app.acquireClaudeStorePreparation(ctx, runTarget{Tool: tool, Account: accountName})
	if err != nil {
		return finish(opts, err)
	}
	defer preparation.Release()
	if err := app.recordPinnedDir(paths.PinID(absDir), absDir); err != nil {
		return finish(opts, err)
	}
	return finish(opts, app.applyRebind(ctx, tool, accountName, absDir, info, noLink, nil))
}

// applyRebind requires the directory's pin lock and the target's Claude preparation lock, when applicable.
func (app *App) applyRebind(ctx context.Context, tool, accountName, absDir string, info fragmentInfo,
	noLink bool, reviewed *rebindPlan,
) error {
	pinID := paths.PinID(absDir)
	be, err := app.secretBackend()
	if err != nil {
		return err
	}
	// The harvest reads a per-directory store twice in one command — the pin-level pass
	// classifies it, then the materializer's chokepoint reads it again before writing —
	// and reads that account's snapshot payload twice with it. Both are the exact shape
	// the switch path already coalesces, so opt in rather than restructure signatures to
	// save a `security` call. Safe here for the same reason it is
	// safe there: nothing between the two reads writes that store (the harvest writes
	// only the account snapshot, and a write invalidates its own cache entry), and no
	// child process runs during a bind — which is the one case both caches warn against.
	ctx = keychain.WithReadCache(secret.WithReadCache(ctx))
	be = secret.Cached(be)

	var profile string
	if reviewed != nil {
		profile = reviewed.Report.AfterProfile
	} else {
		profile, err = app.rebindProfile(info, tool, accountName)
		if err != nil {
			return err
		}
	}

	// The mode is validated before anything is written, including the harvest below: a
	// command that is going to refuse an unrecognized fragment must not leave an
	// account snapshot rewritten behind it.
	mode, known := bindModeFor(info.Mode)
	if !known {
		return errf(constants.ExitError,
			"fragment %s has an unrecognized mode %q", fragmentRelPath, info.Mode)
	}
	// Before anything writes a store: a per-account binding moves to a store keyed
	// by the new account, and an account-agnostic one stays in one store whose
	// credential still belongs to the *previous* account — and `info` is the only
	// thing that names it. Harvesting here is what keeps a re-bind from destroying the
	// login it is re-binding away from (docs/ROADMAP.md).
	// The config dir of the mode the fragment names, for the **new** account: a re-bind keeps
	// the mode and moves the account, so this is what the write below will act for, and the
	// pass has to act for the same directory or it answers a different question (measured —
	// see harvestSupersededDirCredentials). Deriving it from the previous account instead is
	// killed by TestRunRebindIsolatedActsUnderTheNewAccountsConfigDir; hardcoding the shared
	// dir is not, and cannot be: a re-bind never changes the mode, so where the fragment says
	// shared this *is* SharedDir, and where it says isolated the shared dir is not a reader
	// either — the two answers coincide. Written down rather than tested (measured
	// unkillable, 2026-08-08).
	// The credential entry moves in **every** mode, because the account selects the
	// store: a shared-mode re-bind keeps one config dir and still has to point the
	// credential at the new account's own store. An account with a managed login is
	// bound to its selected generation instead, under leases held until the record is
	// written.
	credDir := app.credStoreDir(tool, accountName)
	managed, err := app.claudePinUsesManaged(ctx, absDir, tool, accountName, info)
	if err != nil {
		return err
	}
	managedDir, release, err := app.adoptIfManaged(ctx, accountName, managed)
	if err != nil {
		return err
	}
	defer release()
	if managedDir != "" {
		credDir = managedDir
	}
	nextConfig := mode.storeDir(app.Paths, pinID, tool, accountName)
	app.harvestSupersededDirCredentials(ctx, be, pinID, absDir, tool, info,
		map[string]bindDirs{tool: {Config: nextConfig, Cred: credDir}})
	// One question, one answer, before the prepare: assembling it per branch is how the two
	// bind paths came to encode the polarity as an empty literal in one arm and an
	// expression in the other (modeLabelStale).
	staleLabel := modeLabelStale(info.Mode, info.Accounts[tool], accountName)
	// The mode's full preparer, not writeDirCredential alone: the store also holds the
	// symlinks to the real home that carry settings and sessions, and only the preparer
	// re-creates them. Writing just the credential left a shared re-bind unable to repair
	// a bond dir that had been wiped, while an isolated one could — an asymmetry with no
	// reason behind it. Every preparer writes the credential too, and is idempotent.
	boundDir, err := mode.prepare(app.forPinLogin(tool, managedDir), ctx, be, tool, accountName, pinID, staleLabel)
	if err != nil {
		return mode.rebindFailure(tool, accountName, err)
	}
	// The fragment's config line moves only where the store is keyed by the account; an
	// account-agnostic store is the same directory before and after.
	var envDir string
	if mode.configMovesWithAccount() {
		envDir = boundDir
	}
	// A guarded call writes the same bytes it rendered and validated before
	// starting persistent work. Keep the existing read/transform path for pin.
	if reviewed != nil {
		if boundDir != reviewed.TargetHome || credDir != reviewed.TargetCredential {
			return errf(constants.ExitUnsafeRefused, "invalid directory binding metadata")
		}
		if err := reviewed.PrepareCompanions(); err != nil {
			return err
		}
		current, err := os.ReadFile(fragmentRelPath)
		if err != nil {
			return err
		}
		if sha256.Sum256(current) != reviewed.BeforeDigest {
			return errf(constants.ExitUnsafeRefused, "invalid directory binding metadata")
		}
		if err := patch.WriteFileAtomic(fragmentRelPath, []byte(reviewed.Fragment), 0o644); err != nil {
			return err
		}
	} else {
		companionEntries, redactions, prepareCompanions, err := app.companionPlan(profile)
		if err != nil {
			return err
		}
		if err := prepareCompanions(); err != nil {
			return err
		}
		companionLines := companionFragmentLines(companionEntries)
		if err := rebindFragment(tool, accountName, envDir, credDir, profile, companionLines, redactions); err != nil {
			return l10n.Errorf("update %s: %w", fragmentRelPath, err)
		}
	}

	if tool == constants.ToolClaude {
		app.warnClaudePinSource(absDir, accountName, managedDir)
	}

	// In isolated mode the store is keyed by account, so the previous account's dir
	// is now unreachable and its keychain item would keep that credential with
	// nothing pointing at it. Scoped to this tool: a sibling tool's store is still
	// bound by the same fragment. (Shared and tree modes re-use one dir, so nothing is stale.)
	// `info` is the binding this re-bind replaced, which is what names the account a
	// shared store's credential belongs to (storeAccount) — read before
	// rebindFragment rewrote it.
	pruned := app.pruneDirCredentials(ctx, be, pinID, tool, map[string]bool{boundDir: true}, info, false)
	if reviewed == nil {
		reportPruned(pruned)
	}
	// Only this tool's link moves, matching what the re-bind moved — except under
	// --no-link, which is a statement about the directory rather than about one
	// tool, so it retracts every link kae left here.
	var tools []string
	var want map[string]string
	if noLink {
		// Every linkable tool, wanting none of them: the flag retracts what kae
		// left here rather than only withholding this tool's link.
		tools = linkableTools()
	} else {
		tools = []string{tool}
		// dirExists for the reason wantedStoreLinks has it: a link must resolve to
		// an existing store directory.
		if dirExists(boundDir) {
			want = map[string]string{tool: boundDir}
		}
	}
	linked, removed := app.syncStoreLinks(tools, want)
	if reviewed == nil {
		reportf("Re-bound %s to account %s (%s; sessions/settings unchanged)", tool, accountName, info.Mode)
	}
	excludedVia := ensureGitExcluded(ctx, absDir, linked...)
	if reviewed == nil {
		app.reportStoreLinks(linked, removed, excludedVia)
	}
	return nil
}

func (app *App) rebindTarget(tool, accountName string, readBinding func() (fragmentInfo, bool, error)) (string, fragmentInfo, error) {
	tool, err := canonicalToolAccount(tool, accountName)
	if err != nil {
		return "", fragmentInfo{}, err
	}
	if err := app.requireConfig(); err != nil {
		return "", fragmentInfo{}, err
	}
	if isolationEnvVar(tool) == "" {
		return "", fragmentInfo{}, errf(constants.ExitUnsupported,
			"%s has no per-directory isolation mechanism; nothing to re-bind", tool)
	}
	info, exists, err := readBinding()
	if err != nil {
		return "", fragmentInfo{}, err
	}
	if !exists {
		// Not-found, like every other "this directory is not bound" refusal (unpin).
		// Re-binding needs a binding, so the remedy names the way to make the first
		// one.
		return "", fragmentInfo{}, errf(constants.ExitNotFound,
			"this directory is not bound, so there is nothing to re-bind; to bind %s/%s here, run: %s",
			tool, accountName, profileThenPinRemedy(tool, accountName, "kae pin"))
	}
	// Before the not-bound refusal below, whose remedy — re-pin the profile — is wrong
	// here: a re-pin in this mode would leave the tool on the real home again.
	if m, known := bindModeFor(info.Mode); known && !m.bindsTool(tool) {
		return "", fragmentInfo{}, errf(constants.ExitUnsupported,
			"`kae pin %s <account>` does not apply in this directory: %s",
			tool, modeUnboundMessage(m, tool))
	}
	if _, bound := info.Accounts[tool]; !bound {
		return "", fragmentInfo{}, errf(constants.ExitNotFound,
			"%s is not bound in this directory; re-bind the profile to include it", tool)
	}
	return tool, info, nil
}

func (app *App) rebindProfile(info fragmentInfo, tool, accountName string) (string, error) {
	// KAE_PROFILE follows the directory's effective per-tool accounts: the
	// global state overlaid with the fragment's isolated bindings and this
	// re-bind. It is the matching named profile, or empty (ad-hoc) when none
	// matches — status reads the real per-tool account regardless.
	st, err := app.loadState()
	if err != nil {
		return "", err
	}
	effective := make(map[string]string, len(st.Active)+len(info.Accounts)+1)
	for k, v := range st.Active {
		effective[k] = v
	}
	for k, v := range info.Accounts {
		effective[k] = v
	}
	effective[tool] = accountName
	return app.Config.MatchProfile(effective), nil
}

// credentialArtifactName returns the snapshot artifact name that holds the
// tool's primary credential (matched by pinCredItems). Empty = no credential.
func credentialArtifactName(tool string) string {
	switch tool {
	case constants.ToolClaude:
		return "claude_ai_oauth"
	case constants.ToolCodex:
		return "auth"
	default:
		return ""
	}
}
