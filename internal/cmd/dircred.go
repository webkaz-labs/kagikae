package cmd

// Writing a bound directory's credential copy: the write itself and the
// migration of a pre-split home.

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/freshness"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// errGlobalCredentialStore reports that kae cannot give a bound directory its own
// copy of a tool's credential store, so it must not write one. The store may be
// genuinely global, or scoped in a way kae has not verified for a bound directory
// (codex's keyring item, scoped by an account derived from CODEX_HOME) — either
// way the safe action is the same, and only the adapter may declare otherwise.
//
// Callers differ, matching how a tool with no isolation env var is already
// handled: binding a *set* of tools warns and carries on (the others still bind,
// and the tool's non-auth state is still isolated), while an operation naming the
// tool refuses.
var errGlobalCredentialStore = l10n.Errorf("credential store is not per-directory")

// warnUnisolatableCredential reports whether err is a per-directory credential
// limitation the caller may continue past, printing the warning when it is.
// Emitted here so it precedes the fragment or state write it qualifies, and it
// never changes an exit code.
//
// Only for operations that bind a set of tools resolved from a profile. An
// operation naming one tool and account must let the error through: there the
// unisolatable tool is the whole request, not one row of it.
func warnUnisolatableCredential(err error, tool, account string) bool {
	switch {
	case errors.Is(err, errGlobalCredentialStore):
		// Not "shares the global login": for the one tool that reaches this today
		// (codex under the keyring store) the bound directory resolves a *different*
		// keychain item, so it starts out with no login at all. Say that, and name
		// the fix the user can actually apply.
		warnf("kae cannot bind %s's credential to this directory, so %s may have no login "+
			"here until you log in inside it (its settings and sessions are still isolated)", tool, tool)
		return true
	case exitOf(err) == constants.ExitNotFound || exitOf(err) == constants.ExitAuthMissing:
		warnf("%s/%s has no captured credential, so this directory binds %s without one; "+
			"%s; then re-bind this directory",
			tool, account, tool, verifiedCaptureRemedy(tool, account))
		return true
	}
	return false
}

// writeDirCredential materializes one captured account's credential for a
// per-directory bind, at the location the tool bound to configDir will actually
// read it — and then the identity cache that names it (writeDirIdentity).
//
// The name stays "credential" because every sibling in the dircred files means the same
// thing by it, and only this one grew a second step. The two are not separable
// from a caller's point of view: a bind that switches the credential without the
// identity leaves the directory displaying the previous account, which is the
// defect writeDirIdentity exists to close.
//
// It is the single answer to "where does a bound directory's credential go",
// and it has to be single: that copy used to be written in three places (both
// `kae pin` materializers and the re-bind path), which is how two defects lived
// here at once. Two of the three read the *live* store instead of the account's
// snapshot, so pinning an account that was not currently active seeded the
// directory with whichever credential happened to be live. And all three wrote a
// plaintext file that claude stops reading the moment it namespaces its keychain
// item by the config dir.
//
// The location comes from the adapter, never from this function: resolving the
// specs against an env whose isolation variable already points at configDir yields
// the per-directory keychain service name and the per-directory file path alike.
// Recomputing either here is what let kae's model of the credential's location
// drift away from the tool's in the first place.
//
// A keychain write that fails is returned, never downgraded to a plaintext
// write. The fallback would look like success and reproduce the original defect:
// a credential file in a directory whose tool reads the keychain first.
func (app *App) writeDirCredential(ctx context.Context, be secret.Backend, tool, accountName, configDir string,
	staleLabel bool,
) error {
	if tool == constants.ToolClaude && app.claudePinLogin != "" {
		return app.labelManagedPin(ctx, be, accountName, configDir)
	}
	return app.materializeLockedDirCredential(ctx, be, tool, accountName, configDir, staleLabel, dirCredentialBind)
}

// acquireCredentialStoreLock keeps apart the kae processes that prepare the account's
// credential store for a bind or a launch. A re-login, a purge and a preservation restore
// write it without this lock. A tool without such a store has none.
func (app *App) acquireCredentialStoreLock(tool, accountName string) (*lock.Lock, error) {
	if app.credStoreDir(tool, accountName) == "" {
		return nil, nil
	}
	return app.acquireNamedLock("credential-"+tool+"-"+accountName,
		"another kae process is preparing the credential store for %s/%s; retry shortly", tool, accountName)
}

