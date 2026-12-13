package claude

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/freshness"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// usageExactFile is the subscription-window record in Claude's config
// directory. Claude Code does not write it: a user's statusline script does,
// from the statusline's rate_limits input. Names with a random suffix are temp
// files; only the stable name is a record.
const (
	usageExactFile      = "usage-exact.json"
	usageExactByteLimit = 1 << 20
)

// UsageFromStatusline extracts only the documented subscription windows from
// Claude Code's statusline input and returns the existing local-record format.
// Other statusline fields, including session and transcript identifiers, are
// deliberately ignored.
func UsageFromStatusline(data []byte) ([]byte, []usagelimit.Window, bool) {
	record, windows, ok := usageFromStatusline(data)
	if !ok {
		return nil, nil, false
	}
	encoded, err := json.Marshal(record)
	return encoded, windows, err == nil
}

func usageFromStatusline(data []byte) (usageExactSnapshot, []usagelimit.Window, bool) {
	in := ParseStatuslineInput(data)
	return in.snapshot, in.windows, in.usage
}

// statuslineInput, statuslineRateLimits and statuslineWindow are what kae
// reads of Claude's statusline input; every other key is ignored.
// testdata/statusline-input.schema.json documents the same keys for upstream's
// shape, and TestStatuslineInputSchema keeps the two in step. Each window
// decodes on its own, so one malformed window leaves the other readable. The
// document decodes with encoding/json, whose names match case-insensitively.
type statuslineInput struct {
	SessionID  json.RawMessage `json:"session_id"`
	RateLimits json.RawMessage `json:"rate_limits"`
}

type statuslineRateLimits struct {
	FiveHour jsontext.Value `json:"five_hour"`
	SevenDay jsontext.Value `json:"seven_day"`
}

type statuslineWindow struct {
	UsedPercentage jsontext.Value `json:"used_percentage"`
	ResetsAt       jsontext.Value `json:"resets_at"`
}

