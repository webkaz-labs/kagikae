package cmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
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
	// The same variables startWatch in desktop/internal/runner/watch.go gives
	// the default overview watch (--include-local-usage, no Codex file trial).
	// None names a path. The stdin refresh it also enables is not exercised.
	env := map[string]string{constants.ClaudeLoginObservationEnv: "2"}
	for _, name := range []string{
		constants.UsageRecordedAtEnv, constants.ClaudeSharedQuotaEnv, constants.QuotaPastWindowsEnv,
		constants.QuotaAppServerReceiptEnv, constants.QuotaClaudeProviderReceiptEnv, constants.QuotaOverviewHistoryEnv,
		constants.ClaudeStatuslineLineageEnv, constants.ClaudePreviousVerifiedEnv, constants.ClaudeStatuslineHistoryEnv,
		constants.QuotaForecastTrendEnv, constants.QuotaManagedLoginEnv,
		constants.QuotaSavedCredentialReasonEnv, constants.QuotaClaudeStoreReasonEnv,
		constants.QuotaClaudeRevisionReasonEnv, constants.QuotaClaudeWorkerReasonEnv,
		constants.QuotaLaunchCandidatesEnv, constants.ClaudeLoginReasonEnv,
		constants.QuotaSelectedCodexFileEnv, constants.QuotaManagedCodexFileEnv, constants.QuotaManagedCodexServerEnv,
		constants.QuotaLiveFileStatusEnv, constants.QuotaLiveFileUsedEnv,
		constants.QuotaRefreshProjectionEnv, constants.QuotaRefreshGapsEnv,
	} {
		env[name] = "1"
	}
	// The watch reads some variables through App.Env and others through
	// os.Getenv, so the one list feeds both.
	for name, value := range env {
		t.Setenv(name, value)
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
	t.Cleanup(func() { os.Stdout = stdout; read.Close() })
	// A stalled watch ends at the context deadline and a stalled read at its own.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := read.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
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
			read.Close() // a later write fails instead of blocking on a full pipe
		}
	}()
	code := runQuotaWatchWithUsage(ctx, app, commonOpts{Format: formatJSON}, tickCh, quotaFlags{includeLocalUsage: true}, nil)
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
	checkContractFixture(t, quotaWatchContractFile, "KAE_UPDATE_QUOTA_WATCH_CONTRACT", want)
}

// quotaWatchContractCases names the timing- and failure-dependent scenarios
// that the stream no longer contains. It runs before the fixture is written,
// so an update cannot silently drop a case the native test relies on. The
// letters refer to the cases in the native test's expectations.
func quotaWatchContractCases(t *testing.T, stream []byte) []string {
	t.Helper()
	type window struct {
		ResetsAt time.Time `json:"resets_at"`
	}
	var snapshot struct {
		Phase      string    `json:"phase"`
		ObservedAt time.Time `json:"observed_at"`
		Accounts   []struct {
			State        string `json:"state"`
			QuotaHistory []struct {
				Trend []json.RawMessage `json:"trend"`
			} `json:"quota_history"`
			Usage *struct {
				Observation struct {
					Delivery string `json:"delivery"`
				} `json:"observation"`
				Windows []window `json:"windows"`
			} `json:"usage"`
		} `json:"accounts"`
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
		for _, r := range snapshot.Accounts {
			u := r.Usage
			// b and d: a failed request still shows the earlier response.
			if r.State == constants.QuotaRequestFailed && u != nil && u.Observation.Delivery == constants.UsageDeliveryCacheReplay && len(u.Windows) > 0 {
				found["failed request kept its reading"] = true
			}
			// c: an account that cannot be read has no reading at all.
			if r.State == constants.QuotaUnavailable && u == nil {
				found["unavailable without a reading"] = true
			}
			// h: the overview history carries a segment of several responses.
			for _, segment := range r.QuotaHistory {
				found["overview history"] = found["overview history"] || len(segment.Trend) > 1
			}
			// g: a retained window whose reset has passed.
			if u != nil && slices.ContainsFunc(u.Windows, func(w window) bool { return !w.ResetsAt.After(snapshot.ObservedAt) }) {
				found["elapsed window"] = true
			}
		}
		// e: a Codex weekly-only reading is an eligible candidate on that window.
		if snapshot.LaunchCandidates != nil {
			for _, tool := range snapshot.LaunchCandidates.Tools {
				for _, a := range tool.Accounts {
					if tool.Tool == constants.ToolCodex && a.Account == "main" && a.Eligible &&
						a.Limiting == constants.UsageWindowSevenDay && slices.Equal(a.Required, []string{constants.UsageWindowSevenDay}) {
						found["weekly-only launch candidate"] = true
					}
				}
			}
		}
	}
	var missing []string
	for _, name := range []string{"failed request kept its reading", "unavailable without a reading", "elapsed window", "weekly-only launch candidate", "overview history"} {
		if !found[name] {
			missing = append(missing, name)
		}
	}
	return missing
}