type dirCredentialUse uint8

const (
	dirCredentialBind dirCredentialUse = iota
	dirCredentialClaudeIsolatedRun
	dirCredentialClaudeSharedRun
)

// materializeDirCredential is materializeLockedDirCredential for a caller that does not
// hold the account's credential store lock.
func (app *App) materializeDirCredential(ctx context.Context, be secret.Backend, tool, accountName, configDir string,
	staleLabel bool, use dirCredentialUse,
) error {
	storeLock, err := app.acquireCredentialStoreLock(tool, accountName)
	if err != nil {
		return err
	}
	defer storeLock.Release()
	return app.materializeLockedDirCredential(ctx, be, tool, accountName, configDir, staleLabel, use)
}

func (app *App) materializeLockedDirCredential(ctx context.Context, be secret.Backend, tool, accountName, configDir string,
	staleLabel bool, use dirCredentialUse,
) error {
	requireAttributed := use == dirCredentialClaudeSharedRun
	artName := credentialArtifactName(tool)
	if artName == "" {
		return nil // the tool has no credential kae materializes per directory
	}
	// Where this account's credential goes, which for a tool that can separate the
	// two is *not* configDir: one store per account, shared by every directory bound
	// to it. Created here because the file driver writes into it and because the
	// sweeps walk the tree to find what exists; the keychain driver needs no
	// directory, and making one anyway keeps the two drivers' layouts comparable.
	dirs := bindDirs{Config: configDir, Cred: app.credStoreDir(tool, accountName)}
	if dirs.Cred != "" {
		if err := os.MkdirAll(dirs.Cred, 0o700); err != nil {
			return l10n.Errorf("create per-account credential store: %w", err)
		}
	}
	// Resolved once for both halves. Asking the adapter twice is not free: codex
	// under `cli_auth_credentials_store = "auto"` probes the keychain to decide which
	// store it is on, so a second resolution is a second `security` subprocess per
	// bind (and a second read of its config.toml).
	specs, err := app.dirSpecs(ctx, tool, dirs)
	if err != nil {
		return err
	}
	sp, ok := specByName(specs, artName)
	if !ok {
		return nil // no such artifact on this platform
	}
	// Writing a keychain item for a bound directory is only isolation if the item
	// belongs to that directory, and the adapter is what declares that its item
	// moves with the isolation variable. Anything else is refused before touching
	// the keychain; the caller decides whether one unisolatable tool is fatal.
	//
	// codex is the case that shows why the declaration is per-adapter and defaults
	// to false. Its item *is* scoped by CODEX_HOME — through the account attribute,
	// not the service name — and codex is now measured resolving a bond-dir-shaped
	// path (symlink included) to the same canonical path kae hashes. What the
	// capability still waits on is the pin round-trip on a real machine
	// (docs/ROADMAP.md), so it stays undeclared rather than assumed.
	if unbindableDirKeychain(sp) {
		return l10n.Errorf("%w: kae cannot give this directory its own %s credential store (%s)",
			errGlobalCredentialStore, tool, isolationEnvVar(tool))
	}
	if requireAttributed {
		if err := app.checkAttributedDirLayout(sp, tool, accountName, dirs.credDirOrConfig(), dirs.Config); err != nil {
			return err
		}
	}
	acc, data, storedKind, err := app.snapshotCredential(ctx, be, tool, accountName, artName)
	if err != nil {
		return err
	}
	if err := checkPayloadShape(tool, accountName, artName, storedKind, sp.Kind); err != nil {
		return err
	}
	// Before any write, like a switch: a saved login that holds other saved logins
	// would bring them into the store, and a store that holds them would lose them.
	if err := refuseStoreOtherLogins(ctx, app.Env.Keychain(), tool, accountName, configDir,
		app.kaeManagedHomeKind(configDir) != constants.ModeSync, sp, data); err != nil {
		return err
	}
	read := readLiveCredential
	var before artifact.Value
	var guard *claudeLaunchHarvestBackend
	harvestBackend := be
	if use != dirCredentialBind {
		readSplit := func(ctx context.Context) (artifact.Value, error) {
			value, err := artifact.ReadLive(ctx, app.Env.Keychain(), sp)
			if err == nil && (requireAttributed || !value.Present) {
				err = app.checkAttributedDirLayout(sp, tool, accountName, dirs.credDirOrConfig())
			}
			return value, err
		}
		guard = &claudeLaunchHarvestBackend{Backend: be, account: accountName, spec: sp, readSplit: readSplit}
		before, err = readSplit(ctx)
		if err != nil {
			return credentialUnconfirmed(tool, accountName)
		}
		if err := checkClaudeLaunchCredentialTie(accountName, sp, before, data); err != nil {
			return err
		}
		harvestBackend = guard
		if use == dirCredentialClaudeIsolatedRun {
			app.migratePreSplitHome(ctx, guard, tool, accountName, configDir)
			if guard.refusal != nil {
				return guard.refusal
			}
			// A successful harvest can change the snapshot even if legacy cleanup fails.
			acc, data, storedKind, err = app.snapshotCredential(ctx, be, tool, accountName, artName)
			if err != nil {
				return err
			}
			if err := checkPayloadShape(tool, accountName, artName, storedKind, sp.Kind); err != nil {
				return err
			}
			before, err = readSplit(ctx)
			if err != nil {
				return credentialUnconfirmed(tool, accountName)
			}
			if err := checkClaudeLaunchCredentialTie(accountName, sp, before, data); err != nil {
				return err
			}
		}
		read = func(context.Context, keychain.Keychain, string, artifact.Spec) ([]byte, freshness.Info, liveCredentialState) {
			return classifyLiveCredential(tool, before, nil)
		}
	}
	// The copy already in this store can be *newer* than the snapshot, and for a
	// tool whose refresh token rotates single-use that makes the overwrite below
	// destructive rather than merely regressive. Harvest before writing, and write
	// whichever copy is newest.
	//
	// This covers the store being written; it cannot see a *sibling* store of the same
	// bound directory, which is what a re-bind to another account moves the credential
	// away from — and, for a binding that predates the per-account credential store, the
	// config store a mode toggle moves off. (A toggle for the same account moves the
	// sessions only: both modes name that account's credential store.) That is the pin-level pass
	// (harvestSupersededDirCredentials), and both are needed: this one is the only
	// harvest on the paths that have no pin at all (`kae use -i`, `kae run -i`).
	snapshotBeforeHarvest := data
	data, _, refused := app.harvestDirCredentialWithRead(ctx, harvestBackend, specs, tool, accountName, acc, dirs, data, attributionSource{Dir: dirs.Config}, read)
	if guard != nil {
		if guard.refusal != nil {
			return guard.refusal
		}
		// data may be a login another kae saved since the check above.
		if err := checkClaudeLaunchCredentialTie(accountName, sp, before, data); err != nil {
			return err
		}
	}
	// **A refusal that cannot preserve is a deletion, and here the store is not this
	// directory's to spend.** When the credential is the *account's* (dirs.Cred is set,
	// so the store is `credstore/<tool>/<account>` and its path names the account), every
	// directory bound to that account reads this one copy — so overwriting it with an
	// older snapshot is not a local action, and under single-use rotation it logs the
	// account out everywhere, up to 8h later, inside the tool.
	//
	// Reachable on any bind whose config dir holds no identity cache to attribute from,
	// which is **every first bind**: the store is created moments earlier, a shared bind
	// deliberately links no `.claude.json`, and writeDirIdentity runs after this. So
	// "use claude in one worktree, then bind a second worktree to the same account"
	// destroyed the only copy that could still refresh. Measured 2026-08-08; before the
	// split this was unreachable, because a fresh directory's own store was empty and
	// readLiveCredential answered liveNothing.
	//
	// Which side to keep is forced by which mistake is *detectable*. Keep, and a bind that
	// should have switched the store may not have — visible, because the tool writes an
	// identity cache there and `kae doctor` reports `identity_drift`, and repairable with
	// one more command. Overwrite, and the copy is gone with nothing to compare against:
	// doctor is silent afterwards, measured. So kae keeps it and says so.
	//
	// Scoped to the **attribution** refusal (`Unattributed`); every other refusal is
	// deliberately left overwriting — not "the other two", because nothing stops a future
	// reason from landing in neither bucket and quietly becoming another one. `Conflicting`
	// is positive evidence that the copy is somebody else's, so this account's credential
	// is elsewhere and the bind has to take effect; the unreadable/undatable case keeps the
	// older behaviour because docs/ROADMAP.md's trade-off is what keeps `kae pin` able to
	// repair a corrupted store at all.
	//
	// The `dirs.Cred != ""` half is a statement of intent, not a live guard, and cannot
	// be killed by a test: the harvest only refuses for a tool whose rotation is measured
	// (claude), and that tool has a credential variable, so dirs.Cred is always set by
	// the time this is reached. It stays because a tool whose per-directory store is
	// account-agnostic must keep overwriting — there the store is one directory's to
	// spend, and the bind is what the user asked for.
	keepLiveCopy := keepsUnattributedCopy(refused, dirs)
	if requireAttributed && !refused.Why.Empty() {
		return credentialUnconfirmed(tool, accountName)
	}
	// The backstop, not the primary voice — for either wording. A bound directory's
	// pin-level pass says this better, because it knows the account and the bound
	// directory and so can name a login remedy, and it records what it said; this site
	// fires only for a store nobody spoke about: a global isolated home (no pin, no pass),
	// or a store the pass could not attribute, had no snapshot for, or never reached.
	// Keying the suppression on the store's *kind* instead looked equivalent and was not:
	// it silenced exactly those cases, which are the destructive ones (both shapes
	// measured, 2026-08-04). The suppression is checked once, and the two wordings sit in
	// one switch, because they are mutually exclusive by construction — keepLiveCopy is
	// only ever true for a refusal.
	//
	// No remedy in either: this function has a *store* path, not the bound directory a
	// login would have to happen in — pinLoginRemedy on a kae-owned store dir names a
	// place logging in would not even work.
	// Keyed on the credential's own location, which is what both speakers are talking
	// about. Keyed on the config dir instead, a `-s` ↔ `-i` toggle of one account said
	// the same thing twice: the two config dirs differ while the credential store is
	// identical.
	if !app.refusalReported[dirs.credDirOrConfig()] {
		// Named by where the credential actually is, which is the account's own store
		// once the two are split — naming the config dir would send the reader to a
		// directory that holds no credential at all.
		clause := dirCredentialRefusalClause(tool, dirs, accountName, refused)
		switch {
		case keepLiveCopy:
			// The trailing clause says why the copy is not this bind's to spend, so it must
			// not restate the reason: paired with "no directory reads this credential yet"
			// the older wording ("holds …'s credential for everything that reads it") read
			// as a contradiction inside one sentence. It separates the **store** (this
			// account's, shared) from the **copy** in it (whoever's), because the one arm
			// below says those are two different accounts four words apart.
			if refused.ForeignToReaders {
				// The only keep where kae knows what happens next. Without it the command
				// still prints its success line and nothing says the directory will go on
				// running somebody else's login.
				warnf("%s — so kae kept it rather than replacing it: the store is %s/%s's and "+
					"shared, so a copy in it is not this bind's to spend; until you log in inside "+
					"this directory it will run that other account",
					clause, tool, accountName)
			} else {
				warnf("%s — so kae kept it rather than replacing it: the store is %s/%s's and "+
					"shared, so a copy in it is not this bind's to spend",
					clause, tool, accountName)
			}
		case !refused.Why.Empty():
			warnf("%s, so this write replaces it", clause)
		}
	}
	// Nothing is written for this artifact when the copy is kept — not the credential, not
	// the stale-file sweep that follows a keychain write, and **not the identity label**.
	// The sweep is obvious: it removes a plaintext copy because an item was just written,
	// and none was. The label is the one that had to be measured, and an earlier version of
	// this fix wrote it: kae's own label is exactly the evidence the next bind's attribution
	// reads, so `kae pin` again in the same directory confirmed against a cache kae had
	// planted and harvested the copy the first bind had refused. Measured 2026-08-08 — a
	// login as another account inside a bound directory, then two ordinary binds elsewhere,
	// and that account's token is filed under this one's name, which is the outcome nothing
	// offline can detect afterwards because the token is opaque.
	// So the rule the rest of this function already states holds here too: the identity
	// follows a **successful credential write** (docs/ADAPTERS.md). Absence is then the
	// honest record of "kae wrote nothing here", and the next cache in this directory is the
	// tool's own — independent evidence, which is what attribution is supposed to read.
	if !keepLiveCopy {
		same := false
		if guard != nil {
			current, err := guard.readSplit(ctx)
			if err != nil ||
				current.Present != before.Present || !bytes.Equal(current.Data, before.Data) {
				return credentialUnconfirmed(tool, accountName)
			}
			_, saved, _, err := app.snapshotCredential(ctx, be, tool, accountName, artName)
			if err != nil || (!bytes.Equal(saved, snapshotBeforeHarvest) && !bytes.Equal(saved, data)) {
				return credentialUnconfirmed(tool, accountName)
			}
			if requireAttributed {
				same = current.Present && bytes.Equal(current.Data, data)
				if current.Present && !same {
					owner := app.sharedStoreAttribution(ctx, be, tool, dirs.Cred, acc, attributionSource{Dir: dirs.Config})
					if !owner.Why.Empty() {
						return credentialUnconfirmed(tool, accountName)
					}
				}
			}
		}
		if !same {
			if err := app.applyLive(ctx, sp, artifact.Value{Data: data, Present: true}); err != nil {
				return l10n.Errorf("write %s credential for account %s: %w", tool, accountName, err)
			}
		}
		if sp.Kind == constants.KindKeychain {
			// The keychain item is what the tool reads (reads try it first and only fall
			// back to the file), so once kae has written it a plaintext copy in the bound
			// directory is a credential nothing reads, and kae removes it rather than
			// leaving a stale secret on disk forever.
			//
			// Inside the keep guard because it follows the *write*, not because the file could
			// be the copy being preserved — on this platform the harvest read the **item**, so
			// the file was never what it judged. The reason it must not run without the write
			// is the condition spelled out below: the file is only known-superseded once an
			// item has just been written.
			//
			// Stated as the condition it rests on, not as an absolute: **while the tool
			// keeps preferring the item**, the file cannot come back and cannot hold
			// anything newer than what was just written — claude's first refresh promotes a
			// file store to an item and deletes the file (docs/VALIDATION.md), so a file
			// beside a live item is not a state upstream produces. If that ever changes,
			// this removal is a harvest kae skips: the harvest above reads the credential
			// artifact the adapter resolves, which is the item, and never this file.
			// Both directories, because the split moved where the tool would write that
			// file: the account's credential store is where it lands now, and the config
			// dir is where a directory bound before the split left one. Removing only the
			// first would leave that older copy readable forever — and it is a copy of a
			// *different* login by then, since the item this write just made is the one the
			// tool reads.
			for _, dir := range []string{dirs.credDirOrConfig(), configDir} {
				for _, name := range app.pinCredItems(tool) {
					stale := filepath.Join(dir, name)
					if err := os.Remove(stale); err != nil && !os.IsNotExist(err) {
						return l10n.Errorf("remove superseded credential copy %s: %w", stale, err)
					}
				}
			}
		}
	}
	if keepLiveCopy {
		// The directory is bound and the copy it reads is intact; there is nothing of kae's
		// to *record* here. There is something of kae's to **retract**, and leaving it is the
		// one way a keep destroys what it kept.
		//
		// A bind that moves a directory to another account leaves the previous binding's
		// label in its config dir, because a keep writes none. On the next run the fragment
		// names the new account, so this directory *is* one of the store's readers — and its
		// stale label is then read as this directory's own reading of the new account's
		// store, which makes it a conflicting reader and `Conflicting` overwrites the copy
		// the first run preserved. Measured 2026-08-08: two identical `kae pin` calls, the
		// first keeping and the second destroying, with a success line both times.
		//
		// **Only where the caller established the label is stale** (modeLabelStale),
		// and among those only one that **disagrees**. A label that disagrees has two causes
		// wanting opposite actions — left by a previous binding, or written by a login in this
		// very directory — and what separates them is the **mode**, not the reader set: a
		// shared config dir is one per pin×tool, so a change of account makes its label kae's
		// leftover; an account-keyed one (isolated, and the globally isolated home) only ever
		// held labels written while bound to that account, so a disagreement there is a live
		// login.
		//
		// Two derivations were tried and are wrong; both destroyed a login, both measured
		// 2026-08-08. Keyed on the **label alone**, this deleted the live kind on the disagree
		// arm, after which the next identical run saw one silent reader and one confirming
		// sibling, confirmed, and harvested the foreign token — the mis-filing the reader model
		// exists to stop, reopened from the other side. Keyed on **reader membership**, it
		// broke on the enumeration-incomplete arm, where the walk answers "no readers" and so
		// reads every directory as a stranger: an unrelated leftover store root then made kae
		// delete a live label. Do not restore either.
		//
		// Not consulting the walk is the property that makes the mode-derived gate better
		// rather than merely different: on the `!complete` keep the retract is still right,
		// because "a shared config dir whose bound account changed holds a leftover" is true
		// whoever reads the store.
		//
		// A label that agrees is honest evidence and one kae cannot read is left for the same
		// reason an unreadable credential is — kae has not established that it is wrong.
		// Absence is what a first bind already leaves, so this makes the two states the same one.
		if staleLabel && dirIdentityConfirms(ctx, app.Env.Keychain(), be, specs, acc, configDir).Conflicting {
			if err := app.retractDirIdentity(ctx, specs, configDir); err != nil {
				warnf("the %s identity cache in this directory still names the account it was "+
					"bound to before, and kae could not remove it (%v), so the "+
					"next bind may read it as this directory's own and replace the credential kae just kept; in this directory, run: kae relogin %s",
					tool, err, tool)
			}
		}
		return nil
	}
	// Last, and on both store kinds — a file credential needs the matching identity
	// exactly as much as a keychain item does. This used to `return nil` above for a
	// non-keychain spec, which would have skipped the identity on every Linux bind.
	//
	// The only failure in this function that warns instead of returning, and the
	// asymmetry is deliberate. An identity is a label — "losing it is safe" is the
	// property the adapter asserts by marking the artifact `IdentityOnly` — while the
	// credential above is the bind. Returning here would also abandon the caller
	// mid-bind: `kae pin` gives up before writing its mise fragment, so the directory
	// would be left with a fresh private credential and no binding pointing at it.
	// A malformed `.claude.json` the tool left behind, or a momentarily unreadable
	// secret store, is not a reason for that.
	app.applyDirIdentity(ctx, be, specs, acc, configDir)
	return nil
}

