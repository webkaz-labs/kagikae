package cmd

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
)

// Stock Claude Code 2.1.339 lets the env of the user settings file replace a
// non-empty CLAUDE_SECURESTORAGE_CONFIG_DIR from the process: an empty value
// moved the request to the ordinary global login and another value to that
// directory's login. A launch that keeps one account refuses both in its own
// home.
func TestClaudeIsolatedLaunchRefusesSecureStorageInUserSettings(t *testing.T) {
	for _, tc := range []struct {
		name     string
		file     string
		settings string
		want     int
	}{
		{"empty value", "settings.json", `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":""}}`, constants.ExitUnsafeRefused},
		{"other directory", "settings.json", `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"/fixture/private-sentinel"}}`, constants.ExitUnsafeRefused},
		{"permissions only", "settings.json", `{"permissions":{"deny":["Edit(//repo/.git/**)"]}}`, constants.ExitOK},
		{"settings local", "settings.local.json", `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":""}}`, constants.ExitOK},
	} {
		t.Run("isolated/"+tc.name, func(t *testing.T) {
			app := applyTestApp(t, nil)
			ctx := context.Background()
			home := app.Paths.GlobalIsolatedHomeDir("claude", "main")
			writeFile(t, filepath.Join(home, tc.file), tc.settings)
			credential := filepath.Join(app.Paths.CredStoreDir("claude", "main"), ".credentials.json")
			be := testBackend(t, app)
			snapshot := snapshotPayload(t, app, be, "claude", "main")
			metadata := readFile(t, filepath.Join(app.Paths.AccountDir("claude", "main"), "account.toml"))
			started := false
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				started = true
				return constants.ExitOK, nil
			})
			code, out := captureStdout(t, func() int {
				return runRun(ctx, app, commonOpts{Format: formatJSON}, runModeIsolated, "claude", "main", []string{"claude"})
			})
			mustExit(t, tc.want, code, out)
			if started != (tc.want == constants.ExitOK) {
				t.Fatalf("child started = %v for exit %d", started, code)
			}
			if tc.want == constants.ExitOK {
				return
			}
			// Refused before preparation: neither copy of the login nor the
			// account record changed, and the output names neither the value
			// nor the private path.
			if _, err := os.Lstat(credential); !os.IsNotExist(err) {
				t.Fatalf("refused launch prepared the account store: %v", err)
			}
			if snapshotPayload(t, app, be, "claude", "main") != snapshot ||
				readFile(t, filepath.Join(app.Paths.AccountDir("claude", "main"), "account.toml")) != metadata {
				t.Fatal("refused launch changed the saved login or account metadata")
			}
			if strings.Contains(out, "private-sentinel") || strings.Contains(out, home) {
				t.Fatalf("refusal exposed the setting or path: %s", out)
			}
		})
	}
}

