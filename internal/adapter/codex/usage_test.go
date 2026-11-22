package codex

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestLocalUsageUsesTheNewestSessionTail(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "sessions", "2026", "09", "27")
	older := filepath.Join(dir, "rollout-old.jsonl")
	newer := filepath.Join(dir, "rollout-new.jsonl")
	writeRollout(t, older, `{"payload":{"rate_limits":{"primary":{"used_percent":90,"window_minutes":300,"resets_at":1800000000},"secondary":{"used_percent":80,"window_minutes":10080,"resets_at":1800003600}}}}`+"\n", time.Unix(100, 0))
	writeRollout(t, newer, `{"payload":{"rate_limits":{"primary":{"used_percent":65,"window_minutes":300}}}}`+"\n"+
		`{"payload":{"type":"event","rate_limits":{"primary":{"used_percent":1,"window_minutes":10080,"resets_at":1800000000},"secondary":null}}}`+"\n"+
		`{"payload":{"rate_limits":{"primary":{"window_minutes":300,"resets_at":1800000000}}}}`+"\n"+
		`{"payload":{"type":"token_count","rate_limits":`+"\n", time.Unix(200, 0))
	reading, ok := (Codex{}).LocalUsage(home)
	if !ok || reading.Path != newer {
		t.Fatalf("reading = %+v ok=%v", reading, ok)
	}
	if got, want := usagelimit.Format(reading.Windows), "7d 1%"; got != want {
		t.Fatalf("Format = %q, want %q", got, want)
	}
}

func TestLocalUsageRecordsTheSelectedQuotaEventTime(t *testing.T) {
	const quota = `"rate_limits":{"primary":{"used_percent":42,"window_minutes":300}}`
	const tokenCount = `"type":"event_msg","payload":{"type":"token_count",` + quota + `}`
	const timestamp = `"timestamp":"2026-11-21T01:02:03.456789123Z",`
	const recorded = `{` + timestamp + tokenCount + `}` + "\n"
	const newerTimestamp = `"timestamp":"2026-11-21T01:03:00Z",`
	recordedAt := time.Date(2026, 11, 21, 1, 2, 3, 456789123, time.UTC)
	fileTime := time.Date(2026, 11, 21, 1, 4, 0, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		body       string
		recordedAt time.Time
		windows    string
	}{
		{name: "unrelated append", body: recorded + `{` + newerTimestamp + `"type":"response_item"}` + "\n", recordedAt: recordedAt},
		{name: "token count without quotas", body: recorded + `{` + newerTimestamp + `"type":"event_msg","payload":{"type":"token_count"}}` + "\n", recordedAt: recordedAt},
		{name: "invalid timestamp", body: `{"timestamp":"invalid",` + tokenCount + `}` + "\n"},
		{name: "non-string timestamp", body: `{"timestamp":123,` + tokenCount + `}` + "\n"},
		{name: "timestamp later than file", body: `{"timestamp":"2026-11-21T01:04:00.000000001Z",` + tokenCount + `}` + "\n"},
		{name: "timestamp equal to file", body: `{"timestamp":"2026-11-21T01:04:00Z",` + tokenCount + `}` + "\n", recordedAt: fileTime},
		{name: "newer quotas without timestamp", body: recorded + `{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":54,"window_minutes":300}}}}` + "\n", windows: "5h 54%"},
		{name: "wrong payload type", body: `{` + timestamp + `"type":"event_msg","payload":{"type":"message",` + quota + `}}` + "\n"},
		{name: "legacy envelope", body: `{` + timestamp + `"payload":{` + quota + `}}` + "\n"},
		{name: "legacy windows", body: `{` + timestamp + `"type":"event_msg","payload":{"type":"token_count"},"rate_limit":{"primary_window":{"used_percent":42,"limit_window_seconds":18000}}}` + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			path := filepath.Join(home, "sessions", "rollout-local.jsonl")
			writeRollout(t, path, tc.body, fileTime)
			reading, ok := (Codex{}).LocalUsage(home)
			wantWindows := tc.windows
			if wantWindows == "" {
				wantWindows = "5h 42%"
			}
			if !ok || reading.Path != path || !reading.ModTime.Equal(fileTime) || usagelimit.Format(reading.Windows) != wantWindows || !reading.RecordedAt.Equal(tc.recordedAt) {
				t.Fatalf("reading = %+v, ok = %t, want windows %q recorded at %s", reading, ok, wantWindows, tc.recordedAt)
			}
		})
	}
}

