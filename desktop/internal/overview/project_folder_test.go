package overview

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// folderCLI answers the management reads of fictional bindings. places is the
// user level of a tool in a directory: "store account" for a binding, "" for
// the shared global selection, "isolated account" for an isolated one, "fail" for a failed read and "warn" before either for a
// report with warnings.
type folderCLI struct {
	pins     []binding
	places   map[string]string
	requests []string
}

func (f *folderCLI) read(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
	f.requests = append(f.requests, request.Dir+" "+strings.Join(request.Args, " "))
	switch tool := request.Args[1]; tool {
	case "pin":
		rows := make([]string, 0, len(f.pins))
		for _, pin := range f.pins {
			var accounts, stores []string
			for tool, account := range pin.Accounts {
				accounts = append(accounts, fmt.Sprintf("%q:%q", tool, account))
				stores = append(stores, fmt.Sprintf("%q:%q", tool, pin.Stores[tool]))
			}
			rows = append(rows, fmt.Sprintf(`{"directory":%q,"mode":%q,"profile":"","accounts":{%s},"stores":{%s}}`,
				pin.Directory, pin.Mode, strings.Join(accounts, ","), strings.Join(stores, ",")))
		}
		return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"bound_directories":[` + strings.Join(rows, ",") + `]}`)}, nil
	case "kae":
		return runner.ReadResult{Stdout: []byte(`{"schema_version":1,"group":"kae","places":[]}`)}, nil
	default:
		level, warned := strings.CutPrefix(f.places[request.Dir+" "+tool], "warn ")
		if level == "fail" {
			return runner.ReadResult{ExitCode: 1}, errRead
		}
		user := fmt.Sprintf(`"path":"/fixture/home/.%s","source":"global","mode":"auth"`, tool)
		if account, isolated := strings.CutPrefix(level, "isolated "); isolated {
			user = fmt.Sprintf(`"path":"/fixture/isolated/%s","source":"global","mode":"sync","account":%q`, account, account)
		} else if store, account, bound := strings.Cut(level, " "); bound {
			user = fmt.Sprintf(`"path":%q,"source":"pin","mode":"isolated","account":%q`, store, account)
		}
		return runner.ReadResult{Warning: warned, Stdout: fmt.Appendf(nil,
			`{"schema_version":1,"tool":%q,"places":[{"group":%q,"kind":"user","exists":true,"in_effect":true,%s}]}`, tool, tool, user)}, nil
	}
}

func folderBinding(directory, tool, account, store string) binding {
	return binding{Directory: directory, Mode: "isolated", Accounts: map[string]string{tool: account}, Stores: map[string]string{tool: store}}
}

func TestFolderWithoutARecordReportsEachTool(t *testing.T) {
	root := t.TempDir()
	parent, folder := filepath.Join(root, "main-app"), filepath.Join(root, "main-app", "docs")
	link, file := filepath.Join(root, "alias"), filepath.Join(root, "notes.txt")
	if err := errors.Join(os.MkdirAll(folder, 0o755), os.Symlink(parent, link), os.WriteFile(file, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	pins := []binding{folderBinding(parent, "claude", "main", "/fixture/store-a"), folderBinding(filepath.Join(root, "side-project"), "codex", "side", "/fixture/store-b")}
	global := func(tool string) folderTool { return folderTool{tool: tool, source: "global"} }
	for _, tc := range []struct {
		name, project, claude, codex string
		pins                         []binding
		want                         []folderTool
		problem, recorded            string
		tool                         string
	}{
		{name: "codex is the tool of the page", tool: "codex", project: folder, claude: "/fixture/store-a main", want: []folderTool{{"claude", "pin", "main", parent}, global("codex")}},
		{name: "binding above for one tool", project: folder, claude: "/fixture/store-a main", want: []folderTool{{"claude", "pin", "main", parent}, global("codex")}},
		{name: "nothing above", project: root, want: []folderTool{global("claude"), global("codex")}},
		{name: "a warning settles nothing", project: folder, claude: "warn /fixture/store-a main", codex: "warn ", want: []folderTool{{tool: "claude"}, {tool: "codex"}}},
		{name: "a failed tool leaves the other", project: folder, claude: "fail", want: []folderTool{{tool: "claude"}, global("codex")}},
		{name: "a store no record has", project: folder, claude: "/fixture/other main", want: []folderTool{{"claude", "pin", "main", ""}, global("codex")}},
		{name: "a store two records have", project: folder, claude: "/fixture/store-a main", pins: append(slices.Clone(pins), folderBinding(root, "claude", "main", "/fixture/store-a")), want: []folderTool{{"claude", "pin", "main", ""}, global("codex")}},
		{name: "another spelling of a bound folder", project: link, claude: "/fixture/store-a main", recorded: parent},
		{name: "another spelling, store shared by two records", project: link, claude: "/fixture/store-a main", pins: append(slices.Clone(pins), folderBinding(root, "claude", "main", "/fixture/store-a")), recorded: parent},
		{name: "another spelling with a warning", project: link, claude: "warn /fixture/store-a main", recorded: parent},
		{name: "the recorded path", project: parent, claude: "/fixture/store-a main", recorded: parent},
		{name: "missing folder", project: filepath.Join(root, "gone"), claude: "fail", codex: "fail", want: []folderTool{{tool: "claude"}, {tool: "codex"}}, problem: "projectFolderMissing"},
		{name: "a file", project: file, claude: "fail", codex: "fail", want: []folderTool{{tool: "claude"}, {tool: "codex"}}, problem: "projectFolderNotFolder"},
		{name: "a failed CLI in a folder that opens", project: folder, claude: "fail", codex: "fail", want: []folderTool{{tool: "claude"}, {tool: "codex"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.pins == nil {
				tc.pins = pins
			}
			cli := &folderCLI{pins: tc.pins, places: map[string]string{tc.project + " claude": tc.claude, tc.project + " codex": tc.codex}}
			reader, err := NewReader(filepath.Join(root, "kae"), cli.read)
			if err != nil {
				t.Fatal(err)
			}
			tool := tc.tool
			if tool == "" {
				tool = "claude"
			}
			result := reader.management(context.Background(), managementScope{Tool: tool, Project: tc.project})
			if result.PlacesState != "unavailable" && (len(result.Places) != 1 || result.Places[0].Group != tool) {
				t.Fatalf("places of another tool: %+v", result.Places)
			}
			wantProject := tc.project
			if tc.recorded != "" {
				wantProject = tc.recorded
			}
			if result.Scope.Project != wantProject || !reflect.DeepEqual(result.folderTools, tc.want) || result.folderProblem != tc.problem || len(result.Pins) != len(tc.pins) {
				t.Fatalf("project=%s tools=%+v problem=%q pins=%d", result.Scope.Project, result.folderTools, result.folderProblem, len(result.Pins))
			}
			if last := cli.requests[len(cli.requests)-1]; tc.recorded != "" && last != tc.recorded+" ls claude --places-only --json" {
				t.Fatal("the recorded binding was not read in its own path", last)
			}
		})
	}
}

func TestFolderThatCannotBeOpened(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens every folder")
	}
	closed := filepath.Join(t.TempDir(), "closed")
	if err := os.Mkdir(closed, 0); err != nil {
		t.Fatal(err)
	}
	if got := folderProblem(closed); got != "projectFolderUnreadable" {
		t.Fatal(got)
	}
	if got := folderProblem(filepath.Join(closed, "inside")); got != "projectFolderUnreadable" {
		t.Fatal(got)
	}
}

// folderPage is a connected Project page with a fake folder dialog.
type folderPage struct {
	*App
	cli     *folderCLI
	updates chan func()
	starts  []string
	done    func(string, error)
}

func newFolderPage(t *testing.T, project string, cli *folderCLI) *folderPage {
	t.Helper()
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("choosing a folder ran a change")
		return runner.ReadResult{}, errRead
	})
	a.Reader.run = cli.read
	for i := range a.Accounts {
		a.Accounts[i].GlobalMode = "shared"
		a.Accounts[i].Active = a.Accounts[i].Name == "main"
	}
	p := &folderPage{App: a, cli: cli, updates: make(chan func(), 4)}
	a.Publish = func(fn func()) { p.updates <- fn }
	a.ChooseFolder = func(start string, done func(string, error)) {
		p.starts = append(p.starts, start)
		p.done = done
	}
	a.Project = project
	a.setManagementSection(managementProject)
	t.Cleanup(a.Close)
	return p
}

// settle delivers the published updates of the read or dialog under way.
func (p *folderPage) settle(t *testing.T, tt *ui.Tester) {
	t.Helper()
	receiveUpdate(t, p.updates)()
	tt.Frame()
}

func TestFolderDialogOutcomes(t *testing.T) {
	root := t.TempDir()
	bound, other := filepath.Join(root, "main-app"), filepath.Join(root, "side-project")
	if err := errors.Join(os.Mkdir(bound, 0o755), os.Mkdir(other, 0o755)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, path, notice string
		err                error
		project            string
		reads              bool
	}{
		{name: "canceled", project: bound},
		{name: "failed", err: errors.New("no dialog"), notice: "projectFolderFailed", project: bound},
		{name: "unusable path", path: other + "\n", notice: "projectFolderRefused", project: bound},
		{name: "another folder", path: other + "/", project: other, reads: true},
		{name: "the same folder", path: bound, project: bound, reads: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := &folderCLI{pins: []binding{folderBinding(bound, "claude", "main", "/fixture/store-a")}}
			p := newFolderPage(t, bound, cli)
			tt := ui.NewTester(p.ManagementView, 560, 650)
			p.settle(t, tt)
			before, reads := p.management, len(cli.requests)
			choose := p.text("projectFolderChoose")
			for i := 0; i < 20 && !tt.Focused(choose); i++ {
				tt.Key(0, ui.KeyTab)
			}
			if !tt.Focused(choose) {
				t.Fatal("the action is not keyboard reachable")
			}
			tt.KeyDown(ui.KeyEnter)
			tt.KeyRepeat(0, ui.KeyEnter)
			tt.KeyUp(ui.KeyEnter)
			tt.Key(0, ui.KeySpace)
			if !slices.Equal(p.starts, []string{bound}) {
				t.Fatal("one open dialog did not stay the only one at the selected directory", p.starts)
			}
			p.done(tc.path, tc.err)
			p.settle(t, tt)
			if p.Project != tc.project {
				t.Fatal("project", p.Project)
			}
			if !tc.reads {
				if p.management != before || len(cli.requests) != reads || p.managementLoading || !tt.Focused(choose) {
					t.Fatal("a dialog without a choice changed the page or lost focus")
				}
				if node, ok := tt.AccessByRole(ui.RoleStatus, p.text(tc.notice)); tc.notice != "" && (!ok || node.Offscreen) {
					t.Fatal("the reason is not announced", tt.Texts())
				}
				return
			}
			if !p.managementLoading || !tt.Focused(p.text("project")) {
				t.Fatal("the choice did not start a read with focus on the field")
			}
			p.settle(t, tt)
			if p.management == before || p.management.Scope.Project != tc.project {
				t.Fatal("the read did not cover the choice")
			}
		})
	}
}

func TestFolderChosenDuringAReadReplacesIt(t *testing.T) {
	root := t.TempDir()
	cli := &folderCLI{}
	p := newFolderPage(t, filepath.Join(root, "first"), cli)
	tt := ui.NewTester(p.ManagementView, 820, 650)
	late := receiveUpdate(t, p.updates)
	if err := tt.Click(p.text("projectFolderChoose")); err != nil {
		t.Fatal(err)
	}
	p.done(filepath.Join(root, "second"), nil)
	p.settle(t, tt)
	late()
	if p.management != nil || !p.managementLoading {
		t.Fatal("the read of the folder left behind was shown")
	}
	p.settle(t, tt)
	if p.management == nil || p.management.Scope.Project != filepath.Join(root, "second") {
		t.Fatal("the chosen folder was not read")
	}
}

func TestFolderChoiceAfterTheWindowClosedIsDropped(t *testing.T) {
	p := newFolderPage(t, "/fixture/first", &folderCLI{})
	p.requestProjectFolder()
	late := p.done
	p.AbandonProjectFolder()
	p.requestProjectFolder()
	late("/fixture/late", nil)
	receiveUpdate(t, p.updates)()
	if p.Project != "/fixture/first" || p.projectFolder.request == nil {
		t.Fatal("a dropped dialog changed the project or ended the next one")
	}
}

func TestFolderPageNamesWhatApplies(t *testing.T) {
	root := t.TempDir()
	bound, inside, link := filepath.Join(root, "main-app"), filepath.Join(root, "main-app", "docs"), filepath.Join(root, "alias")
	if err := errors.Join(os.MkdirAll(inside, 0o755), os.Symlink(bound, link)); err != nil {
		t.Fatal(err)
	}
	places := map[string]string{
		inside + " claude": "/fixture/store-a main", link + " claude": "/fixture/store-a main",
		filepath.Join(root, "gone") + " claude": "fail", filepath.Join(root, "gone") + " codex": "fail",
		root + " codex": "warn ",
	}
	for _, tc := range []struct {
		name, project string
		en, ja        []string
	}{
		{
			"inside", inside,
			[]string{"A newly started claude uses the binding of main-app above this folder (main).", "A newly started codex uses the global selection.", "Go to main-app"},
			[]string{"新しく起動する claude には、上のフォルダ main-app の固定（main）が効きます。", "新しく起動する codex には、全体の選択が効きます。", "main-app へ移る"},
		},
		{
			"unconfirmed", root,
			[]string{"A newly started claude uses the global selection.", "Could not confirm which binding a newly started codex uses."},
			[]string{"新しく起動する claude には、全体の選択が効きます。", "新しく起動する codex にどの固定が効くか、確認できませんでした。"},
		},
		{"missing", filepath.Join(root, "gone"), []string{"This folder was not found. It may have been moved or deleted."}, []string{"このフォルダは見つかりません。移動または削除された可能性があります。"}},
		{"alias", link, []string{link + " is the same folder as this binding. Showing its recorded path."}, []string{link + " は、この固定と同じフォルダです。記録されたパスで表示しています。"}},
	} {
		for _, japanese := range []bool{false, true} {
			for _, size := range []bindingsSize{{820, 1, true}, {560, 1, false}, {560, 1.5, false}} {
				for _, dark := range []bool{false, true} {
					name := fmt.Sprintf("folder-%s-ja%t-%d-%.1f-dark%t", tc.name, japanese, size.width, size.scale, dark)
					t.Run(name, func(t *testing.T) {
						p := newFolderPage(t, tc.project, &folderCLI{pins: []binding{folderBinding(bound, "claude", "main", "/fixture/store-a")}, places: places})
						p.Japanese = japanese
						tt := ui.NewTesterWith(p.ManagementView, size.width, 650, ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{TextScale: size.scale}})
						p.settle(t, tt)
						writeTestPNG(t, os.Getenv("KAE_PROJECT_FOLDER_RENDER_DIR"), name, tt.Image())
						want := tc.en
						if japanese {
							want = tc.ja
						}
						for _, text := range want {
							if !tt.HasText(text) {
								t.Fatalf("missing %q in %q", text, tt.Texts())
							}
						}
						if tc.project == link {
							if p.Project != bound || p.management.exactBinding(p.Project) == nil || tt.HasText(p.text("projectBindingAbsent")) {
								t.Fatal("another spelling did not use the recorded binding", p.Project)
							}
							return
						}
						if p.Project != tc.project || !tt.HasText(p.text("projectBindingAbsent")) || !tt.HasText(bound) {
							t.Fatal("the folder did not stay selected beside the bindings")
						}
						for _, node := range tt.AccessAll() {
							if b := node.Bounds; node.Role == ui.RoleButton && (b.X < 0 || b.X+b.W > float32(size.width)) {
								t.Fatal("an action is cut off", node.Name, b)
							}
						}
					})
				}
			}
		}
	}
}

func TestGoToTheBindingAbove(t *testing.T) {
	root := t.TempDir()
	bound, inside := filepath.Join(root, "main-app"), filepath.Join(root, "main-app", "docs")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	pin := binding{Directory: bound, Mode: "isolated", Accounts: map[string]string{"claude": "main", "codex": "side"}, Stores: map[string]string{"claude": "/fixture/store-a", "codex": "/fixture/store-b"}}
	p := newFolderPage(t, inside, &folderCLI{pins: []binding{pin}, places: map[string]string{inside + " claude": "/fixture/store-a main", inside + " codex": "/fixture/store-b side"}})
	tt := ui.NewTester(p.ManagementView, 820, 650)
	p.settle(t, tt)
	name := fmt.Sprintf(p.text("projectFolderGo"), "main-app") + " · " + bound
	above := p.folderToolText(p.management.folderTools[0])
	if !tt.HasText(above) {
		t.Fatal("the binding above is not named", tt.Texts())
	}
	buttons := 0
	for _, node := range tt.AccessAll() {
		if node.Role == ui.RoleButton && node.Name == name {
			buttons++
		}
	}
	if buttons != 1 {
		t.Fatal("two tools of one binding need one action", buttons)
	}
	for i := 0; i < 20 && !tt.Focused(name); i++ {
		tt.Key(0, ui.KeyTab)
	}
	tt.Key(0, ui.KeyEnter)
	if p.Project != bound || !tt.Focused(p.text("project")) {
		t.Fatal("the action did not select the binding above", p.Project)
	}
	if !p.managementLoading || tt.HasText(above) {
		t.Fatal("what applied in the folder left behind is shown for the new one", tt.Texts())
	}
	p.settle(t, tt)
	if p.management.exactBinding(bound) == nil || len(p.management.folderTools) != 0 || tt.HasText(above) {
		t.Fatal("the bound folder still reports what applies above it")
	}
}

func TestFolderChosenBehindAnotherPageIsDropped(t *testing.T) {
	for _, err := range []error{nil, errRead} {
		p := newFolderPage(t, "/fixture/first", &folderCLI{})
		p.requestProjectFolder()
		p.setManagementSection(managementAccount)
		p.managementReloginGuide, p.managementFocusTarget = true, "guide"
		p.done("/fixture/second", err)
		// The read of the first folder may publish before the dialog does.
		for p.projectFolder.request != nil {
			receiveUpdate(t, p.updates)()
		}
		if p.Project != "/fixture/first" || !p.managementReloginGuide || p.managementFocusTarget != "guide" || p.projectFolder.notice != "" {
			t.Fatal("a choice behind another page changed that page", p.Project, p.managementFocusTarget, p.projectFolder.notice)
		}
	}
}

func TestAnotherSpellingIsNotNamedForTheNextProject(t *testing.T) {
	root := t.TempDir()
	bound, other, link := filepath.Join(root, "main-app"), filepath.Join(root, "side-project"), filepath.Join(root, "alias")
	if err := errors.Join(os.Mkdir(bound, 0o755), os.Mkdir(other, 0o755), os.Symlink(bound, link)); err != nil {
		t.Fatal(err)
	}
	p := newFolderPage(t, link, &folderCLI{
		pins:   []binding{folderBinding(bound, "claude", "main", "/fixture/store-a"), folderBinding(other, "claude", "side", "/fixture/store-b")},
		places: map[string]string{link + " claude": "/fixture/store-a main"},
	})
	tt := ui.NewTester(p.ManagementView, 820, 650)
	p.settle(t, tt)
	same := fmt.Sprintf(p.text("projectFolderSame"), link)
	if p.Project != bound || !tt.HasText(same) {
		t.Fatal("the chosen spelling is not named", p.Project)
	}
	if err := tt.Click(p.text("chooseProject") + " · " + other); err != nil {
		t.Fatal(err)
	}
	p.settle(t, tt)
	if p.Project != other || tt.HasText(same) {
		t.Fatal("another binding is said to be the folder chosen before", p.Project)
	}
}

func TestFolderGlobalSelectionNamesItsAccount(t *testing.T) {
	const plain = "A newly started codex uses the global selection."
	for _, tc := range []struct {
		name                  string
		place, mode, isolated string
		active                bool
		want                  string
	}{
		{name: "shared", mode: "shared", active: true, want: plain},
		{name: "isolated beside another shared account", place: "side", mode: "isolated", isolated: "side", active: true, want: "A newly started codex uses the global selection (side, isolated mode)."},
		{name: "isolated, the list does not know", place: "side", mode: "unknown", active: true, want: "A newly started codex uses the global selection (side, isolated mode)."},
		{name: "isolated, the list says another", place: "side", mode: "isolated", isolated: "main", want: plain},
		{name: "isolated, the list says shared", place: "side", mode: "shared", active: true, want: plain},
		{name: "shared, the list says isolated", mode: "isolated", isolated: "side", active: true, want: plain},
		{name: "shared, the list does not know", mode: "unknown", active: true, want: plain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.live = true
			a.Accounts = []Account{{Tool: "claude", Name: "alt", Active: true, GlobalMode: "shared"}}
			for _, name := range []string{"main", "side"} {
				a.Accounts = append(a.Accounts, Account{Tool: "codex", Name: name, Active: tc.active && name == "main", GlobalMode: tc.mode, IsolatedAccount: tc.isolated})
			}
			places := []place{{Group: "codex", Kind: "user", InEffect: true, Source: "global", Account: tc.place}}
			row, _ := resolveFolderTool("codex", "/fixture/side-project", places, "available", nil)
			if got := a.folderToolText(row); got != tc.want {
				t.Fatalf("text = %q, want %q", got, tc.want)
			}
		})
	}
}

// The account list is read apart from the places, so it can name an account that
// the global selection has left.
func TestFolderNamesNoAccountFromAnOlderList(t *testing.T) {
	const plain = "A newly started codex uses the global selection."
	for _, tc := range []struct {
		name, level, mode, isolated string
		set                         func(*App)
		want                        string
	}{
		{name: "a list two hours old", mode: "shared", set: func(a *App) { a.accountObservedAt = testNow.Add(-2 * time.Hour) }, want: plain},
		{name: "a list waiting for confirmation", mode: "shared", set: func(a *App) { a.accountInventory.watchConflict = true }, want: plain},
		{name: "a list that could not be read", mode: "shared", set: func(a *App) { a.failed, a.accountInventory.status = true, "unavailable" }, want: plain},
		{name: "isolated, the list waits for confirmation", level: "isolated side", mode: "isolated", isolated: "side", set: func(a *App) { a.accountInventory.watchConflict = true }, want: plain},
		{name: "isolated", level: "isolated side", mode: "isolated", isolated: "side", want: "A newly started codex uses the global selection (side, isolated mode)."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project := "/fixture/side-project"
			cli := &folderCLI{places: map[string]string{project + " codex": tc.level}}
			p := newFolderPage(t, project, cli)
			for i := range p.Accounts {
				p.Accounts[i].GlobalMode, p.Accounts[i].IsolatedAccount = tc.mode, tc.isolated
			}
			if tc.set != nil {
				tc.set(p.App)
			}
			tt := ui.NewTester(p.ManagementView, 820, 650)
			p.settle(t, tt)
			if err := tt.Click(p.text("refreshProject")); err != nil {
				t.Fatal(err)
			}
			p.settle(t, tt)
			if !tt.HasText(tc.want) {
				t.Fatal("after a refresh", tt.Texts())
			}
			for _, request := range cli.requests {
				if strings.Contains(request, "ls account") {
					t.Fatal("the Project page read the saved logins", request)
				}
			}
		})
	}
}

func TestFolderRefreshFollowsASwitchInATerminal(t *testing.T) {
	for _, tc := range []struct{ name, before, after, first, then string }{
		{"to another isolated account", "isolated main", "isolated side", "A newly started codex uses the global selection (main, isolated mode).", "A newly started codex uses the global selection."},
		{"from isolated to shared", "isolated main", "", "A newly started codex uses the global selection (main, isolated mode).", "A newly started codex uses the global selection."},
		{"to another shared account", "", "", "A newly started codex uses the global selection.", "A newly started codex uses the global selection."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project := "/fixture/side-project"
			cli := &folderCLI{places: map[string]string{project + " codex": tc.before}}
			p := newFolderPage(t, project, cli)
			if tc.before != "" {
				for i := range p.Accounts {
					p.Accounts[i].GlobalMode, p.Accounts[i].IsolatedAccount = "isolated", "main"
				}
			}
			tt := ui.NewTester(p.ManagementView, 820, 650)
			p.settle(t, tt)
			if !tt.HasText(tc.first) {
				t.Fatal("before the switch", tt.Texts())
			}
			cli.places[project+" codex"] = tc.after
			if err := tt.Click(p.text("refreshProject")); err != nil {
				t.Fatal(err)
			}
			p.settle(t, tt)
			if !tt.HasText(tc.then) {
				t.Fatal("the list read before the switch names the account", tt.Texts())
			}
		})
	}
}

func TestFolderActionNeedsADialog(t *testing.T) {
	p := newFolderPage(t, "", &folderCLI{})
	p.ChooseFolder = nil
	tt := ui.NewTester(p.ManagementView, 560, 650)
	if _, ok := tt.AccessByRole(ui.RoleButton, p.text("projectFolderChoose")); ok {
		t.Fatal("an action without a dialog is offered")
	}
}
