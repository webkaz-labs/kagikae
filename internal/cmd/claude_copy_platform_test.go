package cmd

// Where kae cannot enroll a managed Claude login (any platform but macOS), a claude
// switch and a claude kae run -s copy the saved login, as every other tool does, and
// never name a login in the user settings (docs/CLI.md § kae use Semantics). These
// tests use testApp's linux platform as it is: no managed login fixture.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
)

func TestClaudeManagedLoginPlatformIsMacOS(t *testing.T) {
	for goos, want := range map[string]bool{"darwin": true, "linux": false, "windows": false} {
		app := &App{}
		app.Env.GOOS = goos
		if got := app.claudeManagedLoginPlatform(); got != want {
			t.Errorf("%s: claudeManagedLoginPlatform = %v, want %v", goos, got, want)
		}
	}
}

// prepareClaudeUserSettingsDir gives the real home user settings that name no login,
// which a reference switch would write.
func prepareClaudeUserSettingsDir(t *testing.T, app *App) {
	t.Helper()
	writeFile(t, app.claudeUserSettingsPath(), `{"theme":"dark"}`)
}

// wantNoClaudeReference fails t if the user settings name a login or the state
// records the real home's reference.
func wantNoClaudeReference(t *testing.T, app *App, settingsBefore string) {
	t.Helper()
	if got := readFile(t, app.claudeUserSettingsPath()); got != settingsBefore {
		t.Errorf("the user settings changed: %s, was %s", got, settingsBefore)
	}
	wantClaudeSettingsRef(t, app, claudeUserSettingsRef{}, "a copying switch")
	st, err := app.loadState()
	if err != nil {
		t.Fatal(err)
	}
	if record, ok := st.ClaudeManagedBindings[constants.ClaudeManagedBindingRealHome]; ok {
		t.Errorf("the state records a real-home reference: %+v", record)
	}
}

