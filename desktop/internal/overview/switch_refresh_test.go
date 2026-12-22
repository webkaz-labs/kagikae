package overview

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// refreshSwitch is a connected app whose previous list records codex/main as
// the shared selection. Its reads and previews wait for the test, and applied
// receives each switch that was run.
type refreshSwitch struct {
	*App
	t               *testing.T
	view            *ui.Tester
	updates         chan func()
	reads, previews chan string
	applied         chan []string
}

func newRefreshSwitch(t *testing.T) *refreshSwitch {
	t.Helper()
	s := &refreshSwitch{t: t, updates: make(chan func(), 8), reads: make(chan string), previews: make(chan string), applied: make(chan []string, 2)}
	wait := func(ctx context.Context, replies <-chan string) (runner.ReadResult, error) {
		select {
		case raw := <-replies:
			if raw == "" {
				return runner.ReadResult{}, errRead
			}
			report, warned := strings.CutPrefix(raw, readWarned)
			return runner.ReadResult{Stdout: []byte(report), Warning: warned}, nil
		case <-ctx.Done():
			return runner.ReadResult{}, ctx.Err()
		}
	}
	s.App = switchApp(t, func(ctx context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		if slices.Contains(request.Args, "--dry-run") {
			return wait(ctx, s.previews)
		}
		s.applied <- request.Args
		return runner.ReadResult{Stdout: []byte(switchJSON(false, false))}, nil
	})
	var err error
	s.Reader, err = NewReader(filepath.Join(t.TempDir(), "kae"), func(ctx context.Context, _ runner.ReadRequest) (runner.ReadResult, error) {
		return wait(ctx, s.reads)
	})
	if err != nil {
		t.Fatal(err)
	}
	s.cliIntent = true
	s.Accounts = []Account{
		{Tool: "codex", Name: "alt", GlobalMode: "shared"},
		{Tool: "codex", Name: "main", Active: true, GlobalMode: "shared"},
		{Tool: "codex", Name: "side", GlobalMode: "shared"},
	}
	setFixtureSwitchSelection(s.Accounts, "codex", "main", switchShared)
	s.Publish = func(fn func()) { s.updates <- fn }
	t.Cleanup(s.Close)
	s.view = ui.NewTester(s.View, 450, 620)
	return s
}

func (s *refreshSwitch) reply(replies chan<- string, raw string) {
	s.t.Helper()
	select {
	case replies <- raw:
	case <-time.After(2 * time.Second):
		s.t.Fatal("no command is waiting for this reply", s.view.Texts())
	}
	receiveUpdate(s.t, s.updates)()
	s.view.Frame()
}

func (s *refreshSwitch) clickSide() {
	s.t.Helper()
	s.view.Frame()
	if err := s.view.Click(s.joinParts(s.text("quickSwitchDirect"), "codex / side")); err != nil {
		s.t.Fatal(err, s.view.Texts())
	}
	if !s.switchPreviewing {
		s.t.Fatal("the row's switch did not start its preview")
	}
}

// readWarned marks a reply whose CLI run also wrote a warning.
const readWarned = "warned:"

func refreshInventory(mode, selected string) string {
	isolated := ""
	if mode == "isolated" {
		isolated = fmt.Sprintf(`{"tool":"codex","account":%q,"home":"/tmp/isolated"}`, selected)
	}
	return fmt.Sprintf(`{"schema_version":1,"accounts":[{"tool":"codex","account":"alt"},{"tool":"codex","account":"main"},{"tool":"codex","account":"side"}],"global_isolated":[%s],"global_selection":[{"tool":"codex","mode":%q,"account":%q}]}`, isolated, mode, selected)
}

