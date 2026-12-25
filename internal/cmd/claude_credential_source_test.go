package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	accountpkg "github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/state"
)

const (
	managedSourceFirst  = "store-00000000000000000000000000000001"
	managedSourceSecond = "store-00000000000000000000000000000002"
)

// managedSourceApp is an App whose data directory has no alias, so the
// generation paths the resolver returns are the paths the fixtures write. It
// registers claude/main, so main's generations can be adopted.
func managedSourceApp(t *testing.T) *App {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := testAppAtHome(home, nil)
	registerClaudeIdentity(t, app, "main")
	return app
}

// registerClaudeIdentity saves claude/name's metadata with the identity
// fixtureClaudeOAuth gives it, as a capture records it, without a snapshot.
func registerClaudeIdentity(t *testing.T, app *App, name string) {
	t.Helper()
	if err := accountpkg.Save(app.Paths.AccountDir(constants.ToolClaude, name), accountpkg.Account{
		Tool: constants.ToolClaude, Name: name, CapturedAt: app.Now(),
		ClaudeIdentityDigest: claudeadapter.OAuthIdentityDigest([]byte(fixtureClaudeOAuth(name))),
	}); err != nil {
		t.Fatal(err)
	}
}

// seedClaudeGeneration creates a private generation of the managed login under
// the shared-run home of place, signed in as the account captureClaude (or
// registerClaudeIdentity) records under the name identity, and, when
// selected, points the selector at it. It registers nothing: a test that
// adopts the generation registers the account first.
func seedClaudeGeneration(t *testing.T, app *App, place, identity, name string, selected bool) string {
	t.Helper()
	return seedClaudeGenerationAs(t, app, place, fixtureClaudeOAuth(identity), name, selected)
}

// seedClaudeGenerationAs is seedClaudeGeneration signed in as the oauthAccount
// object oauthAccount.
func seedClaudeGenerationAs(t *testing.T, app *App, place, oauthAccount, name string, selected bool) string {
	t.Helper()
	root := claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(place))
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, claudeRunConfigName), `{"oauthAccount":`+oauthAccount+`}`)
	if selected {
		writeFile(t, filepath.Join(root, claudeNativeSelectorName), name+"\n")
	}
	return dir
}

// fixtureClaudeOAuth is the oauthAccount captureClaude records for name.
func fixtureClaudeOAuth(name string) string {
	return claudeOAuthAccount(name+"-uuid", name+"-uuid@example.com")
}

// seedClaudePin binds a new directory to claude/account with the ordinary
// shared-mode fragment and its breadcrumb, as kae pin writes them.
func seedClaudePin(t *testing.T, app *App, account string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pinID := paths.PinID(dir)
	target := runTarget{Tool: constants.ToolClaude, Account: account}
	entries := []isolationEntry{app.isolationEntryFor(target, app.Paths.SharedDir(pinID, constants.ToolClaude))}
	writeFile(t, filepath.Join(dir, fragmentRelPath), renderDirFragment("", "shared", entries, nil, nil))
	if err := app.recordPinnedDir(pinID, dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

func fragmentCredDir(t *testing.T, dir string) string {
	t.Helper()
	info, exists, err := readFragmentAt(dir)
	if err != nil || !exists {
		t.Fatalf("fragment in %s: exists=%t err=%v", dir, exists, err)
	}
	return info.CredDirs[constants.ToolClaude]
}

func syncClaude(t *testing.T, app *App, account string) {
	t.Helper()
	if _, err := app.mutateSyncedAndFragment(nil, func(st *state.State) bool {
		if st.Synced == nil {
			st.Synced = map[string]string{}
		}
		st.Synced[constants.ToolClaude] = account
		return true
	}); err != nil {
		t.Fatal(err)
	}
}

func TestResolveCredentialEntrySources(t *testing.T) {
	app := managedSourceApp(t)
	ctx := t.Context()

	entry, ok, err := app.resolveCredentialEntry(ctx, constants.ToolClaude, "main", credentialSourceStore)
	if err != nil || !ok || entry != (envDir{credentialEnvVar(constants.ToolClaude), app.Paths.CredStoreDir(constants.ToolClaude, "main")}) {
		t.Fatalf("store source = %+v, %t, %v", entry, ok, err)
	}

	_, _, err = app.resolveCredentialEntry(ctx, constants.ToolClaude, "main", credentialSourceManaged)
	var refused *cmdError
	if exitOf(err) != constants.ExitUnsafeRefused || !errors.As(err, &refused) || refused.reason != constants.ReloginReasonManagedLoginRequired {
		t.Fatalf("an account with no managed login fell back or failed wrongly: %v", err)
	}

	seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, false)
	if _, _, err := app.resolveCredentialEntry(ctx, constants.ToolClaude, "main", credentialSourceManaged); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("an unselected generation was used: %v", err)
	}
	selected := seedClaudeGeneration(t, app, "main", "main", managedSourceSecond, true)
	entry, ok, err = app.resolveCredentialEntry(ctx, constants.ToolClaude, "main", credentialSourceManaged)
	if err != nil || !ok || entry != (envDir{credentialEnvVar(constants.ToolClaude), selected}) {
		t.Fatalf("managed source = %+v, %t, %v; want %s", entry, ok, err, selected)
	}

	if _, _, err := app.resolveCredentialEntry(ctx, constants.ToolCodex, "main", credentialSourceManaged); exitOf(err) != constants.ExitUnsupported {
		t.Fatalf("codex resolved a managed Claude login: %v", err)
	}
}

