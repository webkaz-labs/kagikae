package overview

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const chatGPTListJSON = `{"schema_version":1,"apps":[{"tool":"codex","account":"main","running":false,"login":"copy"},{"tool":"codex","account":"side","running":true,"login":"copy"}],"shared":{"tool":"codex","running":true,"account":"main"}}`

func TestChatGPTReportDecodes(t *testing.T) {
	report, err := decodeChatGPTReport([]byte(chatGPTListJSON))
	if err != nil || !report.sharedOpen || report.account != "main" || report.beforeSwitch || len(report.open) != 1 || !report.open["codex/side"] {
		t.Fatalf("%+v, %v", report, err)
	}
	report, err = decodeChatGPTReport([]byte(`{"schema_version":1,"apps":[],"shared":{"tool":"codex","running":true,"started_before_switch":true}}`))
	if err != nil || report.account != "" || !report.beforeSwitch || len(report.open) != 0 {
		t.Fatalf("%+v, %v", report, err)
	}
	for name, raw := range map[string]string{
		"another schema":    strings.Replace(chatGPTListJSON, `"schema_version":1`, `"schema_version":2`, 1),
		"an older kae":      `{"schema_version":1,"apps":[]}`,
		"no apps":           `{"schema_version":1,"shared":{"tool":"codex"}}`,
		"an unsafe account": strings.Replace(chatGPTListJSON, `"account":"main"}}`, `"account":"main\n"}}`, 1),
		"an unsafe app":     strings.Replace(chatGPTListJSON, `"account":"side"`, `"account":"a/b"`, 1),
		"another tool":      strings.Replace(chatGPTListJSON, `"shared":{"tool":"codex"`, `"shared":{"tool":"claude"`, 1),
		"not JSON":          "kae",
	} {
		if report, err := decodeChatGPTReport([]byte(raw)); err == nil {
			t.Errorf("%s: %+v", name, report)
		}
	}
}

// chatGPTReads is an App whose reads and timer a test drives.
type chatGPTReads struct {
	a         *App
	presented bool
	calls     chan []string
	replies   chan string // "" fails
	published chan func()
	timers    []func()
	stopped   int
}

func newChatGPTReads(t *testing.T) *chatGPTReads {
	r := &chatGPTReads{presented: true, calls: make(chan []string, 4), replies: make(chan string, 4), published: make(chan func(), 4)}
	r.a = switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("a read changed something")
		return runner.ReadResult{}, errRead
	})
	r.a.Reader, _ = NewReader(r.a.Switcher.binary, func(ctx context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		r.calls <- request.Args
		select {
		case reply := <-r.replies:
			if reply == "" {
				return runner.ReadResult{ExitCode: 1}, errRead
			}
			return runner.ReadResult{Stdout: []byte(reply)}, nil
		case <-ctx.Done():
			return runner.ReadResult{}, ctx.Err()
		}
	})
	r.a.Publish = func(fn func()) { r.published <- fn }
	r.a.ConfigureChatGPT(func() bool { return r.presented })
	r.a.chatGPT.after = func(d time.Duration, fn func()) func() {
		if d != chatGPTInterval {
			t.Errorf("timer of %s", d)
		}
		r.timers = append(r.timers, fn)
		return func() { r.stopped++ }
	}
	return r
}

func (r *chatGPTReads) finish(reply string) {
	r.replies <- reply
	(<-r.published)()
}

