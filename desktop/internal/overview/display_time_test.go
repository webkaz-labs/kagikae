package overview

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// shortResetLiteral writes a reset the way body text does: month/day, weekday,
// then the clock.
func shortResetLiteral(a *App, at time.Time) string {
	return at.Local().Format("01/02 ") + a.localWeekday(at) + at.Local().Format(" 15:04")
}

func TestExpiringWordGivesTheDateAlone(t *testing.T) {
	deadline := time.Date(2026, 11, 20, 17, 48, 21, 0, time.UTC)
	for _, japanese := range []bool{false, true} {
		a := testApp()
		a.Japanese = japanese
		word := a.text("savedAuthCompactExpiring")
		wantDated := word + " " + deadline.Local().Format("01/02")
		if got := a.expiringWord(time.Time{}); got != word {
			t.Errorf("without a deadline: %q, want %q", got, word)
		}
		if got := a.expiringWord(deadline); got != wantDated {
			t.Errorf("with a deadline: %q, want %q", got, wantDated)
		}
		a.live = true
		row := Account{Tool: "claude", Name: "main", Credential: "expiring", ReloginBy: deadline, GlobalMode: "shared", ReloginWarningStore: reloginWarningSavedCredential}
		if got, _ := a.accountAuthWord(row); got != wantDated {
			t.Errorf("accounts table word %q, want %q", got, wantDated)
		}
		if label, _, dated := a.quotaAuthLabel(row); !dated || label != wantDated {
			t.Errorf("row label %q (dated %v), want %q", label, dated, wantDated)
		}
		if got, kind := a.rowAuthWarningWord(row, ""); got != wantDated || kind != authKindExpiring {
			t.Errorf("row word %q (kind %v), want %q", got, kind, wantDated)
		}
		if got, kind, ok := a.savedCredentialWord(row); !ok || got != wantDated || kind != authKindExpiring {
			t.Errorf("saved credential word %q (kind %v, ok %v), want %q", got, kind, ok, wantDated)
		}
	}
}

func TestTimedTextByWritesTheShortFormOnScreenAndTheExactFormInTheDescription(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		a := testApp()
		a.Japanese = japanese
		window := Window{ID: "five_hour", Minutes: 300, Used: 100, ResetsAt: testNow.Add(-time.Hour)}
		short, exact := a.previousWindowText(window, shortForm), a.previousWindowText(window, exactForm)
		if short == exact {
			t.Fatalf("the two forms must differ: %q", short)
		}
		view := ui.NewTester(func(c *ui.Context) {
			timedTextBy(c, func(form timeForm) string { return a.previousWindowText(window, form) })
		}, 450, 200)
		node, ok := view.Access(short)
		if !ok || node.Description != exact || view.HasText(exact) {
			t.Errorf("body %q with description %q, want %q with %q", view.Texts(), node.Description, short, exact)
		}
	}
}

func TestSharedLoginTextKeepsLongTimesOutOfTheShortForm(t *testing.T) {
	a := testApp()
	a.live = true
	selected, deadline := testNow.Add(-time.Hour), testNow.Add(48*time.Hour)
	row := Account{Tool: "claude", Name: "side", SharedConfigLoginAt: selected, SharedLoginObservation: &claudeLoginObservation{
		State: "dated", CheckStartedAt: testNow, CheckedAt: testNow, ObservedAt: testNow, LatestExpiresAt: deadline,
	}}
	short, exact := a.sharedLoginText(row, shortForm), a.sharedLoginText(row, exactForm)
	for _, want := range []string{selected.Local().Format("01/02 15:04"), deadline.Local().Format("01/02 15:04"), testNow.Local().Format("01/02 15:04")} {
		if !strings.Contains(short, want) {
			t.Errorf("short form %q lacks %q", short, want)
		}
	}
	for _, want := range []string{selected.Local().Format("2006-01-02 15:04"), deadline.Local().Format("2006-01-02 15:04")} {
		if !strings.Contains(exact, want) || strings.Contains(short, want) {
			t.Errorf("exact form %q must hold %q and the short form %q must not", exact, want, short)
		}
	}
	if description := a.sharedLoginDescription(row); description != exact {
		t.Errorf("the description is %q, want the exact form %q", description, exact)
	}
	if _, text, _ := a.quotaAuthText(row, shortForm); strings.Contains(text, "2026-") {
		t.Errorf("a short authentication description holds a long time: %q", text)
	}
}

func TestClaudeSavedSpanShowsARangeOnlyAcrossAMinute(t *testing.T) {
	observed := time.Date(2026, 11, 21, 2, 30, 0, 0, time.Local)
	at := func(minute, second int) time.Time { return time.Date(2026, 11, 21, 2, minute, second, 0, time.Local) }
	for _, tc := range []struct {
		name        string
		first, last time.Time
		want        string
	}{
		{"same minute", at(1, 0), at(1, 1), "02:01"},
		{"across a minute", at(1, 59), at(2, 1), "02:01 – 02:02"},
		{"another day", time.Date(2026, 11, 20, 23, 59, 0, 0, time.Local), at(1, 0), "11/20 23:59 – 02:01"},
	} {
		if got := (&App{}).claudeSavedSpan(tc.first, tc.last, observed); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
