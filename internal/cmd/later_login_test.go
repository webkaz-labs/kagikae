package cmd

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// datedLogin is a codex login of the workspace account, whose access token ends after d
// and whose last_refresh, when refreshed is not zero, is that long after the app's time.
func datedLogin(app *App, account, refresh string, d, refreshed time.Duration) string {
	return datedLoginOfUser(app, account, conflictUser(account), refresh, d, refreshed)
}

// datedLoginOfUser is datedLogin for user, naming no workspace when account is "".
func datedLoginOfUser(app *App, account, user, refresh string, d, refreshed time.Duration) string {
	claims, _ := json.Marshal(map[string]any{
		"exp":                         expiryIn(app, d).Unix(),
		"https://api.openai.com/auth": map[string]any{"chatgpt_account_id": account, "chatgpt_user_id": user},
	})
	access := "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(claims) + "."
	login := codexChatGPTLogin("chatgpt", ownerToken(account, user, conflictEmail), access, refresh, account)
	if refreshed != 0 {
		login = strings.TrimSuffix(login, "}") + `,"last_refresh":"` + expiryIn(app, refreshed).UTC().Format(time.RFC3339) + `"}`
	}
	return login
}

func TestLaterLogin(t *testing.T) {
	app := testApp(t, nil)
	login := func(account, refresh string, d, refreshed time.Duration) string {
		return datedLogin(app, account, refresh, d, refreshed)
	}
	old := login(conflictAcctMain, "rt-old", time.Hour, time.Minute)
	unnamed := func(refresh string, d, refreshed time.Duration) string {
		return datedLoginOfUser(app, "", conflictUser(conflictAcctMain), refresh, d, refreshed)
	}
	for _, tc := range []struct {
		name, tool, later, earlier string
		want                       bool
	}{
		{"later", "codex", login(conflictAcctMain, "rt-new", 2*time.Hour, 2*time.Minute), old, true},
		{"same expiry", "codex", login(conflictAcctMain, "rt-new", time.Hour, 2*time.Minute), old, false},
		{"earlier expiry", "codex", login(conflictAcctMain, "rt-new", time.Minute, 2*time.Minute), old, false},
		{"another account", "codex", login(conflictAcctSide, "rt-new", 2*time.Hour, 2*time.Minute), old, false},
		{"unknown owner", "codex", codexAuthAt(app, 2*time.Hour), old, false},
		{"later one names no workspace", "codex", unnamed("rt-new", 2*time.Hour, 2*time.Minute), old, false},
		{"earlier one names no workspace", "codex", login(conflictAcctMain, "rt-new", 2*time.Hour, 2*time.Minute), unnamed("rt-old", time.Hour, time.Minute), false},
		{"neither names a workspace", "codex", unnamed("rt-new", 2*time.Hour, 2*time.Minute), unnamed("rt-old", time.Hour, time.Minute), false},
		{"no refresh token", "codex", login(conflictAcctMain, "", 2*time.Hour, 2*time.Minute), old, false},
		{"refreshed before", "codex", login(conflictAcctMain, "rt-new", 2*time.Hour, time.Second), old, false},
		{"refresh time on one side", "codex", login(conflictAcctMain, "rt-new", 2*time.Hour, 0), old, true},
		{"undated earlier copy", "codex", login(conflictAcctMain, "rt-new", 2*time.Hour, 0), consistentLogin(conflictAcctMain, "rt-old"), false},
		{"a tool without the judgement", "claude", claudeOAuthPayload(refreshedToken, expiryIn(app, 2*time.Hour)), claudeOAuthPayload(mainToken, expiryIn(app, time.Hour)), false},
	} {
		if got := laterLogin(tc.tool, []byte(tc.later), []byte(tc.earlier)); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// laterLoginApp has codex/main and codex/side captured from dated logins and active the
// active account, live.
func laterLoginApp(t *testing.T, active string) *App {
	t.Helper()
	app := testApp(t, nil)
	order := []string{"main", "side"}
	if active == "main" {
		order = []string{"side", "main"}
	}
	for _, name := range order {
		writeFile(t, codexAuthFile(app), loginOf(app, name, "old", time.Hour))
		code, out := captureStdout(t, func() int {
			return runCapture(context.Background(), app, commonOpts{Format: formatText}, constants.ToolCodex, name)
		})
		mustExit(t, constants.ExitOK, code, out)
	}
	return app
}

// loginOf is a login of account name whose refresh token is rt-<name>-<generation>.
func loginOf(app *App, name, generation string, d time.Duration) string {
	id := map[string]string{"main": conflictAcctMain, "side": conflictAcctSide}[name]
	return datedLogin(app, id, "rt-"+name+"-"+generation, d, d)
}

// wantLogins checks the refresh token of the live login and of each saved one.
func wantLogins(t *testing.T, app *App, live, main, side string) {
	t.Helper()
	be := testBackend(t, app)
	for _, login := range []struct{ where, payload, want string }{
		{"live", readFile(t, codexAuthFile(app)), live},
		{"saved main", snapshotPayload(t, app, be, constants.ToolCodex, "main"), main},
		{"saved side", snapshotPayload(t, app, be, constants.ToolCodex, "side"), side},
	} {
		if !strings.Contains(login.payload, `"`+login.want+`"`) {
			t.Errorf("%s login is not %s: %s", login.where, login.want, login.payload)
		}
	}
}

func TestRunSharedCodexRestore(t *testing.T) {
	for _, tc := range []struct {
		name, active string
		child        func(*App) string // the login the child leaves
		live, main   string
		warns        bool
	}{
		{"refreshed active account", "main", func(app *App) string { return loginOf(app, "main", "new", 2*time.Hour) }, "rt-main-new", "rt-main-new", true},
		{"refreshed while another is active", "side", func(app *App) string { return loginOf(app, "main", "new", 2*time.Hour) }, "rt-side-old", "rt-main-new", false},
		{"unknown owner", "main", func(app *App) string { return codexAuthAt(app, 2*time.Hour) }, "rt-main-old", "codex-rt", false},
		{"not refreshed", "main", func(app *App) string { return loginOf(app, "main", "old", time.Hour) }, "rt-main-old", "rt-main-old", false},
		{"another account's login", "main", func(app *App) string { return loginOf(app, "side", "new", 2*time.Hour) }, "rt-main-old", "rt-main-old", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := laterLoginApp(t, tc.active)
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				writeFile(t, codexAuthFile(app), tc.child(app))
				return 0, nil
			})
			code, out, stderr := captureBoth(t, func() int {
				return runRun(context.Background(), app, commonOpts{Format: formatText}, runModeShared, constants.ToolCodex, "main", []string{"codex"})
			})
			mustExit(t, constants.ExitOK, code, out+stderr)
			wantLogins(t, app, tc.live, tc.main, "rt-side-old")
			if warned := strings.Contains(stderr, "the live codex login stays as the child left it"); warned != tc.warns {
				t.Errorf("warned %v, want %v: %s", warned, tc.warns, stderr)
			}
		})
	}
}

