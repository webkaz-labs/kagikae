package overview

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"
)

func (a *ActivityPreview) View(c *ui.Context) {
	c.SetTheme(nativeTheme(c.Theme(), c.Preferences()))
	a.contentView(c, c.Theme().Background)
}

func (a *ActivityPreview) contentView(c *ui.Context, background ui.Color) {
	t := c.Theme()
	lang, font := "en", ""
	if a.Japanese {
		lang = "ja"
		font = "Hiragino Sans, Yu Gothic UI, Meiryo, Noto Sans CJK JP, Noto Sans JP"
	}
	if a.current != nil {
		c.OnShortcut(ui.Cmd, ui.KeyR, a.RefreshCurrent)
	}
	c.OnShortcut(0, ui.KeyEscape, func() {
		if c.ShortcutRepeated() {
			return
		}
		if a.current != nil && a.current.contextOpen {
			a.current.contextOpen = false
			a.focusTarget = currentContextHelpKey
			return
		}
		if a.selected != nil {
			a.back()
			return
		}
		ref := a.selectedSession
		if a.current != nil && a.expanded[ref] && a.currentRecordListVisible(ref) {
			a.collapseCurrentRecords(ref)
			return
		}
		if a.current == nil && a.expanded[ref] && a.returnToSession == nil &&
			(a.returnToTool == nil || a.scenario == "claude-saved" && slices.ContainsFunc(a.projections, func(p activity.Projection) bool {
				return p.Session.Ref == ref && p.Session.Parent != nil
			})) {
			a.collapseActivityActions(ref)
			return
		}
		if a.returnToTool != nil {
			a.returnToTool()
			return
		}
		if a.returnToSession != nil {
			a.returnToSession()
			return
		}
		if a.ReturnOverview != nil {
			a.ReturnOverview()
		}
	})
	ui.Column(c).Fill().Lang(lang).Font(font).Background(background).TextColor(t.Text).Children(func() {
		ui.Column(c).FillWidth().Padding(t.Space(2), t.Space(3)).Gap(t.Space(1.5)).Children(func() {
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
				if a.returnToTool != nil {
					label := a.text("Back to Tool", "ツールに戻る")
					actionButton(c.Key("activity-tool"), "back", label, false).Tooltip(label).FocusBind(&a.focusTarget, "activity-tool").OnClick(a.returnToTool)
				}
				if a.returnToSession != nil {
					if a.selected != nil {
						actionButton(c.Key("activity-back"), "back", a.text("Back to saved activity", "作業記録に戻る"), true).FocusBind(&a.focusTarget, "activity-back").OnClick(a.back)
					} else {
						label := a.text("Back to session", "セッション詳細に戻る")
						if a.backToList {
							label = a.text("Back to sessions", "セッション一覧に戻る")
						}
						actionButton(c.Key("activity-session"), "back", label, true).
							FocusBind(&a.focusTarget, "activity-session").
							HandleInput(ignoreRepeatedActivation).OnClick(a.returnToSession)
					}
				} else if a.current != nil && a.selected != nil {
					label := a.text("Back", "戻る")
					actionButton(c.Key("activity-back"), "back", label, false).Tooltip(label).
						FocusBind(&a.focusTarget, "activity-back").OnClick(a.back)
				}
				if a.ReturnOverview != nil && (a.current == nil || a.selected == nil) {
					label := a.text("Return to overview", "概要に戻る")
					actionButton(c.Key("activity-overview"), "back", label, false).
						Tooltip(label).FocusBind(&a.focusTarget, "activity-overview").OnClick(a.ReturnOverview)
				}
				if a.current != nil {
					title := a.text("Current Codex", "現在のCodex")
					if a.returnToSession != nil && !a.backToList {
						title = a.text("Saved activity", "作業記録")
					}
					if a.fromDesktopLink {
						title = a.text("Saved Codex activity", "Codexの保存作業記録")
					}
					ui.Text(c, title).Bold().Grow(1).MinWidth(0).FontSize(t.Rem(1)).Role(ui.RoleHeading).Level(1)
					label := a.text("Refresh", "再取得")
					hint, icon := label, "refresh"
					resume := false
					if a.hasCurrentTopic() {
						if a.returnToSession == nil {
							label = a.text("Resume updates", "自動更新を再開")
							icon = "play"
							resume = true
							hint = a.text("Resume automatic updates and clear the AI task label.", "自動更新を再開し、AI 作業名の表示を消します。")
							if a.topicUseLuna {
								hint = a.text("Resume automatic updates and clear the AI operation summary.", "自動更新を再開し、AI による操作の要約を消します。")
							}
						} else {
							hint = a.text("Refresh the records and clear the AI task label.", "記録を再取得し、AI 作業名の表示を消します。")
						}
					}
					refresh := actionButtonBase(c.Key("activity-refresh"), icon, label, resume).Tooltip(hint).
						FocusBind(&a.focusTarget, "activity-refresh").Disabled(a.currentRefreshDisabled()).
						HandleInput(ignoreRepeatedActivation).OnClick(a.RefreshCurrent)
					if !resume {
						refresh.Size(overviewActionSize, overviewActionSize).Shrink(0).Padding(0).Center()
					}
				} else {
					title := a.text("Activity preview / Fictional data", "タイムライン試作・架空データ")
					if a.scenario == "claude-saved" {
						title = a.text("Claude saved work records · Fictional", "Claudeの保存作業記録・架空データ")
					} else if a.scenario == codexMetadataScenario {
						title = a.text("Codex session tree · Fictional", "Codexのセッションツリー・架空データ")
					}
					ui.Text(c, title).Bold().Grow(1).MinWidth(0).FontSize(t.Rem(1)).Role(ui.RoleHeading).Level(1)
					if a.returnToTool == nil {
						actionButton(c.Key("activity-examples"), "settings", a.text("Fictional examples", "架空の例"), false).FocusBind(&a.focusTarget, "activity-examples").Menu(a.examplesMenu)
					}
				}
			})
			if a.returnToTool != nil && a.selected == nil {
				scenarios := [...]string{"claude-saved", "claude-state"}
				selected := 0
				if a.scenario == scenarios[1] {
					selected = 1
				}
				if ui.Tabs(c.Key("activity-claude-tabs"), &selected, a.text("Saved work", "保存作業"), a.text("Process observations", "プロセスの観測")).Changed() {
					a.setClaudeManagementScenario(scenarios[selected])
					a.focusTarget = ""
				}
			}
			if a.current != nil {
				source := a.text("Saved records from the app's launching Codex session", "アプリを起動した Codex セッションの保存記録")
				if a.fromDesktopLink {
					source = a.text("Saved records for the selected Codex chat", "選択した Codex チャットの保存記録")
				}
				if a.ReturnOverview != nil {
					source += a.text(" · Selected account link unverified", "・選択アカウントとの対応は未確認")
				}
				ui.Text(c, source).FillWidth().FontSize(t.Rem(.73)).TextColor(t.TextMuted)
				if a.selected != nil || len(a.projections) == 0 {
					a.currentContextView(c, "", a.currentStatus())
				} else if a.current.loading || a.projections[0].Availability == activity.Unavailable {
					ui.Text(c, a.currentStatus()).FillWidth().FontSize(t.Rem(.73)).Role(ui.RoleStatus)
				}
			} else if a.scenario == "claude-state" {
				ui.Text(c, a.text("Claude session observations", "Claudeの状態観測")).FontSize(t.Rem(.78)).TextColor(t.TextMuted)
			} else if a.scenario == codexMetadataScenario {
				ui.Text(c, a.text("Codex app-server · Session status", "Codex app-server・セッションの状態")).FontSize(t.Rem(.73)).TextColor(t.TextMuted)
			} else if a.scenario != "claude-saved" || a.returnToTool == nil {
				caption := a.countLabel()
				if a.scenario == "claude-saved" {
					caption = a.text("Saved tool calls and responses", "保存されたツールの呼び出しと応答")
				}
				modelChoices := a.returnToTool == nil && a.lunaTopicRequest != nil
				if modelChoices {
					ui.Text(c, caption).FillWidth().FontSize(t.Rem(.73)).TextColor(t.TextMuted)
				}
				ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
					if !modelChoices {
						ui.Text(c, caption).Grow(1).FontSize(t.Rem(.73)).TextColor(t.TextMuted)
					}
					if a.returnToTool == nil {
						a.topicModelChoices(c)
						description := a.text("Generate a task label on this device", "この端末で作業名を生成")
						if a.topicUseLuna {
							description = a.text("Send fictional operation types to GPT-6 Luna via Codex", "架空の操作の種類を Codex 経由で GPT-6 Luna に送信")
						}
						a.topicGenerateAction(c, "refresh", a.text("AI task label", "AI 作業名"), description)
						a.topicCancelAction(c)
					}
				})
			}
		})
		scroll := &a.listScroll
		if a.selected != nil {
			scroll = &a.detailScroll
		}
		contentLabel := a.text("Activity content", "操作の記録")
		if a.scenario == "claude-state" || a.scenario == codexMetadataScenario {
			contentLabel = a.text("Session observations", "状態の観測記録")
		}
		ui.Scroll(c.Key("activity-content")).Label(contentLabel).TrackScroll(scroll).FillWidth().Grow(1).Children(func() {
			ui.Column(c).FillWidth().Padding(0, 12, 12).Gap(9).Children(func() {
				grouped := a.groupedSessions()
				var groups []activitySessionGroup
				valid := true
				if grouped && a.selected == nil {
					groups, valid = groupActivitySessions(a.projections)
				}
				if a.failed || !valid {
					ui.Text(c, a.text("Cannot display this fictional example", "この架空の例を表示できません")).Role(ui.RoleAlert)
					return
				}
				if a.returnToTool != nil && len(a.projections) == 0 {
					label := a.text("Saved activity unavailable", "保存した作業記録を取得できません。")
					if a.scenario == "claude-state" {
						label = a.text("Process observations unavailable", "プロセスの観測記録を取得できません。")
					}
					ui.Text(c, label).Role(ui.RoleStatus)
					return
				}
				if a.selected != nil {
					if a.current != nil {
						a.currentMetadataView(c)
					} else {
						a.metadataView(c)
					}
					return
				}
				if grouped {
					for _, group := range groups {
						sharedCoverage := a.scenario == "claude-saved" && len(group.children) > 0 &&
							!slices.ContainsFunc(group.children, func(child activitySessionGroup) bool { return !child.sharesPartialCoverage() })
						a.activityGroupView(c, group, 0, sharedCoverage)
					}
					return
				}
				for _, projection := range a.projections {
					a.sessionView(c, projection, false, false)
				}
			})
		})
		if a.current == nil && a.scenario != "claude-saved" && a.scenario != codexMetadataScenario {
			footer := a.text("Observed times are labelled. Reports do not verify results.", "取得時刻には「観測」を表示。報告と結果は区別します。")
			if a.scenario == "claude-state" {
				footer = a.text("Each time shows when the state was observed.", "時刻はそれぞれの状態を観測した時刻です。")
			}
			ui.Text(c, footer).Padding(8, 12).FontSize(t.Rem(.67)).TextColor(t.TextMuted)
		}
	})
}

