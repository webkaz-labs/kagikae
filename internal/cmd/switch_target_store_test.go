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

// A switch to an account whose credential store a bound directory refreshed in place
// files the later login into the snapshot and refuses to copy it to the global login
// (exit 10, account_store_newer), so two copies of one login never sign each other out.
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
		// exit and reason are the switch's; live and snapshot the tokens it leaves.
		exit                int
		reason              string
		state               constants.AccountStoreState
		live, snapshot, say string
	}{
		{
			name:  "bind → 束縛ディレクトリ側での更新 → kae use",
			store: func(now time.Time) string { return claudeOAuthPayload(storeRefreshedToken, now.Add(8*time.Hour)) },
			exit:  constants.ExitUnsafeRefused, reason: constants.SwitchReasonAccountStoreNewer,
			live: sideToken, snapshot: storeRefreshedToken,
			say: "kae saved it there, and did not copy it to the global login",
		},
		{
			name:  "--force copies the later login and says what it costs",
			store: func(now time.Time) string { return claudeOAuthPayload(storeRefreshedToken, now.Add(8*time.Hour)) },
			opts:  commonOpts{Force: true},
			exit:  constants.ExitOK, state: constants.AccountStoreNewer,
			live: storeRefreshedToken, snapshot: storeRefreshedToken,
			say: "--force skipped the account store check: it copies the later login of claude/main",
		},
		{
			name:  "--dry-run refuses and writes nothing",
			store: func(now time.Time) string { return claudeOAuthPayload(storeRefreshedToken, now.Add(8*time.Hour)) },
			opts:  commonOpts{DryRun: true},
			exit:  constants.ExitUnsafeRefused, reason: constants.SwitchReasonAccountStoreNewer,
			live: sideToken, snapshot: mainToken,
			say: "a real switch saves it there first",
		},
		{
			name: "bind → kae use: the store holds the snapshot's own login",
			exit: constants.ExitOK, state: constants.AccountStoreSameLogin,
			live: mainToken, snapshot: mainToken,
			say: "holds the same login as its snapshot",
		},
		{
			name:  "an older, separate login in the store is left alone",
			store: func(now time.Time) string { return claudeOAuthPayload(storeOtherToken, now.Add(-time.Hour)) },
			exit:  constants.ExitOK, live: mainToken, snapshot: mainToken,
		},
		{
			name:     "a later login kae cannot attribute is reported and not harvested",
			store:    func(now time.Time) string { return claudeOAuthPayload(storeRefreshedToken, now.Add(8*time.Hour)) },
			identity: "{}",
			exit:     constants.ExitOK, state: constants.AccountStoreUnattributed,
			live: mainToken, snapshot: mainToken,
			say: "kae cannot attribute to that account",
		},
		{
			name:  "a later login whose recorded owner differs is reported and not harvested",
			saved: func(now time.Time) string { return claudeOwnedPayload(mainToken, now.Add(time.Hour), "main-user") },
			store: func(now time.Time) string {
				return claudeOwnedPayload(storeRefreshedToken, now.Add(8*time.Hour), "alt-user")
			},
			exit: constants.ExitOK, state: constants.AccountStoreUnattributed,
			live: mainToken, snapshot: mainToken,
			say: "kae cannot attribute to that account",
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
			exit: constants.ExitOK, state: constants.AccountStoreUnknown,
			live: mainToken, snapshot: mainToken,
			say: "kae could not check the claude/main credential store",
		},
		{
			name: "a store nothing reads is not read",
			setup: func(t *testing.T, f accountStoreFixture) {
				if os.Geteuid() == 0 {
					t.Skip("root reads a mode-0 file")
				}
				// The bind's reader goes, and a read of the store would now fail.
				if err := os.RemoveAll(filepath.Join(f.app.Paths.IsolationDir(), paths.PinID(f.boundDir))); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(f.storeFile, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(f.storeFile, 0o600) })
			},
			exit: constants.ExitOK, live: mainToken, snapshot: mainToken,
		},
		{
			name:     "a later login of another account is left alone",
			store:    func(now time.Time) string { return claudeOAuthPayload(storeRefreshedToken, now.Add(8*time.Hour)) },
			identity: claudeIdentityFile("alt-uuid"),
			exit:     constants.ExitOK, live: mainToken, snapshot: mainToken,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAccountStoreFixture(t)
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
			mustExit(t, tc.exit, code, out+stderr)
			var report struct {
				Reason  string `json:"reason"`
				Message string `json:"message"`
				Results []struct {
					AccountStore *accountStoreCheck `json:"account_store"`
					Warnings     []string           `json:"warnings"`
				} `json:"results"`
			}
			if err := json.Unmarshal([]byte(out), &report); err != nil {
				t.Fatalf("report: %v\n%s", err, out)
			}
			if report.Reason != tc.reason {
				t.Errorf("reason %q, want %q", report.Reason, tc.reason)
			}
			var state constants.AccountStoreState
			if len(report.Results) == 1 && report.Results[0].AccountStore != nil {
				state = report.Results[0].AccountStore.State
			}
			if state != tc.state {
				t.Errorf("account_store.state %q, want %q", state, tc.state)
			}
			if tc.say == "" && strings.Contains(out+stderr, "credential store") {
				t.Errorf("nothing to report, and the switch said: %s", out+stderr)
			}
			if !strings.Contains(out+stderr, tc.say) {
				t.Errorf("want %q in: %s", tc.say, out+stderr)
			}
			if got := f.live(t); !strings.Contains(got, tc.live) {
				t.Errorf("global login %s, want %s", got, tc.live)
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

// A switch that harvested the later login and stopped keeps stopping without --force:
// the store now holds the snapshot's own login, which alone would only warn. --force
// copies it and ends the stop; the switch after it only warns.
func TestUseClaudeKeepsStoppingAfterTheHarvest(t *testing.T) {
	f := newAccountStoreFixture(t)
	writeFile(t, f.storeFile, claudeOAuthPayload(storeRefreshedToken, f.now.Add(8*time.Hour)))
	use := func(opts commonOpts, target string) (int, string) {
		opts.Format = formatJSON
		code, out, stderr := captureBoth(t, func() int {
			return runSwitch(context.Background(), f.app, opts, constants.ToolClaude, target)
		})
		return code, out + stderr
	}
	for attempt := 1; attempt <= 2; attempt++ {
		if code, out := use(commonOpts{}, "main"); code != constants.ExitUnsafeRefused {
			t.Fatalf("attempt %d: exit %d, want 10: %s", attempt, code, out)
		}
		if got := f.live(t); !strings.Contains(got, sideToken) {
			t.Fatalf("attempt %d copied the harvested login to the global login: %s", attempt, got)
		}
	}
	metadata := readFile(t, filepath.Join(f.app.Paths.AccountDir(constants.ToolClaude, "main"), "account.toml"))
	if !strings.Contains(metadata, "[claude_store_harvest]") || !strings.Contains(metadata, "expires_at") {
		t.Fatalf("account.toml has no harvest mark: %s", metadata)
	}
	if code, out := use(commonOpts{DryRun: true}, "main"); code != constants.ExitUnsafeRefused || !strings.Contains(out, "kae saved it there") {
		t.Fatalf("a dry run after the harvest: exit %d: %s", code, out)
	}
	if code, out := use(commonOpts{Force: true}, "main"); code != constants.ExitOK {
		t.Fatalf("--force: exit %d: %s", code, out)
	}
	if code, out := use(commonOpts{}, "side"); code != constants.ExitOK {
		t.Fatalf("switch away: exit %d: %s", code, out)
	}
	if code, out := use(commonOpts{}, "main"); code != constants.ExitOK || !strings.Contains(out, "holds the same login as its snapshot") {
		t.Fatalf("after --force the switch must only warn: exit %d: %s", code, out)
	}
	if metadata := readFile(t, filepath.Join(f.app.Paths.AccountDir(constants.ToolClaude, "main"), "account.toml")); strings.Contains(metadata, "claude_store_harvest") {
		t.Fatalf("--force left the mark: %s", metadata)
	}
}

// A later capture of the target gives its snapshot another capture time, so the
// mark no longer matches and the switch only warns (docs/CREDENTIAL-RULES.md
// § Checking the switch target's account store). A capture writes fresh
// metadata; a write that kept the mark but moved captured_at ends it too.
func TestUseClaudeProceedsAfterALaterCapture(t *testing.T) {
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
			expires := f.now.Add(8 * time.Hour)
			writeFile(t, f.storeFile, claudeOAuthPayload(storeRefreshedToken, expires))
			use := func(target string) (int, string) {
				code, out, stderr := captureBoth(t, func() int {
					return runSwitch(context.Background(), f.app, commonOpts{Format: formatJSON}, constants.ToolClaude, target)
				})
				return code, out + stderr
			}
			if code, out := use("main"); code != constants.ExitUnsafeRefused {
				t.Fatalf("harvest: exit %d, want 10: %s", code, out)
			}
			later := f.now.Add(time.Hour)
			f.app.Now = func() time.Time { return later }
			tc.later(t, f, expires)
			if code, out := use("side"); code != constants.ExitOK {
				t.Fatalf("switch away: exit %d: %s", code, out)
			}
			if code, out := use("main"); code != constants.ExitOK || !strings.Contains(out, "holds the same login as its snapshot") {
				t.Fatalf("after a later capture the switch must only warn: exit %d: %s", code, out)
			}
		})
	}
}

