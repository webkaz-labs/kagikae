package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func candidateText(choice *claudeCandidateChoice) string {
	if choice == nil {
		return "none"
	}
	count := "absent"
	if choice.Conversations != nil {
		count = fmt.Sprint(*choice.Conversations)
	}
	return fmt.Sprintf("%s unknown=%d %s", count, choice.Unknown, strings.Join(choice.ApproveCommand, " "))
}

func unreadableRegistry(state claudeadapter.RegistryReading) func(*testing.T, *App, string) {
	return func(_ *testing.T, app *App, _ string) {
		app.claudeRegistry = func() claudeadapter.RegistryReading { return state }
	}
}

func saveClaudeIdentity(t *testing.T, app *App, name, identity string) {
	t.Helper()
	acc, _, err := account.Load(app.Paths.AccountDir(constants.ToolClaude, name))
	if err != nil {
		t.Fatal(err)
	}
	be, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	if err := be.Set(t.Context(), acc.Artifacts[claudeadapter.OAuthIdentityArtifact].SecretRef, []byte(identity)); err != nil {
		t.Fatal(err)
	}
}

// Every candidate's count is the one kae use --dry-run reports for a switch to
// it, and a count kae could not establish is absent, never 0. main is live.
func TestClaudeCandidateChoicesMatchTheSwitchCheck(t *testing.T) {
	const approve, cross = "kae approve claude", "kae approve claude --cross-organization"
	for _, tc := range []struct {
		name     string
		sessions []choiceSession
		arrange  func(t *testing.T, app *App, configFile string)
		want     map[string]string
	}{
		{name: "nothing open", want: map[string]string{"main": "0 unknown=0 ", "alt": "0 unknown=0 ", "side": "0 unknown=0 ", "beta": "0 unknown=0 "}},
		{
			name: "no registry", arrange: unreadableRegistry(claudeadapter.RegistryReading{State: constants.SessionUnavailable, Missing: true}),
			want: map[string]string{"main": "0 unknown=0 ", "alt": "0 unknown=0 ", "side": "0 unknown=0 ", "beta": "0 unknown=0 "},
		},
		{
			name: "conversations of two accounts", sessions: []choiceSession{{owner: "main"}, {owner: "main"}, {owner: "alt"}},
			want: map[string]string{"main": "0 unknown=0 ", "alt": "2 unknown=0 " + approve, "side": "3 unknown=0 " + cross, "beta": "absent unknown=3 "},
		},
		{
			name: "an approved move", sessions: []choiceSession{{owner: "main"}}, arrange: func(t *testing.T, app *App, _ string) {
				code, out := captureStdout(t, func() int {
					return runApproveClaude(context.Background(), app, commonOpts{Format: formatText, Yes: true}, false, approveTarget{})
				})
				mustExit(t, constants.ExitOK, code, out)
			},
			want: map[string]string{"main": "0 unknown=0 ", "alt": "0 unknown=0 ", "side": "1 unknown=0 " + cross, "beta": "absent unknown=1 "},
		},
		{
			name: "an unregistered owner", sessions: []choiceSession{{owner: "stranger"}},
			want: map[string]string{"main": "0 unknown=0 ", "alt": "1 unknown=0 ", "side": "1 unknown=0 ", "beta": "absent unknown=1 "},
		},
		{
			name: "one counted and one unknown", sessions: []choiceSession{{owner: "main"}, {owner: "none"}},
			want: map[string]string{"main": "0 unknown=0 ", "alt": "1 unknown=1 " + approve, "side": "1 unknown=1 " + cross, "beta": "absent unknown=2 "},
		},
		{
			name: "approvals in an unknown format", sessions: []choiceSession{{owner: "main"}}, arrange: func(t *testing.T, _ *App, configFile string) {
				writeFile(t, configFile, strings.Replace(readFile(t, configFile), ":true", ":false", 1))
			},
			want: map[string]string{"main": "0 unknown=0 ", "alt": "absent unknown=1 ", "side": "absent unknown=1 ", "beta": "absent unknown=1 "},
		},
		{
			name: "the user's own CLAUDE_CONFIG_DIR", sessions: []choiceSession{{owner: "main"}}, arrange: ownClaudeConfigDir,
			want: map[string]string{"main": "0 unknown=0 ", "alt": "absent unknown=0 ", "side": "absent unknown=0 ", "beta": "absent unknown=0 "},
		},
		{
			name: "neither the live nor the saved login names an account", sessions: []choiceSession{{owner: "main"}}, arrange: func(t *testing.T, app *App, configFile string) {
				writeFile(t, configFile, "{}")
				saveClaudeIdentity(t, app, "alt", "{}")
			},
			want: map[string]string{"main": "0 unknown=0 ", "alt": "absent unknown=1 "},
		},
		{
			// One person's account in two organizations.
			name: "the same account in another organization", sessions: []choiceSession{{owner: "main"}}, arrange: func(t *testing.T, app *App, _ string) {
				saveClaudeIdentity(t, app, "alt", fmt.Sprintf(`{"accountUuid":%q,"emailAddress":"you@example.com","organizationUuid":%q}`, approveMainUUID, approveOrgB))
			},
			want: map[string]string{"main": "0 unknown=0 ", "alt": "1 unknown=0 " + cross},
		},
		{
			name: "an unsupported platform", arrange: unreadableRegistry(claudeadapter.RegistryReading{State: constants.SessionUnsupported}),
			want: map[string]string{"main": "absent unknown=0 ", "alt": "absent unknown=0 ", "side": "absent unknown=0 ", "beta": "absent unknown=0 "},
		},
		{
			name: "an unreadable registry", arrange: unreadableRegistry(claudeadapter.RegistryReading{State: constants.SessionUnavailable}),
			want: map[string]string{"main": "0 unknown=0 ", "alt": "absent unknown=0 ", "side": "absent unknown=0 ", "beta": "absent unknown=0 "},
		},
		{
			name: "a registry longer than kae reads", arrange: unreadableRegistry(claudeadapter.RegistryReading{State: constants.SessionAvailable, Truncated: true}),
			want: map[string]string{"main": "0 unknown=0 ", "alt": "absent unknown=0 ", "side": "absent unknown=0 ", "beta": "absent unknown=0 "},
		},
		{
			name: "an unreadable record", arrange: unreadableRegistry(claudeadapter.RegistryReading{State: constants.SessionAvailable, Unreadable: true}),
			want: map[string]string{"main": "0 unknown=0 ", "alt": "absent unknown=0 ", "side": "absent unknown=0 ", "beta": "absent unknown=0 "},
		},
		{
			name: "a conversation with its own login", sessions: []choiceSession{{owner: "main", launch: "guarded"}},
			want: map[string]string{"main": "0 unknown=0 ", "alt": "0 unknown=0 ", "side": "0 unknown=0 ", "beta": "0 unknown=0 "},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, configFile := choiceApp(t, tc.sessions...)
			if tc.arrange != nil {
				tc.arrange(t, app, configFile)
			}
			before := choiceState(t, app, configFile)
			names := slices.Sorted(maps.Keys(tc.want))
			got := app.claudeCandidateChoices(t.Context(), names)
			for _, name := range names {
				if text := candidateText(got[name]); text != tc.want[name] {
					t.Errorf("%s = %q, want %q", name, text, tc.want[name])
				}
				checked, err := app.checkClaudeAccountChoice(t.Context(), commonOpts{Format: formatJSON, DryRun: true, CheckConversations: true},
					[]runTarget{{Tool: constants.ToolClaude, Account: name}}, true)
				if err != nil {
					t.Fatal(err)
				}
				if checked == nil {
					checked = &claudeAccountChoice{}
				}
				count := 0
				if got[name].Conversations != nil {
					count = *got[name].Conversations
				}
				if count != checked.Conversations || got[name].Unknown != checked.Unknown ||
					!slices.Equal(got[name].ApproveCommand, checked.ApproveCommand) || choicePairs(&claudeAccountChoice{Pairs: got[name].Pairs}) != choicePairs(checked) {
					t.Errorf("%s: candidate %+v differs from the switch check %+v", name, got[name], checked)
				}
			}
			if choiceState(t, app, configFile) != before {
				t.Error("the count wrote")
			}
		})
	}
}

