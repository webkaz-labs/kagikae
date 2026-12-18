package overview

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo/ui"
)

// companionsTableMinWidth is the content width the companion table needs at
// standard text size; narrower windows and larger text stack rows as cards.
const companionsTableMinWidth = 560

// The columns of the companion table.
const (
	companionColDirectory = iota
	companionColGit
	companionColGH
)

// demoCompanions is the synthetic reading Demo shows.
func (a *App) demoCompanions() *companionList {
	home := a.home
	if home == "" {
		home = filepath.Join(string(filepath.Separator), "Users", "you")
	}
	code := filepath.Join(home, "code")
	kaeGit := filepath.Join(home, ".local", "share", "kagikae", "companion", "main", "git", "config")
	dotfiles := filepath.Join(code, "mise.toml")
	kae := func(value, file string) companionValue {
		return companionValue{Value: value, Source: "kae", File: file, Bound: value}
	}
	return &companionList{Directories: []companionDirectory{
		{
			Directory: filepath.Join(code, "main-app"), Profile: "main", Mise: "applied", GitState: "read",
			Author:    companionPerson{Name: kae("main", kaeGit), Email: kae("you@example.com", kaeGit)},
			Committer: companionPerson{Name: kae("main", kaeGit), Email: kae("you@example.com", kaeGit)},
			Login:     companionValue{Value: "main", Source: "kae", Variable: "GH_TOKEN", File: filepath.Join(code, "main-app", ".config", "mise", "conf.d", "kagikae.toml"), Bound: "main"},
		},
		{
			Directory: filepath.Join(code, "side-project"), Profile: "side", Mise: "applied", GitState: "read",
			Author: companionPerson{
				Name:  companionValue{Value: "main", Source: "other", Variable: "GIT_AUTHOR_NAME", File: dotfiles, Bound: "side"},
				Email: companionValue{Value: "you@example.com", Source: "other", Variable: "GIT_AUTHOR_EMAIL", File: dotfiles},
			},
			Committer: companionPerson{
				Name:  companionValue{Value: "main", Source: "other", Variable: "GIT_COMMITTER_NAME", File: dotfiles, Bound: "side"},
				Email: companionValue{Value: "you@example.com", Source: "other", Variable: "GIT_COMMITTER_EMAIL", File: dotfiles},
			},
			Login: companionValue{Value: "side", Source: "other", Variable: "GH_CONFIG_DIR", File: filepath.Join(home, ".config", "gh-side", "hosts.yml")},
		},
		{
			Directory: filepath.Join(code, "side-project-wt1"), Profile: "side", Mise: "untrusted", GitState: "read",
			Author:    companionPerson{Name: companionValue{Source: "unset"}, Email: companionValue{Source: "unset"}},
			Committer: companionPerson{Name: companionValue{Source: "unset"}, Email: companionValue{Source: "unset"}},
			Login:     companionValue{Source: "unset"},
		},
	}}
}

// managementCompanionsView is the Companions page: a reading only, with no
// change of its own.
func (a *App) managementCompanionsView(c *ui.Context) {
	if !a.managementIsCLI() {
		a.companionsPanel(c, a.demoCompanions())
		return
	}
	if a.Reader == nil {
		managementEmptyState(c, a.text("managementUnconnected"))
		return
	}
	a.companionsPanel(c, a.companionsReading.list)
}

