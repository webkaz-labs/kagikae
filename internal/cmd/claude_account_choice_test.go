package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/textui"
)

// choiceSession is one running session of a fixture. owner is an approveApp
// account, "stranger" for an unregistered one, "apikey" for main's account
// without an account sign-in, "none" for a transcript without an owner line, or
// "" for no transcript. launch is how its process was started: "" from a shell,
// "guarded" by kae run with a login of its own, "unguarded" by kae run --env, or
// "codex" inside a guarded kae run codex.
type choiceSession struct {
	owner, dir, launch string
}

// choiceProcesses is the process list entries of one session's launch.
func choiceProcesses(pid int, launch string) []processEntry {
	kae := pid + 10000
	claude := processEntry{PID: pid, Parent: kae, Name: "claude", Terminal: true}
	run := processEntry{PID: kae, Parent: 50, Name: "kae", Terminal: true}
	guard := processEntry{PID: kae + 10000, Parent: kae, Name: "kae"}
	switch launch {
	case "guarded":
		return []processEntry{run, guard, claude}
	case "unguarded":
		return []processEntry{run, claude}
	case "codex":
		codex := processEntry{PID: kae + 20000, Parent: kae, Name: "codex", Terminal: true}
		claude.Parent = codex.PID
		return []processEntry{run, guard, codex, claude}
	}
	claude.Parent = 50
	return []processEntry{claude}
}

const (
	choiceStrangerUUID = "55555555-5555-4555-8555-555555555555"
	choiceOtherDir     = "/code/side-project"
)

var choiceParties = map[string][2]string{
	"main": {approveMainUUID, approveOrgA}, "alt": {approveAltUUID, approveOrgA},
	"side": {approveSideUUID, approveOrgB}, "stranger": {choiceStrangerUUID, approveOrgA}, "apikey": {approveMainUUID, approveOrgA},
}

// choiceApp is approveApp with main live and the given sessions open in the
// real home.
func choiceApp(t *testing.T, sessions ...choiceSession) (*App, string) {
	t.Helper()
	app, configFile := approveApp(t)
	code, out := captureStdout(t, func() int {
		return runSwitch(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "main")
	})
	mustExit(t, constants.ExitOK, code, out)
	reading := claudeadapter.RegistryReading{State: constants.SessionAvailable, Sessions: []claudeadapter.RegistrySession{}}
	processes := []processEntry{{PID: 50, Parent: 1, Name: "zsh", Terminal: true}}
	for i, s := range sessions {
		dir := s.dir
		if dir == "" {
			dir = choiceOtherDir
		}
		id, pid := fmt.Sprintf("session-%d", i), 1000+i
		processes = append(processes, choiceProcesses(pid, s.launch)...)
		reading.Sessions = append(reading.Sessions, claudeadapter.RegistrySession{SessionID: id, PID: pid, CWD: dir, StartedAt: time.Unix(1, 0), Status: constants.SessionIdle})
		if s.owner == "" {
			continue
		}
		writeFile(t, filepath.Join(app.Env.Home, ".claude", "projects", claudeadapter.ProjectDirName(dir), id+".jsonl"), ownerTranscript(s.owner, id))
	}
	app.claudeRegistry = func() claudeadapter.RegistryReading { return reading }
	app.processList = func() ([]processEntry, bool) { return processes, true }
	return app, configFile
}

// ownerTranscript is the transcript of a conversation that started as owner.
func ownerTranscript(owner, id string) string {
	text := `{"type":"user","message":"private words"}` + "\n"
	via := "login"
	if owner == "apikey" {
		via = "apikey"
	}
	if party, ok := choiceParties[owner]; ok {
		text += fmt.Sprintf(`{"type":"session-owner","accountUuid":%q,"organizationUuid":%q,"sessionId":%q,"via":%q}`+"\n", party[0], party[1], id, via)
	}
	return text
}

// ownClaudeConfigDir moves the live Claude configuration to a CLAUDE_CONFIG_DIR
// the user set; the registry and the transcripts stay where they were.
func ownClaudeConfigDir(t *testing.T, app *App, configFile string) {
	t.Helper()
	dir := filepath.Join(app.Env.Home, "own-claude")
	writeFile(t, filepath.Join(dir, ".claude.json"), readFile(t, configFile))
	writeFile(t, filepath.Join(dir, "settings.json"), readFile(t, app.claudeUserSettingsPath()))
	setAppEnv(app, "CLAUDE_CONFIG_DIR", dir)
}

func setAppEnv(app *App, name, value string) {
	inner := app.Env.Getenv
	app.Env.Getenv = func(key string) string {
		if key == name {
			return value
		}
		return inner(key)
	}
}

