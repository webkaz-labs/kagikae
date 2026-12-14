package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
)

// The tests in this file swap runner.LaunchWithEnv and os.Stdout/os.Stderr, so none
// of them runs in parallel.

// Accounts of the two captured codex logins: main's and side's account ids.
const (
	residentMain = probeAccount
	residentSide = probeOtherAcct
)

func codexChatGPTAuth(accountID, token string) string {
	return `{"auth_mode":"chatgpt","tokens":{"access_token":"` + token + `","account_id":"` + accountID + `"}}`
}

// restartCall is one call of runner.LaunchWithEnv the reconcile made.
type restartCall struct {
	argv []string
	env  []string
	// codexHome is the CODEX_HOME the child would see: extraEnv appended to the
	// process environment, the last entry winning as os/exec does.
	codexHome string
	// lockFree records whether the codex switch lock could be taken during the
	// restart, which it can only once the switch has released it.
	lockFree bool
}

// residentFixture is an App with codex accounts main and side captured, side
// live and recorded, claude main and side too, each with a selected managed
// login, and profiles main and side over both tools. Its clock advances only in
// the reconcile's waits (App.sleep).
type residentFixture struct {
	app    *App
	holder adapter.ResidentHolder
	daemon *fakeDaemon
	// restartOutput is what a stubbed restart prints on stdout: by default the
	// report of a restart at the real home's declared socket.
	restartOutput string

	mu       sync.Mutex
	restarts []restartCall
	sleeps   int
}

func newResidentFixture(t *testing.T) *residentFixture {
	t.Helper()
	app := testApp(t, nil)
	app.Config.Profiles = map[string]config.Profile{
		"main": {Accounts: map[string]string{constants.ToolClaude: "main", constants.ToolCodex: "main"}},
		"side": {Accounts: map[string]string{constants.ToolClaude: "side", constants.ToolCodex: "side"}},
	}
	app.residentProbeTimeout = 2 * time.Second
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	codexHome := filepath.Join(app.Env.Home, ".codex")
	writeFile(t, filepath.Join(codexHome, "config.toml"), "model = \"gpt-5.4\"\n")
	for _, acct := range []struct{ name, id, token, claude string }{
		{"main", residentMain, "codex-main-token", mainToken},
		{"side", residentSide, "codex-side-token", sideToken},
	} {
		writeFile(t, filepath.Join(codexHome, "auth.json"), codexChatGPTAuth(acct.id, acct.token))
		code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, constants.ToolCodex, acct.name) })
		mustExit(t, constants.ExitOK, code, out)
		seedClaude(t, app, acct.claude, acct.name+"-uuid")
		code, out = captureStdout(t, func() int { return runCapture(ctx, app, opts, constants.ToolClaude, acct.name) })
		mustExit(t, constants.ExitOK, code, out)
	}
	// A claude switch applies by reference to each account's managed login.
	enrollClaudeManagedLogins(t, app, "main", "side")
	ad, err := adapter.ForTool(constants.ToolCodex)
	if err != nil {
		t.Fatal(err)
	}
	f := &residentFixture{app: app, holder: ad.(adapter.ResidentHolder)}
	f.restartOutput = restartedReport(f.holder.ResidentDaemon(app.Env).Socket)
	now := app.Now()
	app.Now = func() time.Time {
		f.mu.Lock()
		defer f.mu.Unlock()
		return now.Add(time.Duration(f.sleeps) * 250 * time.Millisecond)
	}
	app.sleepForTest = func(d time.Duration) {
		if d != 250*time.Millisecond {
			t.Errorf("waited %v between the ChatGPT app's quit checks, want 250ms", d)
		}
		f.mu.Lock()
		f.sleeps++
		f.mu.Unlock()
	}
	// Any restart the test did not expect fails it.
	f.stubRestart(t, func(*restartCall) int {
		t.Error("the daemon was restarted")
		return 0
	})
	return f
}

// withDaemon serves a fake daemon holding accountID behind the declared socket.
func (f *residentFixture) withDaemon(t *testing.T, accountID string) *fakeDaemon {
	t.Helper()
	return f.withDaemonTurns(t, accountID, nil)
}

func (f *residentFixture) withDaemonTurns(t *testing.T, accountID string, scan func(*wsrpctest.Peer, string) bool) *fakeDaemon {
	t.Helper()
	if scan == nil {
		scan = func(p *wsrpctest.Peer, msg string) bool {
			if strings.Contains(msg, `"method":"thread/loaded/list"`) {
				_ = p.Send(wsrpctest.Text(`{"id":2,"result":{"data":[]}}`))
				return true
			}
			return false
		}
	}
	f.daemon = startFakeDaemonWithTurns(t, accountReadReply(accountID), func(p *wsrpctest.Peer, msg string) bool {
		if strings.Contains(msg, `"name":"kagikae_session_observer"`) {
			_ = p.Send(wsrpctest.Text(`{"id":1,"result":{}}`))
			return true
		}
		return scan(p, msg)
	})
	declared := linkSocket(t, f.app, f.holder, f.daemon.socket)
	spec := f.holder.ResidentDaemon(f.app.realHomeEnv())
	_, pidFile := codex.ManagedDaemonPIDFiles(spec)
	writeFile(t, pidFile, fmt.Sprintf(`{"pid":%d,"processStartTime":"fixture"}`, os.Getpid()))
	f.app.daemonStatusQuery = func(_ context.Context, env []string, name string, args ...string) (string, int) {
		if !reflect.DeepEqual(append([]string{name}, args...), spec.Status) || !reflect.DeepEqual(env, spec.Env) {
			t.Errorf("unexpected managed-daemon command: %s %v %v", name, args, env)
		}
		return fmt.Sprintf(`{"status":"running","backend":"pid","socketPath":%q,"managedCodexPath":"/fixture/bin/codex"}`, declared), 0
	}
	return f.daemon
}