func (a *ActivityPreview) countLabel() string {
	input, failed := 0, 0
	for _, p := range a.projections {
		for _, r := range p.Rows {
			if r.Kind == activity.InputRequest {
				input++
			}
			if r.Result != nil && (r.Result.ToolError || r.Result.ExitCode != nil && *r.Result.ExitCode != 0) {
				failed++
			}
		}
	}
	return a.text(fmt.Sprintf("%d sessions / %d input requests / %d failed actions", len(a.projections), input, failed), fmt.Sprintf("%d セッション / 入力要求 %d / 実行失敗 %d", len(a.projections), input, failed))
}

func (a *ActivityPreview) examplesMenu(m *ui.Menu) {
	for _, item := range []struct{ id, en, ja string }{
		{"parallel", "Parallel work", "並行作業"},
		{codexMetadataScenario, "Codex session tree", "Codexのセッションツリー"},
		{"claude-state", "Claude session observations", "Claudeの状態観測"},
		{"claude-saved", "Claude saved work records", "Claudeの保存作業記録"},
		{"repair", "Failed command and correction", "実行失敗と修正"},
		{"gap", "Observation gap and unfinished command", "観測の欠落と終了未観測"},
		{"review", "Command exit 0 and ongoing report", "終了 0 と進行中の報告"},
		{"empty", "Empty observation", "操作の記録なし"},
		{"unavailable", "Unavailable observation", "観測できない例"},
	} {
		if m.Item(a.text(item.en, item.ja)).Checked(a.scenario == item.id).Chosen() {
			a.setScenario(item.id)
		}
	}
}

