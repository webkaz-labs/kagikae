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
	`{"name":"main","accounts":{"claude":"main","codex":"main","opencode":"main","cursor":"main"},"default":true},` +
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
		"flag-like tool":    `{"schema_version":1,"profiles":[{"name":"main","accounts":{"-x":"main"},"default":false}]}`,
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
	// reply answers a profile change's argv; nil answers with a plain success.
	reply func(args []string) runner.ReadResult
	// list answers kae profile list --json; "" answers with profileListJSON.
	list     string
	listExit int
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

func (f *profileFake) listing() runner.ReadResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listExit != 0 {
		return runner.ReadResult{ExitCode: f.listExit}
	}
	if f.list != "" {
		return runner.ReadResult{Stdout: []byte(f.list)}
	}
	return runner.ReadResult{Stdout: []byte(profileListJSON)}
}

func (f *profileFake) set(reply func(args []string) runner.ReadResult) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reply = reply
}

func (f *profileFake) setList(list string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list = list
}

// profileReply is a profile_report for args, with extra fields appended.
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

// replyWith answers every change with extra fields.
func replyWith(extra string) func([]string) runner.ReadResult {
	return func(args []string) runner.ReadResult { return profileReply(args, extra) }
}

func profilesApp(t *testing.T, fake *profileFake) (*App, chan func()) {
	t.Helper()
	a := switchApp(t, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		fake.record(req.Args)
		return fake.answer(req.Args), nil
	})
	a.Reader, _ = NewReader(a.Switcher.binary, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		fake.record(req.Args)
		return fake.listing(), nil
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

const listCall = "profile list --json"

func TestProfileChangesAreCheckedThenAppliedThroughTheCLI(t *testing.T) {
	bound := `,"bound_directories":[{"directory":"/code/main-app","mode":"isolated"}]`
	for _, tc := range []struct {
		name   string
		start  func(a *App)
		steps  []string
		texts  []string
		button string
	}{
		{
			name: "change",
			start: func(a *App) {
				a.openProfileEditor(&a.profilesReading.list.Profiles[0])
				a.profileEdit.choice["codex"] = "side"
				a.profileEdit.choice["opencode"] = ""
				a.checkProfileEdit()
			},
			// Sets come before unsets.
			steps: []string{"profile set main codex side", "profile unset main opencode"},
			texts: []string{
				"Change profile main", "codex: main → side", "opencode: main → None", "/code/main-app", "kae pin -i main",
				fmt.Sprintf(messages["profileBoundKeep"][0], "main"),
			},
			button: "Apply changes",
		},
		{
			name: "create",
			start: func(a *App) {
				a.openProfileEditor(nil)
				a.profileEdit.name = "alt"
				a.profileEdit.choice["claude"] = "side"
				a.checkProfileEdit()
			},
			steps:  []string{"profile set alt claude side"},
			texts:  []string{"Create profile alt", "claude: None → side"},
			button: "Create",
		},
		{
			name:   "make default",
			start:  func(a *App) { a.requestProfileDefault(a.profilesReading.list.Profiles[1]) },
			steps:  []string{"profile default side"},
			texts:  []string{"Make side the default profile", fmt.Sprintf(messages["profileDefaultEffect"][0], "side")},
			button: "Make default",
		},
		{
			name:   "clear default",
			start:  func(a *App) { a.requestProfileDefault(a.profilesReading.list.Profiles[0]) },
			steps:  []string{"profile default --clear"},
			texts:  []string{"Clear the default profile (main)", messages["profileClearEffect"][0]},
			button: "Clear default",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &profileFake{}
			fake.set(replyWith(bound))
			a, published := profilesApp(t, fake)
			tt := ui.NewTester(a.ManagementView, 820, 900)
			settle(t, tt, published)
			if got := fake.taken(); !slices.Equal(got, []string{listCall}) {
				t.Fatalf("opening Profiles ran %q", got)
			}
			tc.start(a)
			settle(t, tt, published)
			dry := []string{listCall}
			for _, step := range tc.steps {
				dry = append(dry, step+" --dry-run --json")
			}
			if got := fake.taken(); !slices.Equal(got, dry) {
				t.Fatalf("checking ran %q, want %q", got, dry)
			}
			for _, want := range tc.texts {
				if !tt.HasText(want) {
					t.Fatalf("the review omits %q: %v", want, tt.Texts())
				}
			}
			if err := tt.Click(tc.button); err != nil {
				t.Fatal(err)
			}
			if !a.mutationRunning() {
				t.Fatal("Apply must hold the app's mutation guard")
			}
			settle(t, tt, published)
			if !tt.HasText(a.text("profileApplied")) || !tt.HasText(tc.texts[0]) || a.profileEdit != nil {
				t.Fatalf("no applied outcome under the reviewed title: %v", tt.Texts())
			}
			settle(t, tt, published)
			// Apply checks again, writes, then rereads the list.
			want := append(slices.Clone(dry), tc.steps[0]+" --json")
			for _, step := range tc.steps[1:] {
				want = append(want, step+" --json")
			}
			want = append(want, listCall)
			if got := fake.taken(); !slices.Equal(got, want) {
				t.Fatalf("Apply ran %q, want %q", got, want)
			}
		})
	}
}

