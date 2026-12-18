package cmd

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/paths"
)

// pinCreateFixture is a temp HOME with claude main/side and codex main captured,
// applyFixtureConfig as the configuration, and an unbound project directory as the
// working directory below parent.
func pinCreateFixture(t *testing.T) (app *App, parent, project string) {
	t.Helper()
	app = storeLinkTestApp(t)
	writeConfigFile(t, app, applyFixtureConfig)
	t.Setenv("HOME", app.Env.Home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Dir(app.Paths.ConfigDir))
	t.Setenv("XDG_DATA_HOME", filepath.Dir(app.Paths.DataDir))
	t.Setenv("XDG_STATE_HOME", filepath.Dir(app.Paths.StateDir))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Dir(app.Paths.RuntimeDir))
	t.Setenv("KAE_CLAUDE_DRIVER", "file")
	parent = t.TempDir()
	project = filepath.Join(parent, "side-project")
	if err := os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(project)
	return app, parent, project
}

func previewPinCreateJSON(t *testing.T, args ...string) pinCreatePreview {
	t.Helper()
	code, out := captureStdout(t, func() int {
		return root(append([]string{"pin", "--dry-run", "--json"}, args...), testNewApp)
	})
	mustExit(t, constants.ExitOK, code, out)
	return decodeReport[pinCreatePreview](t, out, "pin_create_preview_report")
}

// assertNoPrivateFixtureData fails when a report carries a credential, a secret
// reference or a companion value of the fixture.
func assertNoPrivateFixtureData(t *testing.T, out string) {
	t.Helper()
	for _, value := range []string{mainToken, sideToken, "codex-main-token", "secret_ref", "you@example.com", "exec(command", "__companion-token"} {
		if strings.Contains(out, value) {
			t.Fatalf("report leaked private fixture data %q: %s", value, out)
		}
	}
}

func TestPinCreatePreviewIsReadOnlyAndNamesThePlan(t *testing.T) {
	app, parent, _ := pinCreateFixture(t)
	before := pinPreviewTree(t, app.Env.Home, parent)
	code, out := captureStdout(t, func() int {
		return root([]string{"pin", "--dry-run", "--json", "side"}, testNewApp)
	})
	mustExit(t, constants.ExitOK, code, out)
	assertNoPrivateFixtureData(t, out)
	report := decodeReport[pinCreatePreview](t, out, "pin_create_preview_report")
	if !maps.Equal(before, pinPreviewTree(t, app.Env.Home, parent)) {
		t.Fatal("preview changed the fixture or created a lock file")
	}
	dir, err := cwdAbs()
	if err != nil {
		t.Fatal(err)
	}
	if report.Directory != dir || report.Profile != "side" || report.Mode != constants.PinModeShared ||
		report.GoverningBinding != nil || len(report.ReviewDigest) != 64 ||
		report.GitExclude.State != constants.PinGitExcludeNoRepository ||
		!slices.Equal(report.CompanionEnv, []string{"GH_TOKEN", "GIT_CONFIG_GLOBAL"}) {
		t.Fatalf("preview = %s", out)
	}
	want := []pinCreateTool{
		{Tool: constants.ToolName(constants.ToolClaude), Account: "side", Result: constants.PinToolBind, Store: constants.PinStoreNew},
		{Tool: constants.ToolName(constants.ToolCodex), Account: "main", Result: constants.PinToolBind, Store: constants.PinStoreNew},
	}
	if !slices.Equal(report.Tools, want) {
		t.Fatalf("tools = %+v", report.Tools)
	}
	isolated := previewPinCreateJSON(t, "-i", "side")
	if isolated.Mode != constants.PinModeIsolated || isolated.ReviewDigest == report.ReviewDigest {
		t.Fatalf("isolated preview = %+v", isolated)
	}
	code, out = captureStdout(t, func() int { return root([]string{"pin", "--dry-run", "side"}, testNewApp) })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(out, "Would bind") || !strings.Contains(out, "claude: account side") {
		t.Fatalf("text preview = %s", out)
	}

	// A tool whose account has no saved login is still bound, without one.
	writeConfigFile(t, app, applyFixtureConfig+"[profiles.beta.accounts]\nclaude = \"side\"\ncodex = \"alt\"\n")
	beta := previewPinCreateJSON(t, "beta")
	if len(beta.Tools) != 2 || beta.Tools[1].Result != constants.PinToolNoSavedLogin || beta.Tools[1].Store != constants.PinStoreNew {
		t.Fatalf("beta tools = %+v", beta.Tools)
	}
}

