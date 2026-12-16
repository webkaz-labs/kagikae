// Package usagelimit is the shared shape of a subscription-window reading.
// Tool adapters parse local files and remote bodies into it; cmd decides which
// reading to show and renders it. The package does no IO and holds no token.
package usagelimit

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// A window is "high" once four fifths of it is gone, and "full" at the cap.
// Both cutoffs are display policy: they decide the color of a compact cell,
// not a claim about when the upstream client itself warns.
const (
	LevelOK = iota
	LevelHigh
	LevelFull

	highPercent = 80
	fullPercent = 100
)

// Window is one subscription window. ID is a JSON contract token
// (constants.UsageWindow*). Minutes is the window length when the tool stated
// one; zero means the id already names the length.
type Window struct {
	ID          string    `json:"id"`
	UsedPercent float64   `json:"used_percent"`
	ResetsAt    time.Time `json:"resets_at,omitzero"`
	Minutes     int       `json:"minutes,omitempty"`
}

// LocalRecord identifies the selected complete line in an opened local file.
// It is kept in memory by the watch for its display assignment.
type LocalRecord struct {
	File   os.FileInfo
	Offset int64
	Digest [32]byte
}

func (r *LocalRecord) Same(other *LocalRecord) bool {
	return r != nil && other != nil && os.SameFile(r.File, other.File) &&
		r.Offset == other.Offset && r.Digest == other.Digest
}

// Reading is what a local file or a response body yielded. Path and ModTime
// identify the file a later listing must not reassign to a different account
// while the file is unchanged. Both are empty for a remote reading. LocalFile
// identifies the opened file for alias detection when supplied by the reader.
type Reading struct {
	Path             string
	ModTime          time.Time
	RecordedAt       time.Time
	LocalFile        os.FileInfo  `json:"-"`
	Record           *LocalRecord `json:"-"`
	Windows          []Window
	Conflicts        []WindowConflict
	WindowRecordedAt map[string]time.Time `json:"-"`
}

type WindowConflict struct {
	ID           string           `json:"id"`
	Reason       string           `json:"reason"`
	ResetsAt     time.Time        `json:"resets_at"`
	LastCallback *CallbackReading `json:"last_callback,omitempty"`
	// StaleReading and Unconfirmed describe an unconfirmed early reset: the
	// provider reading of the earlier period it would end, and the local
	// reading of the period that ends at ResetsAt.
	StaleReading *StaleReading    `json:"stale_reading,omitempty"`
	Unconfirmed  *CallbackReading `json:"unconfirmed_reading,omitempty"`
	// Compared marks a conflict found by comparing a record with an older
	// provider reading rather than by the record itself; any newer provider
	// reading settles it.
	Compared bool `json:"-"`
}

// StaleReading is a provider reading kept for display after a newer local
// record suggests that its period ended early.
type StaleReading struct {
	CallbackReading
	ResetsAt time.Time `json:"resets_at"`
}

// EarlyResetReadings returns an unconfirmed early reset's stale provider
// window and unconfirmed window while the stale window is still open.
func (c WindowConflict) EarlyResetReadings(now time.Time) (stale, unconfirmed Window, ok bool) {
	s, u := c.StaleReading, c.Unconfirmed
	if c.Reason != constants.QuotaEarlyResetUnconfirmed || s == nil || u == nil || !s.ResetsAt.After(now) {
		return Window{}, Window{}, false
	}
	return Window{ID: c.ID, UsedPercent: s.UsedPercent, ResetsAt: s.ResetsAt},
		Window{ID: c.ID, UsedPercent: u.UsedPercent, ResetsAt: c.ResetsAt}, true
}

type CallbackReading struct {
	UsedPercent float64   `json:"used_percent"`
	ObservedAt  time.Time `json:"observed_at"`
}

func (c WindowConflict) PreviousAt(now time.Time) *CallbackReading {
	previous := c.LastCallback
	if previous == nil || previous.ObservedAt.IsZero() || previous.ObservedAt.After(now) ||
		!c.ResetsAt.After(now) || !ValidPercent(previous.UsedPercent) {
		return nil
	}
	return previous
}

