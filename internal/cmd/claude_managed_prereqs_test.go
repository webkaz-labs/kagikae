package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/preservation"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// managedPinFixture is a directory pinned to claude/main through kae pin, on
// main's managed login while its first generation was selected,
// with a second generation selected afterwards. It returns the directory and
// the canonical path of each generation.
func managedPinFixture(t *testing.T) (app *App, dir, first, second string) {
	t.Helper()
	app = overlayTestApp(t)
	runner.With(&runnertest.Fake{Code: 0}, func() {
		captureClaude(t, app, "main", mainToken)
	})
	first = canonicalPath(t, seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true))
	dir = pinHere(t, app, modeShared)
	second = canonicalPath(t, seedClaudeGeneration(t, app, "main", "main", managedSourceSecond, true))
	return app, dir, first, second
}

func TestClaudePinnedLoginDrift(t *testing.T) {
	const tool = constants.ToolClaude
	app := managedSourceApp(t)
	p := app.Paths
	dir := canonicalPath(t, t.TempDir())
	first := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, false)
	second := seedClaudeGeneration(t, app, "main", "main", managedSourceSecond, true)
	if err := app.recordClaudePinSource(dir, "main", second); err != nil {
		t.Fatal(err)
	}
	key := paths.PinID(dir)
	tree := p.TreeDir(key, tool)
	for _, tc := range []struct {
		name, home, login string
		warn              bool
	}{
		{"tree legacy store", tree, p.CredStoreDir(tool, "main"), true},
		{"previous generation", p.SharedDir(key, tool), first, true},
		{"current", p.SharedDir(key, tool), second, false},
		{"different account", tree, p.CredStoreDir(tool, "side"), false},
		{"unrelated home", p.TreeDir(paths.PinID(t.TempDir()), tool), first, false},
		{"custom", tree, "/private/canary", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := app.Env
			env.Getenv = envWith(envWith(env.Getenv, isolationEnvVar(tool), tc.home), credentialEnvVar(tool), tc.login)
			account, scope := claudeStatuslineScope(p, env)
			note := claudeStatuslineLoginNote(t.Context(), p, env, scope, account, time.Now())
			if (note != "") != tc.warn || tc.warn && !strings.Contains(note, "claude --resume") || strings.Contains(note, tc.login) {
				t.Fatalf("scope %s, note %q", scope, note)
			}
		})
	}
	env := app.Env
	env.Getenv = envWith(envWith(env.Getenv, isolationEnvVar(tool), tree), credentialEnvVar(tool), p.CredStoreDir(tool, "main"))
	app.shellEnv = &env
	runner.With(&runnertest.Fake{}, func() {
		for _, c := range buildDoctor(t.Context(), app, tool, doctorOptIns{}).Checks {
			if c.Code == constants.CheckManagedBinding && c.Status == constants.StatusWarn && strings.Contains(c.Message.Error(), "claude --resume") {
				if strings.Contains(c.Message.Error(), p.DataDir) || strings.Contains(c.Message.Error(), second) {
					t.Fatal("doctor exposed a login path")
				}
				return
			}
		}
		t.Error("doctor claude missed the shell's old credential store")
	})
}

func canonicalPath(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func managedRecord(t *testing.T, app *App, key string) (state.ClaudeManagedBinding, bool) {
	t.Helper()
	st, err := app.loadState()
	if err != nil {
		t.Fatal(err)
	}
	record, ok := st.ClaudeManagedBindings[key]
	return record, ok
}

// Re-running kae pin, in either form, keeps a binding on the managed
// login and moves it to the selected generation.
func TestRePinAdoptsTheSelectedGeneration(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(app *App) int
	}{
		{"kae pin <tool> <account>", func(app *App) int {
			return runRebind(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude, "main", false)
		}},
		{"kae pin <profile>", func(app *App) int {
			return runPin(t.Context(), app, commonOpts{Format: formatText}, "main", modeShared, false)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, dir, _, second := managedPinFixture(t)
			runner.With(&runnertest.Fake{Code: 0}, func() {
				code, out := captureStdout(t, func() int { return tc.run(app) })
				mustExit(t, constants.ExitOK, code, out)
			})
			record, _ := managedRecord(t, app, paths.PinID(dir))
			if got := mustFragmentAt(t, dir).CredDirs[constants.ToolClaude]; got != second ||
				record != (state.ClaudeManagedBinding{Account: "main", LoginDir: second, Dir: dir}) {
				t.Fatalf("fragment names %s, record %+v; want %s", got, record, second)
			}
		})
	}
}

// Binding an opted-in directory to another account gives it that account's
// credential store and drops the record.
func TestRePinToAnotherAccountGetsItsStore(t *testing.T) {
	app, dir, _, _ := managedPinFixture(t)
	runner.With(&runnertest.Fake{Code: 0}, func() {
		captureClaude(t, app, "side", sideToken)
		code, out := captureStdout(t, func() int {
			return runRebind(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude, "side", false)
		})
		mustExit(t, constants.ExitOK, code, out)
	})
	side := managedClaudeLoginOf(t, app, "side")
	if got := fragmentCredDir(t, dir); got != side {
		t.Fatalf("a re-bind to another account points at %s, want %s", got, side)
	}
	if record, ok := managedRecord(t, app, paths.PinID(dir)); !ok || record.Account != "side" || record.LoginDir != side {
		t.Fatalf("record = %+v, %v", record, ok)
	}
}

