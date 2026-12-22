package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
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
		// The preview checks the exact default Keychain item through this seam.
		stubOrdinaryClaudeReadback(t, "fixture-owner")
		return app
	}
	preview := func(t *testing.T) reloginPreview {
		t.Helper()
		code, out, stderr := captureBoth(t, func() int {
			return cmdRelogin(t.Context(), []string{"claude", "main", "--scope", constants.ReloginScopeGlobal, "--dry-run", "--json"}, testNewApp)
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
			{name: "Claude executable unavailable", enabled: true, change: func(*testing.T, *App) {
				resolveOrdinaryClaudeExecutable = func(*App, context.Context) (string, error) { return "", errors.New("no executable") }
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
	t.Run("opener", func(t *testing.T) {
		app := setup(t)
		enable(t)
		reviewed := preview(t)
		configPath, err := filepath.Abs(app.ConfigPath)
		if err != nil {
			t.Fatal(err)
		}
		env := map[string]string{reviewedChromeProfileEnv: reviewed.ChromeReviewID, claudeChromeReviewTargetEnv: "main\n" + configPath}
		getenv := func(key string) string { return env[key] }
		if !reviewedClaudeBrowserSelection(t.Context(), getenv, "Profile 2", testNewApp) {
			t.Fatal("the opener refused the reviewed profile")
		}
		if reviewedClaudeBrowserSelection(t.Context(), getenv, "Profile 3", testNewApp) {
			t.Fatal("the opener accepted a profile the review did not cover")
		}
		writeConfigFile(t, app, namedClaudeReloginConfig+strings.Replace(browser, "Profile 2", "Profile 3", 1))
		if reviewedClaudeBrowserSelection(t.Context(), getenv, "Profile 3", testNewApp) {
			t.Fatal("the opener accepted a mapping changed after the review")
		}
		// The reviewed child may open only the recognized approval page.
		t.Setenv(claudeChromeProfileEnv, "Profile 2\n"+mustExecutable(t))
		t.Setenv(claudeChromeReviewTargetEnv, env[claudeChromeReviewTargetEnv])
		if code, handled := claudeBrowserRequest(t.Context(), []string{"https://example.com/unrecognized"}, testNewApp); !handled || code != constants.ExitUnsupported {
			t.Fatalf("an unrecognized reviewed URL reached the default browser: %d %v", code, handled)
		}
		delete(env, reviewedChromeProfileEnv)
		if reviewedClaudeBrowserSelection(t.Context(), getenv, "Profile 2", testNewApp) {
			t.Fatal("the opener accepted a target without its review")
		}
	})
	t.Run("apply", func(t *testing.T) {
		const uuidOnly = `{"accountUuid":"main-uuid"}`
		const withoutOrganization = `{"accountUuid":"main-uuid","emailAddress":"main-uuid@example.com"}`
		for _, tc := range []struct {
			name     string
			owner    string
			after    claude.LoginDeadline
			changeAt int
			probeErr bool
			// loginIdentity replaces the account the official login reports;
			// "none" removes it. restored expects the previous login back live.
			loginIdentity string
			profile       string
			registration  string
			restored      bool
			// removeCredential makes the official login delete the live credential.
			removeCredential bool
			change           func(*testing.T, *App)
			during           func(*testing.T, *App)
			// beforeReview changes the fixture before the preview, whose review
			// identifier the apply then carries.
			beforeReview func(*testing.T, *App)
			reason       string
			deadline     string
		}{
			{name: "verified extension", owner: "fixture-owner", after: dated(27 * 24 * time.Hour), deadline: constants.ReloginDeadlineExtended},
			{name: "official status without a date", owner: "fixture-owner", after: claude.LoginDeadline{Reported: true}, deadline: constants.ReloginDeadlineUnknown},
			{name: "item changed around the read after login", owner: "fixture-owner", after: dated(27 * 24 * time.Hour), changeAt: 5, deadline: constants.ReloginDeadlineUnverified},
			{name: "exact Keychain item unavailable", owner: "fixture-owner", probeErr: true, reason: constants.ReloginReasonOrdinaryApplyPending},
			{name: "mapping changed before the command", owner: "fixture-owner", reason: constants.ReloginReasonBrowserProfileChanged, change: func(t *testing.T, app *App) {
				writeConfigFile(t, app, namedClaudeReloginConfig+strings.Replace(browser, "Profile 2", "Profile 3", 1))
			}},
			{name: "registration changed before the command", owner: "fixture-owner", reason: constants.ReloginReasonBrowserProfileChanged, change: func(t *testing.T, app *App) {
				dir := app.Paths.AccountDir(constants.ToolClaude, "main")
				capture, _, err := account.Load(dir)
				if err != nil {
					t.Fatal(err)
				}
				capture.CapturedAt = capture.CapturedAt.Add(time.Second)
				if err := account.Save(dir, capture); err != nil {
					t.Fatal(err)
				}
			}},
			{name: "mapping changed during the status read", owner: "fixture-owner", reason: constants.ReloginReasonBrowserProfileChanged, during: func(t *testing.T, app *App) {
				writeConfigFile(t, app, namedClaudeReloginConfig+strings.Replace(browser, "Profile 2", "Profile 3", 1))
			}},
			{name: "apply route disabled after the review", owner: "fixture-owner", reason: constants.ReloginReasonOrdinaryApplyPending, change: func(*testing.T, *App) {
				globalClaudeApplyEnabled = false
			}},
			{name: "profile directory removed after the review", owner: "fixture-owner", reason: constants.ReloginReasonBrowserProfileChanged, change: removeProfile2},
			{name: "review taken while the profile directory was missing", owner: "fixture-owner", reason: constants.ReloginReasonBrowserProfileUnavailable, beforeReview: removeProfile2},
			{name: "ordinary route unverified", reason: constants.ReloginReasonOrdinaryApplyPending},
			{name: "saved login lacks the inference scope", owner: "fixture-owner", reason: constants.ReloginReasonOrdinaryApplyPending, change: func(t *testing.T, app *App) {
				credFile := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
				writeFile(t, credFile, strings.Replace(readFile(t, credFile), `"scopes":["user:inference"],`, "", 1))
			}},
			{name: "Claude reported no account after login", owner: "fixture-owner", reason: constants.ReloginReasonOwnershipUnverified, loginIdentity: "none", restored: true},
			{name: "Claude reported another account after login", owner: "fixture-owner", reason: constants.ReloginReasonOwnershipMismatch, loginIdentity: "side-uuid", restored: true},
			{name: "login removed the credential and wrote no profile", owner: "fixture-owner", reason: constants.ReloginReasonOwnershipUnverified, loginIdentity: "none", removeCredential: true, restored: true},
			{name: "login removed the credential and wrote another account's profile", owner: "fixture-owner", reason: constants.ReloginReasonOwnershipMismatch, profile: `{"accountUuid":"side-uuid","emailAddress":"side-uuid@example.com","organizationUuid":"org-1"}`, removeCredential: true, restored: true},
			{name: "same email in another workspace while the saved profile payload is unavailable", owner: "fixture-owner", reason: constants.ReloginReasonOwnershipMismatch, loginIdentity: "same-email", restored: true, change: dropSavedClaudeProfile},
			{name: "matching digest from just a provider UUID is unverified", owner: "fixture-owner", reason: constants.ReloginReasonOwnershipUnverified, registration: uuidOnly, profile: uuidOnly, restored: true},
			{name: "verified deadline did not move", owner: "fixture-owner", after: dated(24 * time.Hour), deadline: constants.ReloginDeadlineNotExtended},
			{name: "matching account with no organization recorded", owner: "fixture-owner", registration: withoutOrganization, profile: withoutOrganization, after: dated(27 * 24 * time.Hour), deadline: constants.ReloginDeadlineExtended},
		} {
			t.Run(tc.name, func(t *testing.T) {
				app := setup(t)
				enable(t)
				if tc.registration != "" {
					updateSavedClaudeProfile(t, app, tc.registration)
				}
				if tc.beforeReview != nil {
					tc.beforeReview(t, app)
				}
				reviewed := preview(t)
				if reviewed.ApplySupported == (tc.beforeReview != nil) || len(reviewed.ChromeReviewID) != 64 {
					t.Fatalf("fixture preview: %+v", reviewed)
				}
				t.Setenv(reviewedChromeProfileEnv, reviewed.ChromeReviewID)
				stub := stubOrdinaryClaudeReadback(t, tc.owner, dated(24*time.Hour), tc.after)
				stub.changeAt = tc.changeAt
				if tc.probeErr {
					stub.probeErr = errors.New("item unavailable")
				}
				if tc.during != nil {
					stub.onRead = func() { tc.during(t, app) }
				}
				if tc.change != nil {
					tc.change(t, app)
				}
				seen := []string{}
				uuid := "main-uuid"
				if tc.loginIdentity != "" {
					uuid = tc.loginIdentity
				}
				login := claudeLoginAs(t, app, reloggedToken, uuid, &seen)
				profile := map[string]string{"none": "{}", "same-email": `{"oauthAccount":{"accountUuid":"main-uuid","emailAddress":"main-uuid@example.com","organizationUuid":"org-2"}}`}[tc.loginIdentity]
				if tc.profile != "" {
					profile = `{"oauthAccount":` + tc.profile + `}`
				}
				if profile != "" {
					login = func(ctx context.Context, extraEnv []string, name string, args ...string) (int, error) {
						seen = append(append([]string{name}, args...), extraEnv...)
						credFile := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
						if tc.removeCredential {
							if err := os.Remove(credFile); err != nil {
								t.Fatal(err)
							}
						} else {
							writeFile(t, credFile, claudeOAuthPayload(reloggedToken, app.Now().Add(8*time.Hour)))
						}
						claudeJSON(t, app, profile)
						return 0, nil
					}
				}
				// The first status read after the official login returns sees the
				// return stage already sent, not one deferred to the command's end.
				ctx, stages := recordOperationStages(t.Context())
				var atPostLoginRead []operationStage
				during := stub.onRead
				stub.onRead = func() {
					if len(seen) != 0 && atPostLoginRead == nil {
						atPostLoginRead = slices.Clone(*stages)
					}
					if during != nil {
						during()
					}
				}
				withInteractive(t, func(ctx context.Context, extraEnv []string, name string, args ...string) (int, error) {
					if !runner.InteractiveOutputWithheld(ctx) {
						t.Error("the official login output must not reach the JSON caller")
					}
					if !slices.Equal(*stages, []operationStage{ordinaryClaudeLoginDispatched}) {
						t.Errorf("progress at launch = %v, want only dispatched", *stages)
					}
					return login(ctx, extraEnv, name, args...)
				})
				code, out, stderr := captureBoth(t, func() int {
					return cmdRelogin(ctx, []string{"claude", "main", "--scope", constants.ReloginScopeGlobal, "--json"}, testNewApp)
				})
				// kae cannot observe the opener Claude starts, so no Chrome stage
				// appears; a launched attempt reports only dispatch and return.
				var want []operationStage
				if len(seen) != 0 {
					want = []operationStage{ordinaryClaudeLoginDispatched, ordinaryClaudeLoginReturned}
				}
				if !slices.Equal(*stages, want) {
					t.Fatalf("progress = %v, want %v", *stages, want)
				}
				if tc.deadline == constants.ReloginDeadlineExtended && atPostLoginRead == nil {
					t.Fatal("the extended row made no status read after the official login")
				}
				if atPostLoginRead != nil && !slices.Equal(atPostLoginRead, []operationStage{ordinaryClaudeLoginDispatched, ordinaryClaudeLoginReturned}) {
					t.Fatalf("progress at the post-login status read = %v, want dispatched and returned", atPostLoginRead)
				}
				if tc.reason != "" {
					mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
					if strings.Contains(out+stderr, "captured without one") {
						t.Fatal("a refused attempt claimed a capture")
					}
					if (len(seen) != 0) != tc.restored || !strings.Contains(out, `"reason": "`+tc.reason+`"`) {
						t.Fatalf("refusal: %v %s%s", seen, out, stderr)
					}
					if tc.restored && strings.Contains(readFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json")), reloggedToken) {
						t.Fatal("an unconfirmed login stayed live")
					}
					if tc.removeCredential && !strings.Contains(readFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json")), mainToken) {
						t.Fatal("the previous login was not restored after the credential was removed")
					}
					if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"); !strings.Contains(got, mainToken) {
						t.Fatal("a refused review changed the registered login")
					}
					return
				}
				mustExit(t, constants.ExitOK, code, out+stderr)
				var expiresAt time.Time
				if tc.deadline == constants.ReloginDeadlineExtended || tc.deadline == constants.ReloginDeadlineNotExtended {
					expiresAt = tc.after.Latest
				}
				assertGlobalClaudeReloginJSON(t, out, tc.deadline, expiresAt)
				configPath, _ := filepath.Abs(app.ConfigPath)
				// The resolver names a new path on every call, so one path across the
				// status reads and the launch shows a single resolution.
				if len(stub.resolved) != 1 || len(seen) == 0 || seen[0] != stub.resolved[0] ||
					slices.ContainsFunc(stub.statusBinaries, func(b string) bool { return b != stub.resolved[0] }) {
					t.Fatalf("resolved %v, status %v, launched %v", stub.resolved, stub.statusBinaries, seen)
				}
				for _, want := range []string{"BROWSER=" + mustExecutable(t), claudeChromeProfileEnv + "=Profile 2\n" + mustExecutable(t), claudeChromeReviewTargetEnv + "=main\n" + configPath} {
					if !slices.Contains(seen, want) {
						t.Fatalf("the official login did not receive %q: %v", want, seen)
					}
				}
				if strings.Contains(out+stderr, reloggedToken) || strings.Contains(out+stderr, reviewed.ChromeReviewID) {
					t.Fatal("a credential or review identifier reached the output")
				}
			})
		}
	})
	t.Run("capture keeps the profile it checked", func(t *testing.T) {
		app := setup(t)
		enable(t)
		t.Setenv(reviewedChromeProfileEnv, preview(t).ChromeReviewID)
		stubOrdinaryClaudeReadback(t, "fixture-owner", dated(24*time.Hour), dated(27*24*time.Hour))
		app = testNewApp(app.ConfigPath)
		const capturedProfile = `{"accountUuid":"main-uuid","emailAddress":"main-uuid@example.com","organizationUuid":"org-1","profileFetchedAt":123}`
		base := testBackend(t, app)
		store := &claudeReviewedCaptureBackend{Backend: base}
		app.backendForTest = store
		withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
			writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"), claudeOAuthPayload(reloggedToken, app.Now().Add(8*time.Hour)))
			claudeJSON(t, app, `{"oauthAccount":`+capturedProfile+`}`)
			// The existing-snapshot guard runs after the live values have been read.
			store.onProfileRead = func() {
				claudeJSON(t, app, `{"oauthAccount":`+claudeOAuthAccount("side-uuid", "you@example.com")+`}`)
			}
			return 0, nil
		})
		dir, err := cwdAbs()
		if err != nil {
			t.Fatal(err)
		}
		code, out, stderr := captureBoth(t, func() int {
			return runGlobalRelogin(t.Context(), app, commonOpts{Format: formatJSON}, dir, constants.ToolClaude, "main")
		})
		mustExit(t, constants.ExitOK, code, out+stderr)
		if store.onProfileRead != nil {
			t.Fatal("the fixture did not replace the live profile between the check and save")
		}
		got := snapshotArtifact(t, app, base, constants.ToolClaude, "main", claude.OAuthIdentityArtifact)
		metadata, _, err := account.Load(app.Paths.AccountDir(constants.ToolClaude, "main"))
		if err != nil || got != capturedProfile || metadata.Identity != "main-uuid@example.com" ||
			metadata.ClaudeIdentityDigest != claude.OAuthIdentityDigest([]byte(capturedProfile)) {
			t.Fatal("the account metadata and saved profile must come from the checked values")
		}
	})
	t.Run("failed official login", func(t *testing.T) {
		setup(t)
		enable(t)
		reviewed := preview(t)
		t.Setenv(reviewedChromeProfileEnv, reviewed.ChromeReviewID)
		stubOrdinaryClaudeReadback(t, "fixture-owner", dated(24*time.Hour))
		withInteractive(t, func(context.Context, []string, string, ...string) (int, error) { return 1, nil })
		ctx, stages := recordOperationStages(t.Context())
		code, out, stderr := captureBoth(t, func() int {
			return cmdRelogin(ctx, []string{"claude", "main", "--scope", constants.ReloginScopeGlobal, "--json"}, testNewApp)
		})
		mustExit(t, constants.ExitAuthUnchanged, code, out+stderr)
		if out != failedReviewedLoginWire {
			t.Fatalf("structured error:\n%s", out)
		}
		// A failed exit still returns for result checking.
		if want := []operationStage{ordinaryClaudeLoginDispatched, ordinaryClaudeLoginReturned}; !slices.Equal(*stages, want) {
			t.Fatalf("progress = %v, want %v", *stages, want)
		}
	})
	// A launch failure or a canceled caller sends no return stage, and an
	// unreviewed login sends none. writes names the account whose new login the
	// official command saves before the caller cancels. A canceled login is never
	// captured; the live store stays as it stands only when attribution passes,
	// since an open session may have refreshed it (docs/ADAPTERS.md § Claude login
	// maintenance and ordinary launches).
	cancelLogin := func(cancel context.CancelFunc) (int, error) {
		cancel()
		return 0, nil
	}
	for _, tc := range []struct {
		name     string
		reviewed bool
		writes   string
		launch   func(cancel context.CancelFunc) (int, error)
		want     []operationStage
	}{
		{"launch failed", true, "", func(context.CancelFunc) (int, error) { return -1, errors.New("fixture launch failure") }, []operationStage{ordinaryClaudeLoginDispatched}},
		{"caller canceled during the login", true, "", cancelLogin, []operationStage{ordinaryClaudeLoginDispatched}},
		{"caller canceled after the login saved the same account", true, "main-uuid", cancelLogin, []operationStage{ordinaryClaudeLoginDispatched}},
		{"caller canceled after the login saved another account", true, "side-uuid", cancelLogin, []operationStage{ordinaryClaudeLoginDispatched}},
		// What os/exec answers when the cancellation comes as the login ends by itself.
		{"caller canceled as the login that saved another account ended", true, "side-uuid", func(cancel context.CancelFunc) (int, error) {
			cancel()
			return 1, context.Canceled
		}, []operationStage{ordinaryClaudeLoginDispatched}},
		{"unreviewed login", false, "", func(context.CancelFunc) (int, error) { return 1, nil }, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := setup(t)
			enable(t)
			reviewed := preview(t)
			if tc.reviewed {
				t.Setenv(reviewedChromeProfileEnv, reviewed.ChromeReviewID)
			}
			stubOrdinaryClaudeReadback(t, "fixture-owner", dated(24*time.Hour))
			ctx, stages := recordOperationStages(t.Context())
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			launched := false
			credFile := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				launched = true
				if tc.writes != "" {
					writeFile(t, credFile, claudeOAuthPayload(reloggedToken, app.Now().Add(8*time.Hour)))
					claudeJSON(t, app, `{"oauthAccount":`+claudeOAuthAccount(tc.writes, tc.writes+"@example.com")+`}`)
				}
				return tc.launch(cancel)
			})
			code, out, stderr := captureBoth(t, func() int {
				return cmdRelogin(ctx, []string{"claude", "main", "--scope", constants.ReloginScopeGlobal, "--json"}, testNewApp)
			})
			if !launched || code == constants.ExitOK {
				t.Fatalf("launched %v, exit %d: %s%s", launched, code, out, stderr)
			}
			if !slices.Equal(*stages, tc.want) {
				t.Fatalf("progress = %v, want %v", *stages, tc.want)
			}
			if tc.writes != "" {
				kept := tc.writes == "main-uuid"
				// The matching login ends as an unfinished login; another account is
				// refused and restored.
				want := constants.ExitAuthUnchanged
				if !kept {
					want = constants.ExitUnsafeRefused
				}
				mustExit(t, want, code, out+stderr)
				live := readFile(t, credFile)
				newLogin, priorLogin := strings.Contains(live, reloggedToken), strings.Contains(live, mainToken)
				if newLogin != kept || priorLogin == kept {
					t.Fatalf("new login present %v, want %v; prior login present %v, want %v", newLogin, kept, priorLogin, !kept)
				}
				if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"); !strings.Contains(got, mainToken) {
					t.Fatal("a canceled login changed the registered login")
				}
				if strings.Contains(out+stderr, reloggedToken) || strings.Contains(out+stderr, "login_deadline") {
					t.Fatalf("a canceled login reported a capture: %s%s", out, stderr)
				}
			}
		})
	}
}

