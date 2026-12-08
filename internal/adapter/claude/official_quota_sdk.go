package claude

import (
	"bufio"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"io"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func exchangeSDKQuota(in io.WriteCloser, out io.Reader, initialized func()) ([]usagelimit.Window, error) {
	return exchangeSDKQuotaWithCompletion(in, out, initialized, nil)
}

// awaitCompletion belongs to the independent quota worker. It returns only
// after that worker has positive evidence that the SDK can close its input.
func exchangeSDKQuotaWithCompletion(in io.WriteCloser, out io.Reader, initialized, awaitCompletion func()) (result []usagelimit.Window, resultErr error) {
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

	if awaitCompletion != nil {
		defer func() {
			drained := make(chan error, 1)
			go func() {
				_, err := receive("")
				if err != nil {
					// Keep the pipe flowing after rejecting the stream. Closing it
					// with a refresh in flight could also stop the SDK early.
					_, _ = io.Copy(io.Discard, out)
				}
				drained <- err
			}()
			awaitCompletion()
			closeErr := in.Close()
			drainErr := <-drained
			if resultErr == nil && (closeErr != nil || drainErr != nil) {
				result, resultErr = nil, errOfficialQuota
			}
		}()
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
	if initialized != nil {
		initialized()
	}
	body, err := request("usage", `{"subtype":"get_usage","skip_behaviors":true}`)
	if err != nil {
		return nil, errOfficialQuota
	}
	if awaitCompletion == nil {
		if in.Close() != nil {
			return nil, errOfficialQuota
		}
		if _, err := receive(""); err != nil {
			return nil, err
		}
	}
	var report struct {
		SubscriptionType    string `json:"subscription_type"`
		RateLimitsAvailable bool   `json:"rate_limits_available"`
		RateLimits          struct {
			FiveHour jsontext.Value `json:"five_hour"`
			SevenDay jsontext.Value `json:"seven_day"`
		} `json:"rate_limits"`
	}
	if json.Unmarshal(body, &report) != nil || !report.RateLimitsAvailable || strings.TrimSpace(report.SubscriptionType) == "" {
		return nil, errOfficialQuota
	}

	var windows []usagelimit.Window
	for _, meter := range []struct {
		value   jsontext.Value
		minutes int
	}{
		{report.RateLimits.FiveHour, 300},
		{report.RateLimits.SevenDay, 10080},
	} {
		var limit struct {
			Utilization jsontext.Value `json:"utilization"`
			ResetsAt    jsontext.Value `json:"resets_at"`
		}
		if json.Unmarshal(meter.value, &limit) != nil {
			continue
		}
		if window, ok := officialQuotaWindow(meter.minutes, limit.Utilization, limit.ResetsAt); ok {
			windows = append(windows, window)
		}
	}
	if len(windows) == 0 {
		return nil, errOfficialQuota
	}
	return windows, nil
}