// choiceState is everything a refused switch must leave as it was.
func choiceState(t *testing.T, app *App, configFile string) string {
	t.Helper()
	backups, err := backup.List(app.Paths.BackupsDir())
	if err != nil {
		t.Fatal(err)
	}
	return readFile(t, configFile) + readFile(t, app.claudeUserSettingsPath()) + readFile(t, app.Paths.StateFile()) + fmt.Sprint(len(backups))
}

func assertChoicePrivate(t *testing.T, text string) {
	t.Helper()
	for _, private := range []string{approveMainUUID, approveAltUUID, approveSideUUID, choiceStrangerUUID, approveOrgA, approveOrgB, "you@example.com", choiceOtherDir, "session-0", "private words"} {
		if strings.Contains(text, private) {
			t.Errorf("output names %q: %s", private, text)
		}
	}
}

func choicePairs(choice *claudeAccountChoice) string {
	var out []string
	for _, p := range choice.Pairs {
		out = append(out, fmt.Sprintf("%s>%s cross=%t n=%d", p.From, p.To, p.CrossOrganization, p.Conversations))
	}
	return strings.Join(out, ", ")
}

// A switch that open conversations may stop after is refused before any write,
// with the pairs and the approval command; what kae cannot judge never refuses.
func TestUseClaudeStopsForConversationsAtTheAccountChoice(t *testing.T) {
	approve := []string{"kae", "approve", "claude"}
	cross := append(slices.Clone(approve), "--cross-organization")
	for _, tc := range []struct {
		name     string
		sessions []choiceSession
		target   string
		arrange  func(t *testing.T, app *App, configFile string)
		opts     commonOpts
		refused  bool
		// want is the reported pairs; unknown the unjudged count. Both zero
		// with no refusal expects no account_choice.
		want    string
		unknown int
		command []string
		report  bool
	}{
		{name: "across organizations", sessions: []choiceSession{{owner: "main"}, {owner: "main"}}, target: "side", refused: true, want: "main>side cross=true n=2", command: cross},
		{name: "in one organization", sessions: []choiceSession{{owner: "main"}}, target: "alt", refused: true, want: "main>alt cross=false n=1", command: approve},
		{name: "--yes is not --force", sessions: []choiceSession{{owner: "main"}}, target: "alt", opts: commonOpts{Yes: true}, refused: true, want: "main>alt cross=false n=1", command: approve},
		{name: "an owner other than the live account", sessions: []choiceSession{{owner: "alt"}, {owner: "main"}}, target: "side", refused: true, want: "alt>side cross=true n=1, main>side cross=true n=1", command: cross},
		{name: "an unregistered owner has no command", sessions: []choiceSession{{owner: "stranger"}}, target: "alt", refused: true, want: ">alt cross=false n=1"},
		{name: "--force switches and reports", sessions: []choiceSession{{owner: "main"}}, target: "side", opts: commonOpts{Force: true}, want: "main>side cross=true n=1", command: cross, report: true},
		{name: "--dry-run reports", sessions: []choiceSession{{owner: "main"}, {owner: "none"}}, target: "side", opts: commonOpts{DryRun: true}, want: "main>side cross=true n=1", unknown: 1, command: cross, report: true},
		{name: "an approved move", sessions: []choiceSession{{owner: "main"}}, target: "alt", arrange: func(t *testing.T, app *App, configFile string) {
			code, out := captureStdout(t, func() int {
				return runApproveClaude(context.Background(), app, commonOpts{Format: formatText, Yes: true}, false, approveTarget{})
			})
			mustExit(t, constants.ExitOK, code, out)
		}},
		{name: "the conversation's own account", sessions: []choiceSession{{owner: "alt"}}, target: "alt"},
		{name: "the live account again", sessions: []choiceSession{{owner: "side"}}, target: "main"},
		{name: "no owner line", sessions: []choiceSession{{owner: "none"}}, target: "alt", unknown: 1, report: true},
		{name: "no transcript", sessions: []choiceSession{{}}, target: "alt", unknown: 1, report: true},
		{name: "approvals in an unknown format", sessions: []choiceSession{{owner: "main"}}, target: "alt", arrange: func(t *testing.T, _ *App, configFile string) {
			writeFile(t, configFile, strings.Replace(readFile(t, configFile), ":true", ":false", 1))
		}, unknown: 1, report: true},
		{name: "an unreadable registry", target: "alt", arrange: func(_ *testing.T, app *App, _ string) {
			app.claudeRegistry = func() claudeadapter.RegistryReading {
				return claudeadapter.RegistryReading{State: constants.SessionUnavailable}
			}
		}, report: true},
		{name: "no registry", target: "alt", arrange: func(_ *testing.T, app *App, _ string) {
			app.claudeRegistry = func() claudeadapter.RegistryReading {
				return claudeadapter.RegistryReading{State: constants.SessionUnavailable, Missing: true}
			}
		}},
		{name: "the user's own CLAUDE_CONFIG_DIR", sessions: []choiceSession{{owner: "main"}}, target: "alt", arrange: ownClaudeConfigDir, report: true},
		{name: "a registry longer than kae reads", target: "alt", arrange: func(_ *testing.T, app *App, _ string) {
			app.claudeRegistry = func() claudeadapter.RegistryReading {
				return claudeadapter.RegistryReading{State: constants.SessionAvailable, Truncated: true}
			}
		}, report: true},
		{name: "an unreadable record of a running session", target: "alt", arrange: func(_ *testing.T, app *App, _ string) {
			app.claudeRegistry = func() claudeadapter.RegistryReading {
				return claudeadapter.RegistryReading{State: constants.SessionAvailable, Unreadable: true}
			}
		}, report: true},
		{name: "an owner without an account sign-in", sessions: []choiceSession{{owner: "apikey"}}, target: "alt", unknown: 1, report: true},
		{name: "kae run with its own login", sessions: []choiceSession{{owner: "main", launch: "guarded"}}, target: "side"},
		{name: "kae run --env", sessions: []choiceSession{{owner: "main", launch: "unguarded"}}, target: "side", refused: true, want: "main>side cross=true n=1", command: cross},
		{name: "claude inside kae run codex", sessions: []choiceSession{{owner: "main", launch: "codex"}}, target: "side", refused: true, want: "main>side cross=true n=1", command: cross},
		{name: "an unreadable process list", sessions: []choiceSession{{owner: "main", launch: "guarded"}}, target: "side", arrange: func(_ *testing.T, app *App, _ string) {
			app.processList = func() ([]processEntry, bool) { return nil, false }
		}, refused: true, want: "main>side cross=true n=1", command: cross},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, configFile := choiceApp(t, tc.sessions...)
			if tc.arrange != nil {
				tc.arrange(t, app, configFile)
			}
			before := choiceState(t, app, configFile)
			tc.opts.Format = formatJSON
			code, out, stderr := captureBoth(t, func() int {
				return runSwitch(context.Background(), app, tc.opts, constants.ToolClaude, tc.target)
			})
			assertChoicePrivate(t, out+stderr)
			var choice *claudeAccountChoice
			if tc.refused {
				mustExit(t, constants.ExitUnsafeRefused, code, out)
				report := decodeReport[errorReport](t, out, "error_report")
				if report.Reason != constants.SwitchReasonClaudeAccountChoice {
					t.Errorf("reason = %q", report.Reason)
				}
				choice = report.AccountChoice
			} else {
				mustExit(t, constants.ExitOK, code, out)
				validateReport(t, out, "switch_report")
				// switchReport's warnings do not decode back.
				var report struct {
					Results []struct {
						AccountChoice *claudeAccountChoice `json:"account_choice"`
					} `json:"results"`
				}
				if err := json.Unmarshal([]byte(out), &report); err != nil {
					t.Fatal(err)
				}
				choice = report.Results[0].AccountChoice
			}
			if after := choiceState(t, app, configFile); (after == before) != (tc.refused || tc.opts.DryRun) {
				t.Errorf("wrote = %t", after != before)
			}
			if !tc.refused && !tc.report {
				if choice != nil {
					t.Errorf("account_choice = %+v, want none", choice)
				}
				return
			}
			if choice == nil {
				t.Fatalf("no account_choice: %s", out)
			}
			if got := choicePairs(choice); got != tc.want || choice.Unknown != tc.unknown || !slices.Equal(choice.ApproveCommand, tc.command) {
				t.Errorf("pairs %q, unknown %d, command %v; want %q, %d, %v", got, choice.Unknown, choice.ApproveCommand, tc.want, tc.unknown, tc.command)
			}
		})
	}
}

