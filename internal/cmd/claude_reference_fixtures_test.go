package cmd

// Fixtures for the shared claude switch, which points the user settings at the target
// account's managed login instead of copying its snapshot (docs/CLI.md § kae use
// Semantics).

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"
)

// enrollClaudeManagedLogin selects a managed login generation for claude/account,
// signed in as the account seedClaude(…, account+"-uuid") or captureClaude records,
// which a shared claude switch requires of its target (docs/CLI.md § kae use
// Semantics). The real home gets its ~/.claude, whose user settings the switch
// writes. It returns the generation's canonical path: the value the user settings
// reference names after a switch to the account. A generation that signs in as
// another account is seedClaudeGeneration's.
func enrollClaudeManagedLogin(t *testing.T, app *App, account string) string {
	t.Helper()
	prepareClaudeReferenceHome(t, app)
	return canonicalPath(t, seedClaudeGeneration(t, app, account, account, managedSourceFirst, true))
}

// captureClaudeManaged is captureClaudeAt followed by enrollClaudeManagedLogin: an
// account a shared claude switch can select.
func captureClaudeManaged(t *testing.T, app *App, account, token string, expiresAt time.Time) {
	t.Helper()
	captureClaudeAt(t, app, account, token, expiresAt)
	enrollClaudeManagedLogin(t, app, account)
}

// assumeClaudeManagedLogins makes app a platform where kae enrolls managed Claude
// logins, as on macOS: a test App reports linux (testApp), and a managed login
// exists only where kae can enroll one (claudeManagedLoginPlatform).
func assumeClaudeManagedLogins(app *App) {
	app.assumeManagedLogins = true
}

// testNewManagedLoginApp is testNewApp on such a platform, for a command that builds
// its own App over a fixture with managed logins.
func testNewManagedLoginApp(configPath string) *App {
	app := testNewApp(configPath)
	assumeClaudeManagedLogins(app)
	return app
}

// withoutAssumedClaudeManagedLogins undoes assumeClaudeManagedLogins, for a case
// that checks a platform where kae enrolls no managed login after a fixture that
// assumed one.
func withoutAssumedClaudeManagedLogins(app *App) {
	app.assumeManagedLogins = false
}

// dropClaudeManagedLogins leaves accounts with no selected managed login, for a case
// about the credential store on a platform where kae enrolls managed logins.
func dropClaudeManagedLogins(t *testing.T, app *App, accounts ...string) {
	t.Helper()
	for _, account := range accounts {
		if err := os.Remove(filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(account)), claudeNativeSelectorName)); err != nil {
			t.Fatal(err)
		}
	}
}

// managedClaudeLoginOf is the managed login enrollClaudeManagedLogin selected for
// claude/account, as a binding names it.
func managedClaudeLoginOf(t *testing.T, app *App, account string) string {
	t.Helper()
	return canonicalPath(t, filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(account)), managedSourceFirst))
}

// stubClaudeLoginRevision answers every probe of a managed login's item revision,
// for the rest of t, with an item last modified at modified, or with no item when
// modified is zero.
func stubClaudeLoginRevision(t *testing.T, modified time.Time) {
	t.Helper()
	previous := probeClaudeLoginRevision
	t.Cleanup(func() { probeClaudeLoginRevision = previous })
	probeClaudeLoginRevision = func(*App, context.Context, string, string, string) (keychain.LoginItemRevision, error) {
		if modified.IsZero() {
			return keychain.LoginItemRevision{}, os.ErrNotExist
		}
		return keychain.LoginItemRevision{Modified: modified}, nil
	}
}

