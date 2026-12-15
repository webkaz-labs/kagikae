package overview

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/desktop/internal/topic"
)

const (
	currentContextHelpKey = "current-context-help"
	currentLatestKey      = "current-latest-record"
	currentFilterPrefix   = "record-filter:"
)

func (a *ActivityPreview) currentTopicView(c *ui.Context, unavailableReason string) {
	t := c.Theme()
	showGenerate := a.selected == nil
	if showGenerate {
		a.topicModelChoices(c)
	}
	if showGenerate && (!a.currentTopicEligible() || !a.topicUseLuna && a.topicRequest == nil) {
		if unavailableReason != "" {
			ui.Text(c, unavailableReason).
				FillWidth().FontSize(t.Rem(.78)).TextColor(t.TextMuted).Role(ui.RoleStatus)
		}
		return
	}
	if showGenerate && a.topicUseLuna {
		ui.Text(c, a.currentLunaDisclosure()).FillWidth().FontSize(t.Rem(.78)).TextColor(t.TextMuted)
	}
	ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
		if showGenerate {
			if a.topicUseLuna {
				a.topicGenerateAction(c, "activity", a.text("Generate AI operation summary", "AI で操作を要約"), a.currentLunaDisclosure())
			} else {
				a.topicGenerateAction(c, "activity", a.text("Generate AI task label", "AI 作業名を生成"),
					a.text("Use recent operation types and safe relative file paths on this Mac.", "最近の操作の種類と安全な相対パスをこの Mac で使います。"))
			}
		}
		a.topicCancelAction(c)
		if status := a.topicStatus(); status != "" && !a.hasCurrentTopic() {
			ui.Text(c, status).MinWidth(0).FontSize(t.Rem(.78)).Role(ui.RoleStatus)
		}
	})
}

func ignoreRepeatedActivation(event ui.InputEvent) bool {
	return event.Kind == ui.InputKeyDown && event.Repeat && (event.Key == ui.KeyEnter || event.Key == ui.KeySpace)
}

func (a *ActivityPreview) hasCurrentTopic() bool {
	return a.topicResult != nil && a.topicResult.Availability == topic.AvailabilityAvailable
}

func (a *ActivityPreview) currentTopicUnavailableReason() string {
	if a.noWorkName || a.current.loading || len(a.projections) == 0 || a.projections[0].Availability == activity.Unavailable {
		return ""
	}
	if a.topicUseLuna {
		if a.currentTopicEligible() {
			return ""
		}
		return a.text("No eligible records for an AI operation summary", "AI で要約できる操作記録なし")
	}
	if a.topicRequest == nil {
		return a.currentHelperUnavailable()
	}
	if a.currentTopicHasSubject() {
		return ""
	}
	if slices.ContainsFunc(a.projections[0].Rows, func(row activity.Row) bool {
		return row.Kind == activity.ToolRequest || row.Kind == activity.ToolResponse || row.Kind == activity.Action
	}) {
		return a.topicSubjectUnknown()
	}
	return a.text("No tool records for an AI task label", "作業名の対象となる操作記録なし")
}