func TestProfileListActionsOpenTheirReview(t *testing.T) {
	fake := &profileFake{}
	a, published := profilesApp(t, fake)
	tt := ui.NewTester(a.ManagementView, 820, 900)
	settle(t, tt, published)
	for _, want := range []string{"main", "side", "Default", "claude / main", "codex / main", "opencode / main", "claude / side"} {
		if !tt.HasText(want) {
			t.Fatalf("the list omits %q: %v", want, tt.Texts())
		}
	}
	// The report also maps cursor on main; the app never shows it.
	if tt.HasText("cursor") {
		t.Fatalf("the list shows cursor: %v", tt.Texts())
	}
	if err := tt.Click(a.text("profileEdit") + a.separator() + "main"); err != nil {
		t.Fatal(err)
	}
	if a.profileEdit == nil || a.profileEdit.create || a.profileEdit.choice["codex"] != "main" {
		t.Fatalf("Change did not open the form on main: %+v", a.profileEdit)
	}
	a.profileEdit.choice["codex"] = "side"
	tt.Frame()
	if err := tt.Click(a.text("profileCheck")); err != nil {
		t.Fatal(err)
	}
	if a.profileOperation == nil || a.profileOperation.state != profileChecking {
		t.Fatal("Review change did not check the change")
	}
}