func (a *App) companionsPanel(c *ui.Context, list *companionList) {
	t := c.Theme()
	read := &a.companionsReading
	head := managementPanelHead{key: "companions", icon: "key", title: a.text("companionsTitle"), tint: t.TextMuted}
	// Until a first reading succeeds the body's read action is the only one;
	// firstRead is the body's state for that, while no read is running.
	firstRead := list == nil && read.cancel == nil
	if a.managementIsCLI() {
		head.status = func() {
			switch {
			case read.cancel != nil:
				ui.Text(c, a.text("readingManagement")).FontSize(t.Rem(.85)).TextColor(t.TextMuted).Role(ui.RoleStatus)
			case read.failed && !firstRead:
				ui.Text(c, a.text("unavailable")).FontSize(t.Rem(.85)).TextColor(noticeColor(c, noticeWarning)).Role(ui.RoleStatus)
			}
		}
		if list != nil {
			head.actions = func() {
				managementIconAction(c.Key("companions-reread"), "refresh", a.text("companionsReread")).
					Disabled(read.cancel != nil || !a.canReadManagement()).OnClick(a.readCompanions)
			}
		}
	}
	a.managementPanelOf(c, head, func() {
		ui.Text(c, a.text("companionsLead")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
		if read.unsupported && read.cancel == nil {
			ui.Text(c, a.text("companionsNeedNewerCLI")).FillWidth().FontSize(t.Rem(.85)).TextColor(noticeColor(c, noticeWarning)).Role(ui.RoleAlert)
		}
		if firstRead {
			a.companionsUnread(c)
			return
		}
		if list == nil {
			return
		}
		if read.failed && !read.unsupported {
			ui.Text(c, a.text("companionsRetained")).FillWidth().FontSize(t.Rem(.85)).TextColor(noticeColor(c, noticeWarning))
		}
		if len(list.Directories) == 0 {
			managementEmptyState(c, a.text("companionsNone"))
			return
		}
		a.companionRows(c, list.Directories)
		a.companionSources(c, list.Directories)
		if !list.ObservedAt.IsZero() {
			a.managementReadingTime(c, list.ObservedAt)
		}
		if !a.managementIsCLI() {
			ui.Text(c, a.text("companionsDemo")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		}
	})
}

// companionsUnread is the page before its first reading, or after a first
// reading failed: reading runs each bound folder's mise configs, so it waits
// for the read action.
func (a *App) companionsUnread(c *ui.Context) {
	t := c.Theme()
	read := &a.companionsReading
	ui.Column(c.Key("companions-unread")).FillWidth().Gap(t.Space(.75)).AlignItems(ui.Start).Children(func() {
		switch {
		case read.unsupported:
			// The body already asks for a newer CLI.
		case read.failed:
			ui.Text(c, a.text("companionsReadFailed")).FillWidth().FontSize(t.Rem(.85)).TextColor(noticeColor(c, noticeWarning)).Role(ui.RoleAlert)
		default:
			ui.Text(c, a.text("companionsUnread")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
		}
		actionButton(c.Key("companions-read"), "refresh", a.text("companionsRead"), true).
			Disabled(!a.canReadManagement()).OnClick(a.readCompanions)
	})
}

// companionSourceKey is the catalog key of a source's word.
func companionSourceKey(source string) string {
	switch source {
	case "kae":
		return "companionSourceKae"
	case "other":
		return "companionSourceOther"
	default:
		return "companionSourceUnset"
	}
}

// companionSourceChip draws a source as a short word in a quiet frame. The
// three words are told apart by their words, not by an alarm color: the page
// does not judge which source is right.
func (a *App) companionSourceChip(c *ui.Context, source string) {
	t := c.Theme()
	chip := ui.Box(c).Shrink(0).Padding(t.Space(.125), t.Space(.75)).Radius(t.Radius)
	color := t.Text
	switch {
	case c.Preferences().HighContrast:
		chip.Border(1, t.Text)
	case source == "kae":
		chip.Background(t.Accent.Alpha(.14))
	case source == "other":
		chip.Border(1, t.Border)
	default:
		color = t.TextMuted
		chip.Border(1, t.Border.Alpha(.6))
	}
	chip.Children(func() {
		ui.Text(c, a.text(companionSourceKey(source))).SingleLine().FontSize(t.Rem(.72)).TextColor(color)
	})
}

// companionValueLine draws a value followed by its source word, and beneath it
// what the binding sets when that differs.
func (a *App) companionValueLine(c *ui.Context, value string, v companionValue, overridden string) {
	t := c.Theme()
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(.75)).Children(func() {
		if value != "" {
			ui.Text(c, value).MinWidth(0).FontSize(t.Rem(.85)).Selectable()
		}
		a.companionSourceChip(c, v.Source)
	})
	if overridden != "" {
		ui.Text(c, fmt.Sprintf(a.text("companionBound"), overridden)).MinWidth(0).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
	}
}

// companionPersonLine draws an author or committer: one line when name and
// email share a source, else one line each, as kae companion show prints it.
// What the binding sets follows only for the parts another source overrides.
func (a *App) companionPersonLine(c *ui.Context, prefix string, p companionPerson) {
	if p.Name.Source == p.Email.Source {
		a.companionValueLine(c, prefix+joinNameEmail(p.Name.Value, p.Email.Value), p.Name,
			joinNameEmail(p.Name.overriddenBound(), p.Email.overriddenBound()))
		return
	}
	a.companionValueLine(c, prefix+p.Name.Value, p.Name, p.Name.overriddenBound())
	a.companionValueLine(c, prefix+joinNameEmail("", p.Email.Value), p.Email, joinNameEmail("", p.Email.overriddenBound()))
}

// joinNameEmail spells a git identity as git does, "name <email>", with either
// part left out when it is empty.
func joinNameEmail(name, email string) string {
	switch {
	case email == "":
		return name
	case name == "":
		return "<" + email + ">"
	}
	return name + " <" + email + ">"
}

// companionGit draws the git cell: the author, and the committer when it
// differs.
func (a *App) companionGit(c *ui.Context, dir companionDirectory) {
	t := c.Theme()
	switch dir.GitState {
	case "no_binary":
		ui.Text(c, a.text("companionGitMissing")).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
		return
	case "failed":
		ui.Text(c, a.text("companionGitFailed")).FontSize(t.Rem(.85)).TextColor(noticeColor(c, noticeWarning))
		return
	}
	a.companionPersonLine(c, "", dir.Author)
	if !dir.Committer.shownAs(dir.Author) {
		a.companionPersonLine(c, a.text("companionCommitter"), dir.Committer)
	}
}

// companionGH draws the gh cell: the login, or Login unknown for a token whose
// login kae cannot know.
func (a *App) companionGH(c *ui.Context, dir companionDirectory) {
	value := dir.Login.Value
	if value == "" && dir.Login.Source != "unset" {
		value = a.text("companionLoginUnknown")
	}
	a.companionValueLine(c, value, dir.Login, dir.Login.overriddenBound())
}

// companionMiseKey is the catalog key of why a directory was judged without
// mise, or "" when mise was applied.
func companionMiseKey(state string) string {
	switch state {
	case "untrusted":
		return "companionMiseUntrusted"
	case "missing":
		return "companionMiseMissing"
	case "failed":
		return "companionMiseFailed"
	}
	return ""
}

// companionFolder draws the folder, a path under the home as ~/…, with its
// profile and, when mise was not applied, why.
func (a *App) companionFolder(c *ui.Context, dir companionDirectory) {
	t := c.Theme()
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
		ui.Text(c, homeShortPath(dir.Directory, a.home)).MinWidth(0).MaxWidthPercent(100).FontSize(t.Rem(.9)).Bold().
			Tooltip(dir.Directory).Label(dir.Directory).Selectable()
		if key := companionMiseKey(dir.Mise); key != "" {
			reason := a.text(key + "Reason")
			ui.Box(c).Shrink(0).Tooltip(reason).Description(reason).Children(func() {
				stateWord(c, a.text(key), stateWordColor(c, true), true)
			})
		}
	})
	profile := a.text("companionNoProfile")
	if dir.Profile != "" {
		profile = fmt.Sprintf(a.text("companionProfile"), dir.Profile)
	}
	ui.Text(c, profile).MinWidth(0).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
}