// With the user's own CLAUDE_CONFIG_DIR the warning names that cause, not a
// registry kae could not read: the report can count its running sessions.
func TestUseClaudeNamesTheUsersOwnConfigDir(t *testing.T) {
	for _, tc := range []struct {
		name, want, registry string
		japanese             bool
	}{
		{name: "English", want: "open Claude conversations that use your own CLAUDE_CONFIG_DIR were not checked; kae can check only those under ~/.claude", registry: "could not read Claude's session registry"},
		{name: "Japanese", want: "自分で設定した CLAUDE_CONFIG_DIR を使う Claude の会話は確認していません。kae が確認できるのは ~/.claude の会話だけです", registry: "セッション登録を読み取れない", japanese: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.japanese {
				l10ntest.UseJapanese(t)
			}
			app, configFile := choiceApp(t, choiceSession{owner: "main"})
			ownClaudeConfigDir(t, app, configFile)
			code, out, stderr := captureBoth(t, func() int {
				return runSwitch(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "alt")
			})
			mustExit(t, constants.ExitOK, code, out+stderr)
			if text := out + stderr; !strings.Contains(text, tc.want) || strings.Contains(text, tc.registry) {
				t.Errorf("output:\n%s\nwant %q", text, tc.want)
			}
		})
	}
}

