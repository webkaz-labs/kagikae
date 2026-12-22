package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
)

func TestCodexRunHomeCaseAliasUsesFilesystemIdentity(t *testing.T) {
	for _, leaf := range codexRunHomeLeaves {
		t.Run(leaf, func(t *testing.T) { testCodexRunHomeCaseAlias(t, leaf) })
	}
}

func testCodexRunHomeCaseAlias(t *testing.T, leaf string) {
	parent := t.TempDir()
	root := filepath.Join(parent, "data")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(parent, "Data")
	err := os.Mkdir(other, 0o700)
	if err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	candidate := filepath.Join(other, "side", leaf)
	if err := os.MkdirAll(candidate, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := codexRunHomeCandidate(root, candidate); got != os.IsExist(err) {
		t.Fatalf("case-distinct root was classified as managed = %v, mkdir = %v", got, err)
	}
	if os.IsExist(err) {
		t.Log("fixture filesystem treats data and Data as aliases")
		if !codexRunHomeCandidate(root, filepath.Join(other, "side", strings.ToUpper(leaf))) {
			t.Fatal("the existing case alias of the store was not classified as managed")
		}
	} else {
		t.Log("fixture filesystem treats data and Data as separate directories")
		distinct := filepath.Join(root, "side", strings.ToUpper(leaf))
		if err := os.MkdirAll(distinct, 0o700); err != nil {
			t.Fatal(err)
		}
		if codexRunHomeCandidate(root, distinct) {
			t.Fatal("the distinct case-sensitive path was classified as managed")
		}
	}
	missingRoot := filepath.Join(parent, "missing")
	if !codexRunHomeCandidate(missingRoot, filepath.Join(parent, "Missing", "side", strings.ToUpper(leaf))) {
		t.Fatal("a missing case-folded root and store were not classified as potentially managed")
	}
}

func TestCodexRunSelectionRecheckedUnderCredentialLease(t *testing.T) {
	for _, change := range []string{"root retargeted", "same path replaced"} {
		t.Run(change, func(t *testing.T) {
			env := map[string]string{constants.EnvKaeAccount: "codex/main"}
			app := testApp(t, env)
			saveReloginPreviewFixture(t, app, "codex", &state.State{SchemaVersion: constants.SchemaVersion})
			configured := app.Paths.DataDir
			roots, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			rootA, rootB := filepath.Join(roots, "first"), filepath.Join(roots, "second")
			if err := os.Rename(configured, rootA); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(rootA, configured); err != nil {
				t.Fatal(err)
			}
			home := app.codexSharedHomeAt(rootA, "main")
			env["CODEX_HOME"] = home
			writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
			selected, err := app.selectCodexRunHome()
			if err != nil || selected.home != home {
				t.Fatalf("selection = %v, err = %v", selected.home, err)
			}
			defer selected.dir.Close()
			ctx := withCodexRunSelection(t.Context(), selected)
			if err := app.requireManagedCodexReloginTarget(ctx, "main"); err != nil {
				t.Fatal(err)
			}
			if change == "root retargeted" {
				if err := os.Rename(rootA, rootB); err != nil {
					t.Fatal(err)
				}
				// Keep a valid copy at the original path. The configured alias now
				// points at another independently valid store.
				writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
				replacement := filepath.Join(filepath.Dir(configured), "replacement")
				if err := os.Symlink(rootB, replacement); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(replacement, configured); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Rename(home, home+"-original"); err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
			}

			release, err := app.acquireCodexSharedCredentialLease("main")
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			if _, spec, err := app.codexSharedPreservationOrigin(t.Context(), "main"); err != nil || spec.Target == "" {
				t.Fatalf("explicit target fixture is invalid: %v", err)
			}
			if _, _, err := app.codexSharedPreservationOrigin(ctx, "main"); exitOf(err) != constants.ExitUnsafeRefused ||
				codexSharedUnavailable(err) == nil {
				t.Fatalf("selected target change was not refused: %v", err)
			}
		})
	}
}

func TestReloginVerifiesCustomCodexSourceFromLaunch(t *testing.T) {
	env := map[string]string{}
	app := testApp(t, env)
	isolateProcessEnv(t, app)
	refuseReloginPreviewTestLaunch(t)
	t.Chdir(t.TempDir())
	writeConfigFile(t, app, applyFixtureConfig)
	captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
	fresh := runningCodexLoginFixture(app.Now(), app.Now().Add(time.Hour), "fixture-grant", "fixture-token")
	if err := testBackend(t, app).Set(t.Context(), account.SecretRef(constants.ToolCodex, "main", "auth"), fresh); err != nil {
		t.Fatal(err)
	}
	source, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	env["CODEX_HOME"] = source
	writeFile(t, filepath.Join(source, codexSharedConfigFile), "cli_auth_credentials_store = \"file\"\n")
	home, err := prepareCodexSharedRunFixture(t, app, "main", codexTUILaunch{})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := app.acquireCodexSharedCredentialLease("main")
	if err != nil {
		t.Fatal(err)
	}
	defer lease()
	if got := readFile(t, filepath.Join(home, codexSharedSourceFile)); got != source {
		t.Fatal("launch did not record the resolved source")
	}
	for _, variable := range codexTUIEnv(home, runTarget{Tool: constants.ToolCodex, Account: "main"}) {
		name, value, _ := strings.Cut(variable, "=")
		t.Setenv(name, value)
	}
	preview := func(args ...string) (int, string) {
		t.Helper()
		code, out, stderr := captureBoth(t, func() int {
			return cmdRelogin(t.Context(), append(args, "--dry-run", "--json"), testNewApp)
		})
		if stderr != "" || strings.Contains(out, source) || strings.Contains(out, home) {
			t.Fatalf("preview exposed private paths or emitted stderr: %s %s", out, stderr)
		}
		return code, out
	}
	checkPreview := func(args ...string) {
		t.Helper()
		code, out := preview(args...)
		mustExit(t, constants.ExitOK, code, out)
		report := decodeReport[reloginPreview](t, out, "relogin_preview_report")
		if report.Account != "main" ||
			report.Scope != constants.ReloginScopeSharedRun || report.Evidence != constants.ReloginEvidenceLock {
			t.Fatalf("unexpected launch target: %s", out)
		}
	}
	checkPreview("codex")
	checkPreview("codex", "main", "--scope", constants.ReloginScopeSharedRun)

	if err := os.Remove(filepath.Join(home, codexSharedSourceFile)); err != nil {
		t.Fatal(err)
	}
	code, out := preview()
	mustExit(t, constants.ExitUnsafeRefused, code, out)
	if !strings.Contains(out, "\"reason\": \"scope_unavailable\"") || !strings.Contains(out, "the original source") {
		t.Fatalf("classic custom launch did not report a remedy: %s", out)
	}
	t.Setenv("CODEX_HOME", source)
	checkPreview("codex", "main", "--scope", constants.ReloginScopeSharedRun)

	// A record cannot authorize a mismatched config link or a source within the store.
	t.Setenv("CODEX_HOME", home)
	other := t.TempDir()
	for _, invalid := range []string{other, home} {
		writeFile(t, filepath.Join(home, codexSharedSourceFile), invalid)
		code, out := preview("codex")
		mustExit(t, constants.ExitUnsafeRefused, code, out)
		if !strings.Contains(out, "\"reason\": \"scope_unavailable\"") {
			t.Fatalf("invalid provenance was not rejected: %s", out)
		}
	}
	record := filepath.Join(home, codexSharedSourceFile)
	symlinkTarget := filepath.Join(t.TempDir(), "record")
	writeFile(t, symlinkTarget, source)
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(symlinkTarget, record); err != nil {
		t.Fatal(err)
	}
	code, out = preview("codex")
	mustExit(t, constants.ExitUnsafeRefused, code, out)
	if !strings.Contains(out, "\"reason\": \"scope_unavailable\"") {
		t.Fatalf("linked provenance was not rejected: %s", out)
	}
}
