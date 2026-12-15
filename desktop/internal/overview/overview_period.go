package overview

import (
	"fmt"
	"time"
)

// overviewPeriodKind は概要行の 1 枠を描く形。
type overviewPeriodKind int

const (
	overviewPeriodCurrent    overviewPeriodKind = iota // 100% 未満の読み取り
	overviewPeriodMissing                              // 読み取りの無い期待枠（— と空の track）
	overviewPeriodReached                              // 上限到達（reset の曜日と時刻）
	overviewPeriodElapsed                              // 記録した reset を過ぎた枠
	overviewPeriodRemembered                           // 100% 未満の過去記録
)

// overviewPeriod は概要行の 1 枠について、App の状態から決めた表示の材料。
// 描画は kind と文字列を写すだけで、quota の判定をしない。
type overviewPeriod struct {
	kind overviewPeriodKind
	// owner は meter の読み上げ名（statusline の枠では local の行の名前）。
	owner  string
	window Window
	old    bool
	// held は色を持つ枠（current・reached・remembered）だけで決める。
	held        bool
	value       string
	description string
	// countdown が正のときだけ残り時間を出す。
	countdown time.Duration
	// reset は上限到達の reset 表示、hint は reset 済みの次回 reset の案内。
	reset, hint string
	// tooltip は過去記録の枠全体に付ける説明。
	tooltip string
	// secondary は枠の下に常に出す副の値（未確認の早期リセットの値）。
	secondary string
}

// overviewPeriods は概要行に並べる枠を順に返す。枠が無いときは空の表示と案内を返す。
func (a *App) overviewPeriods(row Account, now time.Time) (periods []overviewPeriod, empty, emptyHint string) {
	windows := append(currentWindows(row, now), pastWindows(row, now)...)
	slots := overviewPeriodSlots(row, windows)
	if len(windows) == 0 && len(slots) == 0 {
		empty = a.text("quotaUnsupported")
		if expectsOverviewPeriods(row) {
			empty, emptyHint = a.text("noReading"), a.text("noReadingHint")
		}
		return nil, empty, emptyHint
	}
	periods = make([]overviewPeriod, 0, len(slots))
	for _, slot := range slots {
		if slot.index >= 0 {
			window := windows[slot.index]
			periods = append(periods, a.overviewPeriod(row, window, true, a.displayWindowStale(row, window, now), now))
		} else if f := row.openStatuslinePeriod(now); f.matches(slot.id) {
			local := f.localAccount(row)
			periods = append(periods, a.overviewPeriod(local, f.Window, true, a.displayWindowStale(local, f.Window, now), now))
		} else if remembered, ok := row.rememberedPeriod(slot.id); ok && remembered.visibleAt(now) {
			periods = append(periods, a.rememberedOverviewPeriod(row, remembered, now))
		} else {
			periods = append(periods, a.overviewPeriod(row, Window{ID: slot.id}, false, false, now))
		}
	}
	return periods, "", ""
}

// overviewPeriod は読み取った枠（present）か、読み取りの無い枠 w.ID の表示を決める。
func (a *App) overviewPeriod(row Account, w Window, present, old bool, now time.Time) overviewPeriod {
	p := overviewPeriod{owner: a.meterOwner(row), window: w, old: old}
	if present && w.resetElapsed(now) {
		p.kind, p.hint = overviewPeriodElapsed, a.nextWeeklyResetHint(row, w, now)
		return p
	}
	if present && w.Used >= 100 {
		return a.reachedOverviewPeriod(row, w, old, a.resetDescription(w, now, old))
	}
	deadline := w.ResetsAt
	if present {
		p.kind, p.value, p.description = overviewPeriodCurrent, usagePercent(w.Used), a.resetDescription(w, now, old)
		p.held = a.quotaReadingHeld(row)
		if note := a.currentForecastNote(row, w, now, a.readingStale(row, now)); note.label != "" {
			p.description += "\n" + note.label + "\n" + note.description
		}
	} else {
		p.kind, p.value, p.description = overviewPeriodMissing, a.text("missingValue"), a.text("unknown")
		if conflict := row.Usage.windowConflict(w.ID); conflict.ResetsAt.After(now) {
			deadline = conflict.ResetsAt
			p.description = a.statuslineConflictHint(row, w.ID, now)
			if stale, unconfirmed, ok := conflict.earlyReset(now); ok {
				// The stale provider reading keeps the period's place until a
				// provider reading confirms or rejects the early reset.
				deadline, p.value = stale.ResetsAt, a.text("earlyResetStale")+" "+usagePercent(stale.Used)
				p.secondary = fmt.Sprintf(a.text("earlyResetUnconfirmedShort"), usagePercent(unconfirmed.Used))
			} else if previous := a.lastStatuslineReading(row, conflict, now, false, exactForm); previous != "" {
				p.value = previous
			}
		}
	}
	if deadline.After(now) {
		p.countdown = deadline.Sub(now)
	}
	return p
}

func (a *App) reachedOverviewPeriod(row Account, w Window, old bool, description string) overviewPeriod {
	p := overviewPeriod{
		kind: overviewPeriodReached, owner: a.meterOwner(row), window: w, old: old, held: a.quotaReadingHeld(row),
		value: usagePercent(w.Used), description: description, reset: a.text("resetUnknown"),
	}
	if !w.ResetsAt.IsZero() {
		p.reset = a.text("resetHeading") + " " + a.localResetTime(w.ResetsAt, false)
	}
	if old {
		p.value = a.previousValue(p.value)
	}
	return p
}

func (a *App) rememberedOverviewPeriod(row Account, period rememberedQuotaPeriod, now time.Time) overviewPeriod {
	help := a.rememberedQuotaDescription(period, now, exactForm)
	if period.Used >= 100 && period.ResetsAt.After(now) {
		return a.reachedOverviewPeriod(row, period.Window, true, help)
	}
	p := overviewPeriod{
		kind: overviewPeriodRemembered, owner: a.meterOwner(row), window: period.Window, old: true,
		value: usagePercent(period.Used), description: help, tooltip: help,
	}
	if !period.ResetsAt.After(now) {
		p.kind, p.hint = overviewPeriodElapsed, a.nextWeeklyResetHint(row, period.Window, now)
	} else {
		p.countdown, p.held = period.ResetsAt.Sub(now), a.quotaReadingHeld(row)
	}
	return p
}
