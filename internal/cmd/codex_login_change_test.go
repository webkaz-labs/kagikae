package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// TestLiveWritesGoThroughTheSeam: App.applyLive records every write of the user's
// own Codex login, which a direct artifact.ApplyLive would leave out.
func TestLiveWritesGoThroughTheSeam(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || name == "codex_login_change.go" {
			continue
		}
		if strings.Contains(readFile(t, name), "artifact.ApplyLive(") {
			t.Errorf("%s writes a live artifact directly; go through App.applyLive", name)
		}
	}
}

// TestSharedAccountAfterKaeChangedTheLogin: kae puts side's login back after the
// shared ChatGPT app started on main's. side is named only for an app that starts
// after that.
func TestSharedAccountAfterKaeChangedTheLogin(t *testing.T) {
	for _, how := range []string{"run -s", "run -s killed, then rollback", "run -s killed, then use", "rollback twice", "add --restore"} {
		t.Run(how, func(t *testing.T) {
			app, chatGPT := codexAppFixture(t)
			now := app.Now()
			app.Now = func() time.Time { return now }
			app.Env.LookPath = func(name string) (string, error) { return "/bin/" + name, nil }
			later := func() { now = now.Add(time.Minute) }
			login := func(user, token string) []byte {
				return codexAppFixtureLogin(user, now.Add(48*time.Hour), token+"-canary")
			}
			seedCodexAppAccount(t, app, "main", officialQuotaFixtureOtherUser, login(officialQuotaFixtureOtherUser, "main"))
			auth := filepath.Join(app.Env.Home, ".codex", codexSharedAuthFile)
			writeFile(t, auth, string(login(officialQuotaFixtureOtherUser, "main")))
			opts := commonOpts{Format: formatText, NoRestart: true}
			ok := func(run func() int) {
				t.Helper()
				later()
				code, out, stderr := captureBoth(t, run)
				mustExit(t, constants.ExitOK, code, out+stderr)
			}
			use := func(name string) {
				t.Helper()
				ok(func() int { return runSwitch(t.Context(), app, opts, constants.ToolCodex, name) })
			}
			rollback := func() { t.Helper(); ok(func() int { return runRollback(t.Context(), app, opts, "") }) }
			open := func(user string) {
				t.Helper()
				later()
				started := now
				chatGPT.pids = []int{4242}
				app.processBirthForTest = func(int) (string, error) { return fmt.Sprintf("%d.0", started.Unix()), nil }
				want, _ := (codex.Codex{}).CredentialLoginDigest(login(user, "any"))
				if got, _ := (codex.Codex{}).CredentialLoginDigest([]byte(readFile(t, auth))); got != want {
					t.Fatalf("the app starts on another login than the case needs")
				}
			}
			killed := false
			runAsMain := func() {
				t.Helper()
				withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
					open(officialQuotaFixtureOtherUser)
					if strings.Contains(how, "killed") {
						panic("killed")
					}
					later()
					return 0, nil
				})
				defer func() { killed = recover() != nil }()
				ok(func() int {
					return runRun(t.Context(), app, opts, runModeShared, constants.ToolCodex, "main", []string{"codex"})
				})
			}
			use("main")
			use("side")
			switch how {
			case "run -s":
				runAsMain()
			case "run -s killed, then rollback":
				runAsMain()
				rollback()
			case "run -s killed, then use":
				runAsMain()
				use("side")
			case "rollback twice":
				rollback()
				open(officialQuotaFixtureOtherUser)
				rollback()
			case "add --restore":
				withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
					writeFile(t, auth, string(login(officialQuotaFixtureOtherUser, "new")))
					open(officialQuotaFixtureOtherUser)
					return 0, nil
				})
				ok(func() int {
					return cmdAdd(t.Context(), []string{"--restore", constants.ToolCodex, "main"}, func(string) *App { return app })
				})
			}
			if strings.Contains(how, "killed") != killed {
				t.Fatalf("killed = %t", killed)
			}
			list := func() string {
				t.Helper()
				code, stdout, stderr := runApp(t, app, "list", "--json")
				mustExit(t, constants.ExitOK, code, stderr)
				return stdout
			}
			if got := list(); strings.Contains(got, `"account"`) || !strings.Contains(got, `"started_before_switch": true`) {
				t.Errorf("an app that started on main's login: %s", got)
			}
			open(officialQuotaFixtureUser)
			if got := list(); !strings.Contains(got, `"account": "side"`) {
				t.Errorf("an app that started after side's login came back: %s", got)
			}
		})
	}
}

