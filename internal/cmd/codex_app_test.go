package cmd

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// fakeChatGPTs answers osascript and open for ChatGPT apps that run side by
// side. An open of an app home leaves the lock the app would, naming this test.
type fakeChatGPTs struct {
	t          *testing.T
	pids       []int // every running copy
	queryFails bool
	onQuery    func()
	front      string   // what macOS answers when asked for a copy's window
	fronted    []string // the process ids it was asked for
	openCode   int
	neverStart bool
	opens      [][]string
	openEnv    []string
}

func (a *fakeChatGPTs) Run(ctx context.Context, req runner.Request) runner.Result {
	return runnertest.Answer(ctx, req, func(_ context.Context, name string, args ...string) (string, string, int) {
		if name != "osascript" {
			a.t.Errorf("unexpected program %s %q", name, args)
			return "", "", 1
		}
		if a.queryFails {
			return "", "failed", 1
		}
		if a.onQuery != nil {
			a.onQuery()
		}
		if args[len(args)-1] == chatGPTBundleID && slices.Contains(args, "JavaScript") {
			out := "pids"
			for _, pid := range a.pids {
				out += " " + strconv.Itoa(pid)
			}
			return out + "\n", "", 0
		}
		if len(args) > 2 && args[len(args)-2] == chatGPTBundleID {
			a.fronted = append(a.fronted, args[len(args)-1])
			return a.front + "\n", "", 0
		}
		return strconv.FormatBool(len(a.pids) > 0) + "\n", "", 0
	}, nil)
}

func (a *fakeChatGPTs) Launch(_ context.Context, req runner.Request) (int, error) {
	if req.Name != "open" {
		a.t.Errorf("unexpected launch %s", req.Name)
	}
	a.opens = append(a.opens, slices.Clone(req.Args))
	a.openEnv = req.Env
	for _, arg := range req.Args {
		if data, ok := strings.CutPrefix(arg, "--user-data-dir="); ok && a.openCode == 0 && !a.neverStart {
			markCodexAppRunning(a.t, filepath.Dir(data))
			a.pids = append(a.pids, os.Getpid())
		}
	}
	return a.openCode, nil
}

// codexAppFixture is an App on the darwin path with codex/side saved and the
// user's own Codex settings.
func codexAppFixture(t *testing.T) (*App, *fakeChatGPTs) {
	t.Helper()
	app := testApp(t, nil)
	app.desktopGOOS = "darwin"
	app.desktopApps = func(adapter.ResidentHolder) []string { return []string{chatGPTBundleID} }
	app.sleepForTest = func(time.Duration) {}
	writeFile(t, filepath.Join(app.Env.Home, ".codex", codexSharedConfigFile), codexAppFixtureConfig)
	seedCodexAppAccount(t, app, "side", officialQuotaFixtureUser,
		codexAppFixtureLogin(officialQuotaFixtureUser, app.Now().Add(48*time.Hour), "saved-canary"))
	fake := &fakeChatGPTs{t: t}
	saved := runner.Default
	runner.Default = fake
	t.Cleanup(func() { runner.Default = saved })
	return app, fake
}

// shareCodexLogin gives side a shared-config login that ends at expires. With
// grant "saved" it is the saved login's own, as the first kae run codex leaves
// it, with another one it can be renewed.
func shareCodexLogin(t *testing.T, app *App, grant string, expires time.Time) {
	t.Helper()
	seedCodexAppAccount(t, app, "side", officialQuotaFixtureUser, runningCodexLoginFixture(app.Now(), expires, "saved", "saved-canary"))
	home := app.codexSharedRunHome("side")
	writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
	writeFile(t, filepath.Join(home, codexSharedAuthFile), string(runningCodexLoginFixture(app.Now(), expires, grant, grant+"-canary")))
}

func runApp(t *testing.T, app *App, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	code, stdout, stderr = captureBoth(t, func() int {
		return cmdApp(t.Context(), args, func(string) *App { return app })
	})
	for _, out := range []string{stdout, stderr} {
		if strings.Contains(out, "canary") || strings.Contains(out, "eyJ") || strings.Contains(out, officialQuotaFixtureUser) || strings.Contains(out, officialQuotaFixtureWorkspace) {
			t.Errorf("kae app %q printed part of a login: %s", args, out)
		}
	}
	return code, stdout, stderr
}

func onlyCodexAppHome(t *testing.T, app *App) codexAppHome {
	t.Helper()
	homes, err := app.codexAppHomes(t.Context())
	if err != nil || len(homes) != 1 {
		t.Fatalf("app homes = %+v, %v", homes, err)
	}
	return homes[0]
}