// The mark stops a switch only while the store holds the harvested login itself: a
// store emptied after the harvest, or one holding another, earlier login, holds no
// second copy of it, so the switch applies the snapshot instead of saying the store
// holds a later login.
func TestUseClaudeIgnoresTheHarvestMarkWithoutAStoreLogin(t *testing.T) {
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
			writeFile(t, f.storeFile, claudeOAuthPayload(storeRefreshedToken, f.now.Add(8*time.Hour)))
			code, out, stderr := captureBoth(t, func() int {
				return runSwitch(context.Background(), f.app, commonOpts{Format: formatJSON}, constants.ToolClaude, "main")
			})
			mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
			if err := tc.store(f); err != nil {
				t.Fatal(err)
			}
			code, out, stderr = captureBoth(t, func() int {
				return runSwitch(context.Background(), f.app, commonOpts{Format: formatJSON}, constants.ToolClaude, "main")
			})
			mustExit(t, constants.ExitOK, code, out+stderr)
			if strings.Contains(out+stderr, "holds a later login") {
				t.Fatalf("the store was reported as holding a later login: %s", out+stderr)
			}
			if got := f.live(t); !strings.Contains(got, storeRefreshedToken) {
				t.Fatalf("global login %s, want the harvested login", got)
			}
		})
	}
}