func TestPinCreatePreviewRefusesWhatItMustNotBind(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		setup   func(t *testing.T, app *App, project string)
		exit    int
		message string
	}{
		{
			name: "existing fragment", args: []string{"side"}, exit: constants.ExitUnsafeRefused, message: "already has a binding",
			setup: func(t *testing.T, _ *App, project string) {
				writeFile(t, filepath.Join(project, fragmentRelPath), "not a kae fragment\n")
			},
		},
		{
			name: "symlinked config parent", args: []string{"side"}, exit: constants.ExitUnsafeRefused, message: "not a plain directory",
			setup: func(t *testing.T, _ *App, project string) {
				outside := t.TempDir()
				if err := os.Symlink(outside, filepath.Join(project, ".config")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "legacy block", args: []string{"side"}, exit: constants.ExitUnsafeRefused, message: "older kagikae block",
			setup: func(t *testing.T, _ *App, project string) {
				writeFile(t, filepath.Join(project, ".mise.toml"), miseBlockStart+"\n[env]\n"+miseBlockEnd+"\n")
			},
		},
		{
			name: "home", args: []string{"side"}, exit: constants.ExitUnsafeRefused, message: "does not bind the home directory",
			setup: func(t *testing.T, app *App, _ string) { t.Chdir(app.Env.Home) },
		},
		{name: "no saved login", args: []string{"alt"}, exit: constants.ExitUnsafeRefused, message: "no saved login"},
		{name: "unknown profile", args: []string{"zeta"}, exit: constants.ExitNotFound},
		{name: "tree", args: []string{"-t", "side"}, exit: constants.ExitUsage, message: "-s or -i only"},
		{name: "no link", args: []string{"--no-link", "side"}, exit: constants.ExitUsage, message: "-s or -i only"},
		{name: "both modes", args: []string{"-s", "-i", "side"}, exit: constants.ExitUsage, message: "mutually exclusive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, parent, project := pinCreateFixture(t)
			writeConfigFile(t, app, applyFixtureConfig+"[profiles.alt.accounts]\nclaude = \"alt\"\n")
			if tc.setup != nil {
				tc.setup(t, app, project)
			}
			before := pinPreviewTree(t, app.Env.Home, parent)
			for _, args := range [][]string{
				append([]string{"pin", "--dry-run", "--json"}, tc.args...),
				append([]string{"pin", "--json", "--expect-plan", strings.Repeat("0", 64)}, tc.args...),
			} {
				code, out := captureStdout(t, func() int { return root(args, testNewApp) })
				mustExit(t, tc.exit, code, out)
				// The guarded apply words every refusal of its first plan alike.
				if args[1] == "--dry-run" && !strings.Contains(out, tc.message) {
					t.Fatalf("%v: %s", args, out)
				}
				if args[1] == "--json" {
					report := decodeReport[pinCreateApplyReport](t, out, "pin_create_apply_report")
					if report.Outcome != constants.PinCreateRefused || report.OK {
						t.Fatalf("guarded refusal = %s", out)
					}
				}
				if !maps.Equal(before, pinPreviewTree(t, app.Env.Home, parent)) {
					t.Fatalf("%v changed the fixture", args)
				}
			}
		})
	}
}