// applyDirIdentity is writeDirIdentity whose failure only warns.
func (app *App) applyDirIdentity(ctx context.Context, be secret.Backend, specs []artifact.Spec, acc account.Account, configDir string) {
	if err := app.writeDirIdentity(ctx, be, specs, acc, configDir); err != nil {
		warnf("could not apply %s's identity cache for account %s in this directory (%v); "+
			"%s may display another account until you log in inside it",
			acc.Tool, acc.Name, err, acc.Tool)
	}
}

// claudeLaunchHarvestBackend rechecks both stores before a launch can
// replace a snapshot. A failed legacy harvest also keeps the original copy.
type claudeLaunchHarvestBackend struct {
	secret.Backend
	account   string
	spec      artifact.Spec
	readSplit func(context.Context) (artifact.Value, error)
	refusal   error
}

func (be *claudeLaunchHarvestBackend) Set(ctx context.Context, key string, candidate []byte) error {
	if err := be.check(ctx, key, candidate); err != nil {
		be.refusal = err
		return err
	}
	return be.Backend.Set(ctx, key, candidate)
}

func (be *claudeLaunchHarvestBackend) check(ctx context.Context, key string, candidate []byte) error {
	const tool = constants.ToolClaude
	current, liveErr := be.readSplit(ctx)
	saved, found, savedErr := be.Get(ctx, key)
	if liveErr != nil || savedErr != nil || !found {
		return credentialUnconfirmed(tool, be.account)
	}
	if err := checkClaudeLaunchCredentialTie(be.account, be.spec, current, saved); err != nil {
		return err
	}
	if err := checkClaudeLaunchCredentialTie(be.account, be.spec, current, candidate); err != nil {
		return err
	}
	if !bytes.Equal(saved, candidate) && !supersedes(freshnessOf(tool, candidate), freshnessOf(tool, saved)) {
		return credentialUnconfirmed(tool, be.account)
	}
	return nil
}