// Whatever is about to overwrite a saved login keeps it when it is the later one.
func TestOlderLiveCodexLoginLeavesTheSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(*App) int
		exit int
		live string
	}{
		{"kae use", func(app *App) int {
			return runSwitch(context.Background(), app, commonOpts{Format: formatText, NoRestart: true}, constants.ToolCodex, "side")
		}, constants.ExitOK, "rt-side-old"},
		{"kae add --no-login", func(app *App) int {
			return runCapture(context.Background(), app, commonOpts{Format: formatText}, constants.ToolCodex, "main")
		}, constants.ExitUnsafeRefused, "rt-main-old"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := laterLoginApp(t, "main")
			writeSnapshotPayload(t, app, constants.ToolCodex, "main", loginOf(app, "main", "new", 2*time.Hour))
			code, out, stderr := captureBoth(t, func() int { return tc.run(app) })
			mustExit(t, tc.exit, code, out+stderr)
			wantLogins(t, app, tc.live, "rt-main-new", "rt-side-old")
			if !strings.Contains(stderr, "snapshot codex/main holds a later codex login of the same account than the live store") {
				t.Errorf("said %q", stderr)
			}
		})
	}
}

// An older codex login may still refresh, so what is about to overwrite it keeps it.
func TestDeclinedOlderCodexLoginIsKept(t *testing.T) {
	older := func(app *App) string { return loginOf(app, "main", "older", time.Minute) }
	runMain := func(t *testing.T, app *App) int {
		withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
			writeFile(t, codexAuthFile(app), older(app))
			return 0, nil
		})
		return runRun(context.Background(), app, commonOpts{Format: formatText}, runModeShared, constants.ToolCodex, "main", []string{"codex"})
	}
	for _, tc := range []struct {
		name, active, reason string
		covers               string // what the message says the backup covers besides the login
		run                  func(*testing.T, *App) int
	}{
		{"kae run -s", "main", constants.BackupReasonRunUnattributable, "", runMain},
		{"kae run -s of another account", "side", constants.BackupReasonRunUnattributable, "", runMain},
		{"kae use", "main", constants.BackupReasonSwitch, " (restoring it reverts this whole switch)", func(t *testing.T, app *App) int {
			writeFile(t, codexAuthFile(app), older(app))
			return runSwitch(context.Background(), app, commonOpts{Format: formatText, NoRestart: true}, constants.ToolCodex, "side")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := laterLoginApp(t, tc.active)
			code, out, stderr := captureBoth(t, func() int { return tc.run(t, app) })
			mustExit(t, constants.ExitOK, code, out+stderr)
			metas, err := backup.List(app.Paths.BackupsDir())
			if err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(metas, func(meta backup.Meta) bool { return meta.Reason == tc.reason })
			if i < 0 {
				t.Fatalf("no backup of reason %s in %+v: %s", tc.reason, metas, stderr)
			}
			if kept, _ := backupCredential(testBackend(t, app), metas[i], constants.ToolCodex)(context.Background()); !strings.Contains(string(kept), "rt-main-older") {
				t.Errorf("backup %s holds %s", metas[i].ID, kept)
			}
			if want := "the older live codex login is kept in backup " + metas[i].ID + tc.covers + "; to go back to it, run: kae rollback --to " + metas[i].ID; !strings.Contains(stderr, want) || strings.Contains(stderr, "kae add") {
				t.Errorf("want %q and no kae add: %s", want, stderr)
			}
			mismatch := "after that rollback, the live codex login is codex/main's while kae still records codex/side as the active account"
			if said := strings.Contains(stderr, mismatch); said != (tc.active != "main") {
				t.Errorf("said that the rollback leaves another account recorded: %v; %s", said, stderr)
			}
			if saved := snapshotPayload(t, app, testBackend(t, app), constants.ToolCodex, "main"); !strings.Contains(saved, "rt-main-old\"") {
				t.Errorf("the snapshot holds %s", saved)
			}
		})
	}
}