func (a *ActivityPreview) activityGroupView(c *ui.Context, group activitySessionGroup, depth int, sharedCoverage bool) {
	a.sessionView(c, group.projection, depth > 0, sharedCoverage)
	if len(group.children) == 0 {
		return
	}
	t := c.Theme()
	ref := group.projection.Session.Ref
	heading := fmt.Sprintf(a.text("Subagents (%d)", "サブエージェント（%d件）"), len(group.children))
	label := heading
	if depth > 0 {
		label = a.activitySessionName(group.projection.Session, true) + " / " + heading
	}
	section := ui.Column(c.Key("activity-subagents:" + activitySessionKey(ref))).FillWidth().Gap(6).
		Role(ui.RoleGroup).Label(heading + " / " + a.activitySessionName(group.projection.Session, depth > 0))
	if depth < 2 {
		section.Padding(0, 0, 0, 12)
	}
	section.Children(func() {
		key := "activity-subagents-open:" + activitySessionKey(ref)
		open := a.subagentsOpen[ref]
		signal, signalDescription := "", ""
		if !open {
			signal, signalDescription = a.activityInputRequestSignal(group.children)
		}
		coverage := ""
		hints := []string{}
		if depth == 0 && sharedCoverage {
			coverage = a.text("Partial child records", "子の記録は一部")
			hints = append(hints, coverage)
		}
		if signalDescription != "" {
			hints = append(hints, signalDescription)
		}
		ui.ButtonBase(c.Key(key)).Role(ui.RoleDisclosure).Expanded(open).Label(label).Description(strings.Join(hints, " · ")).
			FillWidth().Justify(ui.Start).Padding(4, 5).FocusBind(&a.focusTarget, key).
			OnClick(func() {
				a.subagentsOpen[ref] = !open
				if open && len(activitySessionTrail(group.children, a.selectedSession, nil)) > 0 {
					a.selectActivitySession(ref)
				}
			}).Children(func() {
			angle := float32(180)
			if open {
				angle = -90
			}
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(5).Children(func() {
				ui.Icon(c, actionIcons["back"]).Size(12, 12).Rotate(angle).AccessHidden(true)
				ui.Text(c, heading).FontSize(t.Rem(.75)).AccessHidden(true)
				if coverage != "" {
					ui.Text(c, coverage).FontSize(t.Rem(.7)).TextColor(t.TextMuted).AccessHidden(true)
				}
				if signal != "" {
					color := t.Warning
					if c.Preferences().HighContrast {
						color = t.Text
					}
					ui.Text(c, signal).MinWidth(0).FontSize(t.Rem(.7)).TextColor(color).AccessHidden(true)
				}
			})
		})
		if !open {
			return
		}
		for _, child := range group.children {
			a.activityGroupView(c, child, depth+1, sharedCoverage)
		}
	})
}