// The rendered fragments are compared whole, with the machine-specific roots
// replaced, so a change to any other line of a binding shows here.
func TestClaudeManagedBindingGoldenFragments(t *testing.T) {
	app := managedSourceApp(t)
	ctx := t.Context()
	selected := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	dir := seedClaudePin(t, app, "main")
	before := readFile(t, filepath.Join(dir, fragmentRelPath))
	if err := app.adoptClaudeManagedPin(ctx, dir, "main"); err != nil {
		t.Fatal(err)
	}
	replacer := strings.NewReplacer(app.Paths.DataDir, "$DATA")
	pinID := paths.PinID(dir)
	const wantPin = `# kagikae-managed mise fragment — do not edit by hand.
# Written by ` + "`kae pin`" + `, removed by ` + "`kae unpin`" + `; your mise.toml is never touched.
# kae:profile=
# kae:mode=shared
# kae:account:claude=main
[env]
KAE_PROFILE = ""
CLAUDE_CONFIG_DIR = "$DATA/isolation/$PIN/claude/shared"
CLAUDE_SECURESTORAGE_CONFIG_DIR = "$DATA/isolation/global/claude/main/.shared-run/.native-login/store-00000000000000000000000000000001"
`
	got := strings.ReplaceAll(replacer.Replace(readFile(t, filepath.Join(dir, fragmentRelPath))), pinID, "$PIN")
	if got != wantPin {
		t.Fatalf("managed pin fragment:\n%s\nwant:\n%s\nbefore:\n%s", got, wantPin, before)
	}

	syncClaude(t, app, "main")
	if err := app.adoptClaudeManagedGlobal(ctx, "main"); err != nil {
		t.Fatal(err)
	}
	const wantGlobal = `# kagikae-managed mise fragment — do not edit by hand.
` + globalIsolatedOwnershipLine + `
# Your mise.toml is never touched.
[env]
CLAUDE_CONFIG_DIR = "$DATA/isolation/global/claude/main"
CLAUDE_SECURESTORAGE_CONFIG_DIR = "$DATA/isolation/global/claude/main/.shared-run/.native-login/store-00000000000000000000000000000001"
`
	global, err := readGlobalMiseFile(app.Paths.MiseGlobalFragmentFile())
	if err != nil {
		t.Fatal(err)
	}
	if got := replacer.Replace(global.content); got != wantGlobal {
		t.Fatalf("managed global fragment:\n%s\nwant:\n%s", got, wantGlobal)
	}

	st, err := app.loadState()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]state.ClaudeManagedBinding{
		pinID:                                {Account: "main", LoginDir: selected, Dir: dir},
		constants.ClaudeManagedBindingGlobal: {Account: "main", LoginDir: selected},
	}
	if len(st.ClaudeManagedBindings) != len(want) {
		t.Fatalf("records = %+v", st.ClaudeManagedBindings)
	}
	for key, record := range want {
		if st.ClaudeManagedBindings[key] != record {
			t.Fatalf("record %s = %+v, want %+v", key, st.ClaudeManagedBindings[key], record)
		}
	}
	if raw := readFile(t, app.Paths.StateFile()); !strings.Contains(raw, `"claude_managed_bindings"`) || !strings.Contains(raw, `"login_dir"`) {
		t.Fatalf("state.json does not carry the binding record: %s", raw)
	}
	if ok, err := app.globalFragmentConsistent(st); err != nil || !ok {
		t.Fatalf("the global fragment is not derived from state: %t, %v", ok, err)
	}
}