func TestPinCreatePreviewReportsTheBindingAboveAndAnEarlierStore(t *testing.T) {
	app, parent, project := pinCreateFixture(t)
	ctx := context.Background()
	t.Chdir(parent)
	code, out := captureStdout(t, func() int {
		return runPin(ctx, app, commonOpts{Format: formatText}, "main", modeShared, false)
	})
	mustExit(t, constants.ExitOK, code, out)
	t.Chdir(project)
	code, out = captureStdout(t, func() int {
		return runPin(ctx, app, commonOpts{Format: formatText}, "side", modeShared, false)
	})
	mustExit(t, constants.ExitOK, code, out)
	code, out = captureStdout(t, func() int { return runUnpin(ctx, app, commonOpts{Format: formatText}, false) })
	mustExit(t, constants.ExitOK, code, out)

	report := previewPinCreateJSON(t, "side")
	above := report.GoverningBinding
	if above == nil || !samePath(above.Directory, parent) || above.Profile != "main" ||
		above.Mode != constants.PinModeShared || above.Accounts["claude"] != "main" {
		t.Fatalf("governing binding = %+v", above)
	}
	for _, tool := range report.Tools {
		if tool.Store != constants.PinStoreExisting {
			t.Fatalf("an earlier binding's store reads as %q: %+v", tool.Store, report.Tools)
		}
	}
	code, out = captureStdout(t, func() int {
		return root([]string{"pin", "--json", "--expect-plan", report.ReviewDigest, "side"}, testNewApp)
	})
	mustExit(t, constants.ExitOK, code, out)
	applied := decodeReport[pinCreateApplyReport](t, out, "pin_create_apply_report")
	if applied.Outcome != constants.PinCreateApplied {
		t.Fatalf("apply below a binding = %s", out)
	}
}

var capturedAtLine = regexp.MustCompile(`(?m)^captured_at = .*$`)

