package cmd

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const (
	appWarnWithheld         = "kae: warning: A ChatGPT app opened by kae is running, so kae did not restart ChatGPT. Quit the shared ChatGPT app yourself, then run kae app open codex."
	appWarnRelaunchWithheld = "kae: warning: codex: the ChatGPT app quit, but a ChatGPT app opened by kae is running now, so kae did not open it again. To open it, run kae app open codex."
)

// TestUseSendsNothingWhileAnAppOfKaeRuns: macOS cannot address one of two copies
// of an app, so a switch neither quits nor opens ChatGPT beside one kae opened.
func TestUseSendsNothingWhileAnAppOfKaeRuns(t *testing.T) {
	for _, tc := range []struct {
		name     string
		opts     commonOpts
		terminal bool
		lock     string                               // the app's lock; "" names this process
		setup    func(*testing.T, *App, codexAppHome) // in place of a lock
	}{
		{name: "yes", opts: commonOpts{Yes: true, Format: formatJSON}},
		{name: "on a terminal", opts: commonOpts{Format: formatText}, terminal: true},
		{name: "dry run", opts: commonOpts{Yes: true, DryRun: true, Format: formatJSON}},
		{name: "kae cannot tell which process it is", opts: commonOpts{Yes: true, Format: formatJSON}, lock: "host"},
		{name: "kae cannot look", opts: commonOpts{Yes: true, Format: formatJSON}, setup: func(t *testing.T, app *App, home codexAppHome) {
			if err := os.RemoveAll(home.dir); err != nil {
				t.Fatal(err)
			}
			root := app.Paths.AppHomeRoot(constants.ToolCodex)
			if err := os.Remove(root); err != nil {
				t.Fatal(err)
			}
			writeFile(t, root, "")
		}},
		{name: "another kae is starting it", opts: commonOpts{Yes: true, Format: formatJSON}, setup: func(t *testing.T, app *App, _ codexAppHome) {
			holdCodexAppLock(t, app)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResidentFixture(t)
			chatgpt := f.withChatGPT(t)
			home := createTestCodexAppHome(t, f.app, "side")
			switch {
			case tc.setup != nil:
				tc.setup(t, f.app, home)
			case tc.lock == "":
				markCodexAppRunning(t, home.dir)
			default:
				linkCodexAppLock(t, home.dir, tc.lock)
			}
			var term *fakeTerminal
			if tc.terminal {
				term = f.answering("y\n")
			}
			stdout, stderr := f.use(t, context.Background(), tc.opts, constants.ToolCodex, "main")
			chatgpt.wantCalls(t, "query")
			requireLines(t, stderr, appWarnWithheld)
			if strings.Contains(stderr, "kae will") || term != nil && term.out.Len() != 0 {
				t.Errorf("kae announced or asked for a quit: %s", stderr)
			}
			if tc.opts.Format == formatJSON {
				wantAppResidents(t, stdout, "switch_report", constants.ResidentObservedRunning, constants.ResidentOutcomeWarned)
			}
		})
	}
}

// holdCodexAppLock takes side's app lock as another kae command would.
func holdCodexAppLock(t *testing.T, app *App) {
	t.Helper()
	held, err := app.acquireCodexAppLock("side")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(held.Release)
}

// readerFunc runs a side effect at the moment the user answers.
type readerFunc func([]byte) (int, error)

func (r readerFunc) Read(p []byte) (int, error) { return r(p) }

