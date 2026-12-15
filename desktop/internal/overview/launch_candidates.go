package overview

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

type launchWindow struct {
	ID        string    `json:"id"`
	Minutes   int       `json:"minutes"`
	Used      *float64  `json:"used_percent"`
	Remaining *float64  `json:"remaining_percent"`
	ResetsAt  time.Time `json:"resets_at"`
}

type launchAdvice struct {
	incompleteTiming     bool
	toolRecheck          time.Time
	tool                 string
	Account              string         `json:"account"`
	Generation           time.Time      `json:"quota_generation"`
	Eligible             *bool          `json:"eligible"`
	ValidUntil           time.Time      `json:"valid_until"`
	Reason               string         `json:"reason"`
	PermissionObservedAt time.Time      `json:"permission_observed_at"`
	Source               string         `json:"source"`
	ObservedAt           time.Time      `json:"observed_at"`
	Windows              []launchWindow `json:"windows"`
	MinRemaining         *float64       `json:"min_remaining_percent"`
	Required             []string       `json:"required_windows"`
	Limiting             string         `json:"limiting_window"`
	RecheckAt            time.Time      `json:"recheck_at"`
	evaluatedAt          time.Time
}

func (s quotaSnapshot) launchAdvice(now time.Time) map[[2]string]*launchAdvice {
	var report struct {
		EvaluatedAt time.Time `json:"evaluated_at"`
		Tools       []struct {
			Tool      string         `json:"tool"`
			Status    string         `json:"status"`
			RecheckAt time.Time      `json:"recheck_at"`
			Timing    string         `json:"recheck_timing"`
			Accounts  []launchAdvice `json:"accounts"`
		} `json:"tools"`
	}
	if s.Phase != "complete" || len(s.LaunchCandidates) == 0 || !strictJSON(s.LaunchCandidates, &report) ||
		report.Tools == nil || report.EvaluatedAt.Before(s.ObservedAt) || report.EvaluatedAt.After(now) {
		return nil
	}
	generations := map[[2]string]time.Time{}
	for _, row := range s.Accounts {
		generations[[2]string{row.Tool, row.Name}] = row.QuotaGeneration.Time
	}
	out := map[[2]string]*launchAdvice{}
	seen := map[string]bool{}
	for _, tool := range report.Tools {
		if (tool.Tool != "claude" && tool.Tool != "codex") || seen[tool.Tool] || len(tool.Accounts) == 0 || !slices.Contains([]string{"selected", "no_eligible_account"}, tool.Status) ||
			!slices.Contains([]string{"", "known", "incomplete"}, tool.Timing) {
			return nil
		}
		if (!tool.RecheckAt.IsZero() && (!tool.RecheckAt.After(report.EvaluatedAt) || tool.Timing == "")) || (tool.Timing == "known" && tool.RecheckAt.IsZero()) || (tool.Status == "selected" && tool.Timing != "") {
			return nil
		}
		seen[tool.Tool] = true
		selected, eligible := 0, 0
		var earliestRecheck time.Time
		for i := range tool.Accounts {
			row := &tool.Accounts[i]
			key := [2]string{tool.Tool, row.Account}
			generation, ok := generations[key]
			if !ok || out[key] != nil || !generation.Equal(row.Generation) || !row.valid(tool.Tool, report.EvaluatedAt) {
				return nil
			}
			row.evaluatedAt = report.EvaluatedAt
			row.incompleteTiming = tool.Timing == "incomplete"
			row.tool = tool.Tool
			row.toolRecheck = tool.RecheckAt
			out[key] = row
			if !row.RecheckAt.IsZero() && (earliestRecheck.IsZero() || row.RecheckAt.Before(earliestRecheck)) {
				earliestRecheck = row.RecheckAt
			}
			if *row.Eligible {
				eligible++
			}
			if row.Reason == "selected" {
				selected++
			}
		}
		if tool.Status == "selected" && selected != 1 || tool.Status == "no_eligible_account" && (eligible != 0 || !tool.RecheckAt.Equal(earliestRecheck)) {
			return nil
		}
	}
	return out
}

