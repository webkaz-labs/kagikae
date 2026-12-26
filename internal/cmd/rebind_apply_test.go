package cmd

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/paths"
)

const applyFixtureConfig = `
[security]
secret_backend = "file"
[tools.claude]
driver = "file"
[profiles.main.accounts]
claude = "main"
codex = "main"
[profiles.side.accounts]
claude = "side"
codex = "main"
[profiles.side.companions.git]
name = "Side"
email = "you@example.com"
[profiles.side.companions.gh]
GH_TOKEN = ""
`

func TestPinGuardedRebindReportsObservedOutcome(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		exit int
		want constants.RebindOutcome
	}{
		{"invalid digest", constants.ExitUsage, constants.RebindOutcomeRefused},
		{"incompatible dry-run flag", constants.ExitUsage, constants.RebindOutcomeRefused},
		{"wrong directory", constants.ExitUnsafeRefused, constants.RebindOutcomeRefused},
		{"wrong account", constants.ExitUnsafeRefused, constants.RebindOutcomeRefused},
		{"stale before lock", constants.ExitUnsafeRefused, constants.RebindOutcomeRefused},
		{"redirected identity reference", constants.ExitUnsafeRefused, constants.RebindOutcomeRefused},
		{"fresh configuration drift after lock", constants.ExitUnsafeRefused, constants.RebindOutcomeRefused},
		{"busy existing lock", constants.ExitLockBusy, constants.RebindOutcomeRefused},
		{"failure after writes began", constants.ExitError, constants.RebindOutcomeIndeterminate},
		{"existing binding through lock bootstrap", constants.ExitOK, constants.RebindOutcomeApplied},
		{"rebuild without profile record", constants.ExitUnsafeRefused, constants.RebindOutcomeRefused},
		{"noncanonical redactions collide on rewrite", constants.ExitUnsafeRefused, constants.RebindOutcomeRefused},
		{"drifted shared export", constants.ExitUnsafeRefused, constants.RebindOutcomeRefused},
		{"drifted tree export", constants.ExitUnsafeRefused, constants.RebindOutcomeRefused},
		{"legacy shared split migration", constants.ExitOK, constants.RebindOutcomeApplied},
		{"tree effective exports", constants.ExitOK, constants.RebindOutcomeApplied},
		{"metadata replaced after recheck", constants.ExitUnsafeRefused, constants.RebindOutcomeIndeterminate},
		{"harvest keeps newer target payload", constants.ExitOK, constants.RebindOutcomeApplied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := storeLinkTestApp(t)
			bindMode := modeIsolated
			switch tc.name {
			case "drifted shared export", "legacy shared split migration":
				bindMode = modeShared
			case "drifted tree export", "tree effective exports":
				bindMode = modeTree
			}
			writeConfigFile(t, app, applyFixtureConfig)
			t.Setenv("HOME", app.Env.Home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Dir(app.Paths.ConfigDir))
			t.Setenv("XDG_DATA_HOME", filepath.Dir(app.Paths.DataDir))
			t.Setenv("XDG_STATE_HOME", filepath.Dir(app.Paths.StateDir))
			t.Setenv("XDG_RUNTIME_DIR", filepath.Dir(app.Paths.RuntimeDir))
			t.Setenv("KAE_CLAUDE_DRIVER", "file")
			parent := t.TempDir()
			project := filepath.Join(parent, "main-app")
			if err := os.Mkdir(project, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Chdir(project)
			dir, err := cwdAbs()
			if err != nil {
				t.Fatal(err)
			}
			code, out := captureStdout(t, func() int {
				return runPin(ctx, app, commonOpts{Format: formatText}, "main", bindMode, false)
			})
			mustExit(t, constants.ExitOK, code, out)
			pinID := paths.PinID(dir)
			breadcrumb := app.Paths.PinRecordFile(pinID)
			lockFile := filepath.Join(app.Paths.LocksDir(), "pin-"+pinID+".lock")
			for _, path := range []string{breadcrumb, lockFile} {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}

			current := readFile(t, fragmentRelPath)
			malformed := true
			switch tc.name {
			case "rebuild without profile record":
				current = strings.Replace(current, fragProfilePrefix+"main\n", "", 1)
				current = strings.Replace(current, `KAE_PROFILE = "main"`, `KAE_PROFILE = ""`, 1)
			case "noncanonical redactions collide on rewrite":
				current = strings.Replace(current, "\n[env]\n", "\nredactions =  [\"GH_TOKEN\"]\n[env]\n", 1)
			case "drifted shared export", "drifted tree export":
				current = editPinPreviewFixture(t, current, "CLAUDE_CONFIG_DIR = ", `CLAUDE_CONFIG_DIR = "/unrelated/project-store"`, false)
			default:
				malformed = false
			}
			if malformed {
				writeFile(t, fragmentRelPath, current)
				before := pinPreviewTree(t, app.Env.Home, parent)
				for _, args := range [][]string{
					{"pin", "--json", "--dry-run", "claude", "side"},
					{"pin", "--json", "--expect-plan", strings.Repeat("0", 64), "claude", "side"},
				} {
					code, out := captureStdout(t, func() int { return root(args, testNewManagedLoginApp) })
					mustExit(t, tc.exit, code, out)
					if strings.Contains(out, "/unrelated") || strings.Contains(out, "GH_TOKEN") {
						t.Fatal("validation echoed fixture values")
					}
					if !maps.Equal(before, pinPreviewTree(t, app.Env.Home, parent)) {
						t.Fatal("validation of an unrecognizable rewrite changed the fixture")
					}
				}
				t.Logf("exit=%d before any lock/bootstrap or mutation", tc.exit)
				return
			}
			if tc.name == "legacy shared split migration" {
				makePreSplit(t, app, constants.ToolClaude, "main", dir, app.Paths.SharedDir(pinID, constants.ToolClaude))
			}
			targetHome, ok := app.modeStoreDir(bindMode, pinID, constants.ToolClaude, "side")
			if !ok {
				t.Fatal("fixture had no target home")
			}
			const newerToken = "fixture-guarded-newer-copy"
			if tc.name == "harvest keeps newer target payload" {
				expires := time.Now().Add(time.Hour)
				captureClaudeAt(t, app, "side", sideToken, expires)
				dropClaudeManagedLogins(t, app, "side")
				reader := filepath.Join(parent, "side-app")
				if err := os.Mkdir(reader, 0o700); err != nil {
					t.Fatal(err)
				}
				t.Chdir(reader)
				code, out := captureStdout(t, func() int {
					return runPin(ctx, app, commonOpts{Format: formatText}, "side", modeIsolated, false)
				})
				mustExit(t, constants.ExitOK, code, out)
				t.Chdir(dir)
				writeFile(t, dirCredFile(app, constants.ToolClaude, "side", targetHome),
					claudeOAuthPayload(newerToken, expires.Add(time.Hour)))
			}

			if tc.name == "failure after writes began" {
				dropClaudeManagedLogins(t, app, "side") // the credential write is what fails
			}
			code, out = captureStdout(t, func() int {
				return root([]string{"pin", "--json", "--dry-run", "claude", "side"}, testNewManagedLoginApp)
			})
			mustExit(t, constants.ExitOK, code, out)
			preview := decodeReport[rebindPreview](t, out, "pin_preview_report")
			if len(preview.ReviewDigest) != 64 {
				t.Fatalf("preview = %s", out)
			}

			digest := preview.ReviewDigest
			account := "side"
			var extraFlags []string
			applyCLI := true
			load := func() *App { return testNewManagedLoginApp("") }
			var afterScaffold map[string]pinPreviewEntry
			swapped := false
			switch tc.name {
			case "invalid digest":
				digest = ""
			case "incompatible dry-run flag":
				extraFlags = []string{"--dry-run=false"}
			case "wrong directory":
				sibling := filepath.Join(parent, "side-app")
				writeFile(t, filepath.Join(sibling, fragmentRelPath), readFile(t, fragmentRelPath))
				t.Chdir(sibling)
			case "wrong account":
				account = "main"
			case "stale before lock":
				writeFile(t, fragmentRelPath, readFile(t, fragmentRelPath)+"# changed fixture comment\n")
			case "redirected identity reference":
				file := filepath.Join(app.Paths.AccountDir(constants.ToolClaude, "side"), "account.toml")
				original := readFile(t, file)
				changed := strings.Replace(original, "claude/side/oauth_account", "claude/main/oauth_account", 1)
				if changed == original {
					t.Fatal("fixture lacked its recorded identity reference")
				}
				writeFile(t, file, changed)
			case "fresh configuration drift after lock":
				applyCLI = false
				calls := 0
				load = func() *App {
					calls++
					if calls == 2 {
						if _, err := os.Stat(lockFile); err != nil {
							t.Fatalf("expected bootstrap lock during fresh read: %v", err)
						}
						if pinLock, err := app.acquirePinLock(dir); exitOf(err) != constants.ExitLockBusy {
							if pinLock != nil {
								pinLock.Release()
							}
							t.Fatalf("fresh read was outside the pin lock: %v", err)
						}
						newConfig := strings.Replace(applyFixtureConfig, `name = "Side"`, `name = "Changed"`, 1)
						writeFile(t, app.ConfigPath, newConfig)
						afterScaffold = pinPreviewTree(t, app.Env.Home, parent)
					}
					return testNewManagedLoginApp("")
				}
			case "busy existing lock":
				pinLock, err := app.acquirePinLock(dir)
				if err != nil {
					t.Fatal(err)
				}
				defer pinLock.Release()
			case "metadata replaced after recheck":
				originalSync := patch.SyncFile
				t.Cleanup(func() { patch.SyncFile = originalSync })
				patch.SyncFile = func(f *os.File) error {
					if !swapped && filepath.Dir(f.Name()) == filepath.Dir(breadcrumb) {
						swapped = true
						file := filepath.Join(app.Paths.AccountDir(constants.ToolClaude, "side"), "account.toml")
						original := readFile(t, file)
						changed := strings.Replace(original, "claude/side/oauth_account", "claude/main/oauth_account", 1)
						if changed == original {
							t.Fatal("fixture lacked its recorded identity reference")
						}
						writeFile(t, file, changed)
					}
					return originalSync(f)
				}
			case "failure after writes began":
				if err := os.Rename(app.Paths.SecretsDir(), filepath.Join(app.Env.Home, "offline-captures")); err != nil {
					t.Fatal(err)
				}
			case "existing binding through lock bootstrap":
				if err := os.Rename(app.Paths.LocksDir(), filepath.Join(app.Env.Home, "old-locks")); err != nil {
					t.Fatal(err)
				}
			}

			before := pinPreviewTree(t, app.Env.Home, parent)
			code, out = captureStdout(t, func() int {
				if !applyCLI {
					return runGuardedRebind(ctx, load, "claude", account, digest)
				}
				return root(append([]string{"pin", "--json", "--expect-plan=" + digest, "claude", account}, extraFlags...), testNewManagedLoginApp)
			})
			mustExit(t, tc.exit, code, out)
			report := decodeReport[rebindApplyReport](t, out, "pin_apply_report")
			if report.Outcome != tc.want || report.OK != (tc.exit == constants.ExitOK) {
				t.Fatalf("report = %s", out)
			}
			if tc.exit != constants.ExitOK && (report.Binding != nil || report.ErrorCode != constants.ErrorCode(tc.exit)) {
				t.Fatalf("unexpected failure report: %s", out)
			}
			for _, value := range []string{mainToken, sideToken, newerToken, "secret_ref", "you@example.com", "exec(command"} {
				if strings.Contains(out, value) {
					t.Fatal("Apply report leaked private fixture data")
				}
			}
			switch report.Outcome {
			case constants.RebindOutcomeRefused:
				if afterScaffold != nil {
					before = afterScaffold
				}
				after := pinPreviewTree(t, app.Env.Home, parent)
				if !maps.Equal(before, after) {
					t.Fatal("refusal changed fixture beyond the measured lock bootstrap")
				}
				t.Logf("exit=%d refused, %d fixture entries unchanged", code, len(before))
			case constants.RebindOutcomeIndeterminate:
				if readFile(t, breadcrumb) != dir+"\n" {
					t.Fatal("positive write witness did not occur")
				}
				binding, _, err := readDirFragment()
				if err != nil || binding.Accounts[constants.ToolClaude] != "main" {
					t.Fatalf("unexpected partial fixture binding: %+v (%v)", binding, err)
				}
				if tc.name == "metadata replaced after recheck" {
					if !swapped {
						t.Fatal("metadata replacement did not occur after recheck")
					}
					if _, err := os.Stat(dirCredFile(app, constants.ToolClaude, "side", targetHome)); !os.IsNotExist(err) {
						t.Fatalf("redirected snapshot mutated the target credential: %v", err)
					}
				}
				t.Logf("exit=%d indeterminate, breadcrumb exists and old binding remains", code)
			case constants.RebindOutcomeApplied:
				want := map[string]string{"claude": "side", "codex": "main"}
				if bindMode == modeTree {
					delete(want, "codex")
				}
				if report.Binding == nil || string(report.Binding.Mode) != bindMode || report.Binding.Profile != "side" ||
					!maps.Equal(report.Binding.Accounts, want) || readFile(t, breadcrumb) != dir+"\n" {
					t.Fatalf("unexpected successful apply/readback: %s", out)
				}
				if actual := fragmentEnvValue(t, dir, isolationEnvVar(constants.ToolClaude)); actual != targetHome {
					t.Fatalf("effective home = %q, want %q", actual, targetHome)
				}
				wantCredential := managedClaudeLoginOf(t, app, "side")
				if tc.name == "harvest keeps newer target payload" {
					wantCredential = app.credStoreDir(constants.ToolClaude, "side")
				}
				if actual := fragmentEnvValue(t, dir, credentialEnvVar(constants.ToolClaude)); actual != wantCredential {
					t.Fatalf("effective credential directory = %q", actual)
				}
				gitConfig := app.Paths.CompanionConfigFile("side", constants.CompanionGit)
				if exported := fragmentEnvValue(t, dir, "GIT_CONFIG_GLOBAL"); exported != gitConfig {
					t.Fatalf("companion export = %q, want %q", exported, gitConfig)
				}
				if actual := readFile(t, gitConfig); !strings.Contains(actual, "email = you@example.com") ||
					!strings.Contains(actual, "name = Side") {
					t.Fatal("target companion config was not generated")
				}
				if tc.name == "harvest keeps newer target payload" {
					be, err := app.secretBackend()
					if err != nil {
						t.Fatal(err)
					}
					_, data, _, err := app.snapshotCredential(ctx, be, constants.ToolClaude, "side", credentialArtifactName(constants.ToolClaude))
					if err != nil || !strings.Contains(string(data), newerToken) ||
						!strings.Contains(readFile(t, dirCredFile(app, constants.ToolClaude, "side", targetHome)), newerToken) {
						t.Fatal("guarded re-bind failed to preserve the newer target credential")
					}
				}
				beforeReplay := pinPreviewTree(t, app.Env.Home, parent)
				replayCode, replay := captureStdout(t, func() int {
					return root([]string{"pin", "--json", "--expect-plan", digest, "claude", "side"}, testNewManagedLoginApp)
				})
				mustExit(t, constants.ExitUnsafeRefused, replayCode, replay)
				if !maps.Equal(beforeReplay, pinPreviewTree(t, app.Env.Home, parent)) {
					t.Fatal("replay changed fixture")
				}
				t.Logf("exit=0 observed binding=%+v, replay refused without writes", report.Binding)
			}
		})
	}
}
