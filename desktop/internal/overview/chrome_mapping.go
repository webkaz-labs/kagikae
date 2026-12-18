package overview

import (
	"context"
	"encoding/json"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const ownChromeProfile = "dedicated"

var (
	chromeProfileDirectory = regexp.MustCompile(`^(Default|Profile [1-9][0-9]{0,9})$`)
	chromeMappingRevision  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type chromeMappingReport struct {
	Version                int      `json:"schema_version"`
	Tool                   string   `json:"tool"`
	Account                string   `json:"account"`
	Selection              string   `json:"selection"`
	Directories            []string `json:"directories"`
	Revision               string   `json:"selection_revision"`
	DirectoriesUnavailable bool     `json:"directories_unavailable,omitempty"`
	MappingReadOnly        bool     `json:"mapping_read_only,omitempty"`
}

type chromeMapping struct {
	key     string
	report  chromeMappingReport
	choice  string
	status  string
	pending bool
	saving  bool
	help    bool
}

func (a *App) chromeMappingSaving() bool {
	return a.chromeMapping != nil && a.chromeMapping.saving
}

func (a *App) chromeMappingAvailable(row Account) bool {
	return runtime.GOOS == "darwin" && !a.localQuotaOnly() && a.canBrowserRelogin(row)
}

func (a *App) requestChromeMapping(row Account, save bool) {
	if a.closed || !a.chromeMappingAvailable(row) || a.mutationRunning() {
		return
	}
	args := []string{"__chrome-profiles", row.Tool, row.Name}
	state := &chromeMapping{key: row.key(), pending: true}
	if save {
		current := a.chromeMapping
		if current == nil || current.key != row.key() || current.pending || current.report.Revision == "" ||
			current.report.MappingReadOnly || current.choice == current.report.Selection || !current.report.selectable(current.choice) {
			return
		}
		*state = *current
		state.pending, state.saving, state.status = true, true, "chromeMappingSaving"
		args = append(args, state.choice, state.report.Revision)
	}
	a.chromeMapping = state
	if state.saving {
		a.notifyMenuBarQuotaChanged()
	}
	switcher, publish := a.Switcher, a.Publish
	go func() {
		ctx := context.Background()
		if !save {
			readCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			ctx = readCtx
		}
		result, err := switcher.run(ctx, runner.ReadRequest{Binary: switcher.binary, Dir: filepath.Dir(switcher.binary), Args: args})
		report, ok := decodeChromeMapping(row, result, err)
		publish(func() {
			if a.closed || a.chromeMapping != state {
				return
			}
			state.pending, state.saving = false, false
			if !ok || save && report.Selection != state.choice {
				state.report = chromeMappingReport{}
				state.status = "chromeMappingLoadError"
				if save {
					state.status = "chromeMappingSaveError"
				}
				return
			}
			state.report, state.choice, state.status = report, report.Selection, ""
			if save {
				if action := a.browserRelogin; action != nil && action.key == state.key && action.status != "reloginBrowserApplyUnknown" {
					if action.cancel != nil {
						action.cancel()
					}
					a.browserRelogin = nil
				}
				if outcome := a.browserApprovalOutcomes[state.key]; outcome != nil && outcome.status != "reloginBrowserApplyUnknown" {
					delete(a.browserApprovalOutcomes, state.key)
				}
				renewal := &a.automaticRenewal
				if row.Tool == "claude" {
					renewal = &a.claudeRenewal
				}
				if request := renewal.request; request != nil && request.action == "status" {
					request.cancel()
					renewal.request = nil
				}
				renewal.report.pendingBrowserAccounts = slices.DeleteFunc(renewal.report.pendingBrowserAccounts, func(name string) bool {
					return name == row.Name
				})
				state.status = "chromeMappingSaved"
			}
		})
	}()
}

func decodeChromeMapping(row Account, result runner.ReadResult, err error) (chromeMappingReport, bool) {
	var report chromeMappingReport
	if err != nil || result.ExitCode != 0 || result.Warning ||
		json.Unmarshal(result.Stdout, &report) != nil || report.Version != 1 ||
		report.Tool != row.Tool || report.Account != row.Name || !chromeMappingRevision.MatchString(report.Revision) ||
		report.Selection != ownChromeProfile && !chromeProfileDirectory.MatchString(report.Selection) {
		return chromeMappingReport{}, false
	}
	for _, name := range report.Directories {
		if !chromeProfileDirectory.MatchString(name) {
			return chromeMappingReport{}, false
		}
	}
	slices.Sort(report.Directories)
	report.Directories = slices.Compact(report.Directories)
	return report, true
}

func (r chromeMappingReport) selectable(choice string) bool {
	return choice == ownChromeProfile || slices.Contains(r.Directories, choice)
}

const chromeMappingOpenKey = "chrome-mapping-open"

func (a *App) closeChromeMapping() {
	if !a.mutationRunning() {
		a.chromeMapping = nil
		a.managementFocusTarget = chromeMappingOpenKey
	}
}

func (a *App) chromeMappingView(c *ui.Context, row Account) {
	if !a.chromeMappingAvailable(row) {
		return
	}
	t := c.Theme()
	state := a.chromeMapping
	busy := a.mutationRunning()
	if state == nil || state.key != row.key() {
		actionButton(c.Key(chromeMappingOpenKey), "settings", a.text("chromeMapping"), true).AlignSelf(ui.Start).
			FocusBind(&a.managementFocusTarget, chromeMappingOpenKey).Disabled(busy).
			OnClick(func() {
				a.requestChromeMapping(row, false)
				a.managementFocusTarget = "chrome-mapping-close"
			})
		return
	}
	// The picker popup gets Escape before this window-level fallback.
	c.OnWindowShortcut(0, ui.KeyEscape, func() {
		if !c.ShortcutRepeated() {
			a.closeChromeMapping()
		}
	})
	section := ui.Column(c.Key("chrome-mapping:" + row.key())).FillWidth().Gap(t.Space(1))
	section.Children(func() {
		ui.Row(c).FillWidth().Children(func() {
			ui.Text(c, a.text("chromeMapping")).Bold().Grow(1)
			actionButton(c.Key("chrome-mapping-close"), "close", a.text("chromeMappingClose"), false).
				FocusBind(&a.managementFocusTarget, "chrome-mapping-close").Disabled(busy).
				OnClick(a.closeChromeMapping)
		})
		if state.status != "" {
			ui.Text(c, a.text(state.status)).FillWidth().Role(ui.RoleStatus)
		}
		if state.pending && !state.saving {
			ui.Text(c, a.text("readingManagement")).Role(ui.RoleStatus)
			return
		}
		if state.report.Revision == "" {
			actionButton(c.Key("chrome-mapping-reload"), "refresh", a.text("chromeMappingReload"), true).AlignSelf(ui.Start).
				Disabled(busy).OnClick(func() { a.requestChromeMapping(row, false) })
			return
		}
		options := append([]string{a.text("chromeMappingDedicated")}, state.report.Directories...)
		choice := state.choice
		if choice == ownChromeProfile {
			choice = options[0]
		} else if !slices.Contains(options, choice) {
			options = append(options, choice)
			ui.Text(c, a.text("chromeMappingMissing")).TextColor(t.Warning)
		}
		if state.report.DirectoriesUnavailable {
			ui.Text(c, a.text("chromeMappingScanError")).FillWidth().Role(ui.RoleStatus)
			actionButton(c.Key("chrome-mapping-reload"), "refresh", a.text("chromeMappingReload"), true).AlignSelf(ui.Start).
				Disabled(busy).OnClick(func() { a.requestChromeMapping(row, false) })
		}
		if state.report.MappingReadOnly {
			ui.Text(c, a.text("chromeMappingReadOnly")).FillWidth().Role(ui.RoleStatus)
		}
		picker := ui.Select(c.Key("chrome-mapping-select"), &choice, options).Label(a.text("chromeMapping")).
			Description(a.text("chromeMappingIdentifyHint")).Disabled(busy || state.report.MappingReadOnly).OnChange(func() {
			state.choice = choice
			if choice == options[0] {
				state.choice = ownChromeProfile
			}
		})
		compactControl(c, picker)
		a.sessionDisclosure(c, "chrome-mapping-help", a.text("chromeMappingIdentify"), &state.help)
		if state.help {
			ui.Text(c, a.text("chromeMappingIdentifyHint")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		}
		ui.PrimaryButton(c.Key("chrome-mapping-save"), a.text("chromeMappingSave")).AlignSelf(ui.Start).
			Disabled(busy || state.report.MappingReadOnly || state.choice == state.report.Selection || !state.report.selectable(state.choice)).
			OnClick(func() { a.requestChromeMapping(row, true) })
	})
}
