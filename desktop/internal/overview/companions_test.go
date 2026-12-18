package overview

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// companionReport is a kae companion show --json reply with the cases the page
// tells apart: kae's binding, another source overriding part of it (side is
// bound, main is in effect), a token whose login kae cannot know, a committer
// that differs, and a folder mise does not trust.
const companionReport = `{"schema_version":1,"bound_directories":[
{"directory":"/home/you/code/main-app","profile":"main","mise":"applied","git":{"state":"read",
 "author":{"name":{"value":"main","source":"kae","file":"/home/you/.local/share/kagikae/companion/main/git/config","bound":"main"},
  "email":{"value":"you@example.com","source":"kae","file":"/home/you/.local/share/kagikae/companion/main/git/config","bound":"you@example.com"}},
 "committer":{"name":{"value":"main","source":"kae","file":"/home/you/.local/share/kagikae/companion/main/git/config","bound":"main"},
  "email":{"value":"you@example.com","source":"kae","file":"/home/you/.local/share/kagikae/companion/main/git/config","bound":"you@example.com"}}},
 "gh":{"login":{"value":"main","source":"kae","variable":"GH_TOKEN","file":"/home/you/code/main-app/.config/mise/conf.d/kagikae.toml","bound":"main"}}},
{"directory":"/home/you/code/side-project","profile":"side","mise":"applied","git":{"state":"read",
 "author":{"name":{"value":"main","source":"other","variable":"GIT_AUTHOR_NAME","file":"/home/you/code/mise.toml","bound":"side"},
  "email":{"value":"you@example.com","source":"other","variable":"GIT_AUTHOR_EMAIL","file":"/home/you/code/mise.toml","bound":"you@example.com"}},
 "committer":{"name":{"value":"main","source":"other","file":"/home/you/.gitconfig","bound":"side"},
  "email":{"value":"you@example.com","source":"other","file":"/home/you/.gitconfig"}}},
 "gh":{"login":{"source":"other","variable":"GH_TOKEN","file":"/home/you/code/mise.toml"}}},
{"directory":"/home/you/code/side-project-with-a-long-folder-name-wt1","profile":"side","mise":"untrusted","git":{"state":"read",
 "author":{"name":{"source":"unset"},"email":{"source":"unset"}},"committer":{"name":{"source":"unset"},"email":{"source":"unset"}}},
 "gh":{"login":{"source":"unset"}}}]}`

func TestDecodeCompanionList(t *testing.T) {
	list, ok := decodeCompanionList([]byte(companionReport))
	if !ok || len(list.Directories) != 3 {
		t.Fatalf("the report did not decode: %v %+v", ok, list)
	}
	side := list.Directories[1]
	if side.Author.Name.Source != "other" || side.Author.Name.overriddenBound() != "side" || side.Author.Email.overriddenBound() != "" || side.Login.Value != "" {
		t.Fatalf("side-project: %+v", side)
	}
	for name, raw := range map[string]string{
		"source":    strings.Replace(companionReport, `"source":"kae"`, `"source":"bogus"`, 1),
		"mise":      strings.Replace(companionReport, `"mise":"untrusted"`, `"mise":"maybe"`, 1),
		"relative":  strings.Replace(companionReport, `"/home/you/code/main-app"`, `"code/main-app"`, 1),
		"version":   strings.Replace(companionReport, `"schema_version":1`, `"schema_version":2`, 1),
		"git state": strings.Replace(companionReport, `"state":"read"`, `"state":"guess"`, 1),
	} {
		if _, ok := decodeCompanionList([]byte(raw)); ok {
			t.Errorf("%s: a report outside the contract was accepted", name)
		}
	}
	// A JSON escape of ESC inside a value.
	escape := string(rune(92)) + "u" + "001b[31m"
	escaped := strings.Replace(companionReport, `"value":"main","source":"other"`, `"value":"main`+escape+`","source":"other"`, 1)
	list, ok = decodeCompanionList([]byte(escaped))
	if !ok || list.Directories[1].Author.Name.Value != "" {
		t.Errorf("a value with a control character is shown: %+v", list.Directories[1].Author.Name)
	}
}