func TestUseClaudeCopiesTheSavedLoginWithoutManagedLogins(t *testing.T) {
	app := claudeCapturedApp(t) // no managed login
	prepareClaudeUserSettingsDir(t, app)
	if app.claudeManagedLoginPlatform() {
		t.Fatal("the fixture must run on a platform without managed logins")
	}
	ctx := context.Background()
	creds := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
	identityFile := filepath.Join(app.Env.Home, ".claude.json")
	settings := readFile(t, app.claudeUserSettingsPath())
	credsBefore, identityBefore := readFile(t, creds), readFile(t, identityFile)

	code, out, stderr := captureBoth(t, func() int {
		return runSwitch(ctx, app, commonOpts{Format: formatJSON, DryRun: true}, constants.ToolClaude, "main")
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	var report switchReport
	if err := json.Unmarshal([]byte(out), &report); err != nil || len(report.Results) != 1 {
		t.Fatalf("not a one-result switch report: %v: %s", err, out)
	}
	res := report.Results[0]
	if res.Driver != constants.DriverClaudeFilePatch {
		t.Errorf("driver = %q, want %s", res.Driver, constants.DriverClaudeFilePatch)
	}
	pointers := []string{}
	for _, a := range res.Actions {
		pointers = append(pointers, a.Target+"#"+a.Pointer)
	}
	joined := strings.Join(pointers, " ")
	for _, want := range []string{".credentials.json#/claudeAiOauth", ".claude.json#/oauthAccount"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the preview does not write %s: %s", want, joined)
		}
	}
	if strings.Contains(joined, "settings.json") {
		t.Errorf("the preview writes the user settings: %s", joined)
	}
	if readFile(t, creds) != credsBefore || readFile(t, identityFile) != identityBefore {
		t.Error("a dry-run wrote the global login")
	}

	code, out, stderr = captureBoth(t, func() int {
		return runSwitch(ctx, app, commonOpts{Format: formatText}, constants.ToolClaude, "main")
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	if got := readFile(t, creds); !strings.Contains(got, "mainToken") {
		t.Errorf("the switch did not copy main's login: %s", got)
	}
	if got := readFile(t, identityFile); !strings.Contains(got, "main-uuid") || !strings.Contains(got, `"projects"`) {
		t.Errorf("the switch did not patch main's /oauthAccount alone: %s", got)
	}
	wantNoClaudeReference(t, app, settings)
	st, err := app.loadState()
	if err != nil || st.Active[constants.ToolClaude] != "main" {
		t.Fatalf("main is not active: %+v %v", st, err)
	}
}

func TestRunSharedClaudeCopiesTheSavedLoginWithoutManagedLogins(t *testing.T) {
	withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
		f := newRunClaudeFixture(t, env) // side is live; no managed login
		if f.app.claudeManagedLoginPlatform() {
			t.Fatal("the fixture must run on a platform without managed logins")
		}
		prepareClaudeUserSettingsDir(t, f.app)
		settings := readFile(t, f.app.claudeUserSettingsPath())
		before := env.readLive()

		code, out, stderr, got := f.run(t, commonOpts{Format: formatText}, []string{"claude"}, nil)
		mustExit(t, constants.ExitOK, code, out+stderr)
		if !got.started {
			t.Fatal("the child did not start")
		}
		if !strings.Contains(got.during, mainToken) {
			t.Errorf("the child did not run on main's copied login:\n%s", got.during)
		}
		for _, arg := range got.args {
			if arg == "--settings" {
				t.Errorf("the child got --settings: %q", got.args)
			}
		}
		if v, ok := envValue(got.env, claudeadapter.EnvSecureStorageDir); ok {
			t.Errorf("the child's %s = %q, want it unset", claudeadapter.EnvSecureStorageDir, v)
		}
		if after := env.readLive(); after != before {
			t.Errorf("the run did not put the live login back:\n%s\nwas\n%s", after, before)
		}
		wantNoClaudeReference(t, f.app, settings)
	})
}

// A copying claude run -s marks its child's run in the shared selection, open while
// the child runs and closed after the restore: an ordinary Claude alive then may
// adopt the copied login, so its statusline is not attributed to the selection.
func TestRunSharedClaudeCopyMarksATemporaryRun(t *testing.T) {
	withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
		f := newRunClaudeFixture(t, env) // side is live; no managed login
		app := f.app
		base, tick := app.Now(), 0
		app.Now = func() time.Time { tick++; return base.Add(time.Duration(tick) * time.Second) }
		code, out := captureStdout(t, func() int {
			return runSwitch(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "side")
		})
		mustExit(t, constants.ExitOK, code, out)
		st, err := app.loadState()
		if err != nil || st.ClaudeSharedSelection == nil {
			t.Fatalf("the switch recorded no shared selection: %+v %v", st, err)
		}

		var during []state.ClaudeTemporaryRun
		code, out, stderr, _ := f.run(t, commonOpts{Format: formatText}, []string{"claude"}, func() {
			st, err := app.loadState()
			if err != nil || st.ClaudeSharedSelection == nil {
				t.Fatalf("the selection is gone while the child runs: %v", err)
			}
			during = slices.Clone(st.ClaudeSharedSelection.Temporary)
		})
		mustExit(t, constants.ExitOK, code, out+stderr)
		if len(during) != 1 || !during[0].To.IsZero() {
			t.Fatalf("while the child runs the temporary runs are %+v, want one open run", during)
		}
		st, err = app.loadState()
		if err != nil || st.ClaudeSharedSelection == nil {
			t.Fatalf("the selection is gone after the run: %v", err)
		}
		runs := st.ClaudeSharedSelection.Temporary
		if len(runs) != 1 || runs[0].To.IsZero() || !runs[0].From.Equal(during[0].From) {
			t.Fatalf("after the run the temporary runs are %+v, want the run closed", runs)
		}

		// An ordinary Claude started inside the run is not attributed to side.
		started := runs[0].From
		_, reader, reason := claudeDirectStatuslineAccount(t.Context(), app.Paths, app.Env, 42, runs[0].To.Add(time.Hour),
			func(context.Context, int) claudeLaunchTime { return claudeLaunchTime{earliest: started} }, nil)
		if reader != nil {
			reader.Release()
		}
		if reason != constants.ClaudeLaunchReasonStartUnverified {
			t.Errorf("a Claude started during the run gives reason %q, want %s", reason, constants.ClaudeLaunchReasonStartUnverified)
		}
	})
}

