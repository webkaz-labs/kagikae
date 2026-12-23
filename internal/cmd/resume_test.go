package cmd

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/picker"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
	"github.com/webkaz-labs/kagikae/internal/textui"
)

// resumeFixture has the codex accounts main and side, main logged in, and Codex lists
// what add gave it.
type resumeFixture struct {
	codexConversationsFixture
	folder string
	listed []map[string]any
	// check is what codex features list says of the account check, and asked whether
	// kae asked.
	check string
	asked bool
	// shown is the table kae put up, and choice the answer to it.
	shown  *picker.Table
	choice func(picker.Table) (picker.Choice, bool)
	argv   []string
	env    []string
	exit   int
}

func newResumeFixture(t *testing.T) *resumeFixture {
	t.Helper()
	f := &resumeFixture{codexConversationsFixture: newCodexConversationsFixture(t)}
	app := f.app
	isolateProcessEnv(t, app)
	app.Now = func() time.Time { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.FixedZone("", 9*3600)) }
	writeFile(t, app.ConfigPath, "[security]\nsecret_backend = \"file\"\n")
	auth := filepath.Join(f.real, codexSharedAuthFile)
	for name, workspace := range map[string]string{"main": residentMain, "side": residentSide} {
		writeFile(t, auth, resumeLogin(app, workspace))
		mustExit(t, constants.ExitOK, runCapture(t.Context(), app, commonOpts{Format: formatText}, constants.ToolCodex, name), "")
	}
	writeFile(t, auth, resumeLogin(app, residentMain))
	writeFile(t, filepath.Join(f.real, "state_5.sqlite"), "")
	f.folder = filepath.Join(app.Env.Home, "code", "side-project")
	if err := os.MkdirAll(f.folder, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(f.folder)
	app.openTerminal = func() (*textui.Terminal, bool) { return &textui.Terminal{}, true }
	app.pickTable = func(_ context.Context, table picker.Table, _ picker.Options) (picker.Choice, bool, error) {
		f.shown = &table
		if f.choice == nil {
			return picker.Choice{}, true, nil
		}
		choice, cancelled := f.choice(table)
		return choice, cancelled, nil
	}
	withInteractive(t, func(_ context.Context, env []string, name string, args ...string) (int, error) {
		f.argv, f.env = append([]string{name}, args...), env
		return f.exit, nil
	})
	return f
}

func resumeLogin(app *App, workspace string) string {
	return codexChatGPTLogin("chatgpt", workspaceToken(workspace), jwtWithExp(app.Now().Add(time.Hour)), "fixture-"+workspace, workspace)
}

// add puts a conversation of the login of user and workspace in the shared history.
func (f *resumeFixture) add(t *testing.T, id, name, folder string, updated time.Time, user, workspace string) string {
	t.Helper()
	meta := map[string]any{"id": id}
	if user != "" {
		meta["creator_user_id"] = user
	}
	if workspace != "" {
		meta["creator_account_id"] = workspace
	}
	line, err := json.Marshal(map[string]any{"type": "session_meta", "payload": meta})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.real, rollout(codex.HistoryItem, id, ".jsonl"))
	writeFile(t, path, string(line)+"\n{}\n")
	f.listed = append(f.listed, map[string]any{"id": id, "name": name, "preview": "first message", "cwd": folder, "path": path, "updatedAt": updated.Unix()})
	return path
}

func (f *resumeFixture) resume(t *testing.T, format, account string) (code int, stdout, stderr string) {
	t.Helper()
	page, err := json.Marshal(map[string]any{"data": f.listed, "nextCursor": nil})
	if err != nil {
		t.Fatal(err)
	}
	// The shell of the fake has an echo of its own, so the page is in a file.
	writeFile(t, filepath.Join(filepath.Dir(f.indexer), "listed"), string(page))
	withRunWithEnv(t, func(_ context.Context, _ []string, name string, args ...string) (string, string, int) {
		if name != constants.ToolCodex || !slices.Equal(args, []string{"features", "list"}) {
			t.Errorf("kae ran %s %q", name, args)
		}
		f.asked = true
		if f.check == "" {
			return "", "no such command", 2
		}
		return "apps  stable  true\n" + f.check + "\n", "", 0
	}, func() {
		code, stdout, stderr = captureBoth(t, func() int {
			return f.app.resumeCodex(t.Context(), commonOpts{Format: format}, account)
		})
	})
	return code, stdout, stderr
}