// A shared-config launch, whose home takes the real user settings, gets a
// copy without the entry when the real file names a credential directory, and
// names its own credential directory in --settings, which wins over the user
// settings (docs/ADAPTERS.md § User settings reference).
func TestClaudeSharedConfigLaunchCopiesUserSettings(t *testing.T) {
	for _, tc := range []struct {
		name     string
		file     string
		settings string
		named    bool
	}{
		{"empty value", "settings.json", `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":""}}`, true},
		{"other directory", "settings.json", `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"/fixture/private-sentinel"}}`, true},
		{"permissions only", "settings.json", `{"permissions":{"deny":["Edit(//repo/.git/**)"]}}`, false},
		{"settings local", "settings.local.json", `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":""}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			ctx := context.Background()
			opts := commonOpts{Format: formatJSON}
			seedClaude(t, app, sideToken, "side")
			mustExit(t, constants.ExitOK, runCapture(ctx, app, opts, "claude", "side"), "")
			seedClaude(t, app, mainToken, "main")
			writeFile(t, filepath.Join(app.Env.Home, ".claude", tc.file), tc.settings)
			var argv []string
			withInteractive(t, func(_ context.Context, _ []string, name string, args ...string) (int, error) {
				argv = append([]string{name}, args...)
				return constants.ExitOK, nil
			})
			code, out := captureStdout(t, func() int { return runRun(ctx, app, opts, runModeDefault, "claude", "side", nil) })
			mustExit(t, constants.ExitOK, code, out)
			want := []string{"claude"}
			if tc.named {
				want = append(want, "--settings", `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"`+app.Paths.CredStoreDir("claude", "side")+`"}}`)
			}
			if !slices.Equal(argv, want) {
				t.Fatalf("child = %q, want %q", argv, want)
			}
			copied := filepath.Join(app.Paths.ClaudeSharedRunDir("side"), "settings.json")
			if info, err := os.Lstat(copied); err != nil || (tc.named && info.Mode()&os.ModeSymlink != 0) {
				t.Fatalf("shared-config settings = %v, %v; want a copy when the real file names the directory", info, err)
			}
			if tc.named && strings.Contains(readFile(t, copied), "SECURESTORAGE") {
				t.Fatal("the shared-config copy kept the credential directory entry")
			}
		})
	}
}

// A shared-config home prepared before the reference can link the real
// settings under another spelling of the home (an unresolved link in its path,
// such as macOS /var). The reference write still turns that link into a copy,
// so a session started before it stays on its own directory, and a link left
// pointing at a deleted real file does not stop the write. The other spelling
// is a link the test makes, so the rows hold on every OS.
func TestUserSettingsRefReachesASharedConfigLinkUnderAnotherSpelling(t *testing.T) {
	for _, tc := range []struct {
		name       string
		deleteReal bool
		want       string
	}{
		{"real file present", false, "opus"},
		{"real file deleted", true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			ctx := context.Background()
			opts := commonOpts{Format: formatJSON}
			seedClaude(t, app, sideToken, "side")
			mustExit(t, constants.ExitOK, runCapture(ctx, app, opts, "claude", "side"), "")
			real := filepath.Join(app.Env.Home, ".claude", "settings.json")
			writeFile(t, real, `{"model":"opus"}`)
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) { return constants.ExitOK, nil })
			code, out := captureStdout(t, func() int { return runRun(ctx, app, opts, runModeDefault, "claude", "side", nil) })
			mustExit(t, constants.ExitOK, code, out)
			dest := filepath.Join(app.Paths.ClaudeSharedRunDir("side"), "settings.json")
			if info, err := os.Lstat(dest); err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("prepared settings = %v, %v; want a link before the reference", info, err)
			}
			alias := filepath.Join(t.TempDir(), "alias")
			if err := os.Symlink(filepath.Dir(real), alias); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(dest); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(alias, "settings.json"), dest); err != nil {
				t.Fatal(err)
			}
			if tc.deleteReal {
				if err := os.Remove(real); err != nil {
					t.Fatal(err)
				}
			}
			dir := seedClaudeGeneration(t, app, "side", "side", managedSourceFirst, true)
			if err := app.writeClaudeUserSettingsRef("side", dir); err != nil {
				t.Fatal(err)
			}
			if info, err := os.Lstat(dest); err != nil || info.Mode()&os.ModeSymlink != 0 {
				t.Fatalf("settings = %v, %v; want a copy after the reference", info, err)
			}
			if got := readFile(t, dest); strings.Contains(got, "SECURESTORAGE") || !strings.Contains(got, tc.want) {
				t.Fatalf("copy = %s", got)
			}
		})
	}
}

// --relink-shared-config backs up a private override of the user settings and
// renders kae's copy in its place while the real file names a credential
// directory, rather than a link that would carry the entry.
func TestRelinkSharedConfigRendersTheUserSettingsCopy(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatJSON}
	seedClaude(t, app, sideToken, "side")
	mustExit(t, constants.ExitOK, runCapture(ctx, app, opts, "claude", "side"), "")
	writeFile(t, filepath.Join(app.Env.Home, ".claude", "settings.json"), `{"model":"opus","env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"/fixture/ref"}}`)
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) { return constants.ExitOK, nil })
	code, out := captureStdout(t, func() int { return runRun(ctx, app, opts, runModeDefault, "claude", "side", nil) })
	mustExit(t, constants.ExitOK, code, out)
	dest := filepath.Join(app.Paths.ClaudeSharedRunDir("side"), "settings.json")
	writeFile(t, dest, `{"own":true}`)
	code, out = captureStdout(t, func() int {
		return app.runClaudeSharedConfig(ctx, opts, runTarget{Tool: "claude", Account: "side"}, []string{"claude"}, true)
	})
	mustExit(t, constants.ExitOK, code, out)
	place, err := inspectClaudeSettingsPlace(dest)
	if err != nil || place.kind != claudeSettingsKaeCopy {
		t.Fatalf("settings = %+v, %v; want kae's copy", place, err)
	}
	if got := string(place.content); strings.Contains(got, "SECURESTORAGE") || !strings.Contains(got, "opus") {
		t.Fatalf("copy = %s", got)
	}
}