// A copying claude run -s started in a bound directory takes that directory's
// CLAUDE_CONFIG_DIR and CLAUDE_SECURESTORAGE_CONFIG_DIR out of the child's
// environment, so the child reads the global login the run copies in, and its
// KAE_CLAUDE_RUN_ACCOUNT scope matches the environment the child gets.
func TestRunSharedClaudeCopyTakesTheBindingsVariablesOut(t *testing.T) {
	withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
		f := newRunClaudeFixture(t, env) // no managed login
		app := f.app
		// The binding's mise fragment exported these into the caller's shell, which
		// kae and the child inherit.
		exported := map[string]string{
			isolationEnvVar(constants.ToolClaude):  app.Paths.SharedDir("0123456789abcdef", constants.ToolClaude),
			credentialEnvVar(constants.ToolClaude): app.Paths.CredStoreDir(constants.ToolClaude, "main"),
		}
		for key, dir := range exported {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv(key, dir)
		}
		getenv, lookup := app.Env.Getenv, app.Env.LookupEnv
		app.Env.Getenv = func(key string) string {
			if value, ok := exported[key]; ok {
				return value
			}
			return getenv(key)
		}
		app.Env.LookupEnv = func(key string) (string, bool) {
			if value, ok := exported[key]; ok {
				return value, true
			}
			return lookup(key)
		}
		var child []string
		saved := runner.RunInteractive
		t.Cleanup(func() { runner.RunInteractive = saved })
		runner.RunInteractive = func(_ context.Context, req runner.Request) (int, error) {
			child = req.Env
			return 0, nil
		}
		code, out, stderr := captureBoth(t, func() int {
			return runRun(context.Background(), app, commonOpts{Format: formatText}, runModeShared, constants.ToolClaude, "main", []string{"claude"})
		})
		mustExit(t, constants.ExitOK, code, out+stderr)
		if child == nil {
			t.Fatal("the child did not start")
		}
		childGetenv := func(key string) string {
			for _, entry := range child {
				if name, value, ok := strings.Cut(entry, "="); ok && name == key {
					return value
				}
			}
			return ""
		}
		for key := range exported {
			if v := childGetenv(key); v != "" {
				t.Errorf("the child's %s = %q, want it unset", key, v)
			}
		}
		if account := claudeRunChild(childGetenv); account != "main" {
			t.Errorf("the child's %s = %q does not match its environment", constants.EnvKaeClaudeRunAccount, childGetenv(constants.EnvKaeClaudeRunAccount))
		}
	})
}

