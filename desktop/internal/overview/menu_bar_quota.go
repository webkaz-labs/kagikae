package overview

import (
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"
	"time"
)

type MenuBarQuotaPreferences struct{ Path string }

type MenuBarQuotaGauge struct {
	Known bool
	Used  float64
}

type MenuBarQuotaBars struct {
	Periods        [2]MenuBarQuotaGauge
	PeriodPrevious [2]bool
	Omitted        [2]bool
	Previous       bool
	Remaining      bool
}

type MenuBarQuotaStatus struct {
	Enabled        bool
	Colored        bool
	Account        string
	FallbackTarget string
	NeedsRead      bool
	RecoverLocal   bool
	SwitchVersion  uint64
	NextChange     time.Time
	Description    string
	MenuBarQuotaBars
}

type menuBarQuotaMode string

const (
	menuBarQuotaLogo   menuBarQuotaMode = "logo"
	menuBarQuotaActive menuBarQuotaMode = "active"
	menuBarQuotaFixed  menuBarQuotaMode = "fixed"

	menuBarQuotaVersion = 1
)

type menuBarQuotaTarget struct {
	Mode    menuBarQuotaMode `json:"mode"`
	Tool    string           `json:"tool,omitempty"`
	Account string           `json:"account,omitempty"`
}

type menuBarQuotaFile struct {
	Version int  `json:"schema_version"`
	Colored bool `json:"colored,omitempty"`
	menuBarQuotaTarget
}

func (prefs MenuBarQuotaPreferences) fillPath() string {
	return strings.TrimSuffix(prefs.Path, ".json") + "-fill.json"
}

func DefaultMenuBarQuotaPreferences() MenuBarQuotaPreferences {
	path, _ := desktopPreferencePath("menu-bar-quota.json")
	return MenuBarQuotaPreferences{Path: path}
}

func (target menuBarQuotaTarget) valid() bool {
	switch target.Mode {
	case menuBarQuotaLogo:
		return target.Tool == "" && target.Account == ""
	case menuBarQuotaActive:
		return tools[target.Tool] && !hiddenTools[target.Tool] && target.Account == ""
	case menuBarQuotaFixed:
		return tools[target.Tool] && !hiddenTools[target.Tool] && safeName.MatchString(target.Account)
	default:
		return false
	}
}

func (a *App) ConfigureMenuBarQuota(prefs MenuBarQuotaPreferences) {
	a.menuBarQuotaPrefs = &prefs
	a.menuBarQuotaTarget = menuBarQuotaTarget{Mode: menuBarQuotaLogo}
	a.menuBarQuotaDraft = ""
	a.menuBarQuotaColored = false
	a.menuBarQuotaRemaining = false
	a.menuBarQuotaNotice = ""
	// Keep the target preference readable by older versions.
	fill, err := readDesktopPreference(prefs.fillPath())
	var remaining *bool
	if err != nil || (fill != nil && (json.Unmarshal(fill, &remaining) != nil || remaining == nil)) {
		a.menuBarQuotaNotice = "menuBarQuotaReadFailed"
	} else if remaining != nil {
		a.menuBarQuotaRemaining = *remaining
	}
	// Allow for a full 128-character account name plus the JSON fields.
	data, err := readBoundedDesktopPreference(prefs.Path, 256)
	if err == nil && data == nil {
		return
	}
	var file menuBarQuotaFile
	if err != nil || json.Unmarshal(data, &file, json.RejectUnknownMembers(true)) != nil || file.Version != menuBarQuotaVersion {
		a.menuBarQuotaNotice = "menuBarQuotaReadFailed"
		return
	}
	if hiddenTools[file.Tool] {
		// A target naming a hidden tool falls back to the default without a notice.
		a.menuBarQuotaColored = file.Colored
		return
	}
	if !file.menuBarQuotaTarget.valid() {
		a.menuBarQuotaNotice = "menuBarQuotaReadFailed"
		return
	}
	a.menuBarQuotaTarget = file.menuBarQuotaTarget
	a.menuBarQuotaColored = file.Colored
}

func (a *App) setMenuBarQuotaTarget(target menuBarQuotaTarget) {
	a.saveMenuBarQuota(target, a.menuBarQuotaColored)
}