func TestLocalUsageLooksInOnlyTheNewestRollouts(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "sessions")
	const event = `{"payload":{"rate_limits":{"primary":{"used_percent":42,"window_minutes":300}}}}` + "\n"
	// This valid candidate sorts late by path but starts older than the eight
	// unusable rollouts. Only its modification time may move it into the set.
	valid := filepath.Join(dir, "rollout-z.jsonl")
	writeRollout(t, valid, event, time.Unix(10, 0))
	for i := range 8 {
		writeRollout(t, filepath.Join(dir, "rollout-"+strconv.Itoa(i)+".jsonl"), "{}\n", time.Unix(int64(20-i), 0))
	}
	if reading, ok := (Codex{}).LocalUsage(home); ok {
		t.Fatalf("read older rollout outside the candidate limit: %+v", reading)
	}
	writeRollout(t, valid, event, time.Unix(30, 0))
	if reading, ok := (Codex{}).LocalUsage(home); !ok || reading.Path != valid {
		t.Fatalf("newest valid rollout was not considered: %+v, ok=%t", reading, ok)
	}
}

func TestLocalUsageRecordRequiresCompleteLine(t *testing.T) {
	const line = `{"payload":{"rate_limits":{"primary":{"used_percent":42,"window_minutes":300}}}}` + "\n"
	padding := strings.Repeat("x", sessionTail-len(line)-1) + "\n"
	for _, tc := range []struct {
		name, body string
		hasRecord  bool
	}{
		{"complete", line, true},
		{"tail on a line boundary", "{}\n" + line + padding, true},
		{"tail starts midline", "x" + line + padding, false},
		{"missing terminal newline", strings.TrimSuffix(line, "\n"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			path := filepath.Join(home, "sessions", "rollout-local.jsonl")
			writeRollout(t, path, tc.body, time.Unix(100, 0))
			reading, ok := (Codex{}).LocalUsage(home)
			if !ok || usagelimit.Format(reading.Windows) != "5h 42%" || (reading.Record != nil) != tc.hasRecord {
				t.Fatalf("valid windows = %t, record present = %t, want record %t", ok, reading.Record != nil, tc.hasRecord)
			}
			if tc.hasRecord && reading.Record.Offset != int64(strings.Index(tc.body, line)) {
				t.Fatalf("selected line has a tail-relative offset: %d", reading.Record.Offset)
			}
		})
	}
	t.Run("same path replacement", func(t *testing.T) {
		home := t.TempDir()
		path := filepath.Join(home, "sessions", "rollout-local.jsonl")
		mtime := time.Unix(100, 0)
		writeRollout(t, path, line, mtime)
		old, ok := (Codex{}).LocalUsage(home)
		if !ok || old.Record == nil {
			t.Fatal("first file did not produce a record identity")
		}
		writeRollout(t, path+".replacement", line, mtime)
		if err := os.Rename(path+".replacement", path); err != nil {
			t.Fatal(err)
		}
		replacement, ok := (Codex{}).LocalUsage(home)
		if !ok || replacement.Record == nil || old.Record.Same(replacement.Record) {
			t.Fatal("identical bytes at the same path reused a replaced file's identity")
		}
	})
}

