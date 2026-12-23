package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/textui"
)

// The preview's account_choice is judged against the approvals the launch
// would see, writes nothing and changes no exit code. main and alt share an
// organization, side has another and beta has none.
func TestRunResumePreviewReportsTheAccountChoice(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	mainToAlt := approveKey(approveMainUUID, approveOrgA, approveAltUUID, approveOrgA)
	approvals := func(members string) string { return `{"approvedAccountMoves":{` + members + `}}` }
	private := func(t *testing.T, app *App, name string) string {
		_, home, err := app.resumeAccountHome(constants.ToolClaude, name)
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Join(home, claudeRunConfigName)
	}
	// dropInherited is a launch that inherited the approval from the real home,
	// followed by its removal from the private configuration alone.
	dropInherited := func(t *testing.T, app *App, realConfig string) {
		writeFile(t, realConfig, approvals(`"`+mainToAlt+`":true`))
		path := private(t, app, "alt")
		mkdirs(t, filepath.Dir(path))
		if err := app.inheritClaudeRunSettings(t.Context(), filepath.Dir(path)); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(readFile(t, path), mainToAlt) {
			t.Fatal("the launch inherited no approval")
		}
		writeFile(t, path, approvals(""))
	}
	for _, tc := range []struct {
		name, owner, target string
		arrange             func(t *testing.T, app *App, realConfig string)
		want                string
	}{
		{name: "another account", owner: "main", target: "alt", want: "possible main>alt cross=false n=1 kae approve claude"},
		{name: "another organization", owner: "main", target: "side", want: "possible main>side cross=true n=1 kae approve claude --cross-organization"},
		{name: "the same account", owner: "alt", target: "alt", want: "none  "},
		{name: "an unregistered owner", owner: "stranger", target: "alt", want: "possible >alt cross=false n=1 "},
		{name: "an approval in the real home", owner: "alt", target: "main", want: "none  "},
		{name: "an approval in the private configuration", owner: "main", target: "alt", want: "none  ", arrange: func(t *testing.T, app *App, _ string) {
			writeFile(t, private(t, app, "alt"), approvals(`"`+mainToAlt+`":true`))
		}},
		{name: "an inherited approval the real home lost", owner: "main", target: "alt", want: "possible main>alt cross=false n=1 kae approve claude", arrange: func(t *testing.T, app *App, realConfig string) {
			before := readFile(t, realConfig)
			writeFile(t, realConfig, approvals(`"`+mainToAlt+`":true`))
			mkdirs(t, filepath.Dir(private(t, app, "alt")))
			if err := app.inheritClaudeRunSettings(t.Context(), filepath.Dir(private(t, app, "alt"))); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(readFile(t, private(t, app, "alt")), mainToAlt) {
				t.Fatal("the launch inherited no approval")
			}
			writeFile(t, realConfig, before)
		}},
		{name: "an approval across organizations", owner: "main", target: "side", want: "unknown  ", arrange: func(t *testing.T, _ *App, realConfig string) {
			writeFile(t, realConfig, approvals(`"`+approveKey(approveMainUUID, approveOrgA, approveSideUUID, approveOrgB)+`":true`))
		}},
		{name: "an approval the private configuration dropped", owner: "main", target: "alt", want: "possible main>alt cross=false n=1 ", arrange: func(t *testing.T, app *App, realConfig string) {
			dropInherited(t, app, realConfig)
		}},
		{name: "an approval both configurations dropped", owner: "main", target: "alt", want: "possible main>alt cross=false n=1 ", arrange: func(t *testing.T, app *App, realConfig string) {
			before := readFile(t, realConfig)
			dropInherited(t, app, realConfig)
			writeFile(t, realConfig, before)
		}},
		{name: "a real configuration kae approve refuses to write", owner: "main", target: "alt", want: "possible main>alt cross=false n=1 ", arrange: func(t *testing.T, app *App, realConfig string) {
			elsewhere := filepath.Join(app.Env.Home, "elsewhere.json")
			if err := os.Rename(realConfig, elsewhere); err != nil {
				t.Fatal(err)
			}
			mustSymlink(t, elsewhere, realConfig)
		}},
		{name: "private approvals in an unknown format", owner: "alt", target: "main", want: "unknown  ", arrange: func(t *testing.T, app *App, _ string) {
			writeFile(t, private(t, app, "main"), `{"approvedAccountMoves":[]}`)
		}},
		{name: "real approvals in an unknown format", owner: "main", target: "alt", want: "unknown  ", arrange: func(t *testing.T, _ *App, realConfig string) {
			writeFile(t, realConfig, `{"approvedAccountMoves":[]}`)
		}},
		{name: "a target without an organization", owner: "main", target: "beta", want: "unknown  "},
		{name: "no owner", owner: "none", target: "alt", want: "unknown  "},
		{name: "an API key", owner: "apikey", target: "alt", want: "unknown  "},
		{name: "no record", target: "alt", want: "unknown  "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workspace, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Chdir(workspace)
			app, realConfig := approveApp(t)
			writeFile(t, app.ConfigPath, "")
			if tc.owner != "" {
				writeFile(t, claudeadapter.TranscriptPath(filepath.Join(app.Env.Home, ".claude"), claudeadapter.ProjectDirName(workspace), id), ownerTranscript(tc.owner, id))
			}
			if tc.arrange != nil {
				tc.arrange(t, app, realConfig)
			}
			before := treeText(t, app.Env.Home)
			be, err := app.secretBackend()
			if err != nil {
				t.Fatal(err)
			}
			counter := &countingBackend{Backend: be, gets: map[string]int{}}
			app.backendForTest = counter
			preview := func(format string) (string, string) {
				code, out, stderr := captureBoth(t, func() int {
					return previewRunResume(context.Background(), app, commonOpts{Format: format, DryRun: true}, runFlagValues{}, tc.target, []string{constants.ToolClaude, "--resume", id})
				})
				mustExit(t, constants.ExitOK, code, out+stderr)
				assertChoicePrivate(t, out+stderr)
				return out, stderr
			}
			out, _ := preview(formatJSON)
			for key, n := range counter.gets {
				if n != 1 {
					t.Errorf("read %s %d times", key, n)
				}
			}
			report := decodeReport[runResumePreview](t, out, "run_resume_preview_report")
			choice := report.AccountChoice
			if choice == nil {
				t.Fatalf("no account_choice: %s", out)
			}
			if strings.Contains(out, `"action"`) {
				t.Errorf("a Codex action for Claude: %s", out)
			}
			if got := fmt.Sprintf("%s %s %s", choice.Stop, choicePairs(&claudeAccountChoice{Pairs: choice.Pairs}), strings.Join(choice.ApproveCommand, " ")); got != tc.want {
				t.Errorf("account_choice = %q, want %q", got, tc.want)
			}
			text, _ := preview(formatText)
			line := map[constants.RunAccountChoiceStop]string{
				constants.RunAccountChoicePossible: "This conversation may stop at Claude's account choice",
				constants.RunAccountChoiceUnknown:  "Could not check whether this conversation stops",
			}[choice.Stop]
			if line == "" && strings.Contains(text, "account choice") || !strings.Contains(text, line) {
				t.Errorf("text = %s, want %q", text, line)
			}
			if command := strings.Join(choice.ApproveCommand, " "); command != "" && !strings.Contains(text, "approvals: "+command+")") {
				t.Errorf("text names no approval command: %s", text)
			}
			if cross := strings.Contains(tc.want, "cross=true"); cross != strings.Contains(text, "(different organizations") {
				t.Errorf("text does not tell the organizations apart: %s", text)
			}
			if treeText(t, app.Env.Home) != before {
				t.Error("the preview wrote")
			}
		})
	}
}