func (a *ActivityPreview) currentContextView(c *ui.Context, locationLabel, heading string) {
	t := c.Theme()
	topicAvailable := a.hasCurrentTopic()
	unavailableReason := a.currentTopicUnavailableReason()
	topicConfigured := !a.noWorkName && (a.topicRequest != nil || a.lunaTopicRequest != nil && a.allowsCurrentLunaTopic())
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		if locationLabel == "" {
			ui.Text(c, heading).Grow(1).MinWidth(0).FontSize(t.Rem(.73)).Role(ui.RoleStatus)
		} else {
			ui.Box(c).Size(30, 30).Shrink(0).Center().Radius(t.Radius).Background(t.SurfaceHover).AccessHidden(true).Children(func() {
				providerMark(c, "codex", 19)
			})
			ui.Text(c, heading).Grow(1).MinWidth(0).SingleLine().Label(locationLabel).Tooltip(locationLabel).FontSize(t.Rem(1.16)).Bold().Role(ui.RoleHeading).Level(2)
			if !a.noWorkName && !topicAvailable && !topicConfigured {
				ui.Text(c, a.text("Theme not obtained", "テーマ未取得")).Tooltip(unavailableReason).Shrink(0).FontSize(t.Rem(.72)).TextColor(t.TextMuted)
			}
		}
		actionButton(c.Key(currentContextHelpKey), "info", a.text("About these records", "この記録について"), false).
			Shrink(0).Role(ui.RoleDisclosure).Description(unavailableReason).Expanded(a.current.contextOpen).FocusBind(&a.focusTarget, currentContextHelpKey).
			HandleInput(ignoreRepeatedActivation).OnClick(func() { a.current.contextOpen = !a.current.contextOpen })
	})
	if topicAvailable {
		model := a.text("Generated on this Mac", "この Mac の端末内モデルで生成")
		if a.topicUseLuna {
			model = a.lunaTopicSource()
		}
		ui.Text(c, a.topicStatus()).FillWidth().MinWidth(0).FontSize(t.Rem(.86)).Bold().Role(ui.RoleStatus).
			Description(model).Tooltip(model)
	}
	if topicConfigured && (a.selected == nil || a.topicLoading || (a.topicResult != nil && !topicAvailable)) {
		a.currentTopicView(c, unavailableReason)
	}
	if a.current.contextOpen {
		ui.Column(c.Key("current-context-detail")).FillWidth().Gap(4).Padding(3, 6).Children(func() {
			if !topicConfigured && unavailableReason != "" {
				ui.Text(c, unavailableReason).FillWidth().FontSize(t.Rem(.73)).TextColor(t.TextMuted)
			}
			context := a.text("Project and theme not obtained", "PJ・テーマ未取得")
			if topicAvailable && !a.topicUseLuna || a.noWorkName {
				context = a.text("Project unverified", "PJ 未確認")
			}
			ui.Text(c, context).FillWidth().FontSize(t.Rem(.73)).TextColor(t.TextMuted)
			ui.Text(c, a.text("Work boundaries and purpose unknown", "作業の区切り・目的は不明")).FillWidth().FontSize(t.Rem(.73)).TextColor(t.TextMuted)
			ui.Text(c, a.text("Login and work outcomes unknown", "ログイン・作業結果は不明")).FillWidth().FontSize(t.Rem(.73)).TextColor(t.TextMuted)
		})
	}
}