// A caller that cancels after the official login has ended stops neither the capture of
// the login nor the return of the previous one: from then on kae's store refuses a
// canceled context, as the Keychain and Secret Service programs do.
func TestNamedClaudeReloginFinishesAfterACancel(t *testing.T) {
	for _, tc := range []struct {
		name, signedIn string
		cancelAt       string // the store call that finds the caller canceled
		exit           int
		live, saved    string // the token
	}{
		{"saving", "main-uuid", "set", constants.ExitOK, reloggedToken, reloggedToken},
		{"refusing and restoring", "side-uuid", "get", constants.ExitUnsafeRefused, mainToken, mainToken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := overlayTestApp(t)
			isolateProcessEnv(t, app)
			writeConfigFile(t, app, namedClaudeReloginConfig)
			captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
			chdirTemp(t)
			app = testNewApp(app.ConfigPath)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			base := testBackend(t, app)
			store := &cancelingBackend{Backend: base, cancel: cancel}
			app.backendForTest = store
			credFile := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				writeFile(t, credFile, claudeOAuthPayload(reloggedToken, app.Now().Add(8*time.Hour)))
				claudeJSON(t, app, `{"oauthAccount":`+claudeOAuthAccount(tc.signedIn, tc.signedIn+"@example.com")+`}`)
				store.at = tc.cancelAt
				return 0, nil
			})
			dir, err := cwdAbs()
			if err != nil {
				t.Fatal(err)
			}
			code, out, stderr := captureBoth(t, func() int {
				return runGlobalRelogin(ctx, app, commonOpts{Format: formatText}, dir, constants.ToolClaude, "main")
			})
			if ctx.Err() == nil {
				t.Fatal("the fixture did not cancel")
			}
			mustExit(t, tc.exit, code, out+stderr)
			if live := readFile(t, credFile); !strings.Contains(live, tc.live) {
				t.Errorf("the live login is not %s: %s", tc.live, out+stderr)
			}
			if saved := snapshotPayload(t, app, base, constants.ToolClaude, "main"); !strings.Contains(saved, tc.saved) {
				t.Errorf("the saved login is not %s: %s", tc.saved, out+stderr)
			}
		})
	}
}