// A copying claude run -s for the account that was already active leaves the login
// its child refreshed live: claude's refresh token rotates single-use, so the
// pre-child copy the restore would put back can no longer refresh. Every other row is
// restored as usual: a later deadline is not evidence of whose login it is, a recorded
// copy kae cannot order or one that was absent must come back as it was, a child that
// refreshed nothing has nothing to keep, and a login that was not this account's
// before the run (another account active, or one signed in outside kae) is put back
// (docs/CREDENTIAL-RULES.md § A restore is not unconditional).
func TestRunSharedClaudeCopyKeepsTheActiveAccountsRefreshedLogin(t *testing.T) {
	ctx, opts := context.Background(), commonOpts{Format: formatText}
	// mainActive is the usual fixture: main and side captured, main switched to.
	mainActive := func(t *testing.T, env targetRecaptureEnv) runClaudeFixture {
		f := newRunClaudeFixture(t, env) // no managed login
		code, out := captureStdout(t, func() int { return runSwitch(ctx, f.app, opts, constants.ToolClaude, "main") })
		mustExit(t, constants.ExitOK, code, out)
		return f
	}
	for _, tc := range []struct {
		name string
		// fixture builds the home the run starts from; mainActive when nil.
		fixture func(t *testing.T, env targetRecaptureEnv) runClaudeFixture
		// before changes the live store after the fixture, before the run.
		before func(t *testing.T, env targetRecaptureEnv, now time.Time)
		// The child leaves a credential for token naming credUUID and an identity
		// record naming idUUID live; an empty token leaves the live store alone.
		token, credUUID, idUUID string
		kept                    bool
		// declined is a stderr fragment the recapture's refusal prints.
		declined string
	}{
		{name: "the child refreshed the active account", token: refreshedToken, credUUID: "main-uuid", idUUID: "main-uuid", kept: true},
		{name: "the child logged in as another account", token: claudeOutsideToken, credUUID: "other-uuid", idUUID: "other-uuid"},
		{
			name:  "another account's credential under a record that still names main",
			token: claudeOutsideToken, credUUID: "other-uuid", idUUID: "main-uuid",
			declined: "probably logged in again outside kae",
		},
		{
			name: "a recorded copy kae cannot order",
			before: func(_ *testing.T, env targetRecaptureEnv, _ time.Time) {
				env.setLive(liveClaude(mainToken, "main-uuid", time.Time{}, time.Time{}), "main-uuid")
			},
			token: refreshedToken, credUUID: "main-uuid", idUUID: "main-uuid",
		},
		{
			name: "a backup that recorded no credential",
			before: func(t *testing.T, env targetRecaptureEnv, _ time.Time) {
				if err := os.Remove(filepath.Join(env.app.Env.Home, ".claude", ".credentials.json")); err != nil {
					t.Fatal(err)
				}
			},
			token: refreshedToken, credUUID: "main-uuid", idUUID: "main-uuid",
		},
		{name: "the child refreshed nothing"},
		{
			// Signed in outside kae after the switch: the backup records that login,
			// and the live identity after the child names main, not it.
			name: "another account signed in outside kae before the run",
			before: func(_ *testing.T, env targetRecaptureEnv, now time.Time) {
				env.setLive(liveClaude(claudeOutsideToken, "other-uuid", now.Add(time.Hour), now.Add(20*24*time.Hour)), "other-uuid")
			},
			token: refreshedToken, credUUID: "main-uuid", idUUID: "main-uuid",
		},
		{
			// main's snapshot records side's identity beside main's credential, and side
			// is active: the live identity after the child agrees with the backup, so
			// only the account active before the run tells the two apart.
			name: "a snapshot whose recorded identity names the account active before",
			fixture: func(t *testing.T, env targetRecaptureEnv) runClaudeFixture {
				app, now := env.app, env.app.Now()
				for _, acc := range []struct{ name, token, credUUID string }{
					{"main", mainToken, "main-uuid"}, {"side", sideToken, "side-uuid"},
				} {
					env.setLive(liveClaude(acc.token, acc.credUUID, now.Add(2*time.Hour), now.Add(27*24*time.Hour)), "side-uuid")
					code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, constants.ToolClaude, acc.name) })
					mustExit(t, constants.ExitOK, code, out)
				}
				code, out := captureStdout(t, func() int { return runSwitch(ctx, app, opts, constants.ToolClaude, "side") })
				mustExit(t, constants.ExitOK, code, out)
				return runClaudeFixture{env: env, app: app}
			},
			token: refreshedToken, credUUID: "main-uuid", idUUID: "side-uuid",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withTargetRecaptureEnv(t, false, func(env targetRecaptureEnv) {
				fixture := tc.fixture
				if fixture == nil {
					fixture = mainActive
				}
				f := fixture(t, env)
				app := f.app
				if app.claudeManagedLoginPlatform() {
					t.Fatal("the fixture must run on a platform without managed logins")
				}
				creds := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
				now := app.Now()
				if tc.before != nil {
					tc.before(t, env, now)
				}
				before := readFileOrAbsent(t, creds)
				code, out, stderr, got := f.run(t, opts, []string{"claude"}, func() {
					if tc.token != "" {
						env.setLive(liveClaude(tc.token, tc.credUUID, now.Add(3*time.Hour), now.Add(27*24*time.Hour)), tc.idUUID)
					}
				})
				mustExit(t, constants.ExitOK, code, out+stderr)
				if !slices.Equal(got.args, []string{"claude"}) {
					t.Fatalf("the child got %q, want [claude]", got.args)
				}
				if !strings.Contains(got.during, mainToken) {
					t.Fatalf("the child did not run on main's copied login:\n%s", got.during)
				}
				live := readFileOrAbsent(t, creds)
				warned := strings.Contains(stderr, "was already the active account")
				restored := strings.Contains(stderr, "previous auth state restored")
				if tc.kept {
					if !strings.Contains(live, tc.token) {
						t.Errorf("the restore wrote the pre-child copy over the login the child refreshed: %s", live)
					}
					if !warned || restored {
						t.Errorf("want the kept login reported and no restore claimed: %q", stderr)
					}
					if snap := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"); !strings.Contains(snap, tc.token) {
						t.Errorf("main's snapshot did not recapture the refreshed login: %s", snap)
					}
					return
				}
				// The restore writes the recorded pointer back, not the file byte for byte,
				// so compare which login each side holds.
				putBack := tc.token == "" || !strings.Contains(live, tc.token)
				for _, token := range []string{mainToken, sideToken, claudeOutsideToken} {
					if token != tc.token && strings.Contains(before, token) != strings.Contains(live, token) {
						putBack = false
					}
				}
				if !putBack {
					t.Errorf("the pre-child login was not put back:\n%s\nwas\n%s", live, before)
				}
				if warned || !restored {
					t.Errorf("want the restore reported and no login kept: %q", stderr)
				}
				if tc.declined != "" && !strings.Contains(stderr, tc.declined) {
					t.Errorf("the recapture did not decline: %q", stderr)
				}
			})
		})
	}
}