func (a *ActivityPreview) activityInputRequestSignal(children []activitySessionGroup) (label, description string) {
	var session activity.Session
	count := 0
	for _, child := range children {
		if child.hasInputRequest() {
			session = child.projection.Session
			count++
		}
	}
	switch count {
	case 0:
		return "", ""
	case 1:
		name := a.activitySessionName(session, true)
		return fmt.Sprintf(a.text("%s · Input request", "%s・入力要求"), name),
			name + " · " + a.resultLabel(activity.Row{Kind: activity.InputRequest})
	default:
		return fmt.Sprintf(a.text("Input requests · %d branches", "入力要求・子%d件"), count),
			fmt.Sprintf(a.text("Recorded input requests in %d child branches", "子%d件の配下で入力要求を記録"), count)
	}
}

func (a *ActivityPreview) collapseActivityActions(ref activity.SessionRef) {
	a.expanded[ref] = false
	a.focusTarget = "activity-expand:" + activitySessionKey(ref)
}

func (a *ActivityPreview) activitySessionName(session activity.Session, child bool) string {
	if child && session.Name == "" {
		return a.text("Subagent", "サブエージェント")
	}
	return session.Name
}

func (a *ActivityPreview) sessionView(c *ui.Context, p activity.Projection, child, sharedCoverage bool) {
	if a.current != nil {
		a.currentSessionView(c, p)
		return
	}
	t := c.Theme()
	ref := p.Session.Ref
	name := a.activitySessionName(p.Session, child)
	card := ui.Column(c.Key("activity-session:" + activitySessionKey(ref))).FillWidth().Gap(6).Padding(10).Radius(t.Radius).Background(t.Surface)
	if child {
		card.Gap(4).Padding(8)
		if a.returnToTool != nil && a.scenario == "claude-saved" && a.expanded[ref] {
			card.OnShortcut(0, ui.KeyEscape, func() { a.collapseActivityActions(ref) })
		}
	}
	if a.selectedSession == ref && a.scenario != codexMetadataScenario {
		card.Background(t.SurfaceHover)
	}
	card.Children(func() {
		ui.Row(c).FillWidth().Gap(7).Children(func() {
			providerMark(c, p.Session.Tool, 18)
			size, level := t.Rem(1), 2
			source := p.Session.Tool
			if child {
				size, level = t.Rem(.85), 3
				source += a.text(" · Fictional", "・架空")
			}
			title := ui.Text(c, name).Bold().Grow(1).MinWidth(0).Tooltip(name).FontSize(size).Role(ui.RoleHeading).Level(level)
			if child || a.scenario != "claude-saved" {
				title.SingleLine()
			}
			if a.scenario != codexMetadataScenario {
				ui.Text(c, source).FontSize(t.Rem(.7)).TextColor(t.TextMuted)
			}
		})
		var last activity.Row
		if len(p.Rows) > 0 {
			last = a.latestActivityRow(p)
		}
		if a.scenario == codexMetadataScenario {
			ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
				status := a.text("Status unavailable", "状態を取得できません")
				observation := activity.Row{Kind: activity.SessionState, ObservedAt: p.ObservedAt}
				if last.Kind == activity.SessionState {
					status = a.rowLabel(last)
					observation = last
				}
				ui.Text(c, status).Grow(1).FontSize(t.Rem(.8)).Role(ui.RoleStatus)
				ui.Text(c, a.timeLabel(observation)).FontSize(t.Rem(.72)).TextColor(t.TextMuted)
			})
			return
		}
		compactChild := child && a.scenario == "claude-saved" && len(p.Rows) > 0
		color := t.TextMuted
		for _, row := range p.Rows {
			if row.Kind == activity.InputRequest || row.Kind == activity.Gap {
				color = t.Warning
			}
			if row.Result != nil && (row.Result.ToolError || row.Result.ExitCode != nil && *row.Result.ExitCode != 0) {
				color = t.Danger
			}
		}
		if status := a.topicStatus(); a.selectedSession == ref && status != "" {
			label := ui.Text(c.Key("topic-status"), status).FontSize(t.Rem(.8)).TextColor(t.TextMuted).Role(ui.RoleStatus)
			if a.topicUseLuna && a.topicResult != nil && a.topicResult.Availability == topic.AvailabilityAvailable {
				model := a.lunaTopicSource()
				label.Description(model).Tooltip(model)
			}
		}
		if c.Preferences().HighContrast {
			color = t.Text
		}
		if !compactChild {
			summary := a.summary(p)
			if child && len(p.Rows) > 0 && a.resultLabel(last) != summary {
				ui.Row(c).Wrap().Gap(6).Children(func() {
					ui.Text(c, a.resultLabel(last)).FontSize(t.Rem(.8)).Role(ui.RoleStatus)
					ui.Text(c, summary).FontSize(t.Rem(.75)).TextColor(color).Role(ui.RoleStatus)
				})
			} else {
				ui.Text(c, summary).FontSize(t.Rem(.8)).TextColor(color).Role(ui.RoleStatus)
			}
		}
		if len(p.Rows) == 0 {
			if child {
				ui.Text(c, a.timeLabel(activity.Row{ObservedAt: p.ObservedAt})).FontSize(t.Rem(.72)).TextColor(t.TextMuted)
			}
			return
		}
		label := a.text("Show actions", "操作を開く")
		description := a.text("Expand or collapse chronological actions", "時系列の操作を開閉")
		timestamp := a.timeLabel(last)
		if last.OccurredAt != nil && a.scenario != "claude-saved" {
			timestamp = a.text("Recorded ", "記録 ") + timestamp
		}
		var display, warning string
		if compactChild {
			display = a.resultLabel(last)
			shownKind := last.Kind
			if projectedCoverage(last) {
				display = a.text("No observed actions", "観測した操作はありません")
				shownKind = ""
			}
			description = timestamp + " · " + display + " · " + description
			warnings := a.activityWarnings(p, sharedCoverage, shownKind)
			warning = strings.Join(warnings, a.text(" · ", "・"))
			if sharedCoverage {
				warnings = append(warnings, a.text("Observation gap", "観測に欠落"))
			}
			if len(warnings) != 0 {
				description += " · " + strings.Join(warnings, a.text(" · ", "・"))
			}
		} else {
			display = a.rowLabel(last)
		}
		if a.expanded[ref] {
			label = a.text("Hide actions", "操作を閉じる")
		}
		if a.scenario == "claude-state" {
			label = a.text("Show observations", "観測を開く")
			description = a.text("Expand or collapse state observations", "状態の観測を開閉")
			if a.expanded[ref] {
				label = a.text("Hide observations", "観測を閉じる")
			}
		}
		ui.ButtonBase(c.Key("activity-expand:"+activitySessionKey(ref))).Role(ui.RoleDisclosure).Expanded(a.expanded[ref]).FillWidth().Padding(5, 0).Radius(t.Radius).Label(name+" / "+label).Description(description).FocusBind(&a.focusTarget, "activity-expand:"+activitySessionKey(ref)).OnClick(func() { a.selectActivitySession(ref); a.expanded[ref] = !a.expanded[ref] }).Children(func() {
			ui.Row(c).FillWidth().Gap(5).Children(func() {
				angle := float32(180)
				if a.expanded[ref] {
					angle = -90
				}
				ui.Icon(c, actionIcons["back"]).Size(12, 12).Rotate(angle).AccessHidden(true)
				if a.scenario == "claude-saved" && a.expanded[ref] && !compactChild {
					ui.Text(c, label).FontSize(t.Rem(.74)).Grow(1)
				} else {
					ui.Text(c, timestamp).FontSize(t.Rem(.72)).TextColor(t.TextMuted)
					status := ui.Text(c, display).FontSize(t.Rem(.74)).Grow(1).MinWidth(0).Tooltip(display)
					if !compactChild {
						status.SingleLine()
					}
				}
				ui.Text(c, a.text(fmt.Sprintf("%d rows", len(p.Rows)), fmt.Sprintf("%d 件", len(p.Rows)))).FontSize(t.Rem(.68)).TextColor(t.TextMuted)
			})
		})
		if warning != "" {
			ui.Text(c, warning).FillWidth().SingleLine().Tooltip(warning).FontSize(t.Rem(.72)).TextColor(color).AccessHidden(true)
		}
		if a.expanded[ref] {
			for _, row := range p.Rows {
				a.actionView(c, p.Session, row)
			}
		}
	})
}