// liveAccountID is the account id in the live auth.json.
func (f *residentFixture) liveAccountID(t *testing.T) string {
	t.Helper()
	var doc struct {
		Tokens struct {
			AccountID string `json:"account_id"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(f.app.Env.Home, ".codex", "auth.json"))), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Tokens.AccountID
}

// restartedReport is what codex app-server daemon restart prints when it has
// restarted the daemon at socket (docs/ACCEPTANCE.md, the shape it printed).
func restartedReport(socket string) string {
	return `{"status":"restarted","backend":"pid","pid":4242,"managedCodexPath":"/opt/codex","socketPath":"` +
		socket + `","cliVersion":"0.160.1","appServerVersion":"0.160.1"}` + "\n"
}

// stubRestart replaces runner.LaunchWithEnv for the test: it records the call and
// returns what run returns, with f.restartOutput on stdout. restartTo is the
// usual run: the command succeeds, and the fake daemon then holds the live
// account, as a restarted daemon would, for whatever connects to it later; kae
// itself judges the restart by f.restartOutput alone.
func (f *residentFixture) stubRestart(t *testing.T, run func(*restartCall) int) {
	t.Helper()
	saved := runner.LaunchWithEnv
	t.Cleanup(func() { runner.LaunchWithEnv = saved })
	runner.LaunchWithEnv = func(_ context.Context, req runner.Request) (string, int, error) {
		extraEnv, name, args := runnertest.Added(req.Env), req.Name, req.Args
		call := restartCall{argv: append([]string{name}, args...), env: append([]string(nil), extraEnv...)}
		for _, kv := range append(os.Environ(), extraEnv...) {
			if v, ok := strings.CutPrefix(kv, "CODEX_HOME="); ok {
				call.codexHome = v
			}
		}
		if held, err := lock.Acquire(f.app.Paths.LocksDir(), constants.ToolCodex); err == nil {
			call.lockFree = true
			held.Release()
		}
		code := run(&call)
		f.mu.Lock()
		f.restarts = append(f.restarts, call)
		f.mu.Unlock()
		return f.restartOutput, code, nil
	}
}

func (f *residentFixture) restartTo(t *testing.T) func(*restartCall) int {
	return func(*restartCall) int {
		f.daemon.holds(f.liveAccountID(t))
		return 0
	}
}

func (f *residentFixture) restartCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.restarts)
}

// use runs `kae use <target> <name>` (target "all" for a profile) with opts
// and requires exit 0.
func (f *residentFixture) use(t *testing.T, ctx context.Context, opts commonOpts, target, name string) (stdout, stderr string) {
	t.Helper()
	code, stdout, stderr := captureBoth(t, func() int { return runSwitch(ctx, f.app, opts, target, name) })
	mustExit(t, constants.ExitOK, code, stdout+stderr)
	return stdout, stderr
}

// wantCodexResidents requires the JSON report, an entry of def (switch, bare
// use or capture), to carry exactly want in its codex result.
func wantCodexResidents(t *testing.T, stdout, def string, want ...residentEntry) {
	t.Helper()
	if got := codexResidents(t, stdout, def)[constants.ToolCodex]; !reflect.DeepEqual(got, want) {
		t.Errorf("codex residents = %+v, want %+v", got, want)
	}
}

// codexResidents validates a report against def (switch, bare use or capture)
// and returns the residents of each tool's result.
func codexResidents(t *testing.T, out, def string) map[string][]residentEntry {
	t.Helper()
	validateReport(t, out, def)
	var report struct {
		Results []struct {
			Tool      string          `json:"tool"`
			Residents []residentEntry `json:"residents"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("invalid report: %v: %s", err, out)
	}
	byTool := map[string][]residentEntry{}
	for _, r := range report.Results {
		byTool[r.Tool] = r.Residents
	}
	return byTool
}

// wantCodexAdoption requires the JSON report's codex result to carry
// session_adoption want when the switch applied, and to have no
// session_adoption key at all in a preview (want ""), not even an empty one
// (docs/CLI.md, the switch report).
func wantCodexAdoption(t *testing.T, stdout, def, want string) {
	applied := want != ""
	t.Helper()
	validateReport(t, stdout, def)
	var report struct {
		Results []struct {
			Tool            string `json:"tool"`
			Applied         *bool  `json:"applied"`
			SessionAdoption string `json:"session_adoption"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("invalid report: %v: %s", err, stdout)
	}
	for _, result := range report.Results {
		if result.Tool != constants.ToolCodex {
			continue
		}
		if result.Applied == nil || *result.Applied != applied {
			t.Errorf("codex applied = %v, want %v: %s", result.Applied, applied, stdout)
		}
		// session_adoption is omitempty, so a preview's "" is no key at all.
		if result.SessionAdoption != want {
			t.Errorf("codex session_adoption = %q, want %q: %s", result.SessionAdoption, want, stdout)
		}
		return
	}
	t.Errorf("no codex result: %s", stdout)
}

func daemonEntry(observed, outcome string) residentEntry {
	return residentEntry{Kind: constants.ResidentKindDaemon, Observed: observed, Outcome: outcome}
}

var sessionEntry = residentEntry{
	Kind: constants.ResidentKindSession, Observed: constants.ResidentObservedUnknown, Outcome: constants.ResidentOutcomeWarned,
}

// Text every resident line is checked against: none of the daemon's personal
// data, and none of the credential's account ids.
func assertNoResidentPII(t *testing.T, outputs ...string) {
	t.Helper()
	for _, out := range outputs {
		for _, banned := range []string{probeEmail, residentMain, residentSide, "plus"} {
			if strings.Contains(out, banned) {
				t.Errorf("output carries %q:\n%s", banned, out)
			}
		}
	}
}

const (
	noticeRestart  = "kae: note: codex: after the switch, kae will restart the managed daemon"
	noticePlanned  = "kae: note: codex: after the switch, kae would restart the managed daemon"
	warnOptedOut   = "kae: warning: codex: kae does not restart the managed daemon (--no-restart); to move it to the live account, run: codex app-server daemon restart"
	warnHook       = "kae: warning: codex: kae does not restart the managed daemon (the enter hook, --auto); to move it to the live account, run: codex app-server daemon restart"
	warnUnknown    = "kae: warning: codex: could not read the managed daemon's account; if it is not on the live account, run: codex app-server daemon restart"
	warnSession    = "kae: warning: codex sessions started before the switch and not connected to the managed daemon may keep using the previous account"
	warnSessionDry = "kae: warning: if the switch is applied, existing codex sessions outside the managed daemon may keep using the previous account"
	warnRoutes     = "kae: warning: a codex session started with kae run, including through the shared-login alias, keeps the account it was started with, as intended; to move a codex --no-daemon session to the live account, exit it once its turn ends and run: codex --no-daemon resume <session-id>"
	noteRestarted  = "kae: note: codex: restarted the managed daemon"
	warnUnverfied  = "kae: warning: codex: codex app-server daemon restart succeeded, but kae could not read its report or it named another socket, so kae cannot tell whether the managed daemon restarted; if it is not using the live account, run: codex app-server daemon restart"
	warnOriginator = "kae: warning: codex: kae's check was the first program to identify itself to the managed daemon, so the threads the daemon creates from now on name kae_probe as their client until it restarts; to clear it, run: codex app-server daemon restart"
	warnFailed     = "kae: warning: codex: codex app-server daemon restart failed (exit 3); the switch is kept, and the managed daemon may not be using the live account yet; to retry, run: codex app-server daemon restart"
)

// daemonLines is the lines of stderr that speak of the daemon, apart from the
// session warning, which names it too.
func daemonLines(stderr string) string {
	var lines []string
	for _, line := range strings.Split(stderr, "\n") {
		if strings.Contains(line, daemonMention) && !strings.Contains(line, "codex sessions started before") {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// The everyday case: the daemon holds the live account (side), the switch leaves
// main live, so the daemon differs from what the switch leaves and is restarted
// once, after the switch has released its lock, under the real home's
// CODEX_HOME even when the environment carries a bound directory's.
func TestUseRestartsADaemonHoldingAnotherAccount(t *testing.T) {
	f := newResidentFixture(t)
	f.withDaemon(t, residentSide)
	f.stubRestart(t, f.restartTo(t))
	t.Setenv("CODEX_HOME", filepath.Join(t.TempDir(), "bound", ".codex"))

	stdout, stderr := f.use(t, context.Background(), commonOpts{Format: formatJSON}, constants.ToolCodex, "main")
	if f.liveAccountID(t) != residentMain {
		t.Fatal("the switch did not apply main")
	}
	wantCodexResidents(t, stdout, "switch_report", daemonEntry(constants.ResidentObservedDiffers, constants.ResidentOutcomeRestarted), sessionEntry)
	// The fixture's logins carry no user claims, so no login to compare.
	wantCodexAdoption(t, stdout, "switch_report", constants.SwitchSessionAdoptionUnverified)
	if f.restartCount() != 1 {
		t.Fatalf("restarted %d times, want once", f.restartCount())
	}
	call := f.restarts[0]
	if want := []string{"codex", "app-server", "daemon", "restart"}; !reflect.DeepEqual(call.argv, want) {
		t.Errorf("argv = %q, want %q", call.argv, want)
	}
	spec := f.holder.ResidentDaemon(f.app.Env)
	if !reflect.DeepEqual(call.env, spec.Env) {
		t.Errorf("extra env = %q, want the spec's %q", call.env, spec.Env)
	}
	if want := strings.TrimPrefix(spec.Env[0], "CODEX_HOME="); call.codexHome != want {
		t.Errorf("the restart sees CODEX_HOME=%s, want the real home %s", call.codexHome, want)
	}
	if !call.lockFree {
		t.Error("the restart ran while the codex switch lock was held")
	}
	for _, line := range []string{noticeRestart, warnSession, warnRoutes, noteRestarted} {
		if !strings.Contains(stderr, line+"\n") {
			t.Errorf("stderr lacks %q:\n%s", line, stderr)
		}
	}
	if strings.Index(stderr, noticeRestart) > strings.Index(stderr, noteRestarted) {
		t.Errorf("the outcome precedes the notice:\n%s", stderr)
	}
	assertNoResidentPII(t, stdout, stderr)
}

// A daemon that answers it holds no account, as one on 0.160.1 did after a
// switch, differs from a target that names one: kae restarts it, and
// --no-restart, which does not ask it, leaves it running with the opted_out
// warning.
func TestUseRestartsADaemonHoldingNoAccount(t *testing.T) {
	for _, tc := range []struct {
		name     string
		opts     commonOpts
		outcome  string
		restarts int
		line     string
	}{
		{"restart", commonOpts{}, constants.ResidentOutcomeRestarted, 1, noteRestarted},
		{"no-restart", commonOpts{NoRestart: true}, constants.ResidentOutcomeOptedOut, 0, warnOptedOut},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResidentFixture(t)
			f.withDaemon(t, residentSide).answers(noAccountReply)
			if tc.restarts != 0 {
				f.stubRestart(t, f.restartTo(t))
			}
			opts := tc.opts
			opts.Format = formatJSON
			stdout, stderr := f.use(t, context.Background(), opts, constants.ToolCodex, "main")
			observed := constants.ResidentObservedDiffers
			if tc.restarts == 0 {
				// --no-restart does not connect: the socket reads present.
				observed = constants.ResidentObservedPresent
			}
			wantCodexResidents(t, stdout, "switch_report", daemonEntry(observed, tc.outcome), sessionEntry)
			if f.restartCount() != tc.restarts {
				t.Errorf("restarted %d times, want %d", f.restartCount(), tc.restarts)
			}
			if !strings.Contains(stderr, tc.line+"\n") {
				t.Errorf("stderr lacks %q:\n%s", tc.line, stderr)
			}
			assertNoResidentPII(t, stdout, stderr)
		})
	}
}

// The probe compares the daemon with the account the switch leaves live, not
// the one live before it: a daemon already on the target matches and is left
// alone, though it differs from the live login at probe time.
func TestUseComparesTheDaemonWithTheTargetSnapshot(t *testing.T) {
	f := newResidentFixture(t)
	f.withDaemon(t, residentMain)
	stdout, stderr := f.use(t, context.Background(), commonOpts{Format: formatJSON}, constants.ToolCodex, "main")
	wantCodexResidents(t, stdout, "switch_report", daemonEntry(constants.ResidentObservedMatches, constants.ResidentOutcomeNone), sessionEntry)
	wantCodexAdoption(t, stdout, "switch_report", constants.SwitchSessionAdoptionUnverified)
	if daemonLines(stderr) != "" {
		t.Errorf("a matching daemon printed a notice:\n%s", stderr)
	}
}

// absent prints nothing about the daemon; a switch that leaves the account as it
// was prints no session warning either.
func TestUseWithoutADaemonOrAnAccountChange(t *testing.T) {
	f := newResidentFixture(t)
	for _, tc := range []struct {
		target  string
		session bool
	}{{"side", false}, {"main", true}} {
		stdout, stderr := f.use(t, context.Background(), commonOpts{Format: formatJSON}, constants.ToolCodex, tc.target)
		want := []residentEntry{daemonEntry(constants.ResidentObservedAbsent, constants.ResidentOutcomeNone)}
		if tc.session {
			want = append(want, sessionEntry)
		}
		wantCodexResidents(t, stdout, "switch_report", want...)
		wantCodexAdoption(t, stdout, "switch_report", constants.SwitchSessionAdoptionUnverified)
		if strings.Contains(stderr, warnSession) != tc.session {
			t.Errorf("use codex %s: session warning present = %v, want %v:\n%s",
				tc.target, !tc.session, tc.session, stderr)
		}
		if strings.Contains(stderr, warnRoutes) != tc.session {
			t.Errorf("use codex %s: session routes warning present = %v, want %v:\n%s",
				tc.target, !tc.session, tc.session, stderr)
		}
		if daemonLines(stderr) != "" {
			t.Errorf("use codex %s: an absent daemon printed a notice:\n%s", tc.target, stderr)
		}
	}
}

// What suppresses the restart, each on a daemon that differs: nothing is
// restarted, kae does not connect to the daemon and reads its socket as present,
// the warning names the manual step because the command changes the account,
// and the outcome says why. --yes changes none of it.
func TestUseSuppressesTheRestart(t *testing.T) {
	// The three forms of a shared use: explicit `kae use codex main`, bare
	// `kae use --quiet -P main` and the hook's `kae use --auto -P main`.
	explicit := func(ctx context.Context, app *App, o commonOpts) int {
		return runSwitch(ctx, app, o, constants.ToolCodex, "main")
	}
	bare := func(ctx context.Context, app *App, o commonOpts) int {
		return runUseBare(ctx, app, o, false, "main", true)
	}
	hook := func(ctx context.Context, app *App, o commonOpts) int {
		return runUseAuto(ctx, app, o, "main", true)
	}
	type suppression struct {
		name    string
		opts    commonOpts
		run     func(ctx context.Context, app *App, opts commonOpts) int
		def     string // the report the command prints
		outcome string
		line    string
	}
	for _, tc := range []suppression{
		{"no-restart", commonOpts{NoRestart: true}, explicit, "switch_report", constants.ResidentOutcomeOptedOut, warnOptedOut},
		{"no-restart bare", commonOpts{NoRestart: true, Yes: true}, bare, "apply_report", constants.ResidentOutcomeOptedOut, warnOptedOut},
		{"auto", commonOpts{ResidentHook: true}, hook, "apply_report", constants.ResidentOutcomeWarned, warnHook},
		{"auto with yes", commonOpts{ResidentHook: true, Yes: true}, hook, "apply_report", constants.ResidentOutcomeWarned, warnHook},
		{"dry-run", commonOpts{DryRun: true, Yes: true}, explicit, "switch_report", constants.ResidentOutcomePlanned, noticePlanned},
		{"dry-run auto", commonOpts{DryRun: true, ResidentHook: true}, hook, "apply_report", constants.ResidentOutcomeWarned, warnHook},
		// --no-restart wins over the hook shape.
		{"auto no-restart", commonOpts{ResidentHook: true, NoRestart: true}, hook, "apply_report", constants.ResidentOutcomeOptedOut, warnOptedOut},
		{"dry-run no-restart", commonOpts{DryRun: true, NoRestart: true}, explicit, "switch_report", constants.ResidentOutcomeOptedOut, warnOptedOut},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, format := range []string{formatJSON, formatText} {
				f := newResidentFixture(t)
				f.withDaemon(t, residentSide)
				opts := tc.opts
				opts.Format = format
				code, stdout, stderr := captureBoth(t, func() int { return tc.run(context.Background(), f.app, opts) })
				mustExit(t, constants.ExitOK, code, stdout+stderr)
				if f.restartCount() != 0 {
					t.Errorf("%s: restarted", format)
				}
				session := warnSession
				if opts.DryRun {
					session = warnSessionDry
				}
				for _, line := range []string{tc.line, session, warnRoutes} {
					if !strings.Contains(stderr, line+"\n") {
						t.Errorf("%s: stderr lacks %q:\n%s", format, line, stderr)
					}
				}
				if strings.Contains(stderr, noticeRestart) {
					t.Errorf("%s: announced a restart:\n%s", format, stderr)
				}
				if format == formatJSON {
					wantCodexResidents(t, stdout, tc.def, daemonEntry(constants.ResidentObservedPresent, tc.outcome), sessionEntry)
					adoption := constants.SwitchSessionAdoptionUnverified
					if opts.DryRun {
						adoption = ""
					}
					wantCodexAdoption(t, stdout, tc.def, adoption)
				}
				if n := f.daemon.accepted.Load(); n != 0 {
					t.Errorf("%s: connected to the daemon %d time(s) in a run that cannot restart it", format, n)
				}
				wantLive := residentMain
				if opts.DryRun {
					wantLive = residentSide
				}
				if f.liveAccountID(t) != wantLive {
					t.Errorf("%s: live account after the run is not the expected one", format)
				}
				assertNoResidentPII(t, stdout, stderr)
			}
		})
	}
}

// --quiet changes output only: a bare `kae use --quiet` typed by hand restarts,
// and its notice and outcome still reach stderr.
func TestBareUseQuietStillRestarts(t *testing.T) {
	f := newResidentFixture(t)
	f.withDaemon(t, residentSide)
	f.stubRestart(t, f.restartTo(t))
	code, stdout, stderr := captureBoth(t, func() int {
		return runUseBare(context.Background(), f.app, commonOpts{Format: formatText}, false, "main", true)
	})
	mustExit(t, constants.ExitOK, code, stdout+stderr)
	if stdout != "" {
		t.Errorf("--quiet printed a report: %q", stdout)
	}
	if f.restartCount() != 1 || !f.restarts[0].lockFree {
		t.Fatalf("restarts = %+v, want one outside the lock", f.restarts)
	}
	for _, line := range []string{noticeRestart, warnSession, warnRoutes, noteRestarted} {
		if !strings.Contains(stderr, line+"\n") {
			t.Errorf("stderr lacks %q:\n%s", line, stderr)
		}
	}
}

// A profile switch reconciles once, after the whole transaction, and only the
// codex result carries resident entries.
func TestProfileSwitchReconcilesOnce(t *testing.T) {
	f := newResidentFixture(t)
	f.withDaemon(t, residentSide)
	f.stubRestart(t, f.restartTo(t))
	claudeLockFree := false
	inner := runner.LaunchWithEnv
	runner.LaunchWithEnv = func(ctx context.Context, req runner.Request) (string, int, error) {
		if held, err := lock.Acquire(f.app.Paths.LocksDir(), constants.ToolClaude); err == nil {
			claudeLockFree = true
			held.Release()
		}
		return inner(ctx, req)
	}
	stdout, _ := f.use(t, context.Background(), commonOpts{Format: formatJSON}, "all", "main")
	if got := codexResidents(t, stdout, "switch_report")[constants.ToolClaude]; len(got) != 0 {
		t.Errorf("claude residents = %+v, want []", got)
	}
	wantCodexResidents(t, stdout, "switch_report", daemonEntry(constants.ResidentObservedDiffers, constants.ResidentOutcomeRestarted), sessionEntry)
	if f.restartCount() != 1 {
		t.Errorf("restarted %d times, want once", f.restartCount())
	}
	if !claudeLockFree {
		t.Error("the restart ran while the profile's claude lock was held")
	}
}

// A switch whose transaction fails restarts nothing, and its notice was on
// stderr before the failing write.
func TestFailedSwitchDoesNotRestart(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes through a read-only directory")
	}
	for _, target := range []string{"codex", "all"} {
		f := newResidentFixture(t)
		f.withDaemon(t, residentSide)
		codexHome := filepath.Join(f.app.Env.Home, ".codex")
		if err := os.Chmod(codexHome, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(codexHome, 0o700) })
		name := "main"
		code, stdout, stderr := captureBoth(t, func() int {
			return runSwitch(context.Background(), f.app, commonOpts{Format: formatText}, target, name)
		})
		if code == constants.ExitOK {
			t.Fatalf("use %s %s: the switch succeeded through a read-only home:\n%s%s", target, name, stdout, stderr)
		}
		if f.restartCount() != 0 {
			t.Errorf("use %s %s: restarted after a failed transaction", target, name)
		}
		if !strings.Contains(stderr, noticeRestart+"\n") {
			t.Errorf("use %s %s: the notice did not precede the write:\n%s", target, name, stderr)
		}
		if strings.Contains(stderr, noteRestarted) {
			t.Errorf("use %s %s: reported a restart:\n%s", target, name, stderr)
		}
	}
}

