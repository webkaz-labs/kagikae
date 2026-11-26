package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestUsageFromStatusline(t *testing.T) {
	tests := []struct {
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
	for _, tc := range tests {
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
	if got, ok := readUsageExact(f, ""); ok {
		t.Fatalf("combined retired bytes with the current path: %+v", got)
	}
	reading, ok := (Claude{}).LocalUsage(home)
	if !ok || reading.Path != path || !reading.ModTime.Equal(modTime) || usagelimit.Format(reading.Windows) != "5h 72%" {
		t.Fatalf("fresh read did not use the replaced record: %+v, ok=%v", reading, ok)
	}
}

func TestLocalUsageRequiresAnExplicitPercentage(t *testing.T) {
	for _, fields := range []string{`"resetsAt":1800000000`, `"usedPercent":null`, `"usedPercent":-1`, `"usedPercent":101`, `"usedPercent":1e309`, `"usedPercent":"0"`} {
		windows, ok := parseUsageExact([]byte(`{"fiveHour":{`+fields+`},"sevenDay":{"usedPercent":0}}`), "")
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