// 前回の一覧があれば、更新中も更新に失敗した後も切り替えられる。CLI の計画は今の選択が
// 共有か独立かを示さないので、一覧が最新でない間は、自動で実行せずに確認画面を開く。
func TestSwitchUsesThePreviousListDuringARefresh(t *testing.T) {
	for _, tc := range []struct {
		name string
		// before runs before the press, after between the press and the plan.
		before, after func(*refreshSwitch)
		// review is what the review says about the list, "" when the plan applies at once.
		review string
	}{
		{name: "refresh in flight", review: "quickSwitchRefreshingList"},
		{name: "refresh failed", before: func(s *refreshSwitch) { s.reply(s.reads, "") }, review: "quickSwitchPreviousList"},
		{name: "refresh kept the selection", after: func(s *refreshSwitch) { s.reply(s.reads, refreshInventory("shared", "main")) }},
		{name: "refresh failed during the preview", after: func(s *refreshSwitch) { s.reply(s.reads, "") }, review: "quickSwitchPreviousList"},
		{
			name: "another refresh started during the preview", before: func(s *refreshSwitch) { s.reply(s.reads, refreshInventory("shared", "main")) },
			after: func(s *refreshSwitch) { s.readForeground(true) }, review: "quickSwitchRefreshingList",
		},
		{
			name: "account list read in flight", before: func(s *refreshSwitch) { s.reply(s.reads, refreshInventory("shared", "main")) },
			after: func(s *refreshSwitch) { s.readAccountInventory(true) }, review: "quickSwitchRefreshingList",
		},
		{
			name: "account list read failed", before: func(s *refreshSwitch) {
				s.reply(s.reads, refreshInventory("shared", "main"))
				s.readAccountInventory(true)
				s.reply(s.reads, "")
			}, review: "quickSwitchPreviousList",
		},
		{
			name: "account list read ended with warnings", before: func(s *refreshSwitch) {
				s.reply(s.reads, refreshInventory("shared", "main"))
				s.readAccountInventory(true)
				s.reply(s.reads, readWarned+refreshInventory("isolated", "main"))
			}, review: "quickSwitchWarnedList",
		},
		{
			name: "menu bar read failed", before: func(s *refreshSwitch) {
				s.reply(s.reads, refreshInventory("shared", "main"))
				s.readOverview(true, overviewReadTray)
				s.reply(s.reads, "")
				if s.failed {
					s.t.Fatal("a failed menu bar read marked the whole overview as failed")
				}
			}, review: "quickSwitchPreviousList",
		},
		{
			name: "refresh succeeded after a failed menu bar read", before: func(s *refreshSwitch) {
				s.reply(s.reads, refreshInventory("shared", "main"))
				s.readOverview(true, overviewReadTray)
				s.reply(s.reads, "")
				s.readForeground(true)
				s.reply(s.reads, refreshInventory("shared", "main"))
			},
		},
		{
			// A watch report without a row's credential keeps the failed status,
			// so only its later time shows that the list is current.
			name: "watch report after a failed account list read", before: func(s *refreshSwitch) {
				s.reply(s.reads, refreshInventory("shared", "main"))
				s.readAccountInventory(true)
				s.reply(s.reads, "")
				snapshot, err := decodeQuota(fmt.Appendf(nil, `{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":%q,"selection_state":"known","global_isolated":[],"global_selection":[{"tool":"codex","mode":"shared","account":"main"}],"accounts":[{"tool":"codex","account":"alt","active":false,"state":"unavailable","forecasts":[]},{"tool":"codex","account":"main","active":true,"state":"unavailable","forecasts":[]},{"tool":"codex","account":"side","active":false,"state":"unavailable","forecasts":[]}]}`,
					s.Now().Add(time.Minute).UTC().Format(time.RFC3339)))
				if err != nil {
					s.t.Fatal(err)
				}
				s.applyQuota(snapshot)
				if s.accountInventory.status != "unavailable" {
					s.t.Fatal("the watch report cleared the failed read; its time decides nothing here")
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newRefreshSwitch(t)
			s.readForeground(true)
			if !s.loading {
				t.Fatal("fixture started no refresh")
			}
			if tc.before != nil {
				tc.before(s)
			}
			s.clickSide()
			if tc.after != nil {
				tc.after(s)
			}
			s.reply(s.previews, switchJSON(true, false))
			if tc.review != "" {
				if s.switchApplying || len(s.applied) != 0 || !s.quickSwitchOpen || !s.view.HasText(s.text(tc.review)) {
					t.Fatal("a plan from an older list applied without a review that says so", s.view.Texts())
				}
				if _, ok := s.view.Access(s.text("quickSwitchReadState")); !ok {
					t.Fatal("the review of an older list does not offer to read it again", s.view.Texts())
				}
				if err := s.view.Click(s.text("quickSwitchApply")); err != nil {
					t.Fatal(err)
				}
			}
			if !s.switchApplying {
				t.Fatal("the plan did not apply", s.view.Texts())
			}
			if args := <-s.applied; !slices.Equal(args[len(args)-2:], []string{"codex", "side"}) {
				t.Fatal("another target was applied", args)
			}
		})
	}
}

// 更新が別の選択を見つけたら、計画の取得中でも後でも、実行せずに計画の作り直しを求める。
func TestSwitchPlanFromAnOlderListIsRemade(t *testing.T) {
	for _, tc := range []struct {
		name, mode, selected string
		planned              bool
	}{
		{"another account during the preview", "shared", "alt", false},
		{"another account after the plan", "shared", "alt", true},
		{"isolated during the preview", "isolated", "main", false},
		{"isolated after the plan", "isolated", "main", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newRefreshSwitch(t)
			s.readForeground(true)
			s.clickSide()
			if tc.planned {
				s.reply(s.previews, switchJSON(true, false))
			}
			s.reply(s.reads, refreshInventory(tc.mode, tc.selected))
			if s.switchPreviewing || s.switchPlan != nil || !s.quickSwitchOpen || !s.view.HasText(s.text("quickSwitchReviewStale")) || len(s.applied) != 0 {
				t.Fatal("a changed selection kept the older plan", s.view.Texts())
			}
			if err := s.view.Click(s.text("switchPreview")); err != nil {
				t.Fatal(err)
			}
			s.reply(s.previews, switchJSON(true, false))
			// The cancelled preview publishes too, before or after the fresh one.
			for s.switchPreviewing {
				receiveUpdate(t, s.updates)()
			}
			s.view.Frame()
			if apply, ok := s.view.Access(s.text("quickSwitchApply")); !ok || apply.Disabled {
				t.Fatal("the fresh plan did not enable Apply", s.view.Texts())
			}
		})
	}
}