// The count shares the saved records its listing reads: with a conversation
// open, each command still reads a record at most once.
func TestClaudeStopCountsReadEachSavedRecordOnce(t *testing.T) {
	ls := func(args ...string) func(*App) int {
		return func(app *App) int { return cmdLs(context.Background(), args, func(string) *App { return app }) }
	}
	for _, tc := range []struct {
		name string
		run  func(*App) int
	}{
		{"kae ls", ls("--json")},
		{"kae ls account", ls("account", "--json")},
		{"kae ls account --cached-only", ls("account", "--cached-only", "--json")},
		{"kae ls claude", ls("claude", "--json")},
		{"kae quota pick", func(app *App) int {
			return runQuotaAccountView(context.Background(), app, commonOpts{Format: formatJSON}, constants.ToolClaude, true, true)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, _ := choiceApp(t, choiceSession{owner: "main"})
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, errors.New("no provider in this test")
			})}
			be, err := app.secretBackend()
			if err != nil {
				t.Fatal(err)
			}
			counter := &countingBackend{Backend: be, gets: map[string]int{}}
			app.backendForTest = counter
			code, out, stderr := captureBoth(t, func() int { return tc.run(app) })
			mustExit(t, constants.ExitOK, code, out+stderr)
			identities := 0
			for key, n := range counter.gets {
				if n != 1 {
					t.Errorf("read %s %d times", key, n)
				}
				if strings.Contains(key, claudeadapter.OAuthIdentityArtifact) {
					identities++
				}
			}
			if identities != 4 {
				t.Errorf("read %d identities, want 4", identities)
			}
		})
	}
}