// A failed restart is a warning: exit 0, the switch kept, restart_failed.
func TestRestartFailureKeepsTheSwitch(t *testing.T) {
	f := newResidentFixture(t)
	f.withDaemon(t, residentSide)
	f.stubRestart(t, func(*restartCall) int { return 3 })
	stdout, stderr := f.use(t, context.Background(), commonOpts{Format: formatJSON}, constants.ToolCodex, "main")
	wantCodexResidents(t, stdout, "switch_report", daemonEntry(constants.ResidentObservedDiffers, constants.ResidentOutcomeRestartFailed), sessionEntry)
	if !strings.Contains(stderr, warnFailed+"\n") {
		t.Errorf("stderr lacks the failure warning:\n%s", stderr)
	}
	if f.liveAccountID(t) != residentMain {
		t.Error("a failed restart rolled the switch back")
	}
	if st, _ := f.app.loadState(); st.Active[constants.ToolCodex] != "main" {
		t.Errorf("recorded active codex = %q, want main", st.Active[constants.ToolCodex])
	}
}

// A restart that exits 0 is judged by its report alone: restarted when it
// reports a restart at the declared socket, by its path or the one the link
// resolves to, restart_unverified otherwise. kae does not connect to the
// restarted daemon, so what it then holds does not matter.
func TestRestartIsJudgedByItsReport(t *testing.T) {
	for _, tc := range []struct {
		name    string
		report  func(declared, target, other string) string
		outcome string
	}{
		{"declared socket", func(declared, _, _ string) string { return restartedReport(declared) }, constants.ResidentOutcomeRestarted},
		{"resolved socket", func(_, target, _ string) string { return restartedReport(target) }, constants.ResidentOutcomeRestarted},
		{"another socket", func(_, _, _ string) string { return restartedReport("/tmp/kae-elsewhere/app-server-control.sock") }, constants.ResidentOutcomeRestartUnverified},
		// Another daemon's socket that exists: resolving both paths must not make it the same one.
		{"another existing socket", func(_, _, other string) string { return restartedReport(other) }, constants.ResidentOutcomeRestartUnverified},
		{"no report", func(_, _, _ string) string { return "" }, constants.ResidentOutcomeRestartUnverified},
		{"not JSON", func(_, _, _ string) string { return "restarted\n" }, constants.ResidentOutcomeRestartUnverified},
		{"not restarted", func(declared, _, _ string) string {
			return `{"status":"running","socketPath":"` + declared + `"}`
		}, constants.ResidentOutcomeRestartUnverified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResidentFixture(t)
			d := f.withDaemon(t, residentSide)
			declared := f.holder.ResidentDaemon(f.app.Env).Socket
			target, err := filepath.EvalSymlinks(declared)
			if err != nil {
				t.Fatal(err)
			}
			other := startFakeDaemon(t, accountReadReply(residentMain))
			f.restartOutput = tc.report(declared, target, other.socket)
			var before int32
			// The restarted daemon still answers the old account: only the report counts.
			f.stubRestart(t, func(*restartCall) int { before = d.accepted.Load(); return 0 })
			stdout, stderr := f.use(t, context.Background(), commonOpts{Format: formatJSON}, constants.ToolCodex, "main")
			wantCodexResidents(t, stdout, "switch_report", daemonEntry(constants.ResidentObservedDiffers, tc.outcome), sessionEntry)
			if got := d.accepted.Load(); got != before {
				t.Errorf("connected to the daemon %d time(s) after the restart", got-before)
			}
			unverified := tc.outcome == constants.ResidentOutcomeRestartUnverified
			if strings.Contains(stderr, warnUnverfied+"\n") != unverified {
				t.Errorf("unverified warning present = %v, want %v:\n%s", !unverified, unverified, stderr)
			}
			if strings.Contains(stderr, noteRestarted) == unverified {
				t.Errorf("restarted note present = %v, want %v:\n%s", unverified, !unverified, stderr)
			}
			if f.sleeps != 0 {
				t.Errorf("waited %d times after the restart", f.sleeps)
			}
			assertNoResidentPII(t, stdout, stderr)
		})
	}
}

