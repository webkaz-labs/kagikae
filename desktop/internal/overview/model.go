package overview

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

type Window struct {
	ID       string    `json:"id"`
	Used     float64   `json:"used_percent"`
	ResetsAt time.Time `json:"resets_at"`
	Minutes  int       `json:"minutes"`
}

func (w Window) resetElapsed(now time.Time) bool {
	return !w.ResetsAt.IsZero() && !w.ResetsAt.After(now)
}

type windowConflict struct {
	ID           string           `json:"id"`
	Reason       string           `json:"reason"`
	ResetsAt     time.Time        `json:"resets_at"`
	LastCallback *callbackReading `json:"last_callback"`
	// An unconfirmed early reset's stale provider reading and unconfirmed
	// value (CLI.md § Claude statusline input). The overview shows the stale
	// reading in the period's place, never in the current meters.
	StaleReading *staleReading    `json:"stale_reading"`
	Unconfirmed  *callbackReading `json:"unconfirmed_reading"`
}

type staleReading struct {
	UsedPercent *float64  `json:"used_percent"`
	ResetsAt    time.Time `json:"resets_at"`
	ObservedAt  time.Time `json:"observed_at"`
}

// Window conflict reasons the CLI reports (CLI.md § Claude statusline input).
const (
	statuslineConflictReason = "statusline_conflict"
	earlyResetReason         = "early_reset_unconfirmed"
)

func (c windowConflict) isEarlyReset() bool { return c.Reason == earlyResetReason }

type callbackReading struct {
	UsedPercent *float64  `json:"used_percent"`
	ObservedAt  time.Time `json:"observed_at"`
}

type statuslineFallback struct {
	Window        Window    `json:"window"`
	ObservedAt    time.Time `json:"observed_at"`
	PriorCallback bool      `json:"prior_callback,omitempty"`
	freshnessDeadlines
}

func (reading *callbackReading) UnmarshalJSON(raw []byte) error {
	type wire callbackReading
	var decoded wire
	if strictJSON(raw, &decoded) {
		*reading = callbackReading(decoded)
	}
	return nil
}

type Reading struct {
	StatuslineFallback *statuslineFallback `json:"statusline_fallback,omitempty"`
	PreviousVerified   bool                `json:"previous_verified,omitempty"`
	Source             string              `json:"source"`
	Observation        *Observation        `json:"observation,omitempty"`
	ObservedAt         time.Time           `json:"observed_at"`
	Windows            []Window            `json:"windows"`
	WindowConflicts    []windowConflict    `json:"window_conflicts,omitempty"`
	freshnessDeadlines
	fromWatch bool
}
type Account struct {
	launchAdvice           *launchAdvice
	Tool                   string     `json:"tool"`
	Forecasts              []Forecast `json:"-"`
	QuotaState             string     `json:"-"`
	UnavailableReason      string     `json:"-"`
	RequestAuthentication  string     `json:"-"`
	managedLogin           codexLoginObservation
	SavedAuthObservedAt    time.Time               `json:"-"`
	LiveFileStatus         string                  `json:"-"`
	QuotaObservedAt        time.Time               `json:"-"`
	IsolatedAccount        string                  `json:"-"`
	GlobalMode             string                  `json:"-"`
	Name                   string                  `json:"account"`
	Active                 bool                    `json:"active"`
	Credential             string                  `json:"credential"`
	ReloginBy              time.Time               `json:"relogin_by"`
	SharedLoginObservation *claudeLoginObservation `json:"shared_config_login_observation,omitempty"`
	SharedConfigLoginAt    time.Time               `json:"shared_config_login_at"`
	ReloginWarningStore    string                  `json:"relogin_warning_store"`
	// ReloginCommand is the CLI's relogin_command for a Claude account: the
	// argument vector of the one re-login the CLI names.
	ReloginCommand []string `json:"relogin_command,omitempty"`
	// UserSettingsReference marks the claude account whose managed login the real
	// Claude user settings name, so ordinary terminals use it (docs/CLI.md § kae
	// ls Semantics).
	UserSettingsReference bool `json:"user_settings_reference"`
	// AccountChoice is the CLI's count of open Claude conversations a global
	// switch to this account may stop (docs/CLI.md § kae use Semantics).
	AccountChoice *candidateChoice `json:"account_choice,omitempty"`
	cliSelection  *cliSelection
	Usage         *Reading `json:"usage"`

	QuotaHistory         quotaOverviewHistory `json:"quota_history,omitempty"`
	QuotaPreviousPeriods quotaPreviousPeriods `json:"quota_previous_periods,omitzero"`

	QuotaGeneration        quotaRecordTime `json:"quota_generation,omitzero"`
	rememberedPeriods      []rememberedQuotaPeriod
	quotaRefreshProjection bool
	// awaitingWatch marks a listing row whose registration, selection or saved
	// login changed while the watch owns quota; its reading stays held until
	// the next watch snapshot (desktop/DESIGN.md § Collection and forecasts).
	awaitingWatch bool
}