// cancelingBackend cancels its caller at the first call of the kind at names, a read of
// main's snapshot or a write, and refuses a canceled context.
type cancelingBackend struct {
	secret.Backend
	at     string
	cancel context.CancelFunc
}

func (b *cancelingBackend) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if b.at == "get" && strings.HasPrefix(key, account.SecretRef(constants.ToolClaude, "main", "")) {
		b.cancel()
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	return b.Backend.Get(ctx, key)
}

func (b *cancelingBackend) Set(ctx context.Context, key string, value []byte) error {
	if b.at == "set" {
		b.cancel()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return b.Backend.Set(ctx, key, value)
}

type claudeReviewedCaptureBackend struct {
	secret.Backend
	onProfileRead func()
}

func (b *claudeReviewedCaptureBackend) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if key == account.SecretRef(constants.ToolClaude, "main", claude.OAuthIdentityArtifact) && b.onProfileRead != nil {
		b.onProfileRead()
		b.onProfileRead = nil
	}
	return b.Backend.Get(ctx, key)
}

func updateSavedClaudeProfile(t *testing.T, app *App, profile string) {
	t.Helper()
	dir := app.Paths.AccountDir(constants.ToolClaude, "main")
	capture, _, err := account.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	capture.ClaudeIdentityDigest = claude.OAuthIdentityDigest([]byte(profile))
	if err := account.Save(dir, capture); err != nil {
		t.Fatal(err)
	}
	if err := testBackend(t, app).Set(t.Context(), account.SecretRef(constants.ToolClaude, "main", claude.OAuthIdentityArtifact), []byte(profile)); err != nil {
		t.Fatal(err)
	}
	claudeJSON(t, app, `{"oauthAccount":`+profile+`}`)
}

