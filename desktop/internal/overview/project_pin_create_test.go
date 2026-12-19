package overview

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// pinCreateCLI answers the Project page's reads and the first binding's
// preview and apply in one fictional folder; folder answers the places.
type pinCreateCLI struct {
	mu     sync.Mutex
	folder *folderCLI
	above  bool
	// cursorRow adds the not_supported row kae reports for a profile that maps cursor.
	cursorRow bool
	// previewExit answers the preview with a failing exit; apply answers the
	// guarded apply and returns its exit, binding the folder when bound.
	previewExit int
	apply       func(directory string) (string, int, bool)
	bound       string
	// boundAs is the profile and mode the bindings list for the bound
	// folder ("side shared" when empty); boundStore is its claude store.
	boundAs, boundStore string
	// recordAs is the folder as the CLI records the one it runs in.
	recordAs func(string) string
	calls    []string
}

func (f *pinCreateCLI) read(ctx context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	args := strings.Join(request.Args, " ")
	switch {
	case request.Args[0] == "profile":
		return runner.ReadResult{Stdout: []byte(profileListJSON)}, nil
	case request.Args[0] == "pin" && slices.Contains(request.Args, "--dry-run"):
		f.calls = append(f.calls, request.Dir+" "+args)
		if f.previewExit != 0 {
			return runner.ReadResult{ExitCode: f.previewExit}, nil
		}
		mode := map[bool]string{false: "shared", true: "isolated"}[slices.Contains(request.Args, "-i")]
		preview := pinCreatePreviewJSON(f.recorded(request.Dir), mode, f.above)
		if f.cursorRow {
			preview = strings.Replace(preview, `"tools":[`, `"tools":[{"tool":"cursor","account":"main","result":"not_supported","now":{"source":"home"},"after":{"source":"home"}},`, 1)
		}
		return runner.ReadResult{Stdout: []byte(preview)}, nil
	case request.Args[0] == "pin":
		f.calls = append(f.calls, request.Dir+" "+args)
		report, exit, bind := f.apply(f.recorded(request.Dir))
		if bind {
			f.bound = f.recorded(request.Dir)
		}
		return runner.ReadResult{Stdout: []byte(report), ExitCode: exit}, nil
	case args == "ls pin --json" && f.bound != "":
		profile, mode, _ := strings.Cut(f.boundAs, " ")
		if f.boundAs == "" {
			profile, mode = "side", "shared"
		}
		stores := "{}"
		if f.boundStore != "" {
			stores = fmt.Sprintf(`{"claude":%q}`, f.boundStore)
		}
		return runner.ReadResult{Stdout: fmt.Appendf(nil, `{"schema_version":1,"bound_directories":[{"directory":%q,"profile":%q,"mode":%q,"accounts":{"claude":"side"},"stores":%s}]}`,
			f.bound, profile, mode, stores)}, nil
	}
	return f.folder.read(ctx, request)
}

func (f *pinCreateCLI) recorded(directory string) string {
	if f.recordAs != nil {
		return f.recordAs(directory)
	}
	return directory
}

func (f *pinCreateCLI) taken() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	calls := f.calls
	f.calls = nil
	return calls
}

func pinCreateAppliedReport(directory string) (string, int, bool) {
	return pinCreateAppliedIn("shared")(directory)
}

func pinCreateAppliedIn(mode string) func(string) (string, int, bool) {
	return func(directory string) (string, int, bool) {
		return fmt.Sprintf(`{"schema_version":1,"ok":true,"outcome":"applied","directory":%q,"profile":"side","mode":%q,`+
			`"binding":{"profile":"side","mode":%q,"accounts":{"claude":"side"}},"git_exclude":"recorded"}`, directory, mode, mode), 0, true
	}
}

func pinCreateFailedReport(outcome, code string, exit int) func(string) (string, int, bool) {
	return func(directory string) (string, int, bool) {
		return fmt.Sprintf(`{"schema_version":1,"ok":false,"outcome":%q,"directory":%q,"profile":"side","mode":"shared","error_code":%q,"message":"stopped"}`,
			outcome, directory, code), exit, false
	}
}

