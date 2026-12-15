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
	row.SharedConfigLoginAt = testNow.Add(-4 * time.Hour)
	row.Usage.DisplayFreshUntil = testNow.Add(-time.Minute)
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

// factItem is the value drawn on the row of the facts table labeled label,
// to the right of the label and on its line.
func factItem(view *ui.Tester, label, value string) (labelItem, valueItem ui.AccessInfo, ok bool) {
	items := view.AccessAll()
	for _, l := range items {
		if l.Name != label {
			continue
		}
		for _, v := range items {
			if v.Name == value && v.Bounds.X > l.Bounds.X && v.Bounds.Y >= l.Bounds.Y-1 && v.Bounds.Y <= l.Bounds.Y+1 {
				return l, v, true
			}
		}
	}
	return ui.AccessInfo{}, ui.AccessInfo{}, false
}

// hasFact reports whether the view draws value on the row of the facts table
// labeled label.
func hasFact(view *ui.Tester, label, value string) bool {
	_, _, ok := factItem(view, label, value)
	return ok
}

// checkFactsFit checks that each row's label stays on one line, as tall as
// the shortest label, and that its value ends inside the 450-point view.
func checkFactsFit(t *testing.T, view *ui.Tester, pairs [][2]string) {
	t.Helper()
	lineHeight := float32(0)
	for _, pair := range pairs {
		label, value, ok := factItem(view, pair[0], pair[1])
		if !ok {
			t.Fatalf("no row %q: %q in %v", pair[0], pair[1], view.Texts())
		}
		if lineHeight == 0 || label.Bounds.H < lineHeight {
			lineHeight = label.Bounds.H
		}
		if label.Bounds.X < 0 || value.Bounds.X+value.Bounds.W > 450 {
			t.Errorf("%q: %q leaves the view: %+v %+v", pair[0], pair[1], label.Bounds, value.Bounds)
		}
		if label.Bounds.X+label.Bounds.W > value.Bounds.X {
			t.Errorf("label %q overlaps its value %q: %+v %+v", pair[0], pair[1], label.Bounds, value.Bounds)
		}
	}
	for _, pair := range pairs {
		if label, _, _ := factItem(view, pair[0], pair[1]); label.Bounds.H > lineHeight+1 {
			t.Errorf("label %q wraps: %+v", pair[0], label.Bounds)
		}
	}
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
				{a.text("factTime"), shortTime(row.Usage.ObservedAt)},
				{a.text("age"), fmt.Sprintf(a.text("usageAgo"), "3h0m")},
				{a.text("age"), a.text("stale")},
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
			checkFactsFit(t, view, pairs)
			for _, exact := range []struct{ label, value, description string }{
				{a.text("factTime"), shortTime(row.Usage.ObservedAt), exactTime(row.Usage.ObservedAt)},
				{a.text("factExpiry"), shortTime(row.ReloginBy), exactTime(row.ReloginBy)},
				{a.text("factChecked"), shortTime(row.SavedAuthObservedAt), exactTime(row.SavedAuthObservedAt)},
				{a.text("factSharedUpdated"), shortTime(row.SharedConfigLoginAt), row.SharedConfigLoginAt.Local().Format(localDateTimeMinutes)},
				{a.text("factQuotaRequest"), a.text("factQuotaRequestRejected"), a.joinParts(a.text("quotaAuthSnapshotTime"), exactTime(row.QuotaObservedAt))},
			} {
				if _, item, _ := factItem(view, exact.label, exact.value); item.Description != exact.description {
					t.Errorf("%q lost its exact time %q: %+v", exact.value, exact.description, item)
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

// A connected Codex row names the shared App Server's login, as the server
// scope its details identify; the label is written out here, not built.
func TestReadingFactsCodexLoginNamesTheSharedServer(t *testing.T) {
	// The shorter rows set the one-line height the long label is held to.
	for _, tc := range []struct {
		japanese bool
		pairs    [][2]string
	}{
		{false, [][2]string{{"Source", "Remembered reading"}, {"Reading age", "2m ago"}, {"Shared App Server login", "Login unverified"}}},
		{true, [][2]string{{"取得元", "保存された情報"}, {"記録の経過", "2m 前"}, {"共有 App Server のログイン", "状態未確認"}}},
	} {
		t.Run(fmt.Sprintf("ja-%t", tc.japanese), func(t *testing.T) {
			row := contractRow()
			row.Tool = "codex"
			_, view := readingFactsView(t, tc.japanese, row)
			checkFactsFit(t, view, tc.pairs)
		})
	}
}

// The Claude shared login rows name the shared login in their labels, since
// the Sign-in section also holds the running session; the labels are written
// out here, not built.
func TestReadingFactsSharedLoginLabelsNameTheSharedLogin(t *testing.T) {
	row := readingFactsRow()
	for _, tc := range []struct {
		japanese        bool
		updated, expiry string
		none            string
	}{
		{false, "Shared login updated", "Shared login expiry", "No estimate"},
		{true, "共有の更新日時", "共有の期限", "目安なし"},
	} {
		t.Run(fmt.Sprintf("ja-%t", tc.japanese), func(t *testing.T) {
			_, view := readingFactsView(t, tc.japanese, row)
			checkFactsFit(t, view, [][2]string{{tc.updated, shortTime(row.SharedConfigLoginAt)}, {tc.expiry, tc.none}})
		})
	}
}

// Each source name a line names on its own has a line key in both languages,
// and the line is the name after "Source: " in the line's own case.
func TestSourceLinesHaveTheirKeys(t *testing.T) {
	for name, line := range sourceLines {
		value, named := messages[name]
		text, lined := messages[line]
		if !named || !lined {
			t.Fatalf("%s or %s is missing", name, line)
		}
		for i, prefix := range []string{"Source: ", "取得元: "} {
			if !strings.EqualFold(text[i], prefix+value[i]) {
				t.Errorf("%s is %q, not %q", line, text[i], prefix+value[i])
			}
		}
	}
}

func TestReadingFactsRender(t *testing.T) {
	stage := os.Getenv("KAE_READING_FACTS_STAGE")
	if stage != "" {
		stage += "-"
	}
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
				writeTestPNG(t, os.Getenv("KAE_READING_FACTS_RENDER_DIR"), "reading-facts-"+stage+name, view.Image())
			})
		}
	}
}