func (a *ActivityPreview) actionView(c *ui.Context, session activity.Session, row activity.Row) {
	a.activityRecordView(c, session, row, false)
}

func (a *ActivityPreview) activityRecordView(c *ui.Context, session activity.Session, row activity.Row, grouped bool) ui.Element {
	t := c.Theme()
	key := activityRowKey(session.Ref, row)
	label := a.rowLabel(row) + " / " + a.resultLabel(row)
	showGap := row.Kind == activity.Gap && (a.current != nil || a.scenario == "claude-saved")
	if showGap {
		label = a.rowLabel(row)
	}
	var click func()
	if a.current != nil {
		click = a.currentRowClick(key, key)
	} else {
		click = func() {
			a.selectActivitySession(session.Ref)
			a.selected = &activitySelection{Session: session, Row: row}
			a.detailScroll = ui.ScrollState{}
			a.returnFocus = key
			a.focusTarget = "activity-back"
		}
	}
	accessibleLabel := label + " · " + a.timeLabel(row)
	button := ui.ButtonBase(c.Key(key)).FillWidth().Padding(7).Radius(t.Radius).Label(accessibleLabel).Description(a.text("Open recorded metadata", "記録の詳細を開く")).FocusBind(&a.focusTarget, key).OnClick(click)
	if grouped {
		button.Padding(4, 8).Radius(0).Background(t.SurfaceHover)
	}
	return button.Children(func() {
		if showGap || grouped {
			ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
				ui.Text(c, a.timeLabel(row)).FontSize(t.Rem(.7)).TextColor(t.TextMuted)
				ui.Text(c, label).FontSize(t.Rem(.76)).Grow(1).MinWidth(0)
				if grouped {
					ui.Icon(c, actionIcons["back"]).Size(10, 10).Shrink(0).Rotate(180).TextColor(t.TextMuted).AccessHidden(true)
				}
			})
			return
		}
		ui.Column(c).FillWidth().Gap(3).Children(func() {
			ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
				ui.Text(c, a.timeLabel(row)).FontSize(t.Rem(.7)).TextColor(t.TextMuted)
				ui.Text(c, a.rowLabel(row)).FontSize(t.Rem(.8)).Grow(1).MinWidth(0)
			})
			if row.Kind != activity.SessionState {
				ui.Text(c, a.resultLabel(row)).FontSize(t.Rem(.73)).TextColor(t.TextMuted)
			}
		})
	})
}