// An account without a managed login gets its credential store, and the record of
// the account the directory left goes.
func TestRePinToAnAccountWithoutAManagedLoginGetsItsStore(t *testing.T) {
	app, dir, _, _ := managedPinFixture(t)
	runner.With(&runnertest.Fake{Code: 0}, func() {
		captureClaude(t, app, "side", sideToken)
		dropClaudeManagedLogins(t, app, "side")
		code, out := captureStdout(t, func() int {
			return runRebind(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude, "side", false)
		})
		mustExit(t, constants.ExitOK, code, out)
	})
	if got := fragmentCredDir(t, dir); got != app.credStoreDir(constants.ToolClaude, "side") {
		t.Fatalf("the re-bind points at %s", got)
	}
	if record, ok := managedRecord(t, app, paths.PinID(dir)); ok {
		t.Fatalf("the record survived: %+v", record)
	}
}

// A new binding and a re-pin of one on the credential store use the selected managed
// login, in every mode, and the next selection change moves the binding along. What
// the directory's store holds stays.
func TestPinUsesTheManagedLogin(t *testing.T) {
	for _, mode := range []string{modeShared, modeIsolated, modeTree} {
		t.Run(mode, func(t *testing.T) {
			app, _, _, second := managedPinFixture(t)
			dir := pinHere(t, app, mode)
			if got := fragmentCredDir(t, dir); got != second {
				t.Fatalf("a new binding points at %s, want %s", got, second)
			}
			home := fragmentEnvValue(t, dir, isolationEnvVar(constants.ToolClaude))
			if !strings.Contains(readFile(t, filepath.Join(home, ".claude.json")), "main-uuid") {
				t.Fatal("the binding does not name the bound account")
			}
			path := filepath.Join(dir, fragmentRelPath)
			session := filepath.Join(home, "kept.jsonl")
			writeFile(t, session, "kept")
			writeFile(t, path, strings.Replace(readFile(t, path), second, app.credStoreDir(constants.ToolClaude, "main"), 1))
			if err := app.recordClaudePinSource(dir, "main", ""); err != nil {
				t.Fatal(err)
			}
			runner.With(&runnertest.Fake{Code: 0}, func() {
				code, out := captureStdout(t, func() int {
					return runRebind(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude, "main", false)
				})
				mustExit(t, constants.ExitOK, code, out)
			})
			record, ok := managedRecord(t, app, paths.PinID(dir))
			if got := fragmentCredDir(t, dir); got != second || !ok || record.LoginDir != second || readFile(t, session) != "kept" {
				t.Fatalf("the re-pin points at %s with record %+v, %v", got, record, ok)
			}
			third := canonicalPath(t, seedClaudeGeneration(t, app, "main", "main", "store-00000000000000000000000000000003", true))
			if stale, err := app.rerenderClaudeManagedBindings("main", third); err != nil || fragmentCredDir(t, dir) != third {
				t.Fatalf("the selection change left the binding behind: %v, %v", stale, err)
			}
		})
	}
}

// Where kae enrolls no managed login, a binding keeps the credential store.
func TestRePinLeavesAStoreBindingOnTheStore(t *testing.T) {
	app, dir, _, _ := managedPinFixture(t)
	withoutAssumedClaudeManagedLogins(app)
	store := app.credStoreDir(constants.ToolClaude, "main")
	path := filepath.Join(dir, fragmentRelPath)
	writeFile(t, path, strings.Replace(readFile(t, path), fragmentCredDir(t, dir), store, 1))
	runner.With(&runnertest.Fake{Code: 0}, func() {
		code, out := captureStdout(t, func() int {
			return runRebind(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude, "main", false)
		})
		mustExit(t, constants.ExitOK, code, out)
	})
	if got := fragmentCredDir(t, dir); got != store {
		t.Fatalf("a store binding moved to %s", got)
	}
	if record, ok := managedRecord(t, app, paths.PinID(dir)); ok {
		t.Fatalf("the stale record survived: %+v", record)
	}
}

// Re-running kae use -i for the account the global record names adopts the
// selected generation; the fragment follows the record.
func TestUseIsolatedAdoptsTheSelectedGeneration(t *testing.T) {
	app := overlayTestApp(t)
	ctx := t.Context()
	opts := commonOpts{Format: formatText}
	runner.With(&runnertest.Fake{Code: 0}, func() {
		captureClaude(t, app, "main", mainToken)
	})
	seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
	runner.With(&runnertest.Fake{Code: 0}, func() {
		code, out := captureStdout(t, func() int { return runUseIsolated(ctx, app, opts, constants.ToolClaude, "main") })
		mustExit(t, constants.ExitOK, code, out)
	})
	if err := app.adoptClaudeManagedGlobal(ctx, "main"); err != nil {
		t.Fatal(err)
	}
	second := canonicalPath(t, seedClaudeGeneration(t, app, "main", "main", managedSourceSecond, true))
	runner.With(&runnertest.Fake{Code: 0}, func() {
		code, out := captureStdout(t, func() int { return runUseIsolated(ctx, app, opts, constants.ToolClaude, "main") })
		mustExit(t, constants.ExitOK, code, out)
	})
	record, ok := managedRecord(t, app, constants.ClaudeManagedBindingGlobal)
	if !ok || record.LoginDir != second {
		t.Fatalf("global record = %+v, want %s", record, second)
	}
	global := readFile(t, app.Paths.MiseGlobalFragmentFile())
	if !strings.Contains(global, `CLAUDE_SECURESTORAGE_CONFIG_DIR = "`+second+`"`) {
		t.Fatalf("global fragment does not name the selected generation:\n%s", global)
	}
}