func TestRunResumePreviewAccountChoiceInJapanese(t *testing.T) {
	l10ntest.UseJapanese(t)
	code, out := captureStdout(t, func() int {
		claudeResumeChoice{Stop: constants.RunAccountChoicePossible, ApproveCommand: []string{"kae", "approve", "claude"}}.print()
		return constants.ExitOK
	})
	if want := "この会話は Claude のアカウント選択で止まる可能性があります（許可の書き込み: kae approve claude）。\n"; code != constants.ExitOK || out != want {
		t.Errorf("out = %q, want %q", out, want)
	}
}

// treeText is every file below root with its contents.
func treeText(t *testing.T, root string) string {
	t.Helper()
	var out strings.Builder
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fmt.Fprintln(&out, path)
		if entry.Type().IsRegular() {
			out.WriteString(readFile(t, path))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// The short form of a Claude resume makes the preview's judgement before it
// launches: a possible stop refuses unless forced, an answer kae cannot judge
// warns and resumes, and only a pair in one organization is offered, once, on
// a terminal outside --no-prompt, --exec and --json.
func TestRunResumeChecksTheAccountChoiceBeforeLaunching(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	mainToAlt := approveKey(approveMainUUID, approveOrgA, approveAltUUID, approveOrgA)
	for _, tc := range []struct {
		name, owner, target, answer string
		opts                        commonOpts
		refused, asked, written     bool
		stderr                      string
	}{
		{name: "another account stops", owner: "main", target: "alt", refused: true, stderr: "kae approve claude"},
		{name: "--force resumes with a warning", owner: "main", target: "alt", answer: "y\n", opts: commonOpts{Force: true}, stderr: "may stop at Claude's account choice under claude/alt"},
		{name: "the same account resumes", owner: "alt", target: "alt"},
		{name: "an approved move resumes", owner: "alt", target: "main"},
		{name: "an unknown owner warns and resumes", owner: "none", target: "alt", stderr: "could not check whether this conversation stops"},
		{name: "no record warns and resumes", target: "alt", stderr: "could not check whether this conversation stops"},
		{name: "yes writes and resumes", owner: "main", target: "alt", answer: "y\n", asked: true, written: true},
		{name: "no stops", owner: "main", target: "alt", answer: "n\n", asked: true, refused: true},
		{name: "across organizations stops without asking", owner: "main", target: "side", answer: "y\n", refused: true, stderr: "kae approve claude --cross-organization"},
		{name: "an unregistered owner stops without asking", owner: "stranger", target: "alt", answer: "y\n", refused: true},
		{name: "--no-prompt stops without asking", owner: "main", target: "alt", answer: "y\n", opts: commonOpts{RunNoPrompt: true}, refused: true},
		{name: "--exec stops without asking", owner: "main", target: "alt", answer: "y\n", opts: commonOpts{RunExec: true}, refused: true},
		{name: "--json stops without asking", owner: "main", target: "alt", answer: "y\n", opts: commonOpts{Format: formatJSON}, refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workspace, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Chdir(workspace)
			app, realConfig := approveApp(t)
			writeFile(t, app.ConfigPath, "")
			if tc.owner != "" {
				writeFile(t, claudeadapter.TranscriptPath(filepath.Join(app.Env.Home, ".claude"), claudeadapter.ProjectDirName(workspace), id), ownerTranscript(tc.owner, id))
			}
			if tc.answer != "" {
				app.openTerminal = func() (*textui.Terminal, bool) { return &textui.Terminal{}, true }
				app.terminalIOForTest = bytes.NewBufferString(tc.answer)
			}
			keysBefore := approvalKeys(t, realConfig)
			opts := tc.opts
			if opts.Format == "" {
				opts.Format = formatText
			}
			code, out, stderr := captureBoth(t, func() int {
				return finish(opts, app.checkResumeAccountChoice(context.Background(), opts, tc.target, id))
			})
			assertChoicePrivate(t, out+stderr)
			if refused := code == constants.ExitUnsafeRefused; refused != tc.refused || !refused && code != constants.ExitOK {
				t.Fatalf("exit %d, want refused %t: %s%s", code, tc.refused, out, stderr)
			}
			if got := strings.Contains(out, "approvals to write:\n  main -> alt\n"); got != tc.asked {
				t.Errorf("asked = %t, want %t: %s", got, tc.asked, out)
			}
			var added []string
			for key := range approvalKeys(t, realConfig) {
				if !keysBefore[key] {
					added = append(added, key)
				}
			}
			if want := map[bool]string{true: mainToAlt}[tc.written]; strings.Join(added, " ") != want {
				t.Errorf("approvals added = %q, want %q", added, want)
			}
			if !strings.Contains(stderr, tc.stderr) || tc.stderr == "" && !tc.refused && stderr != "" {
				t.Errorf("stderr = %q, want %q", stderr, tc.stderr)
			}
			if tc.refused && opts.Format == formatJSON {
				report := decodeReport[errorReport](t, out, "error_report")
				choice := report.ResumeAccountChoice
				if report.Reason != constants.SwitchReasonClaudeAccountChoice || choice == nil || choice.Stop != constants.RunAccountChoicePossible ||
					strings.Join(choice.ApproveCommand, " ") != "kae approve claude" || report.AccountChoice != nil {
					t.Errorf("report: %s", out)
				}
			} else if tc.refused && (!strings.Contains(stderr, "--force") || !strings.Contains(stderr, " -> "+tc.target+"")) {
				t.Errorf("the refusal names no pair or --force: %s", stderr)
			}
		})
	}
}

// approvalKeys is the set of account moves the .claude.json at path approves.
func approvalKeys(t *testing.T, path string) map[string]bool {
	t.Helper()
	var config struct {
		Approved map[string]bool `json:"approvedAccountMoves"`
	}
	if err := json.Unmarshal([]byte(readFile(t, path)), &config); err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	for key := range config.Approved {
		keys[key] = true
	}
	return keys
}

// The launch makes the check before it prepares or starts anything.
func TestRunResumeRefusesBeforeTheLaunch(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(workspace)
	app, _ := approveApp(t)
	isolateProcessEnv(t, app)
	writeFile(t, app.ConfigPath, "[security]\nsecret_backend = \"file\"\n")
	writeFile(t, claudeadapter.TranscriptPath(filepath.Join(app.Env.Home, ".claude"), claudeadapter.ProjectDirName(workspace), id), ownerTranscript("main", id))
	launched := false
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		launched = true
		return 0, nil
	})
	before := treeText(t, app.Env.Home)
	code, out, stderr := captureBoth(t, func() int {
		return cmdRun(t.Context(), []string{"--json", "--resume", id, "claude", "alt"}, testNewApp)
	})
	mustExit(t, constants.ExitUnsafeRefused, code, out+stderr)
	if report := decodeReport[errorReport](t, out, "error_report"); report.ResumeAccountChoice == nil || launched {
		t.Fatalf("launched %t, report %s", launched, out)
	}
	if treeText(t, app.Env.Home) != before {
		t.Error("the refused resume wrote")
	}
}

func TestRunResumeRefusalInJapanese(t *testing.T) {
	l10ntest.UseJapanese(t)
	choice := claudeResumeChoice{Stop: constants.RunAccountChoicePossible, Pairs: []accountChoicePair{{From: "main", To: "alt", Conversations: 1}}, ApproveCommand: []string{"kae", "approve", "claude"}}
	err := errf(constants.ExitUnsafeRefused, "this conversation may stop at Claude's account choice under claude/%s; nothing was launched. To resume anyway, add --force", "alt")
	err.resumeChoice = &choice
	code, out, stderr := captureBoth(t, func() int { return finish(commonOpts{Format: formatText}, err) })
	mustExit(t, constants.ExitUnsafeRefused, code, out)
	for _, want := range []string{"この会話は claude/alt では", "--force", "  main -> alt: 1 件", "kae approve claude"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q: %s", want, stderr)
		}
	}
}