func TestUseChecksForAnAppOfKaeUntilTheRelaunch(t *testing.T) {
	t.Run("opened before the answer", func(t *testing.T) {
		f := newResidentFixture(t)
		chatgpt := f.withChatGPT(t)
		home := createTestCodexAppHome(t, f.app, "side")
		term := f.answering("")
		answer := strings.NewReader("y\n")
		term.in = readerFunc(func(p []byte) (int, error) {
			if answer.Len() == 2 {
				markCodexAppRunning(t, home.dir)
			}
			return answer.Read(p)
		})
		_, stderr := f.use(t, context.Background(), commonOpts{Format: formatText}, constants.ToolCodex, "main")
		chatgpt.wantCalls(t, "query")
		requireLines(t, stderr, appWarnWithheld)
	})
	t.Run("opened during the quit", func(t *testing.T) {
		f := newResidentFixture(t)
		chatgpt := f.withChatGPT(t)
		home := createTestCodexAppHome(t, f.app, "side")
		chatgpt.onQuit = func() { markCodexAppRunning(t, home.dir) }
		_, stderr := f.use(t, context.Background(), commonOpts{Yes: true, Format: formatText}, constants.ToolCodex, "main")
		chatgpt.wantCalls(t, "query", "query", "quit", "query")
		requireLines(t, stderr, appWarnRelaunchWithheld)
	})
	t.Run("being started during the quit", func(t *testing.T) {
		f := newResidentFixture(t)
		chatgpt := f.withChatGPT(t)
		chatgpt.onQuit = func() { holdCodexAppLock(t, f.app) }
		_, stderr := f.use(t, context.Background(), commonOpts{Yes: true, Format: formatText}, constants.ToolCodex, "main")
		chatgpt.wantCalls(t, "query", "query", "quit", "query")
		requireLines(t, stderr, appWarnRelaunchWithheld)
	})
	t.Run("closed app", func(t *testing.T) {
		f := newResidentFixture(t)
		chatgpt := f.withChatGPT(t)
		createTestCodexAppHome(t, f.app, "side")
		// A lock file that nobody holds any more.
		held, err := f.app.acquireCodexAppLock("side")
		if err != nil {
			t.Fatal(err)
		}
		held.Release()
		f.use(t, context.Background(), commonOpts{Yes: true, Format: formatText}, constants.ToolCodex, "main")
		chatgpt.wantRelaunched(t, 0)
	})
}