// The skip as a **set**, asserted for both orderings of a copied claude and codex plan:
// the command-level test above presents them in one order only, and a `continue`
// mistakenly written as `break` is invisible whenever the skipped tool comes last.
func TestToolsToRestoreSkipsTheSupersededToolInEitherOrder(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	credsPath := filepath.Join(app.Env.Home, ".claude", ".credentials.json")

	captureClaudeAt(t, app, "main", mainToken, expiryIn(app, 2*time.Hour))
	seedCodex(t, app, "codex-main-token")
	code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "codex", "main") })
	mustExit(t, constants.ExitOK, code, out)

	be := testBackend(t, app)
	claudePlan, err := app.planTool(ctx, constants.ToolClaude, "main")
	if err != nil {
		t.Fatal(err)
	}
	codexPlan, err := app.planTool(ctx, constants.ToolCodex, "main")
	if err != nil {
		t.Fatal(err)
	}
	st, err := app.loadState()
	if err != nil {
		t.Fatal(err)
	}
	st.Active[constants.ToolClaude] = "main"
	st.Active[constants.ToolCodex] = "main"
	meta, err := app.createBackup(ctx, be, []toolPlan{claudePlan, codexPlan}, st, "run")
	if err != nil {
		t.Fatal(err)
	}
	// Only claude's live copy moves past what the backup recorded, so only claude may be
	// skipped, whichever position it holds in the slice.
	writeFile(t, credsPath, claudeOAuthPayload(refreshedToken, expiryIn(app, 3*time.Hour)))

	for _, order := range [][]toolPlan{{claudePlan, codexPlan}, {codexPlan, claudePlan}} {
		t.Run(order[0].Tool+"-first", func(t *testing.T) {
			var restore map[string]bool
			_, stderr := captureStderr(t, func() int {
				restore = app.toolsToRestore(ctx, be, meta, order, map[string]bool{constants.ToolClaude: true, constants.ToolCodex: true})
				return 0
			})
			if restore[constants.ToolClaude] || !restore[constants.ToolCodex] || len(restore) != 1 {
				t.Fatalf("want codex alone restored, got %v (%s)", restore, stderr)
			}
		})
	}
}

// Where kae cannot enroll a managed login, the refusal for an account without one
// names no re-login, which would not enroll one there, and says where one is enrolled.
func TestManagedLoginRefusalOffMacOSNamesNoRelogin(t *testing.T) {
	app := testApp(t, nil)
	errs := []error{
		app.claudeManagedLoginRequiredHere(t.Context(), "side"),
		app.claudeManagedLoginMissingHere(t.Context(), constants.ExitAuthMissing, "side"),
	}
	check := func(lang, text, macOS string) {
		t.Helper()
		if strings.Contains(text, "kae relogin") || !strings.Contains(text, macOS) {
			t.Errorf("%s: %q", lang, text)
		}
	}
	for _, err := range errs {
		check("en", l10n.Render(err), "only on macOS")
	}
	t.Run("ja", func(t *testing.T) {
		l10ntest.UseJapanese(t)
		for _, err := range errs {
			check("ja", l10n.Render(err), "macOS だけ")
		}
	})
	if got := jsonReasonOf(t, app.claudeManagedLoginRequiredHere(t.Context(), "side")); got != constants.ReloginReasonManagedLoginRequired {
		t.Errorf("reason %q, want %s", got, constants.ReloginReasonManagedLoginRequired)
	}
}

func jsonReasonOf(t *testing.T, err error) string {
	t.Helper()
	_, out := captureStdout(t, func() int { return finish(commonOpts{Format: formatJSON}, err) })
	return jsonReason(t, out)
}
