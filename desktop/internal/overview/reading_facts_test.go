package overview

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// readingFactsRow is contractRow with every kind of row Reading and
// authentication has: a stale reading, a rejected request, a saved
// credential near its deadline, a shared login and an earlier period.
func readingFactsRow() Account {
	row := contractRow()
	row.Usage.ObservedAt = testNow.Add(-3 * time.Hour)
	row.Usage.Windows[0].ResetsAt = testNow.Add(-30 * time.Minute)
	row.RequestAuthentication = quotaRequestAuthRejected
	row.QuotaObservedAt = testNow.Add(-40 * time.Minute)
	row.Credential, row.ReloginBy = "expiring", testNow.Add(20*time.Hour)
	row.SavedAuthObservedAt = testNow.Add(-5 * time.Minute)
	row.SharedConfigLoginAt = testNow.Add(-3 * time.Hour)
	return row
}

// readingFactsView draws a live account's details at the inset card's width
// with Reading and authentication open.
func readingFactsView(t *testing.T, japanese bool, row Account) (*App, *ui.Tester) {
	t.Helper()
	a := testApp()
	a.Japanese, a.live = japanese, true
	a.quotaPeriod = &quotaPeriodFetch{key: quotaPeriodKey(row), accountKey: row.key(), generation: contractGeneration, series: contractSeries(t)}
	view := ui.NewTesterWith(func(c *ui.Context) { a.detail(c, &row, testNow, true) }, 450, 1600,
		ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	if err := view.Click(a.text("accountReadingDetails")); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	return a, view
}

// Reading and authentication is a table of labels and values: at the inset
// card's width each label stays on one line left of its value, a value drops
// the words its label says, and a value with a time keeps the exact time in
// its accessibility description.
func TestReadingFactsTableKeepsLabelsBesideValues(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		t.Run(fmt.Sprintf("ja-%t", japanese), func(t *testing.T) {
			a, view := readingFactsView(t, japanese, readingFactsRow())
			row := readingFactsRow()
			pairs := [][2]string{
				{a.text("factTime"), fmt.Sprintf(a.text("usageAsOf"), shortTime(row.Usage.ObservedAt))},
				{a.text("age"), fmt.Sprintf(a.text("usageAgo"), "3h0m")},
				{a.text("source"), a.text("sourceCache")},
				{a.text("factStatus"), a.credentialSummary(row)},
				{a.text("factExpiry"), shortTime(row.ReloginBy)},
				{a.text("factChecked"), shortTime(row.SavedAuthObservedAt)},
				{a.text("factQuotaRequest"), a.text("factQuotaRequestRejected")},
				{a.text("factSharedUpdated"), shortTime(row.SharedConfigLoginAt)},
				{a.text("factSharedExpiry"), a.text("factClaudeDeadlineUnknown")},
				{a.text("factSession"), a.text("factSessionUnknown")},
				{a.windowName(row.Usage.Windows[0]), a.previousWindowText(row.Usage.Windows[0], shortForm)},
			}
			lineHeight := float32(0)
			for _, pair := range pairs {
				label, ok := view.Access(pair[0])
				value, found := view.Access(pair[1])
				if !ok || !found {
					t.Fatalf("missing %q: %q (%v %v) in %v", pair[0], pair[1], ok, found, view.Texts())
				}
				if lineHeight == 0 {
					lineHeight = label.Bounds.H
				}
				if label.Bounds.H > lineHeight+1 || label.Bounds.X < 0 || label.Bounds.X+label.Bounds.W > value.Bounds.X ||
					value.Bounds.X+value.Bounds.W > 450 || value.Bounds.Y != label.Bounds.Y {
					t.Errorf("%q is not one line beside %q: %+v %+v", pair[0], pair[1], label.Bounds, value.Bounds)
				}
			}
			for _, exact := range []struct{ text, description string }{
				{fmt.Sprintf(a.text("usageAsOf"), shortTime(row.Usage.ObservedAt)), exactTime(row.Usage.ObservedAt)},
				{shortTime(row.ReloginBy), exactTime(row.ReloginBy)},
				{shortTime(row.SavedAuthObservedAt), exactTime(row.SavedAuthObservedAt)},
				{shortTime(row.SharedConfigLoginAt), row.SharedConfigLoginAt.Local().Format(localDateTimeMinutes)},
				{a.text("factQuotaRequestRejected"), a.joinParts(a.text("quotaAuthSnapshotTime"), exactTime(row.QuotaObservedAt))},
			} {
				if item, ok := view.Access(exact.text); !ok || item.Description != exact.description {
					t.Errorf("%q lost its exact time %q: %+v", exact.text, exact.description, item)
				}
			}
			texts := strings.Join(view.Texts(), "\n")
			for _, repeated := range []string{a.text("authSnapshot") + ": ", a.text("savedAuthDeadline"), a.text("authCheckedAt"), a.text("authSessionState"), a.text("claudeSharedLoginUpdated")} {
				if strings.Contains(texts, repeated) {
					t.Errorf("a value repeats its label's words %q", repeated)
				}
			}
		})
	}
}

// hasFact reports whether the view draws value on the row of the facts table
// labeled label.
func hasFact(view *ui.Tester, label, value string) bool {
	items := view.AccessAll()
	for _, l := range items {
		if l.Name != label {
			continue
		}
		for _, v := range items {
			if v.Name == value && v.Bounds.X > l.Bounds.X && v.Bounds.Y >= l.Bounds.Y-1 && v.Bounds.Y <= l.Bounds.Y+1 {
				return true
			}
		}
	}
	return false
}

func TestReadingFactsRender(t *testing.T) {
	for _, fixture := range []struct {
		name string
		row  Account
	}{{"contract", contractRow()}, {"rich", readingFactsRow()}} {
		for _, japanese := range []bool{false, true} {
			name := fixture.name + "-en"
			if japanese {
				name = fixture.name + "-ja"
			}
			t.Run(name, func(t *testing.T) {
				_, view := readingFactsView(t, japanese, fixture.row)
				writeTestPNG(t, os.Getenv("KAE_READING_FACTS_RENDER_DIR"), "reading-facts-"+os.Getenv("KAE_READING_FACTS_STAGE")+"-"+name, view.Image())
			})
		}
	}
}