// The warnings of a re-render that left a binding behind name the command that
// adopts the selected login, and do not change the exit code.
func TestClaudeManagedRerenderWarningsNameTheRemedy(t *testing.T) {
	app, dir, _, second := managedPinFixture(t)
	if err := os.Rename(dir, dir+"-away"); err != nil {
		t.Fatal(err)
	}
	code, stderr := captureStderr(t, func() int {
		app.warnClaudeManagedRerender("main", second)
		return constants.ExitOK
	})
	if code != constants.ExitOK || !strings.Contains(stderr, "to adopt the selected login, run: cd "+dir+" && kae pin claude main") {
		t.Fatalf("exit %d, warning %q", code, stderr)
	}
}

// Unnamed kae relogin in a directory on the managed login renews that login
// as the named shared-config relogin does; a generation of another account is
// refused before any login starts.
func TestUnnamedReloginInAManagedDirectory(t *testing.T) {
	app, dir, _, _ := managedPinFixture(t)
	bound, _, err := readReloginBinding(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	target, err := app.reloginBoundTarget(dir, constants.ToolClaude, "main", bound)
	if err != nil || target != (reloginTarget{scope: constants.ReloginScopeSharedRun, lock: claudeSharedRunLockName("main")}) {
		t.Fatalf("bound target = %+v, %v", target, err)
	}
	// The directory and the shared-config scope are one candidate; the fixture's
	// account is also the global active one.
	if _, err := app.resolveReloginTarget(t.Context(), constants.ToolClaude, "main", ""); err == nil || !strings.Contains(err.Error(), "(shared-config, global)") {
		t.Fatalf("named target: %v", err)
	}
	// The directory scope names the directory's own store, which it has none of.
	if _, err := app.resolveReloginTarget(t.Context(), constants.ToolClaude, "main", constants.ReloginScopeDirectory); exitOf(err) != constants.ExitNotFound {
		t.Fatalf("directory scope: %v", err)
	}
	// The apply refuses the directory scope as the preview does, before any lock.
	code, out := captureStdout(t, func() int {
		return runNamedClaudeRelogin(t.Context(), app, commonOpts{Format: formatJSON}, "main", constants.ReloginScopeDirectory, nil)
	})
	if code != constants.ExitNotFound || !strings.Contains(out, constants.ReloginReasonUnavailable) {
		t.Fatalf("directory scope apply: exit %d: %s", code, out)
	}
	// The managed renewal refuses off macOS, which shows the dispatch reached it.
	code, out = captureStdout(t, func() int { return runRelogin(t.Context(), app, commonOpts{Format: formatJSON}, "") })
	if code != constants.ExitUnsupported || !strings.Contains(out, "requires macOS") {
		t.Fatalf("exit %d: %s", code, out)
	}

	path := filepath.Join(dir, fragmentRelPath)
	other := filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir("side")), managedSourceFirst)
	writeFile(t, path, strings.Replace(readFile(t, path), fragmentCredDir(t, dir), other, 1))
	code, out = captureStdout(t, func() int { return runRelogin(t.Context(), app, commonOpts{Format: formatJSON}, "") })
	if code != constants.ExitUnsafeRefused {
		t.Fatalf("another account's generation: exit %d: %s", code, out)
	}
}

// Restore never writes a generation; it names how to renew the managed
// login, and no pin: one binds the directory to the managed login again.
func TestPreservationRestoreRefusesAManagedGeneration(t *testing.T) {
	app, dir, _, second := managedPinFixture(t)
	origin := preservation.Origin{Directory: dir, Tool: constants.ToolClaude, BoundAccount: "main", CredDir: second}
	err := app.refuseClaudeManagedRestore(origin)
	if exitOf(err) != constants.ExitUnsafeRefused || !strings.Contains(err.Error(), "cd "+dir+" && kae relogin claude") ||
		strings.Contains(err.Error(), "kae unpin") || strings.Contains(err.Error(), mainToken) {
		t.Fatalf("refusal = %v", err)
	}
	origin.CredDir = app.credStoreDir(constants.ToolClaude, "main")
	if err := app.refuseClaudeManagedRestore(origin); err != nil {
		t.Fatalf("a store binding was refused: %v", err)
	}
}