func TestClaudeManagedAdoptionRefusesWithoutABinding(t *testing.T) {
	app := managedSourceApp(t)
	ctx := t.Context()
	seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	other := seedClaudePin(t, app, "side")
	if err := app.adoptClaudeManagedPin(ctx, other, "main"); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("adopted a directory bound to another account: %v", err)
	}
	if err := app.adoptClaudeManagedPin(ctx, t.TempDir()+"/unbound", "main"); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("adopted an unbound directory: %v", err)
	}
	if err := app.adoptClaudeManagedGlobal(ctx, "main"); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("adopted a global home that is not selected: %v", err)
	}
	st, err := app.loadState()
	if err != nil || len(st.ClaudeManagedBindings) != 0 {
		t.Fatalf("a refused adoption recorded a binding: %+v, %v", st, err)
	}
}

func TestClaudeSelectionChangeRerendersOnlyOptedInBindings(t *testing.T) {
	app := managedSourceApp(t)
	ctx := t.Context()
	registerClaudeIdentity(t, app, "side")
	first := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	sideLogin := seedClaudeGeneration(t, app, "side", "side", managedSourceFirst, true)

	optedA, optedB := seedClaudePin(t, app, "main"), seedClaudePin(t, app, "main")
	legacy := seedClaudePin(t, app, "main")
	side := seedClaudePin(t, app, "side")
	repinned, removed, unmounted := seedClaudePin(t, app, "main"), seedClaudePin(t, app, "main"), seedClaudePin(t, app, "main")
	for _, dir := range []string{optedA, optedB, repinned, removed, unmounted} {
		if err := app.adoptClaudeManagedPin(ctx, dir, "main"); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.adoptClaudeManagedPin(ctx, side, "side"); err != nil {
		t.Fatal(err)
	}
	syncClaude(t, app, "main")
	if err := app.adoptClaudeManagedGlobal(ctx, "main"); err != nil {
		t.Fatal(err)
	}
	legacyBefore := readFile(t, filepath.Join(legacy, fragmentRelPath))
	sideBefore := readFile(t, filepath.Join(side, fragmentRelPath))
	// A later kae pin rewrites the line to the account store; an unpin removes the fragment.
	writeFile(t, filepath.Join(repinned, fragmentRelPath), strings.Replace(readFile(t, filepath.Join(repinned, fragmentRelPath)),
		first, app.Paths.CredStoreDir(constants.ToolClaude, "main"), 1))
	if err := os.Remove(filepath.Join(removed, fragmentRelPath)); err != nil {
		t.Fatal(err)
	}
	// A directory on an unmounted volume is absent as a whole.
	if err := os.Rename(unmounted, unmounted+"-away"); err != nil {
		t.Fatal(err)
	}

	second := seedClaudeGeneration(t, app, "main", "main", managedSourceSecond, true)
	stale, err := app.rerenderClaudeManagedBindings("main", second)
	if err != nil || len(stale) != 1 || stale[0] != (claudeManagedStale{binding: unmounted}) {
		t.Fatalf("stale = %v, err = %v; want only the missing directory", stale, err)
	}
	for _, dir := range []string{optedA, optedB} {
		if got := fragmentCredDir(t, dir); got != second {
			t.Fatalf("opted-in binding %s names %s, want %s", dir, got, second)
		}
	}
	if readFile(t, filepath.Join(legacy, fragmentRelPath)) != legacyBefore {
		t.Fatal("a binding that did not opt in was rewritten")
	}
	if readFile(t, filepath.Join(side, fragmentRelPath)) != sideBefore || fragmentCredDir(t, side) != sideLogin {
		t.Fatal("another account's binding was rewritten")
	}
	if got := fragmentCredDir(t, repinned); got != app.Paths.CredStoreDir(constants.ToolClaude, "main") {
		t.Fatalf("a binding that left the managed login was rewritten to %s", got)
	}
	st, err := app.loadState()
	if err != nil {
		t.Fatal(err)
	}
	for key, record := range st.ClaudeManagedBindings {
		want := second
		switch {
		case record.Account == "side":
			want = sideLogin
		case record.Dir == unmounted:
			want = first
		}
		if record.LoginDir != want {
			t.Fatalf("record %s = %+v, want login %s", key, record, want)
		}
	}
	for _, dir := range []string{repinned, removed} {
		if _, ok := st.ClaudeManagedBindings[paths.PinID(dir)]; ok {
			t.Fatalf("the record of %s survived its binding", dir)
		}
	}
	if len(st.ClaudeManagedBindings) != 5 {
		t.Fatalf("records = %+v", st.ClaudeManagedBindings)
	}
	if !retained(t, app, "main", first) {
		t.Fatal("the generation a missing directory's record names is not retained")
	}
	global, err := readGlobalMiseFile(app.Paths.MiseGlobalFragmentFile())
	if err != nil || !strings.Contains(global.content, `CLAUDE_SECURESTORAGE_CONFIG_DIR = "`+second+`"`) {
		t.Fatalf("the global binding was not re-rendered: %q, %v", global.content, err)
	}
	if ok, err := app.globalFragmentConsistent(st); err != nil || !ok {
		t.Fatalf("global fragment inconsistent after re-render: %t, %v", ok, err)
	}
}

// A pin holds the directory's pin lock, then the shared relogin lease; a
// selection change holds the exclusive relogin lease, then tries pin locks.
// Neither waits, so whichever arrives second yields and nothing is half-moved.
func TestClaudeManagedPinAndSelectionChangeDoNotInterleave(t *testing.T) {
	app := managedSourceApp(t)
	ctx := t.Context()
	first := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	busyDir, freeDir, pending := seedClaudePin(t, app, "main"), seedClaudePin(t, app, "main"), seedClaudePin(t, app, "main")
	for _, dir := range []string{busyDir, freeDir} {
		if err := app.adoptClaudeManagedPin(ctx, dir, "main"); err != nil {
			t.Fatal(err)
		}
	}

	// The selection change holds the relogin lease from another runtime root, and only
	// shares the native one, as a person's relogin does.
	other := *app
	other.Paths.RuntimeDir = t.TempDir()
	canonical, err := other.canonicalClaudeApp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := canonical.acquireClaudeReloginLease(ctx, "main", false, false)
	if err != nil {
		t.Fatal(err)
	}
	native, err := canonical.acquireClaudeNativeLease(ctx, "main", true, false)
	if err != nil {
		t.Fatal(err)
	}
	defer native.Release()
	pendingBefore := readFile(t, filepath.Join(pending, fragmentRelPath))
	if err := app.adoptClaudeManagedPin(ctx, pending, "main"); exitOf(err) != constants.ExitLockBusy {
		t.Fatalf("a pin adopted the managed login during a selection change: %v", err)
	}
	if readFile(t, filepath.Join(pending, fragmentRelPath)) != pendingBefore {
		t.Fatal("a refused pin rewrote its fragment")
	}

	// Meanwhile a kae pin holds busyDir's pin lock.
	pinLock, err := app.acquirePinLock(busyDir)
	if err != nil {
		t.Fatal(err)
	}
	second := seedClaudeGeneration(t, app, "main", "main", managedSourceSecond, true)
	_, stderr := captureStderr(t, func() int {
		app.warnClaudeManagedRerender("main", second)
		return 0
	})
	pinLock.Release()
	selection.Release()
	if !strings.Contains(stderr, busyDir) || strings.Contains(stderr, freeDir) {
		t.Fatalf("warning does not name exactly the binding left behind: %q", stderr)
	}
	if fragmentCredDir(t, busyDir) != first || fragmentCredDir(t, freeDir) != second {
		t.Fatal("re-render did not skip only the locked directory")
	}
	st, err := app.loadState()
	if err != nil || st.ClaudeManagedBindings[paths.PinID(busyDir)].LoginDir != first ||
		st.ClaudeManagedBindings[paths.PinID(pending)].Account != "" {
		t.Fatalf("records = %+v, %v", st.ClaudeManagedBindings, err)
	}
	if !retained(t, app, "main", first) {
		t.Fatal("the generation a skipped binding still names is not retained")
	}

	// The skipped binding converges at the next adoption.
	if err := app.adoptClaudeManagedPin(ctx, busyDir, "main"); err != nil || fragmentCredDir(t, busyDir) != second {
		t.Fatalf("the skipped binding did not converge: %v", err)
	}
}

// Every writer of a reference to the selected login yields to a relogin that shares
// the native lease with it, and leaves its reference as it is; a kae run -s child,
// which writes none, starts.
func TestClaudeReferenceWritersYieldToARelogin(t *testing.T) {
	app := claudeReferenceApp(t, true)
	ctx := t.Context()
	code, out := captureStdout(t, func() int { return runSwitch(ctx, app, commonOpts{Format: formatText}, constants.ToolClaude, "side") })
	mustExit(t, constants.ExitOK, code, out)
	reference := claudeSettingsRef(t, app)
	dir := seedClaudePin(t, app, "main")
	if err := app.adoptClaudeManagedPin(ctx, dir, "main"); err != nil {
		t.Fatal(err)
	}
	syncClaude(t, app, "main")
	if err := app.adoptClaudeManagedGlobal(ctx, "main"); err != nil {
		t.Fatal(err)
	}
	mainLogin := fragmentCredDir(t, dir)
	bound := readFile(t, filepath.Join(dir, fragmentRelPath))
	st := readFile(t, app.Paths.StateFile())

	canonical, err := app.canonicalClaudeApp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	relogin, err := canonical.acquireClaudeReloginLease(ctx, "main", false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer relogin.Release()
	for name, write := range map[string]func() error{
		"pin":       func() error { return app.adoptClaudeManagedPin(ctx, dir, "main") },
		"use -i":    func() error { return app.adoptClaudeManagedGlobal(ctx, "main") },
		"pin again": func() error { _, _, err := app.adoptIfManaged(ctx, "main", true); return err },
		"use -i again": func() error {
			_, _, err := app.claudeGlobalStaysManaged(ctx, []runTarget{{Tool: constants.ToolClaude, Account: "main"}})
			return err
		},
		"use": func() error {
			_, err := app.adoptClaudeReferences(ctx, []toolPlan{{Tool: constants.ToolClaude, Account: "main", Reference: mainLogin}})
			return err
		},
		"rollback": func() error {
			return app.restoreClaudeUserSettingsRef(ctx, backup.SettingsRef{Present: true, Value: mainLogin}, false)
		},
	} {
		if err := write(); exitOf(err) != constants.ExitLockBusy || !strings.Contains(err.Error(), "logging in to claude/main again") {
			t.Errorf("%s during a relogin: %v", name, err)
		}
	}
	if claudeSettingsRef(t, app) != reference || readFile(t, filepath.Join(dir, fragmentRelPath)) != bound || readFile(t, app.Paths.StateFile()) != st {
		t.Error("a refused writer moved a reference")
	}
	if _, release, err := app.adoptRunClaudeLogin(ctx, "main"); err != nil {
		t.Errorf("a run -s child waits for the relogin: %v", err)
	} else {
		release()
	}
}

func TestClaudeGenerationRetention(t *testing.T) {
	app := managedSourceApp(t)
	first := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	if !retained(t, app, "main", first) {
		t.Fatal("the selected generation is not retained")
	}
	second := seedClaudeGeneration(t, app, "main", "main", managedSourceSecond, true)
	if retained(t, app, "main", first) {
		t.Fatal("an unreferenced earlier generation is retained")
	}

	// A record names it.
	dir := seedClaudePin(t, app, "main")
	if _, err := app.mutateState(func(st *state.State) {
		setClaudeManagedBinding(st, paths.PinID(dir), state.ClaudeManagedBinding{Account: "main", LoginDir: first, Dir: dir})
	}); err != nil {
		t.Fatal(err)
	}
	if !retained(t, app, "main", first) {
		t.Fatal("a generation a record names is not retained")
	}

	// A fragment names it after an older kae dropped the record.
	if _, err := app.mutateState(func(st *state.State) { st.ClaudeManagedBindings = nil }); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, fragmentRelPath)
	writeFile(t, path, strings.Replace(readFile(t, path), app.Paths.CredStoreDir(constants.ToolClaude, "main"), first, 1))
	if !retained(t, app, "main", first) {
		t.Fatal("a generation a fragment names is not retained")
	}

	// An unreadable fragment counts as a reference.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if !retained(t, app, "main", first) {
		t.Fatal("an unreadable fragment did not keep the generation")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	// The global fragment names it.
	writeFile(t, app.Paths.MiseGlobalFragmentFile(), "# kagikae-managed mise fragment — do not edit by hand.\n"+globalIsolatedOwnershipLine+
		"\n# Your mise.toml is never touched.\n[env]\nCLAUDE_SECURESTORAGE_CONFIG_DIR = \""+first+"\"\n")
	if !retained(t, app, "main", first) {
		t.Fatal("a generation the global fragment names is not retained")
	}
	if err := os.Remove(app.Paths.MiseGlobalFragmentFile()); err != nil {
		t.Fatal(err)
	}
	if retained(t, app, "main", first) || !retained(t, app, "main", second) {
		t.Fatal("retention does not follow the references")
	}
}

// retained reports whether loginDir must be kept.
func retained(t *testing.T, app *App, account, loginDir string) bool {
	t.Helper()
	return app.claudeGenerationReferenced(t.Context(), account, loginDir)
}

// A global record belongs to the synced account: switching the global home to
// another account drops it, so returning later does not re-apply the opt-in.
func TestGlobalManagedRecordFollowsTheSyncedAccount(t *testing.T) {
	app := managedSourceApp(t)
	ctx := t.Context()
	seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	syncClaude(t, app, "main")
	if err := app.adoptClaudeManagedGlobal(ctx, "main"); err != nil {
		t.Fatal(err)
	}
	syncClaude(t, app, "side")
	syncClaude(t, app, "main")
	st, err := app.loadState()
	if err != nil || len(st.ClaudeManagedBindings) != 0 {
		t.Fatalf("the global record survived a switch: %+v, %v", st, err)
	}
	global, err := readGlobalMiseFile(app.Paths.MiseGlobalFragmentFile())
	want := `CLAUDE_SECURESTORAGE_CONFIG_DIR = "` + app.Paths.CredStoreDir(constants.ToolClaude, "main") + `"`
	if err != nil || !strings.Contains(global.content, want) {
		t.Fatalf("the global fragment did not return to the account store: %q, %v", global.content, err)
	}
	if !slices.Contains(strings.Split(global.content, "\n"), want) {
		t.Fatal("unexpected global fragment shape")
	}
}

// Only the record write fails: the fragment already names the selected
// generation, the record still names the earlier one, and the warning says so.
func TestClaudeManagedRerenderReportsALaggingRecord(t *testing.T) {
	app := managedSourceApp(t)
	ctx := t.Context()
	first := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	dir := seedClaudePin(t, app, "main")
	if err := app.adoptClaudeManagedPin(ctx, dir, "main"); err != nil {
		t.Fatal(err)
	}
	second := seedClaudeGeneration(t, app, "main", "main", managedSourceSecond, true)
	busy, err := lock.Acquire(app.Paths.LocksDir(), lockNameState)
	if err != nil {
		t.Fatal(err)
	}
	stale, err := app.rerenderClaudeManagedBindings("main", second)
	busy.Release()
	if err != nil || len(stale) != 1 || stale[0] != (claudeManagedStale{binding: dir, recordLag: true}) {
		t.Fatalf("stale = %+v, %v", stale, err)
	}
	st, err := app.loadState()
	if err != nil || fragmentCredDir(t, dir) != second || st.ClaudeManagedBindings[paths.PinID(dir)].LoginDir != first {
		t.Fatalf("fragment %s, record %+v, %v", fragmentCredDir(t, dir), st.ClaudeManagedBindings, err)
	}
	if !retained(t, app, "main", first) {
		t.Fatal("the generation a lagging record names is not retained")
	}
	if err := app.adoptClaudeManagedPin(ctx, dir, "main"); err != nil {
		t.Fatal(err)
	}
	if st, err := app.loadState(); err != nil || st.ClaudeManagedBindings[paths.PinID(dir)].LoginDir != second {
		t.Fatalf("the record did not catch up: %+v, %v", st, err)
	}
}

// A data directory reached through an alias: the selection change runs on the
// canonical App, the global fragment keeps the configured spelling of the home
// and the canonical generation path, and it stays derived from state.
func TestClaudeManagedRerenderKeepsTheConfiguredDataSpelling(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := testAppAtHome(home, nil)
	real := filepath.Join(home, "real-data")
	alias := filepath.Join(home, "alias-data")
	if err := os.MkdirAll(real, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, alias); err != nil {
		t.Fatal(err)
	}
	app.Paths.DataDir = alias
	ctx := t.Context()
	registerClaudeIdentity(t, app, "main")
	seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	syncClaude(t, app, "main")
	if err := app.adoptClaudeManagedGlobal(ctx, "main"); err != nil {
		t.Fatal(err)
	}
	seedClaudeGeneration(t, app, "main", "main", managedSourceSecond, true)
	canonical, err := app.canonicalClaudeApp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := canonical.selectedClaudeNativeHome(canonical.Paths.ClaudeSharedRunDir("main"))
	if err != nil || !strings.HasPrefix(selected, real) {
		t.Fatalf("selected = %q, %v", selected, err)
	}
	_, stderr := captureStderr(t, func() int {
		canonical.withConfiguredData(alias).warnClaudeManagedRerender("main", selected)
		return 0
	})
	if stderr != "" {
		t.Fatalf("unexpected warning: %q", stderr)
	}
	st, err := app.loadState()
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := app.globalFragmentConsistent(st); err != nil || !ok {
		t.Fatalf("global fragment inconsistent after an aliased re-render: %t, %v", ok, err)
	}
	global, err := readGlobalMiseFile(app.Paths.MiseGlobalFragmentFile())
	if err != nil || !strings.Contains(global.content, `CLAUDE_CONFIG_DIR = "`+filepath.Join(alias, "isolation", "global", "claude", "main")+`"`) ||
		!strings.Contains(global.content, `CLAUDE_SECURESTORAGE_CONFIG_DIR = "`+selected+`"`) {
		t.Fatalf("global fragment = %q, %v", global.content, err)
	}
}

// Adoption refuses a selected generation that does not sign in as the
// account: a name freed after a rename can still hold the generations the
// earlier account made there. A generation without an identity, or another
// account's, takes the account's own login; a capture without one takes a new
// capture. An identity kae cannot read now is not called missing: the refusal
// names another try first and carries no command. A preview reads no secret backend, so it leaves a capture without
// a recorded digest to the apply, but refuses a generation with no identity.
func TestManagedAdoptionChecksTheIdentity(t *testing.T) {
	const relogin = "kae relogin claude side"
	const recapture = "; capture the account again: "
	const retry = "run the command again, and if it still fails, capture the account again: "
	for _, tc := range []struct {
		name string
		// capture is how claude/side is saved: "digest" records the identity
		// digest, "undated" records it without a capture time, "bare" records
		// none and has no snapshot, "unread" records one from before the digest
		// whose snapshot the secret backend fails to read, "" saves nothing.
		capture string
		// signsInAs is the account the generation signs in as; "" writes a
		// generation without an identity.
		signsInAs   string
		wantRemedy  string
		wantReason  string
		previewPass bool
	}{
		{name: "the account itself", capture: "digest", signsInAs: "side", previewPass: true},
		{name: "another account", capture: "digest", signsInAs: "main", wantRemedy: relogin, wantReason: constants.ReloginReasonOwnershipMismatch},
		{name: "generation without an identity", capture: "digest", wantRemedy: relogin, wantReason: constants.ReloginReasonOwnershipUnverified},
		{name: "capture without a digest or snapshot", capture: "bare", signsInAs: "side", wantRemedy: recapture, wantReason: constants.ReloginReasonOwnershipUnverified, previewPass: true},
		{name: "recorded identity the backend cannot read", capture: "unread", signsInAs: "side", wantRemedy: retry, wantReason: constants.RunAuthUnverified, previewPass: true},
		{name: "no capture metadata", signsInAs: "side", wantRemedy: retry, wantReason: constants.RunAuthUnverified},
		{name: "capture without a capture time", capture: "undated", signsInAs: "side", wantRemedy: retry, wantReason: constants.RunAuthUnverified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := managedSourceApp(t)
			gets := 0
			app.backendForTest = countingGetBackend{failingGetBackend{testBackend(t, app)}, &gets}
			wantGets := 0
			switch tc.capture {
			case "unread":
				wantGets = 1
				if err := accountpkg.Save(app.Paths.AccountDir(constants.ToolClaude, "side"), accountpkg.Account{
					Tool: constants.ToolClaude, Name: "side", CapturedAt: app.Now(),
					Artifacts: map[string]accountpkg.Artifact{claudeadapter.OAuthIdentityArtifact: {
						Present: true, SecretRef: accountpkg.SecretRef(constants.ToolClaude, "side", claudeadapter.OAuthIdentityArtifact),
					}},
				}); err != nil {
					t.Fatal(err)
				}
			case "digest":
				registerClaudeIdentity(t, app, "side")
			case "undated":
				if err := accountpkg.Save(app.Paths.AccountDir(constants.ToolClaude, "side"), accountpkg.Account{
					Tool: constants.ToolClaude, Name: "side",
					ClaudeIdentityDigest: claudeadapter.OAuthIdentityDigest([]byte(fixtureClaudeOAuth("side"))),
				}); err != nil {
					t.Fatal(err)
				}
			case "bare":
				if err := accountpkg.Save(app.Paths.AccountDir(constants.ToolClaude, "side"), accountpkg.Account{
					Tool: constants.ToolClaude, Name: "side", CapturedAt: app.Now(),
				}); err != nil {
					t.Fatal(err)
				}
			}
			dir := seedClaudeGeneration(t, app, "side", tc.signsInAs, managedSourceFirst, true)
			if tc.signsInAs == "" {
				writeFile(t, filepath.Join(dir, claudeRunConfigName), "{}")
			}
			_, release, err := app.claudeManagedAdoption(t.Context(), "side")
			if tc.wantRemedy == "" {
				if err != nil {
					t.Fatal(err)
				}
				release()
			} else {
				var refused *cmdError
				if exitOf(err) != constants.ExitUnsafeRefused || !errors.As(err, &refused) || refused.reason != tc.wantReason ||
					!strings.Contains(err.Error(), tc.wantRemedy) ||
					(refused.recapture != nil) != (tc.wantRemedy == recapture) || (len(refused.relogin) != 0) != (tc.wantRemedy == relogin) {
					t.Fatalf("adoption: %v", err)
				}
			}
			if gets != wantGets {
				t.Fatalf("adoption read the secret backend %d times, want %d", gets, wantGets)
			}
			if _, err := app.resolveClaudeAdoption(t.Context(), "side", claudeIdentityRecorded); (err == nil) != tc.previewPass {
				t.Fatalf("preview: %v", err)
			}
		})
	}
}