// newPinCreatePage is a connected Project page on a folder with no binding.
func newPinCreatePage(t *testing.T, cli *pinCreateCLI) (*folderPage, string) {
	t.Helper()
	project := filepath.Join(t.TempDir(), "side-project")
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if cli.folder == nil {
		cli.folder = &folderCLI{}
	}
	if cli.apply == nil {
		cli.apply = pinCreateAppliedReport
	}
	a := switchApp(t, cli.read)
	a.Reader.run = cli.read
	for i := range a.Accounts {
		a.Accounts[i].GlobalMode = "shared"
		a.Accounts[i].Active = a.Accounts[i].Name == "main"
	}
	p := &folderPage{App: a, cli: cli.folder, updates: make(chan func(), 8)}
	a.Publish = func(fn func()) { p.updates <- fn }
	a.Project = project
	a.setManagementSection(managementProject)
	t.Cleanup(a.Close)
	return p, project
}

// openPinCreateReview reads the folder, opens the form, reads the profiles,
// chooses side and checks it.
func openPinCreateReview(t *testing.T, p *folderPage, tt *ui.Tester) {
	t.Helper()
	p.settle(t, tt)
	if err := tt.Click(p.text("pinCreateOffer")); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Frame()
	p.settle(t, tt)
	p.choosePinCreateProfile("side")
	tt.Frame()
	if err := tt.Click(p.text("pinCreateCheck")); err != nil {
		t.Fatal(err, tt.Texts())
	}
	p.settle(t, tt)
}

