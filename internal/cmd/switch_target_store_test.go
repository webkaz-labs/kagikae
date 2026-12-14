package cmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
)

const (
	storeRefreshedToken = "sk-ant-oat01-MAIN-STORE-REFRESHED-gggg"
	storeOtherToken     = "sk-ant-oat01-MAIN-STORE-OTHER-hhhh"
)

// accountStoreFixture is main bound in a directory, side active in the real home: the
// shape of the incident docs/CREDENTIAL-RULES.md § Checking the switch target's account
// store describes. storeFile is main's account credential store, storeDir the bound
// directory's config store whose identity cache attributes it.
type accountStoreFixture struct {
	app                           *App
	boundDir, storeDir, storeFile string
	now                           time.Time
}

func newAccountStoreFixture(t *testing.T) accountStoreFixture {
	t.Helper()
	app := overlayTestApp(t)
	boundDir, storeDir, storeFile := pinWithIdentifiedClaude(t, app, modeShared)
	now := app.Now()
	captureClaudeAt(t, app, "side", sideToken, now.Add(time.Hour))
	enrollClaudeManagedLogin(t, app, "side", "side")
	code, out := captureStdout(t, func() int {
		return runSwitch(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "side")
	})
	mustExit(t, constants.ExitOK, code, out)
	return accountStoreFixture{app: app, boundDir: boundDir, storeDir: storeDir, storeFile: storeFile, now: now}
}

func (f accountStoreFixture) live(t *testing.T) string {
	t.Helper()
	return readFile(t, filepath.Join(f.app.Env.Home, ".claude", ".credentials.json"))
}

func (f accountStoreFixture) snapshot(t *testing.T) string {
	t.Helper()
	return snapshotPayload(t, f.app, testBackend(t, f.app), constants.ToolClaude, "main")
}

// enrollMain gives main the managed login a kae use of it requires. The login's home
// reads main's credential store too, so a store with it is never one nothing reads.
func (f accountStoreFixture) enrollMain(t *testing.T) {
	t.Helper()
	enrollClaudeManagedLogin(t, f.app, "main", "main")
}

// runSharedMain runs `kae run -s claude main`, the route that still copies main's
// snapshot into the global login. child, when set, runs as the child; a nil child
// fails the test if the run starts it.
func (f accountStoreFixture) runSharedMain(t *testing.T, child func()) (int, string) {
	t.Helper()
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		if child == nil {
			t.Fatal("the child must not start on a refused run")
		}
		child()
		return 0, nil
	})
	code, out, stderr := captureBoth(t, func() int {
		return runRun(context.Background(), f.app, commonOpts{Format: formatText}, runModeShared,
			constants.ToolClaude, "main", []string{"claude"})
	})
	return code, out + stderr
}

