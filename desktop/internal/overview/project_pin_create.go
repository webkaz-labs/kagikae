package overview

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

// Focus keys of the first binding on the Project page.
const (
	pinCreateOpenFocus    = "pin-create-open"
	pinCreateProfileFocus = "pin-create-profile"
	pinCreateCheckFocus   = "pin-create-check"
	pinCreateApplyFocus   = "pin-create-apply"
	pinCreateStatusFocus  = "pin-create-status"
)

// The readings of the bindings after a first binding's apply.
const (
	pinCreateReadBound   = "bound"
	pinCreateReadDiffers = "differs"
	pinCreateReadAbsent  = "absent"
)

// projectPinCreate is the first binding of a folder with no binding of its
// own: the form's choices, the plan a check read and the apply's outcome.
// Desktop writes nothing itself; the CLI previews and applies.
type projectPinCreate struct {
	// directory is the selected folder the form was opened for.
	directory     string
	profile, mode string
	// cancel ends the check in flight.
	cancel context.CancelFunc
	// plan is the checked plan of planFor; nil until a check gives one.
	plan    *pinCreatePlan
	planFor pinCreateRequest
	// problem is the message key of why there is no plan: a check that gave
	// none, or a refused apply that returned to the form.
	problem string
	// writesOpen opens the confirmation's list of the paths kae writes,
	// closed for each new plan.
	writesOpen bool
	applying   bool
	// outcome is the apply's result for applied, not_bound and indeterminate,
	// of request; readback is what the bindings read after it show.
	outcome  *pinCreateOutcome
	request  pinCreateRequest
	recorded string
	readback string
}

func (p *projectPinCreate) choice() pinCreateRequest {
	return pinCreateRequest{directory: p.directory, profile: p.profile, mode: p.mode}
}

// forProject reports whether p belongs to the selected folder, under the path
// the page chose or the one the CLI recorded.
func (p *projectPinCreate) forProject(project string) bool {
	return p != nil && project != "" && (p.directory == project || p.recorded == project)
}

// pinCreateOffered reports whether the selected folder can be bound here: a
// connected CLI, a reading for the selected folder that lists no binding of it,
// and a folder that opens.
func (a *App) pinCreateOffered(result *managementResult) bool {
	return a.live && a.managementIsCLI() && a.Switcher != nil && a.Reader != nil && a.Publish != nil &&
		absolutePath(a.Project) && result != nil && result.Scope.Project == a.Project &&
		(result.PinsState == "available" || result.PinsState == "partial") && result.folderProblem == "" &&
		!slices.ContainsFunc(result.Pins, func(pin binding) bool { return pin.Directory == a.Project })
}

// openPinCreate opens the form for the selected folder with Shared chosen
// and reads the profile list again.
func (a *App) openPinCreate() {
	if a.mutationRunning() || !absolutePath(a.Project) {
		return
	}
	a.pinCreate = &projectPinCreate{directory: a.Project, mode: "shared"}
	a.profilesReading.stale = true
	a.managementFocusTarget = pinCreateProfileFocus
}

// closePinCreate closes the form or a finished outcome.
func (a *App) closePinCreate() {
	create := a.pinCreate
	if create == nil || create.applying {
		return
	}
	if create.cancel != nil {
		create.cancel()
	}
	a.pinCreate = nil
	a.managementFocusTarget = pinCreateOpenFocus
}

// reopenPinCreate returns a finished outcome that bound nothing to the form,
// with its choices kept, for a new check.
func (a *App) reopenPinCreate() {
	create := a.pinCreate
	if create == nil || create.applying || create.outcome == nil {
		return
	}
	create.outcome, create.readback, create.problem = nil, "", ""
	a.managementFocusTarget = pinCreateCheckFocus
}

// invalidatePinCreatePlan discards the checked plan and a check in flight,
// keeping the form's choices. A change of folder, profile or mode, and a new
// reading of the bindings or the profiles, make the plan stale.
func (a *App) invalidatePinCreatePlan() {
	create := a.pinCreate
	if create == nil || create.applying {
		return
	}
	if create.cancel != nil {
		create.cancel()
		create.cancel = nil
	}
	create.plan = nil
	if a.managementFocusTarget == pinCreateApplyFocus {
		a.managementFocusTarget = pinCreateCheckFocus
	}
}