func TestAppOpenStartsTheAppOnItsOwnHome(t *testing.T) {
	app, chatGPT := codexAppFixture(t)
	// Written out here, so that one dropped from kae's list is missed.
	for _, name := range []string{
		"CODEX_HOME", "CODEX_SQLITE_HOME", "CODEX_ELECTRON_USER_DATA_PATH", "CODEX_REVOKE_TOKEN_URL_OVERRIDE",
		"OPENAI_API_KEY", "CODEX_API_KEY", "CODEX_ACCESS_TOKEN", "OPENAI_BASE_URL",
	} {
		t.Setenv(name, "env-canary")
	}
	code, stdout, stderr := runApp(t, app, "open", "codex", "side")
	mustExit(t, constants.ExitOK, code, stderr)
	if stdout != "Opened ChatGPT for codex/side\n" || !strings.Contains(stderr, "works in the app until") ||
		!strings.Contains(stderr, "the conversations of every codex account") || strings.Contains(stderr, "Another ChatGPT") || strings.Contains(stderr, "new copy") {
		t.Errorf("stdout %q, stderr %q", stdout, stderr)
	}
	home := onlyCodexAppHome(t, app)
	want := []string{
		"-n", "-b", chatGPTBundleID,
		"--env", "CODEX_HOME=" + home.home(),
		"--env", "CODEX_ELECTRON_USER_DATA_PATH=" + home.userData(),
		"--env", "CODEX_REVOKE_TOKEN_URL_OVERRIDE=https://127.0.0.1:9/kae-no-revoke",
		"--args", "--user-data-dir=" + home.userData(),
	}
	if len(chatGPT.opens) != 1 || !reflect.DeepEqual(chatGPT.opens[0], want) {
		t.Errorf("open argv = %q, want %q", chatGPT.opens, want)
	}
	for _, entry := range chatGPT.openEnv {
		if strings.Contains(entry, "canary") {
			t.Errorf("open inherits %q", entry)
		}
	}
	if login := readFile(t, filepath.Join(home.home(), codexSharedAuthFile)); strings.Contains(login, "canary") || !strings.Contains(login, `"refresh_token":""`) {
		t.Error("the app's login is not the copy without a refresh token")
	}
	if readFile(t, filepath.Join(app.Env.Home, ".codex", codexSharedConfigFile)) != codexAppFixtureConfig {
		t.Error("the user's config.toml changed")
	}

	// Again, while it is open: same home, same launch, nothing rewritten.
	writeFile(t, filepath.Join(app.Env.Home, ".codex", codexSharedConfigFile), "model = \"changed\"\n")
	code, stdout, stderr = runApp(t, app, "open", "codex", "side", "--json")
	mustExit(t, constants.ExitOK, code, stderr)
	validateReport(t, stdout, "app_open_report")
	report := decodeReport[appOpenReportWire](t, stdout, "app_open_report")
	if !report.AlreadyRunning || !report.Opened || report.LoginCopy != "kept" || report.Config != "kept" || stderr != "" {
		t.Errorf("second open = %+v, stderr %q", report, stderr)
	}
	if len(chatGPT.opens) != 2 || !reflect.DeepEqual(chatGPT.opens[1], want) {
		t.Errorf("second open argv = %q", chatGPT.opens)
	}
	config := filepath.Join(home.home(), codexSharedConfigFile)
	if strings.Contains(readFile(t, config), "changed") {
		t.Error("kae rewrote the settings of a running app")
	}

	// Closed and opened again: it gets the settings that changed.
	if err := os.Remove(filepath.Join(home.userData(), codexAppSingletonLock)); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = runApp(t, app, "open", "codex", "side")
	mustExit(t, constants.ExitOK, code, stderr)
	if !strings.Contains(stderr, codexAppPreviousConfig) || !strings.Contains(readFile(t, config), "changed") {
		t.Errorf("settings after the app was closed: stderr %q", stderr)
	}
}

type appOpenReportWire struct {
	SchemaVersion   int       `json:"schema_version"`
	Tool            string    `json:"tool"`
	AccessExpiresAt time.Time `json:"access_expires_at"`
	DryRun          bool      `json:"dry_run"`
	Account         string    `json:"account"`
	AlreadyRunning  bool      `json:"already_running"`
	Opened          bool      `json:"opened"`
	LoginCopy       string    `json:"login_copy"`
	Config          string    `json:"config"`
	Warnings        []string  `json:"warnings"`
}

