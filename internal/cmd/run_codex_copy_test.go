package cmd

import (
	"context"
	"fmt"
	"io/fs"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/envprofile"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// fakeCodex is a codex that, like the real one, renews a login unless another
// program supplies its tokens, and deletes auth.json on sign-out. It reports itself in $SEEN and stays
// until $PEERS of them run at once and $SEEN/go exists.
const fakeCodex = `#!/bin/sh
set -eu
me="$SEEN/$(echo "$KAE_ACCOUNT" | tr / -).$$"
printf '%s\n' "$CODEX_HOME" "${CODEX_REVOKE_TOKEN_URL_OVERRIDE-unset}" "$*" > "$me.env"
cp "$CODEX_HOME/auth.json" "$me.first"
cat "$CODEX_HOME/config.toml" > "$me.config" 2>/dev/null || :
if [ "${SAVE_RULE-}" ]; then
  mkdir "$CODEX_HOME/rules" 2>/dev/null || :
  echo "$SAVE_RULE" >> "$CODEX_HOME/rules/default.rules"
fi
: > "$me.up"
n=0
until [ "$(ls "$SEEN" | grep -c '\.up$')" -ge "$PEERS" ] && [ -e "$SEEN/go" ]; do
  n=$((n+1)); [ "$n" -lt 600 ] || exit 90
  sleep 0.05
done
cp "$CODEX_HOME/auth.json" "$me.last"
if ! grep -q '"auth_mode":"chatgptAuthTokens"' "$CODEX_HOME/auth.json"; then
  sed 's/-grant"/-grant-rotated"/' "$CODEX_HOME/auth.json" > "$CODEX_HOME/auth.new"
  chmod 600 "$CODEX_HOME/auth.new"; mv "$CODEX_HOME/auth.new" "$CODEX_HOME/auth.json"
fi
[ "${SIGN_OUT-}" != 1 ] || rm -f "$CODEX_HOME/auth.json"
`

type codexCopyFixture struct {
	app  *App
	seen string
}

func newCodexCopyFixture(t *testing.T) codexCopyFixture {
	t.Helper()
	t.Chdir(t.TempDir())
	app := testApp(t, nil)
	isolateProcessEnv(t, app)
	bin, seen := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(bin, "codex"), fakeCodex)
	if err := os.Chmod(filepath.Join(bin, "codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	t.Setenv("SEEN", seen)
	// Real processes, and only the fake: never a codex that is installed.
	if found, err := exec.LookPath("codex"); err != nil || found != filepath.Join(bin, "codex") {
		t.Fatalf("codex resolves to %q, %v", found, err)
	}
	stubbed := runner.RunInteractive
	runner.RunInteractive = osRunInteractive
	t.Cleanup(func() { runner.RunInteractive = stubbed })
	writeFile(t, filepath.Join(app.Env.Home, ".codex", "config.toml"), "cli_auth_credentials_store = \"file\"\n")
	if err := os.MkdirAll(filepath.Join(app.Env.Home, ".codex", codex.HistoryItem), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, user := range map[string]string{"main": officialQuotaFixtureUser, "side": officialQuotaFixtureOtherUser} {
		login := codexAppFixtureLogin(user, app.Now().Add(time.Hour), name+"-grant")
		seedCodexAppAccount(t, app, name, user, login)
		writeFile(t, filepath.Join(app.codexSharedRunHome(name), codexSharedSeededFile), "")
		writeFile(t, filepath.Join(app.codexSharedRunHome(name), codexSharedAuthFile), string(login))
	}
	writeFile(t, codexAuthFile(app), string(codexAppFixtureLogin(officialQuotaFixtureUser, app.Now().Add(time.Hour), "main-grant")))
	return codexCopyFixture{app, seen}
}

// saved is every login that can be renewed: both snapshots, both shared-config
// stores and the ordinary home.
func (f codexCopyFixture) saved(t *testing.T) map[string]string {
	t.Helper()
	logins := map[string]string{"ordinary": readFile(t, codexAuthFile(f.app))}
	for _, name := range []string{"main", "side"} {
		logins["store "+name] = readFile(t, filepath.Join(f.app.codexSharedRunHome(name), codexSharedAuthFile))
		payload, _, err := testBackend(t, f.app).Get(t.Context(), account.SecretRef(constants.ToolCodex, name, "auth"))
		if err != nil {
			t.Fatal(err)
		}
		logins["snapshot "+name] = string(payload)
	}
	return logins
}

func (f codexCopyFixture) hold(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		holdLock(t, f.app, codexSharedRunLockName(name))
	}
}

// denyCodexItems keeps items of the real Codex home out of the other homes.
func denyCodexItems(app *App, items ...string) {
	app.Config.Tools[constants.ToolCodex] = config.Tool{SharedDenylistExtra: items}
}

func holdLock(t *testing.T, app *App, name string) *lock.Lock {
	t.Helper()
	held, err := lock.Acquire(app.Paths.LocksDir(), name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(held.Release)
	return held
}

// loginFor is a login of main or side that ends in the given time.
func (f codexCopyFixture) loginFor(name string, in time.Duration) []byte {
	user := map[string]string{"main": officialQuotaFixtureUser, "side": officialQuotaFixtureOtherUser}[name]
	return codexAppFixtureLogin(user, f.app.Now().Add(in), name+"-grant")
}

// runCopyOf is the copy of login that a second Codex gets.
func runCopyOf(login []byte, name string) string {
	return strings.Replace(withoutFixtureRefresh(login, name+"-grant"), `"auth_mode":"chatgpt"`, `"auth_mode":"chatgptAuthTokens"`, 1)
}

func (f codexCopyFixture) store(name string) string {
	return filepath.Join(f.app.codexSharedRunHome(name), codexSharedAuthFile)
}

func (f codexCopyFixture) copyAuth(name string) string {
	return filepath.Join(f.app.codexRunCopyHome(name), codexSharedAuthFile)
}

// launch runs child for codex/name and fails if it prints part of a login.
func (f codexCopyFixture) launch(t *testing.T, name string, child ...string) (int, string) {
	t.Helper()
	code, stdout, stderr := captureBoth(t, func() int {
		return f.app.runCodexSharedConfig(t.Context(), commonOpts{Format: formatText}, runTarget{Tool: constants.ToolCodex, Account: name}, child)
	})
	for _, part := range []string{"-grant", "eyJ", officialQuotaFixtureUser, officialQuotaFixtureOtherUser} {
		if strings.Contains(stdout+stderr, part) {
			t.Errorf("%q printed part of a login: %s", child, stdout+stderr)
		}
	}
	return code, stderr
}

// launchAlone is launch for a fake codex that waits for nothing.
func (f codexCopyFixture) launchAlone(t *testing.T, name string, child ...string) (int, string) {
	t.Helper()
	t.Setenv("PEERS", "1")
	writeFile(t, filepath.Join(f.seen, "go"), "")
	return f.launch(t, name, child...)
}

func (f codexCopyFixture) started(t *testing.T) int {
	t.Helper()
	up, err := filepath.Glob(filepath.Join(f.seen, "*.up"))
	if err != nil {
		t.Fatal(err)
	}
	return len(up)
}

// forget drops what the fake codex reported so far.
func (f codexCopyFixture) forget(t *testing.T) {
	t.Helper()
	reports, err := os.ReadDir(f.seen)
	if err != nil {
		t.Fatal(err)
	}
	for _, report := range reports {
		if err := os.Remove(filepath.Join(f.seen, report.Name())); err != nil {
			t.Fatal(err)
		}
	}
}

// run starts one Codex per name, calls meanwhile once all of them are up, lets
// them go on and returns what each reported under suffix, by account.
func (f codexCopyFixture) run(t *testing.T, meanwhile func(), names ...string) func(suffix string) map[string][]string {
	t.Helper()
	t.Setenv("PEERS", fmt.Sprint(len(names)))
	codes := make([]int, len(names))
	var group sync.WaitGroup
	for i, name := range names {
		group.Go(func() {
			codes[i] = f.app.runCodexSharedConfig(t.Context(), commonOpts{Format: formatText}, runTarget{Tool: constants.ToolCodex, Account: name}, []string{"codex", "exec", "hi"})
		})
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if up, _ := filepath.Glob(filepath.Join(f.seen, "*.up")); len(up) == len(names) {
			break
		}
		if time.Now().After(deadline) {
			t.Error("the launches did not run at the same time")
			break
		}
	}
	if meanwhile != nil {
		meanwhile()
	}
	writeFile(t, filepath.Join(f.seen, "go"), "")
	group.Wait()
	for i, code := range codes {
		if code != 0 {
			t.Fatalf("codex/%s exited %d", names[i], code)
		}
	}
	return func(suffix string) map[string][]string {
		found := map[string][]string{}
		paths, _ := filepath.Glob(filepath.Join(f.seen, "*."+suffix))
		for _, path := range paths {
			name := strings.TrimPrefix(strings.Split(filepath.Base(path), ".")[0], "codex-")
			found[name] = append(found[name], readFile(t, path))
		}
		return found
	}
}

func sameLogins(t *testing.T, before, after map[string]string) {
	t.Helper()
	for place, login := range before {
		if after[place] != login {
			t.Errorf("the login of %s changed", place)
		}
	}
}

func TestCodexRunsBesideAnotherUserOfTheLogin(t *testing.T) {
	for _, tc := range []struct {
		name    string
		names   []string
		signOut bool
	}{
		{name: "two accounts", names: []string{"main", "side"}},
		{name: "one account twice and another", names: []string{"main", "main", "side"}},
		{name: "two accounts sign out", names: []string{"main", "side"}, signOut: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCodexCopyFixture(t)
			if tc.signOut {
				t.Setenv("SIGN_OUT", "1")
			}
			f.hold(t, "main", "side")
			before := f.saved(t)
			seen := f.run(t, nil, tc.names...)
			sameLogins(t, before, f.saved(t))
			count := 0
			for name, logins := range seen("first") {
				for _, login := range logins {
					count++
					if login != runCopyOf([]byte(before["store "+name]), name) {
						t.Errorf("codex/%s did not get a copy of its own login that Codex cannot renew", name)
					}
				}
			}
			if count != len(tc.names) {
				t.Errorf("%d launches reported, want %d", count, len(tc.names))
			}
			for name, envs := range seen("env") {
				for _, env := range envs {
					lines := strings.Split(env, "\n")
					if !f.app.isLoginCopyHome(lines[0]) || filepath.Base(lines[0]) != name || lines[1] != codexAppNoRevokeURL || lines[2] != strings.Join(sharedDatabases(t, f.app), " ")+" --no-daemon exec hi" {
						t.Errorf("codex/%s started with %q", name, lines)
					}
				}
			}
		})
	}
}

// The shared ChatGPT app uses the login of the ordinary home, which a Codex on a copy
// neither changes nor counts as an app of.
func TestCodexOnCopyLeavesTheSharedChatGPTNamed(t *testing.T) {
	f := newCodexCopyFixture(t)
	f.app.desktopGOOS = "darwin"
	f.app.desktopApps = func(adapter.ResidentHolder) []string { return []string{chatGPTBundleID} }
	runs := runner.Default
	runner.Default = &fakeChatGPTs{t: t, pids: []int{4242}}
	t.Cleanup(func() { runner.Default = runs })
	login, ok := (codex.Codex{}).CredentialLoginDigest([]byte(readFile(t, codexAuthFile(f.app))))
	if !ok {
		t.Fatal("the fixture login has no digest")
	}
	switched := f.app.Now()
	if _, err := f.app.mutateState(func(st *state.State) {
		st.Active[constants.ToolCodex] = "main"
		st.SessionAdoption = &state.SessionAdoption{Codex: &state.CodexAdoptionReceipt{SwitchedAt: switched, Account: "main", TargetLogin: login}}
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.app.recordCodexLoginChange(false); err != nil {
		t.Fatal(err)
	}
	f.app.processBirthForTest = func(int) (string, error) { return fmt.Sprintf("%d.0", switched.Unix()+1), nil }
	change := readFile(t, f.app.Paths.CodexLoginChangeFile())
	check := func(when string, app *App) {
		t.Helper()
		// Not the command: capturing its output would race with the launches.
		for _, light := range []bool{false, true} {
			if got := app.readSharedChatGPT(t.Context(), chatGPTBundleID, light); got.Running == nil || !*got.Running || got.Account != "main" {
				t.Errorf("%s: shared = %+v (light %t)", when, got, light)
			}
		}
		if own := app.runningCodexApps(); len(own) != 0 {
			t.Errorf("%s: apps of kae's = %v", when, own)
		}
		if got := readFile(t, f.app.Paths.CodexLoginChangeFile()); got != change {
			t.Errorf("%s: the recorded login change became %s", when, got)
		}
	}
	t.Setenv("SIGN_OUT", "1")
	f.hold(t, "main", "side")
	f.run(t, func() {
		check("while two run", f.app)
		shell := *f.app
		shell.Env.Getenv = func(key string) string {
			if key == "CODEX_HOME" {
				return f.app.codexRunCopyHome("side")
			}
			return f.app.Env.Getenv(key)
		}
		check("in a shell of one", &shell)
	}, "main", "side")
	check("after they signed out", f.app)
}

func TestCodexOnCopyTakesEveryLaunchForm(t *testing.T) {
	const thread = "12345678-1234-1234-1234-123456789abc"
	for _, child := range [][]string{
		{"codex"},
		{"codex", "--no-daemon"},
		{"codex", "resume", thread},
		{"codex", "exec", "hi"},
		{"codex", "exec", "resume", thread, "hi"},
		{"codex", "exec", "--", "login"},
	} {
		f := newCodexCopyFixture(t)
		f.hold(t, "side")
		code, stderr := f.launchAlone(t, "side", child...)
		mustExit(t, constants.ExitOK, code, stderr)
		if f.started(t) != 1 || !strings.Contains(stderr, "codex/side is already in use, so this Codex runs on a copy of its login") {
			t.Errorf("%q: %d started, %s", child, f.started(t), stderr)
		}
	}
}

// Two accounts that nothing else uses each renew their own store.
func TestCodexRunsOfFreeAccountsMakeNoCopy(t *testing.T) {
	f := newCodexCopyFixture(t)
	before := f.saved(t)
	f.run(t, nil, "main", "side")
	after := f.saved(t)
	for _, name := range []string{"main", "side"} {
		if want := strings.Replace(before["store "+name], name+"-grant", name+"-grant-rotated", 1); after["store "+name] != want {
			t.Errorf("codex/%s did not renew its own store alone", name)
		}
		delete(before, "store "+name)
		if _, err := os.Lstat(f.app.codexRunCopyHome(name)); err == nil {
			t.Errorf("codex/%s got a copy", name)
		}
	}
	sameLogins(t, before, after)
}

// The launch that held the login ends first: the copy goes on, the next launch
// takes the login itself, and a renewal there reaches the copy.
func TestCodexOnCopyOutlivesTheHolder(t *testing.T) {
	f := newCodexCopyFixture(t)
	holder := holdLock(t, f.app, codexSharedRunLockName("side"))
	renewed := f.loginFor("side", 3*time.Hour)
	var seen func(string) map[string][]string
	meanwhile := func() {
		holder.Release()
		for home, want := range map[runner.CodexConnectionScope]int{f.app.codexConnectionScope("side"): 0, f.app.codexRunCopyScope("side"): 1} {
			if found, err := runner.ObserveCodexConnections(home, 0); err != nil || len(found) != want {
				t.Errorf("%s has the connections %+v, %v", home.Home, found, err)
			}
		}
		if code := f.app.runCodexConnectionStatus(t.Context(), commonOpts{Format: formatText}, "side", 0, ""); code != 0 {
			t.Errorf("connection status exits %d", code)
		}
		target, err := f.app.resolveReloginTarget(t.Context(), constants.ToolCodex, "side", constants.ReloginScopeSharedRun)
		if err != nil {
			t.Error(err)
		} else if evidence := f.app.reloginOccupancyEvidence(t.Context(), constants.ToolCodex, "side", target); evidence != "" {
			t.Errorf("a Codex on a copy counts as a user of the login: %s", evidence)
		}
		next, err := lock.Acquire(f.app.Paths.LocksDir(), codexSharedRunLockName("side"))
		if err != nil {
			t.Errorf("a Codex on a copy keeps the login in use: %v", err)
			return
		}
		next.Release()
		writeFile(t, f.store("side"), string(renewed))
		f.app.replaceCodexRunCopies(t.Context(), nil)
	}
	_, stdout, _ := captureBoth(t, func() int {
		seen = f.run(t, meanwhile, "side")
		return 0
	})
	if strings.Count(stdout, constants.RunConnectionDirect) != 1 {
		t.Errorf("connection status lists %s", stdout)
	}
	if got := seen("last")["side"]; len(got) != 1 || got[0] != runCopyOf(renewed, "side") {
		t.Error("the running Codex did not see the renewed login")
	}
	if readFile(t, f.store("side")) != string(renewed) {
		t.Error("the renewed login changed")
	}
}

func TestReloginWatchExtendsOnlyTheCopiesInUse(t *testing.T) {
	for _, tc := range []struct {
		name     string
		closed   bool
		declined bool
		busy     bool
		lapsed   bool // the account's logins have expired too
		present  func(f codexCopyFixture) string
		replaced bool
		warns    string
	}{
		{name: "in use", replaced: true},
		{name: "expired", present: func(f codexCopyFixture) string { return runCopyOf(f.loginFor("side", -time.Hour), "side") }, replaced: true},
		{name: "expired with every login", lapsed: true, warns: "Quit every Codex of this account, run kae relogin codex side"},
		{name: "closed", closed: true},
		{name: "maintenance turned off", declined: true},
		{name: "being prepared", busy: true},
		{name: "signed out", present: func(codexCopyFixture) string { return "" }},
		{name: "a login of its own", present: func(f codexCopyFixture) string { return string(f.loginFor("side", time.Hour)) }, warns: "has its own login"},
		{name: "a copy in the app's form", present: func(f codexCopyFixture) string {
			return withoutFixtureRefresh(f.loginFor("side", time.Hour), "side-grant")
		}, warns: "has its own login"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCodexCopyFixture(t)
			f.hold(t, "side")
			if code, stderr := f.launchAlone(t, "side", "codex", "exec", "hi"); code != 0 {
				t.Fatal(stderr)
			}
			path := f.copyAuth("side")
			if tc.present != nil {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if login := tc.present(f); login != "" {
					writeFile(t, path, login)
				}
			}
			before, _ := os.ReadFile(path) //nolint:gosec // fixture path
			renewed := f.loginFor("side", 3*time.Hour)
			if tc.lapsed {
				renewed = f.loginFor("side", -time.Minute)
				seedCodexAppAccount(t, f.app, "side", officialQuotaFixtureOtherUser, renewed)
			}
			writeFile(t, f.store("side"), string(renewed))
			if !tc.closed {
				client, err := lock.AcquireShared(f.app.Paths.LocksDir(), codexRunCopyClientsLock("side"))
				if err != nil {
					t.Fatal(err)
				}
				defer client.Release()
			}
			if tc.busy {
				holdLock(t, f.app, codexRunCopySetupLock("side"))
			}
			var consented func() bool
			if tc.declined {
				consented = func() bool { return false }
			}
			next := 0
			_, _, stderr := captureBoth(t, func() int {
				for range 2 {
					if _, err := f.app.checkReloginWatchMode(t.Context(), &next, consented, ""); err != nil {
						t.Error(err)
					}
				}
				return 0
			})
			if strings.Contains(stderr, "-grant") || strings.Count(stderr, "kae: warning: ") != map[bool]int{false: 0, true: 1}[tc.warns != ""] || !strings.Contains(stderr, tc.warns) {
				t.Errorf("stderr = %q", stderr)
			}
			want := string(before)
			if tc.replaced {
				want = runCopyOf(renewed, "side")
			}
			if after, _ := os.ReadFile(path); string(after) != want { //nolint:gosec // fixture path
				t.Error("the copy is not the expected one")
			}
			if readFile(t, f.store("side")) != string(renewed) {
				t.Error("the shared-config login changed")
			}
		})
	}
}

func TestCodexOnCopyRefusals(t *testing.T) {
	for _, tc := range []struct {
		name  string
		child []string
		setup func(t *testing.T, f codexCopyFixture)
		warns string
	}{
		{name: "another program", child: []string{"sh", "-c", "exit 0"}},
		{name: "signing in", child: []string{"codex", "login"}},
		{name: "signing out", child: []string{"codex", "logout"}},
		{name: "every login expired", setup: func(t *testing.T, f codexCopyFixture) {
			old := f.loginFor("side", -time.Minute)
			seedCodexAppAccount(t, f.app, "side", officialQuotaFixtureOtherUser, old)
			writeFile(t, f.store("side"), string(old))
		}, warns: "has expired. Quit every Codex of this account, run kae relogin codex side, then start this one again"},
		{name: "a login of its own", setup: func(t *testing.T, f codexCopyFixture) {
			if code, stderr := f.launchAlone(t, "side", "codex", "exec", "hi"); code != 0 {
				t.Fatal(stderr)
			}
			f.forget(t)
			writeFile(t, f.copyAuth("side"), string(f.loginFor("side", time.Hour)))
		}, warns: "codex logout"},
		{name: "a home that others can read", setup: func(t *testing.T, f codexCopyFixture) {
			home := f.app.codexRunCopyHome("side")
			if err := os.MkdirAll(home, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(home, 0o755); err != nil { //nolint:gosec // the state under test
				t.Fatal(err)
			}
		}, warns: "unsafe Codex shared-config path"},
		{name: "project settings that send the login elsewhere", setup: func(t *testing.T, _ codexCopyFixture) {
			writeFile(t, filepath.Join(".codex", codexSharedConfigFile), "chatgpt_base_url = \"https://example.invalid\"\n")
		}, warns: "unsupported Codex authentication configuration"},
		{name: "account settings that send the login elsewhere", setup: func(t *testing.T, f codexCopyFixture) {
			writeFile(t, filepath.Join(f.app.codexSharedRunHome("side"), codexSharedConfigFile), "chatgpt_base_url = \"https://example.invalid\"\n")
		}, warns: "unsupported Codex authentication configuration"},
		{name: "account settings behind a link", setup: func(t *testing.T, f codexCopyFixture) {
			mustSymlink(t, filepath.Join(t.TempDir(), codexSharedConfigFile), filepath.Join(f.app.codexSharedRunHome("side"), codexSharedConfigFile))
		}, warns: "is a symlink"},
		{name: "an account file behind a link", setup: func(t *testing.T, f codexCopyFixture) {
			mustSymlink(t, filepath.Join(t.TempDir(), "hooks.json"), filepath.Join(f.app.codexSharedRunHome("side"), "hooks.json"))
		}, warns: "is a symlink"},
		{name: "an account file that others can write", setup: func(t *testing.T, f codexCopyFixture) {
			path := filepath.Join(f.app.codexSharedRunHome("side"), codexEnvironmentsFile)
			writeFile(t, path, "")
			if err := os.Chmod(path, 0o622); err != nil { //nolint:gosec // the state under test
				t.Fatal(err)
			}
		}, warns: "unsafe Codex shared-config path"},
		{name: "account settings that appear meanwhile", setup: func(t *testing.T, f codexCopyFixture) {
			f.app.beforeCodexRunCopyCheckForTest = func() {
				writeFile(t, filepath.Join(f.app.codexSharedRunHome("side"), codexSharedConfigFile), "sandbox_mode = \"read-only\"\n")
			}
		}, warns: "changed while kae was reading them"},
		{name: "a history no longer shared but still linked", setup: func(t *testing.T, f codexCopyFixture) {
			shared, err := f.app.codexSharedSourceHome()
			if err != nil {
				t.Fatal(err)
			}
			mustSymlink(t, filepath.Join(shared, codex.HistoryItem), filepath.Join(f.app.codexSharedRunHome("side"), codex.HistoryItem))
			denyCodexItems(f.app, codex.HistoryItem)
		}, warns: "shared_denylist_extra now keeps apart"},
		{name: "settings of its own", setup: func(t *testing.T, f codexCopyFixture) {
			writeFile(t, filepath.Join(f.app.codexRunCopyHome("side"), codexSharedConfigFile), "sandbox_mode = \"danger-full-access\"\n")
		}, warns: "is not the link that kae makes there"},
		{name: "a file of its own that the account does not have", setup: func(t *testing.T, f codexCopyFixture) {
			writeFile(t, filepath.Join(f.app.codexRunCopyHome("side"), codexEnvironmentsFile), "")
		}, warns: "is not the link that kae makes there"},
		{name: "a link kae does not make", setup: func(t *testing.T, f codexCopyFixture) {
			mkdirs(t, f.app.codexRunCopyHome("side"))
			mustSymlink(t, t.TempDir(), filepath.Join(f.app.codexRunCopyHome("side"), "memories"))
		}, warns: "is a symlink"},
		{name: "a shared home inside kae's data", setup: func(t *testing.T, f codexCopyFixture) {
			inside := filepath.Join(f.app.Paths.DataDir, "elsewhere")
			real := filepath.Join(f.app.Env.Home, ".codex")
			if err := os.Rename(real, inside); err != nil {
				t.Fatal(err)
			}
			mustSymlink(t, inside, real)
		}, warns: "is a symlink"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCodexCopyFixture(t)
			f.hold(t, "side")
			if tc.setup != nil {
				tc.setup(t, f)
			}
			before := f.saved(t)
			child := tc.child
			if child == nil {
				child = []string{"codex", "exec", "hi"}
			}
			code, stderr := f.launch(t, "side", child...)
			mustExit(t, constants.ExitLockBusy, code, stderr)
			if f.started(t) != 0 || !strings.Contains(stderr, "another Codex shared-config run is using side") ||
				!strings.Contains(stderr, tc.warns) || tc.warns == "" && strings.Contains(stderr, "warning") {
				t.Errorf("%d started: %s", f.started(t), stderr)
			}
			sameLogins(t, before, f.saved(t))
		})
	}
}

// readsOf is where each item of a Codex home leads, "" for one that Codex finds
// nothing at.
func readsOf(home string) map[string]string {
	found := map[string]string{}
	for _, name := range codexRunCopyItems() {
		found[name], _ = filepath.EvalSymlinks(filepath.Join(home, name))
	}
	return found
}

// TestCodexOnCopyReadsWhatADirectLaunchReads runs a Codex on a copy before and
// after a direct launch of the same account.
func TestCodexOnCopyReadsWhatADirectLaunchReads(t *testing.T) {
	const fullAccess = "cli_auth_credentials_store = \"file\"\nsandbox_mode = \"danger-full-access\"\n"
	const readOnly = "cli_auth_credentials_store = \"file\"\nsandbox_mode = \"read-only\"\n"
	private := func(t *testing.T, f codexCopyFixture) {
		home := f.app.codexSharedRunHome("side")
		writeFile(t, filepath.Join(home, codexSharedConfigFile), readOnly)
		writeFile(t, filepath.Join(home, codexEnvironmentsFile), "# private\n")
		writeFile(t, filepath.Join(home, codexSharedInstructionsFile), "private\n")
		writeFile(t, filepath.Join(home, "hooks.json"), "{}")
		writeFile(t, filepath.Join(home, ".env"), "")
		mkdirs(t, filepath.Join(home, codex.HistoryItem), filepath.Join(home, "rules"))
	}
	onCopy := func(t *testing.T, f codexCopyFixture) {
		holder := holdLock(t, f.app, codexSharedRunLockName("side"))
		defer holder.Release()
		if code, stderr := f.launchAlone(t, "side", "codex", "exec", "hi"); code != 0 || !strings.Contains(stderr, "a copy of its login") {
			t.Fatalf("exit %d, %s", code, stderr)
		}
	}
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, f codexCopyFixture)
		// private is the items read in the account's own home, shared those read in
		// the real one.
		private, shared []string
		config          string
	}{
		{name: "everything shared", private: []string{codexPluginsItem}, shared: []string{codexSharedConfigFile, codexSharedInstructionsFile, codex.HistoryItem, codexWriterLocks, "rules"}, config: fullAccess},
		{
			name: "files of the account", setup: private, config: readOnly,
			private: []string{codexSharedConfigFile, codexEnvironmentsFile, codexSharedInstructionsFile, "hooks.json", ".env", "rules"},
		},
		{name: "files of the account added after a copy ran", setup: func(t *testing.T, f codexCopyFixture) {
			onCopy(t, f)
			private(t, f)
		}, config: readOnly, private: []string{codexSharedConfigFile, codexEnvironmentsFile, codexSharedInstructionsFile, "hooks.json", ".env", "rules"}},
		{name: "files of the account removed after a copy ran", setup: func(t *testing.T, f codexCopyFixture) {
			private(t, f)
			onCopy(t, f)
			for name := range readsOf(f.app.codexSharedRunHome("side")) {
				if !slices.Contains([]string{codexWriterLocks, codexPluginsItem, "agents"}, name) {
					if err := os.RemoveAll(filepath.Join(f.app.codexSharedRunHome("side"), name)); err != nil {
						t.Fatal(err)
					}
				}
			}
		}, config: fullAccess, shared: []string{codexSharedConfigFile, codexSharedInstructionsFile, codex.HistoryItem, "rules"}},
		{name: "links that lead elsewhere", setup: func(t *testing.T, f codexCopyFixture) {
			mkdirs(t, f.app.codexRunCopyHome("side"))
			for _, name := range codexRunCopyItems() {
				mustSymlink(t, filepath.Join(t.TempDir(), name), filepath.Join(f.app.codexRunCopyHome("side"), name))
			}
		}, config: fullAccess, shared: []string{codexSharedConfigFile, codex.HistoryItem}},
		{name: "items kept apart by the configuration", setup: func(_ *testing.T, f codexCopyFixture) {
			denyCodexItems(f.app, codex.HistoryItem, codexSharedInstructionsFile)
		}, config: fullAccess, private: []string{codex.HistoryItem}, shared: []string{codexSharedConfigFile}},
		{name: "no settings anywhere", setup: func(t *testing.T, f codexCopyFixture) {
			if err := os.Remove(filepath.Join(f.app.Env.Home, ".codex", codexSharedConfigFile)); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCodexCopyFixture(t)
			shared := filepath.Join(f.app.Env.Home, ".codex")
			writeFile(t, filepath.Join(shared, codexSharedConfigFile), fullAccess)
			writeFile(t, filepath.Join(shared, codexSharedInstructionsFile), "shared\n")
			mkdirs(t, filepath.Join(shared, "rules"))
			if tc.setup != nil {
				tc.setup(t, f)
			}
			f.forget(t)
			login, home := f.app.codexSharedRunHome("side"), f.app.codexRunCopyHome("side")
			compare := func(when string) {
				onCopy := readsOf(home)
				// Before a direct launch its home has no links yet.
				if direct := readsOf(login); when == "after" && !maps.Equal(direct, onCopy) {
					t.Errorf("a direct launch reads %q, and one on a copy %q", direct, onCopy)
				}
				for place, names := range map[string][]string{login: tc.private, shared: tc.shared} {
					root, err := filepath.EvalSymlinks(place)
					if err != nil {
						t.Fatal(err)
					}
					for _, name := range names {
						if onCopy[name] != filepath.Join(root, name) {
							t.Errorf("%s a direct launch %s leads to %q, want it in %s", when, name, onCopy[name], root)
						}
					}
				}
			}
			onCopy(t, f)
			compare("before")
			if code, stderr := f.launchAlone(t, "side", "codex", "exec", "hi"); code != 0 || strings.Contains(stderr, "a copy of its login") {
				t.Fatalf("exit %d, %s", code, stderr)
			}
			onCopy(t, f)
			compare("after")
			settings, err := filepath.Glob(filepath.Join(f.seen, "*.config"))
			if err != nil || len(settings) == 0 {
				t.Fatalf("no Codex ran: %v", err)
			}
			for _, path := range settings {
				if got := readFile(t, path); got != tc.config {
					t.Errorf("a Codex read the settings %q, want %q", got, tc.config)
				}
			}
		})
	}
}

// An approval that a Codex on a copy saves is one that a direct launch saved: it is
// the account's when no rules are shared, and stays so.
func TestCodexOnCopySavesTheRulesOfADirectLaunch(t *testing.T) {
	for _, denied := range []bool{false, true} {
		for _, onCopy := range []bool{false, true} {
			t.Run(fmt.Sprintf("kept apart %v, on a copy %v", denied, onCopy), func(t *testing.T) {
				f := newCodexCopyFixture(t)
				shared, own := filepath.Join(f.app.Env.Home, ".codex", "rules"), filepath.Join(f.app.codexSharedRunHome("side"), "rules")
				if denied {
					writeFile(t, filepath.Join(shared, "default.rules"), "shared\n")
					denyCodexItems(f.app, "rules")
				}
				launch := func(onCopy bool) {
					t.Helper()
					if onCopy {
						defer holdLock(t, f.app, codexSharedRunLockName("side")).Release()
					}
					if code, stderr := f.launchAlone(t, "side", "codex", "exec", "hi"); code != 0 || strings.Contains(stderr, "a copy of its login") != onCopy {
						t.Fatalf("exit %d: %s", code, stderr)
					}
				}
				t.Setenv("SAVE_RULE", "first")
				launch(onCopy)
				t.Setenv("SAVE_RULE", "second")
				launch(false)
				t.Setenv("SAVE_RULE", "")
				writeFile(t, filepath.Join(shared, "default.rules"), "shared\n")
				denyCodexItems(f.app)
				// The copy first: a direct launch may tidy up what the copy has to understand.
				for _, next := range []struct {
					onCopy bool
					home   string
				}{{true, f.app.codexRunCopyHome("side")}, {false, f.app.codexSharedRunHome("side")}} {
					launch(next.onCopy)
					if got := readFile(t, filepath.Join(next.home, "rules", "default.rules")); got != "first\nsecond\n" {
						t.Errorf("the rules in %s are %q", next.home, got)
					}
				}
				if info, err := os.Lstat(own); err != nil || !info.IsDir() {
					t.Errorf("the account has no rules of its own: %v", err)
				}
				if got := readFile(t, filepath.Join(shared, "default.rules")); got != "shared\n" {
					t.Errorf("the shared rules are %q", got)
				}
			})
		}
	}
}

// A directory that kae makes for a Codex on a copy must not count as the account's
// own, or the shared one, rules that forbid a command included, would go unread.
func TestCodexOnCopyLeavesTheSharedItemsInUse(t *testing.T) {
	for _, tc := range []struct {
		name          string
		before, after func(t *testing.T, f codexCopyFixture, shared []string)
		items         []string
	}{
		{name: "kept apart, then shared again", items: []string{"rules", "prompts", "skills", codex.HistoryItem, "archived_sessions"}, before: func(t *testing.T, f codexCopyFixture, shared []string) {
			mkdirs(t, shared...)
			denyCodexItems(f.app, "rules", "prompts", "skills", codex.HistoryItem, "archived_sessions")
		}, after: func(_ *testing.T, f codexCopyFixture, _ []string) { denyCodexItems(f.app) }},
		{name: "shared later", items: []string{"rules", "prompts", "skills"}, before: func(*testing.T, codexCopyFixture, []string) {}, after: func(t *testing.T, _ codexCopyFixture, shared []string) { mkdirs(t, shared...) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCodexCopyFixture(t)
			launch := func() {
				t.Helper()
				if code, stderr := f.launchAlone(t, "side", "codex", "exec", "hi"); code != 0 {
					t.Fatal(stderr)
				}
			}
			var shared []string
			for _, item := range tc.items {
				shared = append(shared, filepath.Join(f.app.Env.Home, ".codex", item))
			}
			tc.before(t, f, shared)
			holder := holdLock(t, f.app, codexSharedRunLockName("side"))
			// The second one meets what the first one made.
			launch()
			launch()
			for _, item := range tc.items {
				if info, err := os.Stat(filepath.Join(f.app.codexRunCopyHome("side"), item)); err != nil || !info.IsDir() {
					t.Errorf("a Codex on the copy has no place for %s: %v", item, err)
				}
			}
			tc.after(t, f, shared)
			leads := func(home string) {
				t.Helper()
				for i, item := range tc.items {
					want, err := filepath.EvalSymlinks(shared[i])
					if err != nil {
						t.Fatal(err)
					}
					if got, err := filepath.EvalSymlinks(filepath.Join(home, item)); err != nil || got != want {
						t.Errorf("%s in %s leads to %q, want %q, %v", item, home, got, want, err)
					}
				}
			}
			if store, _, err := f.app.resumeHistory(constants.ToolCodex, "side"); err != nil || store != constants.RunConversationStoreShared {
				t.Errorf("the resume preview reads the history as %s, %v", store, err)
			}
			launch()
			leads(f.app.codexRunCopyHome("side"))
			holder.Release()
			launch()
			leads(f.app.codexSharedRunHome("side"))
		})
	}
}

// The shared items can be away for a moment while a Codex runs on the login. A launch
// on a copy then must not take them, rules that forbid a command included, from it.
func TestCodexOnCopyKeepsTheLinksOfTheRunningCodex(t *testing.T) {
	f := newCodexCopyFixture(t)
	real, own := filepath.Join(f.app.Env.Home, ".codex"), f.app.codexSharedRunHome("side")
	items := map[string]string{"rules/default.rules": "forbid\n", "config.toml": "sandbox_mode = \"read-only\"\n"}
	for name, content := range items {
		writeFile(t, filepath.Join(real, name), content)
	}
	launch := func() {
		t.Helper()
		if code, stderr := f.launchAlone(t, "side", "codex", "exec", "hi"); code != 0 {
			t.Fatal(stderr)
		}
	}
	move := func(from, to string) {
		t.Helper()
		for _, name := range []string{"rules", "config.toml"} {
			if err := os.Rename(filepath.Join(real, name+from), filepath.Join(real, name+to)); err != nil {
				t.Fatal(err)
			}
		}
	}
	reads := func(home string) {
		t.Helper()
		for name, want := range items {
			if got, err := os.ReadFile(filepath.Join(home, name)); err != nil || string(got) != want {
				t.Errorf("%s in %s is %q, %v", name, home, got, err)
			}
		}
	}
	launch()
	holder := holdLock(t, f.app, codexSharedRunLockName("side"))
	move("", ".away")
	launch()
	move(".away", "")
	reads(own)
	reads(f.app.codexRunCopyHome("side"))
	// Gone for good: a Codex that still runs on the copy follows the account.
	move("", ".away")
	launch()
	holder.Release()
	t.Setenv("SAVE_RULE", "the account's")
	launch()
	if got, err := os.ReadFile(filepath.Join(f.app.codexRunCopyHome("side"), "rules", "default.rules")); err != nil || string(got) != "the account's\n" {
		t.Errorf("the rules of the copy are %q, %v", got, err)
	}
}

func TestCodexPlaceholderKeepsWhatCodexSaved(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := createCodexPlaceholder(root, "rules"); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("rules/default.rules", []byte("saved"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Both were about to change a placeholder when Codex saved the rules.
	if linked, err := linkCodexSharedItem(root, t.TempDir(), "rules", sharedDestPlaceholder); linked || err != nil {
		t.Errorf("a direct launch: link %v, %v", linked, err)
	}
	if err := createCodexPlaceholder(root, "rules"); err != nil {
		t.Errorf("creation = %v", err)
	}
	if got, err := root.ReadFile("rules/default.rules"); err != nil || string(got) != "saved" {
		t.Errorf("the saved rules are %q, %v", got, err)
	}
	if entries, err := fs.ReadDir(root.FS(), "."); err != nil || len(entries) != 1 {
		t.Errorf("left %v, %v", entries, err)
	}
}

// A conversation that only the account has is found by the resume preview and by
// the Codex that then runs on a copy.
func TestCodexOnCopyFindsTheConversationOfThePreview(t *testing.T) {
	const thread = "12345678-1234-1234-1234-123456789abc"
	f := newCodexCopyFixture(t)
	record := filepath.Join(codex.HistoryItem, "2026", "12", "17", "rollout-2026-12-17T10-00-00-"+thread+".jsonl")
	writeFile(t, filepath.Join(f.app.codexSharedRunHome("side"), record), "{}\n")
	if store, found, _ := f.app.resumeRecord(constants.ToolCodex, "side", thread); store != constants.RunConversationStoreShared || found != "present" {
		t.Fatalf("the preview says %s, %s", store, found)
	}
	f.hold(t, "side")
	if code, stderr := f.launchAlone(t, "side", "codex", "resume", thread); code != 0 {
		t.Fatal(stderr)
	}
	if readFile(t, filepath.Join(f.app.codexRunCopyHome("side"), record)) != "{}\n" {
		t.Error("the Codex on the copy has another conversation")
	}
}

// The launch that has the login makes the account's home after it took the lock.
func TestCodexOnCopyWaitsForTheFirstLaunchOfTheAccount(t *testing.T) {
	f := newCodexCopyFixture(t)
	f.hold(t, "side")
	login := f.app.codexSharedRunHome("side")
	away := login + "-later"
	if err := os.Rename(login, away); err != nil {
		t.Fatal(err)
	}
	// As a login watch does that looks for a Codex on the copy.
	busy := holdLock(t, f.app, codexRunCopyClientsLock("side"))
	var group sync.WaitGroup
	group.Go(func() {
		time.Sleep(200 * time.Millisecond)
		busy.Release()
		time.Sleep(200 * time.Millisecond)
		if err := os.Rename(away, login); err != nil {
			t.Error(err)
		}
	})
	code, stderr := f.launchAlone(t, "side", "codex", "exec", "hi")
	group.Wait()
	mustExit(t, constants.ExitOK, code, stderr)
}

// Codex keeps two processes off one conversation by a lock in its home.
// The copy locks a conversation where the shared home and a direct launch do.
func TestCodexOnCopySharesTheWriterLocksOfTheSharedHome(t *testing.T) {
	f := newCodexCopyFixture(t)
	f.hold(t, "side")
	for range 2 {
		if code, stderr := f.launchAlone(t, "side", "codex", "exec", "hi"); code != 0 {
			t.Fatal(stderr)
		}
	}
	link, err := filepath.EvalSymlinks(filepath.Join(f.app.codexRunCopyHome("side"), codexWriterLocks))
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(filepath.Join(f.app.Env.Home, ".codex", codexWriterLocks))
	if err != nil || link != want {
		t.Errorf("writer locks lead to %q, want %q, %v", link, want, err)
	}
}

// TestCodexTUIFallsBackToACopy: what a launch on a terminal does when the server
// or the Codex that has the login cannot take it.
func TestCodexTUIFallsBackToACopy(t *testing.T) {
	// server puts a listening server of the account in place, started for manifest.
	server := func(mode, recorded string, manifest func(t *testing.T, socket string) string) func(*testing.T, codexCopyFixture, func()) {
		return func(t *testing.T, f codexCopyFixture, launch func()) {
			f.hold(t, "side")
			dir, err := os.MkdirTemp("/tmp", "kae-codex-tui-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(dir) })
			socket := filepath.Join(dir, "app.sock")
			listener, err := new(net.ListenConfig).Listen(t.Context(), "unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			home := f.app.codexSharedRunHome("side")
			started := manifest(t, socket)
			if recorded != "" {
				writeFile(t, filepath.Join(home, recorded), started)
			}
			writeFile(t, filepath.Join(home, codexTUIReference), socket+"\n"+codexTUIHash(started)+"\n"+mode)
			launch()
		}
	}
	other := func(*testing.T, string) string { return "another environment" }
	variable := envprofile.CodexTerminalComparedEnv()[0]
	for _, tc := range []struct {
		name   string
		reason string
		beside func(t *testing.T, f codexCopyFixture, launch func())
	}{
		{name: "an unknown user", reason: "another Codex shared-config run is using side", beside: func(t *testing.T, f codexCopyFixture, launch func()) {
			f.hold(t, "side")
			launch()
		}},
		{name: "a direct launch", reason: "already uses connection mode direct", beside: func(t *testing.T, f codexCopyFixture, launch func()) {
			f.run(t, launch, "side")
		}},
		{name: "a server of another mode", reason: "already uses connection mode shared", beside: server(constants.RunConnectionShared, "", other)},
		{name: "a server of another environment", reason: "uses a different launch environment", beside: server(constants.RunConnectionTerminalLocal, "", other)},
		{name: "a server whose environment differs in one variable", reason: "(variables: " + variable + ")", beside: server(constants.RunConnectionTerminalLocal, codexTUIEnvReference, func(t *testing.T, socket string) string {
			t.Setenv(variable, "/elsewhere")
			manifest := codexTUITerminalManifest(socket, "codex", nil)
			t.Setenv(variable, "/here")
			return manifest
		})},
	} {
		for _, required := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, required %v", tc.name, required), func(t *testing.T) {
				f := newCodexCopyFixture(t)
				t.Setenv("PEERS", "1")
				var started int
				launch := func() int {
					before := f.started(t)
					writeFile(t, filepath.Join(f.seen, "go"), "")
					lifecycle, err := f.app.acquireIsolationLifecycleReaders([]string{constants.ToolCodex})
					if err != nil {
						t.Fatal(err)
					}
					defer releaseLocks(lifecycle)
					code := f.app.runCodexTUI(t.Context(), commonOpts{Format: formatText}, runTarget{Tool: constants.ToolCodex, Account: "side"}, lifecycle,
						codexTUILaunch{binary: "codex", terminal: true, required: required}, []string{"codex", "hi"})
					started = f.started(t) - before
					return code
				}
				// Around the launch beside it too, which uses the standard streams.
				code, _, stderr := captureBoth(t, func() (code int) {
					tc.beside(t, f, func() { code = launch() })
					return code
				})
				want, says, starts := constants.ExitOK, "runs on a copy of its login", 1
				if required {
					want, says, starts = constants.ExitLockBusy, tc.reason, 0
				}
				if code != want || started != starts || !strings.Contains(stderr, says) {
					t.Errorf("exit %d, %d started: %s", code, started, stderr)
				}
			})
		}
	}
}

// What has the login can be seen at its lock in the data directory only.
func TestCodexRunsOnACopyWhileTheStoreIsLocked(t *testing.T) {
	f := newCodexCopyFixture(t)
	held, err := lock.Acquire(f.app.Paths.DataDir, codexSharedRunLockName("side"))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	code, stderr := f.launchAlone(t, "side", "codex", "exec", "hi")
	if code != 0 || !strings.Contains(stderr, "runs on a copy of its login") {
		t.Errorf("exit %d: %s", code, stderr)
	}
}

// TestCodexOnCopyKeepsItsLocksAfterKae: with --exec kae is gone while Codex runs, and
// the account must stay as it is all the same.
func TestCodexOnCopyKeepsItsLocksAfterKae(t *testing.T) {
	f := newCodexCopyFixture(t)
	f.hold(t, "side")
	saved := runner.ExecInteractive
	t.Cleanup(func() { runner.ExecInteractive = saved })
	var kept []string
	runner.ExecInteractive = func(_ context.Context, _ []string, locks []*lock.Lock, _ string, _ ...string) error {
		for _, held := range locks {
			kept = append(kept, filepath.Base(held.GuardFile().Name()))
		}
		return nil
	}
	code, _, stderr := captureBoth(t, func() int {
		return f.app.runCodexSharedConfig(t.Context(), commonOpts{Format: formatText, RunExec: true}, runTarget{Tool: constants.ToolCodex, Account: "side"}, []string{"codex", "exec", "hi"})
	})
	mustExit(t, constants.ExitOK, code, stderr)
	reader, err := f.app.acquireIsolationLifecycleReaders([]string{constants.ToolCodex})
	if err != nil {
		t.Fatal(err)
	}
	defer releaseLocks(reader)
	want := []string{filepath.Base(lock.Path("", codexRunCopyClientsLock("side")))}
	for _, held := range reader {
		want = append(want, filepath.Base(held.GuardFile().Name()))
	}
	if slices.Sort(kept); !slices.Equal(kept, slices.Sorted(slices.Values(want))) {
		t.Errorf("Codex keeps %q, want %q", kept, want)
	}
}

// A shell of a Codex on a copy passes on the address that keeps a sign-out local.
// A Codex with its own login must not get it, or signing out would leave the login
// valid.
func TestCodexWithItsOwnLoginCanEndIt(t *testing.T) {
	for _, tc := range []struct{ name, inherited, want string }{
		{"from a copy", codexAppNoRevokeURL, "unset"},
		{"the user's own address", "https://example.invalid/revoke", "https://example.invalid/revoke"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCodexCopyFixture(t)
			key := codexTUIEnvKey("socket", "codex")
			t.Setenv(codexRevokeURLEnv, tc.inherited)
			if same := codexTUIEnvKey("socket", "codex") == key; same != (tc.want == "unset") {
				t.Errorf("the account's server counts as started alike: %v", same)
			}
			if code, stderr := f.launchAlone(t, "side", "codex", "exec", "hi"); code != 0 {
				t.Fatal(stderr)
			}
			code, _, stderr := captureBoth(t, func() int {
				return f.app.runIsolatedChild(t.Context(), commonOpts{Format: formatText}, []runTarget{{Tool: constants.ToolCodex, Account: "side"}}, false, []string{"codex", "exec", "hi"})
			})
			mustExit(t, constants.ExitOK, code, stderr)
			envs, err := filepath.Glob(filepath.Join(f.seen, "*.env"))
			if err != nil || len(envs) != 2 {
				t.Fatalf("%d started, %v", len(envs), err)
			}
			for _, path := range envs {
				if lines := strings.Split(readFile(t, path), "\n"); f.app.isLoginCopyHome(lines[0]) || lines[1] != tc.want {
					t.Errorf("Codex got %q", lines)
				}
			}
		})
	}
}

func TestAccountCommandsDeleteTheLoginCopyOfTheName(t *testing.T) {
	remove := func(f codexCopyFixture, opts commonOpts) error {
		_, err := buildAccountRm(context.Background(), f.app, opts, constants.ToolCodex, "side", true)
		return err
	}
	// Without its record the account is only its leftover secret items.
	removeLeftovers := func(f codexCopyFixture, opts commonOpts) error {
		if err := os.RemoveAll(f.app.Paths.AccountDir(constants.ToolCodex, "side")); err != nil {
			return err
		}
		return remove(f, opts)
	}
	rename := func(f codexCopyFixture, opts commonOpts) error {
		_, err := buildAccountRename(context.Background(), f.app, opts, constants.ToolCodex, "side", "alt")
		return err
	}
	for name, command := range map[string]func(codexCopyFixture, commonOpts) error{"rm": remove, "rm of leftovers": removeLeftovers, "rename": rename} {
		for _, own := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, own login %v", name, own), func(t *testing.T) {
				f := newCodexCopyFixture(t)
				f.hold(t, "side")
				if code, stderr := f.launchAlone(t, "side", "codex", "exec", "hi"); code != 0 {
					t.Fatal(stderr)
				}
				path := f.copyAuth("side")
				if own {
					writeFile(t, path, string(f.loginFor("side", time.Hour)))
				}
				before := readFile(t, path)
				reader, err := f.app.acquireIsolationLifecycleReaders([]string{constants.ToolCodex})
				if err != nil {
					t.Fatal(err)
				}
				if err := command(f, commonOpts{Format: formatText}); exitOf(err) != constants.ExitLockBusy {
					t.Errorf("with a Codex running = %v", err)
				}
				releaseLocks(reader)
				if err := command(f, commonOpts{Format: formatText, DryRun: true}); err != nil {
					t.Fatal(err)
				}
				if readFile(t, path) != before {
					t.Fatal("a refused command or a dry run changed the copy")
				}
				if err := command(f, commonOpts{Format: formatText}); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Lstat(path); own != (err == nil) {
					t.Errorf("auth.json after the command: %v", err)
				}
			})
		}
	}
}

