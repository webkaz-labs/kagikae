package codex

import (
	"slices"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

const (
	officialQuotaWorkspace = `"accountId":"ws-main"`
	officialQuotaFiveHour  = `{"usedPercent":0,"windowDurationMins":300,"resetsAt":1800000000}`
	officialQuotaSevenDay  = `{"usedPercent":100,"windowDurationMins":10080,"resetsAt":1800003600}`
	officialQuotaCredits   = `{"hasCredits":false,"unlimited":false,"balance":"0"}`
)

func TestParseOfficialQuota(t *testing.T) {
	workspace, _ := adapter.NewResidentAccount("ws-main")
	short := usagelimit.Window{
		ID: constants.UsageWindowFiveHour, Minutes: 300, ResetsAt: time.Unix(1800000000, 0).UTC(),
	}
	long := usagelimit.Window{
		ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 100, ResetsAt: time.Unix(1800003600, 0).UTC(),
	}
	for _, tc := range []struct {
		name, limits string
		want         []usagelimit.Window
	}{
		{"both windows in length order", `"primary":` + officialQuotaSevenDay + `,"secondary":` + officialQuotaFiveHour, []usagelimit.Window{short, long}},
		{"identical lengths agree", `"primary":` + officialQuotaFiveHour + `,"secondary":` + officialQuotaFiveHour, []usagelimit.Window{short}},
		{
			"null primary and a distinct duration with no reset", `"primary":null,"secondary":{"usedPercent":27,"windowDurationMins":60,"resetsAt":null}`,
			[]usagelimit.Window{{ID: "window_60", Minutes: 60, UsedPercent: 27}},
		},
		{
			"missing reset", `"primary":{"usedPercent":27,"windowDurationMins":60}`,
			[]usagelimit.Window{{ID: "window_60", Minutes: 60, UsedPercent: 27}},
		},
		{"conflicting equal lengths", `"primary":` + officialQuotaFiveHour + `,"secondary":{"usedPercent":7,"windowDurationMins":300,"resetsAt":1800000000}`, nil},
		{"empty windows", `"primary":null,"secondary":null`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := `{` + officialQuotaWorkspace + `,"rateLimits":{` + tc.limits + `},"rateLimitsByLimitId":{"metadata":{}}}`
			quota, ok := (Codex{}).ParseOfficialQuota([]byte(result), workspace)
			windows := quota.Windows
			if ok != (len(tc.want) > 0) || !slices.Equal(windows, tc.want) {
				t.Fatalf("windows = %+v, ok = %v; want %+v", windows, ok, tc.want)
			}
		})
	}
}