func TestPinCreateChecksThenBindsWithTheReviewedDigest(t *testing.T) {
	cli := &pinCreateCLI{}
	p, project := newPinCreatePage(t, cli)
	p.home = "/fixture"
	tt := ui.NewTester(p.ManagementView, 820, 1400)
	openPinCreateReview(t, p, tt)
	if got := cli.taken(); !slices.Equal(got, []string{project + " pin --dry-run --json -s side"}) {
		t.Fatalf("preview argv: %q", got)
	}
	details := fmt.Sprintf(p.text("pinCreateWritesDetails"), 5)
	for _, text := range []string{
		fmt.Sprintf(p.text("pinCreateTarget"), project, "side", p.text("bindingMode:shared")),
		"claude: account side", "/fixture/repo/.git/info/exclude",
		p.text("pinCreateSessions"), p.text("pinCreateTrust"), p.text("pinCreateNoAbove"), details,
	} {
		if !tt.HasText(text) {
			t.Fatalf("the review lacks %q: %q", text, tt.Texts())
		}
	}
	// The summary line does not repeat the folder the form shows above it,
	// and the Git exclusion file under the home is shown from it; their
	// tooltips, and the exclusion's name, keep the absolute paths.
	full := fmt.Sprintf(p.text("pinCreateTarget"), project, "side", p.text("bindingMode:shared"))
	if line, ok := tt.Access(fmt.Sprintf(p.text("pinCreateTargetShort"), "side", p.text("bindingMode:shared"))); !ok || line.Description != full {
		t.Fatalf("summary line %+v, want the tooltip %q", line, full)
	}
	gitShown := fmt.Sprintf(p.text("pinCreateGitWill"), "~/repo/.git/info/exclude")
	_, gitFull := p.pinCreateGitLine("/fixture/repo/.git/info/exclude")
	assertShownAndSpokenOnce(t, tt, gitShown, gitFull, "/fixture/repo/.git/info/exclude")
	// The chosen folder is the one kae records, so no line names another spelling.
	if recordedShown, recordedFull := p.pinCreateRecordedLine(p.Project, p.Project); tt.HasText(recordedShown) || hasAccessName(tt, recordedFull) {
		t.Fatalf("a recorded-path line for the same spelling: %q", tt.Texts())
	}
	// The review leads with what changes; the paths kae writes open on demand.
	if tt.HasText(p.text("pinCreateWrite:record")) {
		t.Fatal("the paths kae writes are open before they are asked for")
	}
	if err := tt.Click(details); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, text := range []string{
		// A path under the home is shown from it, one in the folder from the
		// folder; the accessible names keep the absolute paths.
		"~/data/isolation/1f2e/dir", ".config/mise/conf.d/kagikae.toml",
		p.text("pinCreateWrite:record") + p.separator() + "/fixture/data/isolation/1f2e/dir",
		p.text("pinCreateWrite:fragment") + p.separator() + project + "/.config/mise/conf.d/kagikae.toml",
	} {
		if !tt.HasText(text) {
			t.Fatalf("the open details lack %q: %q", text, tt.Texts())
		}
	}
	if path, ok := tt.Access("~/data/isolation/1f2e/dir"); !ok || path.Description != "/fixture/data/isolation/1f2e/dir" {
		t.Fatalf("the shortened path's tooltip: %+v", path)
	}
	if err := tt.Click(p.text("pinCreateApply")); err != nil {
		t.Fatal(err)
	}
	if !p.mutationRunning() || !tt.HasText(p.text("pinCreateApplying")) {
		t.Fatal("Apply did not hold the operation guard")
	}
	p.settle(t, tt)
	if got := cli.taken(); !slices.Equal(got, []string{project + " pin --json --expect-plan " + pinCreateDigest + " -s side"}) {
		t.Fatalf("apply argv: %q", got)
	}
	if p.pinCreate.readback != "" || !tt.HasText(p.text("pinCreateAppliedReading")) {
		t.Fatal("Bound shown before the bindings were read again", tt.Texts())
	}
	p.settle(t, tt)
	if p.pinCreate.readback != pinCreateReadBound || tt.HasText(p.text("pinCreateAppliedReading")) ||
		!tt.HasText(p.text("pinCreateGitRecorded")) || p.management.exactBinding(project) == nil {
		t.Fatal("the reread binding was not shown as bound", tt.Texts())
	}
	if err := tt.Click(p.text("pinCreateClose")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if p.pinCreate != nil || tt.HasText(p.text("pinCreateOffer")) {
		t.Fatal("a bound folder still offers a binding")
	}
}

func TestPinCreateOutcomesThatBindNothing(t *testing.T) {
	for _, tc := range []struct {
		name     string
		apply    func(string) (string, int, bool)
		reread   bool
		texts    []string
		backForm bool
		boundAs  string
		// noRecheck: the folder has a binding now, so no new one is offered.
		noRecheck bool
	}{
		{name: "refused", apply: pinCreateFailedReport("refused", "unsafe_refused", 10), reread: true, texts: []string{"pinCreateRefusedChanged"}, backForm: true},
		{name: "not bound", apply: pinCreateFailedReport("not_bound", "permission", 9), reread: true, texts: []string{"pinCreateNotBoundHeadline", "pinCreateRecheck"}},
		{name: "unknown", apply: func(string) (string, int, bool) { return "kae: lost", 1, false }, reread: true, texts: []string{"pinCreateUnknownAbsent", "pinCreateRecheck"}},
		{name: "applied, another binding read back", apply: pinCreateAppliedReport, boundAs: "main shared", reread: true, texts: []string{"pinCreateAppliedMissing"}, noRecheck: true},
		{name: "applied, another mode read back", apply: pinCreateAppliedReport, boundAs: "side isolated", reread: true, texts: []string{"pinCreateAppliedMissing"}, noRecheck: true},
		{name: "unknown, another binding read back", apply: func(d string) (string, int, bool) { return "kae: lost", 1, true }, boundAs: "main shared", reread: true, texts: []string{"pinCreateUnknownDiffers"}, noRecheck: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := &pinCreateCLI{apply: tc.apply, boundAs: tc.boundAs}
			p, _ := newPinCreatePage(t, cli)
			tt := ui.NewTester(p.ManagementView, 820, 1400)
			openPinCreateReview(t, p, tt)
			if err := tt.Click(p.text("pinCreateApply")); err != nil {
				t.Fatal(err)
			}
			p.settle(t, tt)
			if tc.reread {
				p.settle(t, tt)
			}
			for _, key := range tc.texts {
				if !tt.HasText(p.text(key)) {
					t.Fatalf("missing %q: %q", p.text(key), tt.Texts())
				}
			}
			if p.pinCreate.readback == pinCreateReadBound || p.pinCreate.plan != nil || p.canApplyPinCreate() {
				t.Fatal("an outcome that bound nothing kept a plan or said Bound")
			}
			if tc.noRecheck {
				if tt.HasText(p.text("pinCreateRecheck")) {
					t.Fatal("a folder with another binding offers a new check")
				}
				return
			}
			if tc.backForm {
				if p.pinCreate == nil || p.pinCreate.profile != "side" || p.pinCreate.outcome != nil || !p.canCheckPinCreate() {
					t.Fatal("a refusal did not return to the form ready for a new check")
				}
				return
			}
			if err := tt.Click(p.text("pinCreateRecheck")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !p.canCheckPinCreate() || p.pinCreate.profile != "side" {
				t.Fatal("Check again did not reopen the form with its choices")
			}
		})
	}
}

func TestPinCreatePlanIsDiscardedWhenItsInputsChange(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(p *folderPage, cli *pinCreateCLI, tt *ui.Tester)
	}{
		{"mode", func(p *folderPage, _ *pinCreateCLI, _ *ui.Tester) { p.choosePinCreateMode("isolated") }},
		{"profile", func(p *folderPage, _ *pinCreateCLI, _ *ui.Tester) { p.choosePinCreateProfile("main") }},
		{"profiles read again", func(p *folderPage, cli *pinCreateCLI, tt *ui.Tester) { p.readProfiles(); p.settle(t, tt) }},
		{"bindings read again", func(p *folderPage, cli *pinCreateCLI, tt *ui.Tester) { p.readManagement(); p.settle(t, tt) }},
		{"automatic reading with other bindings", func(p *folderPage, cli *pinCreateCLI, tt *ui.Tester) {
			cli.mu.Lock()
			cli.bound = "/fixture/elsewhere"
			cli.mu.Unlock()
			p.startManagementRead(p.managementScope(), true)
			p.settle(t, tt)
		}},
		{"folder", func(p *folderPage, _ *pinCreateCLI, _ *ui.Tester) { p.chooseProject(filepath.Dir(p.Project)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := &pinCreateCLI{}
			p, _ := newPinCreatePage(t, cli)
			tt := ui.NewTester(p.ManagementView, 820, 1400)
			openPinCreateReview(t, p, tt)
			if !p.canApplyPinCreate() {
				t.Fatal("no plan to discard")
			}
			tc.change(p, cli, tt)
			tt.Frame()
			if p.canApplyPinCreate() || p.applyPinCreate() || p.pinCreate != nil && p.pinCreate.plan != nil {
				t.Fatal("a stale plan can still be applied")
			}
		})
	}
	// A new check closes the paths kae writes that the last plan had open.
	p, _ := newPinCreatePage(t, &pinCreateCLI{})
	tt := ui.NewTester(p.ManagementView, 820, 1400)
	openPinCreateReview(t, p, tt)
	p.pinCreate.writesOpen = true
	p.checkPinCreate()
	p.settle(t, tt)
	if p.pinCreate.plan == nil || p.pinCreate.writesOpen || tt.HasText(p.text("pinCreateWrite:record")) {
		t.Fatal("the paths kae writes stayed open after a new check")
	}
}

func TestPinCreateNamesAnOlderCLI(t *testing.T) {
	p, _ := newPinCreatePage(t, &pinCreateCLI{previewExit: 64})
	tt := ui.NewTester(p.ManagementView, 820, 1400)
	openPinCreateReview(t, p, tt)
	if !tt.HasText(p.text("pinCreateNeedsNewerCLI")) || p.canApplyPinCreate() {
		t.Fatal("an older CLI was not named as needing an update", tt.Texts())
	}
}

func TestPinCreateUnderABindingAbove(t *testing.T) {
	p, _ := newPinCreatePage(t, &pinCreateCLI{above: true})
	tt := ui.NewTester(p.ManagementView, 820, 1400)
	openPinCreateReview(t, p, tt)
	for _, text := range []string{
		fmt.Sprintf(p.text("pinCreateToolKept"), "codex", "code", "main"),
		fmt.Sprintf(p.text("pinCreateCompanionKept"), "GH_TOKEN", "/fixture/code"),
		fmt.Sprintf(p.text("pinCreateToolReplace"), "claude", "code", "main", "side"),
	} {
		if !tt.HasText(text) {
			t.Fatalf("missing %q: %q", text, tt.Texts())
		}
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "/fixture/code") {
		t.Fatal("the binding above is not named")
	}
}

// TestPinCreateReviewHidesCursor: a profile that maps cursor makes kae report a not_supported row; the review
// must not show it.
func TestPinCreateReviewHidesCursor(t *testing.T) {
	cli := &pinCreateCLI{cursorRow: true}
	p, _ := newPinCreatePage(t, cli)
	tt := ui.NewTesterWith(p.ManagementView, 820, 1800, ui.TesterOptions{})
	openPinCreateReview(t, p, tt)
	tt.Frame()
	if !tt.HasText("claude") {
		t.Fatalf("the review did not reach the tool rows: %v", tt.Texts())
	}
	if tt.HasText("cursor") {
		t.Fatalf("the review shows cursor: %v", tt.Texts())
	}
}

// TestPinCreateRenders draws the choice, the review closed and with its
// paths open, the review under a
// binding above, a refusal, an unknown outcome and the bound folder in both
// languages at 360 points, with and without high contrast, and at 820, and
// writes the images to $KAE_PIN_CREATE_RENDER_DIR when it is set.
func TestPinCreateRenders(t *testing.T) {
	dir := os.Getenv("KAE_PIN_CREATE_RENDER_DIR")
	for _, japanese := range []bool{false, true} {
		for _, view := range []struct {
			width    int
			contrast bool
		}{{360, false}, {360, true}, {820, false}} {
			for _, stage := range []string{"choose", "review", "details", "above", "refused", "unknown", "bound"} {
				language := map[bool]string{false: "en", true: "ja"}[japanese]
				name := fmt.Sprintf("%s-%s-%d-contrast-%v", language, stage, view.width, view.contrast)
				t.Run(name, func(t *testing.T) {
					cli := &pinCreateCLI{above: stage == "above"}
					switch stage {
					case "refused":
						cli.apply = pinCreateFailedReport("refused", "unsafe_refused", 10)
					case "unknown":
						cli.apply = func(string) (string, int, bool) { return "kae: lost", 1, false }
					}
					p, _ := newPinCreatePage(t, cli)
					p.Japanese = japanese
					p.home = "/fixture"
					tt := ui.NewTesterWith(p.ManagementView, view.width, 1800, ui.TesterOptions{Preferences: ui.Preferences{HighContrast: view.contrast}})
					tt.SetLocale(language)
					if stage == "choose" {
						p.settle(t, tt)
						p.openPinCreate()
						tt.Frame()
						p.settle(t, tt)
						p.choosePinCreateProfile("side")
					} else {
						openPinCreateReview(t, p, tt)
					}
					switch stage {
					case "refused", "unknown", "bound":
						p.applyPinCreate()
						p.settle(t, tt)
						p.settle(t, tt)
					case "details":
						p.pinCreate.writesOpen = true
					}
					tt.Frame()
					assertWithinWidth(t, tt, view.width)
					if dir != "" {
						writeTestPNG(t, filepath.Clean(dir), name, tt.Image())
					}
				})
			}
		}
	}
}

func TestPinCreateWaitsForOtherChanges(t *testing.T) {
	for _, tc := range []struct {
		name string
		busy func(a *App)
	}{
		{"switch apply", func(a *App) { a.switchApplying = true }},
		{"rebind apply", func(a *App) { a.pinOperation = &projectPinOperation{running: true} }},
		{"profile apply", func(a *App) { a.profileOperation = &profileOperation{state: profileApplying} }},
		{"collection busy", func(a *App) { a.collectionBusy = true }},
		{"bindings being read", func(a *App) { a.managementLoading = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := &pinCreateCLI{}
			p, _ := newPinCreatePage(t, cli)
			tt := ui.NewTester(p.ManagementView, 820, 1400)
			openPinCreateReview(t, p, tt)
			cli.taken()
			tc.busy(p.App)
			if p.canApplyPinCreate() || p.applyPinCreate() || len(cli.taken()) != 0 {
				t.Fatal("a first binding was applied while another change ran")
			}
		})
	}
}

func TestPinCreateAppliesTheIsolatedMode(t *testing.T) {
	cli := &pinCreateCLI{apply: pinCreateAppliedIn("isolated"), boundAs: "side isolated"}
	p, project := newPinCreatePage(t, cli)
	tt := ui.NewTester(p.ManagementView, 820, 1400)
	p.settle(t, tt)
	p.openPinCreate()
	tt.Frame()
	p.settle(t, tt)
	p.choosePinCreateProfile("side")
	p.choosePinCreateMode("isolated")
	p.checkPinCreate()
	p.settle(t, tt)
	p.applyPinCreate()
	p.settle(t, tt)
	p.settle(t, tt)
	if got := cli.taken(); !slices.Equal(got, []string{project + " pin --dry-run --json -i side", project + " pin --json --expect-plan " + pinCreateDigest + " -i side"}) {
		t.Fatalf("isolated argv: %q", got)
	}
	if p.pinCreate.readback != pinCreateReadBound {
		t.Fatal("the isolated binding was not read back as bound")
	}
}

func TestPinCreateUnderAnotherSpellingOfTheFolder(t *testing.T) {
	cli := &pinCreateCLI{boundStore: "/fixture/store-side"}
	p, project := newPinCreatePage(t, cli)
	link := filepath.Join(filepath.Dir(project), "alias")
	if err := os.Symlink(project, link); err != nil {
		t.Fatal(err)
	}
	cli.recordAs = func(directory string) string {
		if directory == link {
			return project
		}
		return directory
	}
	cli.folder.places = map[string]string{link + " claude": "/fixture/store-side side"}
	p.chooseProject(link)
	p.home = filepath.Dir(project)
	tt := ui.NewTester(p.ManagementView, 820, 1400)
	openPinCreateReview(t, p, tt)
	// The line shows both paths from the home; its name and tooltip keep the
	// absolute paths.
	shown := fmt.Sprintf(p.text("pinCreateRecordedPath"), filepath.Join("~", "alias"), filepath.Join("~", "side-project"))
	assertShownAndSpokenOnce(t, tt, shown, fmt.Sprintf(p.text("pinCreateRecordedPath"), link, project), project)
	p.applyPinCreate()
	p.settle(t, tt)
	p.settle(t, tt)
	if p.Project != project || p.pinCreate.readback != pinCreateReadBound || p.management.exactBinding(project) == nil {
		t.Fatalf("the folder chosen as %s was not shown bound under %s: %s %q", link, project, p.Project, p.pinCreate.readback)
	}
}

// assertShownAndSpokenOnce checks a line that shows shown while assistive
// technology reads full, with tooltip, from one element alone.
func assertShownAndSpokenOnce(t *testing.T, tt *ui.Tester, shown, full, tooltip string) {
	t.Helper()
	if !tt.HasText(shown) {
		t.Fatalf("%q is not shown: %q", shown, tt.Texts())
	}
	spoken := 0
	for _, info := range tt.AccessAll() {
		switch info.Name {
		case full:
			spoken++
			if info.Description != tooltip {
				t.Fatalf("%q has the tooltip %q, want %q", full, info.Description, tooltip)
			}
		case shown:
			t.Fatalf("%q is read besides %q", shown, full)
		}
	}
	if spoken != 1 {
		t.Fatalf("%q is read %d times", full, spoken)
	}
}

func hasAccessName(tt *ui.Tester, name string) bool {
	return slices.ContainsFunc(tt.AccessAll(), func(info ui.AccessInfo) bool { return info.Name == name })
}

// TestProjectWritesPauseCollection checks that both guarded project writes,
// the rebind and the first binding, pause collection while they run.
func TestProjectWritesPauseCollection(t *testing.T) {
	for _, tc := range []struct {
		name  string
		start func(t *testing.T) (a *App, apply func() bool, finish func())
	}{
		{"rebind", func(t *testing.T) (*App, func() bool, func()) {
			digest := strings.Repeat("a", 64)
			a, updates := setupPinPreviewApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(strings.Replace(pinPreviewFixture, `"ok":true`, `"ok":true,"review_digest":"`+digest+`"`, 1))}, nil
			})
			a.Switcher, _ = NewSwitcher("/fixture/bin/kae", func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{ExitCode: 1}, nil
			})
			a.selectPinAccount("claude / side")
			a.readPinPreview()
			receiveUpdate(t, updates)()
			return a, a.applyProjectPin, func() { receiveUpdate(t, updates)() }
		}},
		{"first binding", func(t *testing.T) (*App, func() bool, func()) {
			p, _ := newPinCreatePage(t, &pinCreateCLI{})
			tt := ui.NewTester(p.ManagementView, 820, 1400)
			openPinCreateReview(t, p, tt)
			return p.App, p.applyPinCreate, func() { receiveUpdate(t, p.updates)() }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, apply, finish := tc.start(t)
			a.Collector = &Collector{localOnly: true}
			a.collectionState = "stopped"
			if !apply() || a.collectionState != "switchPaused" {
				t.Fatalf("the write ran with collection %q", a.collectionState)
			}
			finish()
			if a.collectionState != "stopped" {
				t.Fatalf("collection did not return to its state: %q", a.collectionState)
			}
		})
	}
}

func TestHomeShortPath(t *testing.T) {
	for _, tc := range []struct{ path, home, want string }{
		{"/fixture/home/.local/share/kagikae/dir", "/fixture/home", "~/.local/share/kagikae/dir"},
		{"/fixture/home/.local/share/kagikae/dir", "/fixture/home/", "~/.local/share/kagikae/dir"},
		{"/fixture/homework/dir", "/fixture/home", "/fixture/homework/dir"},
		{"/fixture/home", "/fixture/home", "~"},
		{"/fixture/data/dir", "", "/fixture/data/dir"},
	} {
		if got := homeShortPath(tc.path, tc.home); got != tc.want {
			t.Errorf("homeShortPath(%q, %q) = %q, want %q", tc.path, tc.home, got, tc.want)
		}
	}
}
