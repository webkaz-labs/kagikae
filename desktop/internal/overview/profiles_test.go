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
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const profileListJSON = `{"schema_version":1,"default_profile":"main","profiles":[` +
	`{"name":"main","accounts":{"claude":"main","codex":"main","cursor":"main"},"default":true},` +
	`{"name":"side","label":"Side","accounts":{"claude":"side"},"default":false}]}`

func TestDecodeProfileList(t *testing.T) {
	list, ok := decodeProfileList([]byte(profileListJSON))
	if !ok || list.Default != "main" || len(list.Profiles) != 2 || !list.Profiles[0].Default || list.Profiles[1].Label != "Side" ||
		list.Profiles[0].Accounts["codex"] != "main" {
		t.Fatalf("valid list: %+v %v", list, ok)
	}
	for name, raw := range map[string]string{
		"version":           `{"schema_version":2,"profiles":[]}`,
		"null profiles":     `{"schema_version":1}`,
		"default mismatch":  `{"schema_version":1,"default_profile":"main","profiles":[{"name":"main","accounts":{},"default":false}]}`,
		"second default":    `{"schema_version":1,"default_profile":"main","profiles":[{"name":"main","accounts":{},"default":true},{"name":"side","accounts":{},"default":true}]}`,
		"missing default":   `{"schema_version":1,"default_profile":"main","profiles":[]}`,
		"flag-like name":    `{"schema_version":1,"profiles":[{"name":"--force","accounts":{},"default":false}]}`,
		"flag-like account": `{"schema_version":1,"profiles":[{"name":"main","accounts":{"claude":"-x"},"default":false}]}`,
		"duplicate":         `{"schema_version":1,"profiles":[{"name":"main","accounts":{},"default":false},{"name":"main","accounts":{},"default":false}]}`,
	} {
		if _, ok := decodeProfileList([]byte(raw)); ok {
			t.Errorf("%s: accepted %s", name, raw)
		}
	}
	control := strings.Replace(`{"schema_version":1,"profiles":[{"name":"side","label":"aCTRLb","accounts":{"claude":"side"},"default":false}]}`, "CTRL", "\\"+"u001b", 1)
	list, ok = decodeProfileList([]byte(control))
	if !ok || list.Profiles[0].Label != "" {
		t.Fatalf("a control character must drop the label: %+v %v", list, ok)
	}
}

// profileFake answers the Profiles page's CLI calls and records them.
type profileFake struct {
	mu    sync.Mutex
	calls []string
	// reply answers a mutation's argv; nil answers with a plain success.
	reply func(args []string) runner.ReadResult
}

func (f *profileFake) record(args []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, strings.Join(args, " "))
}

func (f *profileFake) taken() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	calls := f.calls
	f.calls = nil
	return calls
}

func (f *profileFake) answer(args []string) runner.ReadResult {
	f.mu.Lock()
	reply := f.reply
	f.mu.Unlock()
	if reply != nil {
		return reply(args)
	}
	return profileReply(args, "")
}

func (f *profileFake) set(reply func(args []string) runner.ReadResult) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reply = reply
}

// profileReply is a profile_report for args.
func profileReply(args []string, extra string) runner.ReadResult {
	dry := slices.Contains(args, "--dry-run")
	body := fmt.Sprintf(`"schema_version":1,"ok":true,"dry_run":%v,"action":%q`, dry, args[1])
	if args[1] == "default" {
		if args[2] != "--clear" {
			body += fmt.Sprintf(`,"default_profile":%q`, args[2])
		}
	} else {
		body += fmt.Sprintf(`,"profile":%q`, args[2])
	}
	return runner.ReadResult{Stdout: []byte("{" + body + extra + "}")}
}

func profilesApp(t *testing.T, fake *profileFake) (*App, chan func()) {
	t.Helper()
	a := switchApp(t, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		fake.record(req.Args)
		return fake.answer(req.Args), nil
	})
	a.Reader, _ = NewReader(a.Switcher.binary, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		fake.record(req.Args)
		return runner.ReadResult{Stdout: []byte(profileListJSON)}, nil
	})
	published := make(chan func(), 16)
	a.Publish = func(fn func()) { published <- fn }
	a.Manage = func() {}
	a.setManagementSection(managementProfiles)
	return a, published
}

// settle runs the next published result and redraws.
func settle(t *testing.T, tt *ui.Tester, published chan func()) {
	t.Helper()
	select {
	case fn := <-published:
		fn()
		tt.Frame()
	case <-time.After(3 * time.Second):
		t.Fatal("no CLI result")
	}
}