// dropPinCreateFor drops the first binding of another folder than project.
func (a *App) dropPinCreateFor(project string) {
	if create := a.pinCreate; create != nil && !create.applying && !create.forProject(project) {
		if create.cancel != nil {
			create.cancel()
		}
		a.pinCreate = nil
	}
}

func (a *App) choosePinCreateProfile(profile string) {
	if create := a.pinCreate; create != nil && !create.applying && create.profile != profile {
		a.invalidatePinCreatePlan()
		create.profile, create.problem = profile, ""
	}
}

func (a *App) choosePinCreateMode(mode string) {
	if create := a.pinCreate; create != nil && !create.applying && create.mode != mode {
		a.invalidatePinCreatePlan()
		create.mode, create.problem = mode, ""
	}
}

// pinCreateBusy reports what keeps a check or an apply from starting.
func (a *App) pinCreateBusy() bool {
	return a.closed || a.mutationRunning() || a.collectionBusy || a.managementLoading || a.profilesReading.cancel != nil
}

func (a *App) canCheckPinCreate() bool {
	create := a.pinCreate
	if create == nil || create.applying || create.outcome != nil || create.cancel != nil || a.pinCreateBusy() ||
		a.managementSection != managementProject || a.Project != create.directory || a.Reader == nil || a.Publish == nil {
		return false
	}
	_, found := a.profilesReading.list.find(create.profile)
	return found && create.choice().eligible()
}

// checkPinCreate reads the plan of the form's choice with the CLI's preview.
func (a *App) checkPinCreate() {
	if !a.canCheckPinCreate() {
		return
	}
	create := a.pinCreate
	request := create.choice()
	ctx, cancel := context.WithCancel(context.Background())
	create.cancel, create.plan, create.problem = cancel, nil, ""
	reader, publish := a.Reader, a.Publish
	go func() {
		plan, problem := reader.previewPinCreate(ctx, request)
		publish(func() {
			defer cancel()
			if a.pinCreate != create || create.cancel == nil || ctx.Err() != nil {
				return
			}
			create.cancel = nil
			if create.choice() != request || a.Reader != reader {
				return
			}
			if problem != "" {
				create.problem = problem
				return
			}
			create.plan, create.planFor, create.writesOpen = &plan, request, false
		})
	}()
}

func (a *App) canApplyPinCreate() bool {
	create := a.pinCreate
	return create != nil && !create.applying && create.outcome == nil && create.cancel == nil && create.plan != nil &&
		create.planFor == create.choice() && !a.pinCreateBusy() && !a.loading && !a.failed &&
		a.managementSection == managementProject && a.managementIsCLI() && a.Project == create.directory &&
		a.Switcher != nil && a.Publish != nil
}

// applyPinCreate binds the folder as the plan was reviewed, passing the
// plan's digest to the guarded apply.
func (a *App) applyPinCreate() bool {
	if !a.canApplyPinCreate() {
		return false
	}
	create := a.pinCreate
	request, plan := create.planFor, *create.plan
	create.applying, create.plan, create.problem = true, nil, ""
	a.managementFocusTarget = pinCreateStatusFocus
	switcher := a.Switcher
	var outcome pinCreateOutcome
	a.startProjectWrite(func() {
		outcome = switcher.applyPinCreate(context.Background(), request, plan)
	}, func() {
		create.applying = false
		if outcome.state == pinCreateOutcomeRefused {
			// Nothing was written: back to the form to check again.
			create.problem = outcome.reason
			a.managementFocusTarget = pinCreateCheckFocus
			if a.managementSection == managementProject {
				a.readManagement()
			}
			return
		}
		create.outcome, create.request, create.recorded, create.readback = &outcome, request, plan.directory, ""
		if a.managementSection == managementProject {
			a.readManagement()
		}
	})
	return true
}