func (a *App) saveMenuBarQuota(target menuBarQuotaTarget, colored bool) {
	if a.menuBarQuotaPrefs == nil || (target == a.menuBarQuotaTarget && colored == a.menuBarQuotaColored) || !target.valid() {
		return
	}
	file := menuBarQuotaFile{Version: menuBarQuotaVersion, Colored: colored, menuBarQuotaTarget: target}
	if err := writeDesktopPreference(a.menuBarQuotaPrefs.Path, file); err != nil {
		a.menuBarQuotaNotice = "menuBarQuotaSaveFailed"
		return
	}
	a.menuBarQuotaTarget = target
	a.menuBarQuotaColored = colored
	a.menuBarQuotaNotice = ""
	a.notifyMenuBarQuotaChanged()
}

func (a *App) setMenuBarQuotaRemaining(remaining bool) {
	if a.menuBarQuotaPrefs == nil || remaining == a.menuBarQuotaRemaining {
		return
	}
	if err := writeDesktopPreference(a.menuBarQuotaPrefs.fillPath(), remaining); err != nil {
		a.menuBarQuotaNotice = "menuBarQuotaSaveFailed"
		return
	}
	a.menuBarQuotaRemaining = remaining
	a.menuBarQuotaNotice = ""
	a.notifyMenuBarQuotaChanged()
}

func (a *App) notifyMenuBarQuotaChanged() {
	if a.MenuBarQuotaChanged != nil {
		a.MenuBarQuotaChanged()
	}
}

func (a *App) MenuBarQuota() MenuBarQuotaStatus {
	target := a.menuBarQuotaTarget
	if a.menuBarQuotaPrefs == nil || target.Mode == menuBarQuotaLogo {
		return MenuBarQuotaStatus{Description: a.text("menuBarQuotaLogo")}
	}

	row, demo := a.menuBarQuotaAccount(target)
	label := target.Tool
	if row.Name != "" {
		label = row.key()
	} else if target.Mode == menuBarQuotaFixed {
		label += "/" + target.Account
	}
	if demo {
		label = a.joinParts(a.text("menuBarQuotaDemo"), label)
	}
	status := MenuBarQuotaStatus{
		Enabled: true, Colored: a.menuBarQuotaColored, SwitchVersion: a.quotaSwitchVersion,
		Description:      a.joinParts(label, a.text("unknown")),
		MenuBarQuotaBars: MenuBarQuotaBars{Remaining: a.menuBarQuotaRemaining},
	}
	now := a.Now()
	if !demo {
		status.RecoverLocal = !a.watchOwnsRefresh()
		if row.Name != "" {
			status.Account = row.key()
		} else if status.RecoverLocal && a.cliIntent && a.Reader != nil {
			status.FallbackTarget = string(target.Mode) + ":" + label
		}
		status.NeedsRead = status.Account != "" || status.FallbackTarget != ""
	}
	if a.quotaStopped() && !row.QuotaObservedAt.IsZero() {
		return status
	}
	status = a.menuBarCurrentQuota(row, label, now, status)
	if a.historyInvalid {
		return status
	}
	for _, period := range row.rememberedPeriods {
		if !period.selectedByCLI || !period.visibleAt(now) || !period.ResetsAt.After(now) || row.Usage.conflictReset(period.ID).After(now) {
			continue
		}
		i := 0
		if period.ID == "seven_day" {
			i = 1
		}
		status.Periods[i] = MenuBarQuotaGauge{Known: true, Used: period.Used}
		status.PeriodPrevious[i] = true
		status.Description += "\n" + a.menuBarPeriodUsage(period.Window) + a.separator() + a.text("previousReading") + a.separator() +
			a.joinParts(a.text("observed")+" "+a.exactMinuteTime(period.at), a.recordedResetDescription(period.ResetsAt, exactForm))
		for _, deadline := range []time.Time{period.ResetsAt, period.at.Add(rememberedQuotaRetention)} {
			if status.NextChange.IsZero() || deadline.Before(status.NextChange) {
				status.NextChange = deadline
			}
		}
	}
	return status
}

