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
	"github.com/webkaz-labs/kagikae/internal/testutil/golden"
)

var quotaWatchContractFile = filepath.Join("..", "..", "desktop", "internal", "overview", "testdata", "quota-watch-snapshots.jsonl")

func TestQuotaWatchSnapshotContract(t *testing.T) {
	// Exactly the variables startWatch in desktop/internal/runner/watch.go sets
	// for StartOverviewWatch (--include-local-usage alone): the branches for
	// local usage, the non-shared scope, the overview without a Codex file
	// trial, the else-if that also sets the live-file status and use
	// variables, and the projection and gaps lines. The branches for the Codex
	// live-file and shared-file trials and --local-only are not taken. None
	// names a path. The stdin refresh it also enables is not exercised.
	env := map[string]string{constants.ClaudeLoginObservationEnv: "2"}
	for _, name := range []string{
		constants.UsageRecordedAtEnv, constants.ClaudeSharedQuotaEnv, constants.QuotaPastWindowsEnv,
		constants.QuotaAppServerReceiptEnv, constants.QuotaClaudeProviderReceiptEnv, constants.QuotaOverviewHistoryEnv,
		constants.ClaudeStatuslineLineageEnv, constants.ClaudePreviousVerifiedEnv, constants.ClaudeStatuslineHistoryEnv,
		constants.QuotaForecastTrendEnv, constants.QuotaManagedLoginEnv,
		constants.QuotaLaunchCandidatesEnv, constants.QuotaClaudePlaintextMoveEnv, constants.ClaudeLoginReasonEnv,
		constants.QuotaSelectedCodexFileEnv, constants.QuotaManagedCodexFileEnv, constants.QuotaManagedCodexServerEnv,
		constants.QuotaLiveFileStatusEnv, constants.QuotaLiveFileUsedEnv,
		constants.QuotaRefreshProjectionEnv, constants.QuotaRefreshGapsEnv, constants.QuotaFreshnessEnv,
	} {
		env[name] = "1"
	}
	// The watch reads some variables through App.Env and others through
	// os.Getenv, so the one list feeds both.
	for name, value := range env {
		t.Setenv(name, value)
	}
	app := testApp(t, env)
	// Where the menu-bar app runs: the Claude rows' relogin_command is the named
	// re-login it copies (accountReloginCommand).
	app.Env.GOOS, app.Env.LookPath = "darwin", managedClaudeFixtureLookPath
	start := app.Now().UTC()
	var mu sync.Mutex
	clock := start
	app.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return clock }
	for _, a := range []struct{ tool, name string }{
		{constants.ToolClaude, "main"},
		{constants.ToolClaude, "side"},
		{constants.ToolClaude, "alt"},
		{constants.ToolCodex, "alt"},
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
	codexWeekReset, codexShortReset, codexAltReset := start.Add(100*time.Hour), start.Add(15*time.Minute), start.Add(2*time.Hour)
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
		case codexName == "alt":
			// Exhausted five-hour window with a reset; at 20 minutes the reset
			// is unknown.
			short := codexWindow(100, 18000, codexAltReset)
			if i == 2 {
				short = `{"used_percent":100,"limit_window_seconds":18000}`
			}
			body = `{"rate_limit":{"primary_window":` + short + `,"secondary_window":` + codexWindow(40, 604800, codexWeekReset) + `}}`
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
	validateReportLines(t, string(want), "quota_watch_snapshot")
	if missing := quotaWatchContractCases(t, want); len(missing) > 0 {
		t.Fatalf("contract fixture lost its cases: %v\n%s", missing, want)
	}
	golden.Check(t, quotaWatchContractFile, "KAE_UPDATE_QUOTA_WATCH_CONTRACT", want)
}