// TestCommandsRefuseTheCodexHomeOfAnApp runs kae as a terminal inside the app
// does: CODEX_HOME names the app home, whose login is a copy.
func TestCommandsRefuseTheCodexHomeOfAnApp(t *testing.T) {
	outside, _ := codexAppFixture(t)
	home := createTestCodexAppHome(t, outside, "side")
	login := string(codexAppFixtureLogin(officialQuotaFixtureUser, outside.Now().Add(72*time.Hour), ""))
	writeFile(t, filepath.Join(home.home(), codexSharedAuthFile), login)
	outside.Config.Profiles = map[string]config.Profile{"side": {Accounts: map[string]string{constants.ToolCodex: "side"}}}
	chdirTemp(t)
	saved := snapshotPayload(t, outside, testBackend(t, outside), constants.ToolCodex, "side")
	fails := runner.Default
	runner.Default = noSubprocess{t}
	t.Cleanup(func() { runner.Default = fails })

	refused := func(t *testing.T, codexHome string, args []string) {
		t.Helper()
		inside := testAppAtHome(outside.Env.Home, map[string]string{"CODEX_HOME": codexHome})
		inside.Config = outside.Config
		code, stdout, stderr := captureBoth(t, func() int { return root(args, func(string) *App { return inside }) })
		mustExit(t, constants.ExitUnsafeRefused, code, stdout+stderr)
		if !strings.Contains(stderr, "outside that app") {
			t.Errorf("stderr = %q", stderr)
		}
		if got := snapshotPayload(t, outside, testBackend(t, outside), constants.ToolCodex, "side"); got != saved {
			t.Error("the saved login changed")
		}
		if got := readFile(t, filepath.Join(codexHome, codexSharedAuthFile)); got != login {
			t.Error("the app's login changed")
		}
	}
	for _, args := range [][]string{
		{"use", "codex", "side"},
		{"use", "codex", "side", "--dry-run"},
		{"use", "side"},
		{"use", "--auto", "-P", "side"},
		{"use", "-i", "codex", "side"},
		{"add", "codex", "side"},
		{"add", "--no-login", "codex", "side"},
		{"relogin"},
		{"relogin", "codex"},
		{"relogin", "codex", "side"},
		{"relogin", "codex", "side", "--dry-run"},
		{"relogin", "codex", "side", "--device-code"},
		{"relogin", "codex", "side", "--browser-login", "prepare"},
		{"relogin", "codex", "side", "--browser-login", "prepare", "--scope", "global"},
		{"relogin", "codex", "side", "--verify-browser"},
		{"run", "-s", "codex", "side", "--", "true"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) { refused(t, home.home(), args) })
	}

	for _, args := range [][]string{
		{"relogin", "--due", "--dry-run"},
		{"relogin", "--automatic", "status"},
		{"relogin", "codex", "side", "--setup-browser", "--dry-run"},
		{"relogin", "claude", "side", "--dry-run"},
	} {
		inside := testAppAtHome(outside.Env.Home, map[string]string{"CODEX_HOME": home.home()})
		inside.Config = outside.Config
		_, stdout, stderr := captureBoth(t, func() int { return root(args, func(string) *App { return inside }) })
		if strings.Contains(stdout+stderr, "outside that app") {
			t.Errorf("%q is refused: %s", args, stderr)
		}
	}

	inside := testAppAtHome(outside.Env.Home, map[string]string{"CODEX_HOME": home.home()})
	if err := inside.refuseInsideLoginCopy(constants.ToolClaude); err != nil {
		t.Errorf("a claude command is refused too: %v", err)
	}
	if inside.kaeManagedHomeKind(home.home()) != "" || inside.realToolHome(constants.ToolCodex) != filepath.Join(outside.Env.Home, ".codex") {
		t.Error("the app home counts as a bound directory or as the user's own Codex home")
	}

	// The apps moved to another disk behind a link while one of them ran.
	root := outside.Paths.AppHomeRoot(constants.ToolCodex)
	moved := moveBehindLink(t, root)
	for _, args := range [][]string{
		{"use", "codex", "side"},
		{"add", "--no-login", "codex", "alt"},
		{"relogin", "codex", "side"},
	} {
		t.Run("behind a link: "+strings.Join(args, " "), func(t *testing.T) {
			refused(t, filepath.Join(moved, filepath.Base(home.dir), codexAppHomeDir), args)
		})
	}
}

// moveBehindLink moves dir away, leaves a link in its place and returns where it
// went.
func moveBehindLink(t *testing.T, dir string) string {
	t.Helper()
	away, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(away, filepath.Base(dir))
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, dir); err != nil {
		t.Fatal(err)
	}
	return moved
}

// TestAppHomesBehindALinkAreRefused: kae creates no app home below a link, so it
// uses none there either, and cannot say that none of them runs.
func TestAppHomesBehindALinkAreRefused(t *testing.T) {
	for _, linked := range []string{"apps", "apps/codex"} {
		t.Run(linked, func(t *testing.T) {
			app, chatGPT := codexAppFixture(t)
			createTestCodexAppHome(t, app, "side")
			moveBehindLink(t, filepath.Join(app.Paths.DataDir, linked))
			for _, args := range [][]string{{"list"}, {"open", "codex", "side"}, {"open", "codex", "side", "--dry-run"}, {"rm", "codex", "side", "--yes"}} {
				code, stdout, stderr := runApp(t, app, args...)
				mustExit(t, constants.ExitUnsafeRefused, code, stdout+stderr)
			}
			if len(chatGPT.opens) != 0 || len(app.runningCodexApps()) == 0 {
				t.Errorf("%d opens, running apps %v", len(chatGPT.opens), app.runningCodexApps())
			}
		})
	}
}

// noSubprocess fails a test that starts any program.
type noSubprocess struct{ t *testing.T }

func (n noSubprocess) Run(_ context.Context, req runner.Request) runner.Result {
	n.t.Errorf("ran %s %q", req.Name, req.Args)
	return runner.Result{Code: 1}
}

