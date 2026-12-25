package cmd

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
)

// The incident this file pins down: claude/main is active and its live login
// expired; the guidance kae printed was `kae add --restore claude main`, whose
// restore put the expired pre-login copy back over the new login. The active
// account's re-login is `kae relogin claude`, and --restore refuses it.

const (
	reloggedToken = "sk-ant-oat01-RELOGGED-MAIN-dddd"
	strangerToken = "sk-ant-oat01-STRANGER-eeee"
)

// expiredActiveMain captures main with a working login, makes it active, then
// leaves the live login the tombstone claude writes after a failed refresh.
func expiredActiveMain(t *testing.T) *App {
	t.Helper()
	app := testApp(t, nil)
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	seedClaudeOAuth(t, app, `{"accessToken":"","refreshToken":"","expiresAt":0}`)
	chdirTemp(t)
	return app
}

// claudeLoginAs is a RunInteractive stand-in for `claude /login` that writes the
// real home's credential and identity cache as account uuid, recording argv and env.
func claudeLoginAs(t *testing.T, app *App, token, uuid string, seen *[]string) func(context.Context, []string, string, ...string) (int, error) {
	t.Helper()
	return func(_ context.Context, extraEnv []string, name string, args ...string) (int, error) {
		*seen = append(append([]string{name}, args...), extraEnv...)
		writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"),
			claudeOAuthPayload(token, app.Now().Add(8*time.Hour)))
		writeFile(t, filepath.Join(app.Env.Home, ".claude.json"),
			`{"oauthAccount":`+claudeOAuthAccount(uuid, uuid+"@example.com")+`}`)
		return 0, nil
	}
}

func activeClaude(t *testing.T, app *App) string {
	t.Helper()
	st, err := app.loadState()
	if err != nil {
		t.Fatal(err)
	}
	return st.Active[constants.ToolClaude]
}

func backupCount(t *testing.T, app *App) int {
	t.Helper()
	metas, err := backup.List(app.Paths.BackupsDir())
	if err != nil {
		t.Fatal(err)
	}
	return len(metas)
}

func TestGlobalReloginKeepsTheNewLoginOfTheActiveAccount(t *testing.T) {
	for _, explicit := range []string{constants.ToolClaude, ""} {
		t.Run("tool="+explicit, func(t *testing.T) {
			app := expiredActiveMain(t)
			seen := []string{}
			withInteractive(t, claudeLoginAs(t, app, reloggedToken, "main-uuid", &seen))

			code, out, stderr := captureBoth(t, func() int {
				return runRelogin(context.Background(), app, commonOpts{Format: formatText}, explicit)
			})
			mustExit(t, constants.ExitOK, code, stderr)
			// The tool's own login, with nothing exported: a global login uses the real home.
			if !slices.Equal(seen, []string{"claude", "/login"}) {
				t.Fatalf("the global re-login must run claude /login with no isolation variable: %v", seen)
			}
			if got := claudeCreds(t, app); !strings.Contains(got, reloggedToken) {
				t.Fatalf("the new login must stay live: %s", got)
			}
			if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"); !strings.Contains(got, reloggedToken) {
				t.Fatalf("the new login must be captured into main: %s", got)
			}
			if got := activeClaude(t, app); got != "main" {
				t.Fatalf("active must stay main, got %q", got)
			}
			if !strings.Contains(stderr, "captured as claude/main") {
				t.Errorf("the flow must name the account it captures into: %q", stderr)
			}
			if strings.Contains(out+stderr, reloggedToken) || strings.Contains(out+stderr, mainToken) {
				t.Fatal("a credential reached the output")
			}
		})
	}
}

// After a switch the user settings name main's managed login, which the
// ordinary terminal reads, so the global re-login is refused before it starts
// and names the one re-login instead (docs/CLI.md § Recovery guidance).
func TestGlobalReloginRefusedUnderTheReference(t *testing.T) {
	app := expiredActiveMain(t)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	seedClaude(t, app, sideToken, "side-uuid")
	mustExit(t, constants.ExitOK, runCaptureQuiet(t, app, "side"), "capture side")
	seedManagedLoginsOf(t, app, "main", "side")
	mustExit(t, constants.ExitOK, runSwitchQuiet(t, app, "main"), "switch main")
	live := claudeCreds(t, app)
	backups := backupCount(t, app)
	ran := false
	login := claudeLoginAs(t, app, reloggedToken, "main-uuid", &[]string{})
	withInteractive(t, func(ctx context.Context, env []string, name string, args ...string) (int, error) {
		ran = true
		return login(ctx, env, name, args...)
	})
	// The refusal comes before any lock: a held one does not hide it.
	dir, err := cwdAbs()
	if err != nil {
		t.Fatal(err)
	}
	held, err := app.acquirePinLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	code, stderr := captureStderr(t, func() int { return runRelogin(ctx, app, opts, constants.ToolClaude) })
	mustExit(t, constants.ExitUnsafeRefused, code, stderr)
	if ran || backupCount(t, app) != backups || claudeCreds(t, app) != live {
		t.Fatalf("the refused re-login changed something: ran=%v", ran)
	}
	if !strings.Contains(stderr, "kae relogin claude main") {
		t.Fatalf("the refusal must name the one re-login: %q", stderr)
	}
	// The preview of the named global form refuses where the form would.
	for _, format := range []string{formatText, formatJSON} {
		code, out, stderr := captureBoth(t, func() int {
			return runReloginPreview(ctx, app, commonOpts{Format: format, DryRun: true}, constants.ToolClaude, "main", constants.ReloginScopeGlobal)
		})
		mustExit(t, constants.ExitUnsafeRefused, code, stderr)
		if !strings.Contains(out+stderr, "kae relogin claude main") || format == formatJSON && !strings.Contains(out, `"ordinary_uses_managed_login"`) {
			t.Fatalf("the %s preview must refuse as the login does: %s %s", format, out, stderr)
		}
	}
	// An ordinary sign-in reminder names the re-login that renews the login
	// the ordinary terminal reads: the managed one under the reference, the
	// global one without it.
	if argv, guide := app.ordinaryClaudeRelogin("main"); !strings.Contains(guide.Error(), "run: kae relogin claude main") ||
		!slices.Equal(argv, []string{"kae", "relogin", "claude", "main"}) {
		t.Errorf("reminder under the reference: %q %q", argv, guide.Error())
	}
	if err := os.Remove(app.claudeUserSettingsPath()); err != nil {
		t.Fatal(err)
	}
	if argv, guide := app.ordinaryClaudeRelogin("main"); !strings.HasSuffix(guide.Error(), "run: kae relogin claude") ||
		!slices.Equal(argv, []string{"kae", "relogin", "claude"}) {
		t.Errorf("reminder without the reference: %q %q", argv, guide.Error())
	}
}