const failedReviewedLoginWire = `{
  "schema_version": 1,
  "ok": false,
  "error_code": "auth_unchanged",
  "message": "Claude login left the selected store unchanged. Retry with kae relogin claude main --scope global"
}
`

func removeProfile2(t *testing.T, app *App) {
	t.Helper()
	if err := os.Remove(filepath.Join(app.Env.Home, reloginChromeDataRoot, "Profile 2")); err != nil {
		t.Fatal(err)
	}
}

const fixtureClaudeExecutable = "/fixture/bin/claude"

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

// ordinaryReadbackStub replaces the official status read, the ordinary route
// check and the Keychain item revision for the deadline readback.
type ordinaryReadbackStub struct {
	reads, probes int
	// changeAt is the probe whose item identity differs; zero keeps it stable.
	changeAt int
	probeErr error
	modified time.Time
	onRead   func()
	// resolved lists each executable resolution; statusBinaries the executable
	// each status read received.
	resolved, statusBinaries []string
}

// dropSavedClaudeProfile removes the snapshot's saved profile payload, so only
// the registration metadata names the account.
func dropSavedClaudeProfile(t *testing.T, app *App) {
	t.Helper()
	capture, _, err := account.Load(app.Paths.AccountDir(constants.ToolClaude, "main"))
	if err != nil {
		t.Fatal(err)
	}
	art, ok := capture.Artifacts[claude.OAuthIdentityArtifact]
	if !ok || !art.Present || capture.ClaudeIdentityDigest == "" {
		t.Fatalf("fixture registration lacks its profile: %+v", capture)
	}
	if err := testBackend(t, app).Delete(t.Context(), art.SecretRef); err != nil {
		t.Fatal(err)
	}
}