func (r *launchAdvice) valid(tool string, evaluated time.Time) bool {
	if r.Generation.After(evaluated) || r.Eligible == nil || r.Windows == nil || r.ObservedAt.After(evaluated) {
		return false
	}
	if _, ok := messages["launchReason_"+r.Reason]; !ok {
		return false
	}
	if r.Reason == "ordinary_usage_denied" && tool != "codex" {
		return false
	}
	if at := r.PermissionObservedAt; !at.IsZero() &&
		(r.Reason != "ordinary_usage_denied" || r.Generation.IsZero() || at.Before(r.Generation) || at.After(evaluated)) {
		return false
	}
	if r.Source != "unknown" && r.Source != "remote" && !(r.Source == "codex_rollout" && tool == "codex") && !(r.Source == "claude_statusline" && tool == "claude") {
		return false
	}
	for _, w := range r.Windows {
		if w.ID == "" || w.Used == nil || w.Remaining == nil || *w.Used < 0 || *w.Used > 100 || *w.Remaining != 100-*w.Used {
			return false
		}
	}
	eligible := slices.Contains([]string{"selected", "lower_headroom", "account_name_tiebreak"}, r.Reason)
	if eligible != *r.Eligible {
		return false
	}
	if eligible {
		if r.Generation.IsZero() || !r.ValidUntil.After(evaluated) || r.ObservedAt.Before(r.Generation) || r.Source == "unknown" || r.MinRemaining == nil || *r.MinRemaining <= 0 || *r.MinRemaining > 100 || len(r.Required) == 0 || !slices.Contains(r.Required, r.Limiting) {
			return false
		}
		for _, id := range r.Required {
			matched := false
			for _, w := range r.Windows {
				if w.ID != id {
					continue
				}
				// A window at 0% without a reset has not started and sets no deadline.
				notStarted := *w.Used == 0 && w.ResetsAt.IsZero()
				if matched || !notStarted && w.ResetsAt.Before(r.ValidUntil) || *w.Remaining < *r.MinRemaining || id == r.Limiting && *w.Remaining != *r.MinRemaining {
					return false
				}
				matched = true
			}
			if !matched {
				return false
			}
		}
	}
	return r.RecheckAt.IsZero() || r.Reason == "exhausted" && r.RecheckAt.After(evaluated)
}

func (r Account) currentLaunchAdvice(now time.Time) *launchAdvice {
	advice := r.launchAdvice
	if advice == nil || advice.Generation.IsZero() || now.Before(advice.evaluatedAt) || !advice.Generation.Equal(r.QuotaGeneration.Time) ||
		!advice.toolRecheck.IsZero() && !now.Before(advice.toolRecheck) || !advice.ValidUntil.IsZero() && !now.Before(advice.ValidUntil) || !advice.RecheckAt.IsZero() && !now.Before(advice.RecheckAt) {
		return nil
	}
	return advice
}

func (a *App) launchAdviceDetail(r *launchAdvice) string {
	return a.launchAdviceText(r, exactForm)
}

// launchAdviceText is the launch advice detail with its times, to the minute,
// in the chosen form.
func (a *App) launchAdviceText(r *launchAdvice, form timeForm) string {
	reason := a.text("launchReason_" + r.Reason)
	if r.Limiting != "" {
		reason += " (" + a.windowName(Window{ID: r.Limiting}) + ")"
	}
	parts := []string{reason}
	switch {
	case !r.PermissionObservedAt.IsZero():
		parts = append(parts, a.text("quotaAppServerReceived")+" "+minuteTime(r.PermissionObservedAt, form))
	case r.Reason == "ordinary_usage_denied" || r.Reason == "blocked" || r.Reason == statuslineConflictReason ||
		r.Reason == earlyResetReason || r.ObservedAt.IsZero():
		parts = append(parts, fmt.Sprintf(a.text("launchChecked"), minuteTime(r.evaluatedAt, form)))
	default:
		key := "quotaRecordTime"
		switch r.Source {
		case "remote":
			key = "launchProviderReading"
		case "codex_rollout":
			key = "launchCodexRecord"
		case "claude_statusline":
			key = "launchClaudeRecord"
		}
		parts = append(parts, a.text(key)+" "+minuteTime(r.ObservedAt, form))
	}
	if !r.RecheckAt.IsZero() && !r.RecheckAt.Equal(r.toolRecheck) {
		parts = append(parts, fmt.Sprintf(a.text("launchRecheck"), minuteTime(r.RecheckAt, form)))
	}
	if !r.toolRecheck.IsZero() {
		parts = append(parts, fmt.Sprintf(a.text("launchToolRecheck"), r.tool, minuteTime(r.toolRecheck, form)))
	}
	if r.incompleteTiming {
		parts = append(parts, a.text("launchTimingIncomplete"))
	}
	return strings.Join(parts, a.separator())
}
