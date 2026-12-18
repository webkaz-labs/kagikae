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
	// previewExit answers the preview with a failing exit; apply answers the
	// guarded apply and returns its exit, binding the folder when bound.
	previewExit int
	apply       func(directory string) (string, int, bool)
	bound       string
	calls       []string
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
		return runner.ReadResult{Stdout: []byte(pinCreatePreviewJSON(request.Dir, mode, f.above))}, nil
	case request.Args[0] == "pin":
		f.calls = append(f.calls, request.Dir+" "+args)
		report, exit, bind := f.apply(request.Dir)
		if bind {
			f.bound = request.Dir
		}
		return runner.ReadResult{Stdout: []byte(report), ExitCode: exit}, nil
	case args == "ls pin --json" && f.bound != "":
		return runner.ReadResult{Stdout: fmt.Appendf(nil, `{"schema_version":1,"bound_directories":[{"directory":%q,"profile":"side","mode":"shared","accounts":{"claude":"side"},"stores":{}}]}`, f.bound)}, nil
	}
	return f.folder.read(ctx, request)
}

func (f *pinCreateCLI) taken() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	calls := f.calls
	f.calls = nil
	return calls
}

func pinCreateAppliedReport(directory string) (string, int, bool) {
	return fmt.Sprintf(`{"schema_version":1,"ok":true,"outcome":"applied","directory":%q,"profile":"side","mode":"shared",`+
		`"binding":{"profile":"side","mode":"shared","accounts":{"claude":"side"}},"git_exclude":"recorded"}`, directory), 0, true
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
	tt := ui.NewTester(p.ManagementView, 820, 1400)
	openPinCreateReview(t, p, tt)
	if got := cli.taken(); !slices.Equal(got, []string{project + " pin --dry-run --json -s side"}) {
		t.Fatalf("preview argv: %q", got)
	}
	for _, text := range []string{
		fmt.Sprintf(p.text("pinCreateTarget"), project, "side", p.text("bindingMode:shared")),
		"claude: account side", project + "/.config/mise/conf.d/kagikae.toml", "/fixture/repo/.git/info/exclude",
		p.text("pinCreateSessions"), p.text("pinCreateTrust"), p.text("pinCreateNoAbove"),
	} {
		if !tt.HasText(text) {
			t.Fatalf("the review lacks %q: %q", text, tt.Texts())
		}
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
	if tt.HasText(p.text("pinCreateOffer")) {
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
	}{
		{name: "refused", apply: pinCreateFailedReport("refused", "unsafe_refused", 10), reread: true, texts: []string{"pinCreateRefusedChanged"}, backForm: true},
		{name: "not bound", apply: pinCreateFailedReport("not_bound", "permission", 9), reread: true, texts: []string{"pinCreateNotBound", "pinCreateRecheck"}},
		{name: "unknown", apply: func(string) (string, int, bool) { return "kae: lost", 1, false }, reread: true, texts: []string{"pinCreateUnknownAbsent", "pinCreateRecheck"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := &pinCreateCLI{apply: tc.apply}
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
		change func(p *folderPage, tt *ui.Tester)
	}{
		{"mode", func(p *folderPage, _ *ui.Tester) { p.choosePinCreateMode("isolated") }},
		{"profile", func(p *folderPage, _ *ui.Tester) { p.choosePinCreateProfile("main") }},
		{"profiles read again", func(p *folderPage, tt *ui.Tester) { p.readProfiles(); p.settle(t, tt) }},
		{"bindings read again", func(p *folderPage, tt *ui.Tester) { p.readManagement(); p.settle(t, tt) }},
		{"folder", func(p *folderPage, _ *ui.Tester) { p.chooseProject(filepath.Dir(p.Project)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := newPinCreatePage(t, &pinCreateCLI{})
			tt := ui.NewTester(p.ManagementView, 820, 1400)
			openPinCreateReview(t, p, tt)
			if !p.canApplyPinCreate() {
				t.Fatal("no plan to discard")
			}
			tc.change(p, tt)
			tt.Frame()
			if p.canApplyPinCreate() || p.applyPinCreate() || p.pinCreate != nil && p.pinCreate.plan != nil {
				t.Fatal("a stale plan can still be applied")
			}
		})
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
		fmt.Sprintf(p.text("pinCreateNowAfter"), "main, binding of /fixture/code", "side, bound here"),
	} {
		if !tt.HasText(text) {
			t.Fatalf("missing %q: %q", text, tt.Texts())
		}
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "/fixture/code") {
		t.Fatal("the binding above is not named")
	}
}

// TestPinCreateRenders draws the choice, the review, the review under a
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
			for _, stage := range []string{"choose", "review", "above", "refused", "unknown", "bound"} {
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
