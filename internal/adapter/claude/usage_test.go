package claude

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// usageFromStatuslineCases are statusline inputs Claude writes, with the
// windows each yields; TestStatuslineInputFixturesMatchSchema validates them.
var usageFromStatuslineCases = []struct {
	name       string
	input      string
	wantFormat string
	wantKeys   []string
}{
	{
		name:       "both windows ignores unrelated fields",
		input:      `{"session_id":"SECRET-SESSION","transcript_path":"SECRET-PATH","rate_limits":{"five_hour":{"used_percentage":42.5,"resets_at":1800000000},"seven_day":{"used_percentage":80,"resets_at":1800003600}},"other":"SECRET-OTHER"}`,
		wantFormat: "5h 42% · 7d 80%", wantKeys: []string{"fiveHour", "sevenDay"},
	},
	{
		name:       "one window",
		input:      `{"rate_limits":{"five_hour":{"used_percentage":12,"resets_at":1800000000}}}`,
		wantFormat: "5h 12%", wantKeys: []string{"fiveHour"},
	},
	{
		name:       "one window with missing reset",
		input:      `{"rate_limits":{"seven_day":{"used_percentage":12}}}`,
		wantFormat: "7d 12%", wantKeys: []string{"sevenDay"},
	},
}

func TestUsageFromStatusline(t *testing.T) {
	for _, tc := range usageFromStatuslineCases {
		t.Run(tc.name, func(t *testing.T) {
			body, windows, ok := UsageFromStatusline([]byte(tc.input))
			if !ok || usagelimit.Format(windows) != tc.wantFormat {
				t.Fatalf("windows = %v, ok=%v", windows, ok)
			}
			var got map[string]json.RawMessage
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tc.wantKeys)+1 || string(got["schemaVersion"]) != "2" {
				t.Fatalf("record fields = %s", body)
			}
			for _, key := range tc.wantKeys {
				if len(got[key]) == 0 {
					t.Fatalf("missing %s in %s", key, body)
				}
			}
			for _, secret := range []string{"SECRET-SESSION", "SECRET-PATH", "SECRET-OTHER", "session_id", "transcript_path"} {
				if strings.Contains(string(body), secret) {
					t.Fatalf("record leaked %q: %s", secret, body)
				}
			}
		})
	}
}

// The rate_limits members decode as a map[string]json.RawMessage did: the last
// of duplicate names wins and invalid UTF-8 in a member kae ignores is kept.
func TestRateLimitsMembersReadLikeAMap(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"duplicate window", `{"rate_limits":{"five_hour":{"used_percentage":99},"five_hour":{"used_percentage":12}}}`, "5h 12%"},
		{"duplicate percentage", `{"rate_limits":{"five_hour":{"used_percentage":99,"used_percentage":12}}}`, "5h 12%"},
		{"invalid UTF-8 beside a window", "{\"rate_limits\":{\"note\":\"\xff\",\"five_hour\":{\"used_percentage\":12}}}", "5h 12%"},
		{"invalid UTF-8 inside a window", "{\"rate_limits\":{\"five_hour\":{\"note\":\"\xff\",\"used_percentage\":12}}}", "5h 12%"},
	} {
		if _, windows, ok := UsageFromStatusline([]byte(tc.input)); !ok || usagelimit.Format(windows) != tc.want {
			t.Errorf("%s: windows = %v, ok = %v; want %s", tc.name, windows, ok, tc.want)
		}
	}
}

func TestUsageFromStatuslineRejectsInvalidPayload(t *testing.T) {
	for _, input := range []string{
		`{`, `{}`, `{"rate_limits":null}`, `{"rate_limits":[]}`,
		`{"rate_limits":{"five_hour":{"used_percentage":101,"resets_at":1800000000}}}`,
		`{"rate_limits":{"five_hour":{"used_percentage":null,"resets_at":1800000000}}}`,
		`{"rate_limits":{"five_hour":{"resets_at":1800000000}}}`,
		`{"rate_limits":{"five_hour":{"used_percentage":10,"resets_at":0}}}`,
		`{"rate_limits":{"five_hour":{"used_percentage":10,"resets_at":-1}}}`,
		`{"rate_limits":{"five_hour":{"used_percentage":10,"resets_at":1000000000000}}}`,
		`{"rate_limits":{"five_hour":{"used_percentage":10,"resets_at":1e100}}}`,
		`{"rate_limits":{"FIVE_HOUR":{"used_percentage":10}}}`,
		`{"rate_limits":{"five_hour":{"Used_Percentage":10}}}`,
	} {
		if _, _, ok := UsageFromStatusline([]byte(input)); ok {
			t.Errorf("accepted invalid payload %s", input)
		}
	}
}

