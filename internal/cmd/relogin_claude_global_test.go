package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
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
				reads := stubOrdinaryClaudeReadback(t, "fixture-owner", dated(24*time.Hour), dated(27*24*time.Hour))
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
					if len(seen) != 0 || !strings.Contains(out, `"reason": "browser_profile_changed"`) || len(*stages) != 0 || *reads != 0 {
						t.Fatalf("a changed review reached the official login: %v %s%s", seen, out, stderr)
					}
					if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"); !strings.Contains(got, mainToken) {
						t.Fatal("a refused review changed the registered login")
					}
					return
				}
				mustExit(t, constants.ExitOK, code, out+stderr)
				assertGlobalClaudeReloginJSON(t, out, constants.ReloginDeadlineExtended)
				if !slices.Contains(seen, "BROWSER="+mustExecutable(t)) {
					t.Fatalf("the official login did not receive the mapped Chrome opener: %v", seen)
				}
				// Kae cannot observe the opener that Claude starts, so it reports no
				// approval wait.
				if len(*stages) != 0 {
					t.Fatalf("progress = %v, want none", *stages)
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

func dated(after time.Duration) claude.LoginDeadline {
	return claude.LoginDeadline{Reported: true, Latest: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(after)}
}

// stubOrdinaryClaudeReadback replaces the official status read, the ordinary
// route check and the Keychain item revision. Each status read returns the next
// deadline. An empty owner leaves the route unverified.
func stubOrdinaryClaudeReadback(t *testing.T, owner string, deadlines ...claude.LoginDeadline) *int {
	t.Helper()
	status, route, revision := readOrdinaryClaudeStatusDeadline, verifyOrdinaryClaudeReadbackRoute, probeClaudeOrdinaryRevision
	t.Cleanup(func() {
		readOrdinaryClaudeStatusDeadline, verifyOrdinaryClaudeReadbackRoute, probeClaudeOrdinaryRevision = status, route, revision
	})
	reads := new(int)
	readOrdinaryClaudeStatusDeadline = func(*App, context.Context) (claude.LoginDeadline, error) {
		*reads++
		if *reads > len(deadlines) {
			return claude.LoginDeadline{}, errors.New("unexpected status read")
		}
		return deadlines[*reads-1], nil
	}
	verifyOrdinaryClaudeReadbackRoute = func(*App, context.Context, account.Account) string { return owner }
	probeClaudeOrdinaryRevision = func(_ *App, _ context.Context, _, _, got string, ordinary, observe bool) (claudeDeadlineRevisionResponse, error) {
		if got != owner || !ordinary || observe {
			t.Fatal("the readback probed a different route")
		}
		return claudeDeadlineRevisionResponse{LoginItemRevision: keychain.LoginItemRevision{Identity: [32]byte{1}}}, nil
	}
	return reads
}

// Only two verified, dated reads with a later deadline count as an extension.
// A dated read without the ordinary route's evidence stays a display estimate.
func TestOrdinaryClaudeReadbackSeparatesExtensionFromEstimates(t *testing.T) {
	verified := func(d claude.LoginDeadline) ordinaryClaudeDeadlineRead {
		return ordinaryClaudeDeadlineRead{deadline: d, read: true, verified: true}
	}
	estimate := func(d claude.LoginDeadline) ordinaryClaudeDeadlineRead {
		return ordinaryClaudeDeadlineRead{deadline: d, read: true}
	}
	for _, tc := range []struct {
		name          string
		before, after ordinaryClaudeDeadlineRead
		want          string
		dated         bool
	}{
		{"later verified deadline", verified(dated(time.Hour)), verified(dated(27 * 24 * time.Hour)), constants.ReloginDeadlineExtended, true},
		{"same verified deadline", verified(dated(time.Hour)), verified(dated(time.Hour)), constants.ReloginDeadlineNotExtended, true},
		{"earlier verified deadline", verified(dated(2 * time.Hour)), verified(dated(time.Hour)), constants.ReloginDeadlineNotExtended, true},
		{"coexisting stores leave the route unverified", verified(dated(time.Hour)), estimate(dated(27 * 24 * time.Hour)), constants.ReloginDeadlineUnverified, true},
		{"no verified deadline before login", estimate(dated(time.Hour)), verified(dated(27 * 24 * time.Hour)), constants.ReloginDeadlineUnknown, true},
		{"explicit null after login", verified(dated(time.Hour)), verified(claude.LoginDeadline{Reported: true}), constants.ReloginDeadlineUnknown, false},
		{"field absent after login", verified(dated(time.Hour)), verified(claude.LoginDeadline{}), constants.ReloginDeadlineUnknown, false},
		{"status unavailable after login", verified(dated(time.Hour)), ordinaryClaudeDeadlineRead{}, constants.ReloginDeadlineUnknown, false},
	} {
		got, expires := ordinaryClaudeReadback(tc.before, tc.after)
		if got != tc.want || expires.IsZero() == tc.dated {
			t.Errorf("%s: readback %q at %v, want %q dated %v", tc.name, got, expires, tc.want, tc.dated)
		}
	}
}

// The Keychain item must stay the same around the official status read before
// the date counts as the selected store's.
func TestOrdinaryClaudeDeadlineReadRequiresAStableItem(t *testing.T) {
	app := testApp(t, nil)
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	for _, changed := range []bool{false, true} {
		stubOrdinaryClaudeReadback(t, "fixture-owner", dated(time.Hour))
		probes := 0
		probeClaudeOrdinaryRevision = func(*App, context.Context, string, string, string, bool, bool) (claudeDeadlineRevisionResponse, error) {
			probes++
			identity := byte(1)
			if changed && probes == 2 {
				identity = 2
			}
			return claudeDeadlineRevisionResponse{LoginItemRevision: keychain.LoginItemRevision{Identity: [32]byte{identity}}}, nil
		}
		read := app.readOrdinaryClaudeDeadline(t.Context(), "main")
		if !read.read || read.verified == changed || probes != 2 {
			t.Fatalf("changed item %v: read %+v after %d probes", changed, read, probes)
		}
	}
}