// A scheduled watch checks the managed server every ten minutes. Allow one
// interval plus five minutes for a pending check before withdrawing its result.
const managedLoginFreshness = 15 * time.Minute

type codexLoginObservation struct {
	state      string
	observedAt time.Time
}

func (o codexLoginObservation) stateAt(now time.Time) string {
	if o.observedAt.IsZero() || now.Before(o.observedAt) || now.Sub(o.observedAt) >= managedLoginFreshness {
		return ""
	}
	return o.state
}

func (a Account) key() string { return a.Tool + "/" + a.Name }

// The demo's fictional cache readings carry the deadlines the CLI would
// publish for them (docs/CLI.md § Quota freshness deadlines): a recheck after
// ten minutes and a display allowance of one hour.
const (
	demoFreshFor   = 10 * time.Minute
	demoDisplayFor = time.Hour
)

func demo(now time.Time) []Account {
	read := func(age time.Duration, short, long float64) *Reading {
		observed := now.Add(-age)
		return &Reading{Source: "cache", ObservedAt: observed, Windows: []Window{
			{ID: "five_hour", Used: short, Minutes: 300, ResetsAt: now.Add(2*time.Hour + 13*time.Minute)},
			{ID: "seven_day", Used: long, Minutes: 10080, ResetsAt: now.Add(3*24*time.Hour + 4*time.Hour)},
		}, freshnessDeadlines: freshnessDeadlines{FreshUntil: observed.Add(demoFreshFor), DisplayFreshUntil: observed.Add(demoDisplayFor)}}
	}
	claude := &cliSelection{target: switchTarget{Tool: "claude", Account: "main"}, known: true}
	codex := &cliSelection{target: switchTarget{Tool: "codex", Account: "main"}, known: true}
	return []Account{
		{Tool: "claude", Name: "main", Active: true, cliSelection: claude, Usage: read(2*time.Minute, 16, 95)},
		{Tool: "claude", Name: "side", cliSelection: claude, Usage: read(22*time.Minute, 82, 41)},
		{Tool: "codex", Name: "main", Active: true, cliSelection: codex, Usage: read(time.Minute, 34, 62)},
		{Tool: "codex", Name: "side", cliSelection: codex, Usage: read(4*time.Minute, 100, 24)},
		{Tool: "cursor", Name: "main"},
	}
}

func visible(accounts []Account, tool string) []Account {
	var out []Account
	for _, a := range accounts {
		if tool == "" || a.Tool == tool {
			out = append(out, a)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Tool == out[j].Tool {
			return out[i].Name < out[j].Name
		}
		return out[i].Tool < out[j].Tool
	})
	return out
}