func TestParseOfficialQuotaOrdinaryUsage(t *testing.T) {
	workspace, _ := adapter.NewResidentAccount("ws-main")
	const limits = `"rateLimits":{"primary":` + officialQuotaFiveHour + `}`
	for _, tc := range []struct {
		name, field string
		want        OrdinaryUsage
	}{
		{"older server omits the field", "", OrdinaryUsageUnknown},
		{"unavailable for the active account", `"ordinaryUsageAllowed":null,`, OrdinaryUsageUnknown},
		{"explicitly allowed", `"ordinaryUsageAllowed":true,`, OrdinaryUsageAllowed},
		{"explicitly denied", `"ordinaryUsageAllowed":false,`, OrdinaryUsageDenied},
		{"string is not a denial", `"ordinaryUsageAllowed":"false",`, OrdinaryUsageUnknown},
		{"number is not a denial", `"ordinaryUsageAllowed":0,`, OrdinaryUsageUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := `{` + tc.field + officialQuotaWorkspace + `,` + limits + `}`
			quota, ok := (Codex{}).ParseOfficialQuota([]byte(result), workspace)
			if !ok || len(quota.Windows) != 1 || quota.OrdinaryUsage != tc.want {
				t.Fatalf("quota = %+v, ok = %v; want ordinary usage %v", quota, ok, tc.want)
			}
		})
	}
	for _, flag := range []struct {
		value string
		want  OrdinaryUsage
	}{{"true", OrdinaryUsageAllowed}, {"false", OrdinaryUsageDenied}} {
		result := `{"ordinaryUsageAllowed":` + flag.value + `,` + officialQuotaWorkspace + `,"rateLimits":{"primary":null,"secondary":null}}`
		if quota, ok := (Codex{}).ParseOfficialQuota([]byte(result), workspace); !ok || quota.OrdinaryUsage != flag.want || len(quota.Windows) != 0 {
			t.Fatalf("permission without windows: %+v, ok = %v; want %v", quota, ok, flag.want)
		}
	}
	for _, tc := range []struct{ name, result string }{
		{"denial for another workspace", `{"ordinaryUsageAllowed":false,"accountId":"ws-side",` + limits + `}`},
		{"alternate-case denial", `{"OrdinaryUsageAllowed":true,"ordinaryUsageAllowed":false,` + officialQuotaWorkspace + `,` + limits + `}`},
		{"snake-case denial", `{"ordinary_usage_allowed":false,` + officialQuotaWorkspace + `,` + limits + `}`},
		{"conflicting windows alongside denial", `{"ordinaryUsageAllowed":false,` + officialQuotaWorkspace + `,"rateLimits":{"primary":` + officialQuotaFiveHour + `,"secondary":{"usedPercent":99,"windowDurationMins":300}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if quota, ok := (Codex{}).ParseOfficialQuota([]byte(tc.result), workspace); ok || quota.OrdinaryUsage != OrdinaryUsageUnknown {
				t.Fatalf("quota = %+v, ok = %v; want the result refused", quota, ok)
			}
		})
	}
}

func TestParseOfficialQuotaStopAndCredits(t *testing.T) {
	workspace, _ := adapter.NewResidentAccount("ws-main")
	for _, tc := range []struct {
		name, fields string
		stop         RateLimitStop
		credits      bool
	}{
		{"older server omits both", "", RateLimitStopNone, false},
		{"null reached type and credits", `,"rateLimitReachedType":null,"credits":null`, RateLimitStopNone, false},
		{"rate limit reached", `,"rateLimitReachedType":"rate_limit_reached"`, RateLimitStopTime, false},
		{"owner credits depleted", `,"rateLimitReachedType":"workspace_owner_credits_depleted","credits":{"hasCredits":false,"unlimited":false,"balance":"0"}`, RateLimitStopCredits, false},
		{"member credits depleted", `,"rateLimitReachedType":"workspace_member_credits_depleted"`, RateLimitStopCredits, false},
		{"owner usage limit", `,"rateLimitReachedType":"workspace_owner_usage_limit_reached"`, RateLimitStopOther, false},
		{"member usage limit", `,"rateLimitReachedType":"workspace_member_usage_limit_reached"`, RateLimitStopOther, false},
		{"value Codex adds later", `,"rateLimitReachedType":"weekly_cap_reached"`, RateLimitStopOther, false},
		{"number reached type", `,"rateLimitReachedType":1`, RateLimitStopOther, false},
		{"snake-case reached type", `,"rate_limit_reached_type":"rate_limit_reached"`, RateLimitStopOther, false},
		{"alternate-case reached type", `,"RateLimitReachedType":"rate_limit_reached","rateLimitReachedType":"rate_limit_reached"`, RateLimitStopOther, false},
		{"has credits", `,"credits":{"hasCredits":true,"unlimited":false,"balance":"12.5"}`, RateLimitStopNone, true},
		{"unlimited credits", `,"credits":{"hasCredits":false,"unlimited":true}`, RateLimitStopNone, true},
		{"no credits", `,"credits":{"hasCredits":false,"unlimited":false}`, RateLimitStopNone, false},
		{"string flag", `,"credits":{"hasCredits":"true","unlimited":false}`, RateLimitStopNone, false},
		{"credits of another type", `,"credits":[]`, RateLimitStopNone, false},
		{"snake-case credit flag", `,"credits":{"has_credits":false,"hasCredits":true,"unlimited":false}`, RateLimitStopNone, false},
		{"alternate-case credits", `,"Credits":{"hasCredits":false},"credits":{"hasCredits":true,"unlimited":false}`, RateLimitStopNone, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := `{` + officialQuotaWorkspace + `,"rateLimits":{"primary":` + officialQuotaSevenDay + tc.fields + `}}`
			quota, ok := (Codex{}).ParseOfficialQuota([]byte(result), workspace)
			if !ok || len(quota.Windows) != 1 || quota.Stop != tc.stop || quota.CreditsAvailable != tc.credits {
				t.Fatalf("quota = %+v, ok = %v; want stop %v credits %v", quota, ok, tc.stop, tc.credits)
			}
		})
	}
}

func TestParseOfficialQuotaKeepsIndependentMeasurement(t *testing.T) {
	workspace, _ := adapter.NewResidentAccount("ws-main")
	for _, tc := range []struct {
		name, window string
	}{
		{"window has wrong type", `[]`},
		{"missing percent", `{"windowDurationMins":300}`},
		{"null percent", `{"usedPercent":null,"windowDurationMins":300}`},
		{"negative percent", `{"usedPercent":-1,"windowDurationMins":300}`},
		{"percent over cap", `{"usedPercent":101,"windowDurationMins":300}`},
		{"fractional percent", `{"usedPercent":0.5,"windowDurationMins":300}`},
		{"numeric string percent", `{"usedPercent":"0","windowDurationMins":300}`},
		{"null duration", `{"usedPercent":0,"windowDurationMins":null}`},
		{"duration over bound", `{"usedPercent":0,"windowDurationMins":153722868}`},
		{"zero duration", `{"usedPercent":0,"windowDurationMins":0}`},
		{"reset in milliseconds", `{"usedPercent":0,"windowDurationMins":300,"resetsAt":1800000000000}`},
		{"numeric string reset", `{"usedPercent":0,"windowDurationMins":300,"resetsAt":"1800000000"}`},
		{"reset is not positive", `{"usedPercent":0,"windowDurationMins":300,"resetsAt":0}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := `{` + officialQuotaWorkspace + `,"rateLimits":{"primary":` + tc.window + `,"secondary":` + officialQuotaSevenDay + `}}`
			quota, ok := (Codex{}).ParseOfficialQuota([]byte(result), workspace)
			windows := quota.Windows
			if !ok || len(windows) != 1 || windows[0].ID != constants.UsageWindowSevenDay {
				t.Fatalf("windows = %+v, ok = %v; want only the seven-day window", windows, ok)
			}
		})
	}
}

