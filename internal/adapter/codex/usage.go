package codex

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/freshness"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// usageEndpoint is the ChatGPT-backend read the Codex client uses for plan
// windows. It is not a documented public API; the local session record is
// preferred, and this is only the fill-in when that record is absent.
const usageEndpoint = "https://chatgpt.com/backend-api/wham/usage"

// sessionHead caps the rollout's first line, its session_meta, which carries
// the session's instructions and so can be long. A longer line names no creator.
const sessionHead = 1 << 20

// sessionTail is how much of a rollout file is read from the end. Rate-limit
// events are written as the session goes, so the latest one is at the tail;
// reading the whole file would drag a large session into every listing.
const sessionTail = 2 << 20

func (Codex) UsageHome(env adapter.Env) string { return codexHome(env) }

func (c Codex) LocalUsage(home string) (usagelimit.Reading, bool) {
	reading, _, ok := c.LocalUsageWithCreator(home, nil)
	return reading, ok
}

// LocalUsageWithCreator reads the creator key only when wantCreator accepts
// the candidate reading. Both reads are bounded by the size captured at open.
func (Codex) LocalUsageWithCreator(home string, wantCreator func(usagelimit.Reading) bool) (usagelimit.Reading, *adapter.ResidentAccount, bool) {
	files := newestJSONL(filepath.Join(home, "sessions"), 8)
	for _, candidate := range files {
		if reading, creator, ok := candidate.readUsage(wantCreator); ok {
			return reading, creator, true
		}
	}
	return usagelimit.Reading{}, nil, false
}