func recordedGlobalSelection(rows []Account, tool string) (mode, shared, isolated string) {
	mode = "unknown"
	found, count := false, 0
	for _, row := range rows {
		if row.Tool != tool {
			continue
		}
		if !found {
			mode, isolated, found = row.GlobalMode, row.IsolatedAccount, true
		} else if mode != row.GlobalMode || isolated != row.IsolatedAccount {
			return "unknown", "", ""
		}
		if row.Active {
			shared = row.Name
			count++
		}
	}
	if count != 1 {
		shared = ""
	}
	return
}

func (row *Account) setGlobalSelection(isolated map[string]string) {
	row.GlobalMode = "unknown"
	row.IsolatedAccount = ""
	if isolated != nil {
		row.GlobalMode = "shared"
		if account := isolated[row.Tool]; account != "" {
			row.GlobalMode = "isolated"
			row.IsolatedAccount = account
		}
	}
}

func (a *App) visibleAccounts() []Account {
	rows := visible(a.Accounts, a.filter)
	query := strings.ToLower(strings.TrimSpace(a.accountQuery))
	if query == "" {
		return rows
	}
	return slices.DeleteFunc(rows, func(row Account) bool {
		return !strings.Contains(strings.ToLower(row.Name), query)
	})
}

func currentWindows(a Account, now time.Time) []Window {
	var out []Window
	if a.Usage == nil {
		return out
	}
	for _, w := range a.Usage.Windows {
		if _, superseded := a.rememberedPeriod(w.ID); superseded {
			continue
		}
		if math.IsNaN(w.Used) || math.IsInf(w.Used, 0) || w.Used < 0 || w.Used > 100 || w.Minutes < 0 {
			continue
		}
		if w.resetElapsed(now) {
			continue
		}
		out = append(out, w)
	}
	return out
}

// earlyReset returns the stale provider reading and the unconfirmed value of
// an unconfirmed early reset when both are usable at now (CLI.md § Claude
// statusline input).
func (c windowConflict) earlyReset(now time.Time) (stale, unconfirmed Window, ok bool) {
	s, u := c.StaleReading, c.Unconfirmed
	if !c.isEarlyReset() || s == nil || u == nil || s.UsedPercent == nil || u.UsedPercent == nil ||
		!c.ResetsAt.After(now) || !s.ResetsAt.After(now) || !s.ResetsAt.Before(c.ResetsAt) ||
		s.ObservedAt.IsZero() || s.ObservedAt.After(now) || u.ObservedAt.IsZero() || u.ObservedAt.After(now) {
		return Window{}, Window{}, false
	}
	stale = Window{ID: c.ID, Used: *s.UsedPercent, ResetsAt: s.ResetsAt}
	unconfirmed = Window{ID: c.ID, Used: *u.UsedPercent, ResetsAt: c.ResetsAt}
	return stale, unconfirmed, validQuotaWindow(stale) && validQuotaWindow(unconfirmed)
}

// nextChange is the earliest time the conflict's display can change: its own
// reset or, for an unconfirmed early reset, the stale reading's reset.
func (c windowConflict) nextChange(now time.Time) time.Time {
	next := c.ResetsAt
	if s := c.StaleReading; s != nil && s.ResetsAt.After(now) && s.ResetsAt.Before(next) {
		next = s.ResetsAt
	}
	return next
}

func (r *Reading) conflictReset(id string) time.Time {
	return r.windowConflict(id).ResetsAt
}

func (r *Reading) windowConflict(id string) windowConflict {
	if r != nil {
		for _, conflict := range r.WindowConflicts {
			if conflict.ID == id {
				return conflict
			}
		}
	}
	return windowConflict{}
}