func writeRollout(t *testing.T, path, body string, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func TestLocalUsageSkipsRolloutLinks(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "sessions")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const event = `{"payload":{"rate_limits":{"primary":{"used_percent":42,"window_minutes":300}}}}` + "\n"
	real := filepath.Join(dir, "rollout-local.jsonl")
	if err := os.WriteFile(real, []byte(event), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Unix(100, 0)
	if err := os.Chtimes(real, old, old); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "outside.jsonl")
	if err := os.WriteFile(target, []byte(event), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "rollout-linked.jsonl")); err != nil {
		t.Fatal(err)
	}
	reading, ok := (Codex{}).LocalUsage(home)
	if !ok || reading.Path != real {
		t.Fatalf("local usage chose %+v, ok=%t", reading, ok)
	}
}

func TestLocalUsageWithCreatorReturnsOnlyRequestedKey(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "sessions", "rollout-local.jsonl")
	mod := time.Unix(100, 0)
	const head = `{"type":"session_meta","payload":{"creator_account_id":"acct-creator-0000"}}` + "\n"
	const event = `{"payload":{"rate_limits":{"primary":{"used_percent":42,"window_minutes":300}}}}` + "\n"
	writeRollout(t, path, head+event, mod)
	wantKey, _ := (Codex{}).CredentialAccount([]byte(`{"tokens":{"account_id":"acct-creator-0000"}}`))
	for _, tc := range []struct {
		name        string
		wantCreator func(usagelimit.Reading) bool
		wantKey     bool
	}{
		{name: "no predicate"},
		{name: "predicate declines", wantCreator: func(usagelimit.Reading) bool { return false }},
		{name: "predicate accepts", wantCreator: func(reading usagelimit.Reading) bool {
			return reading.Path == path && reading.ModTime.Equal(mod) && usagelimit.Format(reading.Windows) == "5h 42%"
		}, wantKey: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reading, creator, ok := (Codex{}).LocalUsageWithCreator(home, tc.wantCreator)
			if !ok || reading.Path != path || !reading.ModTime.Equal(mod) || usagelimit.Format(reading.Windows) != "5h 42%" {
				t.Fatalf("reading = %+v, ok = %t", reading, ok)
			}
			if (creator != nil) != tc.wantKey || (creator != nil && !creator.Same(wantKey)) {
				t.Fatalf("creator presence or key mismatch, want key present = %t", tc.wantKey)
			}
		})
	}
}

func TestLocalUsageWithCreatorRejectsReplacedRollout(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "sessions", "rollout-local.jsonl")
	replacement := filepath.Join(home, "replacement.jsonl")
	before, after := time.Unix(100, 0), time.Unix(200, 0)
	writeRollout(t, path, `{"type":"session_meta","payload":{"creator_account_id":"acct-creator-0000"}}`+"\n"+
		`{"payload":{"rate_limits":{"primary":{"used_percent":42,"window_minutes":300}}}}`+"\n", before)
	writeRollout(t, replacement, `{"type":"session_meta","payload":{"creator_account_id":"acct-other-1111"}}`+"\n"+
		`{"payload":{"rate_limits":{"primary":{"used_percent":65,"window_minutes":300}}}}`+"\n", after)
	reading, creator, ok := (Codex{}).LocalUsageWithCreator(home, func(candidate usagelimit.Reading) bool {
		if candidate.Path != path || !candidate.ModTime.Equal(before) || usagelimit.Format(candidate.Windows) != "5h 42%" {
			t.Fatalf("candidate = %+v", candidate)
		}
		if err := os.Rename(replacement, path); err != nil {
			t.Fatal(err)
		}
		return true
	})
	if ok || creator != nil || reading.Path != "" {
		t.Fatalf("replaced rollout returned reading = %+v, creator present = %t, ok = %t", reading, creator != nil, ok)
	}
	reading, creator, ok = (Codex{}).LocalUsageWithCreator(home, func(usagelimit.Reading) bool { return true })
	wantKey, _ := (Codex{}).CredentialAccount([]byte(`{"tokens":{"account_id":"acct-other-1111"}}`))
	if !ok || reading.Path != path || !reading.ModTime.Equal(after) || usagelimit.Format(reading.Windows) != "5h 65%" ||
		creator == nil || !creator.Same(wantKey) {
		t.Fatalf("replacement returned reading = %+v, creator present = %t, ok = %t", reading, creator != nil, ok)
	}
}