// quotaWatchContractCases names the scenarios the native test relies on that
// the stream no longer contains. It runs before the fixture is written, so an
// update cannot silently drop one; the local gate does not run the desktop
// module, so this guard covers every case the native expectations name.
func quotaWatchContractCases(t *testing.T, stream []byte) []string {
	t.Helper()
	type window struct {
		ID       string    `json:"id"`
		ResetsAt time.Time `json:"resets_at"`
	}
	type snapshot struct {
		Phase      string    `json:"phase"`
		ObservedAt time.Time `json:"observed_at"`
		Accounts   []struct {
			Tool         string `json:"tool"`
			Account      string `json:"account"`
			Active       bool   `json:"active"`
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
			Forecasts []struct {
				State string          `json:"state"`
				Rough json.RawMessage `json:"rough"`
			} `json:"forecasts"`
		} `json:"accounts"`
		LaunchCandidates *struct {
			Tools []struct {
				Tool     string `json:"tool"`
				Accounts []struct {
					Account   string    `json:"account"`
					Eligible  bool      `json:"eligible"`
					Limiting  string    `json:"limiting_window"`
					Required  []string  `json:"required_windows"`
					Reason    string    `json:"reason"`
					RecheckAt time.Time `json:"recheck_at"`
				} `json:"accounts"`
			} `json:"tools"`
		} `json:"launch_candidates"`
	}
	windowIDs := func(windows []window) []string {
		var ids []string
		for _, w := range windows {
			ids = append(ids, w.ID)
		}
		return ids
	}
	found, failed := map[string]bool{}, map[string]bool{}
	for line := range bytes.Lines(stream) {
		var s snapshot // a fresh value per line: decoding into a reused one keeps absent fields
		if err := json.Unmarshal(line, &s); err != nil {
			t.Fatalf("invalid snapshot %s: %v", line, err)
		}
		if s.Phase != "complete" {
			continue
		}
		for _, r := range s.Accounts {
			u, key := r.Usage, r.Tool+"/"+r.Account
			if r.Tool == constants.ToolClaude && constants.QuotaWatchState(r.State) == constants.QuotaSampled {
				found["active Claude reading"] = found["active Claude reading"] || r.Active
				found["inactive Claude reading"] = found["inactive Claude reading"] || !r.Active
			}
			if constants.QuotaWatchState(r.State) == constants.QuotaRequestFailed && u != nil && constants.UsageDelivery(u.Observation.Delivery) == constants.UsageDeliveryCacheReplay && len(u.Windows) > 0 {
				found["failed request kept its reading"] = true
				failed[key] = true
			}
			if constants.QuotaWatchState(r.State) == constants.QuotaSampled && failed[key] {
				found["recovered after failure"] = true
			}
			if constants.QuotaWatchState(r.State) == constants.QuotaWatchUnavailable && u == nil {
				found["unavailable without a reading"] = true
			}
			if r.Tool == constants.ToolCodex && u != nil {
				switch ids := windowIDs(u.Windows); {
				case slices.Equal(ids, []string{constants.UsageWindowSevenDay}):
					found["Codex weekly-only reading"] = true
				case slices.Equal(ids, []string{constants.UsageWindowFiveHour, constants.UsageWindowSevenDay}):
					found["Codex reading with both windows"] = true
				}
			}
			if u != nil && slices.ContainsFunc(u.Windows, func(w window) bool { return !w.ResetsAt.IsZero() && !w.ResetsAt.After(s.ObservedAt) }) {
				found["elapsed window"] = true
			}
			for _, f := range r.Forecasts {
				found["numeric forecast"] = found["numeric forecast"] || constants.ForecastState(f.State) == constants.ForecastNumeric
				found["rough forecast"] = found["rough forecast"] || len(f.Rough) > 0
			}
			// The overview history carries a segment of several responses.
			for _, segment := range r.QuotaHistory {
				found["overview history"] = found["overview history"] || len(segment.Trend) > 1
			}
		}
		if s.LaunchCandidates != nil {
			for _, tool := range s.LaunchCandidates.Tools {
				for _, a := range tool.Accounts {
					if tool.Tool == constants.ToolCodex && a.Account == "alt" && a.Reason == constants.QuotaPickExhausted && !a.RecheckAt.IsZero() {
						found["exhausted launch candidate with a next check"] = true
					}
					if tool.Tool == constants.ToolCodex && a.Account == "alt" && a.Reason == constants.QuotaPickMissingReset && a.RecheckAt.IsZero() {
						found["missing-reset launch candidate"] = true
					}
					if tool.Tool == constants.ToolCodex && a.Account == "main" && a.Eligible &&
						a.Limiting == constants.UsageWindowSevenDay && slices.Equal(a.Required, []string{constants.UsageWindowSevenDay}) {
						found["Codex weekly-only launch candidate"] = true
					}
				}
			}
		}
	}
	var missing []string
	for _, name := range []string{
		"active Claude reading", "inactive Claude reading",
		"failed request kept its reading", "recovered after failure", "unavailable without a reading",
		"Codex weekly-only reading", "Codex weekly-only launch candidate", "Codex reading with both windows",
		"exhausted launch candidate with a next check", "missing-reset launch candidate",
		"elapsed window", "numeric forecast", "rough forecast", "overview history",
	} {
		if !found[name] {
			missing = append(missing, name)
		}
	}
	return missing
}