func TestLocalUsageReadsTheStableFile(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "usage-exact.json")
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(home, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("usage-exact.json", `{"schemaVersion":2,"fiveHour":{"usedPercent":16,"resetsAt":1800000000},"sevenDay":{"usedPercent":95,"resetsAt":1800003600}}`)
	// A temp sibling must not be read in place of the stable name.
	write("usage-exact.json.abc", `{"fiveHour":{"usedPercent":99,"resetsAt":1800000000}}`)
	reading, ok := (Claude{}).LocalUsage(home)
	if !ok || reading.Path != path {
		t.Fatalf("reading = %+v ok=%v", reading, ok)
	}
	if got, want := usagelimit.Format(reading.Windows), "5h 16% · 7d 95%"; got != want {
		t.Fatalf("Format = %q, want %q", got, want)
	}
}

func TestLocalUsageSkipsPipeWithoutWaitingForWriter(t *testing.T) {
	home := t.TempDir()
	if err := unix.Mkfifo(filepath.Join(home, usageExactFile), 0o600); err != nil {
		t.Fatal(err)
	}
	read := make(chan bool, 1)
	go func() {
		_, ok := (Claude{}).LocalUsage(home)
		read <- ok
	}()
	select {
	case ok := <-read:
		if ok {
			t.Fatal("accepted a pipe as a usage record")
		}
	case <-time.After(time.Second):
		t.Fatal("usage reader waited for a pipe writer")
	}
}

func TestLocalUsageBoundsStatuslineRecord(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, usageExactFile)
	const record = `{"fiveHour":{"usedPercent":16}}`
	for _, tc := range []struct {
		size int
		want bool
	}{{1 << 20, true}, {1<<20 + 1, false}} {
		if err := os.WriteFile(path, []byte(record+strings.Repeat(" ", tc.size-len(record))), 0o600); err != nil {
			t.Fatal(err)
		}
		reading, ok := (Claude{}).LocalUsage(home)
		if ok != tc.want || ok && usagelimit.Format(reading.Windows) != "5h 16%" {
			t.Errorf("statusline record with %d bytes: readable=%t, want %t", tc.size, ok, tc.want)
		}
	}
}

