package cmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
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
	captureClaudeManaged(t, app, "side", sideToken, now.Add(time.Hour))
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
	enrollClaudeManagedLogin(t, f.app, "main")
}

// runSharedMain runs `kae run -s claude main`. child, when set, runs as the child; a
// nil child fails the test if the run starts it.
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

// `kae run -s` and `kae use --auto` reach the same check: each saves the incident's
// later login into the snapshot and goes on without writing the global login, run -s
// with its child on main's managed login although the user settings still name side's
// (kae use claude side, then kae run -s claude main).
func TestRunSharedAndUseAutoCheckTheTargetAccountStore(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(ctx context.Context, app *App, opts commonOpts) int
		exit int
		// child is whether the command starts a child.
		child bool
	}{
		{
			name: "run -s",
			run: func(ctx context.Context, app *App, opts commonOpts) int {
				return runRun(ctx, app, opts, runModeShared, constants.ToolClaude, "main", []string{"claude"})
			},
			exit:  constants.ExitOK,
			child: true,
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
			wantClaudeReference(t, f.app, "side")
			mainLogin := canonicalPath(t, filepath.Join(claudeNativeStoreRoot(f.app.Paths.ClaudeSharedRunDir("main")), managedSourceFirst))
			writeFile(t, f.storeFile, claudeOAuthPayload(storeRefreshedToken, f.now.Add(8*time.Hour)))
			started := false
			withInteractive(t, func(_ context.Context, _ []string, name string, args ...string) (int, error) {
				started = true
				if got := f.live(t); !strings.Contains(got, sideToken) {
					t.Errorf("the child must not see a copy in the global login: %s", got)
				}
				if dir, _, _ := settingsEnv(t, append([]string{name}, args...)); canonicalPath(t, dir) != mainLogin {
					t.Errorf("the child's --settings name %s, want main's managed login %s over side's reference", dir, mainLogin)
				}
				return 0, nil
			})
			for attempt := 1; attempt <= 2; attempt++ {
				// A second run finds the login already saved and goes on the same way.
				code, out, stderr := captureBoth(t, func() int {
					return tc.run(context.Background(), f.app, commonOpts{Format: formatText})
				})
				mustExit(t, tc.exit, code, out+stderr)
			}
			if started != tc.child {
				t.Errorf("the child started: %v, want %v", started, tc.child)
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
	enrollClaudeManagedLogin(t, app, "main")

	code, out, stderr := captureBoth(t, func() int { return runSwitch(ctx, app, opts, constants.ToolClaude, "main") })
	mustExit(t, constants.ExitOK, code, out+stderr)
	if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"); !strings.Contains(got, storeRefreshedToken) {
		t.Errorf("the isolated home's later login must be saved: %s", got)
	}
	if got := readFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json")); strings.Contains(got, storeRefreshedToken) {
		t.Errorf("the saved login must not be copied to the global login: %s", got)
	}
}

// Where kae cannot enroll a managed login a claude switch, a profile switch and run -s
// copy the snapshot as it is, as kae v0.25.0 did: they neither read nor harvest the
// account's credential store, so the global login and the store never hold one login.
func TestCopyingClaudeRoutesLeaveTheAccountStoreUnharvested(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(ctx context.Context, app *App, opts commonOpts) int
		// child is whether the command starts a child.
		child bool
		// live is the token the global login holds after the command.
		live string
	}{
		{
			name: "use",
			run: func(ctx context.Context, app *App, opts commonOpts) int {
				return runSwitch(ctx, app, opts, constants.ToolClaude, "main")
			},
			live: mainToken,
		},
		{
			name: "use --auto with a profile",
			run: func(ctx context.Context, app *App, opts commonOpts) int {
				app.Config.Profiles["main"] = config.Profile{Accounts: map[string]string{constants.ToolClaude: "main"}}
				return runUseAuto(ctx, app, opts, "main", false)
			},
			live: mainToken,
		},
		{
			name: "run -s",
			run: func(ctx context.Context, app *App, opts commonOpts) int {
				return runRun(ctx, app, opts, runModeShared, constants.ToolClaude, "main", []string{"claude"})
			},
			child: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAccountStoreFixture(t)
			useProductionClaudeManagedLoginPlatforms(t)
			if f.app.claudeManagedLoginPlatform() {
				t.Fatal("the fixture must run on a platform without managed logins")
			}
			before := f.live(t)
			writeFile(t, f.storeFile, claudeOAuthPayload(storeRefreshedToken, f.now.Add(8*time.Hour)))
			started := false
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				started = true
				if got := f.live(t); !strings.Contains(got, mainToken) {
					t.Errorf("the child must run on main's saved login: %s", got)
				}
				return 0, nil
			})
			code, out, stderr := captureBoth(t, func() int {
				return tc.run(context.Background(), f.app, commonOpts{Format: formatJSON})
			})
			mustExit(t, constants.ExitOK, code, out+stderr)
			if started != tc.child {
				t.Errorf("the child started: %v, want %v", started, tc.child)
			}
			if strings.Contains(out, "account_store") {
				t.Errorf("a copying route reports the account store: %s", out)
			}
			if got := f.snapshot(t); !strings.Contains(got, mainToken) || strings.Contains(got, storeRefreshedToken) {
				t.Errorf("the store's later login was harvested into main's snapshot: %s", got)
			}
			got := f.live(t)
			if strings.Contains(got, storeRefreshedToken) {
				t.Errorf("the global login holds the store's login: %s", got)
			}
			if tc.live != "" && !strings.Contains(got, tc.live) {
				t.Errorf("the global login %s, want %s", got, tc.live)
			}
			if tc.live == "" && (!strings.Contains(got, sideToken) || strings.Contains(got, mainToken)) {
				t.Errorf("run -s did not put side's global login back: %s, was %s", got, before)
			}
		})
	}
}