func (r *Reading) validStatuslineEvidence(tool string, now time.Time) bool {
	if r.PreviousVerified && (tool != "claude" || r.Source != "cache" || !r.hasLocalQuotaProvenance() ||
		r.ObservedAt.IsZero() || r.ObservedAt.After(now) || len(r.Windows) == 0 ||
		slices.ContainsFunc(r.Windows, func(w Window) bool {
			return !w.ResetsAt.After(r.ObservedAt)
		})) {
		return false
	}
	if f := r.StatuslineFallback; f != nil {
		if tool != "claude" || f.ObservedAt.IsZero() || f.ObservedAt.After(now) || !validQuotaWindow(f.Window) ||
			(f.Window.ID != "five_hour" && f.Window.ID != "seven_day") || len(r.Windows) > 1 ||
			(len(r.Windows) == 1 && !(f.Window.ID == "five_hour" && r.Windows[0].ID == "seven_day" ||
				f.Window.ID == "seven_day" && r.Windows[0].ID == "five_hour")) ||
			!r.conflictReset(f.Window.ID).IsZero() {
			return false
		}
		switch r.Source {
		case "cache":
			if len(r.Windows) != 1 || len(r.WindowConflicts) != 0 {
				return false
			}
		case "local":
			if !f.PriorCallback || !r.hasLocalQuotaProvenance() {
				return false
			}
		default:
			return false
		}
		if f.PriorCallback && !f.ObservedAt.Before(f.Window.ResetsAt) {
			return false
		}
	}
	for i, conflict := range r.WindowConflicts {
		if recent := conflict.LastCallback; recent != nil && recent.ObservedAt.After(now) {
			r.WindowConflicts[i].LastCallback = nil
		}
		if tool != "claude" || (conflict.Reason != statuslineConflictReason && !conflict.isEarlyReset()) || conflict.ResetsAt.IsZero() ||
			(conflict.ID != "five_hour" && conflict.ID != "seven_day") ||
			slices.ContainsFunc(r.WindowConflicts[:i], func(other windowConflict) bool { return other.ID == conflict.ID }) ||
			slices.ContainsFunc(r.Windows, func(w Window) bool { return w.ID == conflict.ID }) {
			return false
		}
	}
	return true
}

func (r *Reading) recordedAt() time.Time {
	if r == nil || r.Observation == nil {
		return time.Time{}
	}
	return r.Observation.RecordedAt.Time
}

func (r *Reading) displayObservationTime() time.Time {
	if recorded := r.recordedAt(); !recorded.IsZero() {
		return recorded
	}
	if r != nil {
		return r.ObservedAt
	}
	return time.Time{}
}

func (r *Reading) validateRecordTime(tool string, latest time.Time) {
	if o := r.Observation; o != nil && !o.ClaudeProviderReceivedAt.IsZero() {
		at := o.ClaudeProviderReceivedAt.Time
		live := o.hasResponseBy(latest) && at.Equal(o.At)
		if tool != "claude" || r.Source != "cache" || (!live && !r.hasLocalQuotaProvenance()) ||
			r.ObservedAt.IsZero() || at.After(latest) || at.Before(r.ObservedAt) {
			o.ClaudeProviderReceivedAt = quotaRecordTime{}
		}
	}
	if o := r.Observation; o != nil && !o.AppServerReceivedAt.IsZero() {
		at := o.AppServerReceivedAt.Time
		if tool != "codex" || r.Source != "cache" || !r.hasLocalQuotaProvenance() || at.After(latest) ||
			(!at.Equal(r.ObservedAt) && !at.Truncate(time.Second).Equal(r.ObservedAt)) {
			o.AppServerReceivedAt = quotaRecordTime{}
		}
	}
	recorded := r.recordedAt()
	if recorded.IsZero() {
		return
	}
	// The CLI can serialize the file's modification time at second precision.
	// Keep the full record time when both timestamps fall in that same second.
	fileTime := r.ObservedAt
	if fileTime.Nanosecond() == 0 {
		recorded = recorded.Truncate(time.Second)
	}
	if tool != "codex" || !r.hasLocalQuotaProvenance() || !r.Observation.AppServerReceivedAt.IsZero() ||
		fileTime.IsZero() || recorded.After(fileTime) || r.recordedAt().After(latest) {
		r.Observation.RecordedAt = quotaRecordTime{}
	}
}