func TestProfileRemoveOfTheDefaultShowsWhatTheCLIFound(t *testing.T) {
	fake := &profileFake{}
	fake.set(replyWith(`,"cleared_default":true,"removed_profile":true,"removed_companions":["git"],` +
		`"bound_directories":[{"directory":"/code/main-app","mode":"isolated"}],"bound_directories_incomplete":true`))
	a, published := profilesApp(t, fake)
	a.Japanese = true
	tt := ui.NewTester(a.ManagementView, 360, 1400)
	settle(t, tt, published)
	fake.taken()
	if err := tt.Click(a.text("profileDelete") + a.separator() + "main"); err != nil {
		t.Fatal(err)
	}
	settle(t, tt, published)
	if got := fake.taken(); !slices.Equal(got, []string{listCall, "profile rm main --force --dry-run --json"}) {
		t.Fatalf("checking the removal ran %q", got)
	}
	for _, want := range []string{
		"プロファイル main を削除", "/code/main-app", "kae pin -i <profile>", a.text("profileBoundRemove"),
		fmt.Sprintf(a.text("profileCompanionsRemoved"), "main", "git"),
		fmt.Sprintf(a.text("profileBoundIncomplete"), "main"),
		fmt.Sprintf(a.text("profileClearsDefault"), "main"), a.text("profileClearEffect"),
	} {
		if !tt.HasText(want) {
			t.Fatalf("the review omits %q: %v", want, tt.Texts())
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "削除"); !ok {
		t.Fatal("the removal's Apply is not named Delete")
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

// TestProfileEditThatEmptiesTheProfileSaysItIsRemoved: an unset that the CLI
// reports as removing the profile is reviewed as a removal.
func TestProfileEditThatEmptiesTheProfileSaysItIsRemoved(t *testing.T) {
	fake := &profileFake{}
	fake.set(replyWith(`,"removed_profile":true,"cleared_default":true,"bound_directories":[{"directory":"/code/main-app","mode":"shared"}]`))
	a, published := profilesApp(t, fake)
	tt := ui.NewTester(a.ManagementView, 820, 1200)
	settle(t, tt, published)
	a.openProfileEditor(&a.profilesReading.list.Profiles[0])
	a.profileEdit.choice["codex"] = ""
	a.checkProfileEdit()
	settle(t, tt, published)
	for _, want := range []string{
		fmt.Sprintf(a.text("profileRemovesProfile"), "main"), a.text("profileBoundRemove"), "kae pin <profile>",
		fmt.Sprintf(a.text("profileClearsDefault"), "main"),
	} {
		if !tt.HasText(want) {
			t.Fatalf("the review omits %q: %v", want, tt.Texts())
		}
	}
}

// TestProfileApplyChecksAgainLikeSwitchApply: Apply dry-runs the change
// again and applies nothing when it no longer matches the review.
func TestProfileApplyChecksAgainLikeSwitchApply(t *testing.T) {
	fake := &profileFake{}
	fake.set(replyWith(`,"bound_directories":[{"directory":"/code/main-app"}]`))
	a, published := profilesApp(t, fake)
	tt := ui.NewTester(a.ManagementView, 820, 1200)
	settle(t, tt, published)
	a.requestProfileRemove(a.profilesReading.list.Profiles[1])
	settle(t, tt, published)
	fake.taken()

	fake.set(replyWith(`,"bound_directories":[{"directory":"/code/main-app"},{"directory":"/code/side-project"}]`))
	a.applyProfileOperation()
	settle(t, tt, published)
	if got := fake.taken(); !slices.Equal(got, []string{listCall, "profile rm side --dry-run --json"}) {
		t.Fatalf("a moved change ran %q", got)
	}
	if op := a.profileOperation; op == nil || op.state != profileReview || !op.changed ||
		!tt.HasText(a.text("profileReviewChanged")) || !tt.HasText("/code/side-project") {
		t.Fatalf("Apply did not return to the review with the new findings: %v", tt.Texts())
	}
	a.applyProfileOperation()
	settle(t, tt, published)
	settle(t, tt, published)
	if got := fake.taken(); !slices.Equal(got, []string{listCall, "profile rm side --dry-run --json", "profile rm side --json", listCall}) {
		t.Fatalf("the second Apply ran %q", got)
	}

	// A default that moved since the review is not cleared.
	a.dismissProfileOperation()
	a.requestProfileDefault(a.profilesReading.list.Profiles[0])
	settle(t, tt, published)
	fake.setList(strings.ReplaceAll(strings.ReplaceAll(profileListJSON, `"default_profile":"main"`, `"default_profile":"side"`),
		`"default":true`, `"default":false`))
	fake.setList(strings.Replace(fake.list, `"label":"Side","accounts":{"claude":"side"},"default":false`,
		`"label":"Side","accounts":{"claude":"side"},"default":true`, 1))
	fake.taken()
	a.applyProfileOperation()
	settle(t, tt, published)
	if got := fake.taken(); !slices.Equal(got, []string{listCall}) || a.profileOperation.reason != "profileListChanged" {
		t.Fatalf("clearing a moved default ran %q, reason %q", got, a.profileOperation.reason)
	}
}

func TestProfileChecksThatFailSayWhy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reply  func([]string) runner.ReadResult
		start  func(a *App)
		reason string
		// list, when set, is the list the check reads after the page read its own.
		list string
	}{
		{"a creation of a profile made since the list was read", nil, func(a *App) {
			a.openProfileEditor(nil)
			a.profileEdit.name = "alt"
			a.profileEdit.choice["claude"] = "side"
			a.checkProfileEdit()
		}, "profileNameUsed", strings.Replace(profileListJSON, `]}`, `,{"name":"alt","accounts":{"claude":"side"},"default":false}]}`, 1)},
		{"a change of accounts that moved since the list was read", nil, func(a *App) {
			a.openProfileEditor(&a.profilesReading.list.Profiles[0])
			a.profileEdit.choice["codex"] = "side"
			a.checkProfileEdit()
		}, "profileListChanged", strings.Replace(profileListJSON, `"codex":"main"`, `"codex":"alt"`, 1)},
		{
			"a removal of a profile deleted since the list was read", nil, nil, "profileRefusedMissing",
			strings.Replace(profileListJSON, `,{"name":"side","label":"Side","accounts":{"claude":"side"},"default":false}`, "", 1),
		},
		{"not found", func([]string) runner.ReadResult { return runner.ReadResult{ExitCode: 7} }, nil, "profileRefusedMissing", ""},
		{"lock busy", func([]string) runner.ReadResult { return runner.ReadResult{ExitCode: 4} }, nil, "profileRefusedBusy", ""},
		{"a write during the check", func(args []string) runner.ReadResult {
			r := profileReply(args, "")
			r.Stdout = []byte(strings.Replace(string(r.Stdout), `"dry_run":true`, `"dry_run":false`, 1))
			return r
		}, nil, "profileResultUnknown", ""},
		{"another profile", func(args []string) runner.ReadResult {
			args = slices.Clone(args)
			args[2] = "alt"
			return profileReply(args, "")
		}, nil, "profileResultUnknown", ""},
		{"a relative directory", replyWith(`,"bound_directories":[{"directory":"code/main-app"}]`), nil, "profileResultUnknown", ""},
		{"an unknown mode", replyWith(`,"bound_directories":[{"directory":"/code/main-app","mode":"other"}]`), nil, "profileResultUnknown", ""},
		{"a flag-like companion", replyWith(`,"removed_companions":["-x"]`), nil, "profileResultUnknown", ""},
		{"a default that stays", func(args []string) runner.ReadResult {
			r := profileReply(args, `,"default_profile":"main"`)
			return r
		}, func(a *App) { a.requestProfileDefault(a.profilesReading.list.Profiles[0]) }, "profileResultUnknown", ""},
		{"another default", func(args []string) runner.ReadResult {
			return profileReply([]string{"profile", "default", "main", "--dry-run"}, "")
		}, func(a *App) { a.requestProfileDefault(a.profilesReading.list.Profiles[1]) }, "profileResultUnknown", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &profileFake{}
			a, published := profilesApp(t, fake)
			tt := ui.NewTester(a.ManagementView, 820, 900)
			settle(t, tt, published)
			fake.set(tc.reply)
			fake.setList(tc.list)
			start := tc.start
			if start == nil {
				start = func(a *App) { a.requestProfileRemove(a.profilesReading.list.Profiles[1]) }
			}
			start(a)
			settle(t, tt, published)
			if op := a.profileOperation; op == nil || op.state != profileCheckFailed || op.reason != tc.reason {
				t.Fatalf("operation %+v, want reason %q", op, tc.reason)
			}
			if !tt.HasText(a.text(tc.reason)) {
				t.Fatalf("a refused check does not say why: %v", tt.Texts())
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, a.text("profileDelete")); ok && a.profileOperation.state == profileReview {
				t.Fatal("a refused check offers Apply")
			}
		})
	}
}

