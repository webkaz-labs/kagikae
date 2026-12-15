package overview

import (
	"path/filepath"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/claudemetadata"
)

// ClaudeSessionListPilot presents one supplied Claude session snapshot.
type ClaudeSessionListPilot struct {
	view   App
	report claudeSessionObservation
	scroll ui.ScrollState
}

// NewClaudeSessionListPilot retains only the fields used by the supplied snapshot view.
func NewClaudeSessionListPilot(japanese bool, report claudemetadata.Report) *ClaudeSessionListPilot {
	return &ClaudeSessionListPilot{view: App{Japanese: japanese}, report: suppliedClaudeSessionSnapshot(japanese, report)}
}

func suppliedClaudeSessionSnapshot(japanese bool, report claudemetadata.Report) claudeSessionObservation {
	snapshot := claudeSessionObservation{
		supplied: true, State: report.State, ObservedAt: report.ObservedAt, Truncated: report.Truncated,
		Rows: make([]claudeSessionDisplayRow, 0, len(report.Rows)),
	}
	locationCounts, locationSeen := map[string]int{}, map[string]int{}
	separator := (&App{Japanese: japanese}).separator()
	for _, row := range report.Rows {
		locationCounts[filepath.Base(row.CWD)]++
	}
	for _, row := range report.Rows {
		location := filepath.Base(row.CWD)
		ordinal := 0
		if row.CWD != "" && locationCounts[location] > 1 {
			ordinal = locationSeen[location] + 1
			// Reserve literal names that already start with a number.
			for locationCounts[numberedClaudeLocation(separator, location, ordinal)] != 0 {
				ordinal++
			}
			locationSeen[location] = ordinal
		}
		snapshot.Rows = append(snapshot.Rows, claudeSessionDisplayRow{
			Kind: row.Kind, Status: row.ProcessStatus, Lifecycle: row.JobState, WaitingFor: row.WaitingFor, CWD: row.CWD,
			locationOrdinal: ordinal,
		})
	}
	return snapshot
}

// ConfigureClaudeSessionSnapshot attaches one already projected, explicitly supplied list.
func (a *App) ConfigureClaudeSessionSnapshot(report claudemetadata.Report) {
	a.claudeSessionSnapshot = suppliedClaudeSessionSnapshot(a.Japanese, report)
	a.claudeSessionFilter = ""
}

// DismissClaudeSessionSnapshot releases the supplied list and its query, and
// the connected tab's live list.
func (a *App) DismissClaudeSessionSnapshot() {
	a.claudeLive.reset()
	if !a.claudeSessionSnapshot.supplied {
		return
	}
	a.claudeSessionSnapshot = claudeSessionObservation{}
	a.claudeSessionFilter = ""
	if a.ClaudeSessionSnapshotDismissed != nil {
		a.ClaudeSessionSnapshotDismissed()
	}
}

func (p *ClaudeSessionListPilot) View(c *ui.Context) {
	if !p.report.supplied {
		return
	}
	a := &p.view
	c.SetTheme(nativeTheme(c.Theme(), c.Preferences()))
	t := c.Theme()
	lang, font := "en", ""
	if a.Japanese {
		lang = "ja"
		font = "Hiragino Sans, Yu Gothic UI, Meiryo, Noto Sans CJK JP, Noto Sans JP"
	}
	ui.Column(c).Fill().Lang(lang).Font(font).Background(t.Background).TextColor(t.Text).Children(func() {
		ui.Scroll(c.Key("claude-session-snapshot")).Focusable().Label(a.text("claudeSessionsTitle")).
			FillWidth().Grow(1).TrackScroll(&p.scroll).
			Padding(t.Space(2)).Children(func() {
			a.claudeSessionsView(c, p.report)
		})
	})
}

func (p *ClaudeSessionListPilot) Close() {
	p.report = claudeSessionObservation{}
	p.scroll = ui.ScrollState{}
	p.view.claudeSessionFilter = ""
	p.view.managementFocusTarget = ""
}