// freshnessDeadlines are the CLI's deadlines for a reading or a statusline
// fallback. The CLI owns reading freshness (docs/CLI.md § Quota freshness
// deadlines); a missing deadline is due.
type freshnessDeadlines struct {
	FreshUntil        time.Time `json:"fresh_until,omitzero"`
	DisplayFreshUntil time.Time `json:"display_fresh_until,omitzero"`
}

// freshAt reports whether the recheck deadline is still ahead of a clock that
// has not gone back behind the emitted observation time.
func (d freshnessDeadlines) freshAt(observedAt, now time.Time) bool {
	return !now.Before(observedAt) && now.Before(d.FreshUntil)
}

// displayFreshAt reports whether a window with a future recorded reset may
// still be shown as current.
func (d freshnessDeadlines) displayFreshAt(observedAt, now time.Time) bool {
	return !now.Before(observedAt) && now.Before(d.DisplayFreshUntil)
}

func (r *Reading) freshAt(now time.Time) bool {
	return r != nil && r.freshnessDeadlines.freshAt(r.ObservedAt, now)
}

func (r *Reading) displayFreshAt(now time.Time) bool {
	return r != nil && r.freshnessDeadlines.displayFreshAt(r.ObservedAt, now)
}

func (f *statuslineFallback) freshAt(now time.Time) bool {
	return f != nil && f.freshnessDeadlines.freshAt(f.ObservedAt, now)
}

func (f *statuslineFallback) displayFreshAt(now time.Time) bool {
	return f != nil && f.freshnessDeadlines.displayFreshAt(f.ObservedAt, now)
}

// responseFreshness ages evidence the CLI does not date with a freshness
// deadline: a request-authentication response, a provider receipt that covers
// a shared file, and the standalone default-login check. Remaining work: docs/ROADMAP.md
// § CLI-owned quota reconciliation.
const responseFreshness = 10 * time.Minute

func responseTooOld(at, now time.Time) bool {
	return !at.IsZero() && now.Sub(at) >= responseFreshness
}

// A reset still prompts revalidation even if a different window remains current.
func stale(a Account, now time.Time) bool {
	return a.Usage != nil && (!a.Usage.freshAt(now) || a.Usage.hasElapsedReset(now))
}

func (r *Reading) hasElapsedReset(now time.Time) bool {
	if r == nil {
		return false
	}
	for _, w := range r.Windows {
		if w.resetElapsed(now) {
			return true
		}
	}
	return false
}

func duration(d time.Duration) string {
	m := int(d / time.Minute)
	if m < 1 {
		m = 1
	}
	if m >= 1440 {
		return fmt.Sprintf("%dd%dh", m/1440, (m%1440)/60)
	}
	if m >= 60 {
		return fmt.Sprintf("%dh%dm", m/60, m%60)
	}
	return fmt.Sprintf("%dm", m)
}

func windowName(w Window) string {
	switch w.ID {
	case "five_hour":
		return "5h"
	case "seven_day":
		return "7d"
	}
	if w.Minutes > 0 {
		return duration(time.Duration(w.Minutes) * time.Minute)
	}
	return ""
}

// windowName names the window in a heading; a window with neither a known id
// nor a duration has the missing-value mark, which depends on the language.
func (a *App) windowName(w Window) string {
	if name := windowName(w); name != "" {
		return name
	}
	return a.missingValue()
}

// UnmarshalJSON requires a measured percentage; omission is unknown, not zero.
func (w *Window) UnmarshalJSON(raw []byte) error {
	type window Window
	var wire struct {
		window
		Used *float64 `json:"used_percent"`
	}
	if !strictJSON(raw, &wire) || wire.Used == nil {
		return errRead
	}
	*w = Window(wire.window)
	w.Used = *wire.Used
	return nil
}