// While the user settings name a managed login, the named re-login keeps
// selecting it where that re-login cannot run, and says why: the global login
// it would otherwise pick is refused (docs/CLI.md § Named Claude relogin).
// The messages and relogin_command name it too.
func TestNamedClaudeReloginKeepsTheManagedLoginUnderTheReference(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  func(*App)
		exit int
		why  string
	}{
		{"linux", func(app *App) { app.Env.GOOS = "linux" }, constants.ExitUnsupported, "requires macOS"},
		{"authentication override", func(app *App) {
			getenv := app.Env.Getenv
			app.Env.Getenv = func(key string) string {
				if key == "CLAUDE_CODE_USE_BEDROCK" {
					return "1"
				}
				return getenv(key)
			}
		}, constants.ExitUnsafeRefused, "remove the Claude authentication overrides"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := expiredActiveMain(t)
			seedClaude(t, app, sideToken, "side-uuid")
			mustExit(t, constants.ExitOK, runCaptureQuiet(t, app, "side"), "capture side")
			seedManagedLoginsOf(t, app, "main", "side")
			mustExit(t, constants.ExitOK, runSwitchQuiet(t, app, "main"), "switch main")
			app.Env.GOOS, app.Env.LookPath = "darwin", managedClaudeFixtureLookPath
			tc.env(app)
			if app.Env.GOOS != "darwin" {
				// seedManagedLoginsOf assumed managed logins on testApp's linux.
				withoutAssumedClaudeManagedLogins(app)
			}
			if app.claudeManagedReloginAvailable() || !app.ordinaryClaudeReadsManagedLogin() {
				t.Fatal("the fixture should name a managed login where its re-login cannot run")
			}
			ctx := t.Context()
			for _, name := range []string{"main", "side"} {
				if scope, err := app.namedClaudeReloginScope(ctx, name, ""); scope != constants.ReloginScopeSharedRun || err != nil {
					t.Fatalf("%s: scope = %q, %v", name, scope, err)
				}
				route := app.loginRoute(constants.ToolClaude, name == "main")
				if got := accountReloginCommand(constants.ToolClaude, name, route); !slices.Equal(got, claudeReloginArgv(name)) {
					t.Errorf("%s: relogin_command %q", name, got)
				}
				if got := accountLoginRemedy(constants.ToolClaude, name, route).Error(); !strings.HasSuffix(got, claudeReloginCommand(name)) {
					t.Errorf("%s: remedy %q", name, got)
				}
			}
			_, _, err := app.checkManagedClaudeRelogin(ctx, "side", true, true)
			if got := fmt.Sprint(err); exitOf(err) != tc.exit || !strings.Contains(got, "ordinary Claude terminals read the managed login") ||
				!strings.Contains(got, tc.why) {
				t.Fatalf("refusal = exit %d %q", exitOf(err), got)
			}
		})
	}
}

func runCaptureQuiet(t *testing.T, app *App, name string) int {
	t.Helper()
	code, _ := captureStdout(t, func() int {
		return runCapture(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, name)
	})
	return code
}

func runSwitchQuiet(t *testing.T, app *App, name string) int {
	t.Helper()
	code, _, _ := captureBoth(t, func() int {
		return runSwitch(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, name)
	})
	return code
}

// A live login newer than the snapshot (claude refreshed it in-tool) is never lost
// when the same account is applied again: the switch leaves it in place and saves
// it into the snapshot.
func TestUseOfTheActiveAccountKeepsANewerLiveLogin(t *testing.T) {
	app := testApp(t, nil)
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	seedManagedLoginsOf(t, app, "main")
	writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"),
		claudeOAuthPayload(reloggedToken, app.Now().Add(8*time.Hour)))
	mustExit(t, constants.ExitOK, runSwitchQuiet(t, app, "main"), "switch main")
	if got := claudeCreds(t, app); !strings.Contains(got, reloggedToken) {
		t.Fatalf("the older snapshot was written over the newer live login: %s", got)
	}
	if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"); !strings.Contains(got, reloggedToken) {
		t.Fatalf("the newer live login must reach main's snapshot: %s", got)
	}
}

// An aborted or failed flow leaves auth unchanged: nothing is captured and the
// state is as it was.
func TestGlobalReloginWithAnAbortedFlowChangesNothing(t *testing.T) {
	app := expiredActiveMain(t)
	before := claudeCreds(t, app)
	be := testBackend(t, app)
	snapBefore := snapshotPayload(t, app, be, constants.ToolClaude, "main")
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) { return 1, nil })
	code, stderr := captureStderr(t, func() int {
		return runRelogin(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude)
	})
	mustExit(t, constants.ExitAuthUnchanged, code, stderr)
	if claudeCreds(t, app) != before || snapshotPayload(t, app, be, constants.ToolClaude, "main") != snapBefore {
		t.Fatal("an aborted flow must change neither the live login nor the snapshot")
	}
	if got := activeClaude(t, app); got != "main" {
		t.Fatalf("active must stay main, got %q", got)
	}
}

func TestGlobalReloginRefusals(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, app *App, env map[string]string)
		tool  string
		// call replaces `kae relogin <tool>` for a row that has to enter elsewhere.
		call          func(app *App) int
		code          int
		want, notWant string
	}{
		{
			name:  "no active account for the named tool",
			setup: func(*testing.T, *App, map[string]string) {},
			tool:  constants.ToolClaude, code: constants.ExitNotFound,
			want: "kae add claude <account>",
		},
		{
			name: "an active account with no snapshot",
			setup: func(t *testing.T, app *App, _ map[string]string) {
				captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
				if err := os.RemoveAll(app.Paths.AccountDir(constants.ToolClaude, "main")); err != nil {
					t.Fatal(err)
				}
			},
			tool: constants.ToolClaude, code: constants.ExitNotFound, want: "kae add claude main",
		},
		{
			name:  "a tool refused as a whole",
			setup: func(*testing.T, *App, map[string]string) {},
			tool:  constants.ToolAgy, code: constants.ExitUnsupported, want: "agy credential switching is stopped",
		},
		{
			name: "omitted tool with several candidates",
			setup: func(t *testing.T, app *App, _ map[string]string) {
				captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
				seedCodex(t, app, "codex-token")
				code, _ := captureStdout(t, func() int {
					return runCapture(context.Background(), app, commonOpts{Format: formatText}, constants.ToolCodex, "main")
				})
				mustExit(t, constants.ExitOK, code, "capture codex")
			},
			code: constants.ExitUsage, want: "relogin <tool>",
		},
		{
			name: "below a bound directory",
			setup: func(t *testing.T, app *App, env map[string]string) {
				captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
				env["CLAUDE_CONFIG_DIR"] = app.Paths.SharedDir("abcdef0123456789", constants.ToolClaude)
			},
			// The relogin wording: the bound directory above, not kae add's shell outside it.
			tool: constants.ToolClaude, code: constants.ExitUsage, want: "this directory is not bound, but this shell carries a bound directory's isolation (CLAUDE_CONFIG_DIR",
		},
		{
			name: "below a directory binding only another tool",
			setup: func(t *testing.T, app *App, env map[string]string) {
				captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
				env["CODEX_HOME"] = app.Paths.SharedDir("abcdef0123456789", constants.ToolCodex)
			},
			tool: constants.ToolClaude, code: constants.ExitUsage, want: "CODEX_HOME",
		},
		{
			name: "claude's credential variable set by kae",
			setup: func(t *testing.T, app *App, env map[string]string) {
				captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
				env["CLAUDE_SECURESTORAGE_CONFIG_DIR"] = app.credStoreDir(constants.ToolClaude, "main")
			},
			tool: constants.ToolClaude, code: constants.ExitUsage, want: "CLAUDE_SECURESTORAGE_CONFIG_DIR",
		},
		{
			// kae use -i: there is no bound directory to name.
			name: "claude's own global isolated home",
			setup: func(t *testing.T, app *App, env map[string]string) {
				captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
				env["CLAUDE_CONFIG_DIR"] = app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "main")
			},
			tool: constants.ToolClaude, code: constants.ExitUsage,
			want: "kae's global isolated home for claude is active in this shell (CLAUDE_CONFIG_DIR", notWant: "bound directory",
		},
		{
			// The active account read under the tool lock is not the one read before it.
			name: "the active account changed before the flow",
			setup: func(t *testing.T, app *App, _ map[string]string) {
				captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
			},
			call: func(app *App) int {
				return runLoginRequest(context.Background(), app, commonOpts{Format: formatText},
					loginRequest{tool: constants.ToolClaude, explicitName: "side", activeOnly: true})
			},
			code: constants.ExitUnsafeRefused, want: "it is no longer claude/side",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{}
			app := testApp(t, env)
			chdirTemp(t)
			tc.setup(t, app, env)
			backups := backupCount(t, app)
			ran := false
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				ran = true
				return 0, nil
			})
			call := tc.call
			if call == nil {
				call = func(app *App) int {
					return runRelogin(context.Background(), app, commonOpts{Format: formatText}, tc.tool)
				}
			}
			code, stderr := captureStderr(t, func() int { return call(app) })
			mustExit(t, tc.code, code, stderr)
			if ran {
				t.Fatal("no login may be launched")
			}
			if !strings.Contains(stderr, tc.want) {
				t.Errorf("the refusal must name %q: %q", tc.want, stderr)
			}
			if tc.notWant != "" && strings.Contains(stderr, tc.notWant) {
				t.Errorf("the refusal must not mention %q: %q", tc.notWant, stderr)
			}
			if backupCount(t, app) != backups {
				t.Error("a refusal must not take a backup")
			}
		})
	}
}