// decodeStatuslineMember decodes rate_limits or one of its windows as a decode
// into a map[string]json.RawMessage reads it: names match exactly, the last of
// duplicate names wins and invalid UTF-8 is kept.
func decodeStatuslineMember(data []byte, v any) error {
	return jsonv2.Unmarshal(data, v, jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
}

// usageFromRateLimits reads the statusline input's rate_limits member.
func usageFromRateLimits(rateLimits []byte) (usageExactSnapshot, []usagelimit.Window, bool) {
	if len(rateLimits) == 0 || string(rateLimits) == "null" {
		return usageExactSnapshot{}, nil, false
	}
	var limits statuslineRateLimits
	if err := decodeStatuslineMember(rateLimits, &limits); err != nil {
		return usageExactSnapshot{}, nil, false
	}

	record := usageExactSnapshot{SchemaVersion: 2}
	var windows []usagelimit.Window
	if window, exact, ok := parseStatuslineWindow(limits.FiveHour, constants.UsageWindowFiveHour, 300); ok {
		record.FiveHour = exact
		windows = append(windows, window)
	}
	if window, exact, ok := parseStatuslineWindow(limits.SevenDay, constants.UsageWindowSevenDay, 10080); ok {
		record.SevenDay = exact
		windows = append(windows, window)
	}
	return record, usagelimit.Normalize(windows), len(windows) > 0
}

type usageExactSnapshot struct {
	SchemaVersion int                `json:"schemaVersion"`
	Owner         string             `json:"owner,omitempty"`
	Lineage       *statuslineLineage `json:"statusline,omitempty"`
	FiveHour      *usageExactWindow  `json:"fiveHour,omitempty"`
	SevenDay      *usageExactWindow  `json:"sevenDay,omitempty"`
}

func parseStatuslineWindow(data jsontext.Value, id string, minutes int) (usagelimit.Window, *usageExactWindow, bool) {
	if len(data) == 0 || string(data) == "null" {
		return usagelimit.Window{}, nil, false
	}
	var fields statuslineWindow
	if err := decodeStatuslineMember(data, &fields); err != nil {
		return usagelimit.Window{}, nil, false
	}
	used, ok := usagelimit.ParsePercent(fields.UsedPercentage)
	if !ok {
		return usagelimit.Window{}, nil, false
	}
	exact := &usageExactWindow{UsedPercent: used}
	window := usagelimit.Window{ID: id, UsedPercent: used, Minutes: minutes}
	if raw := fields.ResetsAt; len(raw) > 0 && string(raw) != "null" {
		var number json.Number
		if err := json.Unmarshal(raw, &number); err != nil {
			return usagelimit.Window{}, nil, false
		}
		seconds, err := strconv.ParseInt(number.String(), 10, 64)
		if err != nil || seconds <= 0 || seconds >= 1e12 {
			return usagelimit.Window{}, nil, false
		}
		exact.ResetsAt = float64(seconds)
		window.ResetsAt = freshness.EpochToTime(float64(seconds))
	}
	return window, exact, true
}

// usageEndpoint is the read Claude Code's own usage view makes. The beta
// header and the client User-Agent are what that view sends; a different
// agent is throttled before it returns the windows.
const (
	usageEndpoint = "https://api.anthropic.com/api/oauth/usage"
	usageBeta     = "oauth-2025-04-20"
)

func (Claude) UsageHome(env adapter.Env) string { return configDir(env) }

// UsageRecordPath names the stable file used for local usage and alias checks.
func (Claude) UsageRecordPath(home string) string { return filepath.Join(home, usageExactFile) }

func (c Claude) LocalUsage(home string) (usagelimit.Reading, bool) {
	reading, ok := c.LocalStatuslineUsage(home, "", time.Time{}, time.Time{})
	return reading.Reading, ok
}

type StatuslineObservation struct {
	usagelimit.Window
	RecordedAt time.Time
}

type StatuslineReading struct {
	usagelimit.Reading
	Omitted          *StatuslineObservation
	ElapsedOmissions []StatuslineObservation
}

func (c Claude) LocalStatuslineUsage(home, owner string, generation, now time.Time) (StatuslineReading, bool) {
	path := c.UsageRecordPath(home)
	// A misconfigured statusline path must not wait for a pipe writer.
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return StatuslineReading{}, false
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	return readUsageExact(f, owner, generation, now)
}

func readUsageExact(f *os.File, owner string, generation, now time.Time) (StatuslineReading, bool) {
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Size() > usageExactByteLimit {
		return StatuslineReading{}, false
	}
	path := f.Name()
	data, err := io.ReadAll(io.LimitReader(f, before.Size()+1))
	if err != nil || int64(len(data)) != before.Size() {
		return StatuslineReading{}, false
	}
	windows, lineage, ok := parseUsageExact(data, owner)
	var conflicts []usagelimit.WindowConflict
	var receivedAt time.Time
	var windowRecordedAt map[string]time.Time
	var omitted *StatuslineObservation
	var elapsedOmissions []StatuslineObservation
	if owner != "" && lineage != nil {
		if !generation.Equal(lineage.Generation) {
			return StatuslineReading{}, false
		}
		omitted, elapsedOmissions = lineage.omittedStatuslineObservations(windows, generation, before.ModTime(), now)
		conflicts = lineage.recordedConflicts(generation, before.ModTime(), now)
		windows = removeConflictedWindows(windows, conflicts)
		windowRecordedAt = make(map[string]time.Time, len(windows))
		for _, w := range windows {
			period := lineage.FiveHour
			if w.ID == constants.UsageWindowSevenDay {
				period = lineage.SevenDay
			}
			if period == nil || period.Conflict || period.Reset <= period.DisputedThrough || period.Last == nil ||
				*period.Last != w.UsedPercent || period.Reset != w.ResetsAt.Unix() || period.ReceivedAt.IsZero() ||
				period.ReceivedAt.Before(generation) || period.ReceivedAt.After(before.ModTime()) || period.ReceivedAt.After(now) ||
				!period.ReceivedAt.Before(w.ResetsAt) {
				continue
			}
			at := period.ReceivedAt.UTC()
			windowRecordedAt[w.ID] = at
			if w.ResetsAt.After(now) && (receivedAt.IsZero() || at.Before(receivedAt)) {
				receivedAt = at
			}
		}
	}
	if !ok || len(windows) == 0 && len(conflicts) == 0 && omitted == nil && len(elapsedOmissions) == 0 {
		return StatuslineReading{}, false
	}
	info, err := os.Stat(path)
	if err != nil || !os.SameFile(before, info) || before.Size() != info.Size() || !before.ModTime().Equal(info.ModTime()) {
		return StatuslineReading{}, false
	}
	return StatuslineReading{Reading: usagelimit.Reading{
		Path: path, ModTime: before.ModTime(), LocalFile: before, Windows: windows,
		Conflicts: conflicts, RecordedAt: receivedAt, WindowRecordedAt: windowRecordedAt,
	}, Omitted: omitted, ElapsedOmissions: elapsedOmissions}, true
}

func (s *statuslineLineage) omittedStatuslineObservations(windows []usagelimit.Window, generation, modTime, now time.Time) (*StatuslineObservation, []StatuslineObservation) {
	if generation.IsZero() {
		return nil, nil
	}
	var open *StatuslineObservation
	var elapsed []StatuslineObservation
	for _, item := range []struct {
		period  *statuslinePeriod
		id      string
		minutes int
	}{
		{s.FiveHour, constants.UsageWindowFiveHour, 300},
		{s.SevenDay, constants.UsageWindowSevenDay, 10080},
	} {
		p := item.period
		if p == nil || p.Conflict || p.Reset <= p.DisputedThrough || p.Reset <= 0 || p.Reset >= 1e12 || p.Last == nil || !usagelimit.ValidPercent(*p.Last) ||
			p.ReceivedAt.Before(generation) || p.ReceivedAt.After(modTime) || p.ReceivedAt.After(now) ||
			slices.ContainsFunc(windows, func(w usagelimit.Window) bool { return w.ID == item.id }) {
			continue
		}
		reset := freshness.EpochToTime(float64(p.Reset))
		if reset.Year() > 9999 || !p.ReceivedAt.Before(reset) {
			continue
		}
		observation := StatuslineObservation{
			Window:     usagelimit.Window{ID: item.id, Minutes: item.minutes, UsedPercent: *p.Last, ResetsAt: reset},
			RecordedAt: p.ReceivedAt.UTC(),
		}
		if !reset.After(now) {
			elapsed = append(elapsed, observation)
		} else if open == nil {
			open = &observation
		}
	}
	return open, elapsed
}

func parseUsageExact(data []byte, owner string) ([]usagelimit.Window, *statuslineLineage, bool) {
	var doc struct {
		Owner    string             `json:"owner"`
		Lineage  *statuslineLineage `json:"statusline"`
		FiveHour *storedUsageWindow `json:"fiveHour"`
		SevenDay *storedUsageWindow `json:"sevenDay"`
	}
	if err := json.Unmarshal(data, &doc); err != nil || doc.Owner != owner {
		return nil, nil, false
	}
	var windows []usagelimit.Window
	if w, ok := doc.FiveHour.window(constants.UsageWindowFiveHour, 300); ok {
		windows = append(windows, w)
	}
	if w, ok := doc.SevenDay.window(constants.UsageWindowSevenDay, 10080); ok {
		windows = append(windows, w)
	}
	return windows, doc.Lineage, true
}

type usageExactWindow struct {
	UsedPercent float64 `json:"usedPercent"`
	ResetsAt    float64 `json:"resetsAt"`
}

type storedUsageWindow struct {
	UsedPercent json.RawMessage `json:"usedPercent"`
	ResetsAt    float64         `json:"resetsAt"`
}

func (w *storedUsageWindow) window(id string, minutes int) (usagelimit.Window, bool) {
	if w == nil {
		return usagelimit.Window{}, false
	}
	used, ok := usagelimit.ParsePercent(w.UsedPercent)
	if !ok {
		return usagelimit.Window{}, false
	}
	return usagelimit.Window{
		ID: id, UsedPercent: used, Minutes: minutes,
		ResetsAt: freshness.EpochToTime(w.ResetsAt),
	}, true
}

func (Claude) ProbeUsage(payload []byte, now time.Time) (*http.Request, bool) {
	obj, _ := decodeOAuthCredential(payload)
	token, expires, ok := claudeAccess(obj)
	if !ok || !expires.After(now) || !headerSafe(token) {
		return nil, false
	}
	req, err := http.NewRequest(http.MethodGet, usageEndpoint, nil)
	if err != nil {
		return nil, false
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("anthropic-beta", usageBeta)
	req.Header.Set("User-Agent", "claude-code/"+Claude{}.VerifiedVersion())
	return req, true
}

// HasExpiredQuotaCapture reports positive expiry evidence for a saved access token.
func (Claude) HasExpiredQuotaCapture(payload []byte, now time.Time) bool {
	obj, valid := decodeOAuthCredential(payload)
	if !valid || !jsontext.Value(payload).IsValid() {
		return false
	}
	token, expires, ok := claudeAccess(obj)
	return ok && expires.Unix() > 0 && !expires.After(now) &&
		strings.IndexFunc(token, func(r rune) bool { return r <= ' ' || r >= 0x7f }) < 0
}

func (Claude) ParseUsageBody(body []byte, _ time.Time) (usagelimit.Reading, bool) {
	var doc struct {
		FiveHour *apiUsageWindow `json:"five_hour"`
		SevenDay *apiUsageWindow `json:"seven_day"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return usagelimit.Reading{}, false
	}
	var windows []usagelimit.Window
	if w, ok := doc.FiveHour.window(constants.UsageWindowFiveHour, 300); ok {
		windows = append(windows, w)
	}
	if w, ok := doc.SevenDay.window(constants.UsageWindowSevenDay, 10080); ok {
		windows = append(windows, w)
	}
	if len(windows) == 0 {
		return usagelimit.Reading{}, false
	}
	return usagelimit.Reading{Windows: windows}, true
}

type apiUsageWindow struct {
	Utilization json.RawMessage `json:"utilization"`
	ResetsAt    string          `json:"resets_at"`
}

func (w *apiUsageWindow) window(id string, minutes int) (usagelimit.Window, bool) {
	if w == nil {
		return usagelimit.Window{}, false
	}
	used, ok := usagelimit.ParsePercent(w.Utilization)
	if !ok {
		return usagelimit.Window{}, false
	}
	out := usagelimit.Window{ID: id, UsedPercent: used, Minutes: minutes}
	if w.ResetsAt != "" {
		if t, err := time.Parse(time.RFC3339, w.ResetsAt); err == nil {
			out.ResetsAt = t.UTC()
		}
	}
	return out, true
}

func claudeAccess(obj map[string]json.RawMessage) (token string, expires time.Time, ok bool) {
	var access string
	if err := json.Unmarshal(obj["accessToken"], &access); err != nil || access == "" {
		return "", time.Time{}, false
	}
	expires = freshness.EpochToTime(freshness.NumberFrom(obj["expiresAt"]))
	if expires.IsZero() {
		return "", time.Time{}, false
	}
	return access, expires, true
}

func headerSafe(s string) bool {
	return s != "" && !strings.ContainsAny(s, " \r\n")
}