func TestLocalUsageRejectsInPlaceRolloutChanges(t *testing.T) {
	const original = `{"payload":{"rate_limits":{"primary":{"used_percent":42,"window_minutes":300}}}}` + "\n"
	before, after := time.Unix(100, 0), time.Unix(200, 0)
	for _, tc := range []struct {
		name string
		edit func(*testing.T, string)
	}{
		{name: "truncation", edit: func(t *testing.T, path string) {
			if err := os.Truncate(path, int64(len(original)-1)); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "same-size rewrite", edit: func(t *testing.T, path string) {
			body := strings.Replace(original, "42", "65", 1)
			writeRollout(t, path, body, after)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			path := filepath.Join(home, "sessions", "rollout-local.jsonl")
			writeRollout(t, path, original, before)
			edited := false
			reading, _, ok := (Codex{}).LocalUsageWithCreator(home, func(usagelimit.Reading) bool {
				tc.edit(t, path)
				edited = true
				return false
			})
			if !edited || ok {
				t.Fatalf("in-place edit applied = %t, accepted = %t, reading = %+v", edited, ok, reading)
			}
		})
	}
}

func TestLocalUsageWithCreatorKeepsTheCapturedPrefix(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "sessions", "rollout-local.jsonl")
	before, after := time.Unix(100, 0), time.Unix(200, 0)
	// Appending mid-line invalidates the originally complete first record in
	// the grown file. The captured-size head must still see the original line.
	const original = `{"type":"session_meta","payload":{"creator_account_id":"acct-creator-0000","rate_limits":{"primary":{"used_percent":42,"window_minutes":300}}}}`
	const appendData = "invalid suffix\n" + `{"payload":{"rate_limits":{"primary":{"used_percent":65,"window_minutes":300}}}}` + "\n"
	writeRollout(t, path, original, before)
	reading, creator, ok := (Codex{}).LocalUsageWithCreator(home, func(usagelimit.Reading) bool {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, writeErr := f.WriteString(appendData)
		if closeErr := f.Close(); writeErr != nil || closeErr != nil {
			t.Fatalf("append error = %v, close error = %v", writeErr, closeErr)
		}
		if err := os.Chtimes(path, after, after); err != nil {
			t.Fatal(err)
		}
		return true
	})
	wantKey, _ := (Codex{}).CredentialAccount([]byte(`{"tokens":{"account_id":"acct-creator-0000"}}`))
	if !ok || reading.Path != path || !reading.ModTime.Equal(before) || usagelimit.Format(reading.Windows) != "5h 42%" ||
		creator == nil || !creator.Same(wantKey) {
		t.Fatalf("concurrent append returned reading = %+v, creator present = %t, ok = %t", reading, creator != nil, ok)
	}
	reading, creator, ok = (Codex{}).LocalUsageWithCreator(home, func(usagelimit.Reading) bool { return true })
	if !ok || reading.Path != path || !reading.ModTime.Equal(after) || usagelimit.Format(reading.Windows) != "5h 65%" || creator != nil {
		t.Fatalf("next read returned reading = %+v, creator present = %t, ok = %t", reading, creator != nil, ok)
	}
}

func TestReadTailUsesCapturedSize(t *testing.T) {
	for _, size := range []int{32, sessionTail + 60} {
		path := filepath.Join(t.TempDir(), "rollout.jsonl")
		body := strings.Repeat("x", size-5) + "quota"
		writeRollout(t, path, body+"later", time.Unix(100, 0))
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		tail, readErr := readTail(f, int64(size))
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		want := body[max(0, size-sessionTail):]
		if readErr != nil || string(tail) != want {
			t.Fatalf("captured size %d returned %d bytes, want %d captured suffix bytes, err = %v", size, len(tail), len(want), readErr)
		}
	}
}

