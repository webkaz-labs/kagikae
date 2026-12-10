package cmd

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
)

var quotaWatchContractFile = filepath.Join("..", "..", "desktop", "internal", "overview", "testdata", "quota-watch-snapshots.jsonl")

func TestQuotaWatchSnapshotContract(t *testing.T) {
	env := map[string]string{
		constants.QuotaForecastTrendEnv:    "1",
		constants.QuotaLaunchCandidatesEnv: "1",
		constants.QuotaOverviewHistoryEnv:  "1",
	}
	for _, name := range []string{constants.QuotaPastWindowsEnv, constants.QuotaAppServerReceiptEnv, constants.QuotaClaudeProviderReceiptEnv} {
		t.Setenv(name, "1")
	}
	app := testApp(t, env)
	start := app.Now().UTC()
	var mu sync.Mutex
	clock := start
	app.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return clock }
	for _, a := range []struct{ tool, name string }{
		{constants.ToolClaude, "main"},
		{constants.ToolClaude, "side"},
		{constants.ToolClaude, "alt"},
		{constants.ToolCodex, "main"},
		{constants.ToolCodex, "side"},
	} {
		quotaTestAccount(t, app, a.tool, a.name, "-"+a.name)
	}
	be, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	if err := be.Delete(t.Context(), account.SecretRef(constants.ToolClaude, "alt", "auth")); err != nil {
		t.Fatal(err)
	}
	if _, err := app.mutateState(func(st *state.State) {
		st.Active[constants.ToolClaude] = "main"
		st.Active[constants.ToolCodex] = "main"
	}); err != nil {
		t.Fatal(err)
	}
	const ticks = 4
	tick := func() int { return int(app.Now().Sub(start) / (10 * time.Minute)) }
	claude := func(short, week float64, shortReset, weekReset time.Time) string {
		return fmt.Sprintf(`{"five_hour":{"utilization":%g,"resets_at":%q},"seven_day":{"utilization":%g,"resets_at":%q}}`, short, shortReset.Format(time.RFC3339), week, weekReset.Format(time.RFC3339))
	}
	codexWindow := func(used float64, seconds int, reset time.Time) string {
		return fmt.Sprintf(`{"used_percent":%g,"limit_window_seconds":%d,"reset_at":%d}`, used, seconds, reset.Unix())
	}
	shortReset, weekReset := start.Add(3*time.Hour), start.Add(50*time.Hour)
	codexWeekReset, codexShortReset := start.Add(100*time.Hour), start.Add(15*time.Minute)
	app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		i := tick()
		_, claudeName, _ := strings.Cut(req.Header.Get("Authorization"), quotaTokenCanary+"-")
		_, codexName, _ := strings.Cut(req.Header.Get("ChatGPT-Account-Id"), quotaIdentityCanary+"-")
		status, body := http.StatusOK, ""
		switch {
		case claudeName == "main":
			body = claude(10+4*float64(i), 30+float64(i), shortReset, weekReset)
		case claudeName == "side" && (i == 1 || i == 2):
			status, body = http.StatusInternalServerError, "failure"
		case claudeName == "side":
			body = claude(40+2*float64(i), 60+float64(i), shortReset, weekReset)
		case codexName == "main":
			body = `{"rate_limit":{"primary_window":` + codexWindow(25+float64(i), 604800, codexWeekReset) + `}}`
		case codexName == "side" && i == 2:
			status, body = http.StatusInternalServerError, "failure"
		case codexName == "side" && i == 3:
			body = `{"rate_limit":{"primary_window":` + codexWindow(3, 18000, start.Add(5*time.Hour+15*time.Minute)) + `,"secondary_window":` + codexWindow(22, 604800, codexWeekReset) + `}}`
		case codexName == "side":
			body = `{"rate_limit":{"primary_window":` + codexWindow(50+float64(i), 18000, codexShortReset) + `,"secondary_window":` + codexWindow(20+float64(i), 604800, codexWeekReset) + `}}`
		default:
			t.Errorf("unexpected quota request: %s", req.URL)
			status = http.StatusNotFound
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}

	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = write
	t.Cleanup(func() { os.Stdout = stdout })
	tickCh := make(chan time.Time)
	var out bytes.Buffer
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(read)
		scanner.Buffer(nil, 1<<20)
		completed := 0
		for scanner.Scan() {
			line := scanner.Bytes()
			out.Write(line)
			out.WriteByte('\n')
			if bytes.Contains(line, []byte(`"phase":"baseline"`)) {
				continue
			}
			completed++
			if completed == ticks {
				close(tickCh)
				continue
			}
			mu.Lock()
			clock = start.Add(time.Duration(completed) * 10 * time.Minute)
			next := clock
			mu.Unlock()
			select {
			case tickCh <- next:
			case <-stopped:
			}
		}
		if err := scanner.Err(); err != nil {
			t.Errorf("read watch stream: %v", err)
			_, _ = io.Copy(io.Discard, read) // keep the watch from blocking on a full pipe
		}
	}()
	code := runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, tickCh, quotaFlags{includeLocalUsage: true}, nil)
	close(stopped)
	if err := write.Close(); err != nil {
		t.Fatal(err)
	}
	<-done
	os.Stdout = stdout
	if code != constants.ExitOK {
		t.Fatalf("watch exit=%d: %s", code, out.String())
	}
	want := out.Bytes()
	if missing := quotaWatchContractCases(t, want); len(missing) > 0 {
		t.Fatalf("contract fixture lost its cases: %v\n%s", missing, want)
	}
	if os.Getenv("KAE_UPDATE_QUOTA_WATCH_CONTRACT") == "1" {
		if err := os.WriteFile(quotaWatchContractFile, want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(quotaWatchContractFile)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("%s differs from the CLI watch (rerun with KAE_UPDATE_QUOTA_WATCH_CONTRACT=1): %v", quotaWatchContractFile, err)
	}
}

