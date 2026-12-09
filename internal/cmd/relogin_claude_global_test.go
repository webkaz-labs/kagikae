package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// Overview starts the ordinary global Claude login only from a reviewed
// preview. The review covers the registration, the global selection and the
// mapped Chrome profile; the apply route stays off by default.
func TestNamedGlobalClaudeReloginReviewsTheOrdinaryTarget(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Chrome directory observation and the Overview route are macOS only")
	}
	const browser = "\n[browser.profiles.work]\ndirectory = \"Profile 2\"\n[browser.accounts.claude]\nmain = \"work\"\n"
	setup := func(t *testing.T) *App {
		t.Helper()
		app := overlayTestApp(t)
		isolateProcessEnv(t, app)
		writeConfigFile(t, app, namedClaudeReloginConfig+browser)
		captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
		chdirTemp(t)
		for _, profile := range []string{"Profile 2", "Profile 3"} {
			if err := os.MkdirAll(filepath.Join(app.Env.Home, reloginChromeDataRoot, profile), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		credFile := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
		writeFile(t, credFile, strings.Replace(readFile(t, credFile), `"claudeAiOauth":{`, `"claudeAiOauth":{"scopes":["user:inference"],`, 1))
		return app
	}
	preview := func(t *testing.T) reloginPreview {
		t.Helper()
		code, out, stderr := captureBoth(t, func() int {
			return CmdRelogin(t.Context(), []string{"claude", "main", "--scope", constants.ReloginScopeGlobal, "--dry-run", "--json"})
		})
		mustExit(t, constants.ExitOK, code, out+stderr)
		var report reloginPreview
		if stderr != "" || json.Unmarshal([]byte(out), &report) != nil {
			t.Fatalf("preview: %s%s", out, stderr)
		}
		return report
	}
	enable := func(t *testing.T) {
		original := globalClaudeApplyEnabled
		globalClaudeApplyEnabled = true
		t.Cleanup(func() { globalClaudeApplyEnabled = original })
	}
	t.Run("preview", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			enabled bool
			change  func(*testing.T, *App)
			apply   bool
		}{
			{name: "apply route disabled"},
			{name: "verified target", enabled: true, apply: true},
			{name: "recorded isolation", enabled: true, change: func(t *testing.T, app *App) {
				if _, err := app.mutateState(func(s *state.State) { s.Synced = map[string]string{constants.ToolClaude: "main"} }); err != nil {
					t.Fatal(err)
				}
			}},
			{name: "storage override", enabled: true, change: func(t *testing.T, _ *App) {
				t.Setenv("CLAUDE_SECURESTORAGE_CONFIG_DIR", t.TempDir())
			}},
			{name: "settings redirect the global store", enabled: true, change: func(t *testing.T, app *App) {
				writeFile(t, filepath.Join(app.Env.Home, ".claude", "settings.json"), `{"env":{"CLAUDE_CONFIG_DIR":"/tmp/other-store"}}`)
			}},
			{name: "profile directory missing", enabled: true, change: func(t *testing.T, app *App) {
				if err := os.Remove(filepath.Join(app.Env.Home, reloginChromeDataRoot, "Profile 2")); err != nil {
					t.Fatal(err)
				}
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				app := setup(t)
				if tc.enabled {
					enable(t)
				}
				if tc.change != nil {
					tc.change(t, app)
				}
				report := preview(t)
				if report.Scope != constants.ReloginScopeGlobal || report.ApplySupported != tc.apply {
					t.Fatalf("preview = %+v, want apply_supported %v", report, tc.apply)
				}
				if tc.apply && len(report.ChromeReviewID) != 64 {
					t.Fatal("an applicable preview did not return a Chrome review identifier")
				}
			})
		}
	})
	t.Run("apply", func(t *testing.T) {
		for _, change := range []string{"", "mapping", "registration"} {
			t.Run("change="+change, func(t *testing.T) {
				app := setup(t)
				enable(t)
				reviewed := preview(t)
				if !reviewed.ApplySupported {
					t.Fatalf("fixture preview is not applicable: %+v", reviewed)
				}
				t.Setenv(reviewedChromeProfileEnv, reviewed.ChromeReviewID)
				switch change {
				case "mapping":
					writeConfigFile(t, app, namedClaudeReloginConfig+strings.Replace(browser, "Profile 2", "Profile 3", 1))
				case "registration":
					dir := app.Paths.AccountDir(constants.ToolClaude, "main")
					capture, _, err := account.Load(dir)
					if err != nil {
						t.Fatal(err)
					}
					capture.CapturedAt = capture.CapturedAt.Add(time.Second)
					if err := account.Save(dir, capture); err != nil {
						t.Fatal(err)
					}
				}
				seen := []string{}
				withInteractive(t, claudeLoginAs(t, app, reloggedToken, "main-uuid", &seen))
				ctx, stages := recordChromeApproval(t.Context())
				code, out, stderr := captureBoth(t, func() int {
					return CmdRelogin(ctx, []string{"claude", "main", "--scope", constants.ReloginScopeGlobal, "--json"})
				})
				if change != "" {
					mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
					if len(seen) != 0 || !strings.Contains(out, `"reason": "browser_profile_changed"`) || len(*stages) != 0 {
						t.Fatalf("a changed review reached the official login: %v %s%s", seen, out, stderr)
					}
					if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"); !strings.Contains(got, mainToken) {
						t.Fatal("a refused review changed the registered login")
					}
					return
				}
				mustExit(t, constants.ExitOK, code, out+stderr)
				assertGlobalClaudeReloginJSON(t, out, true)
				if !slices.Contains(seen, "BROWSER="+mustExecutable(t)) {
					t.Fatalf("the official login did not receive the mapped Chrome opener: %v", seen)
				}
				if want := []operationStage{chromeApprovalPending, chromeApprovalFinished}; !slices.Equal(*stages, want) {
					t.Fatalf("progress = %v, want %v", *stages, want)
				}
				if strings.Contains(out+stderr, reloggedToken) || strings.Contains(out+stderr, reviewed.ChromeReviewID) {
					t.Fatal("a credential or review identifier reached the output")
				}
			})
		}
	})
}

func mustExecutable(t *testing.T) string {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return executable
}