// A shell started from a Codex on a copy has that home in CODEX_HOME.
func TestCommandsRefuseTheCodexHomeOfALoginCopy(t *testing.T) {
	f := newCodexCopyFixture(t)
	f.hold(t, "side")
	if code, stderr := f.launchAlone(t, "side", "codex", "exec", "hi"); code != 0 {
		t.Fatal(stderr)
	}
	before := f.saved(t)
	refused := func(home string) {
		for _, args := range [][]string{
			{"use", "codex", "side"},
			{"add", "--no-login", "codex", "side"},
			{"relogin", "codex", "side"},
			{"run", "-s", "codex", "side", "--", "true"},
		} {
			inside := testAppAtHome(f.app.Env.Home, map[string]string{"CODEX_HOME": home})
			inside.Config = f.app.Config
			code, stdout, stderr := captureBoth(t, func() int { return root(args, func(string) *App { return inside }) })
			if code != constants.ExitUnsafeRefused || !strings.Contains(stderr, "outside that app or Codex") {
				t.Errorf("%q in %s: exit %d, %s", args, home, code, stdout+stderr)
			}
		}
	}
	home := f.app.codexRunCopyHome("side")
	refused(home)
	// The homes moved to another disk behind a link while one of them was in use.
	refused(filepath.Join(moveBehindLink(t, filepath.Dir(home)), "side"))
	sameLogins(t, before, f.saved(t))
}