func TestAppOpenWarnings(t *testing.T) {
	enabled := true
	for _, tc := range []struct {
		name       string
		maintained bool
		grant      string // of the shared-config login; "" is none
		lasts      time.Duration
		keeps      time.Duration // the app's own copy lasts this long
		other      bool
		queryFails bool
		want       []string
		absent     []string
	}{
		{name: "maintained", maintained: true, grant: "own", lasts: 48 * time.Hour, absent: []string{"works in the app until", "Another ChatGPT"}},
		{name: "maintained and near its end", maintained: true, grant: "own", lasts: time.Hour, want: []string{"unless login maintenance renews it"}},
		{
			name: "maintained with a longer copy in the app", maintained: true, grant: "own", lasts: time.Hour, keeps: 2 * time.Hour,
			want: []string{"unless login maintenance renews it"},
		},
		{name: "not maintained", grant: "own", lasts: 48 * time.Hour, want: []string{"kae relogin --automatic enable"}},
		{
			name: "maintained, only added", maintained: true, lasts: 48 * time.Hour,
			want:   []string{"cannot renew the logins of codex/side", "Each time one expires, run kae run codex side, quit Codex, run kae relogin codex side --device-code, then run kae app open codex side"},
			absent: []string{"renews it first"},
		},
		{
			name: "maintained, with the saved login's own grant", maintained: true, grant: "saved", lasts: time.Hour,
			want:   []string{"cannot renew the login of codex/side", "To continue after that, run kae relogin codex side, then"},
			absent: []string{"renews it first", "kae run codex"},
		},
		{name: "regular app open", maintained: true, lasts: 48 * time.Hour, other: true, want: []string{"openai/codex#67064", "quitting one app can quit the other too"}},
		{name: "instances unknown", maintained: true, lasts: 48 * time.Hour, queryFails: true, absent: []string{"Another ChatGPT"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, chatGPT := codexAppFixture(t)
			seedCodexAppAccount(t, app, "side", officialQuotaFixtureUser,
				codexAppFixtureLogin(officialQuotaFixtureUser, app.Now().Add(tc.lasts), "saved-canary"))
			if tc.grant != "" {
				shareCodexLogin(t, app, tc.grant, app.Now().Add(tc.lasts))
			}
			if tc.maintained {
				app.Config.AutomaticLoginMaintenance = &enabled
			}
			if tc.keeps != 0 {
				home := createTestCodexAppHome(t, app, "side")
				writeFile(t, filepath.Join(home.home(), codexSharedAuthFile), string(codexAppFixtureLogin(officialQuotaFixtureUser, app.Now().Add(tc.keeps), "")))
			}
			if tc.other {
				chatGPT.pids = []int{4242}
			}
			chatGPT.queryFails = tc.queryFails
			code, stdout, stderr := runApp(t, app, "open", "codex", "side", "--json")
			mustExit(t, constants.ExitOK, code, stdout+stderr)
			report := decodeReport[appOpenReportWire](t, stdout, "app_open_report")
			got := strings.Join(report.Warnings, "\n")
			if want := app.Now().Add(max(tc.lasts, tc.keeps)); !report.AccessExpiresAt.Equal(want) ||
				strings.Contains(got, "works in the app until") && !strings.Contains(got, "until "+localMinute(want)) {
				t.Errorf("the login ends %s, reported as %s: %s", want, report.AccessExpiresAt, got)
			}
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("warnings lack %q: %s", want, got)
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(got, absent) {
					t.Errorf("warnings have %q: %s", absent, got)
				}
			}
		})
	}
}

func TestAppOpenRefusals(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*testing.T, *App, *fakeChatGPTs)
		args  []string
		exit  int
		want  string
		lacks string
		opens int
	}{
		{name: "another tool", args: []string{"open", "claude", "side"}, exit: constants.ExitUnsupported, want: "codex accounts only"},
		{name: "an account kae does not have", args: []string{"open", "codex", "main"}, exit: constants.ExitNotFound, want: "codex/main"},
		{name: "the account's name in another case", args: []string{"open", "codex", "SIDE"}, exit: constants.ExitNotFound, want: "codex/SIDE"},
		{
			name: "not macOS", args: []string{"open", "codex", "side"}, exit: constants.ExitUnsupported, want: "macOS only",
			setup: func(_ *testing.T, app *App, _ *fakeChatGPTs) { app.desktopGOOS = "linux" },
		},
		{
			name: "expired", args: []string{"open", "codex", "side"}, exit: constants.ExitAuthMissing, want: "To renew it, run kae run codex side, quit Codex, run kae relogin codex side --device-code, then retry.",
			setup: func(t *testing.T, app *App, _ *fakeChatGPTs) {
				seedCodexAppAccount(t, app, "side", officialQuotaFixtureUser, codexAppFixtureLogin(officialQuotaFixtureUser, app.Now().Add(-time.Minute), "saved-canary"))
			},
		},
		{
			name: "expired, with a shared-config login", args: []string{"open", "codex", "side"}, exit: constants.ExitAuthMissing, want: "To renew it, run kae relogin codex side, then retry.",
			setup: func(t *testing.T, app *App, _ *fakeChatGPTs) {
				shareCodexLogin(t, app, "own", app.Now().Add(-time.Minute))
			},
		},
		{
			name: "an API key", args: []string{"open", "codex", "side"}, exit: constants.ExitUnsupported, want: "kae add --restore codex side",
			setup: func(t *testing.T, app *App, _ *fakeChatGPTs) {
				seedCodexAppAccount(t, app, "side", officialQuotaFixtureUser, []byte(`{"auth_mode":"apikey","OPENAI_API_KEY":"saved-canary"}`))
			},
		},
		{
			name: "the secret store cannot be read", args: []string{"open", "codex", "side"}, exit: constants.ExitSecretStore, want: "from the secret store", lacks: "relogin",
			setup: func(t *testing.T, app *App, _ *fakeChatGPTs) {
				app.backendForTest = failingGetBackend{testBackend(t, app)}
			},
		},
		{
			name: "no secret store", args: []string{"open", "codex", "side"}, exit: constants.ExitSecretStore, lacks: "relogin",
			setup: func(_ *testing.T, app *App, _ *fakeChatGPTs) {
				app.Config.Security.SecretBackend = secret.BackendKeychain
			},
		},
		{
			name: "ChatGPT is not installed", args: []string{"open", "codex", "side"}, exit: constants.ExitError, want: "Check that it is installed", opens: 1,
			setup: func(_ *testing.T, _ *App, chatGPT *fakeChatGPTs) { chatGPT.openCode = 1 },
		},
		{
			name: "the app does not start", args: []string{"open", "codex", "side"}, exit: constants.ExitError, want: "did not start", opens: 1,
			setup: func(_ *testing.T, _ *App, chatGPT *fakeChatGPTs) { chatGPT.neverStart = true },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, chatGPT := codexAppFixture(t)
			if tc.setup != nil {
				tc.setup(t, app, chatGPT)
			}
			code, stdout, stderr := runApp(t, app, tc.args...)
			mustExit(t, tc.exit, code, stdout+stderr)
			if !strings.Contains(stderr, tc.want) || tc.lacks != "" && strings.Contains(stderr, tc.lacks) || len(chatGPT.opens) != tc.opens {
				t.Errorf("stderr %q, %d opens", stderr, len(chatGPT.opens))
			}
			if homes, err := app.codexAppHomes(t.Context()); err != nil || len(homes) != tc.opens {
				t.Errorf("app homes after the refusal = %d, %v", len(homes), err)
			}
		})
	}
}

