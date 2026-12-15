package overview

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestExpiringWordGivesTheDateAlone(t *testing.T) {
	deadline := time.Date(2026, 11, 20, 17, 48, 21, 0, time.UTC)
	for _, japanese := range []bool{false, true} {
		a := testApp()
		a.Japanese = japanese
		word := a.text("savedAuthCompactExpiring")
		if got := a.expiringWord(time.Time{}); got != word {
			t.Errorf("without a deadline: %q, want %q", got, word)
		}
		if got, want := a.expiringWord(deadline), word+" "+deadline.Local().Format("01/02"); got != want {
			t.Errorf("with a deadline: %q, want %q", got, want)
		}
		a.live = true
		row := Account{Tool: "claude", Name: "main", Credential: "expiring", ReloginBy: deadline, GlobalMode: "shared", ReloginWarningStore: reloginWarningSavedCredential}
		if got, _ := a.accountAuthWord(row); got != a.expiringWord(deadline) {
			t.Errorf("accounts table word %q, want %q", got, a.expiringWord(deadline))
		}
		if label, _, dated := a.quotaAuthLabel(row); !dated || label != a.expiringWord(deadline) {
			t.Errorf("row label %q (dated %v), want %q", label, dated, a.expiringWord(deadline))
		}
	}
}

func TestTimedByWritesTheShortFormOnScreenAndTheExactFormInTheDescription(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		a := testApp()
		a.Japanese = japanese
		window := Window{ID: "five_hour", Minutes: 300, Used: 100, ResetsAt: testNow.Add(-time.Hour)}
		short, exact := a.previousWindowText(window, shortTimes), a.previousWindowText(window, exactTimes)
		if short == exact {
			t.Fatalf("the two forms must differ: %q", short)
		}
		view := ui.NewTester(func(c *ui.Context) {
			timedBy(c, func(short bool) string { return a.previousWindowText(window, short) })
		}, 450, 200)
		node, ok := view.Access(short)
		if !ok || node.Description != exact || view.HasText(exact) {
			t.Errorf("body %q with description %q, want %q with %q", view.Texts(), node.Description, short, exact)
		}
	}
}