// unknown is never restarted, whatever the flags, and names the manual step: a
// run that may restart reads it from an answer it cannot read, one that cannot
// from a socket it does not own, without connecting either way to the latter.
func TestUnknownDaemonOnlyWarns(t *testing.T) {
	for _, opts := range []commonOpts{{}, {NoRestart: true}, {DryRun: true}, {ResidentHook: true}} {
		f := newResidentFixture(t)
		d := f.withDaemon(t, residentSide)
		d.answers(apiKeyReply)
		act := !opts.NoRestart && !opts.DryRun && !opts.ResidentHook
		if !act {
			f.app.euidForTest = func() int { return os.Geteuid() + 1 }
		}
		opts.Format = formatJSON
		stdout, stderr := f.use(t, context.Background(), opts, constants.ToolCodex, "main")
		wantCodexResidents(t, stdout, "switch_report", daemonEntry(constants.ResidentObservedUnknown, constants.ResidentOutcomeWarned), sessionEntry)
		if !strings.Contains(stderr, warnUnknown+"\n") {
			t.Errorf("%+v: stderr lacks the unknown warning:\n%s", opts, stderr)
		}
		if f.restartCount() != 0 {
			t.Errorf("%+v: restarted an unknown daemon", opts)
		}
		if connected := d.accepted.Load() != 0; connected != act {
			t.Errorf("%+v: connected = %v, want %v", opts, connected, act)
		}
		assertNoResidentPII(t, stdout, stderr)
	}
}