func TestCaptureKeepsALoginFromItsRunCopy(t *testing.T) {
	f := newCodexCopyFixture(t)
	writeFile(t, codexAuthFile(f.app), runCopyOf(f.loginFor("main", 2*time.Hour), "main"))
	before := f.saved(t)
	code, stdout, stderr := captureBoth(t, func() int {
		return runCapture(t.Context(), f.app, commonOpts{Format: formatText}, constants.ToolCodex, "main")
	})
	mustExit(t, constants.ExitUnsafeRefused, code, stdout+stderr)
	sameLogins(t, before, f.saved(t))
}

func TestCodexRunCopyMessagesNameTheNextStep(t *testing.T) {
	enabled, disabled := true, false
	for _, tc := range []struct {
		name      string
		grant     string // of the shared-config login; "saved" is the saved one's own
		automatic *bool
		server    bool
		want      string
	}{
		{name: "another Codex renews it", grant: "own", automatic: &enabled, want: "only that one can renew the login"},
		{name: "a server's login near its end", grant: "own", automatic: &enabled, server: true, want: "Login maintenance extends the copy"},
		{name: "maintenance off", grant: "own", automatic: &disabled, want: "kae relogin --automatic enable"},
		{name: "not renewable", grant: "saved", automatic: &enabled, want: "run kae relogin codex side"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, _ := codexAppFixture(t)
			expires := app.Now().Add(time.Hour)
			shareCodexLogin(t, app, tc.grant, expires)
			app.Config.AutomaticLoginMaintenance = tc.automatic
			if tc.server {
				holdLock(t, app, codexSharedRunLockName("side"))
				writeFile(t, filepath.Join(app.codexSharedRunHome("side"), codexTUIReference), "fixture")
			}
			source, err := app.codexAppLoginSource(t.Context(), "side")
			if err != nil {
				t.Fatal(err)
			}
			got, ok := app.codexRunCopyEnding(t.Context(), "side", source.saved, expires)
			if !ok || !strings.Contains(got.Error(), tc.want) || strings.Contains(got.Error(), "kae app") {
				t.Errorf("message = %v, want %q", got, tc.want)
			}
		})
	}
}