func TestApplyLiveRecordsOnlyTheOwnCodexLogin(t *testing.T) {
	app := testApp(t, nil)
	own := filepath.Join(app.Env.Home, ".codex")
	linked := filepath.Join(app.Env.Home, "linked")
	writeFile(t, filepath.Join(own, "config.toml"), "")
	writeFile(t, filepath.Join(app.Env.Home, "pinned", codexSharedAuthFile), "{}")
	if err := os.Symlink(own, linked); err != nil {
		t.Fatal(err)
	}
	value := artifact.Value{Present: true, Data: []byte("{}")}
	for _, tc := range []struct {
		target string
		value  artifact.Value
		want   bool
	}{
		{filepath.Join(own, codexSharedAuthFile), value, true},
		{filepath.Join(own, codexSharedAuthFile), artifact.Value{}, true}, // a restored logout
		{filepath.Join(linked, codexSharedAuthFile), value, true},
		{filepath.Join(own, "config.toml"), value, false},
		{filepath.Join(app.Env.Home, "pinned", codexSharedAuthFile), value, false},
		{filepath.Join(app.Env.Home, "new", codexSharedAuthFile), value, false},
	} {
		if err := os.Remove(app.Paths.CodexLoginChangeFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if err := app.applyLive(t.Context(), artifact.Spec{Kind: constants.KindFile, Target: tc.target}, tc.value); err != nil {
			t.Fatal(err)
		}
		if _, ok := app.codexLoginChangedAt(); ok != tc.want {
			t.Errorf("%s: recorded = %t, want %t", tc.target, ok, tc.want)
		}
	}
	if !app.isOwnCodexLogin(artifact.Spec{Kind: constants.KindKeychain, Target: codex.KeychainService}) {
		t.Error("a keyring login of Codex is not recorded")
	}
}

// TestAFailedCodexLoginWriteLeavesNoTime: kae cannot say which login an app that
// opens then starts with. The login itself never waits for the record.
func TestAFailedCodexLoginWriteLeavesNoTime(t *testing.T) {
	app := testApp(t, nil)
	auth := filepath.Join(app.Env.Home, ".codex", codexSharedAuthFile)
	spec := artifact.Spec{Kind: constants.KindFile, Target: auth}
	writeFile(t, filepath.Join(auth, "in-the-way"), "")
	if err := app.applyLive(t.Context(), spec, artifact.Value{Present: true, Data: []byte("{}")}); err == nil {
		t.Fatal("the write did not fail")
	}
	if _, err := os.Stat(app.Paths.CodexLoginChangeFile()); err != nil {
		t.Fatal(err)
	}
	if _, ok := app.codexLoginChangedAt(); ok {
		t.Error("a failed write left a time")
	}

	blocked := testApp(t, nil)
	writeFile(t, filepath.Join(blocked.Paths.CodexLoginChangeFile(), "in-the-way"), "")
	auth = filepath.Join(blocked.Env.Home, ".codex", codexSharedAuthFile)
	_, _, stderr := captureBoth(t, func() int {
		if err := blocked.applyLive(t.Context(), artifact.Spec{Kind: constants.KindFile, Target: auth}, artifact.Value{Present: true, Data: []byte("{}")}); err != nil {
			t.Error(err)
		}
		return 0
	})
	if readFile(t, auth) != "{}" || !strings.Contains(stderr, "could not record that it changed the Codex login") {
		t.Errorf("login %q, stderr %q", readFile(t, auth), stderr)
	}
}