func (n noSubprocess) Launch(_ context.Context, req runner.Request) (int, error) {
	n.t.Errorf("launched %s %q", req.Name, req.Args)
	return 1, io.EOF
}

// TestCaptureKeepsARefreshToken: whatever path a login copy takes into the
// user's own Codex home, it does not replace the login it was made from.
func TestCaptureKeepsARefreshToken(t *testing.T) {
	user := officialQuotaFixtureUser
	for _, tc := range []struct {
		name         string
		saved, live  string // refresh tokens
		exit         int
		keepsPayload bool
	}{
		{name: "a copy over a renewable login", saved: "saved-canary", live: "", exit: constants.ExitUnsafeRefused, keepsPayload: true},
		{name: "a renewable login over another", saved: "saved-canary", live: "live-canary"},
		{name: "a copy over a copy", saved: "", live: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			seedCodexAppAccount(t, app, "side", user, codexAppFixtureLogin(user, app.Now().Add(time.Hour), tc.saved))
			saved := snapshotPayload(t, app, testBackend(t, app), constants.ToolCodex, "side")
			writeFile(t, filepath.Join(app.Env.Home, ".codex", codexSharedAuthFile), string(codexAppFixtureLogin(user, app.Now().Add(2*time.Hour), tc.live)))
			code, stdout, stderr := captureBoth(t, func() int {
				return runCapture(t.Context(), app, commonOpts{Format: formatText}, constants.ToolCodex, "side")
			})
			mustExit(t, tc.exit, code, stdout+stderr)
			if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolCodex, "side"); (got == saved) != tc.keepsPayload {
				t.Errorf("kept the saved login = %v", got == saved)
			}
			if strings.Contains(stdout+stderr, "canary") {
				t.Error("a token was printed")
			}
		})
	}
}

func TestAccountCommandsAccountForTheApp(t *testing.T) {
	app, _ := codexAppFixture(t)
	opts := commonOpts{Format: formatText}
	home := createTestCodexAppHome(t, app, "side")
	for _, dryRun := range []bool{true, false} {
		opts.DryRun = dryRun
		if _, err := buildAccountRm(t.Context(), app, opts, constants.ToolCodex, "side", true); exitOf(err) != constants.ExitUnsafeRefused || !strings.Contains(err.Error(), "kae app rm codex side") {
			t.Fatalf("account rm (dry run %v) = %v", dryRun, err)
		}
	}
	// Opened between the first look and the locks.
	app.beforeAccountMutationLocksForTest = func() {
		if err := os.Rename(home.dir+"-aside", home.dir); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(home.dir, home.dir+"-aside"); err != nil {
		t.Fatal(err)
	}
	if _, err := buildAccountRm(t.Context(), app, opts, constants.ToolCodex, "side", true); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("account rm of an app made meanwhile = %v", err)
	}
	app.beforeAccountMutationLocksForTest = nil
	if _, found, err := account.Load(app.Paths.AccountDir(constants.ToolCodex, "side")); err != nil || !found {
		t.Fatalf("a refused removal removed the account: %v", err)
	}

	// An open app goes on under the new name, in the same place.
	markCodexAppRunning(t, home.dir)
	if _, err := buildAccountRename(t.Context(), app, opts, constants.ToolCodex, "side", "alt"); err != nil {
		t.Fatal(err)
	}
	if renamed := onlyCodexAppHome(t, app); renamed.record.Account != "alt" || renamed.dir != home.dir {
		t.Fatalf("after the rename = %+v", renamed)
	}
	// Another account cannot take a name whose app is still there.
	seedCodexAppAccount(t, app, "side", officialQuotaFixtureUser, codexAppFixtureLogin(officialQuotaFixtureUser, app.Now().Add(time.Hour), "saved-canary"))
	if err := os.RemoveAll(app.Paths.AccountDir(constants.ToolCodex, "alt")); err != nil {
		t.Fatal(err)
	}
	if _, err := buildAccountRename(t.Context(), app, opts, constants.ToolCodex, "side", "alt"); exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("rename onto a name with an app = %v", err)
	}
}