func chooseConversationID(id string, alternate bool) func(picker.Table) (picker.Choice, bool) {
	return func(picker.Table) (picker.Choice, bool) { return picker.Choice{Value: id, Alternate: alternate}, false }
}

var escapes = regexp.MustCompile("\x1b\\[[0-9;]*m")

func screen(table picker.Table, width, height int, keys ...tea.KeyPressMsg) string {
	var model tea.Model = picker.NewTable(table, picker.Options{NoColor: true})
	model, _ = model.Update(tea.WindowSizeMsg{Width: width, Height: height})
	for _, key := range keys {
		model, _ = model.Update(key)
	}
	return escapes.ReplaceAllString(model.View().Content, "")
}

// fillApprovedList is the list of the approved screen, with one more elsewhere.
func (f *resumeFixture) fillApprovedList(t *testing.T) {
	t.Helper()
	at := func(month time.Month, day, hour, minute int) time.Time {
		return time.Date(2026, month, day, hour, minute, 0, 0, f.app.Now().Location())
	}
	f.add(t, conversationA, "ログイン画面の修正", f.folder, at(12, 23, 11, 48), conflictUser(residentMain), residentMain)
	f.add(t, "55555555-5555-4555-8555-555555555555", "", filepath.Join(f.app.Env.Home, "main-app"), at(12, 23, 9, 0), conflictUser(residentMain), residentSide)
	f.add(t, conversationB, "テストが遅い原因の調査", f.folder, at(12, 22, 21, 40), conflictUser(residentSide), residentSide)
	f.add(t, conversationC, "README の整理", f.folder, at(12, 20, 9, 0), conflictUser(residentSide), residentSide)
	f.add(t, conversationD, "依存の更新", f.folder, at(10, 3, 9, 0), "", "")
}

func TestResumeCodexScreen(t *testing.T) {
	l10ntest.UseJapanese(t)
	f := newResumeFixture(t)
	f.fillApprovedList(t)
	code, out, stderr := f.resume(t, formatText, "")
	mustExit(t, constants.ExitCancelled, code, out+stderr)
	if out+stderr != "" || f.argv != nil {
		t.Errorf("a cancelled choice printed %q and ran %q", out+stderr, f.argv)
	}
	const want = `Codex の会話 · ~/code/side-project · 今のアカウント: main
検索:

  更新        始めたアカウント   会話
> 12 分前     main               ログイン画面の修正
  昨日 21:40  side               テストが遅い原因の調査
  12/20       side               README の整理
  10/03       不明               依存の更新

↑↓ 選ぶ · Enter 今のアカウントで再開 · Ctrl-F コピーして続ける · Tab すべてのフォルダー · Esc 閉じる`
	if got := screen(*f.shown, 110, 24); got != want {
		t.Errorf("screen:\n%s\nwant:\n%s", got, want)
	}
	const all = `Codex の会話 · すべてのフォルダー · 今のアカウント: main
検索:

  更新        始めたアカウント   フォルダー           会話
> 12 分前     main               ~/code/side-project  ログイン画面の修正
  3 時間前    不明               ~/main-app           first message
  昨日 21:40  side               ~/code/side-project  テストが遅い原因の調査
  12/20       side               ~/code/side-project  README の整理
  10/03       不明               ~/code/side-project  依存の更新

↑↓ 選ぶ · Enter 今のアカウントで再開 · Ctrl-F コピーして続ける · Tab 今のフォルダー · Esc 閉じる`
	if got := screen(*f.shown, 110, 24, tea.KeyPressMsg{Code: tea.KeyTab}); got != all {
		t.Errorf("screen of all folders:\n%s\nwant:\n%s", got, all)
	}
	f.resume(t, formatText, "side")
	for _, want := range []string{"再開するアカウント: side", "Enter side で再開"} {
		if got := screen(*f.shown, 110, 24); !strings.Contains(got, want) {
			t.Errorf("no %q with a named account:\n%s", want, got)
		}
	}
}