// recordPinCreateReadback compares a reading of the bindings after the apply
// with the binding it asked for. A partial reading without the folder settles
// nothing.
func (a *App) recordPinCreateReadback(result *managementResult) {
	create := a.pinCreate
	if create == nil || create.outcome == nil || !create.forProject(result.Scope.Project) {
		return
	}
	row := result.exactBinding(create.recorded)
	switch {
	case row != nil && row.Profile == create.request.profile && row.Mode == create.request.mode:
		create.readback = pinCreateReadBound
	case row != nil || slices.ContainsFunc(result.Pins, func(pin binding) bool { return pin.Directory == create.recorded }):
		create.readback = pinCreateReadDiffers
	case result.PinsState == "available":
		create.readback = pinCreateReadAbsent
	}
}

// projectPinCreateStatus is the apply in progress and its outcome, in one
// status region for the folder.
func (a *App) projectPinCreateStatus(c *ui.Context) {
	create := a.pinCreate
	if !create.forProject(a.Project) || !create.applying && create.outcome == nil {
		return
	}
	t := c.Theme()
	warning := noticeColor(c, noticeWarning)
	lines, warn, reopen := a.pinCreateStatusLines(create)
	tint := t.Accent
	if warn {
		tint = t.Warning
	}
	title := a.text("pinCreateStatusTitle")
	if create.outcome != nil && create.outcome.state == pinCreateOutcomeApplied && create.readback == pinCreateReadBound {
		title = a.text("pinCreateBound")
	}
	a.managementPanelOf(c, managementPanelHead{key: "pin-create-status", icon: "folder", title: title, tint: tint}, func() {
		ui.Column(c.Key("pin-create-status-region")).FillWidth().Gap(t.Space(.75)).Role(ui.RoleStatus).Children(func() {
			for i, line := range lines {
				text := ui.Text(c, line).FillWidth().FontSize(t.Rem(.85))
				if i == 0 {
					text.Bold().Focusable().FocusBind(&a.managementFocusTarget, pinCreateStatusFocus)
					if warn {
						text.TextColor(warning)
					}
				}
			}
		})
		if create.applying {
			return
		}
		ui.Row(c).FillWidth().Wrap().Gap(t.Space(1)).Children(func() {
			if reopen {
				ui.PrimaryButton(c.Key("pin-create-recheck"), a.text("pinCreateRecheck")).OnClick(a.reopenPinCreate)
			}
			ui.Button(c.Key("pin-create-status-close"), a.text("pinCreateClose")).OnClick(a.closePinCreate)
		})
	})
}

// pinCreateStatusLines are the outcome's lines, the first its headline; warn
// colors it and reopen offers a new check.
func (a *App) pinCreateStatusLines(create *projectPinCreate) (lines []string, warn, reopen bool) {
	if create.applying {
		return []string{a.text("pinCreateApplying")}, false, false
	}
	request, outcome := create.request, create.outcome
	mode := a.text("bindingMode:" + request.mode)
	target := fmt.Sprintf(a.text("pinCreateRequested"), create.recorded, request.profile, mode)
	switch {
	case outcome.state == pinCreateOutcomeApplied && create.readback == pinCreateReadBound:
		lines = []string{fmt.Sprintf(a.text("pinCreateBoundTarget"), create.recorded, request.profile, mode)}
		switch outcome.gitExclude {
		case "recorded":
			lines = append(lines, a.text("pinCreateGitRecorded"))
		case "not_recorded":
			lines = append(lines, a.text("pinCreateGitNotRecorded"))
		}
		lines = append(lines, a.text("pinCreateSessions"), a.text("pinCreateTrust"))
	case outcome.state == pinCreateOutcomeApplied && create.readback == "":
		lines = []string{a.text("pinCreateAppliedReading"), target}
	case outcome.state == pinCreateOutcomeApplied:
		lines, warn = []string{a.text("pinCreateAppliedMissing"), target}, true
	case outcome.state == pinCreateOutcomeNotBound:
		lines, warn, reopen = []string{a.text("pinCreateNotBoundHeadline"), a.text("pinCreateNotBoundLeft")}, true, true
	case create.readback == "":
		lines, warn = []string{a.text("pinCreateUnknownReading"), target}, true
	case create.readback == pinCreateReadBound:
		lines, warn = []string{a.text("pinCreateUnknownBound"), target}, true
	case create.readback == pinCreateReadDiffers:
		// The folder has another binding now: a new one is not offered.
		lines, warn = []string{a.text("pinCreateUnknownDiffers"), target}, true
	default:
		lines, warn, reopen = []string{a.text("pinCreateUnknownAbsent"), target}, true, true
	}
	if outcome.warning {
		lines = append(lines, a.text("pinPreviewWarning"))
	}
	return lines, warn, reopen
}