func TestAppOpenLeavesTheAppsOwnLogin(t *testing.T) {
	app, chatGPT := codexAppFixture(t)
	code, _, stderr := runApp(t, app, "open", "codex", "side")
	mustExit(t, constants.ExitOK, code, stderr)
	path := filepath.Join(onlyCodexAppHome(t, app).home(), codexSharedAuthFile)
	own := string(codexAppFixtureLogin(officialQuotaFixtureUser, app.Now().Add(time.Hour), "app-canary"))
	writeFile(t, path, own)
	for _, args := range [][]string{{"open", "codex", "side"}, {"open", "codex", "side", "--dry-run"}} {
		code, _, stderr = runApp(t, app, args...)
		mustExit(t, constants.ExitUnsafeRefused, code, stderr)
		if !strings.Contains(stderr, "kae app rm codex side") || readFile(t, path) != own || len(chatGPT.opens) != 1 {
			t.Errorf("%q: stderr %q, %d opens", args, stderr, len(chatGPT.opens))
		}
	}
}

func TestAppDryRunsWriteNothing(t *testing.T) {
	app, chatGPT := codexAppFixture(t)
	code, stdout, stderr := runApp(t, app, "open", "codex", "side", "--dry-run", "--json")
	mustExit(t, constants.ExitOK, code, stderr)
	validateReport(t, stdout, "app_open_report")
	if report := decodeReport[appOpenReportWire](t, stdout, "app_open_report"); !report.DryRun || report.AlreadyRunning || !report.Opened || report.LoginCopy != "created" || report.Config != "copied" {
		t.Errorf("report = %+v", report)
	}
	if _, err := os.Lstat(app.Paths.AppsDir()); !os.IsNotExist(err) || len(chatGPT.opens) != 0 {
		t.Errorf("dry run made %v, %d opens", err, len(chatGPT.opens))
	}
}