// A switch to an account whose credential store a bound directory refreshed in place
// files the later login into the snapshot and goes on: it points the global login at
// the account's managed login and copies none, so the store and the global login never
// hold one login between them. Each finding rides results[].account_store only.
// The first row is the incident, written as it was named. Every row switches from side
// to main; store is the login the bound directory left in main's credential store after
// the bind; nil leaves the copy the bind wrote, which is the snapshot's own login.
func TestUseClaudeChecksTheTargetAccountStore(t *testing.T) {
	for _, tc := range []struct {
		name  string
		store func(now time.Time) string
		// identity overwrites the reader's identity cache; "" keeps the bind's.
		identity string
		// saved replaces main's snapshot before the switch; nil keeps the capture.
		saved func(now time.Time) string
		// setup changes the fixture further before the switch.
		setup func(t *testing.T, f accountStoreFixture)
		opts  commonOpts
		// state is what the check found; snapshot the token it leaves in main's.
		state    constants.AccountStoreState
		snapshot string
	}{
		{
			name:  "bind → 束縛ディレクトリ側での更新 → kae use",
			store: func(now time.Time) string { return claudeOAuthPayload(storeRefreshedToken, now.Add(8*time.Hour)) },
			state: constants.AccountStoreNewer, snapshot: storeRefreshedToken,
		},
		{
			name:  "--force changes nothing",
			store: func(now time.Time) string { return claudeOAuthPayload(storeRefreshedToken, now.Add(8*time.Hour)) },
			opts:  commonOpts{Force: true},
			state: constants.AccountStoreNewer, snapshot: storeRefreshedToken,
		},
		{
			name:  "--dry-run reads the store and saves nothing",
			store: func(now time.Time) string { return claudeOAuthPayload(storeRefreshedToken, now.Add(8*time.Hour)) },
			opts:  commonOpts{DryRun: true},
			state: constants.AccountStoreNewer, snapshot: mainToken,
		},
		{
			name:  "bind → kae use: the store holds the snapshot's own login",
			state: constants.AccountStoreSameLogin, snapshot: mainToken,
		},
		{
			name:     "an older, separate login in the store is left alone",
			store:    func(now time.Time) string { return claudeOAuthPayload(storeOtherToken, now.Add(-time.Hour)) },
			snapshot: mainToken,
		},
		{
			name:     "a later login kae cannot attribute is reported and not harvested",
			store:    func(now time.Time) string { return claudeOAuthPayload(storeRefreshedToken, now.Add(8*time.Hour)) },
			identity: "{}",
			state:    constants.AccountStoreUnattributed, snapshot: mainToken,
		},
		{
			name:  "a later login whose recorded owner differs is reported and not harvested",
			saved: func(now time.Time) string { return claudeOwnedPayload(mainToken, now.Add(time.Hour), "main-user") },
			store: func(now time.Time) string {
				return claudeOwnedPayload(storeRefreshedToken, now.Add(8*time.Hour), "alt-user")
			},
			state: constants.AccountStoreUnattributed, snapshot: mainToken,
		},
		{
			name:  "a store whose readers kae cannot enumerate is reported as unknown",
			store: func(now time.Time) string { return claudeOAuthPayload(storeRefreshedToken, now.Add(8*time.Hour)) },
			setup: func(t *testing.T, f accountStoreFixture) {
				if os.Geteuid() == 0 {
					t.Skip("root reads a mode-0 file")
				}
				record := f.app.Paths.PinRecordFile("unreadable-pin")
				writeFile(t, record, "/nowhere\n")
				if err := os.Chmod(record, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(record, 0o600) })
			},
			state: constants.AccountStoreUnknown, snapshot: mainToken,
		},
		{
			name:     "a later login of another account is left alone",
			store:    func(now time.Time) string { return claudeOAuthPayload(storeRefreshedToken, now.Add(8*time.Hour)) },
			identity: claudeIdentityFile("alt-uuid"),
			snapshot: mainToken,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAccountStoreFixture(t)
			f.enrollMain(t)
			if tc.store != nil {
				writeFile(t, f.storeFile, tc.store(f.now))
			}
			if tc.identity != "" {
				writeFile(t, filepath.Join(f.storeDir, ".claude.json"), tc.identity)
			}
			if tc.saved != nil {
				writeSnapshotPayload(t, f.app, constants.ToolClaude, "main", tc.saved(f.now))
			}
			if tc.setup != nil {
				tc.setup(t, f)
			}
			opts := tc.opts
			opts.Format = formatJSON
			code, out, stderr := captureBoth(t, func() int {
				return runSwitch(context.Background(), f.app, opts, constants.ToolClaude, "main")
			})
			mustExit(t, constants.ExitOK, code, out+stderr)
			var report struct {
				Reason  string `json:"reason"`
				Results []struct {
					AccountStore *accountStoreCheck `json:"account_store"`
				} `json:"results"`
			}
			if err := json.Unmarshal([]byte(out), &report); err != nil {
				t.Fatalf("report: %v\n%s", err, out)
			}
			if report.Reason != "" {
				t.Errorf("reason %q, want none", report.Reason)
			}
			var state constants.AccountStoreState
			if len(report.Results) == 1 && report.Results[0].AccountStore != nil {
				state = report.Results[0].AccountStore.State
			}
			if state != tc.state {
				t.Errorf("account_store.state %q, want %q", state, tc.state)
			}
			if strings.Contains(out+stderr, "credential store") {
				t.Errorf("a switch that copies no login has nothing to say about the store: %s", out+stderr)
			}
			if got := f.live(t); !strings.Contains(got, sideToken) {
				t.Errorf("the switch wrote the global login: %s", got)
			}
			if got := f.snapshot(t); !strings.Contains(got, tc.snapshot) {
				t.Errorf("snapshot claude/main %s, want %s", got, tc.snapshot)
			}
		})
	}
}

// claudeOwnedPayload is claudeOAuthPayload with the owner a credential records.
func claudeOwnedPayload(token string, expiresAt time.Time, user string) string {
	return strings.Replace(claudeOAuthPayload(token, expiresAt), `{"claudeAiOauth":{`,
		`{"claudeAiOauth":{"accountUuid":"`+user+`","organizationUuid":"org-uuid","scopes":["user:inference"],`, 1)
}