// projectPinCreateView offers the first binding for a folder with no binding
// of its own and draws the form and the confirmation.
func (a *App) projectPinCreateView(c *ui.Context, result *managementResult) {
	if !a.pinCreateOffered(result) {
		return
	}
	create := a.pinCreate
	if create.forProject(a.Project) && (create.applying || create.outcome != nil) {
		return
	}
	if !create.forProject(a.Project) {
		hint := a.text("pinCreateOfferHelp")
		actionButtonBase(c.Key(pinCreateOpenFocus), "add", a.text("pinCreateOffer"), true).AlignSelf(ui.Start).
			Description(hint).Tooltip(hint).FocusBind(&a.managementFocusTarget, pinCreateOpenFocus).
			Disabled(a.mutationRunning()).HandleInput(ignoreRepeatedActivation).OnClick(a.openPinCreate)
		return
	}
	a.ensureProfilesRead(c)
	t := c.Theme()
	a.managementPanelOf(c, managementPanelHead{key: "pin-create", icon: "folder", title: a.text("pinCreateTitle"), tint: t.Accent}, func() {
		ui.Text(c, create.directory).FillWidth().FontSize(t.Rem(.85)).Selectable().Tooltip(create.directory)
		a.pinCreateProfileField(c, create)
		a.pinCreateModeField(c, create)
		if create.problem != "" {
			ui.Text(c.Key([2]string{"pin-create-problem", create.problem}), a.text(create.problem)).FillWidth().FontSize(t.Rem(.85)).
				TextColor(noticeColor(c, noticeWarning)).Role(ui.RoleAlert)
		}
		if create.plan != nil {
			a.pinCreateReview(c, create, *create.plan)
		}
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
			if create.plan != nil {
				description := fmt.Sprintf(a.text("pinCreateTarget"), create.plan.directory, create.planFor.profile, a.text("bindingMode:"+create.planFor.mode))
				ui.PrimaryButton(c.Key(pinCreateApplyFocus), a.text("pinCreateApply")).Description(description).Tooltip(description).
					FocusBind(&a.managementFocusTarget, pinCreateApplyFocus).Disabled(!a.canApplyPinCreate()).
					HandleInput(ignoreRepeatedActivation).OnClick(func() { a.applyPinCreate() })
			}
			if create.cancel != nil {
				ui.Text(c.Key(pinCreateCheckFocus), a.text("pinCreateChecking")).FontSize(t.Rem(.85)).Role(ui.RoleStatus).
					Focusable().FocusBind(&a.managementFocusTarget, pinCreateCheckFocus)
			} else {
				label := a.text("pinCreateCheck")
				if create.plan != nil {
					label = a.text("pinCreateRecheck")
				}
				check := actionButton(c.Key(pinCreateCheckFocus), "refresh", label, true).
					FocusBind(&a.managementFocusTarget, pinCreateCheckFocus).Disabled(!a.canCheckPinCreate()).
					HandleInput(ignoreRepeatedActivation).OnClick(a.checkPinCreate)
				if create.plan == nil {
					check.Background(t.Accent.Alpha(.14)).TextColor(t.Accent)
				}
			}
			ui.Button(c.Key("pin-create-cancel"), a.text("pinCreateCancel")).OnShortcut(0, ui.KeyEscape, a.closePinCreate).
				OnClick(a.closePinCreate)
		})
	})
}