func (r *chatGPTReads) wantCalls(t *testing.T, n int) {
	t.Helper()
	for range n {
		select {
		case args := <-r.calls:
			if want := []string{"app", "list", "--no-size", "--json"}; !slices.Equal(args, want) {
				t.Errorf("read %q, want %q", args, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no read")
		}
	}
	select {
	case args := <-r.calls:
		t.Errorf("an unexpected read %q", args)
	case <-time.After(20 * time.Millisecond):
	}
}

func TestChatGPTReadsOnlyWhileShown(t *testing.T) {
	r := newChatGPTReads(t)
	a := r.a
	r.presented = false
	a.OpenOverview()
	r.wantCalls(t, 0)
	if a.chatGPTOffered() || len(r.timers) != 0 {
		t.Fatal("a hidden overview set a timer or offered the apps")
	}
	r.presented = true
	a.OpenOverview()
	r.wantCalls(t, 1)
	if a.chatGPTOffered() {
		t.Fatal("offered before the first answer")
	}
	// Asked twice more meanwhile: one read follows, and the answer it overtakes is dropped.
	a.readChatGPT()
	a.readChatGPT()
	r.finish(strings.Replace(chatGPTListJSON, `"account":"main"}}`, `"account":"side"}}`, 1))
	if a.chatGPTOffered() {
		t.Error("an overtaken answer was shown")
	}
	r.wantCalls(t, 1)
	r.finish(chatGPTListJSON)
	if !a.chatGPTOffered() || a.chatGPT.report.account != "main" {
		t.Fatalf("report = %+v", a.chatGPT.report)
	}
	// The timer reads again while the overview shows.
	r.timers[len(r.timers)-1]()
	(<-r.published)()
	r.wantCalls(t, 1)
	r.finish("")
	if report := a.chatGPT.report; !a.chatGPTOffered() || report.sharedOpen || report.account != "" || len(report.open) != 0 {
		t.Errorf("after a failed read: %+v", report)
	}
	// During an account operation only the timer goes on.
	timers := len(r.timers)
	a.switchApplying = true
	a.readChatGPT()
	r.wantCalls(t, 0)
	if len(r.timers) != timers+1 {
		t.Error("the timer ended during an account operation")
	}
	a.switchApplying = false
	a.readChatGPT()
	r.wantCalls(t, 1)
	stopped := r.stopped
	a.HideOverview()
	(<-r.published)()
	if r.stopped != stopped+1 || a.chatGPT.cancel != nil {
		t.Error("hiding the overview left a read or a timer")
	}
	r.presented = false
	r.timers[len(r.timers)-1]() // one that had already fired
	(<-r.published)()
	r.wantCalls(t, 0)
}

func TestChatGPTSwitchForgetsTheAccount(t *testing.T) {
	r := newChatGPTReads(t)
	before := &chatGPTReport{sharedOpen: true, account: "main"}
	r.a.chatGPT.report = before
	r.a.chatGPTSwitched(switchTarget{Tool: "claude", Account: "side"})
	r.wantCalls(t, 1)
	if r.a.chatGPT.report.account != "main" {
		t.Error("a Claude switch changed the codex account")
	}
	r.a.chatGPTSwitched(switchTarget{Tool: "codex", Account: "side"})
	if report := r.a.chatGPT.report; report.account != "" || !report.sharedOpen || before.account != "main" {
		t.Errorf("after a switch: %+v", report)
	}
	r.finish(chatGPTListJSON) // the read from before the switch
	if r.a.chatGPT.report.account != "" {
		t.Error("a read from before the switch named the account")
	}
	r.wantCalls(t, 1)
	r.finish(chatGPTListJSON)
}

func chatGPTOpenJSON(name string, running, opened bool) string {
	account := ""
	if name != "" {
		account = `"account":"` + name + `",`
	}
	flag := map[bool]string{true: "true", false: "false"}
	return `{"schema_version":1,"tool":"codex",` + account + `"dry_run":false,"already_running":` + flag[running] + `,"opened":` + flag[opened] + `,"warnings":[]}`
}

func TestChatGPTOpen(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		out       string
		exit      int
		err       error
		notice    string
		guide     bool
	}{
		{name: "opened", key: "codex/side", out: chatGPTOpenJSON("side", false, true)},
		{name: "in front", key: "codex/side", out: chatGPTOpenJSON("side", true, true)},
		{name: "the shared app", key: chatGPTSharedKey, out: chatGPTOpenJSON("", true, true)},
		{name: "the shared app stayed behind", key: chatGPTSharedKey, out: chatGPTOpenJSON("", true, false), notice: "chatGPTBehind"},
		{name: "the login is gone", key: "codex/side", exit: 3, notice: "chatGPTLoginNeeded", guide: true},
		{name: "another kae command runs", key: "codex/side", exit: 4, notice: "chatGPTBusy"},
		{name: "refused", key: chatGPTSharedKey, exit: 10, notice: "chatGPTFailed"},
		{name: "another account answered", key: "codex/side", out: chatGPTOpenJSON("main", false, true), notice: "chatGPTFailed"},
		{name: "nothing opened", key: "codex/side", out: chatGPTOpenJSON("side", false, false), notice: "chatGPTFailed"},
		{name: "kae did not start", key: "codex/side", err: errors.New("no kae"), notice: "chatGPTFailed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests []runner.ReadRequest
			release := make(chan struct{})
			a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				requests = append(requests, request)
				<-release
				return runner.ReadResult{Stdout: []byte(tc.out), ExitCode: tc.exit}, tc.err
			})
			published := make(chan func(), 1)
			a.Publish, a.Manage = func(fn func()) { published <- fn }, func() {}
			a.chatGPT.report = &chatGPTReport{sharedOpen: true, account: "main"}
			a.chatGPT.notice = "old"
			a.openChatGPT(tc.key, ui.Rect{})
			a.openChatGPT("codex/main", ui.Rect{}) // waits for the first
			if a.chatGPT.notice != "" || a.chatGPT.opening != tc.key {
				t.Errorf("while it runs: %+v", a.chatGPT)
			}
			close(release)
			(<-published)()
			want := []string{"app", "open", "codex", "--json"}
			if tc.key != chatGPTSharedKey {
				want = []string{"app", "open", "codex", "side", "--json"}
			}
			if len(requests) != 1 || !slices.Equal(requests[0].Args, want) || requests[0].Dir != filepath.Dir(a.Switcher.binary) {
				t.Errorf("ran %+v, want %q", requests, want)
			}
			got := a.chatGPT.notice
			if (tc.notice == "") != (got == "") || !strings.HasPrefix(got, strings.Split(a.text(tc.notice), "%s")[0]) {
				t.Errorf("notice = %q, want %s", got, tc.notice)
			}
			if tc.notice == "chatGPTFailed" && !strings.HasSuffix(got, strings.Join(want[:len(want)-1], " ")) {
				t.Errorf("notice %q does not name the command", got)
			}
			guide := a.inlineReloginKey == tc.key || a.managementReloginGuide && a.managementOrigin == reloginGuidePrefix+tc.key
			if guide != tc.guide || a.chatGPT.opening != "" {
				t.Errorf("guide %t, want %t; opening %q", guide, tc.guide, a.chatGPT.opening)
			}
		})
	}
	// A name that kae would read as a flag never reaches it.
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("ran kae")
		return runner.ReadResult{}, nil
	})
	if got := a.Switcher.openChatGPT(t.Context(), "--yes"); got != chatGPTFailed {
		t.Errorf("flag-like name: %d", got)
	}
}

