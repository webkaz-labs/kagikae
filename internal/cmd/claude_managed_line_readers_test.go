package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// aliasedManagedSourceApp is managedSourceApp with its data directory reached
// through a symlink, so the canonical spelling a managed line carries differs
// from the configured one every other line carries.
func aliasedManagedSourceApp(t *testing.T) (app *App, canonical string) {
	t.Helper()
	app = managedSourceApp(t)
	canonical = filepath.Join(app.Env.Home, "real-data")
	alias := filepath.Join(app.Env.Home, "alias-data")
	if err := os.MkdirAll(canonical, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(canonical, alias); err != nil {
		t.Fatal(err)
	}
	app.Paths.DataDir = alias
	return app, canonical
}

func TestClaudeManagedLineAccount(t *testing.T) {
	app, canonicalData := aliasedManagedSourceApp(t)
	canonical := app.Paths
	canonical.DataDir = canonicalData
	generation := func(p paths.Paths, account, name string) string {
		return filepath.Join(claudeNativeStoreRoot(p.ClaudeSharedRunDir(account)), name)
	}
	// A spelling that is neither the configured nor the canonical one, which
	// managed renewal already accepted.
	thirdSpelling := filepath.Join(app.Env.Home, "third-data")
	if err := os.Symlink(canonicalData, thirdSpelling); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, dir, want string
	}{
		{"canonical spelling", generation(canonical, "main", managedSourceFirst), "main"},
		{"configured spelling", generation(app.Paths, "side", managedSourceFirst), "side"},
		{"credential store", app.Paths.CredStoreDir(constants.ToolClaude, "main"), ""},
		{"shared-run home", app.Paths.ClaudeSharedRunDir("main"), ""},
		{"not a generation name", generation(canonical, "main", "store-1"), ""},
		{"selector", generation(canonical, "main", claudeNativeSelectorName), ""},
		{"unclean", generation(canonical, "main", managedSourceFirst) + "/", ""},
		{"relative", filepath.Join("isolation", "global", "claude", "main", ".shared-run", ".native-login", managedSourceFirst), ""},
		{"another tool", filepath.Join(canonical.GlobalIsolatedHomeDir(constants.ToolCodex, "main"), ".shared-run", ".native-login", managedSourceFirst), ""},
		{"another data directory", generation(paths.Paths{DataDir: filepath.Join(app.Env.Home, "other")}, "main", managedSourceFirst), ""},
		{"third spelling", generation(paths.Paths{DataDir: thirdSpelling}, "main", managedSourceFirst), "main"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := claudeManagedLinePlace(app.Paths, tc.dir); got != tc.want {
				t.Fatalf("claudeManagedLinePlace(%s) = %q, want %q", tc.dir, got, tc.want)
			}
		})
	}
	// The launch classifier decomposes a generation the same way.
	if got := claudeSharedRunAccount(app.Paths, generation(canonical, "main", managedSourceFirst)); got != "main" {
		t.Fatalf("claudeSharedRunAccount read a canonical generation as %q", got)
	}
	if app.isClaudeManagedLine("side", generation(canonical, "main", managedSourceFirst)) {
		t.Fatal("a generation of main was taken as side's managed line")
	}
	if app.isClaudeManagedLine("", app.Paths.CredStoreDir(constants.ToolClaude, "main")) {
		t.Fatal("a binding with no account matched a value that is no managed line")
	}
}

// A global command inside a directory whose fragment names a generation must
// hide that value as it hides a credential store path, and a login flow there
// must see kae's isolation rather than the real home.
func TestGlobalScopeHidesAManagedLine(t *testing.T) {
	app, canonicalData := aliasedManagedSourceApp(t)
	canonical := app.Paths
	canonical.DataDir = canonicalData
	credVar := credentialEnvVar(constants.ToolClaude)
	for _, tc := range []struct {
		name, value string
		hidden      bool
	}{
		{"managed line", filepath.Join(claudeNativeStoreRoot(canonical.ClaudeSharedRunDir("main")), managedSourceFirst), true},
		{"credential store", app.Paths.CredStoreDir(constants.ToolClaude, "main"), true},
		{"user directory", filepath.Join(app.Env.Home, "own-claude-store"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scoped := *app
			env := map[string]string{credVar: tc.value}
			scoped.Env.Getenv = func(key string) string { return env[key] }
			scoped.Env.LookupEnv = func(key string) (string, bool) { value, ok := env[key]; return value, ok }
			if envVar, _ := scoped.kaeIsolationVar(constants.ToolClaude); (envVar == credVar) != tc.hidden {
				t.Fatalf("kaeIsolationVar = %q, kae-set %t", envVar, tc.hidden)
			}
			scoped.applyGlobalScope()
			if scoped.Env.IsSet(credVar) == tc.hidden || (scoped.Env.Getenv(credVar) == "") != tc.hidden {
				t.Fatalf("global scope hid %q: set=%t", tc.value, scoped.Env.IsSet(credVar))
			}
		})
	}
}