func TestProfileEditIsCheckedThenAppliedThroughTheCLI(t *testing.T) {
	fake := &profileFake{}
	fake.set(func(args []string) runner.ReadResult {
		return profileReply(args, `,"bound_directories":["/code/main-app"]`)
	})
	a, published := profilesApp(t, fake)
	tt := ui.NewTester(a.ManagementView, 820, 900)
	settle(t, tt, published)
	if got := fake.taken(); !slices.Equal(got, []string{"profile list --json"}) {
		t.Fatalf("opening Profiles ran %q", got)
	}
	for _, want := range []string{"main", "side", "Default", "claude / main", "codex / main", "cursor / main", "claude / side"} {
		if !tt.HasText(want) {
			t.Fatalf("the list omits %q: %v", want, tt.Texts())
		}
	}
	if err := tt.Click(a.text("profileEdit") + a.separator() + "main"); err != nil {
		t.Fatal(err)
	}
	if a.profileEdit == nil || a.profileEdit.create || a.profileEdit.choice["codex"] != "main" {
		t.Fatalf("Change did not open the form on main: %+v", a.profileEdit)
	}
	a.profileEdit.choice["codex"] = "side"
	a.profileEdit.choice["cursor"] = ""
	tt.Frame()
	if err := tt.Click(a.text("profileCheck")); err != nil {
		t.Fatal(err)
	}
	settle(t, tt, published)
	// Sets come before unsets, and every step is a dry run before Apply.
	if got := fake.taken(); !slices.Equal(got, []string{
		"profile set main codex side --dry-run --json",
		"profile unset main cursor --dry-run --json",
	}) {
		t.Fatalf("checking ran %q", got)
	}
	for _, want := range []string{
		"Change profile main", "codex: main → side", "cursor: main → None", "/code/main-app",
		fmt.Sprintf(a.text("profileBoundKeep"), "main", "main"),
	} {
		if !tt.HasText(want) {
			t.Fatalf("the review omits %q: %v", want, tt.Texts())
		}
	}
	if err := tt.Click(a.text("profileApply")); err != nil {
		t.Fatal(err)
	}
	if !a.mutationRunning() {
		t.Fatal("Apply must hold the app's mutation guard")
	}
	settle(t, tt, published)
	if !tt.HasText(a.text("profileApplied")) || a.profileEdit != nil {
		t.Fatalf("no applied outcome: %v", tt.Texts())
	}
	settle(t, tt, published)
	if got := fake.taken(); !slices.Equal(got, []string{
		"profile set main codex side --json",
		"profile unset main cursor --json",
		"profile list --json",
	}) {
		t.Fatalf("Apply ran %q, then a reread of the list", got)
	}
}

func TestProfileRemoveOfTheDefaultShowsWhatTheCLIFound(t *testing.T) {
	fake := &profileFake{}
	fake.set(func(args []string) runner.ReadResult {
		return profileReply(args, `,"cleared_default":true,"bound_directories":["/code/main-app"],"bound_directories_incomplete":true`)
	})
	a, published := profilesApp(t, fake)
	a.Japanese = true
	tt := ui.NewTester(a.ManagementView, 360, 1400)
	settle(t, tt, published)
	fake.taken()
	if err := tt.Click(a.text("profileDelete") + a.separator() + "main"); err != nil {
		t.Fatal(err)
	}
	settle(t, tt, published)
	if got := fake.taken(); !slices.Equal(got, []string{"profile rm main --force --dry-run --json"}) {
		t.Fatalf("checking the removal ran %q", got)
	}
	for _, want := range []string{
		"プロファイル main を削除", "/code/main-app", a.text("profileBoundRemove"),
		fmt.Sprintf(a.text("profileBoundIncomplete"), "main"),
		fmt.Sprintf(a.text("profileClearsDefault"), "main"), a.text("profileClearEffect"),
	} {
		if !tt.HasText(want) {
			t.Fatalf("the review omits %q: %v", want, tt.Texts())
		}
	}
	assertWithinWidth(t, tt, 360)
	tt.Key(0, ui.KeyEscape)
	if a.profileOperation != nil {
		t.Fatal("Escape did not close the review")
	}
	if got := fake.taken(); len(got) != 0 {
		t.Fatalf("closing the review ran %q", got)
	}
}

