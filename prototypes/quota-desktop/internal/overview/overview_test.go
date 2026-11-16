package overview

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

var testNow = time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC)

func testApp() *App {
	a := New(false)
	a.Now = func() time.Time { return testNow }
	a.Accounts = demo(testNow)
	return a
}

func TestWindowsStayIndependent(t *testing.T) {
	a := testApp()
	row := a.Accounts[0]
	if got := a.summary(row, testNow); got != "5h 16% · 7d 95%" {
		t.Fatal(got)
	}
	row.Usage.Windows[0].ResetsAt = testNow
	if got := a.summary(row, testNow); got != "7d 95% · Stale reading" {
		t.Fatal(got)
	}
	row.Usage.Windows = nil
	if got := a.summary(row, testNow); got != "No reading" {
		t.Fatal(got)
	}
}

func TestLiveReadBoundary(t *testing.T) {
	calls := 0
	source, err := Live("/fixture/kae", func(ctx context.Context, binary string, args ...string) ([]byte, error) {
		calls++
		if binary != "/fixture/kae" || strings.Join(args, " ") != "ls account --json" {
			t.Fatalf("unexpected command %q %q", binary, args)
		}
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 20*time.Second {
			t.Fatal("missing bounded deadline")
		}
		return []byte(`{"schema_version":1,"accounts":[{"tool":"claude","account":"main","active":true,"usage":{"source":"cache","windows":[{"id":"window_360","minutes":360,"used_percent":45}]}},{"tool":"cursor","account":"main"}]}`), nil
	})
	if err != nil || calls != 0 {
		t.Fatal("construction executed command", err)
	}
	rows, err := source(context.Background())
	if err != nil || calls != 1 || len(rows) != 2 || rows[1].Tool != "cursor" || windowName(rows[0].Usage.Windows[0]) != "6h0m" {
		t.Fatal(rows, err, calls)
	}
	for _, raw := range []string{`{"schema_version":2}`, `{"schema_version":1,"accounts":[{"tool":"claude","account":"token\nsecret"}]}`, `private credential payload`} {
		_, err := decode([]byte(raw))
		if err != errRead || strings.Contains(err.Error(), "secret") {
			t.Fatal(err)
		}
	}
	if _, err := Live("relative-kae", nil); err == nil {
		t.Fatal("accepted relative path")
	}
	source, _ = Live("/fixture/kae", func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("token=secret") })
	if _, err := source(context.Background()); err != errRead {
		t.Fatal(err)
	}
}

func TestAccountSelectionAndFilter(t *testing.T) {
	a := testApp()
	tt := ui.NewTester(a.View, 1100, 850)
	if !tt.HasText("16% used") || !tt.HasText("95% used") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("codex / side"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("100% used") || a.selected != "codex/side" {
		t.Fatal(tt.Texts())
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("cursor / main") {
		t.Fatal("Tab did not move to the next account")
	}
	tt.Key(0, ui.KeyEnter)
	if a.selected != "cursor/main" || !tt.HasText("No reading") {
		t.Fatal("Enter did not select focused account")
	}
	if err := tt.Click("claude"); err != nil {
		t.Fatal(err)
	}
	if a.selected != "claude/main" || tt.HasText("100% used") {
		t.Fatal(tt.Texts())
	}
}

func TestViewStatesAndLocales(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, dark := range []bool{false, true} {
			a := testApp()
			a.Japanese = japanese
			tt := ui.NewTesterWith(a.View, 600, 850, ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{TextScale: 1.5, HighContrast: true, Accent: ui.Hex("#0066cc")}})
			if !tt.HasText(a.text("title")) {
				t.Fatal(tt.Texts())
			}
			a.loading = true
			tt.Frame()
			if !tt.HasText(a.text("loading")) {
				t.Fatal(tt.Texts())
			}
			a.loading = false
			a.failed = true
			tt.Frame()
			if !tt.HasText(a.text("failure")) {
				t.Fatal(tt.Texts())
			}
			a.Accounts = nil
			a.reconcile()
			tt.Frame()
			if !tt.HasText(a.text("empty")) {
				t.Fatal(tt.Texts())
			}
		}
	}
}

func TestThemeRetainsAccessibility(t *testing.T) {
	base := ui.DarkTheme()
	base.FontSize = 23
	base.Spacing = 7
	high := nativeTheme(base, ui.Preferences{HighContrast: true})
	if *high != *base {
		t.Fatal("high contrast theme changed")
	}
	accent := ui.Hex("#0066cc")
	base.Accent = accent
	theme := nativeTheme(base, ui.Preferences{Accent: accent})
	if theme.Accent != accent || theme.FontSize != 23 || theme.Spacing != 7 {
		t.Fatal("platform theme preferences lost")
	}
}

func TestRefreshKeepsOldReadingsUntilCompletion(t *testing.T) {
	a := testApp()
	published := make(chan func(), 1)
	release := make(chan struct{})
	a.Publish = func(fn func()) { published <- fn }
	a.LiveSource = func(context.Context) ([]Account, error) { <-release; return nil, errRead }
	a.refresh(true)
	if !a.loading || len(a.Accounts) != 5 {
		t.Fatal("old readings lost while loading")
	}
	close(release)
	select {
	case fn := <-published:
		fn()
	case <-time.After(time.Second):
		t.Fatal("refresh did not finish")
	}
	if a.loading || !a.failed || len(a.Accounts) != 5 || a.live {
		t.Fatal("failed refresh replaced old data")
	}
}
