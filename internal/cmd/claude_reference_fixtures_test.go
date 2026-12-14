package cmd

// Fixtures for the shared claude switch, which points the user settings at the target
// account's managed login instead of copying its snapshot (docs/CLI.md § kae use
// Semantics).

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// enrollClaudeManagedLogin selects a managed login for claude/account that signs in
// as identity's fixture account (fixtureClaudeOAuth: identity+"-uuid"), which a
// shared claude switch requires of its target.
func enrollClaudeManagedLogin(t *testing.T, app *App, account, identity string) {
	t.Helper()
	seedClaudeGeneration(t, app, account, identity, managedSourceFirst, true)
}

// backupClaudeCredential takes the backup a transaction that copies claude's saved
// login (kae run -s, and a switch from before the reference) takes of the live claude
// state under the active account, so a rollback has a recorded credential to restore.
// A shared switch records none.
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

// enrollClaudeManagedLogins selects a managed login generation for each named claude
// account, signed in as the account seedClaude(…, name+"-uuid") or captureClaude
// records, so kae use claude applies by reference (docs/CLI.md § kae use
// Semantics). It returns each generation's canonical path: the value the user
// settings reference names after a switch to that account.
func enrollClaudeManagedLogins(t *testing.T, app *App, names ...string) map[string]string {
	t.Helper()
	generations := map[string]string{}
	for _, name := range names {
		generations[name] = canonicalPath(t, seedClaudeGeneration(t, app, name, name, managedSourceFirst, true))
	}
	return generations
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

// seedManagedLoginsOf selects a managed login generation for each named claude
// account, signed in as the identity that account's capture saved, so a shared
// claude switch can point the user settings at it (docs/CLI.md § kae use
// Semantics). The real home gets its ~/.claude, whose user settings the switch
// writes. It returns the generations in the order of names.
func seedManagedLoginsOf(t *testing.T, app *App, names ...string) []string {
	t.Helper()
	be := testBackend(t, app)
	if err := os.MkdirAll(filepath.Dir(app.claudeUserSettingsPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	dirs := make([]string, 0, len(names))
	for _, name := range names {
		ref := account.SecretRef(constants.ToolClaude, name, claudeadapter.OAuthIdentityArtifact)
		identity, found, err := be.Get(context.Background(), ref)
		if err != nil || !found {
			t.Fatalf("claude/%s saved no identity to sign its managed login in as (found=%v, err=%v)", name, found, err)
		}
		root := claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(name))
		dir := filepath.Join(root, managedSourceFirst)
		writeFile(t, filepath.Join(dir, claudeRunConfigName), `{"oauthAccount":`+string(identity)+`}`)
		writeFile(t, filepath.Join(root, claudeNativeSelectorName), managedSourceFirst+"\n")
		dirs = append(dirs, dir)
	}
	return dirs
}

// wantClaudeReference fails t unless the real user settings point ordinary claude
// at the managed login seedManagedLoginsOf selected for claude/account: what a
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