// doctor reports a managed binding on a previous generation, and one whose
// account has no selected managed login.
func TestDoctorReportsAManagedBinding(t *testing.T) {
	app, dir, _, second := managedPinFixture(t)
	checks := app.managedBindingChecks(t.Context(), app.boundDirStores())
	if len(checks) != 1 || checks[0].Code != constants.CheckManagedBinding ||
		!strings.Contains(checks[0].Message.Error(), "cd "+dir+" && kae pin claude main") {
		t.Fatalf("previous generation: %+v", checks)
	}
	if err := app.adoptClaudeManagedPin(t.Context(), dir, "main"); err != nil {
		t.Fatal(err)
	}
	if checks := app.managedBindingChecks(t.Context(), app.boundDirStores()); len(checks) != 0 {
		t.Fatalf("a binding on the selected generation without a dated deadline: %+v", checks)
	}
	// Claude names the Keychain item from the literal path, so another spelling
	// of the selected generation is not the selected login.
	data := canonicalPath(t, app.Paths.DataDir)
	alias := filepath.Join(t.TempDir(), "alias-data")
	if err := os.Symlink(data, alias); err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(data, second)
	if err != nil {
		t.Fatal(err)
	}
	fragment := filepath.Join(dir, fragmentRelPath)
	if err := writeCredentialLine(fragment, readFile(t, fragment), second, filepath.Join(alias, relative)); err != nil {
		t.Fatal(err)
	}
	checks = app.managedBindingChecks(t.Context(), app.boundDirStores())
	if len(checks) != 1 || checks[0].Code != constants.CheckManagedBinding ||
		!strings.Contains(checks[0].Message.Error(), "cd "+dir+" && kae pin claude main") {
		t.Fatalf("another spelling of the selected generation: %+v", checks)
	}
	if err := os.Remove(filepath.Join(filepath.Dir(second), claudeNativeSelectorName)); err != nil {
		t.Fatal(err)
	}
	checks = app.managedBindingChecks(t.Context(), app.boundDirStores())
	if len(checks) != 1 || !strings.Contains(checks[0].Message.Error(), "run: kae relogin claude main") {
		t.Fatalf("no selection: %+v", checks)
	}
}

func TestManagedLoginDeadlineCheck(t *testing.T) {
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	bound := boundDirStore{Dir: "/work/side-project", Tool: constants.ToolClaude, Account: "main", Managed: true}
	for _, tc := range []struct {
		name     string
		deadline time.Time
		state    constants.ClaudeLoginState
		want     constants.CheckCode
	}{
		{"past", now.Add(-time.Hour), constants.ClaudeLoginDated, constants.CheckCredentialStale},
		{"within the lead time", now.Add(3 * 24 * time.Hour), constants.ClaudeLoginDated, constants.CheckCredentialExpiring},
		{"far", now.Add(25 * 24 * time.Hour), constants.ClaudeLoginDated, ""},
		{"undated", time.Time{}, constants.ClaudeLoginDateNotReported, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check, ok := managedLoginDeadlineCheck(bound, &claudeLoginObservation{State: tc.state, LatestExpiresAt: tc.deadline}, now)
			if ok != (tc.want != "") || check.Code != tc.want {
				t.Fatalf("check = %+v, %t", check, ok)
			}
			if ok && !strings.Contains(check.Message.Error(), "cd /work/side-project && kae relogin claude") {
				t.Fatalf("remedy missing: %s", check.Message.Error())
			}
		})
	}
}

// After kae account rename, the managed login stays under the old name and the
// renamed account reaches it through the recorded place: readers attribute the
// old-path generation to the new name, re-pin keeps the binding on it, and the
// old name cannot be captured again. Its next login of its own moves the
// bindings under the new name and releases the place.
func TestAccountRenameKeepsTheManagedLoginReachable(t *testing.T) {
	app, dir, first, second := managedPinFixture(t)
	if _, err := buildAccountRename(t.Context(), app, commonOpts{Format: formatJSON}, constants.ToolClaude, "main", "alt"); err != nil {
		t.Fatal(err)
	}
	key := paths.PinID(dir)
	st, err := app.loadState()
	if err != nil {
		t.Fatal(err)
	}
	if record := st.ClaudeManagedBindings[key]; record != (state.ClaudeManagedBinding{Account: "alt", LoginDir: first, Dir: dir, BoundAs: "main"}) {
		t.Fatalf("record = %+v", record)
	}
	if place := st.ClaudeLoginPlaces["alt"]; place.From != "main" {
		t.Fatalf("login places = %+v", st.ClaudeLoginPlaces)
	}

	// Readers attribute the generation under the old name to the new one, and
	// launch, renewal and re-login find the login there.
	if got, err := app.selectedManagedLogin(t.Context(), st, "alt"); err != nil || got != second {
		t.Fatalf("selected login of alt = %q, %v", got, err)
	}
	if got, err := app.claudeDirManagedAccount(dir, "main", first); err != nil || got != "alt" {
		t.Fatalf("bound managed account = %q, %v", got, err)
	}
	if home, err := app.claudeLoginHome("alt"); err != nil || home != app.Paths.ClaudeSharedRunDir("main") {
		t.Fatalf("login home of alt = %q, %v", home, err)
	}
	if _, home, err := app.resumeAccountHome(constants.ToolClaude, "alt"); err != nil || canonicalPath(t, home) != second {
		t.Fatalf("resume home of alt = %q, %v", home, err)
	}
	if target, err := app.reloginClaudeSharedTarget("alt"); err != nil || target.scope != constants.ReloginScopeSharedRun {
		t.Fatalf("shared-config target of alt = %+v, %v", target, err)
	}
	if !app.claudeRenewalCredentialLine(st, key, "main", first) || app.claudeRenewalCredentialLine(st, key, "side", first) {
		t.Fatal("renewal did not attribute the old-name generation to the binding bound as main alone")
	}
	env := map[string]string{credentialEnvVar(constants.ToolClaude): first}
	if name, scope := claudeScopedStatuslineAccount(app.Paths, adapter.Env{Getenv: func(key string) string { return env[key] }}); name != "alt" || scope != constants.ClaudeLaunchScopeManagedLogin {
		t.Fatalf("statusline = %q, %q", name, scope)
	}
	checks := app.managedBindingChecks(t.Context(), app.boundDirStores())
	if len(checks) != 1 || checks[0].Code != constants.CheckManagedBinding ||
		!strings.Contains(checks[0].Message.Error(), "cd "+dir+" && kae pin claude alt") {
		t.Fatalf("doctor: %+v", checks)
	}
	if err := claudeLoginPlaceTakenFor(st, constants.ToolClaude, "main"); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("capturing the old name: %v", err)
	}

	// The re-pin the rename's warning names keeps the binding on the login.
	runner.With(&runnertest.Fake{Code: 0}, func() {
		code, out := captureStdout(t, func() int {
			return runRebind(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude, "alt", false)
		})
		mustExit(t, constants.ExitOK, code, out)
	})
	if got := fragmentCredDir(t, dir); got != second {
		t.Fatalf("re-pin named %s, want %s", got, second)
	}
	if record, _ := managedRecord(t, app, key); record != (state.ClaudeManagedBinding{Account: "alt", LoginDir: second, Dir: dir}) {
		t.Fatalf("record after re-pin = %+v", record)
	}

	// A login of its own moves the binding under the new name.
	own := canonicalPath(t, seedClaudeGeneration(t, app, "alt", "main", managedSourceFirst, true))
	app.warnClaudeManagedRerender("alt", own)
	if got := fragmentCredDir(t, dir); got != own {
		t.Fatalf("re-render named %s, want %s", got, own)
	}
	if st, err := app.loadState(); err != nil || st.ClaudeLoginPlaces != nil {
		t.Fatalf("the place survived: %+v, %v", st.ClaudeLoginPlaces, err)
	}

	// Renaming back after that login keeps the newer login: the recorded place
	// wins over the generations left under the name.
	if _, err := buildAccountRename(t.Context(), app, commonOpts{Format: formatJSON}, constants.ToolClaude, "alt", "main"); err != nil {
		t.Fatal(err)
	}
	if home, err := app.claudeLoginHome("main"); err != nil || home != app.Paths.ClaudeSharedRunDir("alt") {
		t.Fatalf("login home after renaming back = %q, %v", home, err)
	}
	if got, err := app.claudeDirManagedAccount(dir, "alt", own); err != nil || got != "main" {
		t.Fatalf("bound managed account after renaming back = %q, %v", got, err)
	}
}