// companionRows draws the directories as table rows or cards.
func (a *App) companionRows(c *ui.Context, dirs []companionDirectory) {
	t := c.Theme()
	columns := []tableColumn{
		companionColDirectory: {a.text("companionColumnDirectory"), 1.1},
		companionColGit:       {"git", 1.5},
		companionColGH:        {"gh", .9},
	}
	cell := func(i, column int) {
		switch column {
		case companionColDirectory:
			a.companionFolder(c, dirs[i])
		case companionColGit:
			a.companionGit(c, dirs[i])
		case companionColGH:
			a.companionGH(c, dirs[i])
		}
	}
	key := func(i int) string { return "companion-row:" + dirs[i].Directory }
	if managementContentFits(c, companionsTableMinWidth) {
		readOnlyTable(c.Key("companions-table"), a.text("companionsTitle"), columns, tableRows{
			count: len(dirs), key: key, cell: cell,
		}).Padding(t.Space(1), 0).Background(t.Background).Radius(t.Radius)
		return
	}
	tableCardStack(c, "companions-table").Label(a.text("companionsTitle")).Children(func() {
		for i := range dirs {
			tableCardFrame(c, key(i)).Children(func() {
				for column := range columns {
					tableCardPart(c, column, func() {
						if column == companionColDirectory {
							cell(i, column)
							return
						}
						// The tool's name leads its line, so a card stays one line per tool.
						ui.Row(c).FillWidth().MinWidth(0).AlignItems(ui.Start).Gap(t.Space(1)).Children(func() {
							ui.Text(c, columns[column].title).Width(t.Rem(1.6)).Shrink(0).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
							ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(t.Space(.25)).AlignItems(ui.Start).Children(func() { cell(i, column) })
						})
					})
				}
			})
		}
	})
}