// ValidPercent reports whether a measured percentage is within the window's bounds.
func ValidPercent(used float64) bool { return used >= 0 && used <= fullPercent }

// ParsePercent reads a single JSON value so a malformed percentage cannot
// discard another window in the same record.
func ParsePercent(data []byte) (float64, bool) {
	var used *float64
	if json.Unmarshal(data, &used) != nil || used == nil || !ValidPercent(*used) {
		return 0, false
	}
	return *used, true
}

// NotStarted reports a window the provider has not opened yet: no usage and no
// reset time. It counts as fully remaining rather than as a missing reset.
func NotStarted(used float64, reset time.Time) bool { return used == 0 && reset.IsZero() }

// ResetElapsed reports whether the window has a known reset at or before now.
func (w Window) ResetElapsed(now time.Time) bool {
	return !w.ResetsAt.IsZero() && !w.ResetsAt.After(now)
}

// Fresh keeps valid windows whose reset is still ahead or unknown.
func Fresh(windows []Window, now time.Time) []Window {
	out := make([]Window, 0, len(windows))
	for _, w := range windows {
		if w.ID == "" || !ValidPercent(w.UsedPercent) {
			continue
		}
		if w.ResetElapsed(now) {
			continue
		}
		out = append(out, w)
	}
	return out
}

// Normalize orders windows the way every listing shows them: the shorter
// known window first, then any other window by its length.
func Normalize(windows []Window) []Window {
	out := append([]Window(nil), windows...)
	sort.SliceStable(out, func(i, j int) bool {
		return rank(out[i]) < rank(out[j])
	})
	return out
}

func rank(w Window) int {
	switch w.ID {
	case constants.UsageWindowFiveHour:
		return 0
	case constants.UsageWindowSevenDay:
		return 1
	default:
		if w.Minutes > 0 {
			return 1000 + w.Minutes
		}
		return 2000
	}
}

// CompareParts orders parts by their windows as Normalize orders windows.
func CompareParts(a, b Part) int {
	return rank(Window{ID: a.ID, Minutes: a.Minutes}) - rank(Window{ID: b.ID, Minutes: b.Minutes})
}

// Level is this window's attention state.
func (w Window) Level() int {
	switch {
	case w.UsedPercent >= fullPercent:
		return LevelFull
	case w.UsedPercent >= highPercent:
		return LevelHigh
	default:
		return LevelOK
	}
}

// Part is one window of a compact cell, split so a renderer can style the
// percent and the time left separately. Reset is empty when there is no
// deadline to count down to. ResetsAt retains the deadline for absolute-date views.
type Part struct {
	ID          string
	Minutes     int
	Label       string
	Percent     string
	UsedPercent float64
	Reset       string
	ResetsAt    time.Time
	Level       int
}

// Text is the part as plain text: "5h 16%" or "5h 16% (2h13m)".
func (p Part) Text() string {
	return p.Render(plain, plain)
}

// Render is Text with the percent and the parenthesized countdown passed
// through their own styling.
func (p Part) Render(percent, reset func(string) string) string {
	if p.Reset == "" {
		return p.Label + " " + percent(p.Percent)
	}
	return p.Label + " " + percent(p.Percent) + " " + reset("("+p.Reset+")")
}

func plain(s string) string { return s }

// Parts lists windows in display order. A zero now, a window without a reset,
// or a reset that is not after now leaves Reset empty.
func Parts(windows []Window, now time.Time) []Part {
	parts := make([]Part, 0, len(windows))
	for _, w := range Normalize(windows) {
		part := Part{ID: w.ID, Minutes: w.Minutes, Label: w.Label(), Percent: percent(w.UsedPercent), UsedPercent: w.UsedPercent, Level: w.Level(), ResetsAt: w.ResetsAt}
		if !now.IsZero() && w.ResetsAt.After(now) {
			part.Reset = CompactDuration(w.ResetsAt.Sub(now))
		}
		parts = append(parts, part)
	}
	return parts
}

// Format renders a compact cell such as "5h 16% · 7d 95%". An empty result
// means there is nothing to show; callers print their own placeholder.
func Format(windows []Window) string {
	return FormatAt(windows, time.Time{})
}