func TestAppOpenShared(t *testing.T) {
	self := os.Getpid()
	for _, tc := range []struct {
		name       string
		own        string // the lock of an app kae opened
		starting   bool   // another kae command holds that app's lock
		pids       []int
		queryFails bool
		births     []string // of the shared app, one per read; "" cannot be read
		front      string
		exit       int
		opens      [][]string
		running    bool
		fronted    bool // macOS was asked, and the app came to the front
		asked      bool // macOS was asked, and the app stayed behind
	}{
		{name: "nothing open", opens: [][]string{{"-b", chatGPTBundleID}}},
		{name: "the shared app is open", pids: []int{4242}, opens: [][]string{{"-b", chatGPTBundleID}}, running: true},
		{name: "only kae's app is open", own: fmt.Sprintf("host-%d", self), pids: []int{self}, opens: [][]string{{"-n", "-b", chatGPTBundleID}}},
		{name: "both are open", own: fmt.Sprintf("host-%d", self), pids: []int{self, 4242}, births: []string{"9.1"}, front: "front", running: true, fronted: true},
		{name: "both are open and the shared app stays behind", own: fmt.Sprintf("host-%d", self), pids: []int{self, 4242}, births: []string{"9.1"}, front: "behind", running: true, asked: true},
		{name: "another process took the id of the shared app", own: fmt.Sprintf("host-%d", self), pids: []int{self, 4242}, births: []string{"9.1", "9.1", "9.2"}, front: "front", running: true, asked: true},
		{name: "the start of the shared app cannot be read", own: fmt.Sprintf("host-%d", self), pids: []int{self, 4242}, births: []string{""}, front: "front", running: true},
		{name: "two apps are not kae's", own: fmt.Sprintf("host-%d", self), pids: []int{self, 4242, 4243}, births: []string{"9.1"}, front: "front", running: true},
		{name: "kae's app is open and macOS does not answer", own: fmt.Sprintf("host-%d", self), pids: []int{self}, queryFails: true, exit: constants.ExitUnsafeRefused},
		{name: "another kae is starting an app", starting: true, exit: constants.ExitLockBusy},
		{name: "kae cannot read which process is its app", own: "host", pids: []int{self}, exit: constants.ExitUnsafeRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, chatGPT := codexAppFixture(t)
			t.Setenv("CODEX_HOME", "/env-canary")
			if tc.own != "" {
				linkCodexAppLock(t, createTestCodexAppHome(t, app, "side").dir, tc.own)
			}
			if tc.starting {
				holdCodexAppLock(t, app)
			}
			chatGPT.pids, chatGPT.queryFails, chatGPT.front = tc.pids, tc.queryFails, tc.front
			reads := 0
			app.processBirthForTest = func(pid int) (string, error) {
				if pid != 4242 {
					t.Errorf("read the start of process %d", pid)
				}
				birth := tc.births[min(reads, len(tc.births)-1)]
				if reads++; birth == "" {
					return "", os.ErrNotExist
				}
				return birth, nil
			}
			code, predicted, stderr := runApp(t, app, "open", "codex", "--dry-run", "--json")
			mustExit(t, tc.exit, code, predicted+stderr)
			if len(chatGPT.opens)+len(chatGPT.fronted) != 0 {
				t.Fatalf("dry run opened %q, fronted %q", chatGPT.opens, chatGPT.fronted)
			}
			code, stdout, stderr := runApp(t, app, "open", "codex", "--json")
			mustExit(t, tc.exit, code, stdout+stderr)
			if !reflect.DeepEqual(chatGPT.opens, tc.opens) {
				t.Errorf("opens = %q, want %q", chatGPT.opens, tc.opens)
			}
			var fronted []string
			if tc.fronted || tc.asked {
				fronted = []string{"4242"}
			}
			if !slices.Equal(chatGPT.fronted, fronted) {
				t.Errorf("fronted = %q, want %q", chatGPT.fronted, fronted)
			}
			if slices.Contains(chatGPT.openEnv, "CODEX_HOME=/env-canary") {
				t.Error("open inherits CODEX_HOME")
			}
			if tc.exit != constants.ExitOK {
				validateReport(t, stdout, "error_report")
				return
			}
			validateReport(t, stdout, "app_open_report")
			report := decodeReport[appOpenReportWire](t, stdout, "app_open_report")
			if report.AlreadyRunning != tc.running || report.Opened != (len(tc.opens) > 0 || tc.fronted) || (len(report.Warnings) > 0) != (tc.own != "") {
				t.Errorf("report = %+v", report)
			}
			if !report.Opened && !strings.Contains(report.Warnings[0], "Switch to its window") {
				t.Errorf("nothing was opened, and the report does not say so: %q", report.Warnings)
			}
			if tc.asked {
				return // a dry run cannot know that macOS will not do it
			}
			if _, stdout, stderr := runApp(t, app, "open", "codex", "--dry-run"); strings.Contains(stdout, "Switch to its window") == report.Opened || strings.Contains(stderr, "Switch to its window") {
				t.Errorf("stdout %q, stderr %q", stdout, stderr)
			}
			dry := decodeReport[appOpenReportWire](t, predicted, "app_open_report")
			if dry.DryRun = false; !reflect.DeepEqual(dry, report) {
				t.Errorf("dry run = %+v, open = %+v", dry, report)
			}
		})
	}
}

// unusedSecrets fails the test when kae reads, writes or deletes a saved login.
type unusedSecrets struct{ t *testing.T }

func (b unusedSecrets) used() error {
	b.t.Error("kae used the secret store")
	return errors.New("no secret store")
}
func (b unusedSecrets) Name() string { return "none" }
func (b unusedSecrets) Get(context.Context, string) ([]byte, bool, error) {
	return nil, false, b.used()
}
func (b unusedSecrets) Set(context.Context, string, []byte) error { return b.used() }
func (b unusedSecrets) Delete(context.Context, string) error      { return b.used() }