// noAccountFixture is a resident fixture whose daemon answers that it holds no
// account, live on side, for the tests of how kae words that case.
func noAccountFixture(t *testing.T) *residentFixture {
	t.Helper()
	f := newResidentFixture(t)
	f.withDaemon(t, residentSide).answers(noAccountReply)
	return f
}

// wantStderrLine runs a command, in Japanese when japanese is set, and requires
// exit 0, line on its stderr and no personal data on either stream.
func wantStderrLine(t *testing.T, japanese bool, line string, run func() (code int, stdout, stderr string)) {
	t.Helper()
	if japanese {
		l10ntest.UseJapanese(t)
	}
	code, stdout, stderr := run()
	mustExit(t, constants.ExitOK, code, stdout+stderr)
	if !strings.Contains(stderr, line+"\n") {
		t.Errorf("stderr lacks %q:\n%s", line, stderr)
	}
	assertNoResidentPII(t, stdout, stderr)
}

// The switch's lines that suppress the restart render in Japanese, on a daemon
// that holds no account: the wording says only that it is not using the account
// the switch leaves live, which is true of that daemon too.
func TestUseSuppressedRestartInJapanese(t *testing.T) {
	explicit := func(ctx context.Context, app *App, o commonOpts) int {
		return runSwitch(ctx, app, o, constants.ToolCodex, "main")
	}
	hook := func(ctx context.Context, app *App, o commonOpts) int {
		return runUseAuto(ctx, app, o, "main", true)
	}
	for _, tc := range []struct {
		name string
		opts commonOpts
		run  func(ctx context.Context, app *App, opts commonOpts) int
		line string
	}{
		{
			"dry-run",
			commonOpts{DryRun: true},
			explicit,
			"kae: note: codex: 切替後、管理デーモンを再起動します（--dry-run のため、実際には行いません）。",
		},
		{
			"no-restart",
			commonOpts{NoRestart: true},
			explicit,
			"kae: warning: codex: --no-restart のため、管理デーモンを再起動しません。現在有効なアカウントに移すには、codex app-server daemon restart を実行してください。",
		},
		{
			"auto",
			commonOpts{ResidentHook: true},
			hook,
			"kae: warning: codex: enter フック（--auto）のため、管理デーモンを再起動しません。現在有効なアカウントに移すには、codex app-server daemon restart を実行してください。",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := noAccountFixture(t)
			opts := tc.opts
			opts.Format = formatText
			wantStderrLine(t, true, tc.line, func() (int, string, string) {
				return captureBoth(t, func() int { return tc.run(context.Background(), f.app, opts) })
			})
		})
	}
}

// The switch's warnings when the restart fails, cannot be verified, or the
// daemon cannot be read render in Japanese, worded so that they hold for a daemon
// that held no account; so does the warning of a probe that became the daemon's
// first client.
func TestUseRestartWarningsInJapanese(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, f *residentFixture)
		line  string
	}{
		{
			"failed",
			func(t *testing.T, f *residentFixture) { f.stubRestart(t, func(*restartCall) int { return 3 }) },
			"kae: warning: codex: codex app-server daemon restart に失敗しました（終了コード 3）。切替はそのまま有効ですが、管理デーモンは現在有効なアカウントをまだ使っていない可能性があります。再試行するには、codex app-server daemon restart を実行してください。",
		},
		{
			"unverified",
			func(t *testing.T, f *residentFixture) {
				f.restartOutput = ""
				f.stubRestart(t, func(*restartCall) int { return 0 })
			},
			"kae: warning: codex: codex app-server daemon restart は成功しましたが、その報告を読み取れないか、報告が別のソケットを示していたため、管理デーモンが再起動したか判断できません。現在有効なアカウントを使っていない場合は、codex app-server daemon restart を実行してください。",
		},
		{
			"originator",
			func(t *testing.T, f *residentFixture) {
				f.daemon.holds(residentMain)
				f.daemon.initializes(probeOriginatorAgent)
			},
			"kae: warning: codex: kae の確認が、管理デーモンに名乗った最初のプログラムになったため、デーモンがこれから作るスレッドは、デーモンを再起動するまでクライアント名が kae_probe になります。元に戻すには、codex app-server daemon restart を実行してください。",
		},
		{
			"unknown",
			func(t *testing.T, f *residentFixture) {
				f.daemon.answers(apiKeyReply)
			},
			"kae: warning: codex: 管理デーモンのアカウントを読み取れませんでした。現在有効なアカウントでない場合は、codex app-server daemon restart を実行してください。",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := noAccountFixture(t)
			tc.setup(t, f)
			wantStderrLine(t, true, tc.line, func() (int, string, string) {
				return captureBoth(t, func() int {
					return runSwitch(context.Background(), f.app, commonOpts{Format: formatText}, constants.ToolCodex, "main")
				})
			})
		})
	}
}

