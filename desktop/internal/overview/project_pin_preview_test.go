package overview

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const pinPreviewFixture = `{"schema_version":1,"ok":true,"dry_run":true,"directory":"/fixture/main-app","tool":"claude","account":"side","before_account":"main","mode":"isolated","before_profile":"main","after_profile":"side","after_accounts":{"claude":"side","codex":"main"},"companion_env":["GH_TOKEN","GIT_CONFIG_GLOBAL"]}`

func TestPinPreviewReader(t *testing.T) {
	target := pinPreviewTarget{
		directory: "/fixture/main-app", tool: "claude", account: "side", beforeAccount: "main",
		mode: "isolated", beforeProfile: "main",
	}
	for _, tc := range []struct {
		name, field, replacement string
		exit                     int
		want                     bool
		mode, peer               string
	}{
		{name: "matching", want: true},
		{name: "different directory", field: "/fixture/main-app", replacement: "/fixture/side-project"},
		{name: "different target", field: `"account":"side"`, replacement: `"account":"main"`},
		{name: "different tool", field: `"tool":"claude"`, replacement: `"tool":"codex"`},
		{name: "stale account", field: `"before_account":"main"`, replacement: `"before_account":"beta"`},
		{name: "stale mode", field: `"mode":"isolated"`, replacement: `"mode":"tree"`},
		{name: "apply payload", field: `"dry_run":true`, replacement: `"dry_run":false`},
		{name: "missing phase", field: `"dry_run":true,`},
		{name: "bad resulting account", field: `"claude":"side"`, replacement: `"claude":"main"`},
		{name: "different before profile", field: `"before_profile":"main"`, replacement: `"before_profile":"beta"`},
		{name: "changed sibling", field: `"codex":"main"`, replacement: `"codex":"side"`},
		{name: "omitted sibling", field: `,"codex":"main"`},
		{name: "unexpected sibling", field: `"codex":"main"`, replacement: `"codex":"main","cursor":"main"`},
		{name: "unsupported tool in response and binding", field: `"codex":"main"`, replacement: `"gemini":"main"`, peer: "gemini"},
		{name: "codex tree binding refused", mode: "tree"},
		{name: "bad companion array", field: `["GH_TOKEN","GIT_CONFIG_GLOBAL"]`, replacement: "null"},
		{name: "companion value", field: `"GH_TOKEN"`, replacement: `"GH_TOKEN=fixture"`},
		{name: "missing profile", field: `"before_profile":"main",`},
		{name: "duplicate field", field: `"ok":true`, replacement: `"ok":true,"ok":true`},
		{name: "unknown field", field: `"ok":true`, replacement: `"ok":true,"applied":false`},
		{name: "compatible optional digest", field: `"ok":true`, replacement: `"ok":true,"review_digest":"` + strings.Repeat("a", 64) + `"`, want: true},
		{name: "malformed digest", field: `"ok":true`, replacement: `"ok":true,"review_digest":"` + strings.Repeat("A", 64) + `"`},
		{name: "null digest", field: `"ok":true`, replacement: `"ok":true,"review_digest":null`},
		{name: "old CLI unknown flag", field: pinPreviewFixture, replacement: "flag provided but not defined: -dry-run", exit: 64},
		{name: "old CLI success shape", field: pinPreviewFixture, replacement: `{"schema_version":1,"ok":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expected := target
			peer := "codex"
			if tc.peer != "" {
				peer = tc.peer
			}
			raw := strings.Replace(pinPreviewFixture, tc.field, tc.replacement, 1)
			if tc.mode != "" {
				expected.mode = tc.mode
				raw = strings.Replace(raw, `"mode":"isolated"`, `"mode":"`+tc.mode+`"`, 1)
			}
			calls := 0
			reader, err := NewReader("/fixture/bin/kae", func(ctx context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				calls++
				if request.Binary != "/fixture/bin/kae" || request.Dir != target.directory || request.CaptureQuotaHandoff ||
					!slices.Equal(request.Args, []string{"pin", "--dry-run", "--json", "claude", "side"}) {
					t.Fatal("unexpected preview invocation")
				}
				if _, ok := ctx.Deadline(); !ok {
					t.Fatal("unbounded preview invocation")
				}
				return runner.ReadResult{Stdout: []byte(raw), ExitCode: tc.exit}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			result, err := reader.previewPin(context.Background(), expected, map[string]string{"claude": "main", peer: "main"})
			if calls != 1 || (err == nil) != tc.want {
				t.Fatal("unexpected calls or preview success")
			}
			if tc.want && (result.BeforeProfile != "main" || result.AfterProfile != "side" || result.AfterAccounts["claude"] != "side" ||
				!slices.Equal(result.CompanionEnv, []string{"GH_TOKEN", "GIT_CONFIG_GLOBAL"})) {
				t.Fatal("preview effects were lost")
			}
			if !tc.want && (!errors.Is(err, errRead) || result.AfterAccounts != nil) {
				t.Fatal("refusal retained preview data")
			}
		})
	}
}

func setupPinPreviewApp(t *testing.T, run runner.ReadRun) (*App, chan func()) {
	t.Helper()
	a := New(false)
	a.live = true
	a.Accounts = []Account{{Tool: "claude", Name: "main"}, {Tool: "claude", Name: "side"}, {Tool: "codex", Name: "main"}}
	a.Project = "/fixture/main-app"
	a.management = &managementResult{
		Scope:     a.managementScope(),
		PinsState: "available",
		Pins:      []binding{{Directory: a.Project, Mode: "isolated", Profile: "main", Accounts: map[string]string{"claude": "main", "codex": "main"}}},
	}
	reader, err := NewReader("/fixture/bin/kae", run)
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigureOverview(reader)
	updates := make(chan func(), 1)
	a.Publish = func(fn func()) { updates <- fn }
	t.Cleanup(a.Close)
	return a, updates
}

func TestProjectPinPreviewKeyboard(t *testing.T) {
	requests := make(chan runner.ReadRequest, 3)
	a, updates := setupPinPreviewApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		requests <- request
		return runner.ReadResult{Stdout: []byte(pinPreviewFixture)}, nil
	})
	tt := ui.NewTester(a.ManagementView, 360, 850)
	target, action := a.text("pinPreviewTarget"), a.text("pinPreviewAction")
	for i := 0; i < 18 && !tt.Focused(target); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(target) || len(requests) != 0 {
		t.Fatal("opening or focusing the project preview issued a request, or picker could not be reached")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyHome)
	tt.Key(0, ui.KeyEnter)
	if a.pinAccount != "claude / side" || len(requests) != 0 {
		t.Fatal("choosing an account did not remain navigation only")
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused(action) {
		t.Fatal("preview action was not keyboard reachable")
	}
	tt.Key(0, ui.KeySpace)
	if !tt.Focused(a.text("switchPreviewing")) {
		t.Fatal("focus left the preview position while reading")
	}
	tt.Key(0, ui.KeyEnter)
	receiveUpdate(t, updates)()
	tt.Frame()
	if !tt.Focused(action) {
		t.Fatal("focus left the preview position when the plan arrived")
	}
	if len(requests) != 1 || !tt.HasText(a.text("pinPreviewReady")) ||
		!tt.HasText(a.text("bindingMode:isolated")) ||
		!tt.HasText("Profile main → side") || !tt.HasText(("After change" + a.separator() + "claude / side, codex / main")) ||
		!tt.HasText(("Companion variables" + a.separator() + "GH_TOKEN, GIT_CONFIG_GLOBAL")) {
		t.Fatal("explicit preview did not show account, scope and effects", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleText, "claude. Change account from main to side."); !ok {
		t.Fatal("accessible account change is missing")
	}
	project := a.Project
	tt.Key(0, ui.KeyTab)
	if !tt.Focused(a.text("pinPreviewClose")) {
		t.Fatal("close action was not keyboard reachable")
	}
	closeAction, ok := tt.AccessByRole(ui.RoleButton, "Close rebind preview")
	if !ok || closeAction.Description != "Returns focus to Preview project rebind." {
		t.Fatalf("close action should describe where focus returns: %+v", closeAction)
	}
	tt.Key(0, ui.KeyEscape)
	if a.pinPreview != nil || tt.HasText(a.text("pinPreviewReady")) || !tt.Focused(action) || a.pinAccount != "claude / side" || a.Project != project {
		t.Fatal("Escape did not close the plan and return focus without clearing its target")
	}
	tt.Key(0, ui.KeyEnter)
	receiveUpdate(t, updates)()
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	if !tt.Focused(a.text("pinPreviewClose")) {
		t.Fatal("close action was not keyboard reachable")
	}
	tt.Key(0, ui.KeySpace)
	if a.pinPreview != nil || !tt.Focused(action) {
		t.Fatal("closing the plan did not restore preview focus")
	}
	tt.KeyRepeat(0, ui.KeySpace)
	if a.pinPreview != nil || len(requests) != 2 {
		t.Fatal("holding Space after closing the plan reopened the preview")
	}
	tt.Key(0, ui.KeySpace)
	receiveUpdate(t, updates)()
	tt.Frame()
	a.HideManagement()
	tt.Frame()
	if tt.HasText(a.text("pinPreviewReady")) || len(requests) != 3 {
		t.Fatal("hiding management left its preview visible or launched another request")
	}
}

func TestProjectPinAnnouncesEachPreviewResult(t *testing.T) {
	for _, language := range []string{"en", "ja"} {
		t.Run(language, func(t *testing.T) {
			failed := false
			a, updates := setupPinPreviewApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				if failed {
					return runner.ReadResult{}, errRead
				}
				return runner.ReadResult{Stdout: []byte(pinPreviewFixture)}, nil
			})
			a.Japanese = language == "ja"
			a.selectPinAccount("claude / side")
			tt := ui.NewTester(a.ManagementView, 560, 850)
			tt.UseScreenReader()
			ready := "Project rebind preview ready. claude. Change account from main to side."
			if a.Japanese {
				ready = "作業先の固定変更の計画を確認できます。claude。アカウントを main から side に変更。"
			}
			for _, want := range []string{ready, ready, a.text("pinPreviewFailed")} {
				failed = want != ready
				a.readPinPreview()
				receiveUpdate(t, updates)()
				tt.Frame()
				if got := tt.Announcements(); !slices.Equal(got, []string{want}) {
					t.Fatalf("announced %q, want %q", got, want)
				}
				tt.Frame()
				if got := tt.Announcements(); len(got) != 0 {
					t.Fatalf("unchanged preview was announced again: %q", got)
				}
			}
			a.readPinPreview()
			publish := receiveUpdate(t, updates)
			a.HideManagement()
			publish()
			tt.Frame()
			if got := tt.Announcements(); len(got) != 0 {
				t.Fatalf("discarded preview was announced: %q", got)
			}
		})
	}
}

func TestProjectPinPreviewDoesNotAnnounceUnshownResult(t *testing.T) {
	a, updates := setupPinPreviewApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{Stdout: []byte(pinPreviewFixture)}, nil
	})
	a.selectPinAccount("claude / side")
	tt := ui.NewTester(a.ManagementView, 820, 850)
	tt.UseScreenReader()
	project := a.text("managementProject")
	for i := 0; i < 18 && !tt.Focused(project); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(project) {
		t.Fatal("the selected Project tab was not reachable")
	}
	a.readPinPreview()
	tt.Frame()
	tt.Announcements()
	receiveUpdate(t, updates)()
	tt.Key(0, ui.KeyLeft)
	if a.managementSection != managementTool || tt.HasText(a.text("pinPreviewReady")) {
		t.Fatal("Tool tab did not replace Project")
	}
	if got := tt.Announcements(); len(got) != 0 {
		t.Fatalf("announced a result the committed frame never showed: %q", got)
	}
}

func TestProjectPinPreviewDiscardsLateResults(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*App)
	}{
		{"project", func(a *App) { a.setProject("/fixture/side-project") }},
		{"target", func(a *App) { a.selectPinAccount("") }},
		{"inventory", func(a *App) { a.replaceOverview(a.Accounts[:1]) }},
		{"binding read", func(a *App) { a.readManagement() }},
		{"tab", func(a *App) { a.setManagementSection(managementTool) }},
		{"hidden", func(a *App) { a.HideManagement() }},
		{"minimized", func(a *App) { a.DismissProjectPinPreview() }},
		{"closed", func(a *App) { a.CloseManagement() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, updates := setupPinPreviewApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				if request.Args[0] != "pin" {
					return runner.ReadResult{}, errRead
				}
				return runner.ReadResult{Stdout: []byte(pinPreviewFixture)}, nil
			})
			a.selectPinAccount("claude / side")
			a.readPinPreview()
			publishPreview := receiveUpdate(t, updates)
			tc.change(a)
			publishPreview()
			if a.pinPreview != nil {
				t.Fatal("superseded preview was published")
			}
			if tc.name == "binding read" {
				receiveUpdate(t, updates)()
			}
		})
	}
}

func TestProjectPinPreviewCancelsActiveRead(t *testing.T) {
	for _, action := range []string{"hide", "close"} {
		t.Run(action, func(t *testing.T) {
			started := make(chan func(), 1)
			a, updates := setupPinPreviewApp(t, func(ctx context.Context, _ runner.ReadRequest) (runner.ReadResult, error) {
				started <- func() {}
				<-ctx.Done()
				return runner.ReadResult{}, ctx.Err()
			})
			a.selectPinAccount("claude / side")
			project := a.Project
			a.readPinPreview()
			receiveUpdate(t, started)
			if action == "close" {
				tt := ui.NewTester(a.ManagementView, 360, 850)
				if err := tt.Click(a.text("pinPreviewClose")); err != nil {
					t.Fatal(err)
				}
				if !tt.Focused(a.text("pinPreviewAction")) || a.pinAccount != "claude / side" || a.Project != project {
					t.Fatal("closing a pending preview did not preserve its selection and restore focus")
				}
			} else {
				a.HideManagement()
			}
			receiveUpdate(t, updates)()
			if a.pinPreview != nil {
				t.Fatal("cancelled preview was published")
			}
		})
	}
}

func TestProjectPinPreviewRequiresOneExactBinding(t *testing.T) {
	a, _ := setupPinPreviewApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("ambiguous or ancestor binding invoked the CLI")
		return runner.ReadResult{}, errRead
	})
	a.selectPinAccount("claude / side")
	a.management.Pins = append(a.management.Pins, a.management.Pins[0])
	a.readPinPreview()
	if targets, _ := a.pinTargets(); len(targets) != 0 || a.pinPreview != nil {
		t.Fatal("duplicate exact bindings admitted a preview")
	}
	a.management.Pins = a.management.Pins[:1]
	a.setProject("/fixture/main-app/child")
	a.selectPinAccount("claude / side")
	a.readPinPreview()
	if targets, _ := a.pinTargets(); len(targets) != 0 || a.pinPreview != nil {
		t.Fatal("ancestor binding admitted a preview")
	}
}

func TestProjectPinPreviewTracksEffectiveGlobalAccounts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		changed string
		pending bool
	}{
		{name: "unbound selection before publication", changed: "codex", pending: true},
		{name: "unbound selection after publication", changed: "codex"},
		{name: "bound selection does not replace the project account", changed: "claude"},
		{name: "ordinary quota refresh keeps the plan"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := strings.Replace(pinPreviewFixture, `,"codex":"main"`, "", 1)
			a, updates := setupPinPreviewApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{Stdout: []byte(raw)}, nil
			})
			delete(a.management.Pins[0].Accounts, "codex")
			a.Accounts = append(a.Accounts, Account{Tool: "codex", Name: "side"})
			a.Accounts[0].Active = true
			a.Accounts[2].Active = true
			a.selectPinAccount("claude / side")
			a.readPinPreview()
			publish := receiveUpdate(t, updates)
			if !tc.pending {
				publish()
				if a.pinPreview == nil || a.pinPreview.failed {
					t.Fatal("starting plan was not confirmed")
				}
			}

			rows := slices.Clone(a.Accounts)
			for i := range rows {
				rows[i].Usage = &Reading{ObservedAt: a.Now()}
				if rows[i].Tool == tc.changed {
					rows[i].Active = rows[i].Name == "side"
				}
			}
			a.replaceOverview(rows)
			if tc.pending {
				publish()
			}
			if tc.changed == "codex" {
				if a.pinPreview != nil {
					t.Fatal("old plan survived a changed unbound global account")
				}
			} else if a.pinPreview == nil || a.pinPreview.failed {
				t.Fatal("ordinary quota or overridden global selection change discarded the plan")
			}
		})
	}
}