// A global isolated home of another tool (kae use -i) does not redirect a claude
// login, so it is not a reason to refuse.
func TestGlobalReloginIgnoresAnotherToolsGlobalIsolation(t *testing.T) {
	env := map[string]string{}
	app := testApp(t, env)
	chdirTemp(t)
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	seedClaudeOAuth(t, app, `{"accessToken":"","refreshToken":"","expiresAt":0}`)
	env["CODEX_HOME"] = app.Paths.GlobalIsolatedHomeDir(constants.ToolCodex, "main")
	withInteractive(t, claudeLoginAs(t, app, reloggedToken, "main-uuid", &[]string{}))
	code, stderr := captureStderr(t, func() int {
		return runRelogin(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude)
	})
	mustExit(t, constants.ExitOK, code, stderr)
}

// R2: --restore for the active account would put its expired copy back, so it is
// refused before the backup and the login, naming the active re-login; for an
// account that is not active it still captures and puts the active login back.
// Under the user settings reference both are refused before the login: --restore
// renews the global login, which the ordinary terminal no longer reads. The rows
// without the reference are the state after a rollback.
func TestAddRestoreFollowsActiveness(t *testing.T) {
	for _, tc := range []struct {
		target    string
		reference bool
		exit      int
		refusal   string // what a refusal names
	}{
		{target: "main", reference: true, exit: constants.ExitUnsafeRefused, refusal: "kae relogin claude main"},
		{target: "side", reference: true, exit: constants.ExitUnsafeRefused, refusal: "kae relogin claude side"},
		{target: "main", exit: constants.ExitUsage, refusal: "kae relogin claude"},
		{target: "side", exit: constants.ExitOK},
	} {
		t.Run(fmt.Sprintf("%s/reference=%v", tc.target, tc.reference), func(t *testing.T) {
			app := testApp(t, nil)
			captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
			seedClaude(t, app, sideToken, "side-uuid")
			mustExit(t, constants.ExitOK, runCaptureQuiet(t, app, "side"), "capture side")
			seedManagedLoginsOf(t, app, "main", "side")
			mustExit(t, constants.ExitOK, runSwitchQuiet(t, app, "main"), "switch main")
			if !tc.reference {
				if err := os.Remove(app.claudeUserSettingsPath()); err != nil {
					t.Fatal(err)
				}
			}
			live := claudeCreds(t, app)
			backups := backupCount(t, app)
			ran := false
			login := claudeLoginAs(t, app, reloggedToken, tc.target+"-uuid", &[]string{})
			withInteractive(t, func(ctx context.Context, env []string, name string, args ...string) (int, error) {
				ran = true
				return login(ctx, env, name, args...)
			})
			code, out, stderr := captureBoth(t, func() int {
				return runLogin(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, tc.target, true)
			})
			if claudeCreds(t, app) != live || activeClaude(t, app) != "main" {
				t.Fatalf("main's login must be live and active afterwards: %s", claudeCreds(t, app))
			}
			mustExit(t, tc.exit, code, stderr)
			if tc.exit != constants.ExitOK {
				if ran || backupCount(t, app) != backups {
					t.Fatalf("nothing may run or be backed up: ran=%v", ran)
				}
				if !strings.Contains(stderr, tc.refusal) {
					t.Errorf("the refusal must name %q: %q", tc.refusal, stderr)
				}
				return
			}
			if !strings.Contains(out, "restored the previous login") {
				t.Errorf("must say the previous login was restored: %q", out)
			}
			if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, tc.target); !strings.Contains(got, reloggedToken) {
				t.Fatalf("%s must hold the new login: %s", tc.target, got)
			}
		})
	}
}

// dropSavedClaudeIdentity rewrites claude/name's capture as one that records no identity.
func dropSavedClaudeIdentity(t *testing.T, app *App, name string) {
	t.Helper()
	dir := app.Paths.AccountDir(constants.ToolClaude, name)
	saved, _, err := account.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	saved.ClaudeIdentityDigest = ""
	delete(saved.Artifacts, claudeadapter.OAuthIdentityArtifact)
	if err := account.Save(dir, saved); err != nil {
		t.Fatal(err)
	}
}