// uninstall removes exact generated content, and a managed line is generated
// content of the binding's own account. The generation itself is retained.
func TestUninstallRecognisesAManagedLine(t *testing.T) {
	app := managedSourceApp(t)
	ctx := t.Context()
	selected := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	dir := seedClaudePin(t, app, "main")
	store := readFile(t, filepath.Join(dir, fragmentRelPath))
	if !app.ownedUninstallFragment(dir, store) {
		t.Fatal("the store line is no longer recognised")
	}
	if err := app.adoptClaudeManagedPin(ctx, dir, "main"); err != nil {
		t.Fatal(err)
	}
	managed := readFile(t, filepath.Join(dir, fragmentRelPath))
	if !strings.Contains(managed, selected) {
		t.Fatalf("fixture fragment does not name the generation:\n%s", managed)
	}
	if !app.ownedUninstallFragment(dir, managed) {
		t.Fatal("a managed line was not recognised as generated content")
	}
	other := filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir("side")), managedSourceFirst)
	for name, content := range map[string]string{
		"another account's generation":  strings.Replace(managed, selected, other, 1),
		"a path beside the generations": strings.Replace(managed, selected, filepath.Join(filepath.Dir(selected), "custom"), 1),
	} {
		if app.ownedUninstallFragment(dir, content) {
			t.Fatalf("%s was taken as generated content", name)
		}
	}

	// The global fragment left behind after synced was cleared: its managed
	// line is inferred with the account.
	syncClaude(t, app, "main")
	if err := app.adoptClaudeManagedGlobal(ctx, "main"); err != nil {
		t.Fatal(err)
	}
	global := readFile(t, app.Paths.MiseGlobalFragmentFile())
	if err := state.Save(app.Paths.StateFile(), state.New()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, content string
		want          string
	}{
		{"managed line", global, constants.UninstallRemove},
		{"another account's generation", strings.Replace(global, selected, other, 1), constants.UninstallManual},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeFile(t, app.Paths.MiseGlobalFragmentFile(), tc.content)
			plan := app.planUninstall(ctx, commonOpts{DryRun: true}, nil, filepath.Join(app.Env.Home, "kae"))
			action := ""
			for _, op := range plan.operations {
				if op.item.Path == app.Paths.MiseGlobalFragmentFile() {
					action = op.item.Action
				}
			}
			if action != tc.want {
				t.Fatalf("global fragment action = %q, want %q: %+v", action, tc.want, plan.report)
			}
		})
	}
	if _, err := os.Stat(selected); err != nil {
		t.Fatalf("the generation did not survive the preview: %v", err)
	}
}

// A managed line is neither a reference to nor a reader of the account's
// credential store, and the per-directory sweep never resolves it, so prune and
// purge cannot reach the generation.
func TestManagedLineIsNotACredentialStore(t *testing.T) {
	app := managedSourceApp(t)
	ctx := t.Context()
	selected := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	managedDir := seedClaudePin(t, app, "main")
	if err := app.adoptClaudeManagedPin(ctx, managedDir, "main"); err != nil {
		t.Fatal(err)
	}
	storeDir := seedClaudePin(t, app, "main")
	credStore := app.Paths.CredStoreDir(constants.ToolClaude, "main")
	if refs, known := app.credStoreRefs(credStore); !known || refs != 1 {
		t.Fatalf("store references = %d, %t; want only the store-line pin", refs, known)
	}
	readers, complete := app.credStoreReaders(credStore, constants.ToolClaude)
	if !complete || !slices.ContainsFunc(readers, func(r credStoreReader) bool { return r.Dir == storeDir }) {
		t.Fatalf("store readers = %+v, %t", readers, complete)
	}
	for _, reader := range readers {
		if reader.Dir == managedDir {
			t.Fatalf("the managed binding was counted as a reader of the store: %+v", readers)
		}
	}
	pinID := paths.PinID(managedDir)
	if err := os.MkdirAll(app.Paths.SharedDir(pinID, constants.ToolClaude), 0o700); err != nil {
		t.Fatal(err)
	}
	prev, exists, err := readFragmentAt(managedDir)
	if err != nil || !exists {
		t.Fatalf("managed fragment: %t, %v", exists, err)
	}
	stores, err := app.dirCredentialStores(pinID, prev)
	if err != nil || len(stores) == 0 {
		t.Fatalf("stores = %+v, %v", stores, err)
	}
	for _, store := range stores {
		if store.CredDir == selected || store.Dir == selected {
			t.Fatalf("the sweep resolved the generation: %+v", store)
		}
	}
}

