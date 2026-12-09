package cmd

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func recordChromeApproval(ctx context.Context) (context.Context, *[]operationStage) {
	var stages []operationStage
	ctx = context.WithValue(ctx, operationStageKey{}, func(stage operationStage) {
		stages = append(stages, stage)
	})
	return ctx, &stages
}

func stubChromeOpen(t *testing.T, exit int) {
	t.Helper()
	original := runner.QueryBounded
	t.Cleanup(func() { runner.QueryBounded = original })
	runner.QueryBounded = func(_ context.Context, name string, _ ...string) (string, int) {
		if name != "/usr/bin/open" {
			t.Fatalf("unexpected command %s", name)
		}
		return "", exit
	}
}

var chromeApprovalCases = []struct {
	name       string
	exit       int
	remap      bool
	wantInside []operationStage
	wantAfter  []operationStage
}{
	// pending follows the visible open; finished follows the official login's return.
	{"opened", constants.ExitOK, false, []operationStage{chromeApprovalPending}, []operationStage{chromeApprovalPending, chromeApprovalFinished}},
	{"open failed", 1, false, nil, nil},
	{"mapping changed before open", constants.ExitOK, true, nil, nil},
}

func TestCodexBrowserLoginReportsChromeApprovalWait(t *testing.T) {
	const url = "https://auth.openai.com/authorize?state=fixture-url-canary"
	for _, tc := range chromeApprovalCases {
		for _, jsonMode := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{false: "/text", true: "/json"}[jsonMode], func(t *testing.T) {
				app := testApp(t, map[string]string{"PATH": "/fixture/bin"})
				configureBrowserVerificationFixture(t, app)
				writeFile(t, app.ConfigPath, fixtureMappedChromeConfig)
				captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
				ctx, stages := recordChromeApproval(t.Context())
				stubChromeOpen(t, tc.exit)
				if jsonMode {
					ctx = browserHandoffContext(ctx, formatJSON)
				}
				var inside []operationStage
				_, stderr := captureStderr(t, func() int {
					_ = app.verifyCodexBrowserRelogin(ctx, "main", func(ctx context.Context, _, _ string, _ []string, open func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error) {
						if tc.remap {
							writeFile(t, app.ConfigPath, strings.Replace(fixtureMappedChromeConfig, "Profile 2", "Profile 3", 1))
						}
						err := open(ctx, url)
						inside = slices.Clone(*stages)
						return codex.OfficialQuotaPrincipal{}, err
					})
					return 0
				})
				if !slices.Equal(inside, tc.wantInside) || !slices.Equal(*stages, tc.wantAfter) {
					t.Fatalf("stages inside the login %v, after it %v", inside, *stages)
				}
				hint := strings.Contains(stderr, "Approve the Codex login")
				if hint != (tc.wantInside != nil && !jsonMode) || strings.Contains(stderr, "fixture-url-canary") {
					t.Fatalf("unexpected stderr: %q", stderr)
				}
			})
		}
	}
}

func TestClaudeBrowserLoginReportsChromeApprovalWait(t *testing.T) {
	const url = "https://claude.ai/oauth/authorize?state=fixture-url-canary"
	config := fixtureMappedChromeConfig + "[browser.accounts.claude]\nmain = \"work\"\n"
	for _, tc := range chromeApprovalCases {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			configureBrowserVerificationFixture(t, app)
			app.Config.Browser.Accounts[constants.ToolClaude] = app.Config.Browser.Accounts[constants.ToolCodex]
			writeFile(t, app.ConfigPath, config)
			app.Env.LookPath = func(string) (string, error) { return "/fixture/bin/claude", nil }
			dir := app.Paths.AccountDir(constants.ToolClaude, "main")
			if err := account.Save(dir, account.Account{Tool: constants.ToolClaude, Name: "main", Identity: "you@example.com", CapturedAt: app.Now()}); err != nil {
				t.Fatal(err)
			}
			ctx, stages := recordChromeApproval(t.Context())
			stubChromeOpen(t, tc.exit)
			handoffs := 0
			var inside []operationStage
			_, _ = app.verifyClaudeBrowserRelogin(ctx, "main", app.reloginChromeProfile(constants.ToolClaude, "main"),
				func(ctx context.Context, _ string, _ adapter.Env, open func(context.Context, string) error) (claude.BrowserLoginIdentity, error) {
					if tc.remap {
						writeFile(t, app.ConfigPath, strings.Replace(config, "Profile 2", "Profile 3", 1))
					}
					err := open(ctx, url)
					inside = slices.Clone(*stages)
					if err != nil {
						return claude.BrowserLoginIdentity{}, err
					}
					return claude.BrowserLoginIdentity{}, errors.New("fixture login ended")
				}, false, func() { handoffs++ }, nil, nil)
			if !slices.Equal(inside, tc.wantInside) || !slices.Equal(*stages, tc.wantAfter) || handoffs != len(tc.wantInside) {
				t.Fatalf("stages inside the login %v, after it %v, handoffs %d", inside, *stages, handoffs)
			}
		})
	}
}

// A scheduled background attempt never reports a visible approval wait.
func TestScheduledClaudeBrowserLoginReportsNoChromeApproval(t *testing.T) {
	app := testApp(t, nil)
	configureBrowserVerificationFixture(t, app)
	app.Config.Browser.Accounts[constants.ToolClaude] = app.Config.Browser.Accounts[constants.ToolCodex]
	app.Env.LookPath = func(string) (string, error) { return "/fixture/bin/claude", nil }
	dir := app.Paths.AccountDir(constants.ToolClaude, "main")
	if err := account.Save(dir, account.Account{Tool: constants.ToolClaude, Name: "main", Identity: "you@example.com", CapturedAt: app.Now()}); err != nil {
		t.Fatal(err)
	}
	ctx, stages := recordChromeApproval(t.Context())
	stubChromeOpen(t, constants.ExitOK)
	schedule := &scheduledBrowserRelogin{authorize: func(context.Context) bool { return true }, reserve: func(context.Context) error { return nil }}
	_, _ = app.verifyClaudeBrowserRelogin(ctx, "main", app.reloginChromeProfile(constants.ToolClaude, "main"),
		func(ctx context.Context, _ string, _ adapter.Env, open func(context.Context, string) error) (claude.BrowserLoginIdentity, error) {
			return claude.BrowserLoginIdentity{}, open(ctx, "https://claude.ai/oauth/authorize?state=fixture")
		}, false, nil, schedule, nil)
	if len(*stages) != 0 {
		t.Fatalf("a scheduled attempt reported %v", *stages)
	}
}