// companionSourceItem is one line of the sources disclosure.
type companionSourceItem struct {
	key string
	v   companionValue
}

// companionSourceItems are the lines a directory's sources take: the committer
// only when it differs from the author, and none when nothing is set.
func companionSourceItems(dir companionDirectory) []companionSourceItem {
	items := []companionSourceItem{
		{"companionSourceAuthorName", dir.Author.Name},
		{"companionSourceAuthorEmail", dir.Author.Email},
	}
	if dir.Committer != dir.Author {
		items = append(items,
			companionSourceItem{"companionSourceCommitterName", dir.Committer.Name},
			companionSourceItem{"companionSourceCommitterEmail", dir.Committer.Email})
	}
	items = append(items, companionSourceItem{"companionSourceLogin", dir.Login})
	for _, item := range items {
		if item.v.Source != "unset" {
			return items
		}
	}
	return nil
}

// companionSources is the closed disclosure that says where each value comes
// from: the variable and the file.
func (a *App) companionSources(c *ui.Context, dirs []companionDirectory) {
	t := c.Theme()
	read := &a.companionsReading
	a.sessionDisclosure(c, "companions-sources", a.text("companionSourcesTitle"), &read.sourcesOpen)
	if !read.sourcesOpen {
		return
	}
	ui.Column(c.Key("companions-sources-body")).FillWidth().Gap(t.Space(1)).Padding(0, t.Space(1)).Children(func() {
		for _, dir := range dirs {
			ui.Column(c.Key("companion-sources:" + dir.Directory)).FillWidth().Gap(t.Space(.25)).Children(func() {
				ui.Text(c, homeShortPath(dir.Directory, a.home)).FontSize(t.Rem(.8)).Bold().Tooltip(dir.Directory)
				items := companionSourceItems(dir)
				if len(items) == 0 {
					ui.Text(c, a.text("companionSourceNowhere")).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
				}
				for _, item := range items {
					where := a.text("companionSourceNowhere")
					switch {
					case item.v.Variable != "" && item.v.File != "":
						where = item.v.Variable + a.separator() + homeShortPath(item.v.File, a.home)
					case item.v.Variable != "":
						where = item.v.Variable
					case item.v.File != "":
						where = homeShortPath(item.v.File, a.home)
					}
					ui.Text(c, a.text(item.key)+": "+where).FillWidth().MinWidth(0).FontSize(t.Rem(.75)).TextColor(t.TextMuted).Selectable()
				}
			})
		}
	})
}