// A launch that shares the prepared home renders kae's copy of the user
// settings again when the real file changed, under the reference writer's lock
// and without the exclusive lease: an edit reaches the running account's next
// launch, a copy whose digest file went missing is kae's again, a setting
// Claude wrote to the copy stays as a private override, a busy lock leaves the
// copy as it is, and a real file without the entry turns the copy back into the
// link instead of refusing the launch.
func TestSharedLaunchRefreshesUserSettingsCopy(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatJSON}
	seedClaude(t, app, sideToken, "side")
	mustExit(t, constants.ExitOK, runCapture(ctx, app, opts, "claude", "side"), "")
	real := filepath.Join(app.Env.Home, ".claude", "settings.json")
	named := func(model string) string {
		return `{"model":"` + model + `","env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"/fixture/ref"}}`
	}
	writeFile(t, real, named("opus"))
	dest := filepath.Join(app.Paths.ClaudeSharedRunDir("side"), "settings.json")
	leftover := dest + claudeSettingsLinkTempInfix + "fixture"
	run := func() {
		t.Helper()
		code, out := captureStdout(t, func() int { return runRun(ctx, app, opts, runModeDefault, "claude", "side", nil) })
		mustExit(t, constants.ExitOK, code, out)
	}
	copyHolds := func(model string) {
		t.Helper()
		place, err := inspectClaudeSettingsPlace(dest)
		if err != nil || place.kind != claudeSettingsKaeCopy || !strings.Contains(string(place.content), model) ||
			strings.Contains(string(place.content), "SECURESTORAGE") {
			t.Fatalf("settings = %+v (%s), %v; want kae's copy with %s", place, place.content, err, model)
		}
	}
	starts := 0
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		starts++
		if starts > 1 {
			return constants.ExitOK, nil
		}
		copyHolds("opus")
		// A temporary link a stopped rendering left behind is removed by a
		// preparation and does not make a check refuse.
		if _, err := os.Lstat(leftover); !os.IsNotExist(err) {
			t.Fatalf("left-behind temporary link kept by the preparation: %v", err)
		}
		// Only the rendering's own temporary name is passed over: another
		// stray link still makes a launch that does not prepare refuse.
		for _, name := range []string{"settings.json.bak", "other.kae-link-x"} {
			stray := filepath.Join(filepath.Dir(dest), name)
			if err := os.Symlink(real, stray); err != nil {
				t.Fatal(err)
			}
			code, out := captureStdout(t, func() int { return runRun(ctx, app, opts, runModeDefault, "claude", "side", nil) })
			mustExit(t, constants.ExitLockBusy, code, out)
			if err := os.Remove(stray); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(real, leftover); err != nil {
			t.Fatal(err)
		}
		writeFile(t, real, named("sonnet"))
		run()
		copyHolds("sonnet")

		if err := os.Remove(dest + claudeSettingsCopyMarkSuffix); err != nil {
			t.Fatal(err)
		}
		run()
		copyHolds("sonnet")

		held, err := lock.Acquire(app.Paths.LocksDir(), lockNameClaudeUserSettings)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, real, named("haiku"))
		run()
		held.Close()
		copyHolds("sonnet")

		writeFile(t, real, `{"model":"opus"}`)
		run()
		resolved, err := filepath.EvalSymlinks(real)
		if err != nil {
			t.Fatal(err)
		}
		if target, err := os.Readlink(dest); err != nil || target != resolved {
			t.Fatalf("settings link = %q, %v; want the real file", target, err)
		}

		writeFile(t, real, named("opus"))
		run()
		copyHolds("opus")
		writeFile(t, dest, `{"model":"own"}`)
		writeFile(t, real, named("sonnet"))
		run()
		if got := readFile(t, dest); got != `{"model":"own"}` {
			t.Fatalf("private override = %s, want it kept", got)
		}
		return constants.ExitOK, nil
	})
	if err := os.MkdirAll(filepath.Dir(leftover), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, leftover); err != nil {
		t.Fatal(err)
	}
	run()
	if starts != 7 {
		t.Fatalf("started %d children, want 7", starts)
	}
}

