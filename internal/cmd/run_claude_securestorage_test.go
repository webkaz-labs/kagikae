package cmd

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// Stock Claude Code 2.1.339 lets the env of the user settings file replace a
// non-empty CLAUDE_SECURESTORAGE_CONFIG_DIR from the process: an empty value
// moved the request to the ordinary global login and another value to that
// directory's login. A launch that keeps one account refuses both in its own
// home. A shared-config launch, whose home takes the real user settings,
// instead gets a copy without the entry and names its credential directory in
// --settings, which wins over the user settings (docs/ADAPTERS.md § User
// settings reference).
func TestClaudeFixedLaunchRefusesSecureStorageInUserSettings(t *testing.T) {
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
		t.Run("shared-config/"+tc.name, func(t *testing.T) {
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
			named := tc.file == "settings.json" && strings.Contains(tc.settings, "SECURESTORAGE")
			want := []string{"claude"}
			if named {
				want = append(want, "--settings", `{"env":{"CLAUDE_SECURESTORAGE_CONFIG_DIR":"`+app.Paths.CredStoreDir("claude", "side")+`"}}`)
			}
			if !slices.Equal(argv, want) {
				t.Fatalf("child = %q, want %q", argv, want)
			}
			copied := filepath.Join(app.Paths.ClaudeSharedRunDir("side"), "settings.json")
			if info, err := os.Lstat(copied); err != nil || (named && info.Mode()&os.ModeSymlink != 0) {
				t.Fatalf("shared-config settings = %v, %v; want a copy when the real file names the directory", info, err)
			}
			if named && strings.Contains(readFile(t, copied), "SECURESTORAGE") {
				t.Fatal("the shared-config copy kept the credential directory entry")
			}
		})
	}
}