// chatGPTScreen is the overview with five accounts and the given apps.
type chatGPTScreen struct {
	*ui.Tester
	a      *App
	builds int
}

func newChatGPTScreen(t *testing.T, report *chatGPTReport, width int, prefs ui.Preferences, change func(*App)) *chatGPTScreen {
	t.Helper()
	s := &chatGPTScreen{}
	a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errors.New("not answered")
	})
	s.a = a
	a.Japanese = true
	a.Manage, a.Dismiss = func() {}, func() {}
	a.Publish = func(func()) {}
	a.accountObservedAt = testNow
	for i := range a.Accounts {
		if row := &a.Accounts[i]; row.Tool != "cursor" {
			row.Active, row.GlobalMode = row.Name == "main", "shared"
		}
	}
	setFixtureSwitchSelection(a.Accounts, "claude", "main", switchShared)
	setFixtureSwitchSelection(a.Accounts, "codex", "main", switchShared)
	a.chatGPT.report = report
	if change != nil {
		change(a)
	}
	s.Tester = ui.NewTesterWith(func(c *ui.Context) { s.builds++; a.View(c) }, width, 900, ui.TesterOptions{})
	s.SetLocale("ja")
	s.SetPreferences(prefs)
	s.Frame()
	return s
}

func (s *chatGPTScreen) named(role ui.Role, part string) (out []ui.AccessInfo) {
	for _, n := range s.AccessAll() {
		if n.Role == role && strings.Contains(n.Name, part) {
			out = append(out, n)
		}
	}
	return out
}

func chatGPTNear(x, y float32) bool { return max(x-y, y-x) < .02 }

// wantBubbles checks that each codex row's control stands right after its name.
// The codex filter keeps the names unique.
func (s *chatGPTScreen) wantBubbles(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		controls := s.named(ui.RoleButton, name+" 専用の ChatGPT を")
		text, ok := s.Find(name)
		if len(controls) != 1 || !ok {
			t.Errorf("%s: %d controls, text %t", name, len(controls), ok)
			continue
		}
		b := controls[0].Bounds
		gap := b.X - text.X - text.W
		if gap < 0 || gap > 8 || !chatGPTNear(b.Y+b.H/2, text.Y+text.H/2) || b.H < chatGPTHit-.02 || b.W < chatGPTHit-.02 {
			t.Errorf("%s: control %+v, name %+v", name, b, text)
		}
	}
}