func checkClaudeLaunchCredentialTie(accountName string, spec artifact.Spec, live artifact.Value, snapshot []byte) error {
	if !live.Present || bytes.Equal(live.Data, snapshot) {
		return nil
	}
	liveInfo, savedInfo := freshnessOf(constants.ToolClaude, live.Data), freshnessOf(constants.ToolClaude, snapshot)
	if !orderable(liveInfo) || !orderable(savedInfo) || supersedes(liveInfo, savedInfo) || supersedes(savedInfo, liveInfo) {
		return nil
	}
	if spec.Kind == constants.KindKeychain {
		liveOAuth, liveOK, liveErr := patch.GetPointer(live.Data, spec.Pointer)
		savedOAuth, savedOK, savedErr := patch.GetPointer(snapshot, spec.Pointer)
		if liveErr == nil && savedErr == nil && liveOK && savedOK && bytes.Equal(liveOAuth, savedOAuth) {
			return nil
		}
	}
	return errf(constants.ExitUnsafeRefused, "kae cannot order the existing Claude credential and snapshot for %s because their contents differ and their expiry is the same; both copies were kept", accountName)
}

func (app *App) checkAttributedDirLayout(spec artifact.Spec, tool, accountName string, dirs ...string) error {
	if spec.Kind != constants.KindKeychain {
		return nil
	}
	for _, dir := range dirs {
		for _, name := range app.pinCredItems(tool) {
			if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
				return credentialUnconfirmed(tool, accountName)
			}
		}
	}
	return nil
}