func TestOwnedStatuslineOmittedPeriodValidation(t *testing.T) {
	generation := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	now := generation.Add(20 * time.Minute)
	recorded := generation.Add(time.Minute)
	mtime := now.Add(-time.Minute)
	reset := now.Add(time.Hour).Unix()
	for _, tc := range []struct {
		name        string
		readOwner   string
		readCapture time.Time
		receivedAt  time.Time
		reset       int64
		disputed    int64
		conflict    bool
		last        string
		want        bool
	}{
		{"same registration", "owner", generation, recorded, reset, 0, false, `,"last":30`, true},
		{"zero measured", "owner", generation, recorded, reset, 0, false, `,"last":0`, true},
		{"missing last", "owner", generation, recorded, reset, 0, false, "", false},
		{"null last", "owner", generation, recorded, reset, 0, false, `,"last":null`, false},
		{"shared", "", generation, recorded, reset, 0, false, `,"last":30`, false},
		{"other owner", "other", generation, recorded, reset, 0, false, `,"last":30`, false},
		{"other capture", "owner", generation.Add(time.Second), recorded, reset, 0, false, `,"last":30`, false},
		{"missing receipt", "owner", generation, time.Time{}, reset, 0, false, `,"last":30`, false},
		{"receipt before capture", "owner", generation, generation.Add(-time.Second), reset, 0, false, `,"last":30`, false},
		{"receipt after file", "owner", generation, now, reset, 0, false, `,"last":30`, false},
		{"elapsed", "owner", generation, recorded, now.Unix(), 0, false, `,"last":30`, false},
		{"missing reset", "owner", generation, recorded, 0, 0, false, `,"last":30`, false},
		{"disputed reset", "owner", generation, recorded, reset, reset, false, `,"last":30`, false},
		{"conflict", "owner", generation, recorded, reset, 0, true, `,"last":30`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := (Claude{}).UsageRecordPath(dir)
			data := fmt.Appendf(nil, `{"schemaVersion":2,"owner":"owner","fiveHour":{"usedPercent":20,"resetsAt":%d},"statusline":{"generation":%q,"sevenDay":{"reset":%d,"receivedAt":%q,"disputedThrough":%d,"conflict":%t%s}}}`,
				reset, generation.Format(time.RFC3339Nano), tc.reset, tc.receivedAt.Format(time.RFC3339Nano), tc.disputed, tc.conflict, tc.last)
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, mtime, mtime); err != nil {
				t.Fatal(err)
			}
			reading, ok := (Claude{}).LocalStatuslineUsage(dir, tc.readOwner, tc.readCapture, now)
			if (ok && reading.Omitted != nil) != tc.want {
				t.Fatalf("omitted=%+v, ok=%t", reading.Omitted, ok)
			}
			wantPercent := 30.0
			if tc.last == `,"last":0` {
				wantPercent = 0
			}
			if tc.want && (len(reading.Windows) != 1 || reading.Omitted.ID != constants.UsageWindowSevenDay ||
				reading.Omitted.UsedPercent != wantPercent || !reading.Omitted.RecordedAt.Equal(recorded)) {
				t.Fatalf("wrong retained window: %+v", reading)
			}
			if tc.last == "" || tc.last == `,"last":null` {
				input := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":21,"resets_at":%d}}}`, reset)
				if _, err := ParseStatuslineInput(input).CaptureUsage(now, func() StatuslineDestination {
					return StatuslineDestination{Dir: dir, Owner: "owner", Generation: generation}
				}); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(path, now, now); err != nil {
					t.Fatal(err)
				}
				if rewritten, ok := (Claude{}).LocalStatuslineUsage(dir, tc.readOwner, tc.readCapture, now); !ok || rewritten.Omitted != nil {
					t.Fatalf("unmeasured period changed after another partial callback: %+v, ok=%t", rewritten, ok)
				}
			}
		})
	}
}

func TestOwnedStatuslineKeepsBothElapsedOmissions(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	shortReset, weeklyReset := start.Add(time.Hour), start.Add(2*time.Hour)
	destination := func() StatuslineDestination {
		return StatuslineDestination{Dir: dir, Owner: "owner", Generation: start}
	}
	for i, input := range [][]byte{
		fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":30,"resets_at":%d},"seven_day":{"used_percentage":40,"resets_at":%d}}}`, shortReset.Unix(), weeklyReset.Unix()),
		fmt.Appendf(nil, `{"rate_limits":{"seven_day":{"used_percentage":40,"resets_at":%d}}}`, weeklyReset.Unix()),
		fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":99,"resets_at":%d}}}`, start.Unix()),
	} {
		at := start.Add(time.Duration(i+1) * time.Minute)
		if _, err := ParseStatuslineInput(input).CaptureUsage(at, destination); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes((Claude{}).UsageRecordPath(dir), at, at); err != nil {
			t.Fatal(err)
		}
	}
	reading, ok := (Claude{}).LocalStatuslineUsage(dir, "owner", start, weeklyReset)
	if !ok || len(reading.Windows) != 0 || reading.Omitted != nil || len(reading.ElapsedOmissions) != 2 {
		t.Fatalf("the delayed callback lost a reset or published an elapsed reading: %+v, %t", reading, ok)
	}
	for i, want := range []struct {
		id    string
		reset time.Time
	}{
		{constants.UsageWindowFiveHour, shortReset}, {constants.UsageWindowSevenDay, weeklyReset},
	} {
		evidence := reading.ElapsedOmissions[i]
		if evidence.ID != want.id || !evidence.ResetsAt.Equal(want.reset) || !evidence.RecordedAt.Equal(start.Add(time.Minute)) {
			t.Errorf("unexpected original reset evidence: %+v", evidence)
		}
	}
}