// A Claude switch to an account whose capture records no identity names the login that
// repairs the capture, and after that login the same switch goes through. The managed
// re-login compares with the missing identity, so it is not named.
func TestUseClaudeWithoutASavedIdentityNamesTheCaptureThatRepairsIt(t *testing.T) {
	ctx, text := context.Background(), commonOpts{Format: formatText}
	for _, tc := range []struct {
		name, target string
		reference    bool
		remedy       string
		switchFirst  bool
	}{
		{"inactive under the reference", "side", true, "run: kae add claude side (", false},
		{"inactive", "side", false, "run: kae add --restore claude side (", false},
		{"active under the reference", "main", true, "kae use claude <account>, then run: kae add claude main,", true},
		{"active", "main", false, "run: kae relogin claude (", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
			seedClaude(t, app, sideToken, "side-uuid")
			mustExit(t, constants.ExitOK, runCaptureQuiet(t, app, "side"), "capture side")
			seedManagedLoginsOf(t, app, "main", "side")
			mustExit(t, constants.ExitOK, runSwitchQuiet(t, app, "main"), "switch main")
			if !tc.reference {
				if err := os.Remove(app.claudeUserSettingsPath()); err != nil {
					t.Fatal(err)
				}
			}
			dropSavedClaudeIdentity(t, app, tc.target)

			// The active main renewed its login since kae saved it.
			live := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
			const renewed = "sk-ant-oat01-RENEWED-MAIN-ffff"
			writeFile(t, live, claudeOAuthPayload(renewed, app.Now().Add(9*time.Hour)))

			code, out, _ := captureBoth(t, func() int {
				return runSwitch(ctx, app, commonOpts{Format: formatJSON}, constants.ToolClaude, tc.target)
			})
			mustExit(t, constants.ExitUnsafeRefused, code, out)
			report := decodeReport[errorReport](t, out, "error_report")
			if report.Reason != string(constants.ReloginReasonOwnershipUnverified) || report.ReloginCommand != nil ||
				report.Recapture == nil || report.Recapture.SwitchFirst != tc.switchFirst ||
				!strings.Contains(report.Message, "run: "+strings.Join(report.Recapture.Command, " ")) ||
				!strings.Contains(report.Message, tc.remedy) || strings.Contains(report.Message, claudeReloginCommand(tc.target)) {
				t.Fatalf("the refusal must name %q and no managed re-login: %s", tc.remedy, out)
			}

			withInteractive(t, claudeLoginAs(t, app, reloggedToken, tc.target+"-uuid", &[]string{}))
			if tc.switchFirst {
				mustExit(t, constants.ExitOK, runSwitchQuiet(t, app, "side"), "the switch before the repair")
			}
			code, out, stderr := captureBoth(t, func() int {
				switch command := strings.Join(report.Recapture.Command, " "); command {
				case "kae add claude " + tc.target:
					return runLogin(ctx, app, text, constants.ToolClaude, tc.target, false)
				case "kae add --restore claude " + tc.target:
					return runLogin(ctx, app, text, constants.ToolClaude, tc.target, true)
				case "kae relogin claude":
					return runRelogin(ctx, app, text, constants.ToolClaude)
				default:
					t.Fatalf("the report names %q", command)
					return constants.ExitError
				}
			})
			mustExit(t, constants.ExitOK, code, out+stderr)
			if tc.target != "main" && (activeClaude(t, app) != "main" || !strings.Contains(readFile(t, live), renewed)) {
				t.Fatalf("the repair replaced the renewed login of the active main: active %s, %s", activeClaude(t, app), out)
			}
			mustExit(t, constants.ExitOK, runSwitchQuiet(t, app, tc.target), "the switch after the repair")
			if activeClaude(t, app) != tc.target {
				t.Fatalf("%s must be active", tc.target)
			}
		})
	}
}

// A kae add without a name that turns out to be the active account writes the
// global login the ordinary terminal does not read under the reference, as
// the named form refused before it starts would have: kae captures it, puts
// the previous login back and names the one re-login (docs/CLI.md § kae add
// Semantics). Without the reference the new login stays live.
func TestAddWithoutANameOfTheActiveAccountUnderTheReference(t *testing.T) {
	for _, reference := range []bool{true, false} {
		t.Run(fmt.Sprintf("reference=%v", reference), func(t *testing.T) {
			app := testApp(t, nil)
			// The name a login without one detects is its email's local part.
			seedClaude(t, app, mainToken, "main")
			mustExit(t, constants.ExitOK, runCaptureQuiet(t, app, "main"), "capture main")
			seedClaude(t, app, sideToken, "side-uuid")
			mustExit(t, constants.ExitOK, runCaptureQuiet(t, app, "side"), "capture side")
			seedManagedLoginsOf(t, app, "main", "side")
			mustExit(t, constants.ExitOK, runSwitchQuiet(t, app, "main"), "switch main")
			if !reference {
				if err := os.Remove(app.claudeUserSettingsPath()); err != nil {
					t.Fatal(err)
				}
			}
			live := claudeCreds(t, app)
			withInteractive(t, claudeLoginAs(t, app, reloggedToken, "main", &[]string{}))
			code, out, stderr := captureBoth(t, func() int {
				return runLogin(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "", false)
			})
			mustExit(t, constants.ExitOK, code, stderr)
			if activeClaude(t, app) != "main" {
				t.Fatalf("main must stay active: %q", out)
			}
			if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"); !strings.Contains(got, reloggedToken) {
				t.Fatalf("main must hold the new login: %s", got)
			}
			if !reference {
				if !strings.Contains(claudeCreds(t, app), reloggedToken) || !strings.Contains(out, "now active") {
					t.Fatalf("without the reference the new login stays live: %q", out)
				}
				return
			}
			if claudeCreds(t, app) != live {
				t.Fatalf("the previous global login must be back: %s", claudeCreds(t, app))
			}
			if !strings.Contains(out, "restored the previous login") || !strings.Contains(out, "run: kae relogin claude main") {
				t.Errorf("must restore and name the one re-login: %q", out)
			}
		})
	}
}

