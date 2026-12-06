package claude

import (
	"bufio"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"io"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func exchangeSDKQuota(in io.WriteCloser, out io.Reader) ([]usagelimit.Window, error) {
	budget := &io.LimitedReader{R: out, N: officialQuotaOutputLimit + 1}
	scan := bufio.NewScanner(budget)
	scan.Buffer(nil, officialQuotaOutputLimit+1)

	// One request is outstanding at a time. After closing stdin only system
	// notifications and EOF are expected.
	receive := func(id string) (jsontext.Value, error) {
		for scan.Scan() {
			var event struct {
				Type     string `json:"type"`
				Response struct {
					ID      string         `json:"request_id"`
					Subtype string         `json:"subtype"`
					Body    jsontext.Value `json:"response"`
				} `json:"response"`
			}
			if budget.N == 0 || json.Unmarshal(scan.Bytes(), &event) != nil {
				return nil, errOfficialQuota
			}
			if event.Type == "system" {
				continue
			}
			res := event.Response
			if id == "" || event.Type != "control_response" || res.ID != id || res.Subtype != "success" || res.Body.Kind() != '{' {
				return nil, errOfficialQuota
			}
			return res.Body, nil
		}
		if id != "" || scan.Err() != nil || budget.N == 0 {
			return nil, errOfficialQuota
		}
		return nil, nil
	}

	request := func(id, body string) (jsontext.Value, error) {
		if _, err := io.WriteString(in, `{"type":"control_request","request_id":"`+id+`","request":`+body+"}\n"); err != nil {
			return nil, errOfficialQuota
		}
		return receive(id)
	}
	if _, err := request("initialize", `{"subtype":"initialize","hooks":{}}`); err != nil {
		return nil, err
	}
	body, err := request("usage", `{"subtype":"get_usage","skip_behaviors":true}`)
	if err != nil || in.Close() != nil {
		return nil, errOfficialQuota
	}
	if _, err := receive(""); err != nil {
		return nil, err
	}
	var report struct {
		SubscriptionType    string `json:"subscription_type"`
		RateLimitsAvailable bool   `json:"rate_limits_available"`
		RateLimits          struct {
			FiveHour *apiUsageWindow `json:"five_hour"`
			SevenDay *apiUsageWindow `json:"seven_day"`
		} `json:"rate_limits"`
	}
	if json.Unmarshal(body, &report) != nil || !report.RateLimitsAvailable || strings.TrimSpace(report.SubscriptionType) == "" {
		return nil, errOfficialQuota
	}

	var windows []usagelimit.Window
	for _, meter := range []struct {
		value   *apiUsageWindow
		id      string
		minutes int
	}{
		{report.RateLimits.FiveHour, constants.UsageWindowFiveHour, 300},
		{report.RateLimits.SevenDay, constants.UsageWindowSevenDay, 10080},
	} {
		if meter.value == nil {
			continue
		}
		w, ok := meter.value.window(meter.id, meter.minutes)
		if !ok || w.ResetsAt.IsZero() {
			return nil, errOfficialQuota
		}
		windows = append(windows, w)
	}
	if len(windows) == 0 {
		return nil, errOfficialQuota
	}
	return windows, nil
}
