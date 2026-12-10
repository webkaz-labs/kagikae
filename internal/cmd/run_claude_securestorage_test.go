package cmd

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// Stock Claude Code 2.1.339 lets the env of the user settings file replace a
// non-empty CLAUDE_SECURESTORAGE_CONFIG_DIR from the process: an empty value
// moved the request to the ordinary global login and another value to that
// directory's login. A launch that keeps one account refuses both.
func TestClaudeFixedLaunchRefusesSecureStorageInUserSettings(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings string
		want     int
	}{
		{"empty value", `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":""}}`, constants.ExitUnsafeRefused},
		{"other directory", `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"/fixture/other"}}`, constants.ExitUnsafeRefused},
		{"permissions only", `{"permissions":{"deny":["Edit(//repo/.git/**)"]}}`, constants.ExitOK},
	} {
		t.Run("isolated/"+tc.name, func(t *testing.T) {
			app := applyTestApp(t, nil)
			ctx := context.Background()
			writeFile(t, filepath.Join(app.Paths.GlobalIsolatedHomeDir("claude", "main"), "settings.json"), tc.settings)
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
		})
		t.Run("shared-config/"+tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			ctx := context.Background()
			opts := commonOpts{Format: formatJSON}
			seedClaude(t, app, sideToken, "side")
			mustExit(t, constants.ExitOK, runCapture(ctx, app, opts, "claude", "side"), "")
			seedClaude(t, app, mainToken, "main")
			writeFile(t, filepath.Join(app.Env.Home, ".claude", "settings.json"), tc.settings)
			started := false
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				started = true
				return constants.ExitOK, nil
			})
			code, out := captureStdout(t, func() int { return runRun(ctx, app, opts, runModeDefault, "claude", "side", nil) })
			mustExit(t, tc.want, code, out)
			if started != (tc.want == constants.ExitOK) {
				t.Fatalf("child started = %v for exit %d", started, code)
			}
		})
	}
}