// migratePreSplitHome harvests and then removes the credential a **global isolated
// home** still holds at its own name, from before kae gave each account one
// credential store. Call it before materializing that home, under one hold of the
// account's credential store lock.
//
// It is the global-isolated counterpart of harvestSupersededDirCredentials, and it
// exists for the same reason that pass does: the write path can only see the store
// it is writing, which since the split is the account's, so a copy left at the
// home's own name is invisible to it. A bound directory gets this from the pin-level
// pass and the sweep that follows it; `kae use -i` and `kae run -i` have neither, so
// without this their pre-split homes silently revert to an older snapshot copy —
// which under single-use rotation is a logout, with no finding anywhere
// (`credential_unsplit` walks bound directories only).
//
// Every refusal the harvest and the delete already have applies: an unattributable,
// unreadable or unpreservable copy is left where it is.
func (app *App) migratePreSplitHome(ctx context.Context, be secret.Backend, tool, accountName, home string) {
	// The only question this function answers by itself: is there anywhere to migrate
	// *to*. A tool that keeps its credential in its home has nothing to move, and a
	// home that already is the credential store is not pre-split.
	if credDir := app.credStoreDir(tool, accountName); credDir == "" || credDir == home {
		return
	}
	// Everything after that is the sweep, so it *is* the sweep. `migrating: true` is
	// what says this copy is no longer the one that home reads, which is the same
	// statement the kept-store exception makes for a bound directory; `purging: false`
	// keeps the account-gone copy the same way a bind does. Written as a call rather
	// than a second body because the two used to be one, and removeDirCredential's own
	// comment said the pair "must not disagree about one state" — which is a hazard
	// recorded rather than removed. Two quality lenses found it independently.
	// No Account on the store: removeDirCredential reads Tool, dirs() and CredDir and
	// never that field, and setting it would suggest to the next reader that it is
	// consulted here the way storeAccount consults it for the sweep's own walk.
	store := dirStore{Tool: tool, Dir: home}
	if _, err := app.removeDirCredential(ctx, be, store, accountName, false, true); err != nil {
		warnf("could not migrate the pre-split %s credential in %s (%v); any copy still "+
			"there is one nothing reads, and a refresh of it elsewhere would invalidate this "+
			"account's",
			tool, app.displayPath(home), err)
	}
}
