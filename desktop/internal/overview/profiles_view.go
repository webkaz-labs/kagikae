package overview

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

// profilesTableMinWidth is the content width the profile table needs at
// standard text size; narrower windows and larger text stack rows as cards.
const profilesTableMinWidth = 520

// The columns of the profile table.
const (
	profileColName = iota
	profileColAccounts
	profileColActions
)

// demoProfiles is the synthetic list Demo shows.
func demoProfiles() *profileList {
	return &profileList{Default: "main", Profiles: []profileChoice{
		{Name: "main", Accounts: map[string]string{"claude": "main", "codex": "main", "cursor": "main"}, Default: true},
		{Name: "side", Label: "Side", Accounts: map[string]string{"claude": "side", "codex": "side"}},
	}}
}

// managementProfilesView is the Profiles page: the change in review or its
// outcome, the form while one is open, then the list.
func (a *App) managementProfilesView(c *ui.Context) {
	if !a.managementIsCLI() {
		a.profilesPanel(c, demoProfiles(), false)
		return
	}
	if a.Reader == nil {
		managementEmptyState(c, a.text("managementUnconnected"))
		return
	}
	a.ensureProfilesRead(c)
	read := &a.profilesReading
	if a.profileEdit != nil {
		a.profileEditorView(c, a.profileEdit)
	}
	if a.profileOperation != nil {
		a.profileOperationView(c, a.profileOperation)
	}
	a.profilesPanel(c, read.list, a.profileEditsAvailable())
}

// profileAccountLine is one tool's account as the page writes it.
func profileAccountLine(tool, account string) string { return tool + " / " + account }

// profilesPanel lists profiles in a table, or as cards when it has no room.
// actions adds the New action and each row's actions.
func (a *App) profilesPanel(c *ui.Context, list *profileList, actions bool) {
	t := c.Theme()
	read := &a.profilesReading
	busy := a.profileBusy() || a.mutationRunning()
	head := managementPanelHead{key: "profiles", icon: "profile", title: a.text("profilesTitle"), tint: t.TextMuted}
	if a.managementIsCLI() {
		head.status = func() {
			switch {
			case read.cancel != nil:
				ui.Text(c, a.text("readingManagement")).FontSize(t.Rem(.85)).TextColor(t.TextMuted).Role(ui.RoleStatus)
			case read.failed:
				ui.Text(c, a.text("unavailable")).FontSize(t.Rem(.85)).TextColor(noticeColor(c, noticeWarning)).Role(ui.RoleStatus)
			}
		}
		head.actions = func() {
			managementIconAction(c.Key("profiles-reread"), "refresh", a.text("profilesReread")).
				Disabled(read.cancel != nil || busy || !a.canReadManagement()).OnClick(a.readProfiles)
		}
	}
	a.managementPanelOf(c, head, func() {
		if actions {
			actionButtonBase(c.Key(profileNewFocus), "add", a.text("profileNew"), true).AlignSelf(ui.Start).
				FocusBind(&a.managementFocusTarget, profileNewFocus).Disabled(busy || a.profileEdit != nil || a.profileReviewOpen()).
				OnClick(func() { a.openProfileEditor(nil) })
		}
		if read.unsupported && read.cancel == nil {
			ui.Text(c, a.text("profilesNeedNewerCLI")).FillWidth().FontSize(t.Rem(.85)).TextColor(noticeColor(c, noticeWarning)).Role(ui.RoleAlert)
		}
		if list == nil {
			if read.cancel == nil && !read.failed {
				managementEmptyState(c, a.text("notRead"))
			}
			return
		}
		if read.failed && !read.unsupported {
			ui.Text(c, a.text("profilesRetained")).FillWidth().FontSize(t.Rem(.85)).TextColor(noticeColor(c, noticeWarning))
			if !list.ObservedAt.IsZero() {
				a.managementReadingTime(c, list.ObservedAt)
			}
		}
		if len(list.Profiles) == 0 {
			managementEmptyState(c, a.text("profilesNone"))
			return
		}
		a.profileRows(c, list.Profiles, actions && !busy && a.profileEdit == nil && !a.profileReviewOpen())
		if !a.managementIsCLI() {
			ui.Text(c, a.text("profilesDemo")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		}
	})
}

// profileRows draws the profiles as table rows or cards.
func (a *App) profileRows(c *ui.Context, profiles []profileChoice, actions bool) {
	t := c.Theme()
	columns := []tableColumn{
		profileColName:     {title: a.text("profileColumnName")},
		profileColAccounts: {a.text("tableColumnAccount"), 1.4},
	}
	if a.profileEditsAvailable() {
		columns = append(columns, tableColumn{a.text("tableColumnActions"), 2})
	}
	cell := func(i, column int) {
		profile := profiles[i]
		switch column {
		case profileColName:
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
				ui.Text(c, profile.Name).MinWidth(0).MaxWidthPercent(100).FontSize(t.Rem(.9)).Bold().Selectable()
				if profile.Label != "" && profile.Label != profile.Name {
					ui.Text(c, profile.Label).MinWidth(0).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
				}
				if profile.Default {
					stateWord(c, a.text("profileDefault"), t.Text, false)
				}
			})
		case profileColAccounts:
			if len(profile.Accounts) == 0 {
				ui.Text(c, a.missingValue()).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
			}
			for _, tool := range slices.Sorted(maps.Keys(profile.Accounts)) {
				ui.Text(c, profileAccountLine(tool, profile.Accounts[tool])).MinWidth(0).FontSize(t.Rem(.85))
			}
		case profileColActions:
			ui.Row(c).FillWidth().Wrap().Gap(t.Space(1)).Children(func() {
				named := func(key string) string { return a.text(key) + a.separator() + profile.Name }
				actionButtonBase(c.Key(profileEditFocus(profile.Name)), "settings", a.text("profileEdit"), true).
					Label(named("profileEdit")).FocusBind(&a.managementFocusTarget, profileEditFocus(profile.Name)).
					Disabled(!actions).OnClick(func() { a.openProfileEditor(&profile) })
				defaultKey := "profileMakeDefault"
				if profile.Default {
					defaultKey = "profileClearDefault"
				}
				actionButtonBase(c.Key("profile-default:"+profile.Name), "check", a.text(defaultKey), true).
					Label(named(defaultKey)).Disabled(!actions).OnClick(func() { a.requestProfileDefault(profile) })
				actionButtonBase(c.Key("profile-delete:"+profile.Name), "delete", a.text("profileDelete"), true).
					Label(named("profileDelete")).Disabled(!actions).OnClick(func() { a.requestProfileRemove(profile) })
			})
		}
	}
	key := func(i int) string { return "profile-row:" + profiles[i].Name }
	if managementContentFits(c, profilesTableMinWidth) {
		readOnlyTable(c.Key("profiles-table"), a.text("profilesTitle"), columns, tableRows{
			count: len(profiles), key: key, lead: true, cell: cell,
		}).Padding(t.Space(1), 0).Background(t.Background).Radius(t.Radius)
		return
	}
	tableCardStack(c, "profiles-table").Label(a.text("profilesTitle")).Children(func() {
		for i := range profiles {
			tableCardFrame(c, key(i)).Children(func() {
				for column := range columns {
					tableCardPart(c, column, func() {
						if column == profileColAccounts {
							tableCardTitled(c, columns[column].title, func() { cell(i, column) })
							return
						}
						cell(i, column)
					})
				}
			})
		}
	})
}