// A rename while a holder of the old name's native lease runs is busy, and a
// dry run refuses a name another account's login lives under.
func TestAccountRenameRefusals(t *testing.T) {
	app, _, _, _ := managedPinFixture(t)
	for _, held := range []string{"main", "alt"} {
		lease, err := app.acquireClaudeNativeLease(t.Context(), held, true, false)
		if err != nil {
			t.Fatal(err)
		}
		_, err = buildAccountRename(t.Context(), app, commonOpts{Format: formatJSON}, constants.ToolClaude, "main", "alt")
		lease.Release()
		if exitOf(err) != constants.ExitLockBusy {
			t.Fatalf("rename under a held %s lease: %v", held, err)
		}
	}
	if _, err := buildAccountRename(t.Context(), app, commonOpts{Format: formatJSON}, constants.ToolClaude, "main", "alt"); err != nil {
		t.Fatal(err)
	}
	// The old name's home holds alt's login, so it resolves to no login of
	// its own.
	if _, err := app.claudeLoginHome("main"); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("login home of the old name: %v", err)
	}
	runner.With(&runnertest.Fake{Code: 0}, func() {
		captureClaude(t, app, "side", sideToken)
	})
	if _, err := buildAccountRename(t.Context(), app, commonOpts{Format: formatJSON, DryRun: true}, constants.ToolClaude, "side", "main"); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("dry run onto the old name: %v", err)
	}
}

// A reader that decides from the login records refuses when kae cannot read
// them; a display reader falls back to the name in the path.
func TestUnreadableStateRefusesManagedDecisions(t *testing.T) {
	app, dir, first, _ := managedPinFixture(t)
	writeFile(t, app.Paths.StateFile(), "{")
	if _, err := app.claudeDirManagedAccount(dir, "main", first); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("decision: %v", err)
	}
	if _, err := app.claudeLoginHome("main"); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("login home: %v", err)
	}
	if app.isClaudeManagedLine("main", first) {
		t.Fatal("uninstall claimed a line it could not attribute")
	}
	env := map[string]string{credentialEnvVar(constants.ToolClaude): first}
	if name, _ := claudeScopedStatuslineAccount(app.Paths, adapter.Env{Getenv: func(key string) string { return env[key] }}); name != "main" {
		t.Fatalf("statusline = %q", name)
	}
}