// `kae run -s` and `kae use --auto` reach the same check: each refuses on the incident's
// store before it writes the global login, and `run -s` names an isolated run, which
// reads the account store without a copy, instead of --force.
func TestRunSharedAndUseAutoCheckTheTargetAccountStore(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(ctx context.Context, app *App, opts commonOpts) int
		say  string
	}{
		{
			name: "run -s",
			run: func(ctx context.Context, app *App, opts commonOpts) int {
				return runRun(ctx, app, opts, runModeShared, constants.ToolClaude, "main", []string{"claude"})
			},
			say: "run: kae run -i claude main",
		},
		{
			name: "use --auto",
			run: func(ctx context.Context, app *App, opts commonOpts) int {
				// main's profile names agy too, which this fixture does not capture.
				app.Config.Profiles["main"] = config.Profile{Accounts: map[string]string{constants.ToolClaude: "main"}}
				return runUseAuto(ctx, app, opts, "main", false)
			},
			say: "run: kae use claude main --force",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAccountStoreFixture(t)
			writeFile(t, f.storeFile, claudeOAuthPayload(storeRefreshedToken, f.now.Add(8*time.Hour)))
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				t.Fatal("the child must not start on a refused run")
				return 0, nil
			})
			for attempt := 1; attempt <= 2; attempt++ {
				// The second run finds the login already saved and stops on the mark.
				code, out, stderr := captureBoth(t, func() int {
					return tc.run(context.Background(), f.app, commonOpts{Format: formatText})
				})
				mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
				if !strings.Contains(out+stderr, tc.say) || !strings.Contains(out+stderr, "kae saved it there") {
					t.Errorf("attempt %d: want %q and the saved login in: %s", attempt, tc.say, out+stderr)
				}
			}
			if got := f.live(t); !strings.Contains(got, sideToken) {
				t.Errorf("a refusal must leave the global login alone: %s", got)
			}
			if got := f.snapshot(t); !strings.Contains(got, storeRefreshedToken) {
				t.Errorf("the later login must be saved before the refusal: %s", got)
			}
		})
	}
}

// A globally isolated home reads the account store as a bound directory does, so the
// documented teardown of `kae use -i` (`kae use -s` to the same account) stops on a
// login that home refreshed instead of copying the overtaken snapshot.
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

	code, out, stderr := captureBoth(t, func() int { return runSwitch(ctx, app, opts, constants.ToolClaude, "main") })
	mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
	if got := snapshotPayload(t, app, testBackend(t, app), constants.ToolClaude, "main"); !strings.Contains(got, storeRefreshedToken) {
		t.Errorf("the isolated home's later login must be saved: %s", got)
	}
}