// The notices and the outcome render in Japanese.
func TestUseResidentsInJapanese(t *testing.T) {
	f := newResidentFixture(t)
	f.withDaemon(t, residentSide)
	f.stubRestart(t, f.restartTo(t))
	l10ntest.UseJapanese(t)
	stdout, stderr := f.use(t, context.Background(), commonOpts{Format: formatText}, constants.ToolCodex, "main")
	for _, line := range []string{
		"kae: note: codex: 切替後、管理デーモンを再起動します。",
		"kae: warning: 管理デーモンに接続していない既存の codex セッションは、前のアカウントを使い続ける場合があります。",
		"kae: warning: kae run で起動した codex セッションは、shared-login のエイリアス経由のものも含め、意図どおり起動時のアカウントのまま動きます。codex --no-daemon のセッションは、ターンが終わってから終了してください。そのうえで codex --no-daemon resume <session-id> を実行し、現在有効な codex アカウントで同じ会話を開き直してください。",
		"  codex: 管理デーモンを再起動しました",
	} {
		if !strings.Contains(stderr, line+"\n") {
			t.Errorf("stderr lacks %q:\n%s", line, stderr)
		}
	}
	assertNoResidentPII(t, stdout, stderr)
}

// --no-restart is a flag of use, offered by completion.
func TestUseOffersNoRestart(t *testing.T) {
	if !strings.Contains(strings.Join(flagCompletions("use"), " "), "--no-restart") {
		t.Errorf("use flags = %q", flagCompletions("use"))
	}
}

// Inside a shell that exports a kae-managed CODEX_HOME (a bound directory or a
// global isolation), the probe and the restart still reach the real home's
// daemon, and the manual step names the real home: the bare command typed in
// that shell would restart the bound home's daemon instead.
//
// The exported home is a bound directory's, or the account-scoped home that
// kae run codex prepares; a probe must not go to that home's managed socket
// either. kae run's own App Server listens on a private local Unix socket
// outside any Codex home (docs/ADAPTERS.md § Codex shared-config launch), so it
// is out of the probe's reach by construction and is not modeled here.
func TestBoundShellReachesAndNamesTheRealHomeDaemon(t *testing.T) {
	homes := []struct {
		name string
		path func(*App) string
	}{
		{"bound directory", func(app *App) string { return app.Paths.GlobalIsolatedHomeDir(constants.ToolCodex, "main") }},
		{"kae run home", func(app *App) string { return app.codexSharedRunHome("main") }},
	}
	for _, home := range homes {
		for _, noRestart := range []bool{true, false} {
			f := newResidentFixture(t)
			f.withDaemon(t, residentSide)
			f.stubRestart(t, f.restartTo(t))
			realSpec := f.holder.ResidentDaemon(f.app.Env)
			bound := home.path(f.app)
			if err := os.MkdirAll(bound, 0o700); err != nil {
				t.Fatal(err)
			}
			inner, innerLookup := f.app.Env.Getenv, f.app.Env.LookupEnv
			f.app.Env.Getenv = func(key string) string {
				if key == "CODEX_HOME" {
					return bound
				}
				return inner(key)
			}
			f.app.Env.LookupEnv = func(key string) (string, bool) {
				if key == "CODEX_HOME" {
					return bound, true
				}
				return innerLookup(key)
			}
			// The bound home's own daemon already holds the target: a probe that went
			// there would read matches and restart nothing.
			boundDaemon := startFakeDaemon(t, accountReadReply(residentMain))
			linkSocket(t, f.app, f.holder, boundDaemon.socket)
			canonicalBound, err := filepath.EvalSymlinks(bound)
			if err != nil {
				t.Fatal(err)
			}
			if got := f.holder.ResidentDaemon(f.app.Env).Socket; !strings.HasPrefix(got, canonicalBound) {
				t.Fatalf("%s: fixture: socket %s is not under %s", home.name, got, canonicalBound)
			}

			_, stderr := f.use(t, context.Background(), commonOpts{Format: formatJSON, NoRestart: noRestart}, constants.ToolCodex, "main")
			if n := boundDaemon.accepted.Load(); n != 0 {
				t.Errorf("%s, noRestart=%v: the exported home's daemon was probed %d times", home.name, noRestart, n)
			}
			manual := "CODEX_HOME=" + shellSingleQuote(strings.TrimPrefix(realSpec.Env[0], "CODEX_HOME=")) +
				" codex app-server daemon restart"
			if noRestart {
				if !strings.Contains(stderr, "kae does not restart the managed daemon (--no-restart); to move it to the live account, run: "+manual+"\n") {
					t.Errorf("%s: the manual step does not name the real home %q:\n%s", home.name, manual, stderr)
				}
				continue
			}
			if f.restartCount() != 1 {
				t.Fatalf("%s: restarted %d times, want once (the real home's daemon differs)", home.name, f.restartCount())
			}
			if want := strings.TrimPrefix(realSpec.Env[0], "CODEX_HOME="); f.restarts[0].codexHome != want {
				t.Errorf("%s: the restart sees CODEX_HOME=%s, want the real home %s", home.name, f.restarts[0].codexHome, want)
			}
		}
	}
}

// Outside such a shell the manual step is the bare command.
func TestResidentRestartCommandIsBareForTheRealHome(t *testing.T) {
	f := newResidentFixture(t)
	f.app.pinnedGlobalScope()
	if got := f.app.residentRestartCommand(f.holder, f.holder.ResidentDaemon(f.app.Env)); got != "codex app-server daemon restart" {
		t.Errorf("command = %q", got)
	}
}

// --auto is the hook shape and --no-restart opts out; neither stands for the
// other.
func TestParseUseFlagsWiresTheResidentFlags(t *testing.T) {
	for _, tc := range []struct {
		flags           []string
		hook, noRestart bool
	}{
		{nil, false, false},
		{[]string{"--auto"}, true, false},
		{[]string{"--no-restart"}, false, true},
		{[]string{"--auto", "--no-restart", "--yes"}, true, true},
	} {
		opts, _, ok := parseUseFlags(tc.flags)
		if !ok {
			t.Fatalf("%q: parse failed", tc.flags)
		}
		if opts.ResidentHook != tc.hook || opts.NoRestart != tc.noRestart {
			t.Errorf("%q: ResidentHook=%v NoRestart=%v, want %v %v", tc.flags, opts.ResidentHook, opts.NoRestart, tc.hook, tc.noRestart)
		}
	}
}