// profileEditorView is the form that creates a profile or changes the
// accounts of one.
func (a *App) profileEditorView(c *ui.Context, edit *profileEditor) {
	t := c.Theme()
	busy := a.profileBusy() || a.mutationRunning()
	reviewing := a.profileOperation != nil
	title := a.text("profileCreateTitle")
	if !edit.create {
		title = fmt.Sprintf(a.text("profileEditTitle"), edit.name)
	}
	a.managementPanelOf(c, managementPanelHead{key: "profile-editor", icon: "profile", title: title, tint: t.Accent}, func() {
		if edit.create {
			name := edit.name
			ui.Field(c, a.text("profileName"), func() {
				field := ui.TextInput(c.Key("profile-name"), &name).FocusBind(&a.managementFocusTarget, profileEditorFocus).
					Placeholder(profileNameExample(a.profilesReading.list)).Tooltip(a.text("profileNameHint")).Disabled(busy || reviewing).
					OnChange(func() { edit.name = name })
				compactControl(c, field)
			}).FillWidth()
		}
		tools := a.profileEditorTools(edit)
		if len(tools) == 0 {
			managementEmptyState(c, a.text("profileNoTools"))
		} else {
			// The account choices share the width in a grid instead of a line each.
			// The grid is no wider than columns of 24 rem, so each choice stops
			// at that cap and a few choices in a wide window stay side by side.
			columns, gap := profileToolColumns(c, len(tools)), t.Space(2)
			ui.Grid(c.Key("profile-tools")).FillWidth().MaxWidth(float32(columns)*t.Rem(24) + float32(columns-1)*gap).
				Columns(columns).AlignItems(ui.Start).GapX(gap).GapY(t.Space(1)).
				Children(func() { a.profileToolFields(c, edit, tools, busy || reviewing) })
		}
		problem := a.profileEditProblem(edit)
		if problem != "" && !reviewing {
			ui.Text(c, a.text(problem)).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted).Role(ui.RoleStatus)
		}
		if reviewing {
			return
		}
		ui.Row(c).FillWidth().Wrap().Gap(t.Space(1)).Children(func() {
			check := ui.PrimaryButton(c.Key("profile-check"), a.text("profileCheck")).Disabled(busy || problem != "").OnClick(a.checkProfileEdit)
			if problem != "" {
				check.Description(a.text(problem))
			}
			ui.Button(c.Key("profile-cancel"), a.text("profileCancel")).Disabled(busy).OnClick(a.closeProfileEditor)
		})
	})
}