// doctor's bound-credential checks leave a managed binding out: the generation
// is a separate login, read only through the managed renewal's silent read.
func TestDoctorLeavesManagedBindingsOutOfBoundCredentialChecks(t *testing.T) {
	app := managedSourceApp(t)
	ctx := t.Context()
	selected := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	managedDir := seedClaudePin(t, app, "main")
	if err := app.adoptClaudeManagedPin(ctx, managedDir, "main"); err != nil {
		t.Fatal(err)
	}
	storeDir := seedClaudePin(t, app, "main")
	for _, dir := range []string{managedDir, storeDir} {
		if err := os.MkdirAll(app.Paths.SharedDir(paths.PinID(dir), constants.ToolClaude), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(selected, ".credentials.json"), deadClaudeCred)
	stores := app.boundDirStores()
	managed := map[string]bool{}
	for _, store := range stores {
		managed[store.Dir] = store.Managed
	}
	if len(stores) != 2 || !managed[managedDir] || managed[storeDir] {
		t.Fatalf("bound stores = %+v", stores)
	}
	var onlyManaged []boundDirStore
	for _, store := range stores {
		if store.Managed {
			onlyManaged = append(onlyManaged, store)
		}
	}
	if checks := app.pinCredentialChecks(ctx, onlyManaged); len(checks) != 0 {
		t.Fatalf("a managed binding was judged as a bound credential: %+v", checks)
	}
	// Positive control: the same binding read as a store reports the dead login.
	onlyManaged[0].Managed = false
	if checks := app.pinCredentialChecks(ctx, onlyManaged); len(checks) != 1 || checks[0].Code != constants.CheckCredentialStale {
		t.Fatalf("control did not read the generation: %+v", checks)
	}
}

// The isolated quota source checks the global fragment against state; a
// managed Claude line derived from the global record is consistent, and the
// codex credential is still read from codex's own global home.
func TestIsolatedQuotaSourceAcceptsAGlobalManagedLine(t *testing.T) {
	f := newQuotaSourceFixture(t)
	generation := filepath.Join(claudeNativeStoreRoot(f.app.Paths.ClaudeSharedRunDir("main")), managedSourceFirst)
	f.tick.Synced[constants.ToolClaude] = "main"
	f.tick.ClaudeManagedBindings = map[string]state.ClaudeManagedBinding{
		constants.ClaudeManagedBindingGlobal: {Account: "main", LoginDir: generation},
	}
	if err := state.Save(f.app.Paths.StateFile(), f.tick); err != nil {
		t.Fatal(err)
	}
	rendered := f.app.renderGlobalFragment(f.tick)
	if !strings.Contains(rendered, generation) {
		t.Fatalf("fixture fragment does not carry the managed line:\n%s", rendered)
	}
	writeFile(t, f.fragment, rendered+miseHookBlock("zsh"))
	source, err := f.app.resolveQuotaFileSource(t.Context(), f.tick, f.key, quotaFileIsolated)
	if err != nil || source.credentialPath != f.auth {
		t.Fatalf("source = %q, %v; want %s", source.credentialPath, err, f.auth)
	}
	if payload, err := source.read(t.Context()); err != nil || string(payload) != quotaSourceAuthFixture {
		t.Fatalf("read selected credential = %t, %v", string(payload) == quotaSourceAuthFixture, err)
	}
	// A managed line that state does not derive is not kae's fragment.
	withoutRecord := *f.tick
	withoutRecord.ClaudeManagedBindings = nil
	if err := state.Save(f.app.Paths.StateFile(), &withoutRecord); err != nil {
		t.Fatal(err)
	}
	if _, err := f.app.resolveQuotaFileSource(t.Context(), &withoutRecord, f.key, quotaFileIsolated); err != quotaSourceBindingChanged {
		t.Fatalf("an underived managed line was accepted: %v", err)
	}
}

// A managed binding's generation is not a copy of the store's credential, so
// supersession, which orders copies of one rotating credential, leaves it out.
func TestSupersededLeavesManagedBindingsOut(t *testing.T) {
	app := overlayTestApp(t)
	ctx := t.Context()
	now := app.Now()
	captureClaudeAt(t, app, "main", mainToken, now.Add(time.Hour))
	behind, ahead := twoBoundCopiesOfClaudeMain(t, app)
	writeFile(t, behind.CredFile, claudeOAuthPayload("sk-ant-oat01-BEHIND-aaaa", now.Add(4*time.Hour)))
	writeFile(t, ahead.CredFile, claudeOAuthPayload("sk-ant-oat01-AHEAD-bbbb", now.Add(8*time.Hour)))
	be, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	stores := app.boundDirStores()
	if checks := app.pinSupersededChecks(ctx, be, stores); len(checks) != 1 {
		t.Fatalf("control: want the overtaken directory reported, got %+v", checks)
	}
	for i := range stores {
		stores[i].Managed = stores[i].Dir == behind.Dir
	}
	if checks := app.pinSupersededChecks(ctx, be, stores); len(checks) != 0 {
		t.Fatalf("a managed binding was ordered against the store's copies: %+v", checks)
	}
}