// With nothing open the count reads no saved login; otherwise each once.
func TestClaudeCandidateChoicesReadEachSavedIdentityOnce(t *testing.T) {
	for _, tc := range []struct {
		name     string
		sessions []choiceSession
		reads    int
	}{
		{"nothing open", nil, 0},
		{"two conversations", []choiceSession{{owner: "main"}, {owner: "alt"}}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, _ := choiceApp(t, tc.sessions...)
			be, err := app.secretBackend()
			if err != nil {
				t.Fatal(err)
			}
			counter := &countingBackend{Backend: be, gets: map[string]int{}}
			app.backendForTest = counter
			names := []string{"main", "alt", "side", "beta"}
			app.claudeCandidateChoices(t.Context(), names)
			if want := tc.reads * len(names); len(counter.gets) != want {
				t.Errorf("read %d saved records, want %d: %v", len(counter.gets), want, counter.gets)
			}
			for key, n := range counter.gets {
				if n != tc.reads || !strings.Contains(key, claudeadapter.OAuthIdentityArtifact) {
					t.Errorf("read %s %d times", key, n)
				}
			}
		})
	}
}

// With a login environment kae does not support, whose stores it cannot locate,
// every open conversation is unknown.
func TestClaudeCandidateChoicesWithoutAConfiguration(t *testing.T) {
	app, _ := choiceApp(t, choiceSession{owner: "main"})
	setAppEnv(app, claudeadapter.EnvCustomOAuthURL, "https://example.com")
	if _, err := app.realHomeClaudeIdentitySpec(t.Context()); err == nil {
		t.Fatal("the fixture's configuration is located")
	}
	if got := candidateText(app.claudeCandidateChoices(t.Context(), []string{"alt"})["alt"]); got != "absent unknown=1 " {
		t.Errorf("alt = %q", got)
	}
}