// pinCreateProfileField chooses the profile from the list the Profiles page
// reads, with its accounts below.
func (a *App) pinCreateProfileField(c *ui.Context, create *projectPinCreate) {
	t := c.Theme()
	read := &a.profilesReading
	note := func(key string, warn bool) {
		text := ui.Text(c, a.text(key)).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted).Role(ui.RoleStatus)
		if warn {
			text.TextColor(noticeColor(c, noticeWarning))
		}
	}
	switch {
	case read.cancel != nil && read.list == nil:
		note("pinCreateProfilesReading", false)
		return
	case read.unsupported:
		note("pinCreateProfilesUnsupported", true)
		return
	case read.list == nil:
		note("pinCreateProfilesFailed", true)
		actionButton(c.Key("pin-create-profiles-reread"), "refresh", a.text("profilesReread"), true).AlignSelf(ui.Start).
			Disabled(!a.canReadManagement()).OnClick(a.readProfiles)
		return
	case len(read.list.Profiles) == 0:
		note("pinCreateNoProfiles", false)
		return
	}
	options := make([]string, 0, len(read.list.Profiles))
	for _, profile := range read.list.Profiles {
		options = append(options, profile.Name)
	}
	selected := create.profile
	if !slices.Contains(options, selected) {
		selected = a.text("pinCreateProfileChoose")
	}
	ui.Field(c, a.text("pinCreateProfile"), func() {
		field := ui.Select(c.Key(pinCreateProfileFocus), &selected, options).Label(a.text("pinCreateProfile")).
			FocusBind(&a.managementFocusTarget, pinCreateProfileFocus).Disabled(create.cancel != nil).
			OnChange(func() { a.choosePinCreateProfile(selected) })
		compactControl(c, field)
	}).FillWidth()
	if profile, ok := read.list.find(create.profile); ok {
		line := fmt.Sprintf(a.text("pinCreateProfileAccounts"), a.accountsLine(profile.Accounts))
		if profile.Label != "" {
			line = profile.Label + a.separator() + line
		}
		ui.Text(c, line).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
}

// pinCreateModeField chooses Shared or Isolated; the tree mode is not offered.
func (a *App) pinCreateModeField(c *ui.Context, create *projectPinCreate) {
	t := c.Theme()
	modes := [...]string{"shared", "isolated"}
	selected := 0
	if create.mode == "isolated" {
		selected = 1
	}
	labels := [...]string{a.text("pinCreateModeShared"), a.text("pinCreateModeIsolated")}
	parts := ui.SegmentedBase(c.Key("pin-create-mode"), &selected, len(modes))
	choiceTrack(c, parts.Track.Label(a.text("pinCreateMode"))).AlignSelf(ui.Start).
		OnChange(func() { a.choosePinCreateMode(modes[selected]) }).Children(func() {
		for i, label := range labels {
			choiceOption(c, parts.Segment(i).Label(label).Disabled(create.cancel != nil), label, i == selected)
		}
	})
	ui.Text(c, a.text("pinCreateModeHelp:"+create.mode)).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
}