func TestResumeCodexSaysWhereTheConversationsAre(t *testing.T) {
	f := newResumeFixture(t)
	code, out, _ := f.resume(t, formatText, "")
	mustExit(t, constants.ExitOK, code, out)
	if f.shown != nil || !strings.Contains(out, "There are no Codex conversations yet.") {
		t.Errorf("without a conversation: %q, a list %t", out, f.shown != nil)
	}
	f.add(t, conversationA, "elsewhere", f.app.Env.Home, f.app.Now(), "", "")
	f.resume(t, formatText, "")
	if got := screen(*f.shown, 100, 24); !strings.Contains(got, "No conversations in this folder. Tab shows those of all folders.") {
		t.Errorf("no way to the other folders:\n%s", got)
	}
}

// Both IDs have to be those of an account for the list to name it.
func TestResumeCodexReport(t *testing.T) {
	f := newResumeFixture(t)
	now := f.app.Now()
	unseen := string([]rune{0x202e, 0x85})
	for _, c := range []struct{ id, name, user, workspace string }{
		{conversationA, "a\x1b[31m\nb" + unseen + "c", conflictUser(residentSide), residentSide},
		{conversationB, "", conflictUser(residentMain), residentSide},
		{conversationC, "c", conflictUser(residentMain), ""},
		{conversationD, "d", "", ""},
	} {
		f.add(t, c.id, c.name, f.folder, now, c.user, c.workspace)
	}
	f.app.openTerminal = nil
	code, out, stderr := f.resume(t, formatJSON, "")
	mustExit(t, constants.ExitOK, code, out+stderr)
	report := decodeReport[resumeReport](t, out, "resume_report")
	if report.Account == nil || *report.Account != "main" || len(report.Conversations) != 4 {
		t.Fatalf("report = %s", out)
	}
	started := make([]string, len(report.Conversations))
	for i, c := range report.Conversations {
		if !c.InCurrentFolder {
			t.Errorf("%s is not in the current folder", c.ID)
		}
		if c.StartedAccount != nil {
			started[i] = *c.StartedAccount
		}
	}
	if want := []string{"side", "", "", ""}; !slices.Equal(started, want) {
		t.Errorf("started by %q, want %q", started, want)
	}
	if got := report.Conversations[0].Name; got != "a [31m b c" {
		t.Errorf("name = %q", got)
	}
	if got := report.Conversations[1].Name; got != "first message" {
		t.Errorf("name of one without = %q", got)
	}
	for _, private := range []string{residentMain, residentSide, "user-", conflictEmail, "rollout-"} {
		if strings.Contains(out+stderr, private) {
			t.Errorf("the report has %q", private)
		}
	}
	requests := readFile(t, filepath.Join(f.indexHome(t), "requests"))
	for _, want := range []string{`"sourceKinds":["cli","vscode"]`, `"archived":false`, `"modelProviders":[]`} {
		if !strings.Contains(requests, want) {
			t.Errorf("Codex was not asked for %s: %s", want, requests)
		}
	}
	if strings.Contains(requests, "currentAccountOnly") {
		t.Errorf("kae asked for one account: %s", requests)
	}
}

