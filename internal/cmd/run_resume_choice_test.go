package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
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
		if err := app.inheritClaudeRunSettings(t.Context(), filepath.Dir(path), true); err != nil {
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
			if err := app.inheritClaudeRunSettings(t.Context(), filepath.Dir(private(t, app, "alt")), true); err != nil {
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