func (a *ActivityPreview) currentSessionView(c *ui.Context, p activity.Projection) {
	if a.fromDesktopLink && p.Availability == activity.Unavailable {
		return
	}
	t := c.Theme()
	ref := p.Session.Ref
	locationLabel := a.text("Working location unknown", "作業場所不明")
	heading := locationLabel
	hasLocation := a.current.workingDirectory != ""
	if directory := a.current.workingDirectory; directory != "" {
		heading = filepath.Base(directory)
		locationLabel = a.text("Working location: ", "作業場所: ") + heading
	}
	var last *activity.Row
	counts := map[string]int{}
	for i := range p.Rows {
		row := &p.Rows[i]
		category := currentDigestCategory(*row)
		if category == "" {
			continue
		}
		// The projection preserves saved source order, including records without a source time.
		last = row
		counts[category]++
	}
	if p.Availability == activity.Unavailable || last == nil {
		if hasLocation {
			a.currentContextView(c, locationLabel, heading)
			ui.Text(c, a.summary(p)).FontSize(t.Rem(.81)).Role(ui.RoleStatus)
		} else {
			a.currentContextView(c, "", a.summary(p))
		}
	} else {
		ui.Column(c.Key("activity-session:"+activitySessionKey(ref))).FillWidth().Padding(10).Gap(7).Radius(t.Radius).Background(t.Surface).Border(1, t.Border).Children(func() {
			a.currentContextView(c, locationLabel, heading)
			if !a.expanded[ref] {
				clock := a.text("Record time unknown", "記録時刻不明")
				if last.OccurredAt != nil {
					clock = a.timeLabel(*last)
				}
				background := t.Accent.Alpha(.09)
				if c.Preferences().HighContrast {
					background = t.SurfaceHover
				}
				record := a.joinSlashed(a.rowLabel(*last), a.resultLabel(*last))
				key := activityRowKey(ref, *last)
				ui.ButtonBase(c.Key(currentLatestKey)).FillWidth().Padding(7, 8).Radius(t.Radius).Background(background).
					Label(a.text("Open the last record", "最後の記録を開く")).Description(record+a.separator()+clock).
					FocusBind(&a.focusTarget, currentLatestKey).OnClick(a.currentRowClick(key, currentLatestKey)).Children(func() {
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, actionIcons["activity"]).Size(14, 14).Shrink(0).TextColor(t.Accent).AccessHidden(true)
						ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
							ui.Text(c, a.text("Last record in this read", "最後の記録（取得範囲）")).FontSize(t.Rem(.73)).TextColor(t.TextMuted).AccessHidden(true)
							ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
								ui.Text(c, record).FontSize(t.Rem(.86)).Bold().AccessHidden(true)
								ui.Text(c, clock).FontSize(t.Rem(.73)).TextColor(t.TextMuted).AccessHidden(true)
							})
						})
						ui.Icon(c, actionIcons["back"]).Size(12, 12).Shrink(0).Rotate(180).TextColor(t.TextMuted).AccessHidden(true)
					})
				})
			}
			ui.Text(c, a.summary(p)).FontSize(t.Rem(.78)).TextColor(t.TextMuted).Role(ui.RoleStatus)
			if !a.expanded[ref] {
				grouping := a.text("Remaining records include unclassified code and other tools.", "残りの記録にはコード未分類とその他のツールが含まれます。")
				ui.Text(c, a.text("Press a category to filter the records.", "分類を押すと記録を絞り込めます。")).FontSize(t.Rem(.73)).TextColor(t.TextMuted)
				ui.Row(c).Role(ui.RoleGroup).Label(a.text("Activity records by category", "分類別の作業記録")).Description(grouping).Tooltip(grouping).FillWidth().Wrap().Gap(4).Children(func() {
					for _, category := range []string{"read", "edit", "command", "coordination", "other"} {
						if count := counts[category]; count > 0 {
							label := a.currentFilterLabel(category, count)
							key := currentFilterPrefix + category
							ui.Button(c.Key(key), label).FontSize(t.Rem(.76)).Padding(3, 6).TextColor(t.Accent).
								FocusBind(&a.focusTarget, key).OnClick(func() {
								a.selectActivitySession(ref)
								a.expanded[ref] = true
								a.current.recordFilter = category
								a.focusTarget = "record-filter-all"
							})
						}
					}
				})
			}
			ui.Divider(c)
			label, indicator := a.text("Show records", "記録を開く"), "›"
			if a.expanded[ref] {
				label, indicator = a.text("Hide records", "記録を閉じる"), "⌃"
			}
			key := "activity-expand:" + activitySessionKey(ref)
			ui.ButtonBase(c.Key(key)).Role(ui.RoleDisclosure).Expanded(a.expanded[ref]).Label(label).Description(locationLabel).FocusBind(&a.focusTarget, key).FillWidth().Padding(3, 0).Radius(t.Radius).OnClick(func() {
				a.selectActivitySession(ref)
				if a.expanded[ref] {
					a.collapseCurrentRecords(ref)
				} else {
					a.expanded[ref] = true
				}
			}).Children(func() {
				ui.Row(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, label).FontSize(t.Rem(.8)).Bold().Grow(1).MinWidth(0).AccessHidden(true)
					ui.Text(c, indicator).TextColor(t.Accent).AccessHidden(true)
				})
			})
			if a.expanded[ref] {
				if category := a.current.recordFilter; category != "" {
					ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, a.currentFilterLabel(category, counts[category])).Bold().FontSize(t.Rem(.8)).Role(ui.RoleStatus)
						ui.Button(c.Key("record-filter-all"), a.text("Show all records", "全件を表示")).FocusBind(&a.focusTarget, "record-filter-all").FontSize(t.Rem(.8)).OnClick(func() {
							a.current.recordFilter = ""
							a.focusTarget = key
						})
					})
				}
				ui.Column(c.Key("current-record-list")).FillWidth().Children(func() {
					a.currentRecordGroups(c, p)
				})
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