func TestParseOfficialQuotaRejectsAmbiguousResult(t *testing.T) {
	const validLimits = `"rateLimits":{"primary":` + officialQuotaFiveHour + `}`
	const validResult = `{` + officialQuotaWorkspace + `,` + validLimits + `}`
	workspace, _ := adapter.NewResidentAccount("ws-main")
	for _, tc := range []struct {
		name, result string
	}{
		{"missing workspace", `{` + validLimits + `}`},
		{"null workspace", `{"accountId":null,` + validLimits + `}`},
		{"incorrect workspace", `{"accountId":"ws-side",` + validLimits + `}`},
		{"different value case", `{"accountId":"WS-MAIN",` + validLimits + `}`},
		{"duplicate workspace", `{"accountId":"ws-side",` + officialQuotaWorkspace + `,` + validLimits + `}`},
		{"alternate-case workspace", `{"AccountID":"ws-side",` + officialQuotaWorkspace + `,` + validLimits + `}`},
		{"snake-case workspace", `{"account_id":"ws-side",` + officialQuotaWorkspace + `,` + validLimits + `}`},
		{"alternate-case quota snapshot", `{` + officialQuotaWorkspace + `,"RateLimits":{},` + validLimits + `}`},
		{"alternate-case primary", `{` + officialQuotaWorkspace + `,"rateLimits":{"Primary":null,"secondary":` + officialQuotaSevenDay + `}}`},
		{"alternate-case percentage", `{` + officialQuotaWorkspace + `,"rateLimits":{"primary":{"UsedPercent":0,"windowDurationMins":300},"secondary":` + officialQuotaSevenDay + `}}`},
		{"escaped duplicate duration", `{` + officialQuotaWorkspace + `,"rateLimits":{"primary":{"usedPercent":0,"windowDurationMins":300,"windowDuration\u004dins":300},"secondary":` + officialQuotaSevenDay + `}}`},
		{"duplicate in ignored metadata", `{` + officialQuotaWorkspace + `,` + validLimits + `,"rateLimitsByLimitId":{"same":{},"same":{}}}`},
		{"malformed JSON", `{` + officialQuotaWorkspace + `,` + validLimits},
		{"trailing JSON", validResult + `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if quota, ok := (Codex{}).ParseOfficialQuota([]byte(tc.result), workspace); ok || len(quota.Windows) != 0 || quota.OrdinaryUsage != OrdinaryUsageUnknown {
				t.Fatalf("ambiguous result yielded %+v, ok = %v", quota, ok)
			}
		})
	}
	if quota, ok := (Codex{}).ParseOfficialQuota([]byte(validResult), adapter.ResidentAccount{}); ok || len(quota.Windows) != 0 || quota.OrdinaryUsage != OrdinaryUsageUnknown {
		t.Fatalf("missing expected workspace yielded %+v, ok = %v", quota, ok)
	}
}

func TestOfficialQuotaCaptureMatches(t *testing.T) {
	const auth = `"https://api.openai.com/auth":{"chatgpt_user_id":"user-main","chatgpt_account_id":"ws-main"}`
	identity := makeJWT(`{` + auth + `}`)
	access := makeJWT(`{"exp":1800000000,` + auth + `}`)
	capture := chatgptLoginJSON("chatgpt", identity, access, "ws-main")
	conflicting := chatgptLoginJSON("chatgpt", identity, access, "ws-side")
	mainUser, _ := adapter.NewResidentAccount("user-main")
	mainWorkspace, _ := adapter.NewResidentAccount("ws-main")
	sideUser, _ := adapter.NewResidentAccount("user-side")
	sideWorkspace, _ := adapter.NewResidentAccount("ws-side")
	for _, tc := range []struct {
		name            string
		capture         []byte
		user, workspace adapter.ResidentAccount
		want            bool
	}{
		{"same user and workspace", capture, mainUser, mainWorkspace, true},
		{"different user in same workspace", capture, sideUser, mainWorkspace, false},
		{"same user in different workspace", capture, mainUser, sideWorkspace, false},
		{"capture has incoherent workspace", conflicting, mainUser, mainWorkspace, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, got := (Codex{}).OfficialQuotaCaptureMatches(tc.capture, tc.user, tc.workspace); got != tc.want {
				t.Errorf("match = %v, want %v", got, tc.want)
			}
		})
	}
}
