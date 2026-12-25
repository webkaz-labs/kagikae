package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// namedReloginCommands are the commands a step of codexAppReloginStep can name.
var namedReloginCommands = regexp.MustCompile("kae (?:run codex main|add --restore codex main|relogin codex(?: main(?: --browser-login (?:prepare|apply)| --device-code)?)?)")

// TestAppReloginStepsGoThrough runs the commands kae app open names, through the
// code behind them, for each state the account's logins can be in.
func TestAppReloginStepsGoThrough(t *testing.T) {
	const (
		run     = "run kae run codex main, quit Codex, "
		browser = "run kae relogin codex main --browser-login prepare, then kae relogin codex main --browser-login apply"
		device  = "run kae relogin codex main --device-code"
		plain   = "run kae relogin codex main"
	)
	for _, tc := range []struct {
		name         string
		store        string // whose login the shared-config store has; "" is no store
		lacks        []string
		refreshed    bool // Codex renews its copy during kae run
		renewedHome  bool // the ordinary login is never the expired one
		noRefresh    bool // the ordinary login has no refresh token
		apiKey       bool // the shared-config login has an API key too
		active       bool
		noChrome     bool
		signInTimes  bool // every login carries the time of its sign-in
		step         string
		lastsForGood bool // the watch renews the login from then on
	}{
		{name: "only added", step: run + browser, lastsForGood: true},
		{name: "only added, renewed by Codex", refreshed: true, step: run + browser, lastsForGood: true},
		{name: "only added, saved login unmarked", lacks: []string{"saved"}, step: run + browser},
		{name: "only added, saved login unmarked, renewed by Codex", lacks: []string{"saved"}, refreshed: true, step: run + browser},
		{name: "only added, ordinary login unmarked", lacks: []string{"ordinary"}, step: run + browser},
		{name: "only added, no Chrome profile", noChrome: true, step: run + device, lastsForGood: true},
		{name: "only added, newer ordinary login", renewedHome: true, step: run + browser, lastsForGood: true},
		{name: "the saved login's copy", store: "saved", step: plain, lastsForGood: true},
		{name: "the saved login's copy, both unmarked", store: "saved", lacks: []string{"saved", "ordinary"}, step: plain},
		{name: "the ordinary login's copy", store: "ordinary", step: plain, lastsForGood: true},
		{name: "signed out", store: "missing", step: plain, lastsForGood: true},
		{name: "signed out, ordinary login unmarked", store: "missing", lacks: []string{"ordinary"}, step: plain},
		{name: "signed out, ordinary login without a refresh token", store: "missing", noRefresh: true, step: plain},
		{name: "signed out, both unmarked with sign-in times", store: "missing", lacks: []string{"saved", "ordinary"}, signInTimes: true, step: plain, lastsForGood: true},
		{name: "independent", store: "own", lastsForGood: true},
		{name: "both unmarked with sign-in times", store: "own", lacks: []string{"saved", "ordinary"}, signInTimes: true, lastsForGood: true},
		{name: "saved login unmarked", store: "own", lacks: []string{"saved"}, step: browser},
		{name: "ordinary login unmarked", store: "own", lacks: []string{"ordinary"}, step: browser},
		{name: "both unmarked", store: "own", lacks: []string{"saved", "ordinary"}, step: browser},
		{name: "both unmarked, no Chrome profile", store: "own", lacks: []string{"saved", "ordinary"}, noChrome: true, step: device},
		{name: "with an API key", store: "own", apiKey: true, step: browser, lastsForGood: true},
		{name: "another account's", store: "other", step: "run kae add --restore codex main"},
		{name: "another account's, active", store: "other", active: true, step: "run kae relogin codex"},
	} {
		for _, expired := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/expired=%t", tc.name, expired), func(t *testing.T) {
				t.Chdir(t.TempDir())
				app, _ := codexAppFixture(t)
				enabled := true
				app.Config.AutomaticLoginMaintenance = &enabled
				configureBrowserVerificationFixture(t, app)
				writeFile(t, app.ConfigPath, fixtureMappedChromeConfig)
				if tc.noChrome {
					app.Config.Browser = nil
					writeFile(t, app.ConfigPath, "version = 1\n")
				}
				ends := app.Now().Add(48 * time.Hour)
				if expired {
					ends = app.Now().Add(-time.Minute)
				}
				login := func(grant string) []byte {
					payload := runningCodexLoginFixture(app.Now().Add(-time.Hour), ends, grant, grant+"-canary")
					if slices.Contains(tc.lacks, grant) {
						payload = bytes.ReplaceAll(payload, fmt.Appendf(nil, "\"login_owner_id\":%q,", grant), nil)
					}
					if tc.signInTimes {
						payload = withCodexClaimTime(t, payload, "auth_time", app.Now().Add(-time.Duration(len(grant))*time.Hour))
					}
					return payload
				}
				seedCodexAppAccount(t, app, "main", officialQuotaFixtureUser, login("saved"))
				if expired && tc.renewedHome {
					ends = app.Now().Add(48 * time.Hour)
				}
				ordinary := login("ordinary")
				if tc.noRefresh {
					ordinary = bytes.ReplaceAll(ordinary, []byte(`"refresh_token":"ordinary-canary",`), nil)
				}
				writeFile(t, codexAuthFile(app), string(ordinary))
				if tc.active {
					if _, err := app.mutateState(func(st *state.State) { st.Active[constants.ToolCodex] = "main" }); err != nil {
						t.Fatal(err)
					}
				}
				home := app.codexSharedRunHome("main")
				store := filepath.Join(home, codexSharedAuthFile)
				if tc.store != "" {
					writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
				}
				switch tc.store {
				case "", "missing":
				case "other":
					writeFile(t, store, string(codexAppFixtureLogin(officialQuotaFixtureOtherUser, ends, "other-canary")))
				default:
					payload := login(tc.store)
					if tc.apiKey {
						payload = bytes.Replace(payload, []byte("{"), []byte(`{"OPENAI_API_KEY":"key-canary",`), 1)
					}
					writeFile(t, store, string(payload))
				}
				withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
					if tc.refreshed {
						writeFile(t, store, strings.ReplaceAll(readFile(t, store), "saved-canary", "renewed-canary"))
					}
					return constants.ExitOK, nil
				})

				rounds := 0
				approve := func(dir string) (codex.OfficialQuotaPrincipal, error) {
					ends = app.Now().Add(time.Duration(rounds+2) * 48 * time.Hour)
					grant := fmt.Sprintf("approved-%d", rounds)
					user, _ := adapter.NewResidentAccount(officialQuotaFixtureUser)
					workspace, _ := adapter.NewResidentAccount(officialQuotaFixtureWorkspace)
					return codex.OfficialQuotaPrincipal{User: user, Workspace: workspace},
						os.WriteFile(filepath.Join(dir, "codex", codexSharedAuthFile), login(grant), 0o600)
				}
				inChrome := func(_ context.Context, _, dir string, _ []string, _ func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
					return approve(dir)
				}
				execute := func(command string) {
					t.Helper()
					var err error
					switch command {
					case "kae run codex main":
						want := constants.ExitOK
						if expired && tc.renewedHome {
							want = constants.ExitAuthMissing // and the next command goes on from there
						}
						code, stdout, stderr := captureBoth(t, func() int {
							return runRun(t.Context(), app, commonOpts{Format: formatText}, runModeDefault, constants.ToolCodex, "main", []string{"codex", "exec", "fixture"})
						})
						mustExit(t, want, code, stdout+stderr)
					case "kae add --restore codex main", "kae relogin codex":
						ends = app.Now().Add(time.Duration(rounds+2) * 48 * time.Hour)
						err = testBackend(t, app).Set(t.Context(), account.SecretRef(constants.ToolCodex, "main", "auth"), login("saved"))
					case "kae relogin codex main":
						_, err = app.reloginManagedCodex(t.Context(), "main", inChrome)
					case "kae relogin codex main --device-code":
						_, err = app.reloginManagedCodexDeviceCode(t.Context(), "main", func(_ context.Context, _, dir string, _ []string) (codex.OfficialQuotaPrincipal, error) {
							return approve(dir)
						})
					default:
						_, err = app.preparedCodexRelogin(t.Context(), "main", command[strings.LastIndex(command, " ")+1:], inChrome)
					}
					if err != nil {
						t.Fatalf("%s = %v", command, err)
					}
				}
				follow := func(text string) {
					t.Helper()
					commands := namedReloginCommands.FindAllString(text, -1)
					if len(commands) == 0 {
						t.Fatalf("no command in %q", text)
					}
					for _, command := range commands {
						execute(command)
					}
					rounds++
				}

				if expired && !tc.renewedHome {
					step := tc.step
					if step == "" {
						step = plain
					}
					code, stdout, stderr := runApp(t, app, "open", "codex", "main")
					mustExit(t, constants.ExitAuthMissing, code, stdout+stderr)
					if !strings.Contains(stderr, "To renew it, "+step+", then retry.") {
						t.Fatalf("stderr lacks %q: %s", step, stderr)
					}
					if tc.step == "" {
						// Codex renews it, and the fixture has no Codex to start.
						var refused *cmdError
						if _, err := app.reloginManagedCodex(t.Context(), "main", inChrome); !errors.As(err, &refused) || refused.exit != constants.ExitUnsupported {
							t.Fatalf("%s = %v", plain, err)
						}
						return
					}
					follow(stderr)
				}
				// The first open tells how to go on; the next one tells it again unless the
				// login lasts for good.
				for range 2 {
					code, stdout, stderr := runApp(t, app, "open", "codex", "main", "--json")
					mustExit(t, constants.ExitOK, code, stdout+stderr)
					report := decodeReport[appOpenReportWire](t, stdout, "app_open_report")
					warnings := strings.Join(report.Warnings, "\n")
					if !report.AccessExpiresAt.Equal(ends) {
						t.Fatalf("round %d: the app's login ends %s, want %s", rounds, report.AccessExpiresAt, ends)
					}
					if tc.step == "" || rounds > 0 && tc.lastsForGood {
						if strings.Contains(warnings, "works in the app until") {
							t.Fatalf("round %d: %s", rounds, warnings)
						}
						return
					}
					if each := strings.Contains(warnings, "Each time one expires, "); each == tc.lastsForGood {
						t.Fatalf("round %d: needed each time = %t: %s", rounds, each, warnings)
					}
					if rounds == 0 && !strings.Contains(warnings, ", "+tc.step+", then run kae app open codex main.") {
						t.Fatalf("warnings lack %q: %s", tc.step, warnings)
					}
					follow(warnings)
				}
			})
		}
	}
}

