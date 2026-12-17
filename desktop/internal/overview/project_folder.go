package overview

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/egoist/mygo/ui"
)

const projectFolderFocus = "project-folder"

// folderRequest is one open folder dialog; its address tells it apart.
type folderRequest struct{ start string }

// projectFolderState is the folder dialog of the Project page and what became
// of the last choice.
type projectFolderState struct {
	request *folderRequest
	// notice is the message key of a choice that could not be used.
	notice string
	// chosenAs is the path the selected directory was chosen by when the
	// recorded binding spells it differently, else empty.
	chosenAs string
}

// folderTool is the user level a newly started tool has in a directory with no
// binding record of its own. source is "pin", "global" or, when the CLI did not
// settle it, empty. account is the binding's or that of an isolated global
// selection; the CLI names none for a shared one. directory is the recorded
// directory of the binding, empty when no single record matches.
type folderTool struct{ tool, source, account, directory string }

// chooseProject selects directory and moves focus to the project field.
func (a *App) chooseProject(directory string) {
	a.setProject(directory)
	a.managementProjectEditing = false
	a.managementScroll = ui.ScrollState{}
	a.managementFocusTarget = projectReadFocus
	if a.canReadManagement() || a.managementLoading || a.mutationRunning() || a.collectionBusy {
		a.managementFocusTarget = "project"
	}
}

func (a *App) requestProjectFolder() {
	if a.ChooseFolder == nil || a.Publish == nil || a.closed || a.projectFolder.request != nil {
		return
	}
	request := &folderRequest{}
	if absolutePath(a.Project) {
		request.start = a.Project
	}
	a.projectFolder.request = request
	a.projectFolder.notice = ""
	publish := a.Publish
	a.ChooseFolder(request.start, func(path string, err error) {
		publish(func() { a.finishProjectFolder(request, path, err) })
	})
}

// ProjectFolderMessage is the dialog's message in the UI language.
func (a *App) ProjectFolderMessage() string { return a.text("projectFolderMessage") }

// AbandonProjectFolder drops the choice of a dialog whose window closed.
func (a *App) AbandonProjectFolder() { a.projectFolder.request = nil }

func (a *App) finishProjectFolder(request *folderRequest, path string, err error) {
	if a.closed || a.projectFolder.request != request {
		return
	}
	a.projectFolder.request = nil
	if a.managementSection != managementProject {
		// Only the Management window waits for the dialog: another page opened
		// from the overview keeps its own work.
		return
	}
	if path != "" {
		path = filepath.Clean(path)
	}
	switch {
	case err != nil:
		a.projectFolder.notice = "projectFolderFailed"
	case path != "" && !absolutePath(path):
		a.projectFolder.notice = "projectFolderRefused"
	case path != "":
		again := path == a.Project
		a.chooseProject(path)
		if again {
			a.readManagement()
		}
		return
	}
	a.managementFocusTarget = projectFolderFocus
}

// adoptRecordedProject shows the directory chosen as chosen under the path its
// binding records.
func (a *App) adoptRecordedProject(chosen, recorded string) {
	a.Project = recorded
	a.pinAccount = ""
	a.projectFolder.notice = ""
	a.projectFolder.chosenAs = chosen
}

func (a *App) projectFolderControl(c *ui.Context) {
	if a.ChooseFolder == nil {
		return
	}
	hint := a.text("projectFolderHint")
	actionButtonBase(c.Key(projectFolderFocus), "folder", a.text("projectFolderChoose"), true).Shrink(0).
		Description(hint).Tooltip(hint).FocusBind(&a.managementFocusTarget, projectFolderFocus).
		HandleInput(ignoreRepeatedActivation).OnClick(a.requestProjectFolder)
}

// projectFolderNotice reports a choice that could not be used, and the path a
// recorded directory was chosen by.
func (a *App) projectFolderNotice(c *ui.Context) {
	t := c.Theme()
	if a.projectFolder.notice != "" {
		ui.Text(c, a.text(a.projectFolder.notice)).FillWidth().FontSize(t.Rem(.85)).TextColor(t.Warning).Role(ui.RoleStatus)
	}
	if a.projectFolder.chosenAs != "" && a.management != nil && a.management.exactBinding(a.Project) != nil {
		ui.Text(c, fmt.Sprintf(a.text("projectFolderSame"), a.projectFolder.chosenAs)).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted).Role(ui.RoleStatus)
	}
}