func TestProfileAppliesThatStopSayWhereTheyStopped(t *testing.T) {
	for _, tc := range []struct {
		name  string
		exit  int
		state string
	}{
		{"refused", 10, profileApplyStopped},
		{"no exit observed", -1, profileApplyUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &profileFake{}
			a, published := profilesApp(t, fake)
			tt := ui.NewTester(a.ManagementView, 820, 900)
			settle(t, tt, published)
			a.openProfileEditor(&a.profilesReading.list.Profiles[0])
			a.profileEdit.choice["codex"] = "side"
			a.profileEdit.choice["opencode"] = ""
			a.checkProfileEdit()
			settle(t, tt, published)
			fake.set(func(args []string) runner.ReadResult {
				if args[1] == "unset" && !slices.Contains(args, "--dry-run") {
					return runner.ReadResult{ExitCode: tc.exit}
				}
				return profileReply(args, "")
			})
			a.applyProfileOperation()
			settle(t, tt, published)
			if want := fmt.Sprintf(a.text("profileStopped"), 1, 2) + a.text(profileRefusalReason(tc.exit)); !tt.HasText(want) ||
				a.profileOperation.state != tc.state {
				t.Fatalf("a stopped Apply does not say how far it got: %v", tt.Texts())
			}
			if a.profileEdit == nil {
				t.Fatal("a stopped Apply closed the form")
			}
		})
	}
}