// A restart command still running at the limit is restart_pending: kae stops
// waiting, leaves it running (runner.LaunchWithEnv's ErrStillRunning), warns with
// the manual step for a restart that does not go on, and does not probe the
// daemon again; the switch stays applied.
func TestRestartLeftRunningAtTheLimit(t *testing.T) {
	f := newResidentFixture(t)
	d := f.withDaemon(t, residentSide)
	f.app.residentRestartTimeout = 50 * time.Millisecond
	var deadline time.Duration
	var probesBefore int32
	saved := runner.LaunchWithEnv
	t.Cleanup(func() { runner.LaunchWithEnv = saved })
	runner.LaunchWithEnv = func(ctx context.Context, req runner.Request) (string, int, error) {
		if dl, ok := ctx.Deadline(); ok {
			deadline = time.Until(dl)
		}
		probesBefore = d.accepted.Load()
		<-ctx.Done()
		return "", -1, runner.ErrStillRunning
	}
	stdout, stderr := f.use(t, context.Background(), commonOpts{Format: formatJSON}, constants.ToolCodex, "main")
	wantCodexResidents(t, stdout, "switch_report", daemonEntry(constants.ResidentObservedDiffers, constants.ResidentOutcomeRestartPending), sessionEntry)
	const want = "kae: warning: codex: codex app-server daemon restart did not finish in time, so kae left it running and stopped waiting; it may be waiting for running tasks to finish before it restarts the managed daemon; the switch is kept; if the managed daemon does not restart, run: codex app-server daemon restart\n"
	if !strings.Contains(stderr, want) {
		t.Errorf("stderr lacks %q:\n%s", want, stderr)
	}
	if got := d.accepted.Load(); got != probesBefore {
		t.Errorf("the daemon was probed %d more times after a pending restart", got-probesBefore)
	}
	if strings.Contains(stderr, "to retry") {
		t.Errorf("a pending restart was reported as failed:\n%s", stderr)
	}
	if deadline <= 0 || deadline > 50*time.Millisecond {
		t.Errorf("the restart ran with %v left, want at most the 50ms limit", deadline)
	}
	if f.liveAccountID(t) != residentMain {
		t.Error("a pending restart rolled the switch back")
	}
}

// The production limit on the restart command is 30 s.
func TestRestartLimitDefault(t *testing.T) {
	if got := (&App{}).residentRestartLimit(); got != 30*time.Second {
		t.Errorf("default restart limit = %v, want 30s", got)
	}
}

// A launcher that answers exit 0 after the limit has passed restarted the daemon:
// only its ErrStillRunning makes a restart restart_pending, not the limit itself.
func TestRestartExitingZeroAfterTheLimitIsRestarted(t *testing.T) {
	f := newResidentFixture(t)
	f.withDaemon(t, residentSide)
	f.app.residentRestartTimeout = 20 * time.Millisecond
	f.stubRestart(t, f.restartTo(t))
	inner := runner.LaunchWithEnv
	runner.LaunchWithEnv = func(ctx context.Context, req runner.Request) (string, int, error) {
		<-ctx.Done()
		return inner(ctx, req)
	}
	stdout, _ := f.use(t, context.Background(), commonOpts{Format: formatJSON}, constants.ToolCodex, "main")
	wantCodexResidents(t, stdout, "switch_report", daemonEntry(constants.ResidentObservedDiffers, constants.ResidentOutcomeRestarted), sessionEntry)
}

// Through the real runner, a restart command that leaves a process running (as
// codex app-server daemon restart leaves the daemon) does not hold kae, and kae
// still reads the report it printed: the process inherits the stdout file, not a
// pipe kae waits on. A stand-in codex on a temporary PATH prints a report,
// backgrounds a sleep that holds its stdout and exits 0. Neither touches HOME,
// and no real codex runs.
func TestRestartDoesNotWaitForWhatItLeavesRunning(t *testing.T) {
	f := newResidentFixture(t)
	f.withDaemon(t, residentSide)
	// The background sleep outlasts the limit, so a kae that waited for it would
	// read restart_pending; the limit is wide enough for a loaded machine to start
	// the script.
	f.app.residentRestartTimeout = 3 * time.Second
	report := strings.TrimSuffix(restartedReport(f.holder.ResidentDaemon(f.app.Env).Socket), "\n")
	standInCodex(t, "#!/bin/sh\nprintf '%s\\n' '"+report+"'\nsleep 10 &\nexit 0\n")
	stdout, _ := f.use(t, context.Background(), commonOpts{Format: formatJSON}, constants.ToolCodex, "main")
	wantCodexResidents(t, stdout, "switch_report", daemonEntry(constants.ResidentObservedDiffers, constants.ResidentOutcomeRestarted), sessionEntry)
}

// Through the real runner, a restart command still running at the limit is not
// killed: kae returns restart_pending, and the command goes on to finish its work
// afterwards, as upstream's restart starts the new daemon only after the old one
// has stopped. dash is covered by the runner's own test.
func TestRestartStillRunningAtTheLimitKeepsRunning(t *testing.T) {
	f := newResidentFixture(t)
	f.withDaemon(t, residentSide)
	f.app.residentRestartTimeout = 100 * time.Millisecond
	marker := filepath.Join(t.TempDir(), "restarted")
	standInCodex(t, fmt.Sprintf("#!/bin/sh\nsleep 1\necho done > '%s'\n", marker))
	// Time the restart alone, not the whole switch, and look for the marker as it
	// returns, so a loaded machine's slower transaction counts against neither.
	var waited time.Duration
	finishedInTime := false
	launch := runner.LaunchWithEnv
	runner.LaunchWithEnv = func(ctx context.Context, req runner.Request) (string, int, error) {
		start := time.Now()
		out, code, err := launch(ctx, req)
		waited = time.Since(start)
		_, statErr := os.Stat(marker)
		finishedInTime = statErr == nil
		return out, code, err
	}
	stdout, _ := f.use(t, context.Background(), commonOpts{Format: formatJSON}, constants.ToolCodex, "main")
	if finishedInTime {
		t.Fatal("the restart finished within the limit; the test proves nothing")
	}
	if waited <= 0 || waited > 700*time.Millisecond {
		t.Errorf("kae waited %v for the restart, want about the 100ms limit", waited)
	}
	wantCodexResidents(t, stdout, "switch_report", daemonEntry(constants.ResidentObservedDiffers, constants.ResidentOutcomeRestartPending), sessionEntry)
	if !pathAppears(marker, 5*time.Second) {
		t.Fatal("the restart command did not go on after kae stopped waiting for it")
	}
}