func TestProfileChecksAndAppliesThatFailSayWhereTheyStopped(t *testing.T) {
	fake := &profileFake{}
	a, published := profilesApp(t, fake)
	tt := ui.NewTester(a.ManagementView, 820, 900)
	settle(t, tt, published)
	fake.taken()

	fake.set(func([]string) runner.ReadResult { return runner.ReadResult{ExitCode: 7} })
	a.requestProfileDefault(profileChoice{Name: "side"})
	settle(t, tt, published)
	if !tt.HasText(a.text("profileRefusedMissing")) {
		t.Fatalf("a refused check does not say why: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, a.text("profileApply")); ok {
		t.Fatal("a refused check offers Apply")
	}
	a.dismissProfileOperation()

	// A report about another profile is not this change's result.
	fake.set(func(args []string) runner.ReadResult {
		args = slices.Clone(args)
		args[2] = "alt"
		return profileReply(args, "")
	})
	a.requestProfileRemove(profileChoice{Name: "side"})
	settle(t, tt, published)
	if !tt.HasText(a.text("profileResultUnknown")) {
		t.Fatalf("a report about another profile was accepted: %v", tt.Texts())
	}
	a.dismissProfileOperation()

	a.openProfileEditor(&a.profilesReading.list.Profiles[0])
	a.profileEdit.choice["codex"] = "side"
	a.profileEdit.choice["cursor"] = ""
	fake.set(nil)
	a.checkProfileEdit()
	settle(t, tt, published)
	fake.taken()
	fake.set(func(args []string) runner.ReadResult {
		if args[1] == "unset" {
			return runner.ReadResult{ExitCode: 10}
		}
		return profileReply(args, "")
	})
	a.applyProfileOperation()
	settle(t, tt, published)
	if want := fmt.Sprintf(a.text("profileStopped"), 1, 2) + a.text("profileRefusedUnsafe"); !tt.HasText(want) {
		t.Fatalf("a stopped Apply does not say how far it got: %v", tt.Texts())
	}
	if a.profileEdit == nil {
		t.Fatal("a stopped Apply closed the form")
	}
}

func TestProfileFormStatesWhyItCannotBeChecked(t *testing.T) {
	a, published := profilesApp(t, &profileFake{})
	tt := ui.NewTester(a.ManagementView, 820, 900)
	settle(t, tt, published)
	a.openProfileEditor(nil)
	for _, tc := range []struct {
		name    string
		choices map[string]string
		problem string
	}{
		{"", nil, "profileNameNeeded"},
		{"-x", nil, "profileNameInvalid"},
		{"main", nil, "profileNameUsed"},
		{"alt", nil, "profileAccountNeeded"},
		{"alt", map[string]string{"claude": "side"}, ""},
	} {
		a.profileEdit.name, a.profileEdit.choice = tc.name, map[string]string{}
		for tool, account := range tc.choices {
			a.profileEdit.choice[tool] = account
		}
		if got := a.profileEditProblem(a.profileEdit); got != tc.problem {
			t.Errorf("%q %v: problem %q, want %q", tc.name, tc.choices, got, tc.problem)
		}
	}
	a.openProfileEditor(&a.profilesReading.list.Profiles[1])
	if got := a.profileEditProblem(a.profileEdit); got != "profileNoChange" {
		t.Fatalf("an unchanged profile: %q", got)
	}
	a.profileEdit.choice["claude"] = ""
	if got := a.profileEditProblem(a.profileEdit); got != "profileKeepOne" {
		t.Fatalf("removing every account: %q", got)
	}
}

// assertWithinWidth fails when a named element extends past the window's sides.
func assertWithinWidth(t *testing.T, tt *ui.Tester, width int) {
	t.Helper()
	for _, node := range tt.AccessAll() {
		if node.Name == "" || node.Bounds.W <= 0 {
			continue
		}
		if node.Bounds.X < -0.5 || node.Bounds.X+node.Bounds.W > float32(width)+0.5 {
			t.Errorf("%q (%v) extends outside the %d-point window: %+v", node.Name, node.Role, width, node.Bounds)
		}
	}
}

// TestProfilesPageRenders draws the page in both languages, at 360 and 820
// points and with high contrast, and writes the images to
// $KAE_PROFILE_RENDER_DIR when it is set.
func TestProfilesPageRenders(t *testing.T) {
	dir := os.Getenv("KAE_PROFILE_RENDER_DIR")
	for _, japanese := range []bool{false, true} {
		for _, view := range []struct {
			width    int
			contrast bool
		}{{360, false}, {360, true}, {820, false}} {
			for _, stage := range []string{"demo", "list", "editor", "review"} {
				language := map[bool]string{false: "en", true: "ja"}[japanese]
				name := fmt.Sprintf("%s-%s-%d-contrast-%v", language, stage, view.width, view.contrast)
				t.Run(name, func(t *testing.T) {
					fake := &profileFake{}
					fake.set(func(args []string) runner.ReadResult {
						return profileReply(args, `,"cleared_default":true,"bound_directories":["/code/main-app","/code/side-project/very/long/directory/name/for/wrapping"]`)
					})
					var a *App
					var published chan func()
					if stage == "demo" {
						a = testApp()
						a.Manage = func() {}
						a.setManagementSection(managementProfiles)
					} else {
						a, published = profilesApp(t, fake)
					}
					a.Japanese = japanese
					tt := ui.NewTesterWith(a.ManagementView, view.width, 1100, ui.TesterOptions{Preferences: ui.Preferences{HighContrast: view.contrast}})
					tt.SetLocale(language)
					if stage != "demo" {
						settle(t, tt, published)
					}
					switch stage {
					case "editor":
						a.openProfileEditor(nil)
						a.profileEdit.name = "alt"
						a.profileEdit.choice["claude"] = "side"
					case "review":
						a.requestProfileRemove(a.profilesReading.list.Profiles[0])
						settle(t, tt, published)
					}
					tt.Frame()
					if !tt.HasText(a.text("profilesTitle")) {
						t.Fatalf("no Profiles panel: %v", tt.Texts())
					}
					assertWithinWidth(t, tt, view.width)
					if dir != "" {
						writeTestPNG(t, filepath.Clean(dir), name, tt.Image())
					}
				})
			}
		}
	}
}