func TestAppListAndRm(t *testing.T) {
	app, _ := codexAppFixture(t)
	code, stdout, stderr := runApp(t, app, "list")
	if code != constants.ExitOK || stderr != "" || strings.Contains(stdout, "codex/side") || !strings.Contains(stdout, "shared (unconfirmed)") {
		t.Fatalf("empty list = %d, %q, %q", code, stdout, stderr)
	}
	code, _, stderr = runApp(t, app, "rm", "codex", "side", "--yes")
	mustExit(t, constants.ExitNotFound, code, stderr)
	code, _, stderr = runApp(t, app, "open", "codex", "side")
	mustExit(t, constants.ExitOK, code, stderr)
	home := onlyCodexAppHome(t, app)

	code, stdout, stderr = runApp(t, app, "list", "--json")
	mustExit(t, constants.ExitOK, code, stderr)
	validateReport(t, stdout, "app_list_report")
	type wire struct {
		SchemaVersion int             `json:"schema_version"`
		Shared        json.RawMessage `json:"shared"`
		Apps          []struct {
			Tool    string    `json:"tool"`
			Expires time.Time `json:"access_expires_at"`
			Account string    `json:"account"`
			Running bool      `json:"running"`
			Login   string    `json:"login"`
			Size    int64     `json:"size_bytes"`
		} `json:"apps"`
	}
	if apps := decodeReport[wire](t, stdout, "app_list_report").Apps; len(apps) != 1 || apps[0].Account != "side" || !apps[0].Running || apps[0].Login != "copy" || apps[0].Size == 0 {
		t.Errorf("list = %+v", apps)
	}
	// The light list says the same about which apps are open and reads no saved login.
	app.backendForTest = unusedSecrets{t}
	code, light, stderr := runApp(t, app, "list", "--light", "--json")
	mustExit(t, constants.ExitOK, code, stderr)
	validateReport(t, light, "app_list_report")
	if want := regexp.MustCompile(`,\n *"(login|access_expires_at|size_bytes)": [^,\n]+`).ReplaceAllString(stdout, ""); light != want || want == stdout {
		t.Errorf("list --light = %s, want %s", light, want)
	}
	if _, stdout, _ := runApp(t, app, "list", "--light"); regexp.MustCompile("Login|Size|MB| - ").MatchString(stdout) || !strings.Contains(stdout, "codex/side") {
		t.Errorf("list --light = %s", stdout)
	}
	app.backendForTest = nil
	code, _, stderr = runApp(t, app, "rm", "codex", "side", "--light")
	mustExit(t, constants.ExitUsage, code, stderr)

	code, _, stderr = runApp(t, app, "rm", "codex", "side", "--yes")
	mustExit(t, constants.ExitUnsafeRefused, code, stderr)
	if !strings.Contains(stderr, "is open. Quit it") {
		t.Errorf("stderr = %q", stderr)
	}
	if err := os.Remove(filepath.Join(home.userData(), codexAppSingletonLock)); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--json"}, {"--dry-run"}, {}} {
		code, _, stderr = runApp(t, app, append([]string{"rm", "codex", "side"}, args...)...)
		want := constants.ExitUnsafeRefused
		if slices.Contains(args, "--dry-run") {
			want = constants.ExitOK
		}
		mustExit(t, want, code, stderr)
		if _, err := os.Lstat(home.dir); err != nil {
			t.Fatalf("rm %q removed the app: %v", args, err)
		}
	}
	// A removal that stopped half way is listed as such and finished by the next.
	removing := filepath.Join(filepath.Dir(home.dir), codexAppRemovingPrefix+filepath.Base(home.dir))
	if err := os.Rename(home.dir, removing); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = runApp(t, app, "list")
	if code != constants.ExitOK || strings.Contains(stdout, "codex/side") || !strings.Contains(stderr, "kae app rm codex side") {
		t.Errorf("list with a removal left = %d, %q, %q", code, stdout, stderr)
	}
	code, stdout, stderr = runApp(t, app, "rm", "codex", "side", "--yes", "--json")
	mustExit(t, constants.ExitOK, code, stderr)
	validateReport(t, stdout, "app_rm_report")
	if left := dirNames(t, home.dir); !slices.Equal(left, []string{codexAppHomeDir}) || len(dirNames(t, filepath.Dir(home.dir))) != 1 {
		t.Errorf("left %q", left)
	}
}