func TestProbeUsageWithLiveCredential(t *testing.T) {
	const user, otherUser = "user-main", "user-side"
	const workspace, otherWorkspace = "ws-main", "ws-side"
	now := time.Unix(1_800_000_000, 0)
	expired := now.Add(-time.Hour)
	current := now.Add(time.Hour)
	identity := func(user, workspace string) string {
		return ownerClaims{user: user, workspace: workspace}.jwt()
	}
	access := func(user, workspace string, expiry time.Time) string {
		return makeJWT(fmt.Sprintf(`{"exp":%d,"https://api.openai.com/auth":{"chatgpt_user_id":%q,"chatgpt_account_id":%q}}`, expiry.Unix(), user, workspace))
	}
	login := func(idToken, bearer, route string) []byte {
		return chatgptLoginJSON("chatgpt", idToken, bearer, route)
	}
	id := identity(user, workspace)
	activeBearer := access(user, workspace, current)
	undatedBearer := identity(user, workspace)
	oldBearer := access(user, workspace, expired)
	saved := login(id, oldBearer, workspace)
	live := login(id, activeBearer, workspace)
	boundary := login(id, access(user, workspace, now), workspace)
	legacyID := ownerClaims{legacyUser: user, workspace: workspace}.jwt()
	t.Run("refuse before reading the live store", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			saved []byte
		}{
			{"absent capture", nil},
			{"unreadable capture", []byte("{")},
			{"API-key capture", chatgptLoginJSON("apikey", id, oldBearer, workspace)},
			{"unknown captured mode", chatgptLoginJSON("unknown", id, oldBearer, workspace)},
			{"saved bearer is still current", live},
			{"saved bearer has no expiry", login(id, undatedBearer, workspace)},
			{"saved bearer has a negative expiry", login(id, access(user, workspace, time.Unix(-1, 0)), workspace)},
			{"ID expiry cannot stand in for undated saved bearer", login(oldBearer, undatedBearer, workspace)},
			{"saved bearer has no identity claims", login(id, makeJWTExp(expired.Unix()), workspace)},
			{"saved bearer belongs to another user in the same workspace", login(id, access(otherUser, workspace, expired), workspace)},
			{"legacy user fallback cannot identify the capture", login(legacyID, oldBearer, workspace)},
			{"workspace with trailing tab cannot become an exact header", login(identity(user, workspace+"\t"), access(user, workspace+"\t", expired), workspace+`	`)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				req, check := (Codex{}).ProbeUsageWithLiveCredential(tc.saved, func() time.Time { return now }, func() ([]byte, bool) {
					t.Fatal("disqualified capture read the live store")
					return nil, false
				})
				if check != nil || req != nil {
					t.Fatal("disqualified capture yielded a request")
				}
			})
		}
	})
	t.Run("verify the exact live candidate", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			saved, live []byte
			want        bool
		}{
			{"aged capture and current exact match", saved, live, true},
			{"saved expiry equal to observation time", boundary, live, true},
			{"recognized legacy login without auth_mode", saved, chatgptLoginJSON("", id, activeBearer, workspace), true},
			{"same workspace but live bearer is another user", saved, login(id, access(otherUser, workspace, current), workspace), false},
			{"same user, internally coherent but different workspace", saved, login(identity(user, otherWorkspace), access(user, otherWorkspace, current), otherWorkspace), false},
			{"same workspace, internally coherent but different user", saved, login(identity(otherUser, workspace), access(otherUser, workspace, current), workspace), false},
			{"mixed live bearer workspace", saved, login(id, access(user, otherWorkspace, current), workspace), false},
			{"missing live bearer workspace", saved, login(id, access(user, "", current), workspace), false},
			{"missing live bearer user", saved, login(id, access("", workspace, current), workspace), false},
			{"legacy user fallback cannot identify the live login", saved, login(legacyID, activeBearer, workspace), false},
			{"absent workspace header", saved, login(id, activeBearer, ""), false},
			{"different workspace header", saved, login(id, activeBearer, otherWorkspace), false},
			{"unreadable live ID token", saved, login("not-a-jwt", activeBearer, workspace), false},
			{"unreadable live bearer", saved, login(id, "not-a-jwt", workspace), false},
			{"live bearer with trailing tab cannot become an exact header", saved, login(id, activeBearer+`	`, workspace), false},
			{"expired live bearer", saved, saved, false},
			{"live expiry equal to observation time", saved, boundary, false},
			{"live bearer has no expiry", saved, login(id, undatedBearer, workspace), false},
			{"unreadable live store", saved, nil, false},
			{"missing live login", saved, []byte("{}"), false},
			{"API-key live login", saved, chatgptLoginJSON("apikey", id, activeBearer, workspace), false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				reads := 0
				req, check := (Codex{}).ProbeUsageWithLiveCredential(tc.saved, func() time.Time { return now }, func() ([]byte, bool) {
					reads++
					return tc.live, tc.live != nil
				})
				ok := check != nil
				if reads != 1 || ok != tc.want || (req != nil) != tc.want {
					t.Fatalf("live reads=%d, accepted=%t, request present=%t, want one read and acceptance=%t",
						reads, ok, req != nil, tc.want)
				}
				if ok && (req.Method != "GET" || req.URL.String() != "https://chatgpt.com/backend-api/wham/usage" ||
					req.Header.Get("ChatGPT-Account-Id") != workspace || req.Header.Get("Authorization") != "Bearer "+activeBearer) {
					t.Fatal("request did not carry the exact expected endpoint, workspace, and bearer")
				}
			})
		}
	})
}