// FormatAt is Format with the time left until each window resets, as in
// "5h 16% (2h13m) · 7d 95% (3d4h)".
func FormatAt(windows []Window, now time.Time) string {
	parts := Parts(windows, now)
	texts := make([]string, len(parts))
	for i, p := range parts {
		texts[i] = p.Text()
	}
	return strings.Join(texts, Separator)
}

// Separator joins the parts of a compact cell.
const Separator = " · "

// CompactDuration renders a duration in the two largest units: "3d4h",
// "2h13m", or "45m", truncated. It is both a window's countdown and a
// reading's age. Anything under a minute, a negative duration included,
// reads "1m": a zero countdown would look already reset, and a zero or
// negative age would claim a reading newer than kae can know it is.
func CompactDuration(d time.Duration) string {
	minutes := int(d / time.Minute)
	switch {
	case minutes < 1:
		return "1m"
	case minutes < 60:
		return fmt.Sprintf("%dm", minutes)
	case minutes < 1440:
		return fmt.Sprintf("%dh%dm", minutes/60, minutes%60)
	default:
		return fmt.Sprintf("%dd%dh", minutes/1440, minutes%1440/60)
	}
}

// Label is the compact period name used in human subscription reports.
func (w Window) Label() string {
	switch w.ID {
	case constants.UsageWindowFiveHour:
		return "5h"
	case constants.UsageWindowSevenDay:
		return "7d"
	}
	if w.Minutes <= 0 {
		return w.ID
	}
	if w.Minutes%1440 == 0 {
		return fmt.Sprintf("%dd", w.Minutes/1440)
	}
	if w.Minutes%60 == 0 {
		return fmt.Sprintf("%dh", w.Minutes/60)
	}
	return fmt.Sprintf("%dm", w.Minutes)
}

func percent(p float64) string {
	if p < 0 {
		p = 0
	}
	if p > fullPercent {
		p = fullPercent
	}
	if p >= fullPercent-0.5 && p < fullPercent {
		return "<100%"
	}
	return fmt.Sprintf("%.0f%%", p)
}

// Length is the window's duration: its reported minutes, or the standard
// length of a named window; zero when neither is known.
func (w Window) Length() time.Duration {
	minutes := w.Minutes
	if minutes <= 0 {
		switch w.ID {
		case constants.UsageWindowFiveHour:
			minutes = 300
		case constants.UsageWindowSevenDay:
			minutes = 10080
		}
	}
	return time.Duration(minutes) * time.Minute
}

// ResetTolerance is how far two reported resets of one Claude period can
// differ.
const ResetTolerance = time.Second

// StatuslineResetTolerance is how far a Claude statusline reset can differ
// from a provider reset of the same period (PRODUCT.md § Early provider
// resets). Provider resets were measured up to 1.003 s from the statusline's
// whole-minute reset; the half second over ResetTolerance is margin above that
// and follows ResetTolerance if measurements change it.
const StatuslineResetTolerance = ResetTolerance + time.Second/2

// ResetsLaterThan reports whether w resets after r beyond tolerance.
func (w Window) ResetsLaterThan(r time.Time, tolerance time.Duration) bool {
	return w.ResetsAt.After(r.Add(tolerance))
}

// InterruptedBy reports whether a period of w's window that resets at later
// would have started before w's reset, beyond tolerance: an early reset
// (PRODUCT.md § Early provider resets).
func (w Window) InterruptedBy(later time.Time, tolerance time.Duration) bool {
	length := w.Length()
	return !w.ResetsAt.IsZero() && length > 0 && w.ResetsAt.Before(later.Add(-tolerance)) &&
		later.Add(-length).Before(w.ResetsAt.Add(-tolerance))
}

// IDForMinutes maps a window length onto the contract id when the length is
// one kae already names, and a stable fallback otherwise.
func IDForMinutes(minutes int) string {
	switch minutes {
	case 300:
		return constants.UsageWindowFiveHour
	case 10080:
		return constants.UsageWindowSevenDay
	default:
		if minutes <= 0 {
			return ""
		}
		return fmt.Sprintf("window_%d", minutes)
	}
}