func TestDoctorReportsAppsThatNeedTheUser(t *testing.T) {
	user := officialQuotaFixtureUser
	copyFor := func(in time.Duration) func(*testing.T, *App, codexAppHome) {
		return func(t *testing.T, app *App, home codexAppHome) {
			t.Helper()
			writeFile(t, filepath.Join(home.home(), codexSharedAuthFile), string(codexAppFixtureLogin(user, app.Now().Add(in), "")))
		}
	}
	running := func(in time.Duration) func(*testing.T, *App, codexAppHome) {
		return func(t *testing.T, app *App, home codexAppHome) {
			t.Helper()
			copyFor(in)(t, app, home)
			markCodexAppRunning(t, home.dir)
		}
	}
	for _, tc := range []struct {
		name  string
		setup func(*testing.T, *App, codexAppHome)
		want  string // "" is no finding
	}{
		{name: "closed with an old copy", setup: copyFor(-time.Hour)},
		{name: "open with the current copy", setup: running(48 * time.Hour)},
		{name: "open with an older copy", setup: running(time.Hour), want: "run kae app open codex side"},
		{name: "open and expired everywhere", setup: func(t *testing.T, app *App, home codexAppHome) {
			seedCodexAppAccount(t, app, "side", user, codexAppFixtureLogin(user, app.Now().Add(-time.Minute), "saved-canary"))
			running(-time.Hour)(t, app, home)
		}, want: "run kae relogin codex side --device-code, then run kae app open codex side"},
		{name: "open and expired, with a shared-config login", setup: func(t *testing.T, app *App, home codexAppHome) {
			shareCodexLogin(t, app, "saved", app.Now().Add(-time.Minute))
			running(-time.Hour)(t, app, home)
		}, want: "To renew it, run kae relogin codex side, then run kae app open codex side"},
		{name: "open with the secret store unreadable", setup: func(t *testing.T, app *App, home codexAppHome) {
			running(-time.Hour)(t, app, home)
			app.backendForTest = failingGetBackend{testBackend(t, app)}
		}, want: "from the secret store"},
		{name: "signed out", setup: func(t *testing.T, _ *App, home codexAppHome) { markCodexAppRunning(t, home.dir) }},
		{name: "signed in there", setup: func(t *testing.T, app *App, home codexAppHome) {
			writeFile(t, filepath.Join(home.home(), codexSharedAuthFile), string(codexAppFixtureLogin(user, app.Now().Add(time.Hour), "app-canary")))
		}, want: "has its own login"},
		{name: "open to other users", setup: func(t *testing.T, _ *App, home codexAppHome) {
			if err := os.Chmod(home.userData(), 0o755); err != nil { //nolint:gosec // the state under test
				t.Fatal(err)
			}
		}, want: "user-data"},
		{name: "removal left", setup: func(t *testing.T, _ *App, home codexAppHome) {
			if err := os.Rename(home.dir, filepath.Join(filepath.Dir(home.dir), codexAppRemovingPrefix+filepath.Base(home.dir))); err != nil {
				t.Fatal(err)
			}
		}, want: "did not finish"},
		{name: "record unreadable", setup: func(t *testing.T, _ *App, home codexAppHome) {
			writeFile(t, filepath.Join(home.dir, codexAppRecordFile), "{}")
		}, want: codexAppRecordFile},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, _ := codexAppFixture(t)
			tc.setup(t, app, createTestCodexAppHome(t, app, "side"))
			var found []adapter.Check
			for _, check := range buildDoctor(t.Context(), app, constants.ToolCodex, doctorOptIns{}).Checks {
				if check.Code == constants.CheckChatGPTApp {
					found = append(found, check)
				}
			}
			if tc.want == "" && len(found) != 0 || tc.want != "" && (len(found) != 1 || found[0].Status != constants.StatusWarn || !strings.Contains(found[0].Message.Error(), tc.want)) {
				t.Errorf("findings = %v, want %q", found, tc.want)
			}
		})
	}
}