func TestParseUsageBodyReadsWindowSeconds(t *testing.T) {
	body := []byte(`{"plan_type":"plus","rate_limit":{"primary_window":{"used_percent":25,"limit_window_seconds":18000,"resets_at":1800000000},"secondary_window":{"used_percent":5,"limit_window_seconds":604800,"resets_at":1800003600}}}`)
	reading, ok := (Codex{}).ParseUsageBody(body, time.Time{})
	if !ok {
		t.Fatal("expected windows")
	}
	if got, want := usagelimit.Format(reading.Windows), "5h 25% · 7d 5%"; got != want {
		t.Fatalf("Format = %q, want %q", got, want)
	}
	if got, want := reading.Windows[0].ResetsAt, time.Unix(1800000000, 0).UTC(); !got.Equal(want) {
		t.Fatalf("absolute ResetsAt = %s, want %s", got, want)
	}
}

func TestCodexUsagePairsRequireOneObservationPerWindow(t *testing.T) {
	for _, tc := range []struct {
		name      string
		secondary string
		want      string
	}{
		{"identical", `"used_percent":25,"resets_at":1800000000`, "5h 25%"},
		{"different utilization", `"used_percent":55,"resets_at":1800000000`, ""},
		{"different reset", `"used_percent":25,"resets_at":1800000060`, ""},
		{"missing reset conflicts with known reset", `"used_percent":25`, ""},
		{"invalid duplicate leaves original", `"used_percent":null`, "5h 25%"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			network := []byte(`{"rate_limit":{"primary_window":{"used_percent":25,"limit_window_seconds":18000,"reset_at":1800000000},"secondary_window":{"window_minutes":300,` + tc.secondary + `}}}`)
			local := []byte(`{"payload":{"rate_limits":{"primary":{"used_percent":25,"window_minutes":300,"resets_at":1800000000},"secondary":{"window_minutes":300,` + tc.secondary + `}}}}`)
			for _, fixture := range []struct {
				body    []byte
				network bool
			}{{network, true}, {local, false}} {
				reading, ok := readingFromCodexJSON(fixture.body, time.Time{}, fixture.network)
				if got := usagelimit.Format(reading.Windows); ok != (tc.want != "") || got != tc.want {
					t.Fatalf("network=%v: windows=%q ok=%v, want %q", fixture.network, got, ok, tc.want)
				}
			}
		})
	}
}