// pinCreateReview is the confirmation of a checked plan.
func (a *App) pinCreateReview(c *ui.Context, create *projectPinCreate, plan pinCreatePlan) {
	t := c.Theme()
	line := func(text string) ui.Element { return ui.Text(c, text).FillWidth().FontSize(t.Rem(.85)) }
	muted := func(text string) ui.Element { return line(text).FontSize(t.Rem(.8)).TextColor(t.TextMuted) }
	heading := func(text string) { ui.Text(c, text).FillWidth().FontSize(t.Rem(.85)).Bold() }
	ui.Column(c.Key([3]string{"pin-create-review", plan.directory, plan.digest})).FillWidth().Gap(t.Space(1)).
		Padding(t.Space(2)).Radius(t.Radius).Background(t.Surface).Children(func() {
		summary := fmt.Sprintf(a.text("pinCreateTarget"), plan.directory, plan.profile, a.text("bindingMode:"+plan.mode))
		ui.Column(c.Key("pin-create-review-notice")).FillWidth().Role(ui.RoleLog).Children(func() {
			ui.Text(c.Key(plan.digest), a.text("pinCreateReviewTitle")).Bold().Label(a.text("pinCreateReviewTitle") + a.separator() + summary)
		})
		// The form shows the folder just above; the line names the rest, and
		// the full sentence stays in the tooltip and the heading's name.
		line(fmt.Sprintf(a.text("pinCreateTargetShort"), plan.profile, a.text("bindingMode:"+plan.mode))).Tooltip(summary)
		if plan.directory != create.directory {
			// The summary line no longer names the folder, so this line says
			// under which path kae records the folder chosen under another.
			shown, full := a.pinCreateRecordedLine(create.directory, plan.directory)
			ui.Column(c).FillWidth().Role(ui.RoleGroup).Label(full).Tooltip(plan.directory).
				Children(func() { muted(shown).Selectable().AccessHidden(true) })
		}
		if above := plan.above; above != nil {
			profile := above.profile
			if profile == "" {
				profile = a.text("pinPreviewAdHoc")
			}
			parts := []string{profile}
			if above.mode != "" {
				parts = append(parts, a.text("bindingMode:"+above.mode))
			}
			if len(above.accounts) > 0 {
				parts = append(parts, a.accountsLine(above.accounts))
			}
			line(fmt.Sprintf(a.text("pinCreateAbove"), above.directory, strings.Join(parts, a.separator()))).Selectable()
		} else {
			line(a.text("pinCreateNoAbove"))
		}
		heading(a.text("pinCreateToolsHeading"))
		for _, tool := range plan.tools {
			if hiddenTools[tool.tool] {
				continue
			}
			ui.Column(c.Key("pin-create-tool:" + tool.tool)).FillWidth().Gap(t.Space(.25)).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
					providerMark(c, tool.tool, 16)
					line(a.pinCreateToolText(tool)).Grow(1).MinWidth(0)
				})
				bound := tool.result == pinCreateBind || tool.result == pinCreateNoSavedLogin
				if bound && tool.now.directory == "" {
					// Only a tool on the global selection has a now that its line does not name.
					muted(a.text("pinCreateNowGlobal"))
				}
				if tool.result == pinCreateNoSavedLogin {
					line(a.text("pinCreateNoLoginNote")).TextColor(noticeColor(c, noticeWarning))
				}
				if tool.store != "" {
					muted(a.text("pinCreateStore:" + tool.store))
				}
			})
		}
		if len(plan.companionEnv) > 0 {
			line(fmt.Sprintf(a.text("pinPreviewCompanions"), strings.Join(plan.companionEnv, a.listComma())))
		} else {
			line(a.text("pinPreviewNoCompanions"))
		}
		for _, kept := range plan.companionKept {
			line(fmt.Sprintf(a.text("pinCreateCompanionKept"), kept.name, kept.directory)).TextColor(noticeColor(c, noticeWarning))
		}
		switch plan.gitExclude {
		case "will_record":
			shown, full := a.pinCreateGitLine(plan.gitFile)
			ui.Column(c).FillWidth().Role(ui.RoleGroup).Label(full).Tooltip(plan.gitFile).
				Children(func() { line(shown).Selectable().AccessHidden(true) })
		case "no_repository":
			line(a.text("pinCreateGitNoRepository"))
		default:
			line(a.text("pinCreateGitUnknown")).TextColor(noticeColor(c, noticeWarning))
		}
		line(a.text("pinCreateSessions"))
		line(a.text("pinCreateTrust"))
		if plan.warning {
			line(a.text("pinPreviewWarning")).TextColor(noticeColor(c, noticeWarning))
		}
		a.pinCreateWrites(c, create, plan)
	})
}