func TestResumeCodexRefuses(t *testing.T) {
	none := func(*testing.T, *resumeFixture) {}
	for _, tc := range []struct {
		name, account, format string
		setup                 func(*testing.T, *resumeFixture)
		exit                  int
		says                  string
	}{
		{name: "no terminal", setup: func(_ *testing.T, f *resumeFixture) { f.app.openTerminal = nil }, exit: constants.ExitUsage, says: "kae resume codex --json"},
		{name: "unknown account", account: "alt", setup: none, exit: constants.ExitNotFound, says: "alt"},
		{name: "no codex", setup: func(_ *testing.T, f *resumeFixture) {
			f.app.Env.LookPath = func(string) (string, error) { return "", os.ErrNotExist }
		}, exit: constants.ExitUnsupported, says: "could not find the Codex executable"},
		{name: "no list", format: formatJSON, setup: func(t *testing.T, f *resumeFixture) {
			writeFile(t, f.indexer, "#!/bin/sh\nexit 1\n")
		}, exit: constants.ExitError, says: "could not get the list of conversations from Codex"},
		{name: "no database yet", setup: func(t *testing.T, f *resumeFixture) {
			if err := os.Remove(filepath.Join(f.real, "state_5.sqlite")); err != nil {
				t.Fatal(err)
			}
		}, exit: constants.ExitError, says: "has not made its list of conversations yet"},
		{name: "gone since", setup: func(t *testing.T, f *resumeFixture) {
			f.choice = func(picker.Table) (picker.Choice, bool) {
				if err := os.RemoveAll(filepath.Join(f.real, codex.HistoryItem)); err != nil {
					t.Fatal(err)
				}
				return picker.Choice{Value: conversationA}, false
			}
		}, exit: constants.ExitNotFound, says: "no longer there"},
		{name: "apart, named account", account: "side", setup: func(_ *testing.T, f *resumeFixture) {
			tool := f.app.Config.Tools[constants.ToolCodex]
			tool.SharedDenylistExtra = []string{codex.HistoryItem}
			f.app.Config.Tools[constants.ToolCodex] = tool
		}, exit: constants.ExitUnsupported, says: "kae run codex side -- codex resume"},
		{name: "a home of its own", setup: func(t *testing.T, f *resumeFixture) {
			home := f.app.Paths.GlobalIsolatedHomeDir(constants.ToolCodex, "side")
			writeFile(t, filepath.Join(home, codexSharedConfigFile), "")
			f.app.Env.Getenv = func(name string) string {
				if name == "CODEX_HOME" {
					return home
				}
				return ""
			}
		}, exit: constants.ExitUnsupported, says: "keeps its conversations in"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResumeFixture(t)
			f.add(t, conversationA, "a", f.folder, f.app.Now(), "", "")
			tc.setup(t, f)
			format := formatText
			if tc.format != "" {
				format = tc.format
			}
			code, out, stderr := f.resume(t, format, tc.account)
			mustExit(t, tc.exit, code, out+stderr)
			if !strings.Contains(out+stderr, tc.says) || f.argv != nil {
				t.Errorf("said %q, want %q; ran %q", out+stderr, tc.says, f.argv)
			}
		})
	}
	for _, args := range [][]string{{}, {"claude"}, {"other"}, {"codex", "main", "side"}} {
		code, out, stderr := captureBoth(t, func() int { return cmdResume(t.Context(), args, testNewApp) })
		mustExit(t, constants.ExitUsage, code, out+stderr)
		if slices.Equal(args, []string{"claude"}) && !strings.Contains(stderr, "does not list Claude conversations yet") {
			t.Errorf("kae resume claude says %q", stderr)
		}
	}
}

const (
	accountCheckOn  = "cli_resume_account_check  under development  true"
	accountCheckOff = "cli_resume_account_check  under development  false"
)

func TestResumeCodexContinues(t *testing.T) {
	mainUser, sideUser := conflictUser(residentMain), conflictUser(residentSide)
	for _, tc := range []struct {
		name, account, user, workspace, check string
		alternate                             bool
		want                                  string
		asks                                  bool
	}{
		{name: "same account", user: mainUser, workspace: residentMain, check: accountCheckOn, want: "resume"},
		{name: "other account, no check", user: sideUser, workspace: residentSide, check: accountCheckOff, want: "resume", asks: true},
		{name: "other account", user: sideUser, workspace: residentSide, check: accountCheckOn, want: "fork", asks: true},
		{name: "other user", user: sideUser, workspace: residentMain, check: accountCheckOn, want: "fork", asks: true},
		{name: "other workspace", user: mainUser, workspace: residentSide, check: accountCheckOn, want: "fork", asks: true},
		{name: "other user alone", user: sideUser, check: accountCheckOn, want: "fork", asks: true},
		{name: "no creator", check: accountCheckOn, want: "resume"},
		{name: "no answer", user: sideUser, workspace: residentSide, want: "resume", asks: true},
		{name: "unknown answer", user: sideUser, workspace: residentSide, check: "cli_resume_account_check: on", want: "resume", asks: true},
		{name: "no such feature", user: sideUser, workspace: residentSide, check: "other  stable  true", want: "resume", asks: true},
		{name: "copy asked for", user: mainUser, workspace: residentMain, alternate: true, want: "fork"},
		{name: "named account, its own", account: "side", user: sideUser, workspace: residentSide, check: accountCheckOn, want: "resume"},
		{name: "named account, another", account: "side", user: mainUser, workspace: residentMain, check: accountCheckOn, want: "fork", asks: true},
		{name: "named account, no check", account: "side", user: mainUser, workspace: residentMain, check: accountCheckOff, want: "resume", asks: true},
		{name: "named account, copy asked for", account: "side", user: sideUser, workspace: residentSide, alternate: true, want: "fork"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResumeFixture(t)
			f.check, f.exit = tc.check, 3
			f.add(t, conversationA, "a", f.folder, f.app.Now(), tc.user, tc.workspace)
			f.choice = chooseConversationID(conversationA, tc.alternate)
			code, out, stderr := f.resume(t, formatText, tc.account)
			mustExit(t, 3, code, out+stderr)
			want, env := []string{"codex", tc.want, conversationA}, []string(nil)
			if tc.account != "" {
				want = slices.Concat([]string{"codex"}, sharedDatabases(t, f.app), []string{"--no-daemon", tc.want, conversationA})
				home, err := filepath.EvalSymlinks(f.app.codexSharedRunHome(tc.account))
				if err != nil {
					t.Fatal(err)
				}
				env = []string{"CODEX_HOME=" + home, "KAE_ACCOUNT=codex/" + tc.account}
			}
			if !slices.Equal(f.argv, want) || !slices.Equal(f.env, env) {
				t.Errorf("ran %q with %q, want %q with %q", f.argv, f.env, want, env)
			}
			if f.asked != tc.asks {
				t.Errorf("asked Codex for its features: %t", f.asked)
			}
			if said := strings.Contains(stderr, "kae continues it in a copy"); said != (tc.want == "fork" && !tc.alternate) {
				t.Errorf("stderr = %q", stderr)
			}
		})
	}
}