func TestLocalUsageDiscardsReplacedFile(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, usageExactFile)
	replacement := path + ".next"
	modTime := time.Unix(1700000000, 0)
	for _, fixture := range []struct{ path, content string }{
		{path, `{"fiveHour":{"usedPercent":16}}`},
		{replacement, `{"fiveHour":{"usedPercent":72}}`},
	} {
		if err := os.WriteFile(fixture.path, []byte(fixture.content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(fixture.path, modTime, modTime); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	if got, ok := readUsageExact(f, "", time.Time{}, time.Time{}); ok {
		t.Fatalf("combined retired bytes with the current path: %+v", got)
	}
	reading, ok := (Claude{}).LocalUsage(home)
	if !ok || reading.Path != path || !reading.ModTime.Equal(modTime) || usagelimit.Format(reading.Windows) != "5h 72%" {
		t.Fatalf("fresh read did not use the replaced record: %+v, ok=%v", reading, ok)
	}
}

func TestLocalUsageRequiresAnExplicitPercentage(t *testing.T) {
	for _, fields := range []string{`"resetsAt":1800000000`, `"usedPercent":null`, `"usedPercent":-1`, `"usedPercent":101`, `"usedPercent":1e309`, `"usedPercent":"0"`} {
		windows, _, ok := parseUsageExact([]byte(`{"fiveHour":{`+fields+`},"sevenDay":{"usedPercent":0}}`), "")
		if !ok || len(windows) != 1 || windows[0].ID != constants.UsageWindowSevenDay || windows[0].UsedPercent != 0 {
			t.Errorf("local percentage %s: windows=%+v ok=%t", fields, windows, ok)
		}
	}
}

func TestProbeUsageRefusesAnExpiredToken(t *testing.T) {
	now := time.Date(2026, 6, 11, 0, 0, 0, 0, time.UTC)
	payload := []byte(`{"accessToken":"sk-ant-oat01-CANARY","expiresAt":1000}`)
	if _, ok := (Claude{}).ProbeUsage(payload, now); ok {
		t.Fatal("expired access token must not be sent")
	}
	payload = []byte(`{"claudeAiOauth":{"accessToken":"sk-ant-oat01-CANARY","expiresAt":1800000000000}}`)
	req, ok := (Claude{}).ProbeUsage(payload, now)
	if !ok {
		t.Fatal("unexpired token must probe")
	}
	if req.URL.Host != "api.anthropic.com" || req.Header.Get("anthropic-beta") == "" {
		t.Fatalf("request = %v", req.URL)
	}
	if req.Header.Get("User-Agent") != "claude-code/"+(Claude{}).VerifiedVersion() {
		t.Fatalf("user agent = %q", req.Header.Get("User-Agent"))
	}
}

func TestSavedQuotaExpiryRequiresUnambiguousDatedAccessToken(t *testing.T) {
	now := time.Unix(1800000000, 0)
	for _, tc := range []struct {
		name, payload string
		expired       bool
	}{
		{"at deadline", `{"accessToken":"fixture-token","expiresAt":1800000000000}`, true},
		{"nested past deadline", `{"claudeAiOauth":{"accessToken":"fixture-token","expiresAt":1799999999000}}`, true},
		{"future", `{"accessToken":"fixture-token","expiresAt":1800000001000}`, false},
		{"tombstone", `{"accessToken":"","expiresAt":1799999999000}`, false},
		{"malformed header", `{"accessToken":"fixture\t-token","expiresAt":1799999999000}`, false},
		{"zero expiry", `{"accessToken":"fixture-token","expiresAt":0}`, false},
		{"malformed expiry", `{"accessToken":"fixture-token","expiresAt":"1799999999000"}`, false},
		{"overflowing expiry", `{"accessToken":"fixture-token","expiresAt":1e30}`, false},
		{"malformed wrapper", `{"claudeAiOauth":[],"accessToken":"fixture-token","expiresAt":1799999999000}`, false},
		{"ambiguous expiry", `{"accessToken":"fixture-token","expiresAt":1800000001000,"expiresAt":1799999999000}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (Claude{}).HasExpiredQuotaCapture([]byte(tc.payload), now); got != tc.expired {
				t.Errorf("expired = %t, want %t", got, tc.expired)
			}
		})
	}
}

func TestParseUsageBody(t *testing.T) {
	body := []byte(`{"five_hour":{"utilization":10,"resets_at":"2026-07-01T00:00:00Z"},"seven_day":{"utilization":20,"resets_at":"2026-07-08T00:00:00Z"},"seven_day_opus":null}`)
	reading, ok := (Claude{}).ParseUsageBody(body, time.Time{})
	if !ok {
		t.Fatal("expected windows")
	}
	if got, want := usagelimit.Format(reading.Windows), "5h 10% · 7d 20%"; got != want {
		t.Fatalf("Format = %q, want %q", got, want)
	}
	if reading.Windows[0].ID != constants.UsageWindowFiveHour {
		t.Fatalf("id = %s", reading.Windows[0].ID)
	}
	reading, ok = (Claude{}).ParseUsageBody([]byte(`{"five_hour":{"utilization":1e309},"seven_day":{"utilization":0}}`), time.Time{})
	if !ok || len(reading.Windows) != 1 || usagelimit.Format(reading.Windows) != "7d 0%" {
		t.Fatalf("invalid utilization contaminated valid sibling: %+v ok=%t", reading, ok)
	}
}

func TestUsageHomeIsTheConfigDir(t *testing.T) {
	env := adapter.Env{Home: "/tmp/home", Getenv: func(string) string { return "" }}
	if got, want := (Claude{}).UsageHome(env), "/tmp/home/.claude"; got != want {
		t.Fatalf("UsageHome = %s, want %s", got, want)
	}
}

func TestOwnedStatuslinePreservesOpenPeriodOnElapsedReplay(t *testing.T) {
	start := time.Unix(1700000000, 0).UTC()
	dest := StatuslineDestination{Dir: t.TempDir(), Owner: "main", Generation: start.Add(-time.Hour)}
	const omitted = -1
	for i, step := range []struct {
		used, reset, wantUsed, wantReset, wantReceipt int
	}{
		{89, 1, 89, 1, 0},
		{4, 1000, 4, 1000, 1},
		{89, 1, 4, 1000, 1},     // Delayed callback from the elapsed period.
		{7, 19000, 7, 19000, 3}, // The next period.
		{omitted, 0, omitted, 19000, 3},
		{89, 1, omitted, 19000, 3}, // Delayed callback cannot republish the omitted window.
	} {
		now := start.Add(time.Duration(i) * time.Second)
		weekly := 30 + i
		input := []byte(`{"rate_limits":{`)
		if step.used != omitted {
			input = fmt.Appendf(input, `"five_hour":{"used_percentage":%d,"resets_at":%d},`, step.used, start.Unix()+int64(step.reset))
		}
		input = fmt.Appendf(input, `"seven_day":{"used_percentage":%d,"resets_at":%d}}}`, weekly, start.AddDate(0, 0, 7).Unix())
		got, err := ParseStatuslineInput(input).CaptureUsage(now, func() StatuslineDestination { return dest })
		if err != nil {
			t.Fatal(err)
		}
		stored, ok := (Claude{}).LocalStatuslineUsage(dest.Dir, dest.Owner, dest.Generation, now)
		if !ok {
			t.Fatalf("step %d: missing statusline record", i)
		}
		wantReceipt := start.Add(time.Duration(step.wantReceipt) * time.Second)
		if step.wantUsed == omitted {
			if len(got.Windows) != 1 || len(stored.Windows) != 1 || stored.Windows[0].ID != constants.UsageWindowSevenDay ||
				stored.Windows[0].UsedPercent != float64(weekly) || !stored.WindowRecordedAt[constants.UsageWindowSevenDay].Equal(now) ||
				stored.Omitted == nil || stored.Omitted.UsedPercent != 7 || !stored.Omitted.RecordedAt.Equal(wantReceipt) ||
				stored.Omitted.ResetsAt.Unix() != start.Unix()+int64(step.wantReset) {
				t.Fatalf("step %d: expected only the weekly window and a five-hour fallback, got %+v", i, stored)
			}
			continue
		}
		for _, reading := range []usagelimit.Reading{got, stored.Reading} {
			if len(reading.Windows) != 2 || reading.Windows[0].UsedPercent != float64(step.wantUsed) ||
				reading.Windows[0].ResetsAt.Unix() != start.Unix()+int64(step.wantReset) || reading.Windows[1].UsedPercent != float64(weekly) {
				t.Fatalf("step %d: windows %+v", i, reading.Windows)
			}
		}
		if !stored.WindowRecordedAt[constants.UsageWindowFiveHour].Equal(wantReceipt) ||
			!stored.WindowRecordedAt[constants.UsageWindowSevenDay].Equal(now) {
			t.Fatalf("step %d: receipts %+v", i, stored.WindowRecordedAt)
		}
	}
}

// The 2026-12-11 weekly readings attributed to claude/side, where a session of
// another account wrote the later reset: once the record moved to it, a
// callback for the earlier, still-open reset is a conflict and cannot restore
// that period (PRODUCT.md § Early provider resets).
func TestOwnedStatuslineRewindToAnEarlierOpenResetIsAConflict(t *testing.T) {
	scheduled := time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC)
	early := time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC)
	start := time.Date(2026, 12, 11, 2, 45, 55, 0, time.UTC)
	for _, tc := range []struct {
		name         string
		disputed     bool
		rewind       time.Time
		wantConflict bool
	}{
		{"earlier open reset", false, scheduled, true},
		{"earlier reset after a same-reset alternation", true, scheduled, true},
		{"one-second reset tolerance", false, early.Add(-time.Second), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dest := StatuslineDestination{Dir: t.TempDir(), Owner: "side", Generation: start.Add(-24 * time.Hour)}
			callback := func(at time.Time, percent int, reset time.Time) usagelimit.Reading {
				t.Helper()
				input := fmt.Appendf(nil, `{"rate_limits":{"seven_day":{"used_percentage":%d,"resets_at":%d}}}`, percent, reset.Unix())
				got, err := ParseStatuslineInput(input).CaptureUsage(at, func() StatuslineDestination { return dest })
				if err != nil {
					t.Fatal(err)
				}
				return got
			}
			callback(start.Add(-10*time.Hour), 32, scheduled)
			if tc.disputed {
				callback(start.Add(-9*time.Hour), 31, scheduled)
				if got := callback(start.Add(-8*time.Hour), 32, scheduled); len(got.Conflicts) != 1 {
					t.Fatalf("alternation: %+v", got)
				}
			}
			if got := callback(start, 0, early); len(got.Conflicts) != 0 || len(got.Windows) != 1 || got.Windows[0].UsedPercent != 0 {
				t.Fatalf("early reset: %+v", got)
			}
			got := callback(start.Add(time.Minute), 32, tc.rewind)
			if tc.wantConflict {
				if len(got.Windows) != 0 || len(got.Conflicts) != 1 || !got.Conflicts[0].ResetsAt.Equal(early) {
					t.Fatalf("rewind restored the earlier period: %+v", got)
				}
				if later := callback(start.Add(2*time.Minute), 32, scheduled); len(later.Windows) != 0 || len(later.Conflicts) != 1 {
					t.Fatalf("a repeated rewind released the conflict: %+v", later)
				}
				return
			}
			if len(got.Conflicts) != 0 || len(got.Windows) != 1 || got.Windows[0].UsedPercent != 32 {
				t.Fatalf("tolerance: %+v", got)
			}
		})
	}
}

func TestOwnedStatuslinePreservesPublishedWindowWhenLineageDisagrees(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	reset := now.Add(time.Hour + 250*time.Millisecond)
	elapsed := now.Add(-time.Second)
	for _, tc := range []struct {
		name, last       string
		generationOffset time.Duration
		wantUsed         float64
		wantReset        time.Time
	}{
		{"missing lineage percentage", "", 0, 4, reset},
		{"different lineage percentage", `,"last":77`, 0, 4, reset},
		{"replaced registration", `,"last":77`, time.Second, 89, elapsed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dest := StatuslineDestination{Dir: t.TempDir(), Owner: "main", Generation: now.Add(-time.Hour)}
			record := (Claude{}).UsageRecordPath(dest.Dir)
			previous := fmt.Appendf(nil, `{"schemaVersion":2,"owner":"main","fiveHour":{"usedPercent":4,"resetsAt":%d},"statusline":{"generation":%q,"fiveHour":{"reset":%d,"receivedAt":%q%s}}}`,
				reset.UnixMilli(), dest.Generation.Format(time.RFC3339), reset.Unix(), now.Add(-time.Minute).Format(time.RFC3339), tc.last)
			if err := os.WriteFile(record, previous, 0o600); err != nil {
				t.Fatal(err)
			}
			dest.Generation = dest.Generation.Add(tc.generationOffset)
			input := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":89,"resets_at":%d},"seven_day":{"used_percentage":20,"resets_at":%d}}}`,
				elapsed.Unix(), now.Add(24*time.Hour).Unix())
			if _, err := ParseStatuslineInput(input).CaptureUsage(now, func() StatuslineDestination { return dest }); err != nil {
				t.Fatal(err)
			}
			stored, ok := (Claude{}).LocalStatuslineUsage(dest.Dir, dest.Owner, dest.Generation, now)
			if !ok || len(stored.Windows) != 2 || stored.Windows[0].UsedPercent != tc.wantUsed || !stored.Windows[0].ResetsAt.Equal(tc.wantReset) ||
				!stored.WindowRecordedAt[constants.UsageWindowFiveHour].IsZero() || stored.Windows[1].UsedPercent != 20 {
				t.Fatalf("elapsed callback changed the usable reading or promoted unusable timing: %+v", stored)
			}
		})
	}
}