// When the secret store does not open, every open conversation is unknown.
func TestClaudeCandidateChoicesWithoutASecretStore(t *testing.T) {
	app, _ := choiceApp(t, choiceSession{owner: "main"})
	app.backendForTest = nil
	app.Config.Security.SecretBackend = "no-such-backend"
	if _, err := app.secretBackend(); err == nil {
		t.Fatal("the fixture's secret store opens")
	}
	if got := candidateText(app.claudeCandidateChoices(t.Context(), []string{"alt"})["alt"]); got != "absent unknown=1 " {
		t.Errorf("alt = %q", got)
	}
}

// choiceRows decodes account_choice by account.
type choiceRows []struct {
	Tool          string                 `json:"tool"`
	Account       string                 `json:"account"`
	Reason        string                 `json:"reason"`
	AccountChoice *claudeCandidateChoice `json:"account_choice"`
}

func (rows choiceRows) text() string {
	var out []string
	for _, row := range rows {
		out = append(out, row.Account+": "+candidateText(row.AccountChoice))
	}
	return strings.Join(out, "\n")
}

const mainConversationChoices = "alt: 1 unknown=0 kae approve claude\n" +
	"beta: absent unknown=1 \n" +
	"main: 0 unknown=0 \n" +
	"side: 1 unknown=0 kae approve claude --cross-organization"