// A target whose saved login names no organization judges nothing. No switch
// reaches this: its managed login is refused first.
func TestAccountChoiceOfATargetWithoutAnOrganization(t *testing.T) {
	app, _ := choiceApp(t, choiceSession{owner: "main"})
	choice, err := app.checkClaudeAccountChoice(context.Background(), commonOpts{Format: formatJSON, CheckConversations: true},
		[]runTarget{{Tool: constants.ToolClaude, Account: "beta"}}, true)
	if err != nil || choice == nil || choice.Conversations != 0 || choice.Unknown != 1 {
		t.Fatalf("choice = %+v, err = %v", choice, err)
	}
}

func TestUseRefusesForceWithAnIsolatedSwitch(t *testing.T) {
	code, _, stderr := captureBoth(t, func() int {
		return cmdUse(context.Background(), []string{"-i", "--force", "claude", "side"}, func(string) *App { return testApp(t, nil) })
	})
	if code != constants.ExitUsage || !strings.Contains(stderr, "--force") {
		t.Fatalf("exit %d: %s", code, stderr)
	}
}

// A session in a directory bound for claude has its own login.
func TestUseClaudeLeavesOutConversationsInBoundDirectories(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name, tool string
		exit       int
	}{
		{"bound for claude", constants.ToolClaude, constants.ExitOK},
		{"bound for another tool", constants.ToolCodex, constants.ExitUnsafeRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			physical, err := filepath.EvalSymlinks(dir)
			if err != nil {
				t.Fatal(err)
			}
			app, _ := choiceApp(t, choiceSession{owner: "main", dir: filepath.Join(physical, "sub")})
			if err := app.recordPinnedDir(paths.PinID(dir), dir); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(dir, fragmentRelPath), renderDirFragment("", modeShared, []isolationEntry{{Tool: tc.tool, Account: "main", EnvVar: isolationEnvVar(tc.tool), Dir: "/store"}}, nil, nil))
			code, out := captureStdout(t, func() int {
				return runSwitch(context.Background(), app, commonOpts{Format: formatJSON}, constants.ToolClaude, "side")
			})
			mustExit(t, tc.exit, code, out)
		})
	}
}

// A profile that changes claude is checked like the single-tool form; the hook
// shape warns once and switches, so it neither fails nor repeats.
func TestUseProfileChecksConversations(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(*App) int
		exit int
	}{
		{"kae use <profile>", func(app *App) int {
			return runSwitch(context.Background(), app, commonOpts{Format: formatText}, "all", "side")
		}, constants.ExitUnsafeRefused},
		{"bare kae use", func(app *App) int {
			return runUseBare(context.Background(), app, commonOpts{Format: formatText}, false, "side", true)
		}, constants.ExitUnsafeRefused},
		{"the hook", func(app *App) int {
			return runUseAuto(context.Background(), app, commonOpts{Format: formatText}, "side", true)
		}, constants.ExitOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, configFile := choiceApp(t, choiceSession{owner: "main"})
			app.Config.Profiles = map[string]config.Profile{"side": {Accounts: map[string]string{constants.ToolClaude: "side"}}}
			term := &bytes.Buffer{}
			app.openTerminal = func() (*textui.Terminal, bool) { return &textui.Terminal{}, true }
			app.terminalIOForTest = term
			before := choiceState(t, app, configFile)
			code, out, stderr := captureBoth(t, func() int { return tc.run(app) })
			mustExit(t, tc.exit, code, out+stderr)
			assertChoicePrivate(t, out+stderr)
			if term.Len() != 0 {
				t.Errorf("asked: %s", term)
			}
			if refused := tc.exit != constants.ExitOK; refused != (choiceState(t, app, configFile) == before) {
				t.Errorf("refused = %t but state changed = %t", refused, !refused)
			}
			if !strings.Contains(stderr, "1 open Claude conversation may stop") || !strings.Contains(stderr, "kae approve claude --cross-organization") {
				t.Errorf("stderr: %s", stderr)
			}
			if tc.exit != constants.ExitOK {
				return
			}
			if code, out, stderr = captureBoth(t, func() int { return tc.run(app) }); code != constants.ExitOK || out+stderr != "" {
				t.Errorf("the next hook run: exit %d, %s%s", code, out, stderr)
			}
		})
	}
}

