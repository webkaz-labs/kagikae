package claude

import (
	"bufio"
	"context"
	"io"
	"strings"
	"testing"
	"testing/synctest"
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

	t.Run("keep a zero percent session with an unknown reset", func(t *testing.T) {
		wire := report(`[],{"kind":"weekly_all","percent":45.5,"resets_at":"tomorrow"},{"kind":"session","percent":0,"resets_at":null}`)
		windows, err := parseOfficialQuota(strings.NewReader(wire))
		if err != nil || len(windows) != 1 || windows[0].ID != constants.UsageWindowFiveHour ||
			windows[0].UsedPercent != 0 || !windows[0].ResetsAt.IsZero() {
			t.Fatalf("windows = %v, err = %v", windows, err)
		}
	})

	for name, stream := range map[string]string{
		"missing server meters":      `{"type":"assistant","usage_report":{"rate_limits":{"limits":null}}}`,
		"ambiguous quota window":     report(session + "," + session),
		"duplicate malformed window": report(`{"kind":"session"},` + session + "," + weekly),
		"duplicate report":           report(session) + report(weekly),
		"duplicate field":            report(strings.Replace(session, `"percent":0`, `"percent":0,"percent":20`, 1) + "," + weekly),
		"missing percentage":         report(strings.Replace(session, `"percent":0`, `"percent":null`, 1)),
		"out of range percentage":    report(strings.Replace(session, `"percent":0`, `"percent":100.1`, 1)),
		"invalid reset":              report(strings.Replace(session, "2029-01-01T03:00:00+03:00", "tomorrow", 1)),
		"ordinary assistant":         report(session) + `{"type":"assistant","message":"private-text"}`,
		"foreign report frame":       strings.Replace(report(session), "assistant", "system", 1),
		"malformed stream":           report(session) + "not-json",
		"failed result":              report(session) + `{"type":"result","is_error":true}`,
		"oversized stream":           report(session) + strings.Repeat(`{"type":"system"}`+"\n", officialQuotaOutputLimit/15),
	} {
		t.Run(name, func(t *testing.T) {
			if windows, err := parseOfficialQuota(strings.NewReader(stream)); err == nil || windows != nil {
				t.Fatal("accepted invalid Claude quota stream")
			}
		})
	}
}

type sdkQuotaTestInput struct{ strings.Builder }

func (*sdkQuotaTestInput) Close() error { return nil }