// pinCreateWrites is the list of the paths the apply writes, under a
// disclosure closed at first: the review leads with what changes. A path
// inside the folder is shown from the folder and one under the home as ~/…;
// the full path stays in the tooltip and the accessible name.
func (a *App) pinCreateWrites(c *ui.Context, create *projectPinCreate, plan pinCreatePlan) {
	t := c.Theme()
	a.sessionDisclosure(c, "pin-create-writes-details", fmt.Sprintf(a.text("pinCreateWritesDetails"), len(plan.writes)), &create.writesOpen)
	if !create.writesOpen {
		return
	}
	ui.Column(c.Key("pin-create-writes")).FillWidth().Gap(t.Space(.5)).Role(ui.RoleList).Label(a.text("pinCreateWrites")).Children(func() {
		for i, write := range plan.writes {
			kind := a.text("pinCreateWrite:" + write.kind)
			shown := homeShortPath(write.path, a.home)
			if relative, inside := strings.CutPrefix(write.path, plan.directory+string(filepath.Separator)); inside {
				shown = relative
			}
			ui.Column(c.Key([2]any{"pin-create-write", i})).FillWidth().Role(ui.RoleListItem).Label(kind + a.separator() + write.path).Children(func() {
				ui.Text(c, kind).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
				ui.Text(c, shown).FillWidth().FontSize(t.Rem(.8)).Selectable().Tooltip(write.path)
			})
		}
	})
}

// pinCreateRecordedLine says under which path kae records the folder chosen
// under another spelling: shown with both paths under the home written from
// it, full with the absolute paths for the accessible name.
func (a *App) pinCreateRecordedLine(chosen, recorded string) (shown, full string) {
	return fmt.Sprintf(a.text("pinCreateRecordedPath"), homeShortPath(chosen, a.home), homeShortPath(recorded, a.home)),
		fmt.Sprintf(a.text("pinCreateRecordedPath"), chosen, recorded)
}

// pinCreateGitLine says where Git records the exclusion: shown with a file
// under the home written from it, full with the absolute path for the
// accessible name.
func (a *App) pinCreateGitLine(file string) (shown, full string) {
	return fmt.Sprintf(a.text("pinCreateGitWill"), homeShortPath(file, a.home)), fmt.Sprintf(a.text("pinCreateGitWill"), file)
}

// homeShortPath writes home as ~ and a path under it as ~/… for display, as
// the CLI's adapter.DisplayPath does; other paths, and every path when home
// is unknown, stay as they are.
func homeShortPath(path, home string) string {
	home = strings.TrimSuffix(home, string(filepath.Separator))
	if home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if rest, under := strings.CutPrefix(path, home+string(filepath.Separator)); under {
		return "~" + string(filepath.Separator) + rest
	}
	return path
}

// pinCreateToolText says what the binding does for tool, naming the binding
// above a tool leaves or replaces.
func (a *App) pinCreateToolText(tool pinCreateTool) string {
	above := filepath.Base(tool.now.directory)
	switch {
	case tool.result == pinCreateKeptAbove:
		return fmt.Sprintf(a.text("pinCreateToolKept"), tool.tool, above, tool.now.account)
	case tool.result == pinCreateNotSupported && tool.now.directory != "":
		return fmt.Sprintf(a.text("pinCreateToolNotSupportedAbove"), tool.tool, above, tool.now.account)
	case tool.result == pinCreateNotSupported:
		return fmt.Sprintf(a.text("pinCreateToolNotSupportedGlobal"), tool.tool)
	case tool.now.directory != "":
		return fmt.Sprintf(a.text("pinCreateToolReplace"), tool.tool, above, tool.now.account, tool.account)
	}
	return fmt.Sprintf(a.text("pinCreateToolBind"), tool.tool, tool.account)
}

// accountsLine writes accounts as tool / account pairs in tool order.
func (a *App) accountsLine(accounts map[string]string) string {
	pairs := make([]string, 0, len(accounts))
	for _, tool := range shownTools(accounts) {
		pairs = append(pairs, profileAccountLine(tool, accounts[tool]))
	}
	if len(pairs) == 0 && len(accounts) > 0 {
		return a.missingValue()
	}
	return strings.Join(pairs, a.listComma())
}
