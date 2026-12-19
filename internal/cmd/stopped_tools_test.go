package cmd

// A tool that is unsupported as a whole (opencode while its switching is stopped,
// cursor off macOS) is dropped from profile-wide operations with a warning and
// refused with exit 5 when named, and neither path touches its files.

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// stoppedFixture is one refused tool: where its live files are and what an
// operation that wrongly wrote them would have changed.
type stoppedFixture struct {
	tool    string
	path    string // a live file of the tool, seeded with content
	content string
	record  backup.ArtifactRecord // a backup record that restoring would write
}

func stoppedFixtures(home string) []stoppedFixture {
	opencodeAuth := filepath.Join(home, ".local", "share", "opencode", "auth.json")
	cursorAuth := filepath.Join(home, ".config", "cursor", "auth.json")
	return []stoppedFixture{
		{
			tool: constants.ToolOpencode, path: opencodeAuth,
			content: `{"openai":{"type":"oauth","refresh":"r-live","access":"a-live"}}`,
			record: backup.ArtifactRecord{
				Tool: constants.ToolOpencode, Name: "openai_auth",
				Kind: constants.KindJSONPointer, Target: opencodeAuth, Pointer: "/openai",
			},
		},
		{
			// cursor off macOS: the app's GOOS is linux.
			tool: constants.ToolCursor, path: cursorAuth,
			content: `{"accessToken":"a-live"}`,
			record: backup.ArtifactRecord{
				Tool: constants.ToolCursor, Name: "access_token",
				Kind: constants.KindKeychain, Target: "cursor-access-token", KeychainAccount: "cursor-user",
			},
		},
	}
}

// stoppedApp captures agy as main and side (side live), seeds the
// refused tool's file, and defines profile main over both.
func stoppedApp(t *testing.T, fx func(home string) stoppedFixture) (*App, stoppedFixture, string) {
	t.Helper()
	app := testApp(t, nil)
	f := fx(app.Env.Home)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	agyCred := filepath.Join(app.Env.Home, ".gemini", "antigravity-cli", "credentials.enc")
	writeFile(t, agyCred, "opaque-main-blob")
	code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, constants.ToolAgy, "main") })
	mustExit(t, constants.ExitOK, code, out)
	writeFile(t, agyCred, "opaque-side-blob")
	code, out = captureStdout(t, func() int { return runCapture(ctx, app, opts, constants.ToolAgy, "side") })
	mustExit(t, constants.ExitOK, code, out)
	writeFile(t, f.path, f.content)
	app.Config.Profiles["main"] = config.Profile{Accounts: map[string]string{constants.ToolAgy: "main", f.tool: "main"}}
	app.Config.Profiles["only"] = config.Profile{Accounts: map[string]string{f.tool: "main"}}
	return app, f, agyCred
}