// profileToolFields draws one account choice per tool, as cells of the form's
// grid in tool order, so Tab still moves through them in that order.
func (a *App) profileToolFields(c *ui.Context, edit *profileEditor, tools []string, disabled bool) {
	for i, tool := range tools {
		options := append([]string{a.text("profileAccountNone")}, a.profileAccountOptions(edit, tool)...)
		choice := options[0]
		if edit.choice[tool] != "" {
			choice = edit.choice[tool]
		}
		ui.Field(c, tool, func() {
			field := ui.Select(c.Key("profile-tool:"+tool), &choice, options).Label(tool).
				Disabled(disabled).OnChange(func() {
				if choice == options[0] {
					edit.choice[tool] = ""
				} else {
					edit.choice[tool] = choice
				}
			})
			// The grid's cap keeps each column, and so the choice, at 24 rem.
			field.FillWidth().MinWidth(0)
			if i == 0 && !edit.create {
				field.FocusBind(&a.managementFocusTarget, profileEditorFocus)
			}
		}).FillWidth().MinWidth(0)
	}
}

// profileToolColumns is how many columns of about 16 rem fit the account
// choices: one in a narrow window, up to one per tool in a wide one.
func profileToolColumns(c *ui.Context, tools int) int {
	t := c.Theme()
	gap := t.Space(2)
	// The panel's padding takes the rest of the page's width.
	width := managementContentWidth(c) - 2*t.Space(2)
	return max(1, min(tools, int((width+gap)/(t.Rem(16)+gap))))
}

// profileNameExample is the name field's example: the first of side, alt and
// main that no listed profile has, or none when each is taken, so the example
// never reads as a name already entered.
func profileNameExample(list *profileList) string {
	for _, name := range []string{"side", "alt", "main"} {
		if _, taken := list.find(name); !taken {
			return name
		}
	}
	return ""
}

// profileOperationView is a change under review, being applied, or its outcome.
func (a *App) profileOperationView(c *ui.Context, op *profileOperation) {
	t := c.Theme()
	tint := t.Accent
	warning := noticeColor(c, noticeWarning)
	if op.state == profileCheckFailed || op.state == profileApplyStopped || op.state == profileApplyUnknown {
		tint = t.Warning
	}
	a.managementPanelOf(c, managementPanelHead{key: "profile-review", icon: "profile", title: a.text("profileReviewTitle"), tint: tint}, func() {
		body := func(text string) ui.Element {
			return ui.Text(c, text).FillWidth().FontSize(t.Rem(.85))
		}
		if op.changed && op.state == profileReview {
			body(a.text("profileReviewChanged")).TextColor(warning).Role(ui.RoleAlert)
		}
		for _, line := range a.profileSummary(op) {
			body(line)
		}
		switch op.state {
		case profileChecking:
			body(a.text("profileChecking")).TextColor(t.TextMuted).Role(ui.RoleStatus)
			return
		case profileCheckFailed:
			body(a.text(op.reason)).TextColor(warning).Role(ui.RoleAlert)
		case profileApplying:
			body(a.text("profileApplying")).TextColor(t.TextMuted).Role(ui.RoleStatus)
			return
		case profileApplied:
			body(a.text("profileApplied")).Role(ui.RoleStatus)
		case profileApplyStopped, profileApplyUnknown:
			body(fmt.Sprintf(a.text("profileStopped"), op.applied, len(op.steps)) + a.text(op.reason)).TextColor(warning).Role(ui.RoleAlert)
		case profileReview:
			a.profileImpact(c, op)
		}
		ui.Row(c).FillWidth().Wrap().Gap(t.Space(1)).Children(func() {
			if op.state == profileReview {
				ui.PrimaryButton(c.Key("profile-apply"), a.text(profileApplyKey(op))).FocusBind(&a.managementFocusTarget, profileReviewFocus).
					Disabled(a.mutationRunning()).OnClick(a.applyProfileOperation)
				ui.Button(c.Key("profile-review-cancel"), a.text("profileCancel")).OnClick(a.dismissProfileOperation)
				return
			}
			ui.Button(c.Key("profile-review-close"), a.text("profileClose")).FocusBind(&a.managementFocusTarget, profileReviewFocus).
				OnClick(a.dismissProfileOperation)
		})
	})
}