// kae use saves the store's later login into the snapshot, goes on and leaves the
// mark, without stopping on it again. kae run -s, which still copies the snapshot
// into the global login, keeps stopping on the mark although the store now holds
// the snapshot's own login, which alone would only warn.
func TestRunSharedKeepsStoppingAfterTheUseHarvest(t *testing.T) {
	f := newAccountStoreFixture(t)
	f.enrollMain(t)
	writeFile(t, f.storeFile, claudeOAuthPayload(storeRefreshedToken, f.now.Add(8*time.Hour)))
	for attempt := 1; attempt <= 2; attempt++ {
		code, out, stderr := captureBoth(t, func() int {
			return runSwitch(context.Background(), f.app, commonOpts{Format: formatJSON}, constants.ToolClaude, "main")
		})
		mustExit(t, constants.ExitOK, code, out+stderr)
	}
	metadata := readFile(t, filepath.Join(f.app.Paths.AccountDir(constants.ToolClaude, "main"), "account.toml"))
	if !strings.Contains(metadata, "[claude_store_harvest]") || !strings.Contains(metadata, "expires_at") {
		t.Fatalf("account.toml has no harvest mark: %s", metadata)
	}
	for attempt := 1; attempt <= 2; attempt++ {
		if code, out := f.runSharedMain(t, nil); code != constants.ExitUnsafeRefused || !strings.Contains(out, "kae saved it there") {
			t.Fatalf("attempt %d: run -s after the harvest: exit %d: %s", attempt, code, out)
		}
		if got := f.live(t); !strings.Contains(got, sideToken) {
			t.Fatalf("attempt %d copied the harvested login to the global login: %s", attempt, got)
		}
	}
}

// A later capture of the target gives its snapshot another capture time, so the
// mark no longer matches and kae run -s only warns (docs/CREDENTIAL-RULES.md
// § Checking the switch target's account store). A capture writes fresh
// metadata; a write that kept the mark but moved captured_at ends it too.
func TestRunSharedProceedsAfterALaterCapture(t *testing.T) {
	for _, tc := range []struct {
		name  string
		later func(t *testing.T, f accountStoreFixture, expires time.Time)
	}{
		{"capture", func(t *testing.T, f accountStoreFixture, expires time.Time) {
			captureClaudeAt(t, f.app, "main", storeRefreshedToken, expires)
		}},
		{"captured_at moved under the mark", func(t *testing.T, f accountStoreFixture, _ time.Time) {
			dir := f.app.Paths.AccountDir(constants.ToolClaude, "main")
			acc, found, err := account.Load(dir)
			if err != nil || !found || acc.ClaudeStoreHarvest == nil {
				t.Fatalf("metadata = %+v, %v, %v; want the mark", acc, found, err)
			}
			acc.CapturedAt = acc.CapturedAt.Add(time.Hour)
			if err := account.Save(dir, acc); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAccountStoreFixture(t)
			f.enrollMain(t)
			expires := f.now.Add(8 * time.Hour)
			writeFile(t, f.storeFile, claudeOAuthPayload(storeRefreshedToken, expires))
			code, out, stderr := captureBoth(t, func() int {
				return runSwitch(context.Background(), f.app, commonOpts{Format: formatJSON}, constants.ToolClaude, "main")
			})
			mustExit(t, constants.ExitOK, code, out+stderr)
			if code, out := f.runSharedMain(t, nil); code != constants.ExitUnsafeRefused {
				t.Fatalf("the mark must stop run -s before the later capture: exit %d: %s", code, out)
			}
			later := f.now.Add(time.Hour)
			f.app.Now = func() time.Time { return later }
			tc.later(t, f, expires)
			if code, out := f.runSharedMain(t, func() {}); code != constants.ExitOK || !strings.Contains(out, "holds the same login as its snapshot") {
				t.Fatalf("after a later capture run -s must only warn: exit %d: %s", code, out)
			}
		})
	}
}

// The mark stops kae run -s only while the store holds the harvested login itself: a
// store emptied after the harvest, or one holding another, earlier login, holds no
// second copy of it, so the run applies the snapshot instead of saying the store
// holds a later login.
func TestRunSharedIgnoresTheHarvestMarkWithoutAStoreLogin(t *testing.T) {
	for _, tc := range []struct {
		name  string
		store func(f accountStoreFixture) error
	}{
		{"store emptied", func(f accountStoreFixture) error { return os.Remove(f.storeFile) }},
		{"store holds another earlier login", func(f accountStoreFixture) error {
			return os.WriteFile(f.storeFile, []byte(claudeOAuthPayload(storeOtherToken, f.now.Add(2*time.Hour))), 0o600)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAccountStoreFixture(t)
			f.enrollMain(t)
			writeFile(t, f.storeFile, claudeOAuthPayload(storeRefreshedToken, f.now.Add(8*time.Hour)))
			code, out, stderr := captureBoth(t, func() int {
				return runSwitch(context.Background(), f.app, commonOpts{Format: formatJSON}, constants.ToolClaude, "main")
			})
			mustExit(t, constants.ExitOK, code, out+stderr)
			if err := tc.store(f); err != nil {
				t.Fatal(err)
			}
			var applied string
			code, out = f.runSharedMain(t, func() { applied = f.live(t) })
			mustExit(t, constants.ExitOK, code, out)
			if strings.Contains(out, "holds a later login") {
				t.Fatalf("the store was reported as holding a later login: %s", out)
			}
			if !strings.Contains(applied, storeRefreshedToken) {
				t.Fatalf("global login during the run %s, want the harvested login", applied)
			}
		})
	}
}