// R3: a login that is another account than an existing snapshot records is not
// captured under that name, and the live login goes back to the pre-login one
// with or without --restore. Each form is a row; codex carries its identity inside
// the credential, so its row comes from the owner comparison.
func TestAddRefusesAnotherAccountsLoginForAnExistingName(t *testing.T) {
	claudeStranger := func(t *testing.T, app *App) {
		writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"),
			claudeOAuthPayload(strangerToken, app.Now().Add(8*time.Hour)))
		writeFile(t, filepath.Join(app.Env.Home, ".claude.json"),
			`{"oauthAccount":`+claudeOAuthAccount("stranger-uuid", "stranger-uuid@example.com")+`}`)
	}
	claudeSeed := func(t *testing.T, app *App) {
		captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
		seedClaude(t, app, sideToken, "side-uuid")
		mustExit(t, constants.ExitOK, runCaptureQuiet(t, app, "side"), "capture side")
	}
	claudeLeaks := []string{strangerToken, mainToken, sideToken, "stranger-uuid", "main-uuid", "@example.com"}
	for _, tc := range []struct {
		name    string
		tool    string
		restore bool
		noLogin bool
		seed    func(t *testing.T, app *App) // captures main and side, side active
		other   func(t *testing.T, app *App) // makes another account's login live
		live    func(t *testing.T, app *App) string
		leaks   []string
	}{
		{name: "login flow", tool: constants.ToolClaude, seed: claudeSeed, other: claudeStranger, live: claudeCreds, leaks: claudeLeaks},
		{name: "login flow with --restore", tool: constants.ToolClaude, restore: true, seed: claudeSeed, other: claudeStranger, live: claudeCreds, leaks: claudeLeaks},
		{name: "--no-login", tool: constants.ToolClaude, noLogin: true, seed: claudeSeed, other: claudeStranger, live: claudeCreds, leaks: claudeLeaks},
		{
			name: "codex login flow", tool: constants.ToolCodex, seed: seedCodexAccounts,
			other: func(t *testing.T, app *App) {
				writeFile(t, codexAuthFile(app), consistentLogin(conflictAcctSide, "rt-new"))
			},
			live:  func(t *testing.T, app *App) string { return readFile(t, codexAuthFile(app)) },
			leaks: []string{conflictAcctMain, conflictAcctSide, conflictEmail, rotatedRefresh, "eyJ"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			tc.seed(t, app)
			be := testBackend(t, app)
			snapBefore := snapshotPayload(t, app, be, tc.tool, "main")
			identityBefore := ""
			if tc.tool == constants.ToolClaude {
				identityBefore = snapshotArtifact(t, app, be, tc.tool, "main", "oauth_account")
			}
			live := tc.live(t, app)
			var code int
			var out, stderr string
			if tc.noLogin {
				tc.other(t, app)
				live = tc.live(t, app)
				code, out, stderr = captureBoth(t, func() int {
					return runCapture(context.Background(), app, commonOpts{Format: formatText}, tc.tool, "main")
				})
			} else {
				withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
					tc.other(t, app)
					return 0, nil
				})
				code, out, stderr = captureBoth(t, func() int {
					return runLogin(context.Background(), app, commonOpts{Format: formatText}, tc.tool, "main", tc.restore)
				})
			}
			mustExit(t, constants.ExitUnsafeRefused, code, stderr)
			if got := snapshotPayload(t, app, be, tc.tool, "main"); got != snapBefore {
				t.Fatalf("main's snapshot must be unchanged: %s", got)
			}
			if tc.tool == constants.ToolClaude {
				if got := snapshotArtifact(t, app, be, tc.tool, "main", "oauth_account"); got != identityBefore {
					t.Fatalf("main's recorded identity must be unchanged: %s", got)
				}
				if got := activeClaude(t, app); got != "side" {
					t.Fatalf("active must stay side, got %q", got)
				}
			}
			if tc.live(t, app) != live {
				t.Fatalf("the live login must be the one before the command: %s", tc.live(t, app))
			}
			for _, want := range []string{"kae account rename " + tc.tool + " main", "kae account rm " + tc.tool + " main", "kae add " + tc.tool + " <account>"} {
				if !strings.Contains(stderr, want) {
					t.Errorf("the refusal must name %q: %q", want, stderr)
				}
			}
			// Only a form that ran a login flow may say another account was picked in it.
			if mentions := strings.Contains(stderr, "login flow"); mentions == tc.noLogin {
				t.Errorf("login flow mentioned=%v for --no-login=%v: %q", mentions, tc.noLogin, stderr)
			}
			if !tc.noLogin && !strings.Contains(stderr, "another account may have been selected in the login flow") {
				t.Errorf("the login form must say another account may have been selected: %q", stderr)
			}
			for _, secret := range tc.leaks {
				if strings.Contains(out+stderr, secret) {
					t.Fatalf("output leaked %q: %q", secret, out+stderr)
				}
			}
		})
	}
}

