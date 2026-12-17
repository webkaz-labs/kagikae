package cmd

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
)

// codexAppFixtureLogin is a ChatGPT login of user as codex writes it.
func codexAppFixtureLogin(user string, expires time.Time, refresh string) []byte {
	payload, _ := quotaLiveLogin(user, user, officialQuotaFixtureWorkspace, expires)
	return bytes.Replace(payload, []byte(`"tokens":{`),
		fmt.Appendf(nil, `"last_refresh":"2026-06-01T00:00:00Z","tokens":{"refresh_token":%q,`, refresh), 1)
}

func withoutFixtureRefresh(login []byte, refresh string) string {
	return strings.Replace(string(login), refresh, "", 1)
}

// seedCodexAppAccount saves login as codex/name.
func seedCodexAppAccount(t *testing.T, app *App, name, user string, login []byte) {
	t.Helper()
	captureOfficialQuotaFixture(t, app, name, user)
	if err := testBackend(t, app).Set(t.Context(), account.SecretRef(constants.ToolCodex, name, "auth"), login); err != nil {
		t.Fatal(err)
	}
}

func TestCodexAppLoginSourceTakesTheLongestLastingLoginOfTheAccount(t *testing.T) {
	const user, other = officialQuotaFixtureUser, officialQuotaFixtureOtherUser
	for _, tc := range []struct {
		name                string
		saved, shared, live time.Duration // zero: no file there
		sharedUser, refresh string
		want                string
		wantExit            int
	}{
		{name: "saved only", saved: time.Hour, want: "saved-canary"},
		{name: "shared-config runs renewed it", saved: time.Hour, shared: 3 * time.Hour, live: 2 * time.Hour, want: "shared-canary"},
		{name: "the regular home renewed it", saved: -time.Hour, shared: 2 * time.Hour, live: 3 * time.Hour, want: "live-canary"},
		{name: "another account's login lasts longer", saved: time.Hour, shared: 3 * time.Hour, sharedUser: other, want: "saved-canary"},
		{name: "every login expired", saved: -3 * time.Hour, shared: -2 * time.Hour, live: -time.Hour, wantExit: constants.ExitAuthMissing},
		{name: "expires now", saved: 0, wantExit: constants.ExitAuthMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			login := func(user string, in time.Duration, refresh string) []byte {
				return codexAppFixtureLogin(user, app.Now().Add(in), refresh)
			}
			logins := map[string][]byte{"saved-canary": login(user, tc.saved, "saved-canary")}
			seedCodexAppAccount(t, app, "side", user, logins["saved-canary"])
			if tc.shared != 0 {
				who := user
				if tc.sharedUser != "" {
					who = tc.sharedUser
				}
				logins["shared-canary"] = login(who, tc.shared, "shared-canary")
				writeFile(t, filepath.Join(app.codexSharedRunHome("side"), codexSharedSeededFile), "")
				writeFile(t, filepath.Join(app.codexSharedRunHome("side"), codexSharedAuthFile), string(logins["shared-canary"]))
			}
			if tc.live != 0 {
				logins["live-canary"] = login(user, tc.live, "live-canary")
				writeFile(t, codexAuthFile(app), string(logins["live-canary"]))
			}
			source, err := app.codexAppLoginSource(t.Context(), "side")
			if tc.wantExit != 0 {
				if exitOf(err) != tc.wantExit || !strings.Contains(err.Error(), "kae relogin codex side") {
					t.Fatalf("error = %v, want exit %d with the re-login command", err, tc.wantExit)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if want := withoutFixtureRefresh(logins[tc.want], tc.want); string(source.payload) != want {
				t.Fatalf("copy is not %s without its refresh token", tc.want)
			}
		})
	}
}

func TestCodexAppLoginSourceRefusesASavedLoginItCannotCopy(t *testing.T) {
	for name, edit := range map[string][2]string{
		"API key":         {`"auth_mode":"chatgpt"`, `"auth_mode":"apikey","OPENAI_API_KEY":"key-canary"`},
		"other sessions":  {`"auth_mode":"chatgpt"`, `"auth_mode":"chatgpt","other_sessions":[1]`},
		"no last refresh": {`"last_refresh"`, `"refreshed"`},
	} {
		t.Run(name, func(t *testing.T) {
			app := testApp(t, nil)
			login := codexAppFixtureLogin(officialQuotaFixtureUser, app.Now().Add(time.Hour), "saved-canary")
			seedCodexAppAccount(t, app, "side", officialQuotaFixtureUser, bytes.Replace(login, []byte(edit[0]), []byte(edit[1]), 1))
			_, err := app.codexAppLoginSource(t.Context(), "side")
			if exitOf(err) != constants.ExitUnsupported || strings.Contains(err.Error(), "canary") {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestWriteCodexAppLogin(t *testing.T) {
	const user, other = officialQuotaFixtureUser, officialQuotaFixtureOtherUser
	for _, tc := range []struct {
		name     string
		present  func(now time.Time) []byte // nil: no auth.json
		noCreate bool
		mode     os.FileMode
		want     constants.AppLoginWrite
		wantExit int
	}{
		{name: "first copy", want: constants.AppLoginCreated},
		{name: "signed out in the app", noCreate: true, want: constants.AppLoginKept},
		{name: "shorter copy", present: func(now time.Time) []byte { return codexAppFixtureLogin(user, now.Add(time.Hour), "") }, want: constants.AppLoginReplaced},
		{name: "expired copy", present: func(now time.Time) []byte { return codexAppFixtureLogin(user, now.Add(-time.Hour), "") }, noCreate: true, want: constants.AppLoginReplaced},
		{name: "same copy", present: func(now time.Time) []byte { return codexAppFixtureLogin(user, now.Add(2*time.Hour), "") }, want: constants.AppLoginKept},
		{name: "longer copy", present: func(now time.Time) []byte { return codexAppFixtureLogin(user, now.Add(3*time.Hour), "") }, want: constants.AppLoginKept},
		{name: "the same account signed in there", present: func(now time.Time) []byte { return codexAppFixtureLogin(user, now.Add(time.Hour), "app-canary") }, wantExit: constants.ExitUnsafeRefused},
		{name: "another account's copy", present: func(now time.Time) []byte { return codexAppFixtureLogin(other, now.Add(time.Hour), "") }, wantExit: constants.ExitUnsafeRefused},
		{name: "unreadable login", present: func(time.Time) []byte { return []byte("{") }, wantExit: constants.ExitUnsafeRefused},
		{name: "readable by others", present: func(now time.Time) []byte { return codexAppFixtureLogin(user, now.Add(time.Hour), "") }, mode: 0o644, wantExit: constants.ExitUnsafeRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, home, source := codexAppLoginHome(t)
			path := filepath.Join(home, codexSharedAuthFile)
			before := ""
			if tc.present != nil {
				before = string(tc.present(app.Now()))
				writeFile(t, path, before)
				if tc.mode != 0 {
					if err := os.Chmod(path, tc.mode); err != nil {
						t.Fatal(err)
					}
				}
			}
			got, err := app.writeCodexAppLogin(t.Context(), "side", home, source, !tc.noCreate)
			if exitOf(err) != tc.wantExit || got != tc.want {
				t.Fatalf("write = %q, %v; want %q, exit %d", got, err, tc.want, tc.wantExit)
			}
			want := before
			if got == constants.AppLoginCreated || got == constants.AppLoginReplaced {
				want = string(source.payload)
			}
			after, readErr := os.ReadFile(path)
			if string(after) != want || (readErr != nil) != (want == "") {
				t.Fatalf("auth.json = %q (%v), want %q", after, readErr, want)
			}
			if want == string(source.payload) && want != before {
				if info, err := os.Lstat(path); err != nil || info.Mode() != 0o600 {
					t.Fatalf("auth.json mode = %v, %v", info, err)
				}
			}
		})
	}
}

func codexAppLoginHome(t *testing.T) (*App, string, codexAppSource) {
	t.Helper()
	app := testApp(t, nil)
	seedCodexAppAccount(t, app, "side", officialQuotaFixtureUser,
		codexAppFixtureLogin(officialQuotaFixtureUser, app.Now().Add(2*time.Hour), "saved-canary"))
	source, err := app.codexAppLoginSource(t.Context(), "side")
	if err != nil {
		t.Fatal(err)
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return app, home, source
}

func TestWriteCodexAppLoginYieldsToTheApp(t *testing.T) {
	t.Run("the app holds its login lock", func(t *testing.T) {
		for _, name := range []string{"auth.lock", "auth.json.lock"} {
			app, home, source := codexAppLoginHome(t)
			writeFile(t, filepath.Join(home, name), "")
			file, err := os.OpenFile(filepath.Join(home, name), os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			held, err := lock.AcquireFile(file)
			if err != nil {
				t.Fatal(err)
			}
			_, err = app.writeCodexAppLogin(t.Context(), "side", home, source, true)
			held.Release()
			if exitOf(err) != constants.ExitLockBusy {
				t.Fatalf("%s held: %v", name, err)
			}
			if _, err := os.Lstat(filepath.Join(home, codexSharedAuthFile)); !os.IsNotExist(err) {
				t.Fatalf("%s held: a login was written", name)
			}
		}
	})
	for _, present := range []bool{false, true} {
		t.Run(fmt.Sprintf("the app signs in just before the rename, copy there: %t", present), func(t *testing.T) {
			app, home, source := codexAppLoginHome(t)
			path := filepath.Join(home, codexSharedAuthFile)
			if present {
				writeFile(t, path, string(codexAppFixtureLogin(officialQuotaFixtureUser, app.Now().Add(time.Hour), "")))
			}
			signedIn := string(codexAppFixtureLogin(officialQuotaFixtureOtherUser, app.Now().Add(time.Hour), "app-canary"))
			app.beforeCodexAppLoginCommitForTest = func() { writeFile(t, path, signedIn) }
			if _, err := app.writeCodexAppLogin(t.Context(), "side", home, source, true); exitOf(err) != constants.ExitLockBusy {
				t.Fatalf("error = %v", err)
			}
			if readFile(t, path) != signedIn {
				t.Fatal("kae replaced the login the app had just written")
			}
		})
	}
}