func TestParseUsageBodyAnchorsRelativeResetsToNow(t *testing.T) {
	now := time.Date(2026, 10, 8, 1, 2, 3, 0, time.UTC)
	body := []byte(`{"rate_limit":{"primary_window":{"used_percent":25,"limit_window_seconds":18000,"reset_after_seconds":120},"secondary_window":{"used_percent":5,"limit_window_seconds":604800,"reset_after_seconds":43200}}}`)
	reading, ok := (Codex{}).ParseUsageBody(body, now)
	if !ok {
		t.Fatal("expected windows")
	}
	for i, want := range []time.Time{now.Add(2 * time.Minute), now.Add(12 * time.Hour)} {
		if got := reading.Windows[i].ResetsAt; !got.Equal(want) {
			t.Errorf("window %d ResetsAt = %s, want %s", i, got, want)
		}
	}
}

func TestParseUsageBodyRequiresAnExplicitPercentage(t *testing.T) {
	for _, fields := range []string{"", `,"used_percent":null`, `,"used_percent":-1`, `,"used_percent":101`, `,"used_percent":1e309`, `,"used_percent":"0"`} {
		body := []byte(`{"rate_limit":{"primary_window":{"limit_window_seconds":18000` + fields +
			`},"secondary_window":{"limit_window_seconds":604800,"used_percent":0}}}`)
		reading, ok := (Codex{}).ParseUsageBody(body, time.Time{})
		if !ok || len(reading.Windows) != 1 || usagelimit.Format(reading.Windows) != "7d 0%" {
			t.Errorf("network percentage %s: reading=%+v ok=%t", fields, reading, ok)
		}
	}
}

func TestParseUsageBodyNetworkResetAt(t *testing.T) {
	now := time.Date(2026, 6, 11, 1, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, fields string
		want         time.Time
	}{
		{"absolute", `"reset_at":1800000000`, time.Unix(1800000000, 0).UTC()},
		{"legacy-priority", `"resets_at":1800000001,"reset_at":1800000000`, time.Unix(1800000001, 0).UTC()},
		{"null", `"reset_at":null`, time.Time{}},
		{"fraction", `"reset_at":1800000000.5`, time.Time{}},
		{"milliseconds", `"reset_at":1800000000000`, time.Time{}},
		{"string", `"reset_at":"1800000000"`, time.Time{}},
		{"negative", `"reset_at":-1`, time.Time{}},
		{"unknown-alias", `"reset_time":1800000000`, time.Time{}},
		{"relative-fallback", `"reset_at":null,"reset_after_seconds":120`, now.Add(2 * time.Minute)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"rate_limit":{"primary_window":{"used_percent":25,"limit_window_seconds":18000,` + tc.fields + `}}}`)
			reading, ok := (Codex{}).ParseUsageBody(body, now)
			if !ok || len(reading.Windows) != 1 || !reading.Windows[0].ResetsAt.Equal(tc.want) {
				t.Fatalf("reading=%+v ok=%v want=%s", reading, ok, tc.want)
			}
			if tc.name == "absolute" {
				later, _ := (Codex{}).ParseUsageBody(body, now.Add(10*time.Minute))
				if !later.Windows[0].ResetsAt.Equal(tc.want) {
					t.Fatalf("deadline moved with probe clock: %+v", later)
				}
			}
			local, ok := readingFromCodexJSON(body, time.Time{}, false)
			if tc.name == "absolute" && (!ok || !local.Windows[0].ResetsAt.IsZero()) {
				t.Fatalf("network reset_at accepted as local: %+v", local)
			}
		})
	}
}

func TestParseUsageBodyKeepsMissingAndNullResetsUnset(t *testing.T) {
	now := time.Date(2026, 10, 8, 1, 2, 3, 0, time.UTC)
	for _, tc := range []struct {
		name, reset string
	}{
		{name: "missing"},
		{name: "null", reset: `,"reset_after_seconds":null`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"rate_limit":{"primary_window":{"used_percent":25,"limit_window_seconds":18000` + tc.reset + `}}}`)
			reading, ok := (Codex{}).ParseUsageBody(body, now)
			if !ok || len(reading.Windows) != 1 {
				t.Fatalf("reading = %+v, ok = %v", reading, ok)
			}
			if !reading.Windows[0].ResetsAt.IsZero() {
				t.Fatalf("ResetsAt = %s, want zero", reading.Windows[0].ResetsAt)
			}
		})
	}
}

