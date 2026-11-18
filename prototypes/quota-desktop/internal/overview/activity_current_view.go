package overview

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

// A reported working location does not verify project identity or a theme.
func (a *ActivityPreview) currentContextView(c *ui.Context, locationLabel string) {
	t := c.Theme()
	if locationLabel != "" {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Box(c).Size(30, 30).Shrink(0).Center().Radius(t.Radius).Background(t.SurfaceHover).AccessHidden(true).Children(func() {
				providerMark(c, "codex", 19)
			})
			ui.Text(c, locationLabel).Grow(1).MinWidth(0).SingleLine().Tooltip(locationLabel).FontSize(t.Rem(1.16)).Bold().Role(ui.RoleHeading).Level(2)
		})
	}
	description := a.text("Project and theme have not been obtained. Work content is not inferred.", "PJ・テーマの情報は未取得です。作業内容は推測しません。")
	ui.Row(c).FillWidth().Wrap().Gap(5).Children(func() {
		ui.Icon(c, actionIcons["folder"]).Size(12, 12).TextColor(t.TextMuted).AccessHidden(true)
		ui.Text(c, a.text("Project and theme not obtained", "PJ・テーマ未取得")).FontSize(t.Rem(.73)).TextColor(t.TextMuted).Tooltip(description)
		ui.Text(c, a.text("Login and work outcomes unknown", "ログイン・作業結果は不明")).FontSize(t.Rem(.73)).TextColor(t.TextMuted).Padding(0, 0, 0, 3)
	})
}

func (a *ActivityPreview) currentSessionView(c *ui.Context, p activity.Projection) {
	t := c.Theme()
	ref := p.Session.Ref
	locationLabel := a.text("Working location unknown", "作業場所不明")
	hasLocation := a.current.workingDirectory != ""
	if directory := a.current.workingDirectory; directory != "" {
		locationLabel = a.text("Working location: ", "作業場所: ") + filepath.Base(directory)
	}
	var last *activity.Row
	var reads, edits, commands, others int
	for i := range p.Rows {
		row := &p.Rows[i]
		if row.Kind != activity.ToolRequest && row.Kind != activity.ToolResponse {
			continue
		}
		// The projection preserves saved source order, including records without a source time.
		last = row
		switch row.Label {
		case "read", "search":
			reads++
		case "edit":
			edits++
		case "command":
			commands++
		default:
			others++
		}
	}
	if p.Availability == activity.Unavailable || last == nil {
		if !hasLocation {
			locationLabel = ""
		}
		ui.Column(c).FillWidth().Gap(7).Children(func() { a.currentContextView(c, locationLabel) })
		ui.Text(c, a.summary(p)).FontSize(t.Rem(.81)).Role(ui.RoleStatus)
	} else {
		ui.Column(c.Key("activity-session:"+activitySessionKey(ref))).FillWidth().Padding(10).Gap(7).Radius(t.Radius).Background(t.Surface).Border(1, t.Border).Children(func() {
			a.currentContextView(c, locationLabel)
			if !a.expanded[ref] {
				clock := a.text("Record time unknown", "記録時刻不明")
				if last.OccurredAt != nil {
					clock = a.timeLabel(*last)
				}
				background := t.Accent.Alpha(.09)
				if c.Preferences().HighContrast {
					background = t.SurfaceHover
				}
				ui.Row(c).FillWidth().Padding(7, 8).Gap(6).Radius(t.Radius).Background(background).Children(func() {
					ui.Icon(c, actionIcons["activity"]).Size(14, 14).Shrink(0).TextColor(t.Accent).AccessHidden(true)
					ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
						ui.Text(c, a.text("Last record in this read", "最後の記録（取得範囲）")).FontSize(t.Rem(.73)).TextColor(t.TextMuted)
						ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
							ui.Text(c, a.rowLabel(*last)+" / "+a.resultLabel(*last)).FontSize(t.Rem(.86)).Bold()
							ui.Text(c, clock).FontSize(t.Rem(.73)).TextColor(t.TextMuted)
						})
					})
				})
			}
			ui.Text(c, a.summary(p)).FontSize(t.Rem(.78)).TextColor(t.TextMuted).Role(ui.RoleStatus)
			if !a.expanded[ref] {
				grouping := a.text("Remaining records include coordination, unclassified code and other tools.", "残りの記録には連携・コード未分類・その他のツールが含まれます。")
				ui.Row(c).Role(ui.RoleGroup).Label(a.text("Tool records by category", "分類別のツール記録")).Description(grouping).Tooltip(grouping).FillWidth().Wrap().Gap(4).Children(func() {
					for _, category := range []struct {
						label string
						count int
					}{
						{a.text("Read / search", "読み込み・検索"), reads},
						{a.currentCategoryLabel("edit"), edits},
						{a.currentCategoryLabel("command"), commands},
						{a.text("Remaining records", "残りの記録"), others},
					} {
						if category.count > 0 {
							ui.Text(c, a.text(fmt.Sprintf("%s %d", category.label, category.count), fmt.Sprintf("%s %d 件", category.label, category.count))).FontSize(t.Rem(.76)).TextColor(t.Text).Padding(3, 6).Radius(t.Radius).Background(t.SurfaceHover)
						}
					}
				})
			}
			ui.Text(c, a.text("Work boundaries and purpose unknown", "作業の区切り・目的は不明")).FontSize(t.Rem(.73)).TextColor(t.TextMuted)
			ui.Divider(c)
			label, indicator := a.text("Show records", "記録を開く"), "›"
			if a.expanded[ref] {
				label, indicator = a.text("Hide records", "記録を閉じる"), "⌃"
			}
			key := "activity-expand:" + activitySessionKey(ref)
			ui.ButtonBase(c.Key(key)).Role(ui.RoleDisclosure).Expanded(a.expanded[ref]).Label(label).Description(locationLabel).FocusBind(&a.focusTarget, key).FillWidth().Padding(3, 0).Radius(t.Radius).OnClick(func() { a.selectActivitySession(ref); a.expanded[ref] = !a.expanded[ref] }).Children(func() {
				ui.Row(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, label).FontSize(t.Rem(.8)).Bold().Grow(1).MinWidth(0).AccessHidden(true)
					ui.Text(c, indicator).TextColor(t.Accent).AccessHidden(true)
				})
			})
			if a.expanded[ref] {
				// Keep approved records and coverage markers in their supplied order.
				for _, row := range p.Rows {
					a.actionView(c, p.Session, row)
				}
			}
		})
	}
	if !a.expanded[ref] || p.Availability == activity.Unavailable || last == nil {
		// Keep coverage markers visible independently of the disclosure.
		for _, row := range p.Rows {
			if row.Kind == activity.Gap {
				a.actionView(c, p.Session, row)
			}
		}
	}
}
