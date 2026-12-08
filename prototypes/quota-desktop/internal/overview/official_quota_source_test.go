package overview

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

const (
	officialQuotaTestWindow = `{"id":"five_hour","used_percent":0,"resets_at":"2026-11-23T04:00:00Z","minutes":300}`
	officialQuotaTestLong   = `{"id":"seven_day","used_percent":100,"resets_at":"0001-01-01T00:00:00Z","minutes":10080}`
	officialQuotaTestReport = `{"schema_version":1,"tool":"codex","account":"main","received_at":"2026-11-23T03:00:00Z","windows":[` +
		officialQuotaTestWindow + `,` + officialQuotaTestLong + `]}`
)

func TestReadOfficialQuota(t *testing.T) {
	now := time.Date(2026, 11, 23, 3, 0, 0, 0, time.UTC)
	binary := filepath.Join(t.TempDir(), "kae")
	reading, err := readOfficialQuota(t.Context(), binary, "codex", func(ctx context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		if request.Binary != binary || request.Dir != filepath.Dir(binary) || request.CaptureQuotaHandoff ||
			!slices.Equal(request.Args, []string{"quota", "codex", "--json"}) {
			t.Fatalf("unexpected request %+v", request)
		}
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > officialQuotaTimeout {
			t.Fatal("quota command lacks its own read deadline")
		}
		return runner.ReadResult{Stdout: []byte(officialQuotaTestReport)}, nil
	}, func() time.Time { return now })
	if err != nil || reading.Account != "main" || !reading.ReceivedAt.Equal(now) ||
		!slices.Equal(reading.Windows, []Window{
			{ID: "five_hour", Used: 0, ResetsAt: now.Add(time.Hour), Minutes: 300},
			{ID: "seven_day", Used: 100, Minutes: 10080},
		}) {
		t.Fatalf("unexpected reading %+v, %v", reading, err)
	}
}

func TestDecodeOfficialQuotaRejectsUnsafeResults(t *testing.T) {
	now := time.Date(2026, 11, 23, 3, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ name, old, replacement string }{
		{"unknown schema", `"schema_version":1`, `"schema_version":2`},
		{"unknown field", `"tool":`, `"unknown":true,"tool":`},
		{"duplicate account", `"account":`, `"account":"side","account":`},
		{"case alias", `"account":`, `"Account":`},
		{"other tool", `"codex"`, `"claude"`},
		{"unsafe account", `"main"`, `".."`},
		{"future receipt", `03:00:00Z`, `03:00:01Z`},
		{"stale receipt", `03:00:00Z`, `02:59:34Z`},
		{"missing receipt", `"received_at":"2026-11-23T03:00:00Z",`, ``},
		{"no windows", officialQuotaTestWindow + `,` + officialQuotaTestLong, ``},
		{"duplicate window", officialQuotaTestLong, officialQuotaTestWindow},
		{"trailing value", `]}`, `]} {}`},
		{"unknown window field", `"id":`, `"label":"fixture","id":`},
		{"escaped duplicate percentage", `"used_percent":0`, `"used_percent":100,"used_\u0070ercent":0`},
		{"window case alias", `"used_percent":`, `"Used_Percent":`},
		{"missing percentage", `"used_percent":0,`, ``},
		{"null percentage", `"used_percent":0`, `"used_percent":null`},
		{"overflow percentage", `"used_percent":0`, `"used_percent":1e999`},
		{"above cap", `"used_percent":0`, `"used_percent":100.01`},
		{"mismatched duration", `"minutes":300`, `"minutes":301`},
		{"noncanonical id", `"five_hour"`, `"window_300"`},
		{"expired at receipt", `04:00:00Z`, `03:00:00Z`},
		{"null reset", `"2026-11-23T04:00:00Z"`, `null`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := strings.Replace(officialQuotaTestReport, tc.old, tc.replacement, 1)
			reading, err := decodeOfficialQuota([]byte(raw), "codex", now)
			if err != errRead || reading.Windows != nil || reading.Account != "" || !reading.ReceivedAt.IsZero() {
				t.Fatalf("unsafe report escaped %+v, %v", reading, err)
			}
		})
	}
}

func TestDecodeOfficialQuotaKeepsWindowsAcrossResetAtDelivery(t *testing.T) {
	now := time.Date(2026, 11, 23, 3, 0, 2, 0, time.UTC)
	raw := strings.Replace(officialQuotaTestReport, "04:00:00Z", "03:00:01Z", 1)
	reading, err := decodeOfficialQuota([]byte(raw), "codex", now)
	if err != nil || len(reading.Windows) != 2 || !reading.Windows[0].ResetsAt.Equal(now.Add(-time.Second)) || reading.Windows[1].Used != 100 {
		t.Fatalf("reading across a window reset = %+v, %v", reading, err)
	}
}

func TestDecodeOfficialClaudeQuotaRequiresAnUnattributedWindow(t *testing.T) {
	now := time.Date(2026, 11, 23, 3, 0, 0, 0, time.UTC)
	const claudeReport = `{"schema_version":1,"tool":"claude","received_at":"2026-11-23T03:00:00Z","windows":[` + officialQuotaTestWindow + `]}`
	reading, err := decodeOfficialQuota([]byte(claudeReport), "claude", now)
	if err != nil || reading.Account != "" || !slices.Equal(reading.Windows, []Window{
		{ID: "five_hour", Used: 0, ResetsAt: now.Add(time.Hour), Minutes: 300},
	}) {
		t.Fatalf("Claude reading = %+v, %v", reading, err)
	}
	withoutReset := strings.Replace(claudeReport, `"resets_at":"2026-11-23T04:00:00Z",`, "", 1)
	reading, err = decodeOfficialQuota([]byte(withoutReset), "claude", now)
	if err != nil || reading.Account != "" || !slices.Equal(reading.Windows, []Window{
		{ID: "five_hour", Used: 0, Minutes: 300},
	}) {
		t.Fatalf("Claude reading with an unknown reset = %+v, %v", reading, err)
	}
	for _, tc := range []struct{ name, old, replacement string }{
		{"account claim", `"tool":`, `"account":"main","tool":`},
		{"null account claim", `"tool":`, `"account":null,"tool":`},
		{"explicit null reset", `"2026-11-23T04:00:00Z"`, `null`},
		{"explicit zero reset", `"2026-11-23T04:00:00Z"`, `"0001-01-01T00:00:00Z"`},
		{"malformed reset", `"2026-11-23T04:00:00Z"`, `"unknown"`},
		{"elapsed reset", `"2026-11-23T04:00:00Z"`, `"2026-11-23T03:00:00Z"`},
		{"synthetic window", officialQuotaTestWindow, `{"id":"window_60","used_percent":0,"resets_at":"2026-11-23T04:00:00Z","minutes":60}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := strings.Replace(claudeReport, tc.old, tc.replacement, 1)
			got, err := decodeOfficialQuota([]byte(raw), "claude", now)
			if err != errRead || got.Windows != nil {
				t.Fatalf("unsafe Claude reading = %+v, %v", got, err)
			}
		})
	}
}