func TestResumeCodexNamesTheOtherCodexThatHasTheConversation(t *testing.T) {
	f := newResumeFixture(t)
	f.exit = 1
	f.add(t, conversationA, "a", f.folder, f.app.Now(), "", "")
	f.choice = chooseConversationID(conversationA, false)
	name := filepath.Join(f.real, codexWriterLocks, conversationA+".lock")
	writeFile(t, name, "")
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	held, err := lock.AcquireFile(file)
	if err != nil {
		t.Fatal(err)
	}
	const open = "Another Codex has this conversation open"
	if code, _, stderr := f.resume(t, formatText, ""); code != 1 || !strings.Contains(stderr, open) {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	held.Release()
	if code, _, stderr := f.resume(t, formatText, ""); code != 1 || strings.Contains(stderr, open) {
		t.Errorf("without the other: exit %d, stderr %q", code, stderr)
	}
}

func filesBelow(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		names = append(names, path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// The preview says what the launch would do, and Codex gets no home of an account for it.
func TestRunResumePreviewReportsTheCodexAction(t *testing.T) {
	for _, tc := range []struct {
		name, workspace, check string
		want                   constants.ResumeAction
	}{
		{"its own", residentSide, accountCheckOn, constants.ResumeActionResume},
		{"another, no check", residentMain, accountCheckOff, constants.ResumeActionResume},
		{"another", residentMain, accountCheckOn, constants.ResumeActionCopy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResumeFixture(t)
			f.add(t, conversationA, "a", f.folder, f.app.Now(), conflictUser(tc.workspace), tc.workspace)
			before := filesBelow(t, f.app.Env.Home)
			for _, format := range []string{formatJSON, formatText} {
				var code int
				var out, stderr string
				withRunWithEnv(t, func(_ context.Context, env []string, _ string, args ...string) (string, string, int) {
					home, _ := codexHomeOf(runnertest.Added(env))
					if !slices.Equal(args, []string{"features", "list"}) || home == "" || strings.HasPrefix(home, f.app.Env.Home) {
						t.Errorf("ran codex %q on %q", args, home)
					}
					if got := readFile(t, filepath.Join(home, codexSharedConfigFile)); !strings.Contains(got, "fixture-model") {
						t.Errorf("settings = %q", got)
					}
					return tc.check + "\n", "", 0
				}, func() {
					code, out, stderr = captureBoth(t, func() int {
						return previewRunResume(t.Context(), f.app, commonOpts{Format: format, DryRun: true}, runFlagValues{}, "side", []string{constants.ToolCodex, "--no-daemon", "resume", conversationA})
					})
				})
				mustExit(t, constants.ExitOK, code, out+stderr)
				if format == formatText {
					if strings.Contains(out, "in a copy") != (tc.want == constants.ResumeActionCopy) {
						t.Errorf("text = %q", out)
					}
				} else if report := decodeReport[runResumePreview](t, out, "run_resume_preview_report"); report.Action != tc.want {
					t.Errorf("action = %q, want %q", report.Action, tc.want)
				}
			}
			if after := filesBelow(t, f.app.Env.Home); !slices.Equal(before, after) {
				t.Errorf("the preview changed files:\n%q\n%q", before, after)
			}
		})
	}
}

func TestConversationTime(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 30, 0, 0, time.FixedZone("", 9*3600))
	for ago, want := range map[time.Duration]string{
		0:                             "just now",
		-30 * time.Second:             "just now",
		59 * time.Minute:              "59m ago",
		time.Hour:                     "1h ago",
		12*time.Hour + 30*time.Minute: "12h ago",
		12*time.Hour + 31*time.Minute: "yesterday 23:59",
		48 * time.Hour:                "2025/12/30",
		-48 * time.Hour:               "01/03",
	} {
		if got := conversationTime(now.Add(-ago).UTC(), now); got != want {
			t.Errorf("%s ago = %q, want %q", ago, got, want)
		}
	}
}

// A saved login that kae cannot read is said, because its conversations are unknown.
func TestResumeCodexSaysWhichLoginItCannotRead(t *testing.T) {
	f := newResumeFixture(t)
	f.add(t, conversationA, "a", f.folder, f.app.Now(), conflictUser(residentSide), residentSide)
	saved, _, err := account.Load(f.app.Paths.AccountDir(constants.ToolCodex, "side"))
	if err != nil {
		t.Fatal(err)
	}
	be, err := f.app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	for _, artifact := range saved.Artifacts {
		if err := be.Delete(t.Context(), artifact.SecretRef); err != nil {
			t.Fatal(err)
		}
	}
	code, out, stderr := f.resume(t, formatJSON, "")
	mustExit(t, constants.ExitOK, code, out+stderr)
	if report := decodeReport[resumeReport](t, out, "resume_report"); report.Conversations[0].StartedAccount != nil || !strings.Contains(stderr, "codex/side") {
		t.Errorf("report %s, stderr %q", out, stderr)
	}
}

// The other two launches of kae run --resume: on a copy of the login, while another Codex
// has the login, and through a relay to a server.
func TestRunResumeContinuesInACopyOnEveryRoute(t *testing.T) {
	f := newCodexCopyFixture(t)
	f.hold(t, "side")
	line := `{"type":"session_meta","payload":{"creator_user_id":"another","creator_account_id":"another"}}` + "\n"
	writeFile(t, filepath.Join(f.app.Env.Home, ".codex", rollout(codex.HistoryItem, conversationA, ".jsonl")), line)
	var argv []string
	withInteractive(t, func(_ context.Context, _ []string, _ string, args ...string) (int, error) {
		argv = args
		return 0, nil
	})
	withRunWithEnv(t, func(_ context.Context, env []string, _ string, _ ...string) (string, string, int) {
		if home, _ := codexHomeOf(runnertest.Added(env)); !f.app.isLoginCopyHome(home) {
			t.Errorf("asked the Codex on %s", home)
		}
		return accountCheckOn, "", 0
	}, func() {
		code, out, stderr := captureBoth(t, func() int {
			return runRun(t.Context(), f.app, commonOpts{Format: formatText, RunResume: conversationA}, runModeSharedConfig, constants.ToolCodex, "side", []string{"codex", "--no-daemon", "resume", conversationA})
		})
		mustExit(t, constants.ExitOK, code, out+stderr)
		if !strings.Contains(stderr, "runs on a copy of its login") || !slices.Equal(argv[len(argv)-2:], []string{"fork", conversationA}) {
			t.Errorf("ran %q, stderr %q", argv, stderr)
		}
	})

	launch := codexTUILaunch{binary: "codex", resumeID: conversationA}
	for fork, want := range map[bool]string{false: "resume", true: "fork"} {
		launch.fork = fork
		if got := launch.threadCommand(); !slices.Equal(got, []string{want, conversationA}) {
			t.Errorf("client arguments = %q", got)
		}
	}
}