// Managed renewal accepts a bound directory whose fragment still names the
// account's earlier name: after the account's own login moved its line without
// a re-pin, and when the line stayed on the earlier place after the place was
// dropped. Both are attributed through the directory's record.
func TestRenewalAcceptsABindingMovedWithoutRePin(t *testing.T) {
	for _, tc := range []struct {
		name string
		move func(t *testing.T, app *App) string
	}{
		{"moved to the own login", func(t *testing.T, app *App) string {
			own := canonicalPath(t, seedClaudeGeneration(t, app, "alt", "main", managedSourceFirst, true))
			app.warnClaudeManagedRerender("alt", own)
			return own
		}},
		{"left on the earlier place", func(t *testing.T, app *App) string {
			if err := app.dropClaudeLoginPlace("alt"); err != nil {
				t.Fatal(err)
			}
			return ""
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, dir, first, _ := managedPinFixture(t)
			if _, err := buildAccountRename(t.Context(), app, commonOpts{Format: formatJSON}, constants.ToolClaude, "main", "alt"); err != nil {
				t.Fatal(err)
			}
			line := tc.move(t, app)
			if line == "" {
				line = first
			}
			bound, _, err := readReloginBinding(t.Context(), dir)
			if err != nil || bound.Accounts[constants.ToolClaude] != "main" || bound.CredDirs[constants.ToolClaude] != line {
				t.Fatalf("fixture: %+v, %v; want main on %s", bound, err, line)
			}
			native, err := app.withCanonicalClaudeData(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			_, recorded, err := native.claudeRenewalGlobalDir(t.Context(), native.Paths)
			if err != nil {
				t.Fatal(err)
			}
			dirs, err := native.claudeRenewalPinDirs(t.Context(), recorded)
			if err != nil || len(dirs) != 1 || dirs[0] != line {
				t.Fatalf("pin dirs = %q, %v", dirs, err)
			}
		})
	}
}

// A rename back to the name the login lives under needs no place, and a bound
// directory whose fragment names that name again needs no BoundAs.
func TestRenameBackReleasesTheLoginPlace(t *testing.T) {
	st := state.New()
	st.ClaudeManagedBindings = map[string]state.ClaudeManagedBinding{"pin": {Account: "main", LoginDir: "/data/store-1", Dir: "/work/main-app"}}
	renameClaudeLogin(st, "main", "alt", true)
	renameClaudeLogin(st, "alt", "beta", true)
	if st.ClaudeLoginPlaces["beta"].From != "main" || len(st.ClaudeLoginPlaces) != 1 || st.ClaudeManagedBindings["pin"].BoundAs != "main" {
		t.Fatalf("after two renames: %+v, %+v", st.ClaudeLoginPlaces, st.ClaudeManagedBindings)
	}
	renameClaudeLogin(st, "beta", "main", true)
	if st.ClaudeLoginPlaces != nil || st.ClaudeManagedBindings["pin"] != (state.ClaudeManagedBinding{Account: "main", LoginDir: "/data/store-1", Dir: "/work/main-app"}) {
		t.Fatalf("after renaming back: %+v, %+v", st.ClaudeLoginPlaces, st.ClaudeManagedBindings)
	}
}

// Renewal's read of the global binding treats a state.json from a newer kae
// as unsafe rather than reading it as a file without records.
func TestRenewalGlobalReaderRefusesANewerStateVersion(t *testing.T) {
	for _, tc := range []struct {
		version int
		want    error
	}{
		{version: int(state.MaxVersion)},
		{version: int(state.MaxVersion) + 1, want: quotaSourceUnsafe},
	} {
		t.Run(strconv.Itoa(tc.version), func(t *testing.T) {
			app := overlayTestApp(t)
			writeFile(t, app.Paths.StateFile(), fmt.Sprintf(`{"schema_version":%d,"state_version":%d,"active":{}}`, constants.SchemaVersion, tc.version))
			if _, _, err := app.claudeRenewalGlobalDir(t.Context(), app.Paths); !errors.Is(err, tc.want) {
				t.Fatalf("global dir error = %v, want %v", err, tc.want)
			}
		})
	}
}

// Within a doctor run, every check of one account reads the same managed-login
// observation; another account is observed on its own.
func TestDoctorObservesEachAccountOnce(t *testing.T) {
	app := overlayTestApp(t)
	app.Env.GOOS = "darwin"
	observed := &claudeLoginObservation{State: constants.ClaudeLoginNotObserved}
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	observed.CheckedAt = now
	app.claudeObservations = newClaudeObservationCache()
	app.claudeObservations.byAccount[toolAccount{constants.ToolClaude, "main"}] = observed
	main, side := account.Account{Tool: constants.ToolClaude, Name: "main"}, account.Account{Tool: constants.ToolClaude, Name: "side"}
	if got := app.readClaudeLoginObservation(t.Context(), main, now); got != observed {
		t.Fatalf("main re-observed: %+v", got)
	}
	// A report without timing leaves the kept observation's timing for the
	// next check of the run.
	if report := observed.forReport(now, false); !report.CheckedAt.IsZero() || !observed.CheckedAt.Equal(now) {
		t.Fatalf("report %+v changed the kept observation %+v", report, observed)
	}
	if got := app.readClaudeLoginObservation(t.Context(), side, now); got == observed {
		t.Fatal("side read main's observation")
	}
	if _, cached := app.claudeObservations.byAccount[toolAccount{constants.ToolClaude, "side"}]; !cached {
		t.Fatal("side's observation was not kept for the run")
	}
}

// A guarded re-pin checks the identity of the login it keeps the directory on
// before it writes the pin record: its preview reads no secret backend, so a
// capture that records no identity digest is read from the snapshot there. A
// capture with no identity anywhere is refused with the recapture remedy and
// changes nothing.
func TestGuardedRePinChecksTheAdoptedIdentity(t *testing.T) {
	for _, tc := range []struct {
		name         string
		keepSnapshot bool
		wantExit     int
		wantOutcome  constants.RebindOutcome
	}{
		{"old capture with a readable snapshot identity", true, constants.ExitOK, constants.RebindOutcomeApplied},
		{"capture with no identity", false, constants.ExitUnsafeRefused, constants.RebindOutcomeRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, dir, first, second := managedPinFixture(t)
			accountDir := app.Paths.AccountDir(constants.ToolClaude, "main")
			saved, _, err := account.Load(accountDir)
			if err != nil {
				t.Fatal(err)
			}
			saved.ClaudeIdentityDigest = ""
			if !tc.keepSnapshot {
				delete(saved.Artifacts, claudeadapter.OAuthIdentityArtifact)
			}
			if err := account.Save(accountDir, saved); err != nil {
				t.Fatal(err)
			}
			plan, err := app.planRebind(t.Context(), constants.ToolClaude, "main")
			if err != nil {
				t.Fatal(err)
			}
			pinRecord := readFile(t, app.Paths.PinRecordFile(paths.PinID(dir)))
			var code int
			var out string
			runner.With(&runnertest.Fake{Code: 0}, func() {
				code, out = captureStdout(t, func() int {
					return runGuardedRebind(t.Context(), func() *App { return app }, constants.ToolClaude, "main", plan.Report.ReviewDigest)
				})
			})
			if code != tc.wantExit || !strings.Contains(out, `"outcome": "`+string(tc.wantOutcome)+`"`) {
				t.Fatalf("exit %d: %s", code, out)
			}
			line := fragmentCredDir(t, dir)
			if tc.wantExit == constants.ExitOK {
				if line != second {
					t.Fatalf("fragment names %s, want %s", line, second)
				}
				return
			}
			if line != first || readFile(t, app.Paths.PinRecordFile(paths.PinID(dir))) != pinRecord ||
				!strings.Contains(out, "capture the account again") {
				t.Fatalf("refusal changed the binding or lacks the remedy: line %s: %s", line, out)
			}
		})
	}
}