// stubOrdinaryClaudeReadback returns the next deadline on each status read. An
// empty owner leaves the ordinary route unverified.
func stubOrdinaryClaudeReadback(t *testing.T, owner string, deadlines ...claude.LoginDeadline) *ordinaryReadbackStub {
	t.Helper()
	status, route, revision, wait, executable := readOrdinaryClaudeStatusDeadline, verifyOrdinaryClaudeReadbackRoute, probeClaudeOrdinaryRevision, waitOrdinaryClaudeSecond, resolveOrdinaryClaudeExecutable
	t.Cleanup(func() {
		readOrdinaryClaudeStatusDeadline, verifyOrdinaryClaudeReadbackRoute, probeClaudeOrdinaryRevision, waitOrdinaryClaudeSecond, resolveOrdinaryClaudeExecutable = status, route, revision, wait, executable
	})

	stub := &ordinaryReadbackStub{modified: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)}
	resolveOrdinaryClaudeExecutable = func(*App, context.Context) (string, error) {
		stub.resolved = append(stub.resolved, fmt.Sprintf("%s-%d", fixtureClaudeExecutable, len(stub.resolved)+1))
		return stub.resolved[len(stub.resolved)-1], nil
	}
	readOrdinaryClaudeStatusDeadline = func(_ *App, _ context.Context, binary string) (claude.LoginDeadline, error) {
		stub.statusBinaries = append(stub.statusBinaries, binary)
		stub.reads++
		if stub.onRead != nil {
			stub.onRead()
		}
		if stub.reads > len(deadlines) {
			return claude.LoginDeadline{}, errors.New("unexpected status read")
		}
		return deadlines[stub.reads-1], nil
	}
	verifyOrdinaryClaudeReadbackRoute = func(*App, context.Context, account.Account) string { return owner }
	probeClaudeOrdinaryRevision = func(_ *App, _ context.Context, _, _, got string, ordinary, observe bool) (claudeDeadlineRevisionResponse, error) {
		if got != owner || !ordinary || observe {
			t.Fatal("the readback probed a different route")
		}
		stub.probes++
		if stub.probeErr != nil {
			return claudeDeadlineRevisionResponse{}, stub.probeErr
		}
		identity := byte(1)
		if stub.probes == stub.changeAt {
			identity = 2
		}
		return claudeDeadlineRevisionResponse{LoginItemRevision: keychain.LoginItemRevision{Identity: [32]byte{identity}, Modified: stub.modified}}, nil
	}
	waitOrdinaryClaudeSecond = func(context.Context, time.Duration) error { return nil }
	return stub
}