func TestUsageHomeIsCodexHome(t *testing.T) {
	env := adapter.Env{Home: "/tmp/home", Getenv: func(string) string { return "" }}
	if got, want := (Codex{}).UsageHome(env), "/tmp/home/.codex"; got != want {
		t.Fatalf("UsageHome = %s, want %s", got, want)
	}
}

func TestReadUsageCreatorReadsTheFirstSessionMeta(t *testing.T) {
	const creator = "acct-creator-0000"
	dir := t.TempDir()
	event := `{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":1,"window_minutes":300,"resets_at":1800000000}}}}`
	// A complete session_meta line one byte longer than sessionHead, so only the
	// cap, not a truncated parse, refuses it.
	pre := `{"type":"session_meta","payload":{"creator_account_id":"` + creator + `","pad":"`
	overCap := pre + strings.Repeat("x", sessionHead+1-len(pre)-len(`"}}`)) + `"}}`
	for _, tc := range []struct {
		name, body string
		want       bool
	}{
		{"creator", `{"type":"session_meta","payload":{"id":"t","creator_account_id":"` + creator + `"}}` + "\n" + event, true},
		{"first session_meta wins", `{"type":"session_meta","payload":{"id":"t"}}` + "\n" + `{"type":"session_meta","payload":{"creator_account_id":"` + creator + `"}}`, false},
		{"no creator (0.154 and earlier)", `{"type":"session_meta","payload":{"id":"t"}}` + "\n" + event, false},
		{"first line not session_meta", `{"type":"response_item","payload":{"text":"session_meta","creator_account_id":"` + creator + `"}}` + "\n" + event, false},
		{"empty creator", `{"type":"session_meta","payload":{"creator_account_id":""}}`, false},
		{"session_meta not first", event + "\n" + `{"type":"session_meta","payload":{"creator_account_id":"` + creator + `"}}`, false},
		{"first line one byte over the cap", overCap, false},
		{"first line without newline", `{"type":"session_meta","payload":{"creator_account_id":"` + creator + `"}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name+".jsonl")
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			got, err := readUsageCreator(f, int64(len(tc.body)))
			if err != nil || (got != nil) != tc.want {
				t.Fatalf("creator present = %t, want %t, err = %v", got != nil, tc.want, err)
			}
			if got == nil {
				return
			}
			// The key is the one CredentialAccount reads for the same id.
			same, _ := (Codex{}).CredentialAccount([]byte(`{"tokens":{"account_id":"` + creator + `"}}`))
			other, _ := (Codex{}).CredentialAccount([]byte(`{"tokens":{"account_id":"acct-other-1111"}}`))
			if !got.Same(same) || got.Same(other) {
				t.Fatalf("creator key does not compare with the credential's")
			}
		})
	}
	if _, got, ok := (Codex{}).LocalUsageWithCreator(t.TempDir(), func(usagelimit.Reading) bool { return true }); ok || got != nil {
		t.Fatal("a missing file names no creator")
	}
}

func TestRolloutReadersRejectShortReads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	const body = `{"type":"session_meta","payload":{"creator_account_id":"acct-creator-0000"}}`
	writeRollout(t, path, body, time.Unix(100, 0))
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	capturedSize := int64(len(body) + 1)
	if _, err := readTail(f, capturedSize); !errors.Is(err, io.EOF) {
		t.Errorf("short tail read error = %v, want EOF", err)
	}
	if creator, err := readUsageCreator(f, capturedSize); creator != nil || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("short head returned creator present = %t, err = %v, want unexpected EOF", creator != nil, err)
	}
}