// A named Claude relogin in a directory bound to its own store renews the
// account's managed login without --scope where the managed relogin runs
// (docs/CLI.md § Named Claude relogin; approval of 2026-12-16): the directory
// store and the managed login no longer make it ambiguous. The isolation
// values the directory's mise fragment exports into an activated shell are
// kae's own, so they neither keep the managed relogin from being selected nor
// refuse it as authentication overrides, with or without a user settings
// reference; the same holds for a directory on the managed login (approval of
// 2026-12-13). Where the managed relogin cannot run, the bound directory keeps
// the inference, which asks for --scope.
func TestNamedClaudeReloginInABoundDirectorySelectsTheManagedLogin(t *testing.T) {
	for _, tc := range []struct {
		name, goos, scope, reason        string
		exit                             int
		exported, referenced, managedDir bool
	}{
		{name: "darwin", goos: "darwin", scope: constants.ReloginScopeSharedRun, exit: constants.ExitOK},
		{name: "darwin activated shell", goos: "darwin", scope: constants.ReloginScopeSharedRun, exit: constants.ExitOK, exported: true},
		{name: "darwin activated shell with a reference", goos: "darwin", scope: constants.ReloginScopeSharedRun, exit: constants.ExitOK, exported: true, referenced: true},
		{name: "darwin activated managed directory", goos: "darwin", scope: constants.ReloginScopeSharedRun, exit: constants.ExitOK, exported: true, managedDir: true},
		{name: "linux", goos: "linux", reason: constants.ReloginReasonAmbiguous, exit: constants.ExitUsage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var app *App
			var dir string
			if tc.managedDir {
				app, dir, _, _ = managedPinFixture(t)
				isolateProcessEnv(t, app)
			} else {
				app = overlayTestApp(t)
				isolateProcessEnv(t, app)
				runner.With(&runnertest.Fake{Code: 0}, func() {
					captureClaude(t, app, "main", mainToken)
				})
				generation := seedClaudeGeneration(t, app, "main", "main", managedSourceFirst, true)
				withoutAssumedClaudeManagedLogins(app) // a directory bound before kae pin used managed logins
				dir = pinHere(t, app, modeShared)
				assumeClaudeManagedLogins(app)
				if tc.referenced {
					writeFile(t, app.claudeUserSettingsPath(), `{"env":{"`+claudeadapter.EnvSecureStorageDir+`":`+strconv.Quote(canonicalPath(t, generation))+`}}`)
					if !app.ordinaryClaudeReadsManagedLogin() {
						t.Fatal("the fixture should name the managed login in the user settings")
					}
				}
			}
			if tc.exported {
				bound, _, err := readReloginBinding(t.Context(), dir)
				if err != nil {
					t.Fatal(err)
				}
				exportClaudeBinding(app, bound.HomeDirs[constants.ToolClaude], bound.CredDirs[constants.ToolClaude])
			}
			app.Env.GOOS, app.Env.LookPath = tc.goos, managedClaudeFixtureLookPath
			if tc.goos != "darwin" {
				// captureClaude assumed managed logins on testApp's linux.
				withoutAssumedClaudeManagedLogins(app)
			}
			if tc.goos == "darwin" {
				if err := app.managedClaudeReloginEnvironment(); err != nil {
					t.Fatalf("the managed relogin refuses the binding's own values: %v", err)
				}
			}
			code, out := captureStdout(t, func() int {
				return runReloginPreview(t.Context(), app, commonOpts{Format: formatJSON, DryRun: true}, constants.ToolClaude, "main", "")
			})
			mustExit(t, tc.exit, code, out)
			var report struct {
				Scope  string `json:"scope"`
				Reason string `json:"reason"`
			}
			if err := json.Unmarshal([]byte(out), &report); err != nil {
				t.Fatal(err)
			}
			if report.Scope != tc.scope || report.Reason != tc.reason {
				t.Fatalf("preview scope %q reason %q, want %q and %q: %s", report.Scope, report.Reason, tc.scope, tc.reason, out)
			}
		})
	}
}