func TestLsShowsClaudeStopCounts(t *testing.T) {
	ls := func(args ...string) func(*App) int {
		return func(app *App) int { return cmdLs(context.Background(), args, func(string) *App { return app }) }
	}
	for _, tc := range []struct {
		name, def string
		run       func(*App) int
		want      string
	}{
		{"kae ls", "ls_report", ls("--json"), mainConversationChoices},
		{"kae ls account", "", ls("account", "--json"), mainConversationChoices},
		{"kae ls account --cached-only", "", ls("account", "--cached-only", "--json"), mainConversationChoices},
		{"kae ls claude", "", ls("claude", "--json"), mainConversationChoices},
		{"kae accounts", "accounts_report", func(app *App) int {
			return runAccounts(context.Background(), app, commonOpts{Format: formatJSON})
		}, "alt: none\nbeta: none\nmain: none\nside: none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, _ := choiceApp(t, choiceSession{owner: "main"})
			code, out, stderr := captureBoth(t, func() int { return tc.run(app) })
			mustExit(t, constants.ExitOK, code, out+stderr)
			if tc.def != "" {
				validateReport(t, out, tc.def)
			}
			var report struct {
				Accounts choiceRows `json:"accounts"`
			}
			if err := json.Unmarshal([]byte(out), &report); err != nil {
				t.Fatal(err)
			}
			if got := report.Accounts.text(); got != tc.want {
				t.Errorf("account_choice:\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

func TestLsTextShowsClaudeStopCounts(t *testing.T) {
	const header = "Open Claude conversations that may stop at Claude's account choice after kae use claude <account>:\n"
	for _, tc := range []struct {
		name     string
		sessions []choiceSession
		arrange  func(*testing.T, *App, string)
		japanese bool
		// only is whether no account's count is listed.
		only bool
		want string
	}{
		{name: "nothing open"},
		{name: "unsupported platform", arrange: unreadableRegistry(claudeadapter.RegistryReading{State: constants.SessionUnsupported})},
		{
			name: "counted", sessions: []choiceSession{{owner: "main"}, {owner: "none"}},
			want: header + "  alt: 1 or more (approvals: kae approve claude)\n  beta: not known\n  main: 0\n" +
				"  side: 1 or more (different organizations; approvals: kae approve claude --cross-organization)\n" +
				"The approvals command covers every other pair of registered accounts too. To write one pair only, run: kae approve claude <from> <to>\n",
		},
		{
			name: "unreadable registry", arrange: unreadableRegistry(claudeadapter.RegistryReading{State: constants.SessionUnavailable}),
			want: header + "  alt: not known\n  beta: not known\n  main: 0\n  side: not known\n",
		},
		{
			name: "in Japanese", sessions: []choiceSession{{owner: "main"}}, japanese: true,
			want: "kae use claude <account> の後に Claude のアカウント選択で止まる可能性がある、開いている会話の件数:\n" +
				"  alt: 1（許可の書き込み: kae approve claude）\n  beta: 不明\n  main: 0\n" +
				"  side: 1（組織が異なる、許可の書き込み: kae approve claude --cross-organization）\n",
		},
		{name: "the user's own CLAUDE_CONFIG_DIR", sessions: []choiceSession{{owner: "main"}}, arrange: ownClaudeConfigDir, only: true, want: "\nOpen Claude conversations that use your own CLAUDE_CONFIG_DIR cannot be checked, so kae does not know how many may stop at Claude's account choice after kae use claude <account>.\n\n"},
		{name: "the user's own CLAUDE_CONFIG_DIR in Japanese", arrange: ownClaudeConfigDir, japanese: true, only: true, want: "\n自分で設定した CLAUDE_CONFIG_DIR を使う Claude の会話は確認できないため、kae use claude <account> の後に Claude のアカウント選択で止まる可能性がある件数は分かりません。\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.japanese {
				l10ntest.UseJapanese(t)
			}
			app, configFile := choiceApp(t, tc.sessions...)
			if tc.arrange != nil {
				tc.arrange(t, app, configFile)
			}
			code, out, stderr := captureBoth(t, func() int {
				return cmdLs(context.Background(), []string{"account", "--no-color"}, func(string) *App { return app })
			})
			mustExit(t, constants.ExitOK, code, out+stderr)
			for _, private := range []string{approveMainUUID, choiceOtherDir, "session-0", "private words"} {
				if strings.Contains(out+stderr, private) {
					t.Errorf("output names %q: %s", private, out+stderr)
				}
			}
			if tc.want == "" && strings.Contains(out, "Open Claude conversations") || !strings.Contains(out, tc.want) {
				t.Errorf("output:\n%s\nwant:\n%s", out, tc.want)
			}
			if tc.only && strings.Contains(out, "  alt: ") {
				t.Errorf("output lists the accounts:\n%s", out)
			}
		})
	}
}

// seedPickReadings saves a fresh reading for each account; side has the most
// left.
func seedPickReadings(t *testing.T, app *App) {
	t.Helper()
	now := app.Now()
	var entries []usageEntry
	for name, used := range map[string]float64{"main": 60, "alt": 50, "side": 10, "beta": 70} {
		acc, _, err := account.Load(app.Paths.AccountDir(constants.ToolClaude, name))
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, usageEntry{
			Tool: constants.ToolClaude, Account: name, Origin: constants.UsageOriginRemote, CapturedAt: acc.CapturedAt, ObservedAt: now,
			Windows: []usagelimit.Window{
				{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: used, ResetsAt: now.Add(time.Hour)},
				{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: used, ResetsAt: now.Add(48 * time.Hour)},
			},
		})
	}
	saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: entries})
}