func TestPinCreateGuardedApplyReportsObservedOutcome(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		exit int
		want constants.PinCreateOutcome
	}{
		{"applied", constants.ExitOK, constants.PinCreateApplied},
		{"invalid digest", constants.ExitUsage, constants.PinCreateRefused},
		{"text output", constants.ExitUsage, ""},
		{"preview flag", constants.ExitUsage, constants.PinCreateRefused},
		{"other mode", constants.ExitUnsafeRefused, constants.PinCreateRefused},
		{"other profile", constants.ExitUnsafeRefused, constants.PinCreateRefused},
		{"fragment created", constants.ExitUnsafeRefused, constants.PinCreateRefused},
		{"profile changed", constants.ExitUnsafeRefused, constants.PinCreateRefused},
		{"directory recreated", constants.ExitUnsafeRefused, constants.PinCreateRefused},
		{"binding above changed", constants.ExitUnsafeRefused, constants.PinCreateRefused},
		{"account saved again", constants.ExitUnsafeRefused, constants.PinCreateRefused},
		{"busy lock", constants.ExitLockBusy, constants.PinCreateRefused},
		{"configuration drift under the lock", constants.ExitUnsafeRefused, constants.PinCreateRefused},
		{"fragment appears before the write", constants.ExitUnsafeRefused, constants.PinCreateIndeterminate},
		{"failure before the fragment", constants.ExitError, constants.PinCreateNotBound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, parent, project := pinCreateFixture(t)
			preview := previewPinCreateJSON(t, "side")
			dir := preview.Directory
			pinID := paths.PinID(dir)
			lockFile := filepath.Join(app.Paths.LocksDir(), "pin-"+pinID+".lock")
			breadcrumb := app.Paths.PinRecordFile(pinID)

			digest := preview.ReviewDigest
			args := []string{"pin", "--json", "--expect-plan", digest, "side"}
			applyCLI := true
			load := func() *App { return testNewApp("") }
			var afterChange map[string]pinPreviewEntry
			const foreign = "# a fragment kae did not write\n"
			swapped := false
			switch tc.name {
			case "invalid digest":
				args[3] = "zz"
			case "text output":
				args = []string{"pin", "--expect-plan", digest, "side"}
			case "preview flag":
				args = append(args, "--dry-run=false")
			case "other mode":
				args = append(args, "-i")
			case "other profile":
				args[4] = "main"
			case "fragment created":
				writeFile(t, fragmentRelPath, foreign)
			case "profile changed":
				writeFile(t, app.ConfigPath, strings.Replace(applyFixtureConfig, `name = "Side"`, `name = "Changed"`, 1))
			case "directory recreated":
				if err := os.Rename(project, filepath.Join(parent, "old-side-project")); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(project, 0o700); err != nil {
					t.Fatal(err)
				}
				t.Chdir(project)
			case "binding above changed":
				t.Chdir(parent)
				code, out := captureStdout(t, func() int {
					return runPin(ctx, app, commonOpts{Format: formatText}, "main", modeShared, false)
				})
				mustExit(t, constants.ExitOK, code, out)
				t.Chdir(project)
			case "account saved again":
				file := filepath.Join(app.Paths.AccountDir(constants.ToolClaude, "side"), "account.toml")
				original := readFile(t, file)
				changed := capturedAtLine.ReplaceAllString(original, "captured_at = 2001-02-03T04:05:06Z")
				if changed == original {
					t.Fatal("fixture account has no captured_at line")
				}
				writeFile(t, file, changed)
			case "busy lock":
				pinLock, err := app.acquirePinLock(dir)
				if err != nil {
					t.Fatal(err)
				}
				defer pinLock.Release()
			case "configuration drift under the lock":
				applyCLI = false
				calls := 0
				load = func() *App {
					calls++
					if calls == 2 {
						if pinLock, err := app.acquirePinLock(dir); exitOf(err) != constants.ExitLockBusy {
							if pinLock != nil {
								pinLock.Release()
							}
							t.Fatalf("second plan was outside the pin lock: %v", err)
						}
						writeFile(t, app.ConfigPath, strings.Replace(applyFixtureConfig, `name = "Side"`, `name = "Changed"`, 1))
						afterChange = pinPreviewTree(t, app.Env.Home, parent)
					}
					return testNewApp("")
				}
			case "fragment appears before the write":
				originalSync := patch.SyncFile
				t.Cleanup(func() { patch.SyncFile = originalSync })
				patch.SyncFile = func(f *os.File) error {
					if !swapped && filepath.Dir(f.Name()) == filepath.Dir(breadcrumb) {
						swapped = true
						writeFile(t, filepath.Join(dir, fragmentRelPath), foreign)
					}
					return originalSync(f)
				}
			case "failure before the fragment":
				if err := os.Rename(app.Paths.SecretsDir(), filepath.Join(app.Env.Home, "offline-captures")); err != nil {
					t.Fatal(err)
				}
			}

			before := pinPreviewTree(t, app.Env.Home, parent)
			if afterChange == nil {
				afterChange = before
			}
			code, out := captureStdout(t, func() int {
				if !applyCLI {
					return runGuardedPinCreate(ctx, load, "side", modeShared, digest)
				}
				return root(args, testNewApp)
			})
			mustExit(t, tc.exit, code, out)
			assertNoPrivateFixtureData(t, out)
			if tc.want == "" {
				return
			}
			report := decodeReport[pinCreateApplyReport](t, out, "pin_create_apply_report")
			if report.Outcome != tc.want || report.OK != (tc.exit == constants.ExitOK) {
				t.Fatalf("report = %s", out)
			}
			if tc.exit != constants.ExitOK && (report.Binding != nil || report.GitExclude != "" ||
				report.ErrorCode != constants.ErrorCode(tc.exit)) {
				t.Fatalf("unexpected failure report: %s", out)
			}
			switch report.Outcome {
			case constants.PinCreateRefused:
				after := pinPreviewTree(t, app.Env.Home, parent)
				delete(after, lockFile)
				delete(afterChange, lockFile)
				if !maps.Equal(afterChange, after) {
					t.Fatal("refusal changed the fixture beyond the pin lock file")
				}
			case constants.PinCreateIndeterminate:
				if !swapped || readFile(t, filepath.Join(dir, fragmentRelPath)) != foreign {
					t.Fatal("the guard overwrote a fragment that appeared before the write")
				}
			case constants.PinCreateNotBound:
				if _, err := os.Lstat(filepath.Join(dir, fragmentRelPath)); !os.IsNotExist(err) {
					t.Fatalf("not_bound left a fragment: %v", err)
				}
				if readFile(t, breadcrumb) != dir+"\n" {
					t.Fatal("positive write witness did not occur")
				}
				// Once the cause is gone, previewing and applying again binds the directory.
				if err := os.Rename(filepath.Join(app.Env.Home, "offline-captures"), app.Paths.SecretsDir()); err != nil {
					t.Fatal(err)
				}
				retry := previewPinCreateJSON(t, "side")
				code, out := captureStdout(t, func() int {
					return root([]string{"pin", "--json", "--expect-plan", retry.ReviewDigest, "side"}, testNewApp)
				})
				mustExit(t, constants.ExitOK, code, out)
			case constants.PinCreateApplied:
				want := map[string]string{"claude": "side", "codex": "main"}
				if report.Binding == nil || report.Binding.Profile != "side" || report.Binding.Mode != constants.PinModeShared ||
					!maps.Equal(report.Binding.Accounts, want) || report.GitExclude != constants.PinGitExcludeResultNoRepository ||
					report.Directory != dir || readFile(t, breadcrumb) != dir+"\n" {
					t.Fatalf("unexpected apply/readback: %s", out)
				}
				if got := fragmentEnvValue(t, dir, credentialEnvVar(constants.ToolClaude)); got != app.credStoreDir(constants.ToolClaude, "side") {
					t.Fatalf("claude credential export = %q", got)
				}
				if got := fragmentEnvValue(t, dir, "GIT_CONFIG_GLOBAL"); got != app.Paths.CompanionConfigFile("side", constants.CompanionGit) {
					t.Fatalf("companion export = %q", got)
				}
				beforeReplay := pinPreviewTree(t, app.Env.Home, parent)
				code, replay := captureStdout(t, func() int { return root(args, testNewApp) })
				mustExit(t, constants.ExitUnsafeRefused, code, replay)
				if !maps.Equal(beforeReplay, pinPreviewTree(t, app.Env.Home, parent)) {
					t.Fatal("replay changed the fixture")
				}
			}
		})
	}
}

