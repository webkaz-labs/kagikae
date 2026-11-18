package overview

import (
	"path/filepath"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

// A reported working location does not verify project identity or a theme.
func (a *ActivityPreview) currentContextView(c *ui.Context) {
	t := c.Theme()
	description := a.text("Project and theme have not been obtained. Work content is not inferred.", "PJ・テーマの情報は未取得です。作業内容は推測しません。")
	ui.Row(c).FillWidth().Wrap().Padding(3, 6).Gap(5).Children(func() {
		ui.Icon(c, actionIcons["folder"]).Size(12, 12).TextColor(t.TextMuted).AccessHidden(true)
		ui.Text(c, a.text("Project and theme not obtained", "PJ・テーマ未取得")).FontSize(t.Rem(.73)).TextColor(t.TextMuted).Tooltip(description).Description(description)
		ui.Text(c, "·").FontSize(t.Rem(.73)).TextColor(t.TextMuted).AccessHidden(true)
		ui.Text(c, a.text("Login and work outcomes unknown", "ログイン・作業結果は不明")).FontSize(t.Rem(.73)).TextColor(t.TextMuted)
	})
}

func (a *ActivityPreview) currentSessionView(c *ui.Context, p activity.Projection) {
	t := c.Theme()
	ref := p.Session.Ref
	locationLabel := ""
	if directory := a.current.workingDirectory; directory != "" {
		locationLabel = a.text("Working location: ", "作業場所: ") + filepath.Base(directory)
	}
	hasRecords := false
	for _, row := range p.Rows {
		if row.Kind == activity.ToolRequest || row.Kind == activity.ToolResponse {
			hasRecords = true
			break
		}
	}
	if p.Availability == activity.Unavailable || !hasRecords {
		if locationLabel != "" {
			ui.Text(c, locationLabel).FillWidth().MinWidth(0).SingleLine().Tooltip(locationLabel).FontSize(t.Rem(1.07)).Bold()
		}
		ui.Text(c, a.summary(p)).FontSize(t.Rem(.81)).Role(ui.RoleStatus)
		for _, row := range p.Rows {
			if row.Kind == activity.Gap {
				a.actionView(c, p.Session, row)
			}
		}
		return
	}
	ui.Column(c.Key("activity-session:" + activitySessionKey(ref))).FillWidth().Padding(10).Gap(6).Radius(t.Radius).Background(t.Surface).Children(func() {
		label := a.text("Current session / Show records", "現在のセッション / 記録を開く")
		if a.expanded[ref] {
			label = a.text("Current session / Hide records", "現在のセッション / 記録を閉じる")
		}
		description := a.text("Expand or collapse records without inferring work boundaries", "作業の区切りを推測せず、記録を開閉")
		if locationLabel != "" {
			description = locationLabel + a.text(". ", "。") + description
		}
		key := "activity-expand:" + activitySessionKey(ref)
		ui.ButtonBase(c.Key(key)).Role(ui.RoleDisclosure).Expanded(a.expanded[ref]).Label(label).Description(description).FocusBind(&a.focusTarget, key).FillWidth().Padding(3, 0).Radius(t.Radius).OnClick(func() { a.selectActivitySession(ref); a.expanded[ref] = !a.expanded[ref] }).Children(func() {
			ui.Column(c).FillWidth().Gap(5).Children(func() {
				ui.Row(c).FillWidth().Gap(6).Children(func() {
					providerMark(c, "codex", 16)
					ui.Text(c, a.text("Current session", "現在のセッション")).FontSize(t.Rem(.72)).TextColor(t.TextMuted).Grow(1)
					indicator := "›"
					if a.expanded[ref] {
						indicator = "⌃"
					}
					ui.Text(c, indicator).AccessHidden(true)
				})
				if locationLabel != "" {
					ui.Text(c, locationLabel).FillWidth().MinWidth(0).SingleLine().Tooltip(locationLabel).FontSize(t.Rem(1.07)).Bold()
				} else {
					ui.Text(c, a.text("Records with unspecified content", "内容未特定の記録")).FontSize(t.Rem(1.07)).Bold()
				}
				ui.Text(c, a.summary(p)).FontSize(t.Rem(.78)).TextColor(t.TextMuted).Role(ui.RoleStatus)
				ui.Text(c, a.text("Work boundaries and purpose unknown", "作業の区切り・目的は不明")).FontSize(t.Rem(.73)).TextColor(t.TextMuted)
			})
		})
		if a.expanded[ref] {
			// Keep approved records and coverage markers in their supplied order.
			for _, row := range p.Rows {
				a.actionView(c, p.Session, row)
			}
		}
	})
	if !a.expanded[ref] {
		// A closed record group must not hide missing evidence.
		for _, row := range p.Rows {
			if row.Kind == activity.Gap {
				a.actionView(c, p.Session, row)
			}
		}
	}
}