func (a *ActivityPreview) metadataView(c *ui.Context) {
	t := c.Theme()
	actionButton(c.Key("activity-back"), "back", a.text("Back", "戻る"), true).FocusBind(&a.focusTarget, "activity-back").OnClick(a.back)
	selection := a.selected
	row := selection.Row
	ui.Text(c, a.text("Recorded metadata / Fictional", "記録の詳細・架空データ")).Bold()
	if selection.Session.Parent != nil {
		if groups, valid := groupActivitySessions(a.projections); valid {
			trail := activitySessionTrail(groups, selection.Session.Ref, nil)
			if len(trail) > 1 {
				names := make([]string, len(trail))
				for index, session := range trail {
					names[index] = a.activitySessionName(session, index > 0)
				}
				ui.Text(c, strings.Join(names, " > ")).FillWidth().FontSize(t.Rem(.78)).TextColor(t.TextMuted)
			}
		}
	}
	ui.Text(c, a.rowLabel(row)).FontSize(t.Rem(.9))
	verifiedChild := selection.Session.Ref.Source == "claude_saved" && selection.Session.Parent != nil
	if verifiedChild || row.Result != nil && row.Result.DelegationRequestID != "" {
		sharedObservation := !slices.ContainsFunc(row.Events, func(event activity.Event) bool {
			return !event.ObservedAt.Equal(row.ObservedAt)
		})
		for _, event := range row.Events {
			record := activity.Row{
				Kind: event.Kind, Operation: event.Operation, Phase: event.Phase,
				Result: event.Result, OccurredAt: event.OccurredAt, ObservedAt: event.ObservedAt,
			}
			recordTime := a.text("Record time unknown", "記録時刻不明")
			if record.OccurredAt != nil {
				recordTime = a.timeLabelWithClock(record, "15:04:05.999")
			}
			label := a.resultLabel(record)
			if event.Kind == activity.Action && event.Phase == activity.Started && len(row.Events) > 1 {
				label = a.text("Action started", "操作開始の記録")
			}
			if row.Count > 1 && event.Label != "" {
				label += " · " + event.Label
			}
			ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
				timestamp := ui.Text(c, recordTime).FontSize(t.Rem(.74)).TextColor(t.TextMuted)
				if record.OccurredAt != nil {
					timestamp.Tooltip(activityTime(record.OccurredAt))
				}
				ui.Text(c, label).FontSize(t.Rem(.82))
			})
			if !sharedObservation {
				ui.Text(c, a.timeLabelWithClock(activity.Row{ObservedAt: event.ObservedAt}, "2006-01-02 15:04:05")).FontSize(t.Rem(.73)).TextColor(t.TextMuted)
			}
		}
		ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
			ui.Text(c, a.text("Claude saved history", "Claude の保存履歴")).FontSize(t.Rem(.73)).TextColor(t.TextMuted)
			if sharedObservation {
				ui.Text(c, a.timeLabelWithClock(activity.Row{ObservedAt: row.ObservedAt}, "2006-01-02 15:04:05")).FontSize(t.Rem(.73)).TextColor(t.TextMuted)
			}
		})
		return
	}
	ui.Text(c, a.resultLabel(row)).FontSize(t.Rem(.82))
	if row.Kind == activity.SessionState {
		ui.Text(c, selection.Session.Name).FontSize(t.Rem(.82))
		ui.Text(c, a.timeLabel(row)).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		ui.Text(c, a.text("The exact time of the change is unknown.", "状態が変わった正確な時刻は不明です。")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		return
	}
	ref := selection.Session.Ref
	fields := []string{"source: " + ref.Source, "identity_kind: " + ref.Kind, "session_id: " + ref.ID, "kind: " + string(row.Kind), "operation: " + string(row.Operation), "phase: " + string(row.Phase), "actor_ref: " + row.ActorRef, "turn_id: " + row.TurnID, "action_id: " + row.ActionID, "original_time: " + activityTime(row.OccurredAt), "observed_at: " + row.ObservedAt.Local().Format(localDateTimeSeconds)}
	if selection.Session.Parent != nil {
		fields = append(fields, "parent_source: "+selection.Session.Parent.Source, "parent_identity_kind: "+selection.Session.Parent.Kind, "parent_id: "+selection.Session.Parent.ID)
	}
	for _, field := range fields {
		ui.Text(c, field).FontSize(t.Rem(.73))
	}
	for _, event := range row.Events {
		ui.Text(c, event.ID+": "+event.Label).FontSize(t.Rem(.73)).TextColor(t.TextMuted)
	}
	ui.Text(c, a.text("Actual login: unknown", "実際のログイン: 不明")).FontSize(t.Rem(.73)).TextColor(t.TextMuted)
}