// 更新の失敗は確認中の計画を消さず、前回の一覧を使うことを画面に出す。
func TestSwitchReviewAfterAFailedRefresh(t *testing.T) {
	s := newRefreshSwitch(t)
	s.startQuickSwitch("codex/side")
	s.reply(s.previews, switchJSON(true, false))
	s.readForeground(true)
	s.reply(s.reads, "")
	if apply, ok := s.view.Access(s.text("quickSwitchApply")); !ok || apply.Disabled || !s.view.HasText(s.text("quickSwitchPreviousList")) {
		t.Fatal("a failed refresh stopped the review or hid that its list is older", s.view.Texts())
	}
	if _, ok := s.view.Access(s.text("quickSwitchReadState")); !ok {
		t.Fatal("the review lost its read action")
	}

	s = newRefreshSwitch(t)
	s.failed = true
	s.ManagementAccount, s.managementSection = "codex/side", managementAccount
	management := ui.NewTester(s.ManagementView, 960, 900)
	if err := management.Click(s.text("switchPreview")); err != nil {
		t.Fatal(err, management.Texts())
	}
	s.reply(s.previews, switchJSON(true, false))
	management.Frame()
	if apply, ok := management.Access(s.text("switchConfirm")); !ok || apply.Disabled || !management.HasText(s.text("quickSwitchPreviousList")) {
		t.Fatal("Management's review hides that its list is older", management.Texts())
	}
}

// 切替を止める理由は、tooltip だけでなく画面の文字にも出す。
func TestSwitchStopReasonIsOnScreen(t *testing.T) {
	stop := func(s *refreshSwitch, key string) string {
		return fmt.Sprintf(s.text("quickSwitchStopped"), s.text(key))
	}
	for _, tc := range []struct {
		name, reason string
		set          func(*refreshSwitch)
	}{
		{"collection settings", "quickSwitchBlockedCollection", func(s *refreshSwitch) { s.collectionBusy = true }},
		{"another change", "quickSwitchBlockedOperation", func(s *refreshSwitch) { s.pinOperation = &projectPinOperation{running: true} }},
		{"moving to the demo", "quickSwitchBlockedDemo", func(s *refreshSwitch) { s.loading, s.cliIntent = true, false }},
		{"selection being confirmed", "quickSwitchBlockedSelection", func(s *refreshSwitch) {
			s.accountInventory.watchConflict, s.accountInventory.revalidate = true, true
			s.accountInventory.attemptedAt = s.Now()
		}},
		{"selection not confirmed", "quickSwitchReadFailure", func(s *refreshSwitch) {
			s.accountInventory.watchConflict, s.accountInventory.status = true, "unavailable"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newRefreshSwitch(t)
			label := s.joinParts(s.text("quickSwitchDirect"), "codex / side")
			free, _ := s.view.Access(label)
			tc.set(s)
			s.managementSection = managementAccount
			s.view.Frame()
			action, ok := s.view.Access(label)
			if !ok || !action.Disabled || action.Bounds != free.Bounds || !s.view.HasText(stop(s, tc.reason)) {
				t.Fatal("the overview does not say why switching is stopped, or moved its row", action, s.view.Texts())
			}
			// A long table beside the selected account leaves its switch panel,
			// not the end of the table, in sight.
			side := s.Accounts[2]
			for i := range 7 {
				s.Accounts = append(s.Accounts, Account{Tool: "codex", Name: fmt.Sprint("beta", i), GlobalMode: "shared"})
			}
			s.ManagementAccount = "codex/side"
			management := ui.NewTester(s.ManagementView, 960, 640)
			want := stop(s, tc.reason)
			if s.accountInventory.watchConflict {
				want = s.text(tc.reason) // beside the action that reads the selection again
			}
			preview, offered := management.Access(s.text("switchPreview"))
			line, ok := management.Find(want)
			if !ok || offered && !preview.Disabled || line.H <= 0 || line.X < 960/2 || line.Y+line.H > 640 {
				t.Fatal("the switch panel does not say why switching is stopped", line, preview, management.Texts())
			}
			if s.accountInventory.watchConflict == management.HasText(stop(s, tc.reason)) {
				t.Fatal("Management repeats the reason or lost it", management.Texts())
			}
			s.ManagementAccount = ""
			if table := ui.NewTester(s.ManagementView, 960, 1200); !table.HasText(stop(s, tc.reason)) {
				t.Fatal("the account table does not say why switching is stopped", table.Texts())
			}
			s.selected, s.detailOpen = "codex/side", true
			drawer := ui.NewTester(func(c *ui.Context) { s.accountDetailHeading(c, &side, true) }, 450, 200)
			if !drawer.HasText(stop(s, tc.reason)) {
				t.Fatal("the account card does not say why switching is stopped", drawer.Texts())
			}
		})
	}
	s := newRefreshSwitch(t)
	if s.view.HasText(fmt.Sprintf(s.text("quickSwitchStopped"), "")) {
		t.Fatal("an available switch shows a stop line")
	}
}