// The launch's rendering leaves alone a link to another file, which only a
// preparation re-aims, and kae's copy while the real file has no entry and is
// gone, since a link back needs the real file.
func TestRefreshClaudeSettingsCopyLeavesOtherPlaces(t *testing.T) {
	app := testApp(t, nil)
	dir := t.TempDir()
	source := filepath.Join(dir, "real", "settings.json")
	writeFile(t, source, `{"model":"opus","env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"/fixture/ref"}}`)
	elsewhere := filepath.Join(dir, "other.json")
	writeFile(t, elsewhere, `{}`)
	linked := filepath.Join(dir, "linked", "settings.json")
	if err := os.MkdirAll(filepath.Dir(linked), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, linked); err != nil {
		t.Fatal(err)
	}
	if err := app.refreshClaudeSettingsCopy(source, linked); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(linked); err != nil || target != elsewhere {
		t.Fatalf("link = %q, %v; want it left on the other file", target, err)
	}

	copied := filepath.Join(dir, "copied", "settings.json")
	if err := os.MkdirAll(filepath.Dir(copied), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeClaudeSettingsCopy(copied, []byte(`{"model":"opus"}`), func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	if err := app.refreshClaudeSettingsCopy(source, copied); err != nil {
		t.Fatal(err)
	}
	if place, err := inspectClaudeSettingsPlace(copied); err != nil || place.kind != claudeSettingsKaeCopy {
		t.Fatalf("settings = %+v, %v; want kae's copy kept", place, err)
	}
}

// A setting a running Claude writes to kae's copy after kae inspected it, right
// before the replace or the link back, stays: the rendering checks the item again.
func TestClaudeSettingsRenderingKeepsAWriteBeforeTheReplace(t *testing.T) {
	for _, tc := range []struct {
		name     string
		stripped string
		want     bool
	}{
		{name: "rendered again", stripped: `{"model":"sonnet"}`, want: true},
		{name: "linked back", stripped: "", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			source := filepath.Join(dir, "real.json")
			writeFile(t, source, `{"model":"sonnet"}`)
			dest := filepath.Join(dir, "settings.json")
			if err := writeClaudeSettingsCopy(dest, []byte(`{"model":"opus"}`), func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			previous := claudeSettingsBeforeReplace
			t.Cleanup(func() { claudeSettingsBeforeReplace = previous })
			claudeSettingsBeforeReplace = func(path string) {
				if path != dest {
					t.Fatalf("checked %s", path)
				}
				writeFile(t, dest, `{"model":"opus","claude":true}`)
			}
			linked, err := placeClaudeSettingsFrom(source, dest, []byte(tc.stripped), tc.want)
			if err != nil || linked {
				t.Fatalf("place = %t, %v", linked, err)
			}
			if got := readFile(t, dest); got != `{"model":"opus","claude":true}` {
				t.Fatalf("settings = %s, want Claude's write kept", got)
			}
			if info, err := os.Lstat(dest); err != nil || !info.Mode().IsRegular() {
				t.Fatalf("settings item = %v, %v", info, err)
			}
		})
	}
}