func TestRollbackNamesTheLaterCodexLogin(t *testing.T) {
	for _, tc := range []struct {
		name        string
		saved, live time.Duration // how long the later login of main lasts; 0 for none
		where       string
		remedy      string
	}{
		{"saved", 2 * time.Hour, 0, "snapshot codex/main", "run: kae use codex main"},
		{"live", 0, 2 * time.Hour, "the live store", "left only in backup"},
		{"saved is the later", 3 * time.Hour, 2 * time.Hour, "snapshot codex/main", "run: kae use codex main"},
		{"live is the later", 2 * time.Hour, 3 * time.Hour, "the live store", "left only in backup"},
		{name: "none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := laterLoginApp(t, "main")
			addCodexBackupOf(t, app, "main")
			if tc.saved != 0 {
				writeSnapshotPayload(t, app, constants.ToolCodex, "main", loginOf(app, "main", "saved", tc.saved))
			}
			if tc.live != 0 {
				writeFile(t, codexAuthFile(app), loginOf(app, "main", "live", tc.live))
			}
			code, out, stderr := captureBoth(t, func() int {
				return runRollback(context.Background(), app, commonOpts{Format: formatText, NoRestart: true}, "")
			})
			mustExit(t, constants.ExitOK, code, out+stderr)
			if live := readFile(t, codexAuthFile(app)); !strings.Contains(live, "rt-main-old") {
				t.Errorf("the rollback left %s", live)
			}
			if warned := strings.Contains(stderr, "recorded an older codex login of codex/main"); warned != (tc.where != "") {
				t.Errorf("warned %v: %s", warned, stderr)
			}
			if !strings.Contains(stderr, tc.where) || !strings.Contains(stderr, tc.remedy) {
				t.Errorf("want %q and %q: %s", tc.where, tc.remedy, stderr)
			}
		})
	}
}

// The live login can be the switch target's own while kae records another account.
func TestUseCodexKeepsTheTargetsLaterLiveLogin(t *testing.T) {
	for _, tc := range []struct{ name, generation, live, side string }{
		{"later", "new", "rt-side-new", "rt-side-new"},
		{"older", "older", "rt-side-old", "rt-side-old"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := laterLoginApp(t, "main")
			lasts := map[string]time.Duration{"new": 2 * time.Hour, "older": time.Minute}[tc.generation]
			writeFile(t, codexAuthFile(app), loginOf(app, "side", tc.generation, lasts))
			code, out, stderr := captureBoth(t, func() int {
				return runSwitch(context.Background(), app, commonOpts{Format: formatText, NoRestart: true}, constants.ToolCodex, "side")
			})
			mustExit(t, constants.ExitOK, code, out+stderr)
			wantLogins(t, app, tc.live, "rt-main-old", tc.side)
		})
	}
}

// kae records side as active while main's own login is live: the run put main there for
// its child alone, so the recorded login comes back.
func TestRunSharedCodexRestoresUnderAnotherSelection(t *testing.T) {
	app := laterLoginApp(t, "side")
	writeFile(t, codexAuthFile(app), loginOf(app, "main", "old", time.Hour))
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		writeFile(t, codexAuthFile(app), loginOf(app, "main", "new", 2*time.Hour))
		return 0, nil
	})
	code, out, stderr := captureBoth(t, func() int {
		return runRun(context.Background(), app, commonOpts{Format: formatText}, runModeShared, constants.ToolCodex, "main", []string{"codex"})
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	wantLogins(t, app, "rt-main-old", "rt-main-new", "rt-side-old")
}