// A fragment that appears after the plan under the lock is refused before the first
// write, so the bind never reads it as the binding it replaces.
func TestPinCreateBindRefusesAFragmentThatAppearsAfterThePlan(t *testing.T) {
	app, parent, project := pinCreateFixture(t)
	plan, err := testNewApp("").planPinCreate(context.Background(), "side", modeShared)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(project, fragmentRelPath), "# a fragment kae did not write\n")
	before := pinPreviewTree(t, app.Env.Home, parent)
	progress, err := testNewApp("").bindDirectory(context.Background(), plan.Report.Directory, "side", modeShared, false, &plan)
	if exitOf(err) != constants.ExitUnsafeRefused || progress.wrote {
		t.Fatalf("bind over a new fragment: wrote=%v err=%v", progress.wrote, err)
	}
	if !maps.Equal(before, pinPreviewTree(t, app.Env.Home, parent)) {
		t.Fatal("the refused bind changed the fixture")
	}
}

// TestPinCreateBindsWhatKaePinBinds holds the guarded apply to the same directory
// state a plain kae pin of the profile leaves.
func TestPinCreateBindsWhatKaePinBinds(t *testing.T) {
	for _, mode := range []string{modeShared, modeIsolated} {
		t.Run(mode, func(t *testing.T) {
			app, parent, project := pinCreateFixture(t)
			sibling := filepath.Join(parent, "main-app")
			if err := os.Mkdir(sibling, 0o700); err != nil {
				t.Fatal(err)
			}
			flag := "-s"
			if mode == modeIsolated {
				flag = "-i"
			}
			preview := previewPinCreateJSON(t, flag, "side")
			code, out := captureStdout(t, func() int {
				return root([]string{"pin", "--json", "--expect-plan", preview.ReviewDigest, flag, "side"}, testNewApp)
			})
			mustExit(t, constants.ExitOK, code, out)
			guarded := strings.ReplaceAll(readFile(t, filepath.Join(project, fragmentRelPath)), paths.PinID(preview.Directory), "PIN")

			t.Chdir(sibling)
			code, out = captureStdout(t, func() int {
				return runPin(context.Background(), app, commonOpts{Format: formatText}, "side", mode, false)
			})
			mustExit(t, constants.ExitOK, code, out)
			siblingDir, err := cwdAbs()
			if err != nil {
				t.Fatal(err)
			}
			plain := strings.ReplaceAll(readFile(t, filepath.Join(sibling, fragmentRelPath)), paths.PinID(siblingDir), "PIN")
			if guarded != plain {
				t.Fatalf("guarded fragment:\n%s\nplain fragment:\n%s", guarded, plain)
			}
			for _, tool := range []string{constants.ToolClaude, constants.ToolCodex} {
				if _, err := os.Readlink(filepath.Join(project, storeLinkRelPath(tool))); err != nil {
					t.Fatalf("guarded apply left no %s store link: %v", tool, err)
				}
			}
		})
	}
}