// TestProfileCreationThatStoppedBecomesAChange: the profile a stopped
// creation made is in the reread list, so the form changes it.
func TestProfileCreationThatStoppedBecomesAChange(t *testing.T) {
	fake := &profileFake{}
	a, published := profilesApp(t, fake)
	tt := ui.NewTester(a.ManagementView, 820, 900)
	settle(t, tt, published)
	a.openProfileEditor(nil)
	a.profileEdit.name = "alt"
	a.profileEdit.choice["claude"] = "side"
	a.profileEdit.choice["codex"] = "side"
	a.checkProfileEdit()
	settle(t, tt, published)
	fake.set(func(args []string) runner.ReadResult {
		if slices.Contains(args, "--dry-run") {
			return profileReply(args, "")
		}
		if args[3] == "codex" {
			return runner.ReadResult{ExitCode: 7}
		}
		// The first write made the profile.
		fake.setList(strings.Replace(profileListJSON, `]}`, `,{"name":"alt","accounts":{"claude":"side"},"default":false}]}`, 1))
		return profileReply(args, "")
	})
	a.applyProfileOperation()
	settle(t, tt, published)
	settle(t, tt, published)
	edit := a.profileEdit
	if edit == nil || edit.create || edit.original["claude"] != "side" || edit.choice["codex"] != "side" {
		t.Fatalf("the form did not become a change of alt: %+v", edit)
	}
	if got := a.profileEditProblem(edit); got != "" {
		t.Fatalf("the rest of the creation cannot be checked: %q", got)
	}
}

// TestProfileCheckIsDroppedWhenThePageIsLeft: a check in flight is
// discarded with the page, and its result does not reopen it.
func TestProfileCheckIsDroppedWhenThePageIsLeft(t *testing.T) {
	fake := &profileFake{}
	a, published := profilesApp(t, fake)
	tt := ui.NewTester(a.ManagementView, 820, 900)
	settle(t, tt, published)
	a.requestProfileRemove(a.profilesReading.list.Profiles[1])
	a.setManagementSection(managementAccount)
	if a.profileOperation != nil {
		t.Fatal("leaving the page kept the check")
	}
	settle(t, tt, published)
	if a.profileOperation != nil {
		t.Fatal("the check's result reopened the review")
	}
}

