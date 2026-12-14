package cmd

import (
	"context"
	"encoding/json"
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
	app                 *App
	storeDir, storeFile string
	now                 time.Time
}

func newAccountStoreFixture(t *testing.T) accountStoreFixture {
	t.Helper()
	app := overlayTestApp(t)
	_, storeDir, storeFile := pinWithIdentifiedClaude(t, app, modeShared)
	now := app.Now()
	captureClaudeAt(t, app, "side", sideToken, now.Add(time.Hour))
	code, out := captureStdout(t, func() int {
		return runSwitch(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "side")
	})
	mustExit(t, constants.ExitOK, code, out)
	return accountStoreFixture{app: app, storeDir: storeDir, storeFile: storeFile, now: now}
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
		opts     commonOpts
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
			say: "--force copies the later login of claude/main to the global login",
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
			code, out, stderr := captureBoth(t, func() int {
				return tc.run(context.Background(), f.app, commonOpts{Format: formatText})
			})
			mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
			if !strings.Contains(out+stderr, tc.say) {
				t.Errorf("want %q in: %s", tc.say, out+stderr)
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