// quotaWatchContractCases names each scenario the native contract test relies
// on that the produced stream no longer contains.
func quotaWatchContractCases(t *testing.T, stream []byte) []string {
	t.Helper()
	type window struct {
		ID       string    `json:"id"`
		ResetsAt time.Time `json:"resets_at"`
	}
	type row struct {
		Tool    string `json:"tool"`
		Account string `json:"account"`
		Active  *bool  `json:"active"`
		State   string `json:"state"`
		Usage   *struct {
			Observation struct {
				Delivery string `json:"delivery"`
			} `json:"observation"`
			Windows []window `json:"windows"`
		} `json:"usage"`
		Forecasts []struct {
			State string          `json:"state"`
			Rough json.RawMessage `json:"rough"`
		} `json:"forecasts"`
	}
	var snapshot struct {
		Phase            string    `json:"phase"`
		ObservedAt       time.Time `json:"observed_at"`
		Accounts         []row     `json:"accounts"`
		LaunchCandidates *struct {
			Tools []struct {
				Tool     string `json:"tool"`
				Accounts []struct {
					Account  string   `json:"account"`
					Eligible bool     `json:"eligible"`
					Limiting string   `json:"limiting_window"`
					Required []string `json:"required_windows"`
				} `json:"accounts"`
			} `json:"tools"`
		} `json:"launch_candidates"`
	}
	found := map[string]bool{}
	for line := range bytes.Lines(stream) {
		if err := json.Unmarshal(line, &snapshot); err != nil {
			t.Fatalf("invalid snapshot %s: %v", line, err)
		}
		if snapshot.Phase != "complete" {
			continue
		}
		sampled := map[string]bool{}
		for _, r := range snapshot.Accounts {
			key := r.Tool + "/" + r.Account
			windows := map[string]bool{}
			replay := r.Usage != nil && r.Usage.Observation.Delivery == constants.UsageDeliveryCacheReplay
			if r.Usage != nil {
				for _, w := range r.Usage.Windows {
					windows[w.ID] = true
					found["elapsed window"] = found["elapsed window"] || !w.ResetsAt.After(snapshot.ObservedAt)
				}
			}
			if r.State == constants.QuotaSampled && r.Tool == constants.ToolClaude && r.Active != nil {
				sampled[fmt.Sprint(*r.Active)] = true
			}
			found["failed request kept its reading"] = found["failed request kept its reading"] || r.State == constants.QuotaRequestFailed && replay && len(windows) == 2
			found["unavailable without a reading"] = found["unavailable without a reading"] || r.State == constants.QuotaUnavailable && r.Usage == nil
			found["Codex weekly-only reading"] = found["Codex weekly-only reading"] || key == "codex/main" && windows[constants.UsageWindowSevenDay] && !windows[constants.UsageWindowFiveHour]
			found["Codex reading with both windows"] = found["Codex reading with both windows"] || key == "codex/side" && windows[constants.UsageWindowSevenDay] && windows[constants.UsageWindowFiveHour]
			found["recovered after failure"] = found["recovered after failure"] || found["failed request kept its reading"] && key == "claude/side" && r.State == constants.QuotaSampled
			for _, f := range r.Forecasts {
				found["numeric forecast"] = found["numeric forecast"] || f.State == constants.ForecastNumeric
				found["rough forecast"] = found["rough forecast"] || len(f.Rough) > 0
			}
		}
		found["active and inactive Claude responses"] = found["active and inactive Claude responses"] || sampled["true"] && sampled["false"]
		if snapshot.LaunchCandidates != nil {
			for _, tool := range snapshot.LaunchCandidates.Tools {
				for _, a := range tool.Accounts {
					found["weekly-only launch candidate"] = found["weekly-only launch candidate"] || tool.Tool == constants.ToolCodex && a.Account == "main" &&
						a.Eligible && a.Limiting == constants.UsageWindowSevenDay && len(a.Required) == 1
				}
			}
		}
	}
	var missing []string
	for _, name := range []string{
		"active and inactive Claude responses", "failed request kept its reading", "recovered after failure",
		"unavailable without a reading", "Codex weekly-only reading", "weekly-only launch candidate",
		"Codex reading with both windows", "elapsed window", "numeric forecast", "rough forecast",
	} {
		if !found[name] {
			missing = append(missing, name)
		}
	}
	return missing
}