// readUsageCreator reads the creating login from the first line. A missing
// or unrecognized header has no creator, while an I/O failure discards the read.
func readUsageCreator(f *os.File, size int64) (*adapter.ResidentAccount, error) {
	n := min(size, sessionHead+1)
	line, err := bufio.NewReader(io.NewSectionReader(f, 0, n)).ReadBytes('\n')
	if err == io.EOF && int64(len(line)) != n {
		return nil, io.ErrUnexpectedEOF
	}
	if err != nil && err != io.EOF {
		return nil, err
	}
	line = bytes.TrimRight(line, "\r\n")
	if len(line) > sessionHead {
		return nil, nil
	}
	var doc struct {
		Type    string `json:"type"`
		Payload struct {
			CreatorAccountID string `json:"creator_account_id"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &doc) != nil || doc.Type != "session_meta" {
		return nil, nil
	}
	creator, ok := adapter.NewResidentAccount(doc.Payload.CreatorAccountID)
	if !ok {
		return nil, nil
	}
	return &creator, nil
}

func (Codex) ProbeUsage(payload []byte, now time.Time) (*http.Request, bool) {
	token, accountID, expires, ok := codexAccess(payload)
	if !ok || !expires.After(now) {
		return nil, false
	}
	return usageRequest(token, accountID)
}

func usageRequest(token, accountID string) (*http.Request, bool) {
	if !headerSafe(token) || (accountID != "" && !headerSafe(accountID)) {
		return nil, false
	}
	req, err := http.NewRequest(http.MethodGet, usageEndpoint, nil)
	if err != nil {
		return nil, false
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if accountID != "" {
		req.Header.Set("ChatGPT-Account-Id", accountID)
	}
	return req, true
}

func (Codex) ParseUsageBody(body []byte, now time.Time) (usagelimit.Reading, bool) {
	return readingFromCodexJSON(body, now, true)
}

func codexAccess(payload []byte) (token, accountID string, expires time.Time, ok bool) {
	var doc struct {
		Tokens struct {
			AccessToken string `json:"access_token"`
			AccountID   string `json:"account_id"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal(payload, &doc); err != nil || doc.Tokens.AccessToken == "" {
		return "", "", time.Time{}, false
	}
	expires, ok = freshness.JWTExpiry(doc.Tokens.AccessToken)
	if !ok {
		return "", "", time.Time{}, false
	}
	return doc.Tokens.AccessToken, doc.Tokens.AccountID, expires, true
}

func headerSafe(s string) bool {
	return !strings.ContainsAny(s, " \r\n")
}

type rateWindow struct {
	UsedPercent        json.RawMessage `json:"used_percent"`
	WindowMinutes      int             `json:"window_minutes"`
	LimitWindowSeconds int             `json:"limit_window_seconds"`
	ResetsAt           float64         `json:"resets_at"`
	ResetAfterSeconds  float64         `json:"reset_after_seconds"`
	ResetAt            json.RawMessage `json:"reset_at"`
}

func (w *rateWindow) window(now time.Time) (usagelimit.Window, bool) {
	if w == nil {
		return usagelimit.Window{}, false
	}
	used, ok := usagelimit.ParsePercent(w.UsedPercent)
	if !ok {
		return usagelimit.Window{}, false
	}
	minutes := w.WindowMinutes
	if minutes == 0 && w.LimitWindowSeconds > 0 {
		minutes = w.LimitWindowSeconds / 60
	}
	id := usagelimit.IDForMinutes(minutes)
	if id == "" {
		return usagelimit.Window{}, false
	}
	resetsAt := freshness.EpochToTime(w.ResetsAt)
	if resetsAt.IsZero() && !now.IsZero() && w.ResetAfterSeconds > 0 {
		resetsAt = now.Add(time.Duration(w.ResetAfterSeconds * float64(time.Second)))
	}
	return usagelimit.Window{
		ID: id, UsedPercent: used, Minutes: minutes,
		ResetsAt: resetsAt,
	}, true
}

// windowsFromPair reports whether the two measurements agree, even when
// neither window is usable.
func windowsFromPair(primary, secondary *rateWindow, now time.Time) ([]usagelimit.Window, bool) {
	var windows []usagelimit.Window
	if w, ok := primary.window(now); ok {
		windows = append(windows, w)
	}
	if w, ok := secondary.window(now); ok {
		if len(windows) > 0 && windows[0].Minutes == w.Minutes {
			if windows[0].UsedPercent != w.UsedPercent || !windows[0].ResetsAt.Equal(w.ResetsAt) {
				return nil, false
			}
			return windows, true
		}
		windows = append(windows, w)
	}
	return windows, true
}

// readingFromCodexJSON accepts both shapes Codex leaves behind: a session
// event's rate_limits (primary / secondary, minutes) and the usage response's
// rate_limit (primary_window / secondary_window, seconds).
func readingFromCodexJSON(data []byte, now time.Time, network bool) (usagelimit.Reading, bool) {
	var event struct {
		Payload struct {
			RateLimits *struct {
				Primary   *rateWindow `json:"primary"`
				Secondary *rateWindow `json:"secondary"`
			} `json:"rate_limits"`
		} `json:"payload"`
		RateLimit *struct {
			Primary   *rateWindow `json:"primary_window"`
			Secondary *rateWindow `json:"secondary_window"`
		} `json:"rate_limit"`
	}
	if err := json.Unmarshal(data, &event); err != nil {
		return usagelimit.Reading{}, false
	}
	if event.Payload.RateLimits != nil {
		if windows, ok := windowsFromPair(event.Payload.RateLimits.Primary, event.Payload.RateLimits.Secondary, now); ok && len(windows) > 0 {
			reading := usagelimit.Reading{Windows: windows}
			if !network {
				reading.RecordedAt = rolloutRecordedAt(data)
			}
			return reading, true
		}
	}
	if event.RateLimit != nil {
		if network {
			for _, w := range []*rateWindow{event.RateLimit.Primary, event.RateLimit.Secondary} {
				if w == nil || !freshness.EpochToTime(w.ResetsAt).IsZero() {
					continue
				}
				// The upstream network snapshot defines reset_at as i32 Unix
				// seconds. Local rollout decoding intentionally does not use it.
				var seconds int32
				if json.Unmarshal(w.ResetAt, &seconds) == nil && seconds > 0 {
					w.ResetsAt = float64(seconds)
				}
			}
		}
		windows, ok := windowsFromPair(event.RateLimit.Primary, event.RateLimit.Secondary, now)
		return usagelimit.Reading{Windows: windows}, ok && len(windows) > 0
	}
	return usagelimit.Reading{}, false
}

func rolloutRecordedAt(data []byte) time.Time {
	var event struct {
		Type      string `json:"type"`
		Timestamp string `json:"timestamp"`
		Payload   struct {
			Type string `json:"type"`
		} `json:"payload"`
	}
	if json.Unmarshal(data, &event) != nil || event.Type != "event_msg" || event.Payload.Type != "token_count" {
		return time.Time{}
	}
	recordedAt, err := time.Parse(time.RFC3339Nano, event.Timestamp)
	if err != nil {
		return time.Time{}
	}
	return recordedAt
}

type rolloutLine struct {
	data   []byte
	offset int
}

func newestRateLimits(tail []byte) (usagelimit.Reading, rolloutLine, bool) {
	for end := len(tail); end > 0; {
		// Excluding the final byte also skips the current line's newline.
		start := bytes.LastIndexByte(tail[:end-1], '\n') + 1
		line := tail[start:end]
		if bytes.Contains(line, []byte("rate_limit")) {
			if reading, ok := readingFromCodexJSON(bytes.TrimSpace(line), time.Time{}, false); ok {
				return reading, rolloutLine{data: line, offset: start}, true
			}
		}
		end = start
	}
	return usagelimit.Reading{}, rolloutLine{}, false
}

func (line rolloutLine) record(f *os.File, info os.FileInfo, tailLength int) *usagelimit.LocalRecord {
	if !bytes.HasSuffix(line.data, []byte{'\n'}) {
		return nil
	}
	offset := info.Size() - int64(tailLength) + int64(line.offset)
	if line.offset == 0 && offset > 0 {
		var prior [1]byte
		if _, err := f.ReadAt(prior[:], offset-1); err != nil || prior[0] != '\n' {
			return nil
		}
	}
	return &usagelimit.LocalRecord{File: info, Offset: offset, Digest: sha256.Sum256(line.data)}
}

type rolloutCandidate struct {
	path string
	info os.FileInfo
}

func newestJSONL(dir string, n int) []rolloutCandidate {
	hits := make([]rolloutCandidate, 0, n)
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		at := sort.Search(len(hits), func(i int) bool {
			return info.ModTime().After(hits[i].info.ModTime())
		})
		if at == n {
			return nil
		}
		if len(hits) < n {
			hits = append(hits, rolloutCandidate{})
		}
		copy(hits[at+1:], hits[at:])
		hits[at] = rolloutCandidate{path: path, info: info}
		return nil
	})
	return hits
}