// projectFolderReading says why the selected directory could not be read and
// what applies in one with no record.
func (a *App) projectFolderReading(c *ui.Context, result *managementResult) {
	t := c.Theme()
	if result.folderProblem != "" {
		ui.Text(c, a.text(result.folderProblem)).FillWidth().FontSize(t.Rem(.85)).TextColor(t.Warning).Role(ui.RoleStatus)
		return
	}
	offered := map[string]bool{}
	for _, row := range result.folderTools {
		ui.Row(c.Key("project-folder-tool:" + row.tool)).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
			text := ui.Text(c, a.folderToolText(row)).MinWidth(0).MaxWidthPercent(100).FontSize(t.Rem(.85)).TextColor(t.TextMuted).Role(ui.RoleStatus)
			if row.directory == "" {
				return
			}
			text.Tooltip(row.directory)
			if offered[row.directory] {
				return
			}
			offered[row.directory] = true
			key := "project-folder-go:" + row.directory
			title := fmt.Sprintf(a.text("projectFolderGo"), filepath.Base(row.directory))
			actionButtonBase(c.Key(key), "parent", title, true).
				Label(title+a.separator()+row.directory).Tooltip(row.directory).
				FocusBind(&a.managementFocusTarget, key).HandleInput(ignoreRepeatedActivation).
				OnClick(func() { a.chooseProject(row.directory) })
		})
	}
}

func (a *App) folderToolText(row folderTool) string {
	switch {
	case row.source == "global":
		key, account := a.folderGlobalAccount(row)
		if account == "" {
			return fmt.Sprintf(a.text("projectFolderGlobal"), row.tool)
		}
		return fmt.Sprintf(a.text(key), row.tool, account)
	case row.source == "pin" && row.directory != "":
		return fmt.Sprintf(a.text("projectFolderAbove"), row.tool, filepath.Base(row.directory), row.account)
	case row.source == "pin":
		return fmt.Sprintf(a.text("projectFolderBound"), row.tool, row.account)
	}
	return fmt.Sprintf(a.text("projectFolderUnknown"), row.tool)
}

// folderGlobalAccount is the account of the global selection row reports and the
// message that names it, or no account when the places and the account list
// disagree on the selection or neither names one.
func (a *App) folderGlobalAccount(row folderTool) (key, account string) {
	mode, shared, isolated := a.managementGlobal(row.tool)
	if row.account != "" {
		if mode == "shared" || mode == "isolated" && isolated != row.account {
			return "", ""
		}
		return "projectFolderIsolated", row.account
	}
	if mode != "shared" || shared == a.text("globalUnknown") {
		return "", ""
	}
	return "projectFolderShared", shared
}

// resolveFolderTool reads tool's user level out of its places. recorded is the
// binding's directory when it is project under another spelling. A report with
// warnings can have passed over a nearer binding, so it settles no level.
func resolveFolderTool(tool, project string, places []place, state string, pins []binding) (row folderTool, recorded string) {
	row.tool = tool
	i := slices.IndexFunc(places, func(p place) bool { return p.Kind == "user" && p.InEffect })
	if i < 0 {
		return row, ""
	}
	user := places[i]
	directory := ""
	if user.Source == "pin" {
		matches := 0
		for _, pin := range pins {
			if pin.Stores[tool] != user.Path || pin.Accounts[tool] != user.Account {
				continue
			}
			if sameFolder(pin.Directory, project) {
				return row, pin.Directory
			}
			directory = pin.Directory
			matches++
		}
		if matches != 1 {
			directory = ""
		}
	}
	if state != "available" || user.Source != "global" && (user.Source != "pin" || user.Account == "") {
		return row, ""
	}
	row.source, row.account, row.directory = user.Source, user.Account, directory
	return row, ""
}

func sameFolder(a, b string) bool {
	first, err := os.Stat(a)
	if err != nil {
		return false
	}
	second, err := os.Stat(b)
	return err == nil && os.SameFile(first, second)
}

// folderProblem is the message key of what keeps the CLI from running in
// directory, or empty when the directory opens.
func folderProblem(directory string) string {
	info, err := os.Stat(directory)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "projectFolderMissing"
	case err != nil:
		return "projectFolderUnreadable"
	case !info.IsDir():
		return "projectFolderNotFolder"
	}
	opened, err := os.Open(directory)
	if err != nil {
		return "projectFolderUnreadable"
	}
	_ = opened.Close()
	return ""
}