// Only two verified reads with a later deadline count as an extension, and
// only a verified comparison returns the date.
func TestOrdinaryClaudeReadbackSeparatesExtensionFromEstimates(t *testing.T) {
	verified := func(d claude.LoginDeadline) ordinaryClaudeDeadlineRead {
		return ordinaryClaudeDeadlineRead{deadline: d, verified: true}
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
		{"item changed around the read after login", verified(dated(time.Hour)), ordinaryClaudeDeadlineRead{deadline: dated(27 * 24 * time.Hour)}, constants.ReloginDeadlineUnverified, false},
		{"no verified deadline before login", ordinaryClaudeDeadlineRead{deadline: dated(time.Hour)}, verified(dated(27 * 24 * time.Hour)), constants.ReloginDeadlineUnknown, false},
		{"no date after login", verified(dated(time.Hour)), ordinaryClaudeDeadlineRead{}, constants.ReloginDeadlineUnknown, false},
	} {
		got, expires := ordinaryClaudeReadback(tc.before, tc.after)
		if got != tc.want || expires.IsZero() == tc.dated {
			t.Errorf("%s: readback %q at %v, want %q dated %v", tc.name, got, expires, tc.want, tc.dated)
		}
	}
}

// The official status is read only on a verified ordinary route whose Keychain
// item settled in an earlier second, and it counts only while the item stays
// the same.
func TestOrdinaryClaudeDeadlineReadRequiresASettledItem(t *testing.T) {
	app := testApp(t, nil)
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	for _, tc := range []struct {
		name            string
		owner           string
		sameSecond      bool
		changeAt        int
		reads           int
		dated, verified bool
	}{
		{name: "settled in a prior second", owner: "fixture-owner", reads: 1, dated: true, verified: true},
		{name: "written in the current second", owner: "fixture-owner", sameSecond: true},
		{name: "changed during the read", owner: "fixture-owner", changeAt: 2, reads: 1, dated: true},
		{name: "ordinary route unverified"},
	} {
		stub := stubOrdinaryClaudeReadback(t, tc.owner, dated(time.Hour))
		stub.changeAt = tc.changeAt
		stub.modified = app.Now().Truncate(time.Second).Add(-time.Second)
		if tc.sameSecond {
			stub.modified = app.Now().Truncate(time.Second)
		}
		read := app.readOrdinaryClaudeDeadline(t.Context(), "main", false, fixtureClaudeExecutable)
		if stub.reads != tc.reads || read.deadline.Latest.IsZero() == tc.dated || read.verified != tc.verified {
			t.Errorf("%s: read %+v after %d status reads", tc.name, read, stub.reads)
		}
	}
}