// companionsApp is an app on the Companions page whose CLI answers reply.
func companionsApp(t *testing.T, reply func() (runner.ReadResult, error)) (*App, chan func(), *[]string) {
	t.Helper()
	calls := &[]string{}
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) { return runner.ReadResult{}, nil })
	a.Reader, _ = NewReader(a.Switcher.binary, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		if !req.InterruptOnCancel {
			t.Error("a companion read must interrupt kae on cancel, not kill it")
		}
		*calls = append(*calls, strings.Join(req.Args, " "))
		return reply()
	})
	published := make(chan func(), 16)
	a.Publish = func(fn func()) { published <- fn }
	a.Manage = func() {}
	a.home = "/home/you"
	a.setManagementSection(managementCompanions)
	return a, published, calls
}

// readCompanionsPage presses the page's read action and waits for the reading.
func readCompanionsPage(t *testing.T, a *App, tt *ui.Tester, published chan func()) {
	t.Helper()
	if err := tt.Click(a.text("companionsRead")); err != nil {
		t.Fatalf("no read action: %v %v", err, tt.Texts())
	}
	settle(t, tt, published)
}

// Entering the page runs nothing: reading runs every bound folder's mise
// configs, so it waits for the read action, which the unread page explains.
func TestCompanionsReadOnlyOnRequest(t *testing.T) {
	a, published, calls := companionsApp(t, func() (runner.ReadResult, error) {
		return runner.ReadResult{Stdout: []byte(companionReport)}, nil
	})
	tt := ui.NewTester(a.ManagementView, 1400, 900)
	tt.Frame()
	a.setManagementSection(managementCompanions)
	tt.Frame()
	select {
	case <-published:
		t.Fatalf("entering the page started a read: %v", *calls)
	case <-time.After(200 * time.Millisecond):
	}
	if len(*calls) != 0 {
		t.Fatalf("entering the page ran the CLI: %v", *calls)
	}
	if !tt.HasText(a.text("companionsUnread")) {
		t.Fatalf("the unread page does not say what reading runs: %v", tt.Texts())
	}
	readCompanionsPage(t, a, tt, published)
	if len(*calls) != 1 || (*calls)[0] != "companion show --json" {
		t.Fatalf("the read action reads kae companion show --json once: %v", *calls)
	}
	if !tt.HasText("/home/you/code/main-app") {
		t.Errorf("the reading is not shown: %v", tt.Texts())
	}
}

func TestCompanionsPageShowsSourcesAndOverrides(t *testing.T) {
	a, published, _ := companionsApp(t, func() (runner.ReadResult, error) {
		return runner.ReadResult{Stdout: []byte(companionReport)}, nil
	})
	tt := ui.NewTester(a.ManagementView, 1400, 900)
	tt.Frame()
	readCompanionsPage(t, a, tt, published)
	for _, want := range []string{
		"/home/you/code/main-app", "main <you@example.com>", a.text("companionSourceKae"), a.text("companionSourceOther"),
		a.text("companionSourceUnset"), "main <you@example.com>", fmt.Sprintf(a.text("companionBound"), "side"),
		a.text("companionLoginUnknown"), a.text("companionMiseUntrusted"), a.text("companionCommitter") + "main <you@example.com>",
	} {
		if !tt.HasText(want) {
			t.Errorf("the page lacks %q: %v", want, tt.Texts())
		}
	}
	// Only the overridden part follows what the binding sets.
	if tt.HasText(fmt.Sprintf(a.text("companionBound"), "side <you@example.com>")) {
		t.Error("a part the binding agrees with is shown as bound")
	}
	sourceLine := a.text("companionSourceAuthorName") + ": GIT_AUTHOR_NAME" + a.separator() + "~/code/mise.toml"
	if tt.HasText(sourceLine) {
		t.Error("the sources open before the disclosure is opened")
	}
	a.companionsReading.sourcesOpen = true
	tt.Frame()
	if !tt.HasText(sourceLine) {
		t.Errorf("the open sources lack the variable and file: %v", tt.Texts())
	}
	// The committer is listed only where it differs (side-project), and a
	// folder with nothing set takes one line.
	committer, nowhere := 0, 0
	for _, text := range tt.Texts() {
		if strings.HasPrefix(text, a.text("companionSourceCommitterName")+": ") {
			committer++
		}
		if text == a.text("companionSourceNowhere") {
			nowhere++
		}
	}
	if committer != 1 || nowhere != 1 {
		t.Errorf("committer lines %d, lone none lines %d: %v", committer, nowhere, tt.Texts())
	}
}