func (a *App) menuBarCurrentQuota(row Account, label string, now time.Time, status MenuBarQuotaStatus) MenuBarQuotaStatus {
	reading := row.Usage
	if reading == nil {
		return status
	}
	preSwitch := a.preSwitchUsage(row)
	if preSwitch && (reading.Source != "cache" || reading.Observation == nil ||
		(reading.Observation.Delivery != "cache_replay" && reading.Observation.Delivery != "remote_response")) {
		return status
	}
	if reading.Source != "cache" && reading.Source != "local" && reading.Source != "app_server" {
		return status
	}
	at := reading.displayObservationTime()
	if at.IsZero() || at.After(now) || reading.ObservedAt.IsZero() || reading.ObservedAt.After(now) {
		return status
	}
	const layout = localDateTimeSeconds
	evidenceTime := a.quotaEvidenceTime(reading, layout)
	if observation := reading.Observation; observation != nil && observation.Delivery == "remote_response" {
		if !observation.hasResponseBy(now) || (!row.QuotaObservedAt.IsZero() &&
			(row.QuotaObservedAt.After(now) || observation.At.After(row.QuotaObservedAt))) {
			return status
		}
		if reading.Source != "app_server" {
			evidenceTime = a.text("clientResponseTime") + " " + observation.At.Local().Format(layout)
		}
	}

	// The CLI's deadlines time the recheck and the previous-reading mark.
	recheckAt := reading.FreshUntil
	readDue := !reading.freshAt(now)
	displayUntil := reading.DisplayFreshUntil
	overviewRefreshing := a.replacingOverview() || a.watchRefreshPending
	// A row held for the watch after an account change shows its listing
	// reading as a previous one, as the overview does (desktop/DESIGN.md).
	previous := a.failed || row.QuotaState == "request_failed" || overviewRefreshing || preSwitch || a.awaitingWatchQuota(row) ||
		!displayUntil.After(now)
	staleDescription := a.joinParts(label, a.text("stale"), evidenceTime)
	var usage, omissions []string
	missing := false
	ids := [...]string{"five_hour", "seven_day"}
	periodLabels := [...]string{"5h", "7d"}
	if row.Tool == "codex" {
		status.Omitted = menuBarUnreportedPeriods(reading.Windows, ids)
	}
	for i, id := range ids {
		if reset := reading.conflictReset(id); reset.After(now) {
			missing = true
			omissions = append(omissions, periodLabels[i]+a.separator()+a.statuslineConflictHint(row, id, now))
			if next := reading.windowConflict(id).nextChange(now); status.NextChange.IsZero() || next.Before(status.NextChange) {
				status.NextChange = next
			}
			continue
		}
		if status.Omitted[i] {
			omissions = append(omissions, fmt.Sprintf(a.text("quotaResponseWindowOmitted"), periodLabels[i]))
			continue
		}
		if _, superseded := row.rememberedPeriod(id); superseded {
			missing = true
			continue
		}
		w, ok := menuBarQuotaWindow(reading.Windows, id, now)
		periodDue, periodPrevious := readDue, previous
		source := ""
		if f := row.statuslinePeriod(); f.matches(id) {
			local := f.localAccount(row)
			w, ok = menuBarQuotaWindow(local.Usage.Windows, id, now)
			ok = ok && !a.preSwitchUsage(local)
			periodDue = !f.freshAt(now)
			periodPrevious = a.failed || overviewRefreshing || !f.displayFreshAt(now)
			source = a.separator() + a.joinParts(a.sourceText("sourceLocal"), a.exactMinuteTime(f.ObservedAt))
			for _, deadline := range []time.Time{f.FreshUntil, f.DisplayFreshUntil} {
				if deadline.After(now) && (status.NextChange.IsZero() || deadline.Before(status.NextChange)) {
					status.NextChange = deadline
				}
			}
			missing = missing || f.PriorCallback || periodDue
		}
		if !ok {
			missing = true
			continue
		}
		// Without a reset the window's end is unknown, so a reading due for a
		// recheck stays as a previous value, as it remains in the listing.
		unknownResetDue := periodDue && w.ResetsAt.IsZero()
		status.Periods[i] = MenuBarQuotaGauge{Known: true, Used: w.Used}
		if reading.StatuslineFallback != nil || unknownResetDue {
			marked := unknownResetDue || periodPrevious
			status.PeriodPrevious[i] = marked
			if marked && (reading.StatuslineFallback != nil || !previous) {
				source = a.joinParts(source, a.text("previousReading"))
			}
		}
		usage = append(usage, a.menuBarPeriodUsage(w)+source)
		if !w.ResetsAt.IsZero() && (status.NextChange.IsZero() || w.ResetsAt.Before(status.NextChange)) {
			status.NextChange = w.ResetsAt
		}
	}
	if len(usage) != 0 {
		if !previous && !status.NextChange.IsZero() && displayUntil.Before(status.NextChange) {
			status.NextChange = displayUntil
		}
		if !readDue && (status.NextChange.IsZero() || recheckAt.Before(status.NextChange)) {
			status.NextChange = recheckAt
		}
		status.Previous = previous && reading.StatuslineFallback == nil
		status.NeedsRead = status.Account != "" && (a.failed || readDue || preSwitch || missing)
		if status.Previous {
			label = a.joinParts(label, a.text("previousReading"))
		}
		status.Description = a.joinParts(label, a.joinParts(usage...)+"\n"+evidenceTime)
		if a.Collector != nil && !a.collectionEnabled {
			status.Description = a.joinParts(status.Description, a.text("menuBarQuotaCollectionStopped"))
		}
	} else if readDue || reading.hasElapsedReset(now) {
		status.Description = staleDescription
	} else {
		status.Description = a.joinParts(status.Description, evidenceTime)
	}
	for _, omission := range omissions {
		status.Description += "\n" + omission
	}
	return status
}