// TestAppListNamesTheSharedAccountOnlyWhenItIsSure: side is the active account
// and its login was switched to at the fixture's time.
func TestAppListNamesTheSharedAccountOnlyWhenItIsSure(t *testing.T) {
	const shared = 4242
	self := os.Getpid()
	for _, tc := range []struct {
		name       string
		pids       []int
		own        bool // an app of kae's runs too
		queryFails bool
		opening    bool // a kae command holds an app's lock
		// startsMeanwhile marks an app of kae's as open only when macOS is asked.
		startsMeanwhile bool
		// quitsMeanwhile is one that is gone by the time macOS has answered.
		quitsMeanwhile bool
		// opensMeanwhile is one that a kae command, which holds the app's lock when
		// macOS answers, has opened by the time kae looks at the lock.
		opensMeanwhile bool
		started        time.Duration // of the shared app, after the switch
		noBirth        bool
		live           string // user of the login in the real Codex home; "" is side's
		edit           func(*state.State)
		savedName      string        // in side's account file; "" is side
		unrecorded     bool          // edit drops the record of the switch
		change         string        // the recorded login change; "" is one at the switch
		changed        time.Duration // of the recorded login change, after the switch
		running        string        // "" is unknown
		account        string
		before         bool
	}{
		{name: "closed", running: "false", account: "side"},
		{name: "closed, before any recorded switch", unrecorded: true, edit: func(st *state.State) { st.SessionAdoption = nil }, running: "false", account: "side"},
		{name: "open since the switch", pids: []int{shared}, started: time.Second, running: "true", account: "side"},
		{name: "open beside one of kae's", pids: []int{self, shared}, own: true, started: time.Second, running: "true", account: "side"},
		{name: "only one of kae's is open", pids: []int{self}, own: true, running: "false", account: "side"},
		{name: "open before the switch", pids: []int{shared}, started: -time.Second, running: "true", before: true},
		{name: "open without a recorded switch", pids: []int{shared}, started: time.Second, edit: func(st *state.State) { st.SessionAdoption = nil }, running: "true"},
		{name: "the recorded switch is to another account", pids: []int{shared}, started: time.Second, edit: func(st *state.State) { st.SessionAdoption.Codex.Account = "main" }, running: "true"},
		{name: "open before kae last changed the login", pids: []int{shared}, started: time.Second, changed: time.Minute, running: "true", before: true},
		{name: "open before a switch that recorded no login change", pids: []int{shared}, started: -time.Second, changed: -time.Hour, running: "true", before: true},
		{name: "open since kae last changed the login", pids: []int{shared}, started: time.Hour, changed: time.Minute, running: "true", account: "side"},
		{name: "a login change did not finish", pids: []int{shared}, started: time.Second, change: `{"schema_version":1,"at":"2000-01-01T00:00:00Z","unfinished":true}`, running: "true"},
		{name: "no login change is recorded", pids: []int{shared}, started: time.Second, change: "none", running: "true"},
		{name: "the recorded login change is damaged", pids: []int{shared}, started: time.Second, change: "{", running: "true"},
		{name: "the recorded login change has no time", pids: []int{shared}, started: time.Second, change: `{"schema_version":1}`, running: "true"},
		{name: "the recorded login change is of a later format", pids: []int{shared}, started: time.Second, change: `{"schema_version":2,"at":"2000-01-01T00:00:00Z"}`, running: "true"},
		{name: "closed, a login change did not finish", change: `{"schema_version":1,"at":"2000-01-01T00:00:00Z","unfinished":true}`, running: "false", account: "side"},
		{name: "the start cannot be read", pids: []int{shared}, noBirth: true, running: "true"},
		{name: "two apps are not kae's", pids: []int{shared, 4243}, started: time.Second, running: "true"},
		{name: "another login is in the real home", pids: []int{shared}, started: time.Second, live: officialQuotaFixtureOtherUser, running: "true"},
		{name: "closed, another login is in the real home", live: officialQuotaFixtureOtherUser, running: "false"},
		{name: "global isolated mode", edit: func(st *state.State) { st.Synced = map[string]string{constants.ToolCodex: "side"} }, running: "false"},
		{name: "no account is selected", edit: func(st *state.State) { delete(st.Active, constants.ToolCodex) }, running: "false"},
		{name: "the account file names another account", savedName: "main", running: "false"},
		{name: "the account is gone, its switch is recorded", edit: func(st *state.State) {
			st.Active[constants.ToolCodex], st.SessionAdoption.Codex.Account = "main", "main"
		}, running: "false"},
		{name: "the account is gone", edit: func(st *state.State) { st.Active[constants.ToolCodex] = "main"; st.SessionAdoption = nil }, running: "false"},
		{name: "macOS does not answer", queryFails: true},
		{name: "a kae command is opening an app", pids: []int{shared}, started: time.Second, opening: true},
		{name: "one of kae's apps starts during the list", pids: []int{self}, startsMeanwhile: true, running: "false", account: "side"},
		{name: "one of kae's apps quits during the list", pids: []int{self}, own: true, quitsMeanwhile: true, running: "false", account: "side"},
		{name: "a kae command finishes opening an app during the list", pids: []int{self}, opening: true, opensMeanwhile: true, running: "false", account: "side"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, chatGPT := codexAppFixture(t)
			chatGPT.pids, chatGPT.queryFails = tc.pids, tc.queryFails
			beforeList := func() {}
			if tc.own {
				home := createTestCodexAppHome(t, app, "side")
				beforeList = func() { markCodexAppRunning(t, home.dir) }
				if tc.quitsMeanwhile {
					chatGPT.onQuery = func() { _ = os.Remove(filepath.Join(home.userData(), codexAppSingletonLock)) }
				}
			}
			if tc.startsMeanwhile {
				dir := createTestCodexAppHome(t, app, "side").dir
				chatGPT.onQuery = func() { markCodexAppRunning(t, dir) }
			}
			if tc.opening {
				held, err := app.acquireCodexAppLock("side")
				if err != nil {
					t.Fatal(err)
				}
				defer held.Release()
				if tc.opensMeanwhile {
					dir := createTestCodexAppHome(t, app, "side").dir
					app.beforeCodexAppLockCheckForTest = func() {
						markCodexAppRunning(t, dir)
						held.Release()
					}
				}
			}
			user := cmp.Or(tc.live, officialQuotaFixtureUser)
			writeFile(t, filepath.Join(app.Env.Home, ".codex", codexSharedAuthFile), string(codexAppFixtureLogin(user, app.Now().Add(time.Hour), "live-canary")))
			target, ok := (codex.Codex{}).CredentialLoginDigest(codexAppFixtureLogin(officialQuotaFixtureUser, app.Now(), "x"))
			if !ok {
				t.Fatal("the fixture login has no digest")
			}
			if tc.savedName != "" {
				saved := filepath.Join(app.Paths.AccountDir(constants.ToolCodex, "side"), "account.toml")
				writeFile(t, saved, strings.Replace(readFile(t, saved), `"side"`, `"`+tc.savedName+`"`, 1))
			}
			switched := app.Now()
			at := switched.Add(tc.changed).UTC().Format(time.RFC3339Nano)
			if tc.change != "none" {
				writeFile(t, app.Paths.CodexLoginChangeFile(), cmp.Or(tc.change, `{"schema_version":1,"at":"`+at+`"}`))
			}
			if _, err := app.mutateState(func(st *state.State) {
				st.Active[constants.ToolCodex] = "side"
				st.SessionAdoption = &state.SessionAdoption{Codex: &state.CodexAdoptionReceipt{SwitchedAt: switched, Account: "side", TargetLogin: target}}
				if tc.edit != nil {
					tc.edit(st)
				}
			}); err != nil {
				t.Fatal(err)
			}
			app.processBirthForTest = func(int) (string, error) {
				if tc.noBirth {
					return "", os.ErrNotExist
				}
				at := switched.Add(tc.started)
				return fmt.Sprintf("%d.%d", at.Unix(), at.Nanosecond()/1000), nil
			}
			beforeList()
			code, stdout, stderr := runApp(t, app, "list", "--json")
			mustExit(t, constants.ExitOK, code, stderr)
			validateReport(t, stdout, "app_list_report")
			type wire struct {
				SchemaVersion int               `json:"schema_version"`
				Apps          []json.RawMessage `json:"apps"`
				Shared        struct {
					Tool    string `json:"tool"`
					Running *bool  `json:"running"`
					Account string `json:"account"`
					Before  bool   `json:"started_before_switch"`
				} `json:"shared"`
			}
			got := decodeReport[wire](t, stdout, "app_list_report").Shared
			running := ""
			if got.Running != nil {
				running = strconv.FormatBool(*got.Running)
			}
			if got.Tool != constants.ToolCodex || running != tc.running || got.Account != tc.account || got.Before != tc.before {
				t.Errorf("shared = %+v (running %q), want running %q, account %q, before %t", got, running, tc.running, tc.account, tc.before)
			}
			name := "shared (unconfirmed)"
			if tc.account != "" {
				name = "shared (now side)"
			}
			text := stdout
			beforeList()
			_, stdout, stderr = runApp(t, app, "list")
			if !strings.Contains(stdout, name) || strings.Contains(stderr, "open before kae last changed the Codex login") != tc.before {
				t.Errorf("text list = %q, %q", stdout, stderr)
			}
			// The light list knows the login of a recorded switch only.
			app.backendForTest = unusedSecrets{t}
			beforeList()
			_, stdout, _ = runApp(t, app, "list", "--light", "--json")
			want := regexp.MustCompile(`,\n *"(login|access_expires_at|size_bytes)": [^,\n]+`).ReplaceAllString(text, "")
			if tc.unrecorded {
				want = strings.Replace(want, ",\n    \"account\": \"side\"", "", 1)
			}
			if stdout != want {
				t.Errorf("list --light = %s, want %s", stdout, want)
			}
		})
	}
}