func (c rolloutCandidate) readUsage(wantCreator func(usagelimit.Reading) bool) (usagelimit.Reading, *adapter.ResidentAccount, bool) {
	f, err := os.Open(c.path)
	if err != nil {
		return usagelimit.Reading{}, nil, false
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() || !os.SameFile(c.info, before) {
		return usagelimit.Reading{}, nil, false
	}
	tail, err := readTail(f, before.Size())
	if err != nil {
		return usagelimit.Reading{}, nil, false
	}
	reading, line, ok := newestRateLimits(tail)
	if !ok {
		return usagelimit.Reading{}, nil, false
	}
	reading.Path = c.path
	reading.ModTime = before.ModTime()
	reading.Record = line.record(f, before, len(tail))
	if reading.RecordedAt.After(reading.ModTime) {
		reading.RecordedAt = time.Time{}
	}
	var creator *adapter.ResidentAccount
	if wantCreator != nil && wantCreator(reading) {
		creator, err = readUsageCreator(f, before.Size())
		if err != nil {
			return usagelimit.Reading{}, nil, false
		}
	}
	after, err := os.Lstat(c.path)
	if err != nil || !os.SameFile(before, after) {
		return usagelimit.Reading{}, nil, false
	}
	// Growth is expected for an append-only rollout. Keep its captured prefix
	// and time while rejecting observable truncation and same-size rewrites.
	if after.Size() < before.Size() || (after.Size() == before.Size() && !after.ModTime().Equal(before.ModTime())) {
		return usagelimit.Reading{}, nil, false
	}
	return reading, creator, true
}

func readTail(f *os.File, size int64) ([]byte, error) {
	tail := make([]byte, min(size, sessionTail))
	_, err := f.ReadAt(tail, size-int64(len(tail)))
	return tail, err
}

var _ adapter.UsageCreator = Codex{}