// A snapshot without an identity record is compared through what else names its
// account: the digest in its metadata, the managed login's identity file and the
// recorded address. A refusal leaves the login before the command live and names a step
// that then lets the login in; the same person under another address, letter case or label is not stopped.
func TestAddIntoAnIdentitylessSnapshotAsksTheOtherRecords(t *testing.T) {
	const other = "other-uuid" // the login the user picks; claude/main is main-uuid's
	otherLogin := claudeOAuthAccount(other, other+"@example.com")
	anotherOrganization := strings.Replace(otherLogin, "org-1", "org-2", 1)
	const absent = "absent"
	withIDs := func(token, user string, hour int) string {
		return strings.Replace(claudeOAuthPayload(token, time.Date(2026, 6, 11, hour, 0, 0, 0, time.UTC)), `{"accessToken"`,
			`{"accountUuid":"`+user+`","organizationUuid":"org-1","scopes":["user:inference"],"accessToken"`, 1)
	}
	for _, tc := range []struct {
		name      string
		managed   string // the managed login's identity; "" is no managed login
		recorded  string // account.toml's identity
		digest    string // the account whose digest account.toml holds
		saved     string // the saved credential; "" is one without ids
		identity  string // the snapshot's identity record; "" is none
		live      string // the new credential; "" is one without ids
		record    string // the new identity record; "" is otherLogin
		given     string // --identity
		refused   string // the reason; "" is a capture
		noAddress bool   // the refusal does not name set-identity, which would not settle it
		login     bool   // also through the login flow
		again     string // the ids of the account that logging in again, the named step, signs in
	}{
		{name: "managed login of another account", login: true, managed: fixtureClaudeOAuth("main"), refused: "it is not the account the managed login of claude/main signs in as"},
		{name: "managed login of another account by the credential's ids", managed: fixtureClaudeOAuth("main"), live: withIDs(reloggedToken, other, 9), refused: "it is not the account the managed login of claude/main signs in as"},
		{name: "managed login of another account by the credential's ids alone", managed: fixtureClaudeOAuth("main"), live: withIDs(reloggedToken, other, 9), record: absent, refused: "it is not the account the managed login of claude/main signs in as", noAddress: true},
		{name: "managed login of another account beside an older identity record", managed: fixtureClaudeOAuth("main"), recorded: "main-uuid@example.com", live: withIDs(reloggedToken, other, 9), record: fixtureClaudeOAuth("main"), refused: "the login's credential and its identity record name different accounts", noAddress: true, again: "main-uuid"},
		{name: "digest of an older identity record", digest: "main", live: withIDs(reloggedToken, other, 9), record: fixtureClaudeOAuth("main"), refused: "the login's credential and its identity record name different accounts", noAddress: true, login: true, again: "main-uuid"},
		{name: "address of an older identity record", recorded: "main-uuid@example.com", live: withIDs(reloggedToken, other, 9), record: fixtureClaudeOAuth("main"), refused: "the login's credential and its identity record name different accounts", noAddress: true, again: "main-uuid"},
		{name: "older identity record beside the managed login of the same account", managed: otherLogin, live: withIDs(reloggedToken, other, 9), record: fixtureClaudeOAuth("main"), refused: "the login's credential and its identity record name different accounts", noAddress: true, again: other},
		{name: "older identity record beside the saved credential of the same account", saved: withIDs(mainToken, other, 3), live: withIDs(reloggedToken, other, 9), record: fixtureClaudeOAuth("main"), refused: "the login's credential and its identity record name different accounts", noAddress: true, again: other},
		{name: "older identity record beside the saved credential of its account", saved: withIDs(mainToken, "main-uuid", 3), live: withIDs(reloggedToken, other, 9), record: fixtureClaudeOAuth("main"), refused: "the login's credential and its identity record name different accounts", noAddress: true, again: "main-uuid"},
		{name: "older identity record that the snapshot holds too", identity: fixtureClaudeOAuth("main"), live: withIDs(reloggedToken, other, 9), record: fixtureClaudeOAuth("main"), refused: "the login's credential and its identity record name different accounts", noAddress: true, again: "main-uuid"},
		{name: "older identity record and nothing to compare", live: withIDs(reloggedToken, other, 9), record: fixtureClaudeOAuth("main"), refused: "the login's credential and its identity record name different accounts", noAddress: true, again: other},
		{name: "managed login of the same account", managed: otherLogin},
		{name: "managed login of the same account under an earlier address", managed: claudeOAuthAccount(other, "earlier@example.com"), recorded: "earlier@example.com"},
		{name: "managed login of the same user in another organization", managed: anotherOrganization, recorded: other + "@example.com", refused: "it is not the account the managed login of claude/main signs in as", noAddress: true},
		{name: "managed login that names nobody", managed: `{}`},
		{name: "managed login taken by another account", managed: fixtureClaudeOAuth("main"), recorded: other + "@example.com"},
		{name: "another address", recorded: "main-uuid@example.com", refused: "the identity recorded for claude/main is another address"},
		{name: "the same address in another case", recorded: "Other-UUID@example.com"},
		{name: "a label", recorded: "main login"},
		{name: "another address with --identity", login: true, recorded: "main-uuid@example.com", given: "you@example.com"},
		{name: "managed login taken by another account with --identity", managed: fixtureClaudeOAuth("main"), recorded: "main-uuid@example.com", given: other + "@example.com"},
		{name: "managed login of another account with an --identity of neither", managed: fixtureClaudeOAuth("main"), recorded: "main-uuid@example.com", given: "you@example.com", refused: "it is not the account the managed login of claude/main signs in as"},
		{name: "another address of the credential's own account", recorded: "main-uuid@example.com", saved: withIDs(mainToken, other, 3), live: withIDs(reloggedToken, other, 9)},
		{name: "another account's digest", digest: "main", refused: "it is not the account kae recorded when it captured claude/main", noAddress: true},
		{name: "the same account's digest", digest: "other", managed: fixtureClaudeOAuth("main")},
		{name: "the same account's digest and a credential of another organization", digest: "other", live: strings.Replace(withIDs(reloggedToken, other, 9), "org-1", "org-2", 1), refused: "it is not the account kae recorded when it captured claude/main", noAddress: true},
	} {
		forms := []string{"--no-login"}
		if tc.login {
			forms = append(forms, "login", "--restore")
		}
		for _, form := range forms {
			t.Run(tc.name+"/"+form, func(t *testing.T) {
				app := testApp(t, nil)
				creds := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
				writeFile(t, creds, cmp.Or(tc.saved, claudeOAuthPayload(mainToken, app.Now().Add(time.Hour))))
				if tc.identity != "" {
					writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), `{"oauthAccount":`+tc.identity+`}`)
				}
				mustExit(t, constants.ExitOK, runCaptureQuiet(t, app, "main"), "capture main")
				dir := app.Paths.AccountDir(constants.ToolClaude, "main")
				acc, _, err := account.Load(dir)
				if err != nil {
					t.Fatal(err)
				}
				acc.Identity = tc.recorded
				if tc.digest != "" {
					acc.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest([]byte(fixtureClaudeOAuth(tc.digest)))
				}
				if err := account.Save(dir, acc); err != nil {
					t.Fatal(err)
				}
				if tc.managed != "" {
					seedClaudeGenerationAs(t, app, "main", tc.managed, managedSourceFirst, true)
				}
				seedClaude(t, app, sideToken, "side-uuid")
				mustExit(t, constants.ExitOK, runCaptureQuiet(t, app, "side"), "capture side")

				login := func() {
					writeFile(t, creds, cmp.Or(tc.live, claudeOAuthPayload(reloggedToken, app.Now().Add(8*time.Hour))))
					identity := `{"oauthAccount":` + cmp.Or(tc.record, otherLogin) + `}`
					if tc.record == absent {
						identity = `{}`
					}
					writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), identity)
				}
				opts := commonOpts{Format: formatText, IdentityOverride: tc.given}
				be := testBackend(t, app)
				before, saved := claudeCreds(t, app), snapshotPayload(t, app, be, constants.ToolClaude, "main")
				var code int
				var stderr string
				if form == "--no-login" {
					login()
					before = claudeCreds(t, app)
					code, stderr = captureStderr(t, func() int {
						return runCapture(context.Background(), app, opts, constants.ToolClaude, "main")
					})
				} else {
					withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
						login()
						return 0, nil
					})
					code, stderr = captureStderr(t, func() int {
						return runLogin(context.Background(), app, opts, constants.ToolClaude, "main", form == "--restore")
					})
				}
				if tc.refused == "" {
					mustExit(t, constants.ExitOK, code, stderr)
					if got := snapshotPayload(t, app, be, constants.ToolClaude, "main"); !strings.Contains(got, reloggedToken) {
						t.Fatalf("the login must be captured: %s", got)
					}
					return
				}
				mustExit(t, constants.ExitUnsafeRefused, code, stderr)
				if got := snapshotPayload(t, app, be, constants.ToolClaude, "main"); got != saved {
					t.Errorf("main's snapshot changed: %s", got)
				}
				if got := claudeCreds(t, app); got != before {
					t.Errorf("the live login is not the one before the command: %s", got)
				}
				if got := activeClaude(t, app); got != "side" {
					t.Errorf("active = %q, want side", got)
				}
				reuse := []string{"kae add claude <account>", "kae account rename claude main", "kae account rm claude main"}
				want := append([]string{tc.refused}, reuse...)
				if tc.again != "" {
					want = []string{tc.refused, "kae add --restore claude main"}
					if slices.ContainsFunc(reuse, func(step string) bool { return strings.Contains(stderr, step) }) {
						t.Errorf("the refusal names a step that saves the two together: %q", stderr)
					}
				}
				for _, want := range want {
					if !strings.Contains(stderr, want) {
						t.Errorf("the refusal does not say %q: %q", want, stderr)
					}
				}
				if named := strings.Contains(stderr, "kae account set-identity claude main"); named == tc.noAddress {
					t.Errorf("set-identity named=%v: %q", named, stderr)
				}
				for _, pii := range []string{other, "main-uuid", "@example.com", "org-1", reloggedToken} {
					if strings.Contains(stderr, pii) {
						t.Errorf("the refusal leaked %q: %q", pii, stderr)
					}
				}
				// The step the refusal names lets the login in.
				if tc.again != "" {
					withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
						writeFile(t, creds, withIDs("again-token", tc.again, 10))
						writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), `{"oauthAccount":`+claudeOAuthAccount(tc.again, tc.again+"@example.com")+`}`)
						return 0, nil
					})
					code, stderr = captureStderr(t, func() int {
						return runLogin(context.Background(), app, opts, constants.ToolClaude, "main", true)
					})
					mustExit(t, constants.ExitOK, code, stderr)
					if got := snapshotPayload(t, app, be, constants.ToolClaude, "main"); !strings.Contains(got, "again-token") {
						t.Errorf("logging in again was not captured: %s", got)
					}
					return
				}
				if tc.noAddress {
					_, err = buildAccountRm(context.Background(), app, opts, constants.ToolClaude, "main", false)
				} else {
					_, err = buildAccountSetIdentity(app, opts, constants.ToolClaude, "main", other+"@example.com")
				}
				if err != nil {
					t.Fatal(err)
				}
				login()
				code, stderr = captureStderr(t, func() int {
					return runCapture(context.Background(), app, opts, constants.ToolClaude, "main")
				})
				mustExit(t, constants.ExitOK, code, stderr)
			})
		}
	}
}

// A snapshot that records no identity cannot disagree, so the capture proceeds
// (the recapture guards' semantics).
func TestAddIntoAnIdentitylessSnapshotIsAllowed(t *testing.T) {
	app := testApp(t, nil)
	seedClaudeOAuth(t, app, `{"accessToken":"`+mainToken+`","refreshToken":"r","expiresAt":1577836800000}`)
	mustExit(t, constants.ExitOK, runCaptureQuiet(t, app, "main"), "capture main without identity")
	withInteractive(t, claudeLoginAs(t, app, reloggedToken, "other-uuid", &[]string{}))
	code, stderr := captureStderr(t, func() int {
		return runLogin(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "main", false)
	})
	mustExit(t, constants.ExitOK, code, stderr)
	if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"); !strings.Contains(got, reloggedToken) {
		t.Fatalf("the login must be captured: %s", got)
	}
}