// profileApplyKey names the review's Apply button after the change it makes.
func profileApplyKey(op *profileOperation) string {
	switch {
	case op.kind == profileRemoveKind:
		return "profileDelete"
	case op.kind == profileDefaultKind:
		return "profileMakeDefault"
	case op.kind == profileClearKind:
		return "profileClearDefault"
	case op.create:
		return "profileApplyCreate"
	}
	return "profileApply"
}

// profileSummary says what the change is, a line per changed account. A
// change's accounts before it are the ones the check read in the list.
func (a *App) profileSummary(op *profileOperation) []string {
	switch op.kind {
	case profileRemoveKind:
		return []string{fmt.Sprintf(a.text("profileSummaryRemove"), op.name)}
	case profileDefaultKind:
		return []string{fmt.Sprintf(a.text("profileSummaryDefault"), op.name)}
	case profileClearKind:
		return []string{fmt.Sprintf(a.text("profileSummaryClear"), op.name)}
	}
	key := "profileSummaryEdit"
	if op.create {
		key = "profileSummaryCreate"
	}
	lines := []string{fmt.Sprintf(a.text(key), op.name)}
	none := a.text("profileAccountNone")
	for _, change := range op.changes {
		from, to := change.from, change.to
		if from == "" {
			from = none
		}
		if to == "" {
			to = none
		}
		lines = append(lines, fmt.Sprintf(a.text("profileChangeLine"), change.tool, from, to))
	}
	return lines
}

// profileImpact states what the check found the change does beyond the
// profile itself: a deleted profile and its companion settings, the bound
// projects it leaves with the kae pin that re-binds each, and the default.
func (a *App) profileImpact(c *ui.Context, op *profileOperation) {
	t := c.Theme()
	f := op.findings
	note := func(text string, warn bool) {
		color := t.Text
		if warn {
			color = noticeColor(c, noticeWarning)
		}
		ui.Text(c, text).FillWidth().FontSize(t.Rem(.85)).TextColor(color)
	}
	if op.kind == profileEditKind || op.kind == profileRemoveKind {
		if f.removesProfile && op.kind == profileEditKind {
			note(fmt.Sprintf(a.text("profileRemovesProfile"), op.name), true)
		}
		if len(f.companions) > 0 {
			note(fmt.Sprintf(a.text("profileCompanionsRemoved"), op.name, strings.Join(f.companions, ", ")), true)
		}
		pinProfile := op.name
		switch {
		case len(f.bound) > 0 && !f.removesProfile:
			note(fmt.Sprintf(a.text("profileBoundKeep"), op.name), true)
		case len(f.bound) > 0:
			note(a.text("profileBoundRemove"), true)
			pinProfile = "<profile>"
		case !f.boundIncomplete:
			note(fmt.Sprintf(a.text("profileBoundNone"), op.name), false)
		}
		if len(f.bound) > 0 {
			ui.Column(c.Key("profile-bound")).FillWidth().Gap(t.Space(.75)).Role(ui.RoleList).Label(a.text("profileBoundList")).Children(func() {
				for _, bound := range f.bound {
					command := bound.pinAgain(pinProfile)
					ui.Column(c.Key("profile-bound:" + bound.dir)).FillWidth().Gap(t.Space(.25)).Role(ui.RoleListItem).
						Label(bound.dir + a.separator() + command).Children(func() {
						ui.Text(c, bound.dir).FillWidth().FontSize(t.Rem(.8)).Selectable().Tooltip(bound.dir)
						ui.Text(c, command).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted).Selectable()
					})
				}
			})
		}
		if f.boundIncomplete {
			note(fmt.Sprintf(a.text("profileBoundIncomplete"), op.name), true)
		}
	}
	switch {
	case op.kind == profileDefaultKind:
		note(fmt.Sprintf(a.text("profileDefaultEffect"), op.name), false)
	case op.kind == profileClearKind:
		note(a.text("profileClearEffect"), false)
	case f.clearsDefault:
		note(fmt.Sprintf(a.text("profileClearsDefault"), op.name), true)
		note(a.text("profileClearEffect"), false)
	}
}
