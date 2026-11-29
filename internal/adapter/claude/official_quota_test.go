package claude

import (
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

func TestOfficialClaudeQuotaProjection(t *testing.T) {
	const session = `{"kind":"session","percent":0,"resets_at":"2029-01-01T03:00:00+03:00"}`
	const weekly = `{"kind":"weekly_all","percent":45.5,"resets_at":"2029-01-05T00:00:00Z"}`
	report := func(limits string) string {
		return `{"type":"assistant","usage_report":{"rate_limits":{"limits":[` + limits + `]}}}` + "\n"
	}
	wire := `{"type":"system","session_id":"private-session"}` + "\n" +
		report(weekly+`,{"kind":"weekly_model","percent":null,"resets_at":"irrelevant"},`+session) +
		`{"type":"result","is_error":false}`
	windows, err := parseOfficialQuota(strings.NewReader(wire))
	if err != nil || len(windows) != 2 {
		t.Fatalf("windows = %v, err = %v", windows, err)
	}
	if windows[0].ID != constants.UsageWindowFiveHour || windows[0].Minutes != 300 || windows[0].UsedPercent != 0 ||
		windows[0].ResetsAt.Format(time.RFC3339) != "2029-01-01T00:00:00Z" ||
		windows[1].ID != constants.UsageWindowSevenDay || windows[1].Minutes != 10080 || windows[1].UsedPercent != 45.5 {
		t.Fatalf("wrong quota projection: %v", windows)
	}

	for name, stream := range map[string]string{
		"missing server meters":   `{"type":"assistant","usage_report":{"rate_limits":{"limits":null}}}`,
		"ambiguous quota window":  report(session + "," + session),
		"duplicate report":        report(session) + report(weekly),
		"duplicate field":         report(strings.Replace(session, `"percent":0`, `"percent":0,"percent":20`, 1)),
		"missing percentage":      report(strings.Replace(session, `"percent":0`, `"percent":null`, 1)),
		"out of range percentage": report(strings.Replace(session, `"percent":0`, `"percent":100.1`, 1)),
		"invalid reset":           report(strings.Replace(session, "2029-01-01T03:00:00+03:00", "tomorrow", 1)),
		"ordinary assistant":      report(session) + `{"type":"assistant","message":"private-text"}`,
		"foreign report frame":    strings.Replace(report(session), "assistant", "system", 1),
		"malformed stream":        report(session) + "not-json",
		"failed result":           report(session) + `{"type":"result","is_error":true}`,
		"oversized stream":        report(session) + strings.Repeat(`{"type":"system"}`+"\n", officialQuotaOutputLimit/15),
	} {
		t.Run(name, func(t *testing.T) {
			if windows, err := parseOfficialQuota(strings.NewReader(stream)); err == nil || windows != nil {
				t.Fatal("accepted invalid Claude quota stream")
			}
		})
	}
}