// TestProfileChangesWaitForAnotherOperation: neither a check nor Apply starts
// while another change holds the app's guard.
func TestProfileChangesWaitForAnotherOperation(t *testing.T) {
	fake := &profileFake{}
	a, published := profilesApp(t, fake)
	tt := ui.NewTester(a.ManagementView, 820, 900)
	settle(t, tt, published)
	fake.taken()
	a.switchApplying = true
	a.requestProfileRemove(a.profilesReading.list.Profiles[1])
	if a.profileOperation != nil {
		t.Fatal("a check started during another operation")
	}
	a.switchApplying = false
	a.requestProfileRemove(a.profilesReading.list.Profiles[1])
	settle(t, tt, published)
	a.switchApplying = true
	a.applyProfileOperation()
	if a.profileOperation.state != profileReview {
		t.Fatal("Apply started during another operation")
	}
	if got := fake.taken(); !slices.Equal(got, []string{listCall, "profile rm side --dry-run --json"}) {
		t.Fatalf("ran %q", got)
	}
	// Apply drops a reread in flight; the list is read again after the write.
	a.switchApplying = false
	a.readProfiles()
	a.applyProfileOperation()
	if a.profilesReading.cancel != nil {
		t.Fatal("Apply left a read of the list running")
	}
}

func TestProfilesNeedACLIThatListsThem(t *testing.T) {
	fake := &profileFake{listExit: 64}
	a, published := profilesApp(t, fake)
	tt := ui.NewTester(a.ManagementView, 820, 900)
	settle(t, tt, published)
	if !tt.HasText(a.text("profilesNeedNewerCLI")) || a.profileEditsAvailable() {
		t.Fatalf("an old CLI does not ask for an update: %v", tt.Texts())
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
	// An account whose name the CLI would read as a flag is not offered.
	flagLike := a.Accounts[0]
	flagLike.Tool, flagLike.Name = "claude", "-x"
	a.Accounts = append(a.Accounts, flagLike)
	if options := a.profileAccountOptions(a.profileEdit, "claude"); slices.Contains(options, "-x") || len(options) == 0 {
		t.Fatalf("claude options %q", options)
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
			for _, stage := range []string{"demo", "list", "new", "editor", "review", "change"} {
				language := map[bool]string{false: "en", true: "ja"}[japanese]
				name := fmt.Sprintf("%s-%s-%d-contrast-%v", language, stage, view.width, view.contrast)
				t.Run(name, func(t *testing.T) {
					fake := &profileFake{}
					fake.set(replyWith(`,"cleared_default":true,"removed_companions":["git"],"bound_directories":[` +
						`{"directory":"/code/main-app","mode":"isolated"},{"directory":"/code/side-project/very/long/directory/name/for/wrapping","mode":"shared"}]`))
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
					case "new":
						a.openProfileEditor(nil)
					case "editor":
						a.openProfileEditor(nil)
						a.profileEdit.name = "alt"
						a.profileEdit.choice["claude"] = "side"
					case "review":
						fake.set(replyWith(`,"cleared_default":true,"removed_profile":true,"removed_companions":["git"],"bound_directories":[` +
							`{"directory":"/code/main-app","mode":"isolated"},{"directory":"/code/side-project/very/long/directory/name/for/wrapping","mode":"shared"}]`))
						a.requestProfileRemove(a.profilesReading.list.Profiles[0])
						settle(t, tt, published)
					case "change":
						fake.set(replyWith(`,"bound_directories":[{"directory":"/code/main-app","mode":"isolated"}]`))
						a.openProfileEditor(&a.profilesReading.list.Profiles[0])
						a.profileEdit.choice["codex"] = "side"
						a.checkProfileEdit()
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

func TestProfileNameExampleIsNotAnExistingName(t *testing.T) {
	list := func(names ...string) *profileList {
		l := &profileList{}
		for _, name := range names {
			l.Profiles = append(l.Profiles, profileChoice{Name: name})
		}
		return l
	}
	for _, tc := range []struct {
		list *profileList
		want string
	}{
		{list(), "side"},
		{list("main"), "side"},
		{list("main", "side"), "alt"},
		{list("side", "alt"), "main"},
		{list("main", "side", "alt"), ""},
	} {
		if got := profileNameExample(tc.list); got != tc.want {
			t.Errorf("%v: example %q, want %q", tc.list.Profiles, got, tc.want)
		}
	}
}

// TestProfileEditorOffersNoHiddenTool: the form offers no cursor, even for a profile that maps it.
func TestProfileEditorOffersNoHiddenTool(t *testing.T) {
	a, published := profilesApp(t, &profileFake{})
	tt := ui.NewTester(a.ManagementView, 820, 900)
	settle(t, tt, published)
	a.openProfileEditor(&a.profilesReading.list.Profiles[0])
	got := a.profileEditorTools(a.profileEdit)
	if !slices.Contains(got, "opencode") || slices.Contains(got, "cursor") {
		t.Fatalf("form tools %q", got)
	}
}

// TestProfileFormLaysTheAccountChoicesInAGrid opens the creation form and
// expects one column at 360 points, two side by side at 820 and one per tool
// at 1600, each choice and the name field no wider than 24 rem, and the name
// field's example a name no listed profile has.
func TestProfileFormLaysTheAccountChoicesInAGrid(t *testing.T) {
	for _, tc := range []struct{ width, tools, columns int }{
		{360, 4, 1},
		{820, 4, 2},
		{1600, 4, 4},
		{1600, 2, 2},
	} {
		t.Run(fmt.Sprint(tc.width, "-", tc.tools), func(t *testing.T) {
			a, published := profilesApp(t, &profileFake{})
			tools := []string{"claude", "codex", "opencode", "copilot"}[:tc.tools]
			a.Accounts = slices.DeleteFunc(a.Accounts, func(row Account) bool { return !slices.Contains(tools, row.Tool) })
			if tc.tools == 4 {
				a.Accounts = append(a.Accounts, Account{Tool: "copilot", Name: "main"})
			}
			var cap, gap float32
			tt := ui.NewTester(func(c *ui.Context) { cap, gap = c.Theme().Rem(24), c.Theme().Space(2); a.ManagementView(c) }, tc.width, 1100)
			settle(t, tt, published)
			a.openProfileEditor(nil)
			tt.Frame()
			if got := a.profileEditorTools(a.profileEdit); len(got) != tc.tools {
				t.Fatalf("form tools %q", got)
			}
			tops := map[float32]int{}
			var lefts []float32
			for _, tool := range tools {
				field, ok := tt.AccessByRole(ui.RolePopUpButton, tool)
				if !ok {
					t.Fatalf("no %s choice: %v", tool, tt.Texts())
				}
				if field.Bounds.W > cap+.5 {
					t.Fatalf("%s choice %v wide, cap %v", tool, field.Bounds.W, cap)
				}
				tops[field.Bounds.Y]++
				lefts = append(lefts, field.Bounds.X)
			}
			// The columns sit side by side, however wide the window.
			if tc.columns > 1 && lefts[1] > lefts[0]+cap+gap+.5 {
				t.Fatalf("second column starts at %v, first at %v", lefts[1], lefts[0])
			}
			most := 0
			for _, n := range tops {
				most = max(most, n)
			}
			if most != tc.columns {
				t.Fatalf("%d choices share a line, want %d: %v", most, tc.columns, tops)
			}
			name, ok := tt.AccessByRole(ui.RoleTextField, a.text("profileName"))
			if !ok || name.Bounds.W > cap+.5 {
				t.Fatalf("name field %+v, cap %v", name, cap)
			}
			// The grid starts where the name field does.
			if d := lefts[0] - name.Bounds.X; d > .5 || d < -.5 {
				t.Fatalf("first column starts at %v, the name field at %v", lefts[0], name.Bounds.X)
			}
			// main and side are listed, so the example is alt.
			if name.Placeholder != "alt" {
				t.Fatalf("name example %q", name.Placeholder)
			}
			assertWithinWidth(t, tt, tc.width)
			writeTestPNG(t, os.Getenv("KAE_PROFILE_RENDER_DIR"), fmt.Sprintf("grid-%d-%d-tools", tc.width, tc.tools), tt.Image())
		})
	}
}