// A store nothing reads is not read: the bind's reader is gone, and a read of the store
// would now fail, so kae run -s of main applies the snapshot and says nothing about the
// store. main has no managed login here, whose home would read the store.
func TestRunSharedLeavesAStoreNothingReads(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-0 file")
	}
	f := newAccountStoreFixture(t)
	if err := os.RemoveAll(filepath.Join(f.app.Paths.IsolationDir(), paths.PinID(f.boundDir))); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f.storeFile, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(f.storeFile, 0o600) })
	var applied string
	code, out := f.runSharedMain(t, func() { applied = f.live(t) })
	mustExit(t, constants.ExitOK, code, out)
	if strings.Contains(out, "credential store") {
		t.Errorf("nothing to report, and the run said: %s", out)
	}
	if !strings.Contains(applied, mainToken) {
		t.Errorf("global login during the run %s, want main's snapshot", applied)
	}
}

// `kae run -s` and `kae use --auto` reach the same check. run -s refuses on the
// incident's store before it writes the global login and names an isolated run, which
// reads the account store without a copy; use --auto saves the later login and goes on
// without writing the global login.
func TestRunSharedAndUseAutoCheckTheTargetAccountStore(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(ctx context.Context, app *App, opts commonOpts) int
		exit int
		say  string
	}{
		{
			name: "run -s",
			run: func(ctx context.Context, app *App, opts commonOpts) int {
				return runRun(ctx, app, opts, runModeShared, constants.ToolClaude, "main", []string{"claude"})
			},
			exit: constants.ExitUnsafeRefused,
			say:  "run: kae run -i claude main",
		},
		{
			name: "use --auto",
			run: func(ctx context.Context, app *App, opts commonOpts) int {
				// main's profile names agy too, which this fixture does not capture.
				app.Config.Profiles["main"] = config.Profile{Accounts: map[string]string{constants.ToolClaude: "main"}}
				return runUseAuto(ctx, app, opts, "main", false)
			},
			exit: constants.ExitOK,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAccountStoreFixture(t)
			f.enrollMain(t)
			writeFile(t, f.storeFile, claudeOAuthPayload(storeRefreshedToken, f.now.Add(8*time.Hour)))
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				t.Fatal("the child must not start on a refused run")
				return 0, nil
			})
			for attempt := 1; attempt <= 2; attempt++ {
				// A second run -s finds the login already saved and stops on the mark.
				code, out, stderr := captureBoth(t, func() int {
					return tc.run(context.Background(), f.app, commonOpts{Format: formatText})
				})
				mustExit(t, tc.exit, code, out+stderr)
				if tc.say != "" && (!strings.Contains(out+stderr, tc.say) || !strings.Contains(out+stderr, "kae saved it there")) {
					t.Errorf("attempt %d: want %q and the saved login in: %s", attempt, tc.say, out+stderr)
				}
			}
			if got := f.live(t); !strings.Contains(got, sideToken) {
				t.Errorf("the global login must be left alone: %s", got)
			}
			if got := f.snapshot(t); !strings.Contains(got, storeRefreshedToken) {
				t.Errorf("the later login must be saved: %s", got)
			}
		})
	}
}

// A globally isolated home reads the account store as a bound directory does, so the
// documented teardown of `kae use -i` (`kae use -s` to the same account) saves a
// login that home refreshed into the snapshot, and goes on without copying it.
func TestUseSharedTeardownChecksWhatTheIsolatedHomeRefreshed(t *testing.T) {
	app := overlayTestApp(t)
	ctx := context.Background()
	opts := commonOpts{Format: formatText}
	now := app.Now()
	captureClaudeAt(t, app, "main", mainToken, now.Add(time.Hour))
	if code := runUseIsolated(ctx, app, opts, constants.ToolClaude, "main"); code != constants.ExitOK {
		t.Fatalf("use --isolated exit %d", code)
	}
	home := app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "main")
	writeFile(t, dirCredFile(app, constants.ToolClaude, "main", home), claudeOAuthPayload(storeRefreshedToken, now.Add(8*time.Hour)))
	enrollClaudeManagedLogin(t, app, "main", "main")

	code, out, stderr := captureBoth(t, func() int { return runSwitch(ctx, app, opts, constants.ToolClaude, "main") })
	mustExit(t, constants.ExitOK, code, out+stderr)
	if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"); !strings.Contains(got, storeRefreshedToken) {
		t.Errorf("the isolated home's later login must be saved: %s", got)
	}
	if got := readFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json")); strings.Contains(got, storeRefreshedToken) {
		t.Errorf("the saved login must not be copied to the global login: %s", got)
	}
}