// The count follows the recommendation: account_choice is the only difference
// between a pick with an open conversation and one without.
func TestQuotaPickShowsClaudeStopCounts(t *testing.T) {
	type pick struct {
		Selected     *json.RawMessage `json:"selected"`
		Explanations choiceRows       `json:"explanations"`
	}
	run := func(t *testing.T, tool string, explain bool, sessions ...choiceSession) (string, pick) {
		t.Helper()
		app, _ := choiceApp(t, sessions...)
		seedPickReadings(t, app)
		code, out, stderr := captureBoth(t, func() int {
			return runQuotaAccountView(context.Background(), app, commonOpts{Format: formatJSON}, tool, true, explain)
		})
		mustExit(t, constants.ExitOK, code, out+stderr)
		validateReport(t, out, "quota_pick_report")
		assertChoicePrivate(t, out+stderr)
		var report pick
		if err := json.Unmarshal([]byte(out), &report); err != nil {
			t.Fatal(err)
		}
		return out, report
	}
	_, explained := run(t, constants.ToolClaude, true, choiceSession{owner: "main"})
	if got := explained.Explanations.text(); got != mainConversationChoices {
		t.Errorf("explanations:\n%s\nwant\n%s", got, mainConversationChoices)
	}
	_, quiet := run(t, constants.ToolClaude, true)
	for i, row := range quiet.Explanations {
		if row.Account != explained.Explanations[i].Account || row.Reason != explained.Explanations[i].Reason {
			t.Errorf("the count changed the recommendation: %+v, %+v", row, explained.Explanations[i])
		}
	}
	for _, explain := range []bool{false, true} {
		_, report := run(t, constants.ToolClaude, explain, choiceSession{owner: "main"})
		if report.Selected == nil {
			t.Fatal("nothing selected")
		}
		var selected choiceRows
		if err := json.Unmarshal([]byte("["+string(*report.Selected)+"]"), &selected); err != nil {
			t.Fatal(err)
		}
		if got := selected.text(); got != "side: 1 unknown=0 kae approve claude --cross-organization" {
			t.Errorf("explain=%t: selected %s", explain, got)
		}
	}
	if out, _ := run(t, constants.ToolCodex, true, choiceSession{owner: "main"}); strings.Contains(out, "account_choice") {
		t.Errorf("a Codex pick carries account_choice: %s", out)
	}
	app, _ := choiceApp(t, choiceSession{owner: "main"})
	code, out := captureStdout(t, func() int {
		return runQuotaAccountView(context.Background(), app, commonOpts{Format: formatJSON}, constants.ToolClaude, false, false)
	})
	if mustExit(t, constants.ExitOK, code, out); strings.Contains(out, "account_choice") {
		t.Errorf("quota list carries account_choice: %s", out)
	}
}

// Only the value 2 adds account_choice to launch candidates, on each complete
// snapshot and with a fresh reading.
func TestWatchLaunchCandidatesShowClaudeStopCounts(t *testing.T) {
	for _, value := range []string{"1", "2"} {
		t.Run(value, func(t *testing.T) {
			app, _ := choiceApp(t, choiceSession{owner: "main"})
			setAppEnv(app, constants.QuotaLaunchCandidatesEnv, value)
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, errors.New("no provider in this test")
			})}
			registry, readings := app.claudeRegistry, 0
			app.claudeRegistry = func() claudeadapter.RegistryReading { readings++; return registry() }
			ready := make(chan struct{}, 1)
			ready <- struct{}{}
			close(ready)
			code, out := captureStdout(t, func() int {
				return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, make(chan time.Time),
					quotaFlags{includeLocalUsage: true}, &quotaRefreshInput{ready: ready})
			})
			mustExit(t, constants.ExitOK, code, out)
			assertChoicePrivate(t, out)
			complete := 0
			for _, line := range validateReportLines(t, out, "quota_watch_snapshot") {
				var report struct {
					LaunchCandidates *struct {
						Tools []struct {
							Accounts choiceRows `json:"accounts"`
						} `json:"tools"`
					} `json:"launch_candidates"`
				}
				if err := json.Unmarshal([]byte(line), &report); err != nil {
					t.Fatal(err)
				}
				if report.LaunchCandidates == nil {
					continue
				}
				complete++
				want := mainConversationChoices
				if value == "1" {
					want = "alt: none\nbeta: none\nmain: none\nside: none"
				}
				if got := report.LaunchCandidates.Tools[0].Accounts.text(); got != want {
					t.Errorf("launch candidates:\n%s\nwant\n%s", got, want)
				}
			}
			wantReadings := 0
			if value == "2" {
				wantReadings = complete
			}
			if complete != 2 || readings != wantReadings {
				t.Errorf("%d complete snapshots, %d registry readings, want 2 and %d", complete, readings, wantReadings)
			}
		})
	}
}