func codexOnly(a *App) { a.filter = "codex" }

// TestChatGPTBubbleStandsByTheNameInTheSameFrame: one build of the view is
// enough, also for the first one and after a name, a size or a state changed.
func TestChatGPTBubbleStandsByTheNameInTheSameFrame(t *testing.T) {
	for _, scale := range []float32{1, 1.5, 2} {
		for _, width := range []int{450, 360} {
			s := newChatGPTScreen(t, &chatGPTReport{sharedOpen: true, account: "main", open: map[string]bool{"codex/side": true}}, width, ui.Preferences{TextScale: scale}, codexOnly)
			s.wantBubbles(t, "main", "side")
			step := func(what string, change func()) {
				t.Helper()
				change()
				s.builds = 0
				s.Frame()
				if s.builds != 1 {
					t.Errorf("%s: %d builds", what, s.builds)
				}
			}
			step("rename", func() {
				for i := range s.a.Accounts {
					if row := &s.a.Accounts[i]; row.key() == "codex/side" {
						row.Name = "side-project-long"
					}
				}
			})
			s.wantBubbles(t, "main", "side-project-long")
			step("the apps closed", func() { s.a.chatGPT.report = &chatGPTReport{} })
			s.wantBubbles(t, "main", "side-project-long")
			// A row without readings is as low as a row can be.
			step("no readings", func() {
				for i := range s.a.Accounts {
					s.a.Accounts[i].Usage = nil
				}
			})
			s.wantBubbles(t, "main", "side-project-long")
		}
	}
}

// TestChatGPTKeepsTheRows: rows, meters and the rows of other tools are where
// they are without the apps.
func TestChatGPTKeepsTheRows(t *testing.T) {
	for _, width := range []int{450, 360} {
		for _, prefs := range []ui.Preferences{{}, {HighContrast: true}, {TextScale: 1.5}} {
			now := newChatGPTScreen(t, nil, width, prefs, nil)
			s := newChatGPTScreen(t, &chatGPTReport{sharedOpen: true, open: map[string]bool{"codex/side": true}}, width, prefs, nil)
			if len(now.named(ui.RoleButton, "ChatGPT")) != 0 {
				t.Error("the apps show before the first answer")
			}
			before, after := now.named(ui.RoleDisclosure, " / "), s.named(ui.RoleDisclosure, " / ")
			if len(before) != 5 || len(after) != 5 {
				t.Fatalf("rows: %d, %d", len(before), len(after))
			}
			for i, b := range before {
				if a := after[i]; a.Name != b.Name || a.Description != b.Description || !chatGPTNear(a.Bounds.H, b.Bounds.H) || !chatGPTNear(a.Bounds.W, b.Bounds.W) || !chatGPTNear(a.Bounds.X, b.Bounds.X) {
					t.Errorf("row %+v became %+v", b, a)
				}
			}
		}
	}
}

// TestChatGPTControls: each control says whose app it is and what it does, takes
// its own presses only, and follows its row for the keyboard.
func TestChatGPTControls(t *testing.T) {
	for _, width := range []int{450, 360} {
		s := newChatGPTScreen(t, &chatGPTReport{sharedOpen: true, account: "main", open: map[string]bool{"codex/side": true}}, width, ui.Preferences{}, codexOnly)
		a := s.a
		for name, key := range map[string]string{
			"共通の ChatGPT（今は main）を前面に出す": chatGPTSharedKey,
			"main 専用の ChatGPT を開く":       "codex/main",
			"side 専用の ChatGPT を前面に出す":    "codex/side",
		} {
			control, ok := s.AccessByRole(ui.RoleButton, name)
			if !ok {
				t.Errorf("no control %q", name)
				continue
			}
			b := control.Bounds
			for _, p := range [][2]float32{{b.X + 1, b.Y + 1}, {b.X + b.W - 1, b.Y + 1}, {b.X + 1, b.Y + b.H - 1}, {b.X + b.W - 1, b.Y + b.H - 1}} {
				a.chatGPT.opening = ""
				s.Frame()
				s.ClickAt(p[0], p[1])
				if a.chatGPT.opening != key || a.detailOpen || a.inlineReloginKey != "" || a.quickSwitchOpen {
					t.Errorf("%q at %v: opening %q, details %t", name, p, a.chatGPT.opening, a.detailOpen)
				}
			}
			a.chatGPT.opening = ""
			s.Frame()
			if key == chatGPTSharedKey {
				continue
			}
			for _, x := range []float32{b.X - 3, b.X + b.W + 3} {
				s.ClickAt(x, b.Y+b.H/2)
				if a.chatGPT.opening != "" || !a.detailOpen {
					t.Errorf("beside %q: opening %q, details %t", name, a.chatGPT.opening, a.detailOpen)
				}
				a.detailOpen = false
				s.Frame()
			}
		}
		// Tab goes from the row to its bubble, and Return presses it.
		a.focusTarget = "account:codex/side"
		s.Frame()
		s.Key(0, ui.KeyTab)
		if n := s.focused(); n != "side 専用の ChatGPT を前面に出す" {
			t.Errorf("Tab from the row went to %q", n)
		}
		s.Key(0, ui.KeyEnter)
		if a.chatGPT.opening != "codex/side" {
			t.Errorf("Return opened %q", a.chatGPT.opening)
		}
		// One open at a time.
		for _, n := range s.named(ui.RoleButton, "ChatGPT") {
			if !n.Disabled {
				t.Errorf("%q is not disabled while an app opens", n.Name)
			}
		}
	}
}