// A recorded identity that is not a record (`"oauthAccount": null`, the shape kae
// captures from a logged-out cache) names no account, so a live record is not
// refused against it: doctor's identity_record_invalid remedy repairs it, and the
// re-logins work. The reverse — a recorded record, a live non-record — is refused.
func TestAddOverARecordlessIdentity(t *testing.T) {
	const nullIdentity = `{"oauthAccount":null}`
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	for _, tc := range []struct {
		name     string
		recorded string // ~/.claude.json when main is captured
		run      func(t *testing.T, app *App) int
		code     int
	}{
		{
			name: "the doctor remedy, kae add --no-login", recorded: nullIdentity, code: constants.ExitOK,
			run: func(t *testing.T, app *App) int {
				// doctor names that exact command for this snapshot.
				var remedy string
				for _, c := range buildDoctor(ctx, app, constants.ToolClaude, doctorOptIns{}).Checks {
					if c.Code == constants.CheckIdentityRecordInvalid {
						remedy = c.Message.Error()
					}
				}
				if !strings.Contains(remedy, "kae add --no-login claude main") {
					t.Fatalf("doctor must name the --no-login remedy: %q", remedy)
				}
				writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"),
					claudeOAuthPayload(reloggedToken, app.Now().Add(8*time.Hour)))
				writeFile(t, filepath.Join(app.Env.Home, ".claude.json"),
					`{"oauthAccount":`+claudeOAuthAccount("main-uuid", "main-uuid@example.com")+`}`)
				code, _ := captureStderr(t, func() int { return runCapture(ctx, app, opts, constants.ToolClaude, "main") })
				return code
			},
		},
		{
			name: "kae add login flow", recorded: nullIdentity, code: constants.ExitOK,
			run: func(t *testing.T, app *App) int {
				withInteractive(t, claudeLoginAs(t, app, reloggedToken, "main-uuid", &[]string{}))
				code, _ := captureStderr(t, func() int { return runLogin(ctx, app, opts, constants.ToolClaude, "main", false) })
				return code
			},
		},
		{
			name: "global kae relogin", recorded: nullIdentity, code: constants.ExitOK,
			run: func(t *testing.T, app *App) int {
				withInteractive(t, claudeLoginAs(t, app, reloggedToken, "main-uuid", &[]string{}))
				code, _ := captureStderr(t, func() int { return runRelogin(ctx, app, opts, constants.ToolClaude) })
				return code
			},
		},
		{
			// docs/CLI.md: "a live login whose identity record is absent" is not refused.
			name: "a live login without an identity record", code: constants.ExitOK,
			recorded: `{"oauthAccount":` + claudeOAuthAccount("main-uuid", "main-uuid@example.com") + `}`,
			run: func(t *testing.T, app *App) int {
				writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"),
					claudeOAuthPayload(reloggedToken, app.Now().Add(8*time.Hour)))
				writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), `{}`)
				code, _ := captureStderr(t, func() int { return runCapture(ctx, app, opts, constants.ToolClaude, "main") })
				return code
			},
		},
		{
			name: "a recorded record against a live non-record", code: constants.ExitUnsafeRefused,
			recorded: `{"oauthAccount":` + claudeOAuthAccount("main-uuid", "main-uuid@example.com") + `}`,
			run: func(t *testing.T, app *App) int {
				writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"),
					claudeOAuthPayload(reloggedToken, app.Now().Add(8*time.Hour)))
				writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), nullIdentity)
				code, _ := captureStderr(t, func() int { return runCapture(ctx, app, opts, constants.ToolClaude, "main") })
				return code
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			chdirTemp(t)
			writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"),
				claudeOAuthPayload(mainToken, app.Now().Add(time.Hour)))
			writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), tc.recorded)
			mustExit(t, constants.ExitOK, runCaptureQuiet(t, app, "main"), "capture main")
			mustExit(t, tc.code, tc.run(t, app), tc.name)
			captured := strings.Contains(snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"), reloggedToken)
			if captured != (tc.code == constants.ExitOK) {
				t.Fatalf("captured=%v for exit %d", captured, tc.code)
			}
		})
	}
}

// With no live credential (a logout leaves only claude's identity cache) there is
// nothing to refuse against the snapshot: the capture is auth_missing, as for a new
// name.
func TestAddWithNoLiveCredentialIsAuthMissing(t *testing.T) {
	app := testApp(t, nil)
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"), `{}`)
	code, stderr := captureStderr(t, func() int {
		return runCapture(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "main")
	})
	mustExit(t, constants.ExitAuthMissing, code, stderr)
}

func TestGlobalLoginRemedyFollowsActiveness(t *testing.T) {
	for _, tc := range []struct {
		route  loginRoute
		en, ja string
		notEN  string
	}{
		// Where the managed relogin runs, a Claude account's remedy does not
		// depend on whether it is active.
		{loginRoute{active: true, managedClaude: true}, "run: kae relogin claude main", "再ログイン: kae relogin claude main", "--restore"},
		{loginRoute{active: false, managedClaude: true}, "run: kae relogin claude main", "再ログイン: kae relogin claude main", "--restore"},
		// Elsewhere it names the global login, chosen by active-ness.
		{loginRoute{active: true}, "run: kae relogin claude (captures", "再ログイン: kae relogin claude", "--restore"},
		{loginRoute{active: false}, "run: kae add --restore claude main", "kae add --restore claude main を実行", "kae relogin claude main"},
	} {
		m := globalLoginRemedy(constants.ToolClaude, "main", tc.route)
		if !strings.Contains(m.Error(), tc.en) || strings.Contains(m.Error(), tc.notEN) {
			t.Errorf("route=%+v: %q", tc.route, m.Error())
		}
		func() {
			l10ntest.UseJapanese(t)
			if got := l10n.Render(m); !strings.Contains(got, tc.ja) {
				t.Errorf("route=%+v ja: %q", tc.route, got)
			}
		}()
	}
}

// A live copy worse than the existing snapshot is not captured over it: nothing
// backs up a snapshot, so the overwrite could not be undone. Each path is a row.
func TestAddRefusesALiveCopyWorseThanTheSnapshot(t *testing.T) {
	const tombstone = `{"accessToken":"","refreshToken":"","expiresAt":0}`
	for _, tc := range []struct {
		name    string
		noLogin bool
	}{
		{name: "--no-login", noLogin: true},
		{name: "login flow leaving a tombstone"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
			be := testBackend(t, app)
			snapBefore := snapshotPayload(t, app, be, constants.ToolClaude, "main")
			var code int
			var stderr string
			if tc.noLogin {
				seedClaudeOAuth(t, app, tombstone)
				code, stderr = captureStderr(t, func() int {
					return runCapture(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "main")
				})
			} else {
				withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
					seedClaudeOAuth(t, app, tombstone)
					return 0, nil
				})
				code, stderr = captureStderr(t, func() int {
					return runLogin(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "main", false)
				})
				if got := claudeCreds(t, app); !strings.Contains(got, mainToken) {
					t.Fatalf("the pre-login login must be restored: %s", got)
				}
			}
			mustExit(t, constants.ExitUnsafeRefused, code, stderr)
			if got := snapshotPayload(t, app, be, constants.ToolClaude, "main"); got != snapBefore {
				t.Fatalf("the usable snapshot must be unchanged: %s", got)
			}
			if !strings.Contains(stderr, "needs a re-login while snapshot claude/main still holds a usable one") ||
				!strings.Contains(stderr, "kae relogin claude") {
				t.Errorf("the refusal must say why and name the re-login: %q", stderr)
			}
			if strings.Contains(stderr, mainToken) {
				t.Fatal("a credential reached the output")
			}
		})
	}
}