// A login that a running shared server uses is renewed through that server. The
// reference of one that ended counts against the login only once a renewal is due.
func TestCodexLoginRenewableWhileServed(t *testing.T) {
	app, _ := codexAppFixture(t)
	home := app.codexSharedRunHome("side")
	renewable := func() bool {
		return app.codexLoginRenewable(t.Context(), "side", app.codexLoginRenewal(t.Context(), "side", app.sharedCodexCapture(t.Context(), "side")))
	}
	shareCodexLogin(t, app, "own", app.Now().Add(9*24*time.Hour))
	seedMissingCodexRuntime(t, home)
	app.codexSocketUnusedForTest = func(context.Context, string, string) bool {
		t.Error("a login that is not due looked for the server's processes")
		return false
	}
	next := 0
	if report, err := app.foregroundReloginWatchPass(t.Context(), &next); err != nil || len(report.Accounts) != 1 || report.Accounts[0].Status != constants.ReloginWatchNotDue {
		t.Fatalf("report = %+v, error = %v", report, err)
	}
	if !app.hasRunningCodexReference("side") || !renewable() {
		t.Error("the reference of a server that ended keeps a login that is not due from being renewable")
	}
	socket := filepath.Join(home, "app-server-control", "app-server-control.sock")
	writeFile(t, socket, "")
	if renewable() {
		t.Error("a login with the socket of a daemon counts as renewable")
	}
	if err := os.Remove(socket); err != nil {
		t.Fatal(err)
	}
	shareCodexLogin(t, app, "own", app.Now().Add(time.Minute))
	if renewable() {
		t.Error("a due login with a leftover reference counts as renewable")
	}
	held, err := lock.AcquireShared(app.Paths.LocksDir(), codexSharedRunLockName("side"))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	if !renewable() {
		t.Error("the login of a running server does not count as renewable")
	}
}