// TestAppRmChecksAgainAfterTheAnswer: the app may be opened from its own window
// while the question is on the screen.
func TestAppRmChecksAgainAfterTheAnswer(t *testing.T) {
	app, _ := codexAppFixture(t)
	home := createTestCodexAppHome(t, app, "side")
	term := (&residentFixture{app: app}).answering("")
	answer := strings.NewReader("y\n")
	term.in = readerFunc(func(p []byte) (int, error) {
		markCodexAppRunning(t, home.dir)
		return answer.Read(p)
	})
	// A rename, also one that is undone, moves the parent's time.
	parent := filepath.Dir(home.dir)
	if err := os.Chtimes(parent, time.Unix(1, 0), time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runApp(t, app, "rm", "codex", "side")
	mustExit(t, constants.ExitUnsafeRefused, code, stdout+stderr)
	info, err := os.Stat(parent)
	if err != nil || !info.ModTime().Equal(time.Unix(1, 0)) || !strings.Contains(stderr, "is open. Quit it") || onlyCodexAppHome(t, app).removing() {
		t.Errorf("the removal began: %v, stderr %q", err, stderr)
	}
}

func TestAppRmAsksFirst(t *testing.T) {
	for answer, removed := range map[string]bool{"n\n": false, "\n": false, "y\n": true} {
		app, _ := codexAppFixture(t)
		home := createTestCodexAppHome(t, app, "side")
		term := (&residentFixture{app: app}).answering(answer)
		_, stdout, stderr := runApp(t, app, "rm", "codex", "side")
		if _, err := os.Lstat(home.dir); os.IsNotExist(err) != removed || !strings.Contains(term.out.String(), "codex/side") {
			t.Errorf("answer %q: %v, prompt %q, stdout %q, stderr %q", answer, err, term.out.String(), stdout, stderr)
		}
	}
}