func (a *App) menuBarPeriodUsage(w Window) string {
	percent, unit := usagePercent(w.Used), a.text("used")
	if a.menuBarQuotaRemaining {
		left := 100 - w.Used
		percent, unit = usagePercent(left), a.text("menuBarQuotaRemaining")
		if left > 0 && left <= .5 {
			percent = "<1%"
		}
	}
	return a.windowName(w) + " " + percent + " " + unit
}

func menuBarUnreportedPeriods(windows []Window, ids [2]string) (omitted [2]bool) {
	var reported [2]bool
	for _, w := range windows {
		if validQuotaWindow(w) {
			for i, id := range ids {
				reported[i] = reported[i] || w.ID == id
			}
		}
	}
	if reported[0] != reported[1] {
		return [2]bool{!reported[0], !reported[1]}
	}
	return omitted
}

func (a *App) menuBarQuotaAccount(target menuBarQuotaTarget) (Account, bool) {
	if a.closed || a.overviewPending || a.mutationRunning() ||
		a.collectionState == "switchPaused" || a.collectionState == "clearing" {
		return Account{}, false
	}
	demo := !a.managementIsCLI() && a.Reader == nil && a.Collector == nil && a.LiveSource == nil
	if !a.live && !demo {
		return Account{}, false
	}
	name := target.Account
	conflict := a.accountInventory.conflictingWatch
	if target.Mode == menuBarQuotaActive {
		if a.accountPartial {
			return Account{}, false
		}
		if demo {
			for _, row := range a.Accounts {
				if row.Tool == target.Tool && row.Active {
					if name != "" {
						return Account{}, true
					}
					name = row.Name
				}
			}
		} else {
			selection, ok := recordedSwitchSelection(a.Accounts, target.Tool)
			if !ok {
				return Account{}, false
			}
			if conflict != nil {
				other, known := recordedSwitchSelection(conflict.accounts, target.Tool)
				if !known || other != selection {
					return Account{}, false
				}
			}
			name = selection.Account
		}
	}
	var match Account
	for _, row := range a.Accounts {
		if row.Tool == target.Tool && row.Name == name && name != "" {
			if match.Name != "" {
				return Account{}, demo
			}
			if conflict != nil && !slices.ContainsFunc(conflict.accounts, func(other Account) bool {
				return other.key() == row.key() && sameAccountRegistration(row, other)
			}) {
				return Account{}, false
			}
			match = row
		}
	}
	return match, demo
}

func menuBarQuotaWindow(windows []Window, id string, now time.Time) (Window, bool) {
	var match Window
	for _, w := range windows {
		if w.ID != id {
			continue
		}
		if match.ID != "" || !validQuotaWindow(w) || w.resetElapsed(now) {
			return Window{}, false
		}
		match = w
	}
	return match, match.ID != ""
}