// The committer gets its own line only when it reads differently from the
// author; a value from another file alone does not count.
func TestCompanionsCommitterOnlyWhenShownDifferently(t *testing.T) {
	report := `{"schema_version":1,"bound_directories":[
{"directory":"/home/you/code/main-app","profile":"main","mise":"applied","git":{"state":"read",
 "author":{"name":{"value":"main","source":"other","file":"/home/you/work.gitconfig"},"email":{"value":"you@example.com","source":"other","file":"/home/you/work.gitconfig"}},
 "committer":{"name":{"value":"main","source":"other","file":"/home/you/.gitconfig"},"email":{"value":"you@example.com","source":"other","file":"/home/you/.gitconfig"}}},
 "gh":{"login":{"source":"unset"}}}]}`
	a, published, _ := companionsApp(t, func() (runner.ReadResult, error) {
		return runner.ReadResult{Stdout: []byte(report)}, nil
	})
	tt := ui.NewTester(a.ManagementView, 1400, 900)
	tt.Frame()
	readCompanionsPage(t, a, tt, published)
	for _, text := range tt.Texts() {
		if strings.HasPrefix(text, a.text("companionCommitter")) {
			t.Fatalf("a committer that reads the same got a line: %v", tt.Texts())
		}
	}
	if !tt.HasText("main <you@example.com>") {
		t.Fatalf("no author: %v", tt.Texts())
	}
}

func TestCompanionsNeedACLIThatShowsThem(t *testing.T) {
	a, published, _ := companionsApp(t, func() (runner.ReadResult, error) {
		return runner.ReadResult{ExitCode: 64}, fmt.Errorf("usage")
	})
	tt := ui.NewTester(a.ManagementView, 820, 900)
	tt.Frame()
	readCompanionsPage(t, a, tt, published)
	if !tt.HasText(a.text("companionsNeedNewerCLI")) {
		t.Fatalf("an old CLI does not ask for an update: %v", tt.Texts())
	}
}

// TestCompanionsPageRenders draws the page in both languages at 360, 820 and
// 1400 points, unread, and read with the sources closed and open, and writes
// the images to $KAE_COMPANIONS_RENDER_DIR when it is set.
func TestCompanionsPageRenders(t *testing.T) {
	dir := os.Getenv("KAE_COMPANIONS_RENDER_DIR")
	for _, language := range []string{"en", "ja"} {
		for _, width := range []int{360, 820, 1400} {
			for _, state := range []string{"unread", "sources-false", "sources-true"} {
				name := fmt.Sprintf("companions-%s-%d-%s", language, width, state)
				t.Run(name, func(t *testing.T) {
					a, published, _ := companionsApp(t, func() (runner.ReadResult, error) {
						return runner.ReadResult{Stdout: []byte(companionReport)}, nil
					})
					a.Japanese = language == "ja"
					tt := ui.NewTester(a.ManagementView, width, 1000)
					tt.SetLocale(language)
					tt.Frame()
					if state != "unread" {
						readCompanionsPage(t, a, tt, published)
					}
					a.companionsReading.sourcesOpen = state == "sources-true"
					tt.Frame()
					if !tt.HasText(a.text("companionsTitle")) {
						t.Fatalf("no Companions panel: %v", tt.Texts())
					}
					assertWithinWidth(t, tt, width)
					if dir != "" {
						writeTestPNG(t, filepath.Clean(dir), name, tt.Image())
					}
				})
			}
		}
	}
}

func TestCompanionsDemoShowsFictionalFolders(t *testing.T) {
	a := testApp()
	a.Manage = func() {}
	a.setManagementSection(managementCompanions)
	tt := ui.NewTester(a.ManagementView, 820, 900)
	if !tt.HasText(a.text("companionsDemo")) || !tt.HasText(a.text("companionSourceOther")) {
		t.Fatalf("the demo shows no fictional folders: %v", tt.Texts())
	}
}