func (a *ActivityPreview) currentMetadataView(c *ui.Context) {
	t := c.Theme()
	_, row, ok := a.currentRow(a.selected.CurrentKey)
	if !ok {
		return
	}
	heading := a.resultLabel(row)
	if currentDigestCategory(row) != "" {
		heading = a.rowLabel(row) + " / " + heading
	}
	ui.Text(c, heading).FillWidth().Role(ui.RoleHeading).Level(2).Bold().FontSize(t.Rem(1.15))
	if directory := a.current.workingDirectory; directory != "" {
		ui.Text(c, a.text("Working directory: ", "作業ディレクトリ: ")+directory).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
	}
	ui.Column(c).FillWidth().Gap(t.Space(1)).Padding(t.Space(2)).Radius(t.Radius).Background(t.Surface).Children(func() {
		recordTime := a.text("Record time unknown", "記録時刻不明")
		if row.OccurredAt != nil {
			recordTime = a.text("Record time: ", "記録時刻: ") + row.OccurredAt.Local().Format(localDateTimeSeconds)
		}
		ui.Text(c, recordTime).FillWidth().FontSize(t.Rem(.82))
		ui.Text(c, a.text("Observed at: ", "観測時刻: ")+row.ObservedAt.Local().Format(localDateTimeSeconds)).FillWidth().FontSize(t.Rem(.78)).TextColor(t.TextMuted)
	})
	ui.Text(c, a.text("Actual login: unknown", "実際のログイン: 不明")).FontSize(t.Rem(.73)).TextColor(t.TextMuted)
	ui.Text(c, a.text("Source trial · execution times unknown", "取得元の試行・実行時刻は不明")).FillWidth().FontSize(t.Rem(.73)).TextColor(t.TextMuted)
}