// On a terminal one question covers the live pair and the conversations' pairs.
func TestUseClaudeAsksOnceForTheConversationsApprovals(t *testing.T) {
	stranger := choiceSession{owner: "stranger"}
	for _, tc := range []struct {
		name, answer, target string
		sessions             []choiceSession
		exit                 int
		asked, written       bool
	}{
		{"yes writes and switches", "y\n", "alt", []choiceSession{{owner: "main"}}, constants.ExitOK, true, true},
		{"no stops", "n\n", "alt", []choiceSession{{owner: "main"}}, constants.ExitUnsafeRefused, true, false},
		{"across organizations stops without asking", "y\n", "side", []choiceSession{{owner: "main"}}, constants.ExitUnsafeRefused, false, false},
		{"a pair it cannot cover stops without asking", "y\n", "alt", []choiceSession{{owner: "main"}, stranger}, constants.ExitUnsafeRefused, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, configFile := choiceApp(t, tc.sessions...)
			app.openTerminal = func() (*textui.Terminal, bool) { return &textui.Terminal{}, true }
			app.terminalIOForTest = bytes.NewBufferString(tc.answer)
			code, out, stderr := captureBoth(t, func() int {
				return runSwitch(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, tc.target)
			})
			mustExit(t, tc.exit, code, out+stderr)
			assertChoicePrivate(t, out+stderr)
			if got := strings.Contains(out, "approvals to write:\n  main -> alt\n"); got != tc.asked {
				t.Errorf("asked = %t, want %t: %s", got, tc.asked, out)
			}
			key := approveKey(approveMainUUID, approveOrgA, approveAltUUID, approveOrgA)
			if got := strings.Contains(readFile(t, configFile), key); got != tc.written {
				t.Errorf("written = %t, want %t", got, tc.written)
			}
			if tc.exit != constants.ExitOK && !strings.Contains(stderr, "--force") {
				t.Errorf("the refusal does not name --force: %s", stderr)
			}
		})
	}
}

// A re-login points the settings through buildSwitch without this check.
func TestInternalClaudeSwitchIsNotCheckedForConversations(t *testing.T) {
	app, _ := choiceApp(t, choiceSession{owner: "main"})
	report, err := buildSwitch(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "side")
	if err != nil || report.Results[0].AccountChoice != nil {
		t.Fatalf("report %+v, err %v", report, err)
	}
}

func TestAccountChoiceRefusalInJapanese(t *testing.T) {
	l10ntest.UseJapanese(t)
	app, _ := choiceApp(t, choiceSession{owner: "main"})
	code, out, stderr := captureBoth(t, func() int {
		return runSwitch(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "side")
	})
	mustExit(t, constants.ExitUnsafeRefused, code, out)
	for _, want := range []string{"会話 1 件が", "--force", "  main -> side（組織が異なる）: 1 件", "kae approve claude --cross-organization"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q: %s", want, stderr)
		}
	}
}

// kae use --dry-run is where a person sees the count of the account they would
// switch to (Tab completion shows none): a warning with the approval command,
// exit 0 and nothing written.
func TestUseDryRunShowsTheTargetsStopCount(t *testing.T) {
	app, configFile := choiceApp(t, choiceSession{owner: "main"})
	before := choiceState(t, app, configFile)
	code, out, stderr := captureBoth(t, func() int {
		return runSwitch(context.Background(), app, commonOpts{Format: formatText, DryRun: true}, constants.ToolClaude, "side")
	})
	mustExit(t, constants.ExitOK, code, out+stderr)
	assertChoicePrivate(t, out+stderr)
	if !strings.Contains(out, "warning: 1 open Claude conversation may stop at Claude's account choice after this switch") ||
		!strings.Contains(out, "kae approve claude --cross-organization") {
		t.Errorf("stdout: %s\nstderr: %s", out, stderr)
	}
	if choiceState(t, app, configFile) != before {
		t.Error("the dry run wrote")
	}
}

func TestUseParsesForce(t *testing.T) {
	if opts, _, ok := parseUseFlags([]string{"--force"}); !ok || !opts.Force {
		t.Fatal("--force is not carried")
	}
}