func TestOfficialClaudeSDKQuotaExchange(t *testing.T) {
	const init = `{"type":"control_response","response":{"subtype":"success","request_id":"initialize","response":{"tools":["private-tool"]}}}` + "\n"
	const meters = `"five_hour":{"utilization":0,"resets_at":"2029-01-01T03:00:00+03:00"},"seven_day":null`
	const usage = `{"type":"control_response","response":{"subtype":"success","request_id":"usage","response":{"subscription_type":"pro","rate_limits_available":true,"rate_limits":{` + meters + `,"model_scoped":[{"display_name":"private-label"}]}}}}` + "\n"
	const system = `{"type":"system","session_id":"private-session"}` + "\n"

	t.Run("ordered exchange and stdin EOF", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			requests, input := io.Pipe()
			output, replies := io.Pipe()
			// Virtual time advances only if the exchange stops making progress.
			timeout := time.AfterFunc(time.Second, func() {
				_ = requests.CloseWithError(context.DeadlineExceeded)
				_ = replies.CloseWithError(context.DeadlineExceeded)
			})
			defer timeout.Stop()
			peerDone := make(chan struct{})
			go func() {
				defer close(peerDone)
				defer requests.Close()
				defer replies.Close()
				peer := bufio.NewReader(requests)
				for _, step := range []struct{ subtype, reply string }{
					{"initialize", system + init},
					{"get_usage", system + usage},
				} {
					line, err := peer.ReadString('\n')
					if err != nil || !strings.Contains(line, `"subtype":"`+step.subtype+`"`) || peer.Buffered() != 0 {
						t.Errorf("expected only %s before replying, read error = %v", step.subtype, err)
						return
					}
					if _, err := io.WriteString(replies, step.reply); err != nil {
						t.Errorf("writing %s response: %v", step.subtype, err)
						return
					}
				}
				if _, err := peer.ReadByte(); err != io.EOF {
					t.Errorf("expected stdin EOF after usage response, got %v", err)
					return
				}
				if _, err := io.WriteString(replies, system); err != nil {
					t.Errorf("writing shutdown notification: %v", err)
				}
			}()

			windows, err := exchangeSDKQuota(input, output, nil)
			_ = input.Close()
			_ = output.Close()
			<-peerDone
			if err != nil || len(windows) != 1 || windows[0].ID != constants.UsageWindowFiveHour ||
				windows[0].UsedPercent != 0 || windows[0].ResetsAt.Format(time.RFC3339) != "2029-01-01T00:00:00Z" {
				t.Fatalf("windows = %v, err = %v", windows, err)
			}
		})
	})

	for name, short := range map[string]string{
		"missing reset":       `{"utilization":0}`,
		"wrong reset type":    `{"utilization":0,"resets_at":123}`,
		"zero reset date":     `{"utilization":0,"resets_at":"0001-01-01T00:00:00Z"}`,
		"invalid meter shape": `[]`,
		"invalid percentage":  `{"utilization":105,"resets_at":null}`,
	} {
		t.Run("keep weekly after "+name, func(t *testing.T) {
			reply := strings.Replace(usage, meters, `"five_hour":`+short+`,"seven_day":{"utilization":45.5,"resets_at":null}`, 1)
			var input sdkQuotaTestInput
			windows, err := exchangeSDKQuota(&input, strings.NewReader(init+reply), nil)
			if err != nil || len(windows) != 1 || windows[0].ID != constants.UsageWindowSevenDay ||
				windows[0].UsedPercent != 45.5 || !windows[0].ResetsAt.IsZero() {
				t.Fatalf("windows = %v, err = %v", windows, err)
			}
		})
	}

	for _, tc := range []struct {
		name, stream string
		calls        int
	}{
		{"wrong initialization ID", usage, 1},
		{"failed initialization", strings.Replace(init, "success", "error", 1), 1},
		{"missing usage", init, 2},
		{"wrong usage ID", init + strings.Replace(usage, `"request_id":"usage"`, `"request_id":"other"`, 1), 2},
		{"ordinary assistant", init + strings.Replace(usage, "control_response", "assistant", 1), 2},
		{"errored usage", init + strings.Replace(usage, "success", "error", 1), 2},
		{"unavailable despite meters", init + strings.Replace(usage, "true", "false", 1), 2},
		{"missing subscription", init + strings.Replace(usage, `"pro"`, "null", 1), 2},
		{"duplicate utilization", init + strings.Replace(usage, `"seven_day":null`, `"seven_day":{"utilization":0,"utilization":8,"resets_at":null}`, 1), 2},
		{"duplicate standard meter", init + strings.Replace(usage, `"five_hour":`, `"five_hour":null,"five_hour":`, 1), 2},
		{"out of range", init + strings.Replace(usage, `"utilization":0`, `"utilization":101`, 1), 2},
		{"missing reset", init + strings.Replace(usage, `,"resets_at":"2029-01-01T03:00:00+03:00"`, "", 1), 2},
		{"duplicate reply after close", init + usage + usage, 2},
		{"malformed trailing event", init + usage + "{", 2},
		{"total output exceeds budget", init + usage + strings.Repeat(system, officialQuotaOutputLimit/len(system)), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var input sdkQuotaTestInput
			windows, err := exchangeSDKQuota(&input, strings.NewReader(tc.stream), nil)
			if calls := strings.Count(input.String(), "\n"); calls != tc.calls {
				t.Fatalf("sent %d requests, want %d", calls, tc.calls)
			}
			if windows != nil || err != errOfficialQuota {
				t.Fatal("invalid SDK reply yielded quota or a non-generic error")
			}
		})
	}
}