func TestStoppedToolIsDroppedFromProfilesAndRefusedWhenNamed(t *testing.T) {
	for _, idx := range []int{0, 1} {
		pick := func(home string) stoppedFixture { return stoppedFixtures(home)[idx] }
		name := stoppedFixtures("")[idx].tool
		ctx := context.Background()
		opts := commonOpts{Format: formatText}

		profileOps := []struct {
			op  string
			run func(app *App) int
		}{
			{"use profile", func(app *App) int { return runSwitch(ctx, app, opts, "all", "main") }},
			{"bare use", func(app *App) int { return runUseBare(ctx, app, opts, false, "main", false) }},
			{"use --auto", func(app *App) int { return runUseAuto(ctx, app, opts, "main", false) }},
			{"run -s profile", func(app *App) int {
				withInteractive(t, func(context.Context, []string, string, ...string) (int, error) { return 0, nil })
				return runRun(ctx, app, opts, runModeShared, "all", "main", []string{"true"})
			}},
		}
		for _, tc := range profileOps {
			t.Run(name+"/"+tc.op+" skips with a warning", func(t *testing.T) {
				app, f, agyCred := stoppedApp(t, pick)
				code, _, stderr := captureBoth(t, func() int { return tc.run(app) })
				if code != constants.ExitOK {
					t.Fatalf("exit %d, want 0 (warnings never change it): %s", code, stderr)
				}
				if n := strings.Count(stderr, "skipping "+f.tool); n != 1 {
					t.Fatalf("want exactly one skip warning for %s, got %d: %s", f.tool, n, stderr)
				}
				if !strings.Contains(stderr, "unsupported") {
					t.Fatalf("the warning must carry the refusal: %s", stderr)
				}
				if tc.op != "run -s profile" {
					if got := readFile(t, agyCred); got != "opaque-main-blob" {
						t.Fatalf("the rest of the profile must apply, agy holds %q", got)
					}
				}
				if got := readFile(t, f.path); got != f.content {
					t.Fatalf("%s's file changed: %s", f.tool, got)
				}
			})
			t.Run(name+"/"+tc.op+" with nothing left exits 5", func(t *testing.T) {
				app, f, _ := stoppedApp(t, pick)
				app.Config.Profiles["main"] = app.Config.Profiles["only"]
				code, _, stderr := captureBoth(t, func() int { return tc.run(app) })
				if code != constants.ExitUnsupported {
					t.Fatalf("exit %d, want 5: %s", code, stderr)
				}
				if got := readFile(t, f.path); got != f.content {
					t.Fatalf("%s's file changed: %s", f.tool, got)
				}
			})
		}

		explicitOps := []struct {
			op  string
			run func(app *App) int
		}{
			{"use tool", func(app *App) int { return runSwitch(ctx, app, opts, name, "main") }},
			{"use -i tool", func(app *App) int { return runUseIsolated(ctx, app, opts, name, "main") }},
			{"capture", func(app *App) int { return runCapture(ctx, app, opts, name, "main") }},
			{"run -s tool", func(app *App) int {
				withInteractive(t, func(context.Context, []string, string, ...string) (int, error) { return 0, nil })
				return runRun(ctx, app, opts, runModeShared, name, "main", []string{"true"})
			}},
		}
		for _, tc := range explicitOps {
			t.Run(name+"/"+tc.op+" exits 5", func(t *testing.T) {
				app, f, _ := stoppedApp(t, pick)
				code, _, stderr := captureBoth(t, func() int { return tc.run(app) })
				if code != constants.ExitUnsupported {
					t.Fatalf("exit %d, want 5: %s", code, stderr)
				}
				if got := readFile(t, f.path); got != f.content {
					t.Fatalf("%s's file changed: %s", f.tool, got)
				}
			})
		}

		t.Run(name+"/rollback skips the tool's records", func(t *testing.T) {
			app, f, agyCred := stoppedApp(t, pick)
			code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, constants.ToolAgy, "main") })
			mustExit(t, constants.ExitOK, code, out)
			metas, err := backup.List(app.Paths.BackupsDir())
			if err != nil || len(metas) == 0 {
				t.Fatalf("no backup to extend: %v", err)
			}
			meta := metas[0]
			meta.Tools = append(meta.Tools, f.tool)
			meta.Artifacts = append(meta.Artifacts, f.record)
			if err := backup.Save(app.Paths.BackupsDir(), meta); err != nil {
				t.Fatal(err)
			}
			code, _, stderr := captureBoth(t, func() int { return runRollback(ctx, app, opts, meta.ID) })
			if code != constants.ExitOK {
				t.Fatalf("exit %d, want 0: %s", code, stderr)
			}
			if !strings.Contains(stderr, "skipping "+f.tool) {
				t.Fatalf("rollback must warn about the skipped tool: %s", stderr)
			}
			if got := readFile(t, agyCred); got != "opaque-side-blob" {
				t.Fatalf("the rest of the backup must be restored, agy holds %q", got)
			}
			if got := readFile(t, f.path); got != f.content {
				t.Fatalf("%s's file changed: %s", f.tool, got)
			}
		})
	}
}