// When the login that captures an account again leaves a worse copy, its refusal names
// that login once more where the capture records no identity: the managed re-login, which
// the refusal names otherwise, stops for want of that identity.
func TestRefusedRecaptureNamesTheCaptureNotTheManagedRelogin(t *testing.T) {
	for _, tc := range []struct {
		name, target       string
		recorded           bool
		recapture, relogin []string
	}{
		{name: "inactive", target: "side", recapture: []string{"kae", "add", "--restore", "claude", "side"}},
		{name: "active", target: "main", recapture: []string{"kae", "relogin", "claude"}},
		{name: "recorded identity", target: "side", recorded: true, relogin: claudeReloginArgv("side")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			assumeClaudeManagedLogins(app)
			captureClaudeAt(t, app, "side", sideToken, app.Now().Add(time.Hour))
			captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
			if !tc.recorded {
				dropSavedClaudeIdentity(t, app, tc.target)
			}
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				writeFile(t, filepath.Join(app.Env.Home, ".claude.json"), claudeIdentityFile(tc.target+"-uuid"))
				seedClaudeOAuth(t, app, `{"accessToken":"","refreshToken":"","expiresAt":0}`)
				return 0, nil
			})
			code, out, _ := captureBoth(t, func() int {
				return runLogin(t.Context(), app, commonOpts{Format: formatJSON}, constants.ToolClaude, tc.target, false)
			})
			mustExit(t, constants.ExitUnsafeRefused, code, out)
			report := decodeReport[errorReport](t, out, "error_report")
			var recapture []string
			if report.Recapture != nil {
				recapture = report.Recapture.Command
			}
			named := strings.Join(append(slices.Clone(tc.recapture), tc.relogin...), " ")
			if !slices.Equal(recapture, tc.recapture) || !strings.Contains(report.Message, "still holds a usable one") ||
				!strings.Contains(report.Message, "run: "+named) ||
				!tc.recorded && strings.Contains(report.Message, claudeReloginCommand(tc.target)) {
				t.Errorf("the refusal must name %q: %s", named, out)
			}
		})
	}
}

// A newer live copy of the same account is still captured.
func TestAddCapturesANewerLiveCopy(t *testing.T) {
	app := testApp(t, nil)
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"),
		claudeOAuthPayload(reloggedToken, app.Now().Add(8*time.Hour)))
	mustExit(t, constants.ExitOK, runCaptureQuiet(t, app, "main"), "capture newer main")
	if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"); !strings.Contains(got, reloggedToken) {
		t.Fatalf("the newer copy must be captured: %s", got)
	}
}

// An auto-detected name comes from the email's local part. A second login landing
// on an existing name is refused when it is another account (two accounts with
// one local part); `kae add --restore <tool>` landing on the active account keeps
// the new login live, since the previous login is that account's own older copy.
func TestAddAutoNamedSecondLogin(t *testing.T) {
	for _, tc := range []struct {
		name    string
		uuid    string
		restore bool
		code    int
	}{
		{name: "another account under the same name", uuid: "second-uuid", code: constants.ExitUnsafeRefused},
		{name: "the active account with --restore", uuid: "first-uuid", restore: true, code: constants.ExitOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			ctx := context.Background()
			opts := commonOpts{Format: formatText}
			login := func(uuid, token string) func(context.Context, []string, string, ...string) (int, error) {
				return func(context.Context, []string, string, ...string) (int, error) {
					writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"),
						claudeOAuthPayload(token, app.Now().Add(8*time.Hour)))
					writeFile(t, filepath.Join(app.Env.Home, ".claude.json"),
						`{"oauthAccount":`+claudeOAuthAccount(uuid, "you@example.com")+`}`)
					return 0, nil
				}
			}
			withInteractive(t, login("first-uuid", mainToken))
			code, out, stderr := captureBoth(t, func() int { return runLogin(ctx, app, opts, constants.ToolClaude, "", false) })
			mustExit(t, constants.ExitOK, code, stderr)
			if !strings.Contains(out, "claude/you") {
				t.Fatalf("the fixture must auto-name the account you: %q", out)
			}
			snapBefore := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "you")
			seedClaudeOAuth(t, app, `{"accessToken":"","refreshToken":"","expiresAt":0}`)

			withInteractive(t, login(tc.uuid, reloggedToken))
			code, out, stderr = captureBoth(t, func() int { return runLogin(ctx, app, opts, constants.ToolClaude, "", tc.restore) })
			mustExit(t, tc.code, code, stderr)
			snapshot := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "you")
			if tc.code != constants.ExitOK {
				if snapshot != snapBefore {
					t.Fatalf("the first account's snapshot must be unchanged: %s", snapshot)
				}
				if strings.Contains(claudeCreds(t, app), reloggedToken) {
					t.Fatal("the live login must be restored to the pre-login one")
				}
				return
			}
			if !strings.Contains(claudeCreds(t, app), reloggedToken) || !strings.Contains(snapshot, reloggedToken) {
				t.Fatalf("the new login must stay live and be captured: %s", claudeCreds(t, app))
			}
			if !strings.Contains(out, "new login stays live") || activeClaude(t, app) != "you" {
				t.Fatalf("must say so and keep the account active: %q", out)
			}
		})
	}
}

// Inside a bound directory (or an isolated home) the login flow would write
// into the store kae's own variable names, so kae add refuses before anything,
// also after the global-scope masking `kae add` applies. --no-login reads the
// masked, real store and is not refused.
func TestAddLoginRefusesKaeIsolationInTheShell(t *testing.T) {
	env := map[string]string{}
	app := testApp(t, env)
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	env["CLAUDE_CONFIG_DIR"] = app.Paths.SharedDir("abcdef0123456789", constants.ToolClaude)
	app.applyGlobalScope()
	backups := backupCount(t, app)
	ran := false
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		ran = true
		return 0, nil
	})
	code, stderr := captureStderr(t, func() int {
		return runLogin(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "main", false)
	})
	mustExit(t, constants.ExitUsage, code, stderr)
	if ran || backupCount(t, app) != backups {
		t.Fatalf("nothing may run or be backed up: ran=%v", ran)
	}
	for _, want := range []string{"CLAUDE_CONFIG_DIR", "kae relogin claude"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("the refusal must name %q: %q", want, stderr)
		}
	}
	mustExit(t, constants.ExitOK, runCaptureQuiet(t, app, "main"), "--no-login reads the real store")
}