func TestOwnedStatuslineSerializesMigrationAndDiscardsOldGeneration(t *testing.T) {
	dir := t.TempDir()
	path := (Claude{}).UsageRecordPath(dir)
	start := time.Unix(1799990000, 0).UTC()
	const legacy = `{"schemaVersion":2,"owner":"main","fiveHour":{"usedPercent":89,"resetsAt":1800000000}}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, start, start); err != nil {
		t.Fatal(err)
	}
	dest := StatuslineDestination{Dir: dir, Owner: "main", Generation: start.Add(-time.Hour)}
	callbackAt := func(percent int, reset int64) (usagelimit.Reading, error) {
		input := fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":%d,"resets_at":%d}}}`, percent, reset)
		return ParseStatuslineInput(input).CaptureUsage(start.Add(time.Minute), func() StatuslineDestination { return dest })
	}
	callback := func(percent int) (usagelimit.Reading, error) { return callbackAt(percent, 1800000000) }
	if _, err := callback(89); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || !info.ModTime().Equal(start) {
		t.Fatal("duplicate refreshed legacy receipt", err)
	}
	held, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := unix.Flock(int(held.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		completed := make(chan error, 1)
		go func() {
			_, err := callback(48)
			completed <- err
		}()
		synctest.Wait()
		select {
		case err := <-completed:
			t.Fatalf("contended callback returned before the lock was released: %v", err)
		default:
		}
		if err := unix.Flock(int(held.Fd()), unix.LOCK_UN); err != nil {
			t.Fatal(err)
		}
		if err := <-completed; err != nil {
			t.Fatal(err)
		}
	})
	ambiguous, err := callback(89)
	if err != nil || len(ambiguous.Windows) != 0 || len(ambiguous.Conflicts) != 1 {
		t.Fatalf("migration lost recurrence: %+v %v", ambiguous, err)
	}
	var oldReader struct {
		FiveHour *storedUsageWindow `json:"fiveHour"`
	}
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &oldReader) != nil || oldReader.FiveHour != nil {
		t.Fatal("legacy reader could see disputed meter")
	}
	if next, err := callbackAt(4, 1800018000); err != nil || len(next.Conflicts) != 0 || len(next.Windows) != 1 || next.Windows[0].UsedPercent != 4 {
		t.Fatalf("a later reset inherited an older conflict: %+v %v", next, err)
	}
	// The disputed reset is still open, so a late callback for it is a rewind:
	// a conflict on the later reset rather than the disputed value.
	if late, err := callback(89); err != nil || len(late.Conflicts) != 1 || !late.Conflicts[0].ResetsAt.Equal(time.Unix(1800018000, 0)) || len(late.Windows) != 0 {
		t.Fatalf("a late callback revived the disputed reset: %+v %v", late, err)
	}
	if reading, ok := (Claude{}).LocalStatuslineUsage(dir, dest.Owner, dest.Generation, start); !ok || len(reading.Windows) != 0 || len(reading.Conflicts) != 1 {
		t.Fatalf("stored statusline revived the disputed reset: %+v", reading)
	}
	dest.Generation = start
	if _, ok := (Claude{}).LocalStatuslineUsage(dir, dest.Owner, dest.Generation, start); ok {
		t.Fatal("conflict crossed registration replacement")
	}
	if reading, err := callback(48); err != nil || len(reading.Conflicts) != 0 || len(reading.Windows) != 1 || reading.Windows[0].UsedPercent != 48 {
		t.Fatalf("registration replacement: %+v %v", reading, err)
	}
	dest.Owner = "side"
	if reading, err := callback(89); err != nil || len(reading.Conflicts) != 0 || len(reading.Windows) != 1 {
		t.Fatalf("owner replacement: %+v %v", reading, err)
	}
}