// prepareClaudeReferenceHome creates the real home's ~/.claude, which holds the user
// settings a shared claude switch writes. On macOS, which an App the test builds
// later (testNewApp) can report, a switch and a quota read also probe the selected
// generation's Keychain item for its revision (docs/DATA-MODEL.md § Claude login
// revisions); a fixture generation has no item.
func prepareClaudeReferenceHome(t *testing.T, app *App) {
	t.Helper()
	assumeClaudeManagedLogins(app)
	if err := os.MkdirAll(filepath.Dir(app.claudeUserSettingsPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	stubClaudeLoginRevision(t, time.Time{})
}

// backupClaudeCredential takes the backup a switch from before the reference took of
// the live claude state under the active account, so a rollback has a recorded
// credential to restore. A switch by reference and a claude run -s on the managed
// login record none.
func backupClaudeCredential(t *testing.T, app *App) backup.Meta {
	t.Helper()
	ctx := context.Background()
	st, err := app.loadState()
	if err != nil {
		t.Fatal(err)
	}
	plan, err := app.planTool(ctx, constants.ToolClaude, st.Active[constants.ToolClaude])
	if err != nil {
		t.Fatal(err)
	}
	meta, err := app.createBackup(ctx, testBackend(t, app), []toolPlan{plan}, st, constants.BackupReasonSwitch)
	if err != nil {
		t.Fatal(err)
	}
	return meta
}

// captureCodexAuth captures codex/account from a live auth.json holding payload.
func captureCodexAuth(t *testing.T, app *App, account, payload string) {
	t.Helper()
	seedCodex(t, app, "")
	writeFile(t, codexAuthFile(app), payload)
	code, out := captureStdout(t, func() int {
		return runCapture(context.Background(), app, commonOpts{Format: formatText}, constants.ToolCodex, account)
	})
	mustExit(t, constants.ExitOK, code, out)
}

// pointClaudeSettingsAtTheOrdinaryLogin writes the empty reference a rollback of the
// first switch by reference leaves, which selects the global login item: the state in
// which that item is live and a switch still recaptures from it (docs/CLI.md § kae
// use Semantics).
func pointClaudeSettingsAtTheOrdinaryLogin(t *testing.T, app *App) {
	t.Helper()
	if err := app.writeClaudeUserSettingsValue("", ""); err != nil {
		t.Fatal(err)
	}
}

// enrollClaudeManagedLogins is enrollClaudeManagedLogin for each named account,
// keyed by name.
func enrollClaudeManagedLogins(t *testing.T, app *App, names ...string) map[string]string {
	t.Helper()
	generations := map[string]string{}
	for _, name := range names {
		generations[name] = enrollClaudeManagedLogin(t, app, name)
	}
	return generations
}

// withoutUnconfirmedOwner drops from out the warning about whose managed login a
// switch selects (confirmClaudeLoginOwner): a fixture generation that holds no
// credential, or one without account ids, gives it, and the caller checks other output.
func withoutUnconfirmedOwner(out string, accounts ...string) string {
	for _, account := range accounts {
		warning := msgf("kae could not confirm that the managed login of claude/%s belongs to that account, and goes on; if Claude shows another account, run: %s",
			account, claudeReloginCommand(account))
		out = strings.ReplaceAll(out, "kae: warning: claude: "+l10n.Render(warning)+"\n", "")
	}
	return out
}

// claudeSettingsRef is the credential directory entry of the real Claude user
// settings, which a claude switch writes in place of the global login.
func claudeSettingsRef(t *testing.T, app *App) claudeUserSettingsRef {
	t.Helper()
	ref, err := app.readClaudeUserSettingsRef()
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

// wantClaudeSettingsRef fails t unless the credential directory entry of the real
// Claude user settings is want; what names the step that should have left it.
func wantClaudeSettingsRef(t *testing.T, app *App, want claudeUserSettingsRef, what string) {
	t.Helper()
	if got := claudeSettingsRef(t, app); got != want {
		t.Fatalf("%s: the user settings reference = %+v, want %+v", what, got, want)
	}
}

// seedManagedLoginsOf is enrollClaudeManagedLogin for each named account of a
// fixture whose captures do not follow seedClaude's identities: each generation
// signs in as the identity that account's capture saved.
func seedManagedLoginsOf(t *testing.T, app *App, names ...string) {
	t.Helper()
	be := testBackend(t, app)
	prepareClaudeReferenceHome(t, app)
	for _, name := range names {
		ref := account.SecretRef(constants.ToolClaude, name, claudeadapter.OAuthIdentityArtifact)
		identity, found, err := be.Get(context.Background(), ref)
		if err != nil || !found {
			t.Fatalf("claude/%s saved no identity to sign its managed login in as (found=%v, err=%v)", name, found, err)
		}
		seedClaudeGenerationAs(t, app, name, string(identity), managedSourceFirst, true)
	}
}

// wantClaudeReference fails t unless the real user settings point ordinary claude
// at the managed login enrollClaudeManagedLogin selected for claude/account: what a
// shared claude switch to that account leaves live (docs/ADAPTERS.md § User
// settings reference).
func wantClaudeReference(t *testing.T, app *App, account string) {
	t.Helper()
	ref, err := app.readClaudeUserSettingsRef()
	if err != nil {
		t.Fatalf("read the Claude user settings reference: %v", err)
	}
	want, err := filepath.EvalSymlinks(filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(account)), managedSourceFirst))
	if err != nil {
		t.Fatal(err)
	}
	got := ref.Value
	if resolved, err := filepath.EvalSymlinks(got); err == nil {
		got = resolved
	}
	if !ref.Present || got != want {
		t.Fatalf("the user settings reference = %+v, want the managed login of claude/%s (%s)", ref, account, want)
	}
}

// globalIsolatedHomeMaterialized reports whether kae use -i prepared the global
// isolated home of tool/account. The account's managed login lives under that home
// (.shared-run), so the home directory alone exists without any use -i.
func globalIsolatedHomeMaterialized(t *testing.T, app *App, tool, account string) bool {
	t.Helper()
	entries, err := os.ReadDir(app.Paths.GlobalIsolatedHomeDir(tool, account))
	if os.IsNotExist(err) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != filepath.Base(app.Paths.ClaudeSharedRunDir(account)) {
			return true
		}
	}
	return false
}

// newClaudeResidentFixture is newResidentFixture whose claude accounts each have
// a selected managed login, which a shared claude switch requires.
func newClaudeResidentFixture(t *testing.T) *residentFixture {
	t.Helper()
	f := newResidentFixture(t)
	seedManagedLoginsOf(t, f.app, "main", "side")
	return f
}

// applyClaudeTestApp is applyTestApp whose claude accounts each have a selected
// managed login, which a shared claude switch requires.
func applyClaudeTestApp(t *testing.T, envVars map[string]string) *App {
	t.Helper()
	app := applyTestApp(t, envVars)
	seedManagedLoginsOf(t, app, "main", "side")
	return app
}

// adoptClaudeManagedPin puts a directory seedClaudePin bound on account's managed
// login without the stores kae pin prepares.
func (app *App) adoptClaudeManagedPin(ctx context.Context, absDir, account string) error {
	const tool = constants.ToolClaude
	entry, release, err := app.claudeManagedAdoption(ctx, account)
	if err != nil {
		return err
	}
	defer release()
	path := filepath.Join(absDir, fragmentRelPath)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	info := parseDirFragment(string(data))
	current := info.CredDirs[tool]
	if info.Accounts[tool] != account || current == "" {
		return claudeNotBound(absDir, account)
	}
	if err := writeCredentialLine(path, string(data), current, entry.dir); err != nil {
		return err
	}
	return app.recordClaudePinSource(absDir, account, entry.dir)
}