func (a *ActivityPreview) currentRecordListVisible(ref activity.SessionRef) bool {
	if len(a.projections) == 0 {
		return false
	}
	p := a.projections[0]
	return p.Session.Ref == ref && p.Availability != activity.Unavailable &&
		slices.ContainsFunc(p.Rows, func(row activity.Row) bool { return currentDigestCategory(row) != "" })
}

func currentDigestCategory(row activity.Row) string {
	if row.Kind == activity.Action && row.Operation == activity.Command {
		return "command"
	}
	if row.Kind == activity.AgentLifecycle {
		return "coordination"
	}
	if row.Kind != activity.ToolRequest && row.Kind != activity.ToolResponse {
		return ""
	}
	switch row.Label {
	case "read", "search":
		return "read"
	case "edit", "command", "coordination":
		return row.Label
	default:
		return "other"
	}
}

func (a *ActivityPreview) currentFilterLabel(category string, count int) string {
	label := a.currentCategoryLabel(category)
	switch category {
	case "read":
		label = a.text("Read / search", "読み込み・検索")
	case "coordination":
		label = a.text("Agent coordination", "エージェント連携")
	case "other":
		label = a.text("Remaining records", "残りの記録")
	}
	return fmt.Sprintf(a.text("%s %d", "%s %d 件"), label, count)
}

func currentRecordVisible(row activity.Row, filter string) bool {
	category := currentDigestCategory(row)
	return filter == "" || category == "" || category == filter ||
		row.Result != nil && (row.Result.ExitCode == nil || *row.Result.ExitCode != 0)
}

func currentRecordGroupCategory(row activity.Row) string {
	if row.Result != nil {
		return ""
	}
	if category := currentDigestCategory(row); category != "other" {
		return category
	}
	return ""
}

func (a *ActivityPreview) currentRecordGroups(c *ui.Context, p activity.Projection) {
	t := c.Theme()
	// Keep the record buttons as siblings so a change in group boundaries
	// cannot change the native identity of a surviving focused row.
	for start := 0; start < len(p.Rows); {
		category := currentRecordGroupCategory(p.Rows[start])
		end := start + 1
		for category != "" && end < len(p.Rows) && currentRecordGroupCategory(p.Rows[end]) == category {
			end++
		}
		rows := p.Rows[start:end]
		start = end
		if !currentRecordVisible(rows[0], a.current.recordFilter) {
			continue
		}
		spacing := float32(0)
		if end < len(p.Rows) {
			spacing = 7
		}
		if len(rows) == 1 {
			a.activityRecordView(c, p.Session, rows[0], false).Margin(0, 0, spacing)
			continue
		}
		name := a.currentCategoryLabel(category)
		if category == "read" {
			name = a.text("Reads / searches", "読み込み・検索")
		}
		label := fmt.Sprintf(a.text("%s · %d records", "%sの記録 %d 件"), name, len(rows))
		ui.Text(c.Key("record-group:"+activityRowKey(p.Session.Ref, rows[0])), label).FillWidth().Padding(6, 8, 2).
			Radius(t.Radius, t.Radius, 0, 0).Background(t.SurfaceHover).Bold().FontSize(t.Rem(.76)).Role(ui.RoleHeading).Level(3)
		for i, row := range rows {
			button := a.activityRecordView(c, p.Session, row, true)
			if i == len(rows)-1 {
				button.Radius(0, 0, t.Radius, t.Radius).Margin(0, 0, spacing)
			}
		}
	}
}