// exportClaudeBinding makes app's environment the one a shell activated in a
// bound directory has: the fragment's isolation and credential values.
func exportClaudeBinding(app *App, home, credential string) {
	exported := map[string]string{
		isolationEnvVar(constants.ToolClaude):  home,
		credentialEnvVar(constants.ToolClaude): credential,
	}
	getenv, lookup := app.Env.Getenv, app.Env.LookupEnv
	app.Env.Getenv = func(key string) string {
		if value, ok := exported[key]; ok {
			return value
		}
		return getenv(key)
	}
	app.Env.LookupEnv = func(key string) (string, bool) {
		if value, ok := exported[key]; ok {
			return value, true
		}
		if lookup == nil {
			return "", false
		}
		return lookup(key)
	}
}

// A re-login of kae's current Claude account points real user settings that
// have no credential directory entry at the managed login it selected, through
// the switch kae use claude runs (docs/CLI.md § Named Claude relogin; approval
// of 2026-12-16). An entry that exists, another account and a global isolated
// selection are left alone; a settings file the writer refuses is a warning
// with its reason, and a precondition that changed under the switch's lock
// writes nothing.
func TestReloginPointsAbsentUserSettingsAtTheManagedLogin(t *testing.T) {
	const empty = `{"env":{"` + claudeadapter.EnvSecureStorageDir + `":""}}`
	for _, tc := range []struct {
		name, account, settings string
		synced, linked, raced   bool
		points                  bool
		warning                 string
	}{
		{name: "active account without an entry", account: "main", points: true},
		{name: "empty value a restore wrote", account: "main", settings: empty},
		{name: "account that is not active", account: "side"},
		{name: "global isolated selection", account: "main", synced: true},
		{name: "settings file kae does not write", account: "main", linked: true, warning: "is not a regular file of the current user with one link"},
		{name: "entry written before the switch's lock", account: "main", raced: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			captureClaudeAt(t, app, "side", sideToken, app.Now().Add(time.Hour))
			captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
			seedManagedLoginsOf(t, app, "main", "side")
			settings := app.claudeUserSettingsPath()
			if tc.settings != "" {
				writeFile(t, settings, tc.settings)
			}
			if tc.linked {
				// A second hard link: readable, but not the writer's to replace.
				if _, err := os.Stat(settings); err != nil {
					writeFile(t, settings, "{}")
				}
				if err := os.Link(settings, filepath.Join(t.TempDir(), "settings.json")); err != nil {
					t.Fatal(err)
				}
			}
			if tc.synced {
				if _, err := app.mutateState(func(st *state.State) {
					st.Synced = map[string]string{constants.ToolClaude: "main"}
				}); err != nil {
					t.Fatal(err)
				}
			}
			before, err := app.readClaudeUserSettingsRef()
			if err != nil {
				t.Fatal(err)
			}
			backups := backupCount(t, app)
			var backupID string
			_, stderr := captureStderr(t, func() int {
				if !tc.raced {
					backupID = app.pointAbsentClaudeUserSettings(t.Context(), commonOpts{Format: formatText}, tc.account)
					return constants.ExitOK
				}
				// Another writer sets the entry after the check before the
				// switch's lock: the check under the lock stops the switch
				// before its backup.
				ctx := withClaudeOwnerUnchecked(withSwitchPrecondition(t.Context(), func() error {
					writeFile(t, settings, empty)
					return app.absentClaudeUserSettings("main")
				}))
				if _, err := buildSwitch(ctx, app, commonOpts{Format: formatText}, constants.ToolClaude, "main"); !errors.Is(err, errSwitchPreconditionChanged) {
					t.Fatalf("switch under a changed precondition: %v", err)
				}
				return constants.ExitOK
			})
			if tc.points {
				wantClaudeReference(t, app, tc.account)
				if record, ok := managedRecord(t, app, constants.ClaudeManagedBindingRealHome); !ok || record.Account != tc.account || !record.PreviousAbsent {
					t.Fatalf("real-home record = %+v, %v", record, ok)
				}
				if backupID == "" || backupCount(t, app) != backups+1 || activeClaude(t, app) != "main" {
					t.Fatalf("the switch took no backup or moved the active account: %q", backupID)
				}
				return
			}
			if backupID != "" || backupCount(t, app) != backups {
				t.Fatalf("a re-login that must leave the settings alone switched: %q", backupID)
			}
			if tc.warning == "" && stderr != "" {
				t.Fatalf("unexpected warning %q", stderr)
			}
			if !strings.Contains(stderr, tc.warning) {
				t.Fatalf("stderr %q, want %q", stderr, tc.warning)
			}
			if tc.warning != "" && strings.Contains(stderr, claudeManagedUseCommand("main")) {
				t.Fatalf("a refusal kae use shares names kae use: %q", stderr)
			}
			noSecrets(t, stderr)
			after, err := app.readClaudeUserSettingsRef()
			if err != nil {
				t.Fatal(err)
			}
			if tc.raced {
				before = claudeUserSettingsRef{Present: true}
			}
			if after != before {
				t.Fatalf("settings reference changed: %+v -> %+v", before, after)
			}
		})
	}
}