// pathAppears polls for path for at most within and reports whether it appeared.
func pathAppears(path string, within time.Duration) bool {
	for deadline := time.Now().Add(within); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

// standInCodex puts an executable codex with script on a temporary PATH and
// restores the real runner.LaunchWithEnv for the test.
func standInCodex(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	writeFile(t, filepath.Join(bin, "codex"), script)
	if err := os.Chmod(filepath.Join(bin, "codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/bin:/usr/bin")
	saved := runner.LaunchWithEnv
	runner.LaunchWithEnv = osLaunchWithEnv
	t.Cleanup(func() { runner.LaunchWithEnv = saved })
}

// A restart command that cannot be started (no codex on PATH) is restart_failed
// with its own warning, not an exit status it never had.
func TestRestartThatCannotStart(t *testing.T) {
	f := newResidentFixture(t)
	f.withDaemon(t, residentSide)
	t.Setenv("PATH", t.TempDir())
	saved := runner.LaunchWithEnv
	runner.LaunchWithEnv = osLaunchWithEnv
	t.Cleanup(func() { runner.LaunchWithEnv = saved })
	stdout, stderr := f.use(t, context.Background(), commonOpts{Format: formatJSON}, constants.ToolCodex, "main")
	wantCodexResidents(t, stdout, "switch_report", daemonEntry(constants.ResidentObservedDiffers, constants.ResidentOutcomeRestartFailed), sessionEntry)
	if !strings.Contains(stderr, "kae: warning: codex: could not run codex app-server daemon restart (") ||
		!strings.Contains(stderr, "); the switch is kept, and the managed daemon may not be using the live account yet; to retry, run: codex app-server daemon restart\n") {
		t.Errorf("stderr lacks the could-not-run warning:\n%s", stderr)
	}
	if strings.Contains(stderr, "failed (exit") {
		t.Errorf("an unstarted command was reported with an exit status:\n%s", stderr)
	}
}

// The probe and the account-change check share one read of the target
// credential, in a run that may restart and so probes.
func TestResidentsBeforeSwitchReadsTheTargetOnce(t *testing.T) {
	f := newResidentFixture(t)
	f.withDaemon(t, residentSide)
	reads := 0
	target := func(context.Context) ([]byte, bool) {
		reads++
		return []byte(codexChatGPTAuth(residentMain, "codex-main-token")), true
	}
	var slot residentSlot
	_, stderr := captureStderr(t, func() int {
		f.app.residentsBeforeSwitch(context.Background(), constants.ToolCodex, target, &slot, residentMode{})
		return 0
	})
	if reads != 1 {
		t.Errorf("read the target %d times, want once", reads)
	}
	if f.daemon.accepted.Load() != 1 {
		t.Errorf("connected %d times, want once", f.daemon.accepted.Load())
	}
	if !reflect.DeepEqual([]residentEntry(slot.Residents), []residentEntry{
		daemonEntry(constants.ResidentObservedDiffers, constants.ResidentOutcomePlanned), sessionEntry,
	}) {
		t.Errorf("residents = %+v\n%s", slot.Residents, stderr)
	}
}

// runUseAuto is the hook shape by construction: called without ResidentHook,
// it still only warns, rather than announcing a restart it never runs.
func TestUseAutoIsTheHookShapeWithoutTheFlag(t *testing.T) {
	f := newResidentFixture(t)
	f.withDaemon(t, residentSide)
	code, stdout, stderr := captureBoth(t, func() int {
		return runUseAuto(context.Background(), f.app, commonOpts{Format: formatJSON}, "main", true)
	})
	mustExit(t, constants.ExitOK, code, stdout+stderr)
	wantCodexResidents(t, stdout, "apply_report", daemonEntry(constants.ResidentObservedPresent, constants.ResidentOutcomeWarned), sessionEntry)
	if !strings.Contains(stderr, warnHook+"\n") || strings.Contains(stderr, noticeRestart) {
		t.Errorf("stderr is not the hook's warning:\n%s", stderr)
	}
	if f.restartCount() != 0 {
		t.Error("the hook shape restarted the daemon")
	}
}

// When kae's probe became the first client of a daemon the run does not restart
// (matches or unknown), a warning says so and names the manual restart; a daemon
// the run restarts (differs), one another client initialized first, and a run
// that does not connect get none. The user agent itself is never printed.
func TestUseWarnsWhenTheProbeBecameTheOriginator(t *testing.T) {
	for _, tc := range []struct {
		name      string
		userAgent string
		answer    string
		opts      commonOpts
		warns     bool
	}{
		{"matches", probeOriginatorAgent, accountReadReply(residentMain), commonOpts{}, true},
		{"unknown", probeOriginatorAgent, apiKeyReply, commonOpts{}, true},
		{"differs, restarted", probeOriginatorAgent, accountReadReply(residentSide), commonOpts{}, false},
		{"another client first", otherOriginatorAgent, accountReadReply(residentMain), commonOpts{}, false},
		{"no-restart, not connected", probeOriginatorAgent, accountReadReply(residentMain), commonOpts{NoRestart: true}, false},
		{"hook, not connected", probeOriginatorAgent, accountReadReply(residentMain), commonOpts{ResidentHook: true}, false},
	} {
		for _, format := range []string{formatText, formatJSON} {
			f := newResidentFixture(t)
			d := f.withDaemon(t, residentSide)
			d.answers(tc.answer)
			d.initializes(tc.userAgent)
			f.stubRestart(t, f.restartTo(t))
			opts := tc.opts
			opts.Format = format
			stdout, stderr := f.use(t, context.Background(), opts, constants.ToolCodex, "main")
			if got := strings.Contains(stderr, warnOriginator+"\n"); got != tc.warns {
				t.Errorf("%s %s: originator warning present = %v, want %v:\n%s", tc.name, format, got, tc.warns, stderr)
			}
			for _, out := range []string{stdout, stderr} {
				if strings.Contains(out, uaMarker) || strings.Contains(out, "0.160.1") {
					t.Errorf("%s %s: the user agent was printed:\n%s", tc.name, format, out)
				}
			}
			assertNoResidentPII(t, stdout, stderr)
		}
	}
}

// A run that cannot restart does not connect: with the command leaving the
// account as it is, a present socket is silent and its outcome none; and
// `kae add --no-login` neither connects nor reports a daemon.
func TestRunsThatCannotRestartDoNotConnect(t *testing.T) {
	for _, opts := range []commonOpts{{NoRestart: true}, {ResidentHook: true}, {DryRun: true}} {
		f := newResidentFixture(t)
		d := f.withDaemon(t, residentMain)
		opts.Format = formatJSON
		// side is live: switching to side changes nothing.
		stdout, stderr := f.use(t, context.Background(), opts, constants.ToolCodex, "side")
		wantCodexResidents(t, stdout, "switch_report", daemonEntry(constants.ResidentObservedPresent, constants.ResidentOutcomeNone))
		if daemonLines(stderr) != "" {
			t.Errorf("%+v: a present daemon with no account change printed:\n%s", opts, stderr)
		}
		if n := d.accepted.Load(); n != 0 {
			t.Errorf("%+v: connected %d time(s)", opts, n)
		}
	}
	for _, dryRun := range []bool{false, true} {
		f := newResidentFixture(t)
		d := f.withDaemon(t, residentMain)
		code, stdout, stderr := captureBoth(t, func() int {
			return runCapture(context.Background(), f.app, commonOpts{Format: formatJSON, DryRun: dryRun}, constants.ToolCodex, "side")
		})
		mustExit(t, constants.ExitOK, code, stdout+stderr)
		if got := codexResidents(t, stdout, "capture_report")[constants.ToolCodex]; len(got) != 0 {
			t.Errorf("add --no-login dry-run=%v: residents = %+v, want []", dryRun, got)
		}
		if daemonLines(stderr) != "" {
			t.Errorf("add --no-login dry-run=%v printed:\n%s", dryRun, stderr)
		}
		if n := d.accepted.Load(); n != 0 {
			t.Errorf("add --no-login dry-run=%v connected %d time(s)", dryRun, n)
		}
	}
}