func (s *chatGPTScreen) focused() string {
	for _, n := range s.AccessAll() {
		if n.Focused {
			return n.Name
		}
	}
	return ""
}

// TestChatGPTLargeTextKeepsTheAccount: at 360 points large text does not cut the
// shared app's account.
func TestChatGPTLargeTextKeepsTheAccount(t *testing.T) {
	for _, scale := range []float32{1, 1.5, 2} {
		report := &chatGPTReport{sharedOpen: true, account: "main"}
		var widths []float32
		for _, width := range []int{360, 900} {
			b, ok := newChatGPTScreen(t, report, width, ui.Preferences{TextScale: scale}, codexOnly).Find("（今は main）")
			if !ok || b.X+b.W > float32(width) {
				t.Errorf("scale %v, width %d: %+v, %t", scale, width, b, ok)
			}
			widths = append(widths, b.W)
		}
		if !chatGPTNear(widths[0], widths[1]) {
			t.Errorf("scale %v: the account is %v wide, %v with room", scale, widths[0], widths[1])
		}
	}
}

func TestChatGPTNotes(t *testing.T) {
	control, quit, previous := "chatGPTOneControl", "chatGPTQuitBoth", "chatGPTBeforeSwitch"
	for _, tc := range []struct {
		report chatGPTReport
		want   []string
	}{
		{chatGPTReport{account: "main"}, nil},
		{chatGPTReport{sharedOpen: true, account: "main"}, nil},
		{chatGPTReport{open: map[string]bool{"codex/side": true}}, nil},
		{chatGPTReport{open: map[string]bool{"codex/side": true, "codex/main": true}}, []string{control, quit}},
		{chatGPTReport{sharedOpen: true, open: map[string]bool{"codex/side": true}}, []string{control, quit}},
		{chatGPTReport{sharedOpen: true, beforeSwitch: true}, []string{previous}},
		{chatGPTReport{sharedOpen: true, beforeSwitch: true, open: map[string]bool{"codex/side": true}}, []string{previous, control, quit}},
	} {
		s := newChatGPTScreen(t, &tc.report, 360, ui.Preferences{}, codexOnly)
		for _, key := range []string{control, quit, previous} {
			if text := s.a.text(key); s.HasText(text) != slices.Contains(tc.want, key) {
				t.Errorf("%+v: %q shown is %t", tc.report, text, s.HasText(text))
			}
		}
		who := "（未確認）"
		if tc.report.account != "" {
			who = "（今は main）"
		}
		if !s.HasText(who) {
			t.Errorf("%+v does not say %q", tc.report, who)
		}
	}
}

// TestChatGPTAccountDuringASwitch: while a codex switch runs, the account from
// before it is not shown as the present one.
func TestChatGPTAccountDuringASwitch(t *testing.T) {
	s := newChatGPTScreen(t, &chatGPTReport{account: "main"}, 450, ui.Preferences{}, codexOnly)
	for _, tool := range []string{"claude", "codex"} {
		s.a.switchApplying, s.a.switchRunningTarget = true, switchTarget{Tool: tool, Account: "side"}
		s.Frame()
		if s.HasText("（今は main）") != (tool == "claude") {
			t.Errorf("%s switch: the account shows %t", tool, s.HasText("（今は main）"))
		}
	}
}
